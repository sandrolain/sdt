package main

// The agent bridge's browser surface: one inert bridge owned by the server, the
// state a browser may read before it does anything, the activation the user
// performs, a stream of whole-thread states, and the endpoint its commands go to.
//
// Three rules hold the trust story together, and each is a check rather than a
// convention. Nothing is started before the user activates: the viewer attaches
// to the project broker and its configured ACP command, never a command named by a
// request. The activation POST, command POST and stream request must each carry
// the viewer's own Origin, so a page the user happens to visit cannot drive the
// bridge. Decision 0027 applies here too — a non-loopback bind disables the
// surface entirely, because an agent bridge on a remote interface is a
// remote-control surface, whatever the origin gate says.
//
// The transport is HTTP + SSE rather than a WebSocket (user decision 2026-10-15):
// the traffic is asymmetric — a few discrete commands up, a continuous stream down —
// so a command is a POST of one envelope and the stream is a GET that never ends.
// Consequence, and why commands carry a session id: the POST is a different request
// from the stream, so the browser tells the viewer which conversation it is talking
// to; without one, the most recent stream is assumed, which is the single-user case.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/acpbridge"
	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
)

const (
	agentStatePath      = "/api/agent/state"
	agentActivatePath   = "/api/agent/activate"
	agentDeactivatePath = "/api/agent/deactivate"
	agentCommandPath    = "/api/agent/command"
	agentStreamPath     = "/api/agent/stream"
	agentNewChatPath    = "/api/agent/new-chat"

	// agentWriteWait bounds one write to a browser, agentReadLimit one command from
	// it, and agentHeartbeat both keeps a stream that has nothing to say from looking
	// dead and is how quickly a stream notices that its agent is gone.
	agentWriteWait = 10 * time.Second
	agentReadLimit = 1 << 20
	agentHeartbeat = 5 * time.Second

	// agentBodyLimit bounds a command body, which carries one envelope.
	agentBodyLimit = 4096
)

// Refusal bodies. Each one is what the user reads, so it says what to do rather
// than what failed internally.
const (
	errAgentOrigin            = "the request must come from the viewer's own origin"
	errAgentDisabled          = "the agent bridge is disabled on a non-loopback bind host"
	errAgentNotActive         = "the agent bridge is not activated"
	errAgentNoStream          = "no browser is streaming the agent, so there is no session to command"
	errAgentMethod            = "this endpoint takes a POST"
	errAgentBody              = "the activation body must be empty"
	errAgentCommand           = "the body must be one command envelope"
	errAgentPath              = "the socket path must be an absolute unix socket path the agent listens on"
	errAgentUnreachable       = "no agent is listening on that socket"
	errAgentNamesCommand      = "the agent command comes from .sdt.yaml, never from a request"
	errAgentNoCommand         = "the project declares no agent: set agent.command in .sdt.yaml"
	errAgentVersion           = "the agent speaks an ACP version this viewer does not"
	errAgentHandshake         = "the agent did not complete the ACP handshake"
	errAgentBrokerUnavailable = "the project sdtagent broker is unavailable"
)

// agentStream is one open SSE response: which conversation it carries and the cancel
// that ends it. It is a pointer type because a cancel function cannot be a map key.
type agentStream struct {
	sessionID string
	cancel    context.CancelFunc
	// frames is where this stream's state and posture frames are queued. The
	// viewer pushes the latest; a slow browser reads the newest, not a backlog.
	frames chan []byte
}

// agentActivateRequest is what an activation request may carry: nothing. The command
// comes from the project's own configuration, so the fields below exist to be *refused*
// by name — including the socket field this endpoint used to accept, because "ignored" is
// how a page learns nothing and a reader learns nothing.
type agentActivateRequest struct {
	Socket  string   `json:"socket"`
	Command []string `json:"command"`
	Argv    []string `json:"argv"`
}

// namesACommand reports whether a request tried to say what the viewer should run.
func (r agentActivateRequest) namesACommand() bool {
	return r.Socket != "" || len(r.Command) > 0 || len(r.Argv) > 0
}

