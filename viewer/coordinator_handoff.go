package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sandrolain/sdt/internal/acpbridge"
	"github.com/sandrolain/sdt/internal/delegation"
)

const (
	coordinatorHandoffMode   = "--internal-coordinator-handoff"
	coordinatorHandoffSocket = "SDT_VIEWER_HANDOFF_SOCKET"
	coordinatorHandoffKey    = "SDT_VIEWER_HANDOFF_KEY"
	coordinatorHandoffBody   = 16 << 10
	coordinatorHandoffWait   = 10 * time.Second
)

type coordinatorHandoffInput struct {
	Intent string                               `json:"intent" jsonschema:"Brief statement of the requested delegated work"`
	Items  []delegation.CoordinatorDispatchItem `json:"items" jsonschema:"IDs and roles of pending items selected from the current approved plan phase"`
}

type coordinatorHandoffReceipt struct {
	EventID string `json:"event_id"`
	Status  string `json:"status"`
}

type coordinatorHandoffHub struct {
	server *server

	mu       sync.Mutex
	closed   bool
	bindings map[*acpbridge.Session]*coordinatorHandoffBinding
	nextChat string
}

type coordinatorHandoffBinding struct {
	chatID   string
	endpoint *coordinatorHandoffEndpoint
}

func newCoordinatorHandoffHub(s *server) *coordinatorHandoffHub {
	return &coordinatorHandoffHub{server: s, bindings: make(map[*acpbridge.Session]*coordinatorHandoffBinding)}
}

func (h *coordinatorHandoffHub) prepareChat(chatID string) {
	h.mu.Lock()
	h.nextChat = chatID
	h.mu.Unlock()
}

// tools assigns the chat before session/new and rotates its local capability
// whenever the provider process attaches again. Only the host holds the map
// from a provider tool to a logical chat.
func (h *coordinatorHandoffHub) tools(session *acpbridge.Session) []acp.McpServer {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || session.Context().Err() != nil {
		return nil
	}
	binding := h.bindings[session]
	if binding == nil {
		chatID := h.nextChat
		prepared := chatID != ""
		h.nextChat = ""
		if chatID == "" {
			chatID = delegation.CoordinatorChatMain
		}
		if !prepared && chatID == delegation.CoordinatorChatMain && h.server.agent != nil && h.server.agent.SessionID() != "" {
			chatID = "chat-" + rand.Text()
		}
		binding = &coordinatorHandoffBinding{chatID: chatID}
		h.bindings[session] = binding
		context.AfterFunc(session.Context(), func() { h.remove(session) })
	}
	binding.endpoint.close()
	binding.endpoint = nil
	if h.server.self == "" || len(h.server.coordinatorRoles) == 0 {
		return nil
	}
	endpoint, err := startCoordinatorHandoffEndpoint(h.server, session, binding.chatID)
	if err != nil {
		// Treat local transport failure as a disabled tool. The ordinary chat
		// still works and no socket path or credential is written to the log.
		slog.Warn("sdtviewer: coordinator handoff tool unavailable")
		return nil
	}
	binding.endpoint = endpoint
	return []acp.McpServer{{Stdio: &acp.McpServerStdio{
		Name:    "sdt-coordinator",
		Command: h.server.self,
		Args:    []string{coordinatorHandoffMode},
		Env: []acp.EnvVariable{
			{Name: coordinatorHandoffSocket, Value: endpoint.socket},
			{Name: coordinatorHandoffKey, Value: endpoint.key},
		},
	}}}
}

func (h *coordinatorHandoffHub) remove(session *acpbridge.Session) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if binding := h.bindings[session]; binding != nil {
		binding.endpoint.close()
		delete(h.bindings, session)
	}
}

func (h *coordinatorHandoffHub) close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for session, binding := range h.bindings {
		binding.endpoint.close()
		delete(h.bindings, session)
	}
}

