package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/sandrolain/sdt/internal/agentipc"
)

// usesBrokerACP selects the standalone broker for every production chat path.
// The local callback is retained only as a test seam.
func (s *server) usesBrokerACP() bool {
	return s.agentBrokerBootstrap == nil
}

func (s *server) localAgentState(session string) agentStateResponse {
	if s.agent == nil {
		return agentStateResponse{Status: "idle", Command: s.agentCommand, Models: s.agentModels, Error: s.agentReason}
	}
	return s.agentState(session)
}

func (s *server) visibleAgentState(ctx context.Context, session string) agentStateResponse {
	local := s.localAgentState(session)
	if !s.usesBrokerACP() {
		return local
	}
	var remote agentStateResponse
	if err := agentipc.GetJSON(ctx, s.root, "/v1/agent/state", &remote); err != nil {
		if errors.Is(err, agentipc.ErrProtocolMismatch) {
			local.Error = errAgentBrokerUnavailable + ": incompatible IPC protocol"
		}
		return local
	}
	s.agentMu.Lock()
	localHistory := s.agentHistoryNote
	s.agentMu.Unlock()
	if localHistory != "" && remote.HistoryNote == "" {
		remote.HistoryNote = localHistory
	}
	if remote.Error == "" {
		remote.Error = local.Error
	}
	return remote
}

func (s *server) handleBrokerAgentStream(w http.ResponseWriter, r *http.Request) {
	state := s.visibleAgentState(r.Context(), "")
	if !state.Activated {
		writeErr(w, http.StatusForbidden, errAgentNotActive)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	body, err := agentipc.OpenStream(ctx, s.root, "/v1/agent/events")
	if err != nil {
		cancel()
		slog.Warn("sdtviewer: broker ACP stream unavailable", "err", err)
		writeErr(w, http.StatusBadGateway, errAgentBrokerUnavailable)
		return
	}
	defer body.Close() //nolint:errcheck // Stream cancellation closes the upstream transport.
	stream := &agentStream{sessionID: state.Session, cancel: cancel, frames: make(chan []byte, 1)}
	s.startAgentStream(stream)
	defer s.endAgentStream(stream)
	go s.watchBrokerCoordinatorNotifications(ctx, state.Session)
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	reader := bufio.NewReader(body)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			if _, err := w.Write(line); err != nil {
				return
			}
			flusher.Flush()
		}
		if readErr != nil {
			if !errors.Is(readErr, io.EOF) && r.Context().Err() == nil {
				slog.Warn("sdtviewer: broker ACP stream ended", "err", readErr)
			}
			return
		}
	}
}