// agentStateResponse is what a browser may read before it activates, and what it needs
// to say what is happening: whether the surface is usable, what the process is doing,
// which session a browser would join, the command and the model the project declared —
// so a reader can see what will run and which model it starts on, without ever typing
// either — and the sentence for a failure, or for an agent that could not be put back on
// the conversation it had, or for a wire log the project declared that could not be
// written.
type agentStateResponse struct {
	Activated       bool     `json:"activated"`
	Connected       bool     `json:"connected"`
	Status          string   `json:"status,omitempty"`
	Session         string   `json:"session,omitempty"`
	SessionIdentity string   `json:"session_identity,omitempty"`
	Command         []string `json:"command,omitempty"`
	// Models is the list the project declares, in its own order: the models a session
	// may run on, and the only ones the panel's picker offers. Absent means nothing was
	// declared, and the agent's own list is what the reader sees.
	Models      []string `json:"models,omitempty"`
	Model       string   `json:"model,omitempty"`
	Error       string   `json:"error,omitempty"`
	HistoryNote string   `json:"historyNote,omitempty"`
}

// broadcastAgentStatus puts one posture frame on every open stream. The frame is
// built by agentState, so the frame and the endpoint cannot disagree about a
// field; the bridge knows nothing about HTTP, and the viewer knows nothing about
// the process beyond what the bridge tells it.
func (s *server) broadcastAgentStatus(posture acpbridge.Posture) {
	state := s.agentState(posture.SessionID)
	payload, err := acpbridge.EncodeStatus(acpbridge.StatusEnvelope{
		Activated: state.Activated,
		Connected: state.Connected,
		Status:    state.Status,
		SessionID: state.Session,
		Model:     state.Model,
		Error:     state.Error,
	})
	if err != nil {
		slog.Warn("sdtviewer: status frame not encoded", "err", err)
		return
	}
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	for stream := range s.agentStreams {
		pushLatest(stream.frames, payload)
	}
}

// agentModelInUse is the model a session actually runs on: the one the bridge
// accepted, or the first declared one before a session has accepted any, so a panel
// can name a model without inventing one.
func (s *server) agentModelInUse() string {
	if s.agent != nil {
		if model := s.agent.Posture().Model; model != "" {
			return model
		}
	}
	if len(s.agentModels) > 0 {
		return s.agentModels[0]
	}
	return ""
}

// agentState builds the response for the bridge's current posture. session names the one
// a start just opened; empty means "whatever the bridge holds".
func (s *server) agentState(session string) agentStateResponse {
	status, note := s.agent.Status()
	s.agentMu.Lock()
	historyNote := s.agentHistoryNote
	s.agentMu.Unlock()
	state := agentStateResponse{
		Activated: s.agent.Activated(),
		Status:    string(status),
		Command:   s.agentCommand,
		Models:    s.agentModels,
		Model:     s.agentModelInUse(),
	}
	switch {
	case s.agentReason != "":
		state.Error = s.agentReason
	case note != "":
		state.Error = note
	case historyNote != "":
		state.Error = historyNote
	case s.agentLogReason != "":
		state.Error = s.agentLogReason
	case s.agentTrace != nil && s.agentTrace.issueSentence() != "":
		state.Error = s.agentTrace.issueSentence()
	}
	if session == "" {
		session = s.agent.SessionID()
	}
	if session != "" {
		state.Session, state.SessionIdentity, state.Connected = session, "direct:"+session, true
	}
	return state
}

// handleAgentState reports the bridge's posture: whether it is activated, which
// session a browser would join, the argv and the model the project declared, and why
// it cannot be used when it is disabled. It is the only agent endpoint reachable
// before activation, and it keeps the surface's origin rule: the declared argv is
// not a foreign page's to read, so a request that is not the viewer's own origin is
// refused exactly as an activation or a command is. A disabled bind is no exception
// to the gate — the sentence that says why the surface is off is the viewer's own
// page's to read, and a foreign, malformed or mismatched request learns nothing of
// the posture, the declaration or the reason.
func (s *server) handleAgentState(w http.ResponseWriter, r *http.Request) {
	if !agentOrigin(r) {
		writeErr(w, http.StatusForbidden, errAgentOrigin)
		return
	}
	if s.usesBrokerACP() && len(s.agentCommand) > 0 {
		if err := s.ensureAgentBroker(r.Context()); err != nil {
			slog.Warn("sdtviewer: project agent broker unavailable", "err", err)
			writeErr(w, http.StatusBadGateway, errAgentBrokerUnavailable+": "+err.Error())
			return
		}
	}
	writeJSON(w, http.StatusOK, s.visibleAgentState(r.Context(), ""))
}