func (s *server) coordinatorChatForSession(session *acpbridge.Session) string {
	h := s.coordinatorHandoff
	if h == nil || session == nil {
		return delegation.CoordinatorChatMain
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if binding := h.bindings[session]; binding != nil {
		return binding.chatID
	}
	return ""
}

func (s *server) coordinatorAgentChatID() string {
	if s.agent != nil {
		if session, ok := s.agent.Session(s.agent.SessionID()); ok {
			return s.coordinatorChatForSession(session)
		}
	}
	return delegation.CoordinatorChatMain
}

type coordinatorHandoffEndpoint struct {
	server   *server
	userTurn func(func(string) error) error
	chatID   string
	key      string
	socket   string
	dir      string
	listener net.Listener
	http     *http.Server
	ctx      context.Context
	cancel   context.CancelFunc
}

func startCoordinatorHandoffEndpoint(s *server, session *acpbridge.Session, chatID string) (*coordinatorHandoffEndpoint, error) {
	dir, err := os.MkdirTemp("", "sdt-handoff-")
	if err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		_ = os.Remove(dir) //nolint:errcheck // Best effort after binding failed.
		return nil, err
	}
	ctx, cancel := context.WithCancel(session.Context())
	endpoint := &coordinatorHandoffEndpoint{
		server: s, userTurn: session.WithUserTurn, chatID: chatID, key: rand.Text(), socket: socket, dir: dir,
		listener: listener, ctx: ctx, cancel: cancel,
	}
	endpoint.http = &http.Server{
		Handler:     http.HandlerFunc(endpoint.handle),
		ReadTimeout: coordinatorHandoffWait, WriteTimeout: coordinatorHandoffWait,
		IdleTimeout: coordinatorHandoffWait, MaxHeaderBytes: 4096,
	}
	go func() {
		if err := endpoint.http.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) && ctx.Err() == nil {
			slog.Warn("sdtviewer: coordinator handoff listener stopped")
		}
	}()
	return endpoint, nil
}

func (e *coordinatorHandoffEndpoint) close() {
	if e == nil {
		return
	}
	e.cancel()
	_ = e.http.Close()     //nolint:errcheck // Shutdown can race listener registration.
	_ = e.listener.Close() //nolint:errcheck // Already closed by http.Server in normal operation.
	_ = os.Remove(e.dir)   //nolint:errcheck // The Unix listener unlinks the socket.
}

func (e *coordinatorHandoffEndpoint) handle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || (r.URL.Path != "/handoff" && r.URL.Path != "/status") ||
		subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+e.key)) != 1 {
		writeErr(w, http.StatusForbidden, "coordinator handoff denied")
		return
	}
	if r.URL.Path == "/status" {
		e.handleStatus(w, r)
		return
	}
	var sourceTurnID string
	if err := e.userTurn(func(turnID string) error {
		sourceTurnID = turnID
		return nil
	}); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	var input coordinatorHandoffInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, coordinatorHandoffBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeErr(w, http.StatusBadRequest, "invalid coordinator handoff input")
		return
	}
	var receipt coordinatorHandoffReceipt
	err := e.userTurn(func(turnID string) error {
		if turnID != sourceTurnID || e.ctx.Err() != nil || r.Context().Err() != nil {
			return errors.New("coordinator handoff capability expired")
		}
		var err error
		receipt, err = e.server.enqueueAgentHandoff(e.chatID, turnID, input)
		return err
	})
	if err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, receipt)
}

