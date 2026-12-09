//go:build unix

package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/sandrolain/sdt/internal/acpbridge"
)

func (api taskAPI) handleAgentState(w http.ResponseWriter, r *http.Request) {
	if requireMethod(w, r, http.MethodGet) {
		writeBrokerIPCJSON(w, api.agent.state(""))
	}
}

func (api taskAPI) handleAgentActivate(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var request struct {
		RestoreSessionID string `json:"restore_session_id,omitempty"`
	}
	if err := decodeIPCRequest(w, r, &request); err != nil {
		http.Error(w, "invalid agent activation request", http.StatusBadRequest)
		return
	}
	state, err := api.agent.activate(r.Context(), request.RestoreSessionID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeBrokerIPCJSON(w, state)
}

func (api taskAPI) handleAgentDeactivate(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if err := decodeIPCRequest(w, r, &struct{}{}); err != nil {
		http.Error(w, "invalid agent deactivation request", http.StatusBadRequest)
		return
	}
	if err := api.agent.deactivate(); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeBrokerIPCJSON(w, api.agent.state(""))
}

func (api taskAPI) handleAgentReport(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var request struct {
		SessionID string `json:"session_id"`
		Fact      string `json:"fact"`
	}
	if err := decodeIPCRequest(w, r, &request); err != nil {
		http.Error(w, "invalid Coordinator report request", http.StatusBadRequest)
		return
	}
	writeBrokerIPCJSON(w, api.agent.report(r.Context(), request.SessionID, request.Fact))
}

func (api taskAPI) handleAgentNewChat(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	if err := decodeIPCRequest(w, r, &struct{}{}); err != nil {
		http.Error(w, "invalid new-chat request", http.StatusBadRequest)
		return
	}
	state, err := api.agent.newConversation(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	writeBrokerIPCJSON(w, state)
}

func (api taskAPI) handleAgentCommand(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var body json.RawMessage
	if err := decodeIPCRequest(w, r, &body); err != nil {
		http.Error(w, "invalid ACP command", http.StatusBadRequest)
		return
	}
	command, err := acpbridge.DecodeCommand(body)
	if err != nil {
		http.Error(w, "invalid ACP command", http.StatusBadRequest)
		return
	}
	if err := api.agent.command(r.Context(), command); err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, acpbridge.ErrNotActivated) {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeBrokerIPCJSON(w, map[string]bool{"ok": true})
}

func (runtime *agentRuntime) command(ctx context.Context, command acpbridge.Command) error {
	runtime.mu.Lock()
	bridge := runtime.bridge
	runtime.mu.Unlock()
	if bridge == nil || !bridge.Activated() {
		return acpbridge.ErrNotActivated
	}
	if command.SessionID == "" {
		command.SessionID = bridge.SessionID()
	}
	session, ok := bridge.Session(command.SessionID)
	if !ok {
		return acpbridge.ErrNotActivated
	}
	switch command.Kind {
	case acpbridge.EnvelopePrompt:
		go func(turn context.Context) {
			if err := session.Prompt(turn, command.Text); err != nil {
				slog.Debug("sdtagent: ACP prompt failed", "err", err)
			}
		}(session.Context())
	case acpbridge.EnvelopeCancel:
		return session.Cancel(ctx)
	case acpbridge.EnvelopePermission:
		session.State().ResolvePermission(command.RequestID, command.OptionID)
		bridge.Permissions().Answer(command.RequestID, command.OptionID)
	case acpbridge.EnvelopeElicitation:
		session.State().ResolveElicitation(command.RequestID, command.Action, command.Content)
		bridge.Elicitations().Answer(command.RequestID, acpbridge.ElicitationAnswer{Action: command.Action, Content: command.Content})
	case acpbridge.EnvelopeConfig:
		return session.SetConfig(ctx, command.ConfigID, command.Value)
	default:
		return acpbridge.ErrCommand
	}
	return nil
}

func (api taskAPI) handleAgentEvents(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	runtime := api.agent
	runtime.mu.Lock()
	bridge := runtime.bridge
	runtime.mu.Unlock()
	if bridge == nil || !bridge.Activated() {
		http.Error(w, "agent is not activated", http.StatusConflict)
		return
	}
	session, err := bridge.CurrentSession(r.Context())
	if err != nil {
		http.Error(w, "agent session is unavailable", http.StatusBadGateway)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming is unsupported", http.StatusInternalServerError)
		return
	}
	frames := make(chan []byte, 1)
	statusFrames, unsubscribe := runtime.subscribeStatus()
	defer unsubscribe()
	session.State().Listen(func(thread acpbridge.Thread) {
		if payload, err := acpbridge.EncodeState(session.ID(), thread); err == nil {
			pushAgentFrame(frames, payload)
		}
	})
	if payload, err := acpbridge.EncodeState(session.ID(), session.State().Snapshot()); err == nil {
		pushAgentFrame(frames, payload)
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case payload := <-frames:
			if !writeAgentIPCFrame(w, flusher, payload) {
				return
			}
		case payload := <-statusFrames:
			if !writeAgentIPCFrame(w, flusher, payload) {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func pushAgentFrame(frames chan []byte, payload []byte) {
	select {
	case frames <- payload:
	default:
		select {
		case <-frames:
		default:
		}
		select {
		case frames <- payload:
		default:
		}
	}
}

func writeAgentIPCFrame(w io.Writer, flusher http.Flusher, payload []byte) bool {
	if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
		return false
	}
	flusher.Flush()
	return true
}