// handleAgentActivate starts the agent the project declared. The request carries
// nothing: a body that names a command — or the socket this endpoint used to accept — is
// refused rather than ignored, and that refusal is the property that keeps a page, or a
// script injected into one, from reaching the spawn path at all. The typed refusals
// travel to the reader, because "no agent is listening" and "that command is not there"
// are two different things to fix.
func (s *server) handleAgentActivate(w http.ResponseWriter, r *http.Request) {
	if s.agentUnavailable(w, r) {
		return
	}
	request, ok := readActivationRequest(w, r)
	if !ok {
		return
	}
	if request.namesACommand() {
		writeErr(w, http.StatusForbidden, errAgentNamesCommand)
		return
	}
	if len(s.agentCommand) == 0 {
		writeErr(w, http.StatusConflict, errAgentNoCommand)
		return
	}
	if s.usesBrokerACP() {
		s.handleBrokerAgentActivate(w, r)
		return
	}
	if err := s.ensureAgentBroker(r.Context()); err != nil {
		slog.Warn("sdtviewer: project agent broker unavailable", "err", err)
		writeErr(w, http.StatusBadGateway, errAgentBrokerUnavailable+": "+err.Error())
		return
	}
	command, err := resolveCommand(s.agentCommand, s.self)
	if err != nil {
		slog.Warn("sdtviewer: the declared agent cannot be run", "err", err)
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	identity, err := agentProviderIdentity(command)
	if err != nil {
		writeErr(w, http.StatusBadGateway, errAgentHandshake)
		return
	}
	var (
		restoreID   string
		generation  uint64
		historyNote string
	)
	if s.agentBinding != nil {
		binding, compatible, bindingErr := s.agentBinding.restoreCandidate(identity)
		if bindingErr != nil && !errors.Is(bindingErr, errAgentBindingProvider) {
			historyNote = "The saved ACP conversation could not be read and will start without its prior context."
		} else if binding.Version != 0 {
			generation = binding.Generation
			if compatible {
				restoreID = binding.ProviderSession
			} else {
				historyNote = "The configured agent changed, so the prior ACP provider session will not be restored."
			}
		}
	}
	if s.coordinatorHandoff != nil {
		s.coordinatorHandoff.prepareChat(delegation.CoordinatorChatMain)
	}
	session, restored, restoreNote, err := s.agent.EnsureStartedWithSession(r.Context(), command, s.root, restoreID)
	if err != nil {
		slog.Warn("sdtviewer: agent start refused", "err", err)
		writeErr(w, http.StatusBadGateway, activationMessage(err))
		return
	}
	if restoreID != "" {
		if restored {
			historyNote = "The saved ACP conversation was restored."
		} else if restoreNote != "" {
			historyNote = "The prior ACP conversation is visible, but the provider could not restore its context."
		}
	}
	if s.agentBinding != nil {
		if _, persistErr := s.agentBinding.publish(generation, session, identity, time.Now()); persistErr != nil {
			if errors.Is(persistErr, errAgentBindingStale) {
				historyNote = "A newer viewer already replaced the saved ACP conversation; this session will not overwrite it."
			} else {
				historyNote = "The ACP conversation started, but its restore binding could not be saved."
			}
		}
	}
	s.agentMu.Lock()
	s.agentHistoryNote = historyNote
	s.agentMu.Unlock()
	slog.Info("sdtviewer: agent bridge started", "session", session, "command", strings.Join(command, " "))
	writeJSON(w, http.StatusOK, s.agentState(session))
}

func (s *server) handleBrokerAgentActivate(w http.ResponseWriter, r *http.Request) {
	if err := s.ensureAgentBroker(r.Context()); err != nil {
		slog.Warn("sdtviewer: project agent broker unavailable", "err", err)
		writeErr(w, http.StatusBadGateway, errAgentBrokerUnavailable+": "+err.Error())
		return
	}
	command, err := resolveCommand(s.agentCommand, s.self)
	if err != nil {
		slog.Warn("sdtviewer: the declared agent cannot be run", "err", err)
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	identity, err := agentProviderIdentity(command)
	if err != nil {
		writeErr(w, http.StatusBadGateway, errAgentHandshake)
		return
	}
	var restoreID string
	var generation uint64
	historyNote := ""
	if s.agentBinding != nil {
		binding, compatible, bindingErr := s.agentBinding.restoreCandidate(identity)
		if bindingErr != nil && !errors.Is(bindingErr, errAgentBindingProvider) {
			historyNote = "The saved ACP conversation could not be read and will start without its prior context."
		} else if binding.Version != 0 {
			generation = binding.Generation
			if compatible {
				restoreID = binding.ProviderSession
			} else {
				historyNote = "The configured agent changed, so the prior ACP provider session will not be restored."
			}
		}
	}
	if s.coordinatorHandoff != nil {
		s.coordinatorHandoff.prepareChat(delegation.CoordinatorChatMain)
	}
	var remote agentStateResponse
	if err := agentipc.PostJSON(r.Context(), s.root, "/v1/agent/activate", struct {
		RestoreSessionID string `json:"restore_session_id,omitempty"`
	}{RestoreSessionID: restoreID}, &remote); err != nil {
		slog.Warn("sdtviewer: broker ACP activation failed", "err", err)
		writeErr(w, http.StatusBadGateway, errAgentHandshake)
		return
	}
	if remote.HistoryNote != "" {
		historyNote = remote.HistoryNote
	}
	if s.agentBinding != nil {
		if _, persistErr := s.agentBinding.publish(generation, remote.Session, identity, time.Now()); persistErr != nil {
			if errors.Is(persistErr, errAgentBindingStale) {
				historyNote = "A newer viewer already replaced the saved ACP conversation; this session will not overwrite it."
			} else {
				historyNote = "The ACP conversation started, but its restore binding could not be saved."
			}
		}
	}
	remote.HistoryNote = historyNote
	s.agentMu.Lock()
	s.agentHistoryNote = historyNote
	s.agentMu.Unlock()
	writeJSON(w, http.StatusOK, remote)
}

// readActivationRequest reads the body an activation may carry, which is none. An empty
// body is the normal case rather than an error, and anything that is not the empty body
// is decoded so that a request naming a command can be refused by name.
func readActivationRequest(w http.ResponseWriter, r *http.Request) (agentActivateRequest, bool) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, agentBodyLimit))
	if err != nil {
		writeErr(w, http.StatusBadRequest, errAgentBody)
		return agentActivateRequest{}, false
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return agentActivateRequest{}, true
	}
	var request agentActivateRequest
	if err := json.Unmarshal(body, &request); err != nil {
		writeErr(w, http.StatusBadRequest, errAgentBody)
		return agentActivateRequest{}, false
	}
	return request, true
}