func (s *server) enqueueAgentHandoff(chatID, turnID string, input coordinatorHandoffInput) (coordinatorHandoffReceipt, error) {
	scope, err := s.coordinatorScope()
	if err != nil {
		return coordinatorHandoffReceipt{}, errors.New("the approved plan scope is unavailable")
	}
	// A running viewer may still hold roles from startup. Revoked roles must
	// be refused even before the broker revalidates the frozen request.
	roles := loadViewerConfig(s.root).delegationRoles()
	for id, item := range scope.Items {
		item.Roles = slices.DeleteFunc(item.Roles, func(role string) bool { return !slices.Contains(roles, role) })
		scope.Items[id] = item
	}
	// A turn can submit one stable batch. Repetition reuses the event; a
	// second, conflicting selection in the same turn cannot double-dispatch.
	slices.SortFunc(input.Items, func(a, b delegation.CoordinatorDispatchItem) int {
		return strings.Compare(a.WorkID, b.WorkID)
	})
	store := s.coordinatorStoreForRequest()
	conversation, err := ensureCoordinatorConversation(store)
	if err != nil {
		return coordinatorHandoffReceipt{}, errors.New("could not initialize the coordinator inbox")
	}
	event, err := store.EnqueueCoordinatorHandoff(conversation.ID, delegation.CoordinatorHandoffRequest{
		RequestID: turnID, SourceChatID: chatID, SourceMessageID: turnID, Intent: input.Intent, Items: input.Items,
	}, scope)
	if err != nil {
		return coordinatorHandoffReceipt{}, err
	}
	return coordinatorHandoffReceipt{EventID: event.ID, Status: event.Status}, nil
}

// runCoordinatorHandoffMCP is the stdio process the host declares to ACP. It
// has no project configuration and can only call its private Unix endpoint.
func runCoordinatorHandoffMCP(ctx context.Context) error {
	socket, key := os.Getenv(coordinatorHandoffSocket), os.Getenv(coordinatorHandoffKey)
	if !filepath.IsAbs(socket) || key == "" {
		return errors.New("the viewer did not supply a coordinator handoff capability")
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: coordinatorHandoffWait}
	return coordinatorHandoffMCPServer(client, key).Run(ctx, &mcp.StdioTransport{})
}

func coordinatorHandoffMCPServer(client *http.Client, key string) *mcp.Server {
	service := mcp.NewServer(&mcp.Implementation{Name: "sdt-coordinator", Version: version}, nil)
	mcp.AddTool(service, &mcp.Tool{
		Name:        "handoff",
		Description: "Queue an explicit user request for the project coordinator. Select existing unchecked work IDs and their approved roles from the active plan phase. Submit all requested items in one call. The receipt only confirms that work was queued.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input coordinatorHandoffInput) (*mcp.CallToolResult, coordinatorHandoffReceipt, error) {
		receipt, err := sendCoordinatorHandoff(ctx, client, key, input)
		return nil, receipt, err
	})
	mcp.AddTool(service, &mcp.Tool{
		Name:        "coordinator_status",
		Description: "Read bounded task outcomes and pending decision state for this chat. References outside this chat are unavailable. For one task, include_result may explicitly request its latest result artifact, capped at 4 KiB and treated as untrusted task data. This tool cannot approve, reject, or dispatch work.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input coordinatorStatusInput) (*mcp.CallToolResult, coordinatorStatusResponse, error) {
		response, err := sendCoordinatorStatus(ctx, client, key, input)
		return nil, response, err
	})
	return service
}

func sendCoordinatorHandoff(ctx context.Context, client *http.Client, key string, input coordinatorHandoffInput) (coordinatorHandoffReceipt, error) {
	var receipt coordinatorHandoffReceipt
	payload, err := json.Marshal(input)
	if err != nil {
		return receipt, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/handoff", strings.NewReader(string(payload)))
	if err != nil {
		return receipt, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return receipt, errors.New("the viewer's coordinator handoff endpoint is unavailable")
	}
	defer res.Body.Close() //nolint:errcheck // Nothing can recover a response already read.
	decoder := json.NewDecoder(io.LimitReader(res.Body, coordinatorHandoffBody))
	if res.StatusCode != http.StatusOK {
		var reply struct {
			Error string `json:"error"`
		}
		if decoder.Decode(&reply) == nil && reply.Error != "" {
			return receipt, errors.New(reply.Error)
		}
		return receipt, fmt.Errorf("coordinator handoff refused (%d)", res.StatusCode)
	}
	err = decoder.Decode(&receipt)
	return receipt, err
}