// handleAgentDeactivate returns the server to inert and ends the open streams: a
// stream left open would show a thread nothing can feed any more.
func (s *server) handleAgentDeactivate(w http.ResponseWriter, r *http.Request) {
	if s.agentUnavailable(w, r) {
		return
	}
	if s.usesBrokerACP() {
		var remote agentStateResponse
		if err := agentipc.PostJSON(r.Context(), s.root, "/v1/agent/deactivate", struct{}{}, &remote); err != nil {
			if s.visibleAgentState(r.Context(), "").Activated {
				writeErr(w, http.StatusBadGateway, errAgentBrokerUnavailable)
				return
			}
			remote = s.localAgentState("")
		}
		s.stopAgentStreams()
		writeJSON(w, http.StatusOK, remote)
		return
	}
	// A stop somebody asked for: the bridge ends the agent on purpose, so no restart
	// follows, and it stays able to start again when the reader asks for that.
	if err := s.agent.Stop(); err != nil {
		slog.Warn("sdtviewer: agent stop", "err", err)
	}
	s.stopAgentStreams()
	writeJSON(w, http.StatusOK, s.agentState(""))
}

// handleAgentNewChat ends the conversation the bridge holds and opens a fresh one: the
// reader's one explicit way to start over, and the only thing besides a stop that ends a
// conversation. The panel restarts its own stream, which joins the new conversation, so
// nothing here touches a stream or names a session.
func (s *server) handleAgentNewChat(w http.ResponseWriter, r *http.Request) {
	if s.agentUnavailable(w, r) {
		return
	}
	if s.usesBrokerACP() {
		var remote agentStateResponse
		if err := agentipc.PostJSON(r.Context(), s.root, "/v1/agent/new-chat", struct{}{}, &remote); err != nil {
			slog.Warn("sdtviewer: broker ACP new-chat failed", "err", err)
			writeErr(w, http.StatusBadGateway, errAgentHandshake)
			return
		}
		s.agentMu.Lock()
		s.agentHistoryNote = ""
		s.agentMu.Unlock()
		writeJSON(w, http.StatusOK, remote)
		return
	}
	if !s.usesBrokerACP() && !s.agent.Activated() {
		writeErr(w, http.StatusForbidden, errAgentNotActive)
		return
	}
	session, err := s.agent.NewConversation(r.Context())
	if err != nil {
		slog.Warn("sdtviewer: a new conversation could not be opened", "err", err)
		writeErr(w, http.StatusBadGateway, errAgentHandshake)
		return
	}
	s.agentMu.Lock()
	s.agentHistoryNote = ""
	s.agentMu.Unlock()
	slog.Info("sdtviewer: a new conversation was opened", "session", session)
	writeJSON(w, http.StatusOK, s.agentState(session))
}

// handleAgentStream is the Server-Sent Events response: the conversation the bridge holds,
// the current thread as the first frame, and one frame per state change until the client
// goes away. A stream joins that conversation rather than opening one — a panel closed and
// reopened finds the thread it was reading — and its end releases nothing: the conversation
// is the bridge's, and only a new chat, a stop or the viewer going away ends it.
func (s *server) handleAgentStream(w http.ResponseWriter, r *http.Request) {
	switch {
	case s.agentReason != "":
		writeErr(w, http.StatusForbidden, s.agentReason)
		return
	case !agentOrigin(r):
		writeErr(w, http.StatusForbidden, errAgentOrigin)
		return
	case !s.usesBrokerACP() && !s.agent.Activated():
		writeErr(w, http.StatusForbidden, errAgentNotActive)
		return
	}
	if s.usesBrokerACP() {
		s.handleBrokerAgentStream(w, r)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming unsupported")
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	session, err := s.agent.CurrentSession(ctx)
	if err != nil {
		slog.Warn("sdtviewer: agent session", "err", err)
		writeErr(w, http.StatusBadGateway, errAgentHandshake)
		return
	}
	frames := make(chan []byte, 1)
	stream := &agentStream{sessionID: session.ID(), cancel: cancel, frames: frames}
	s.startAgentStream(stream)
	defer s.endAgentStream(stream)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	session.State().Listen(func(thread acpbridge.Thread) {
		if payload, err := acpbridge.EncodeState(session.ID(), thread); err == nil {
			pushLatest(frames, payload)
		}
	})
	// The state as it stands, so a browser joining a live session paints at once.
	if payload, err := acpbridge.EncodeState(session.ID(), session.State().Snapshot()); err == nil {
		pushLatest(frames, payload)
	}
	if !writeAgentFrame(w, flusher, <-frames) {
		return
	}
	go s.watchCoordinatorNotifications(ctx, session)

	heartbeat := time.NewTicker(agentHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case payload := <-frames:
			if !writeAgentFrame(w, flusher, payload) {
				return
			}
		case <-heartbeat.C:
			// A stream carries a conversation, so it ends when the agent that was having it
			// is gone: a restart or a stop leaves a thread nothing can feed, and a panel that
			// kept reading would show a conversation that is over. The tick is also the
			// keep-alive, so one timer serves both.
			if !s.agent.Activated() {
				return
			}
			// A comment keeps a quiet stream from looking dead to a proxy, and costs
			// the browser nothing: SSE ignores a line that is not a field.
			if _, err := fmt.Fprint(w, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// handleAgentCommand applies one browser command to the session it names, or to the
// session the most recent stream opened.
func (s *server) handleAgentCommand(w http.ResponseWriter, r *http.Request) {
	if s.agentUnavailable(w, r) {
		return
	}
	if !s.usesBrokerACP() && !s.agent.Activated() {
		writeErr(w, http.StatusForbidden, errAgentNotActive)
		return
	}
	body, err := limitedBody(w, r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errAgentCommand)
		return
	}
	command, err := acpbridge.DecodeCommand(body)
	if err != nil {
		writeErr(w, http.StatusBadRequest, errAgentCommand)
		return
	}
	if s.usesBrokerACP() {
		if !s.visibleAgentState(r.Context(), "").Activated {
			writeErr(w, http.StatusForbidden, errAgentNotActive)
			return
		}
		var response struct {
			OK bool `json:"ok"`
		}
		if err := agentipc.PostJSON(r.Context(), s.root, "/v1/agent/command", json.RawMessage(body), &response); err != nil {
			slog.Warn("sdtviewer: broker ACP command failed", "err", err)
			writeErr(w, http.StatusBadGateway, acpbridge.RefusalSentence(err, "the agent command"))
			return
		}
		writeJSON(w, http.StatusOK, response)
		return
	}
	session, ok := s.commandSession(command.SessionID)
	if !ok {
		writeErr(w, http.StatusConflict, errAgentNoStream)
		return
	}
	switch command.Kind {
	case acpbridge.EnvelopePrompt:
		// The turn blocks, and the response must not wait for it: the browser learns
		// what happened from the stream it is reading. It runs under the session's own
		// life rather than the request's, which ends as soon as this response is
		// written, and under the session's life rather than nothing at all, so the
		// agent's work dies with the browser that asked for it.
		go func(turn context.Context) {
			if err := session.Prompt(turn, command.Text); err != nil {
				slog.Warn("sdtviewer: agent turn failed", "err", err)
			}
		}(session.Context())
	case acpbridge.EnvelopeCancel:
		if err := session.Cancel(r.Context()); err != nil {
			slog.Warn("sdtviewer: agent cancel failed", "err", err)
		}
	case acpbridge.EnvelopePermission:
		// The card is resolved first, so the browser sees the decision in place, and
		// the answer is handed to the agent second, which releases its wait. Both carry
		// the option's own id: the bridge never chooses one for the reader.
		session.State().ResolvePermission(command.RequestID, command.OptionID)
		s.agent.Permissions().Answer(command.RequestID, command.OptionID)
	case acpbridge.EnvelopeElicitation:
		// The same order the permission card keeps: the decision is recorded in place so
		// the browser sees it, then the answer releases the agent's wait.
		session.State().ResolveElicitation(command.RequestID, agentElicitationDecision(command.Action), command.Content)
		s.agent.Elicitations().Answer(command.RequestID, acpbridge.ElicitationAnswer{
			Action:  command.Action,
			Content: command.Content,
		})
	case acpbridge.EnvelopeConfig:
		// A set the agent refuses is the reader's business, not a failed request: the agent's
		// own sentence travels back, never the JSON-RPC envelope it came in, and the
		// conversation stays open — the panel keeps showing the model the agent says is in
		// use. The set runs under the request's own context, the way a cancel does, so a
		// browser that went away takes its own set with it.
		if err := session.SetConfig(r.Context(), command.ConfigID, command.Value); err != nil {
			writeErr(w, http.StatusBadGateway, acpbridge.RefusalSentence(err, fmt.Sprintf("the model %q", command.Value)))
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, errAgentCommand)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// commandSession resolves the conversation a command belongs to: the one it names,
// or the one the most recent stream opened. The second is the single-user default,
// and the first is what makes two browser tabs tell each other apart.
func (s *server) commandSession(named string) (*acpbridge.Session, bool) {
	if named != "" {
		return s.agent.Session(named)
	}
	s.agentMu.Lock()
	current := s.agentCurrent
	s.agentMu.Unlock()
	if current == "" {
		// No stream, no conversation a browser is reading: the session activation
		// opened is where the handshake was proven, and commanding it would send the
		// user's words to a thread nobody sees.
		return nil, false
	}
	return s.agent.Session(current)
}

// startAgentStream records a stream as the current conversation, so a command that
// names no session reaches the one this browser is reading.
func (s *server) startAgentStream(stream *agentStream) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	if s.agentStreams == nil {
		s.agentStreams = map[*agentStream]struct{}{}
	}
	s.agentStreams[stream] = struct{}{}
	s.agentCurrent = stream.sessionID
}

// endAgentStream forgets a stream that ended on its own, and stops calling its
// conversation current when it was the one being commanded.
func (s *server) endAgentStream(stream *agentStream) {
	s.agentMu.Lock()
	defer s.agentMu.Unlock()
	delete(s.agentStreams, stream)
	if s.agentCurrent == stream.sessionID {
		s.agentCurrent = ""
	}
}

// stopAgentStreams ends every open stream; each one closes its session on the way
// out, which is what releases the agent's pending waits.
func (s *server) stopAgentStreams() {
	s.agentMu.Lock()
	streams := make([]*agentStream, 0, len(s.agentStreams))
	for stream := range s.agentStreams {
		streams = append(streams, stream)
	}
	s.agentStreams = map[*agentStream]struct{}{}
	s.agentCurrent = ""
	s.agentMu.Unlock()
	for _, stream := range streams {
		stream.cancel()
	}
}

// agentUnavailable applies the gates every command endpoint shares: a disabled
// surface, a method other than POST, and an origin that is not the viewer's own.
// It reports whether a response was already written.
func (s *server) agentUnavailable(w http.ResponseWriter, r *http.Request) bool {
	switch {
	case s.agentReason != "":
		writeErr(w, http.StatusForbidden, s.agentReason)
		return true
	case r.Method != http.MethodPost:
		writeErr(w, http.StatusMethodNotAllowed, errAgentMethod)
		return true
	case !agentOrigin(r):
		writeErr(w, http.StatusForbidden, errAgentOrigin)
		return true
	}
	return false
}

// activationMessage maps the bridge's typed refusals onto what the user can act on.
func activationMessage(err error) string {
	switch {
	case errors.Is(err, acpbridge.ErrStart):
		// The start's own refusal says what could not be run, which is what a reader has
		// to act on.
		return err.Error()
	case errors.Is(err, acpbridge.ErrNoCommand):
		return errAgentNoCommand
	case errors.Is(err, acpbridge.ErrDialTarget):
		return errAgentPath
	case errors.Is(err, acpbridge.ErrUnreachable):
		return errAgentUnreachable
	case errors.Is(err, acpbridge.ErrProtocolVersion):
		return errAgentVersion
	default:
		return errAgentHandshake
	}
}

// agentElicitationDecision is the past tense the card records for the protocol's action.
func agentElicitationDecision(action string) string {
	switch action {
	case acpbridge.ActionAccept:
		return acpbridge.DecisionAccepted
	case acpbridge.ActionDecline:
		return acpbridge.DecisionDeclined
	default:
		return acpbridge.DecisionCancelled
	}
}

// writeAgentFrame writes one SSE frame and reports whether the browser is still
// there; a stream that has gone away ends the response rather than the process.
func writeAgentFrame(w http.ResponseWriter, flusher http.Flusher, payload []byte) bool {
	if _, err := fmt.Fprintf(w, "data: %s\n\n", payload); err != nil {
		return false
	}
	flusher.Flush()
	return true
}

// pushLatest hands the newest state to the writer, replacing one it has not taken
// yet: the payload is the whole thread, so the newer state makes the older
// redundant rather than lost.
func pushLatest(out chan []byte, payload []byte) {
	select {
	case out <- payload:
		return
	default:
	}
	select {
	case <-out:
	default:
	}
	select {
	case out <- payload:
	default:
	}
}

// limitedBody reads a bounded request body.
func limitedBody(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	var envelope json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, agentBodyLimit)).Decode(&envelope); err != nil {
		return nil, err
	}
	return envelope, nil
}

// agentOrigin is the agent endpoints' origin rule, and it is deliberately stricter
// than `sameOrigin` (the document-state endpoint's): that one allows a request with
// no Origin at all, because a local non-browser client is the legitimate caller
// there, while the bridge's only intended caller is the panel in the user's own
// page. So a missing Origin is refused here as firmly as a foreign one, and a
// cross-site fetch marker is refused even when the header agrees. Both gates first
// require a loopback request Host, so a foreign Host cannot be made same-origin by
// a matching Origin or a same-origin fetch marker.
func agentOrigin(r *http.Request) bool {
	if !requestHostIsLoopback(r) {
		return false
	}
	site := r.Header.Get("Sec-Fetch-Site")
	if site == "cross-site" || site == "same-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		// A browser may omit Origin on a same-origin request, and `Sec-Fetch-Site` is
		// the one header a page cannot set from script: `same-origin` is proof the
		// request came from this viewer's own page, and any other site would have sent
		// `cross-site` or a foreign Origin.
		return site == "same-origin"
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Host == "" {
		return false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return false
	}
	return parsed.Host == r.Host
}

// enableAgent turns the surface on for a loopback bind and records why it is off
// otherwise, mirroring decision 0027's rule for document editing. The declaration
// the project carries is read here and logged once, so a reader can see what a
// start will run, and on which model, before asking for one; whether the command
// resolves is the start's business, because that is where a reader asked.
func (s *server) enableAgent(host string) {
	s.delegationReadOnly = isLoopbackHost(host)
	if !isLoopbackHost(host) {
		s.agentReason = errAgentDisabled
		slog.Info("sdtviewer: agent bridge disabled", "reason", "non-loopback bind host", "host", host)
		return
	}
	declared := loadViewerConfig(s.root)
	s.agentCommand, s.agentModels = declared.agentCommand(), declared.agentModels()
	s.coordinatorRoles = declared.delegationRoles()
	s.agentCoordinatorNotifications = declared.Agent.CoordinatorNotifications
	s.coordinatorStore = delegation.NewOrchestrationStore(s.root)
	s.agentBinding = newAgentBindingStore(s.root)
	s.coordinatorHandoff = newCoordinatorHandoffHub(s)
	// The project broker owns the declared ACP process. The local bridge remains
	// available only for tests that exercise the viewer-side protocol handlers.
	s.agent = acpbridge.New(acpbridge.Options{
		Root: s.root, Version: version, Models: s.agentModels,
		SessionMCPServers: s.coordinatorHandoff.tools,
	})
	// One subscription per bridge: a posture change is fanned out to every stream
	// this viewer holds, and the bridge stays transport-agnostic.
	s.agent.ListenStatus(s.broadcastAgentStatus)
	// The wire log is the project's declaration and nothing else: a path that
	// cannot be used turns the capture off with one sentence and leaves the agent
	// running, because a reader debugging a conversation must not lose the
	// conversation to the instrument.
	if raw := declared.agentLog(); raw != "" && s.agentBrokerBootstrap != nil {
		sink, err := newAgentTraceSink(s.root, raw)
		if err != nil {
			s.agentLogReason = "the agent wire log is off: " + err.Error()
			slog.Warn("sdtviewer: agent wire log refused", "path", raw, "err", err)
		} else {
			s.agentTrace = sink
			s.agent.SetTrace(sink)
			slog.Info("sdtviewer: agent wire log on", "path", raw)
		}
	}
	if self, err := os.Executable(); err == nil {
		s.self = self
	}
	if len(s.agentCommand) == 0 {
		slog.Info("sdtviewer: agent bridge available", "root", s.root, "agent", "none configured")
		return
	}
	slog.Info("sdtviewer: agent bridge available", "root", s.root,
		"agent", strings.Join(s.agentCommand, " "), "models", strings.Join(s.agentModels, ", "))
}
