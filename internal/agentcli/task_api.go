//go:build unix

package agentcli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/sandrolain/sdt/internal/projectconfig"
)

type taskAPI struct {
	root     string
	store    *delegation.Store
	identity delegation.ProcessIdentity
	agent    *agentRuntime
	handler  http.Handler
}

func newTaskAPI(root string, store *delegation.Store, identity delegation.ProcessIdentity) *taskAPI {
	api := &taskAPI{root: root, store: store, identity: identity, agent: newAgentRuntime(root)}
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/health", api.handleHealth)
	mux.HandleFunc("/v1/status", api.handleStatus)
	mux.HandleFunc("/v1/snapshot", api.handleSnapshot)
	mux.HandleFunc("/v1/events", api.handleEvents)
	mux.HandleFunc("/v1/tasks/start", api.handleTaskStart)
	mux.HandleFunc("/v1/tasks/", api.handleTaskMessages)
	mux.HandleFunc("/v1/task-sets/approve", api.handleTaskSetApprove)
	mux.HandleFunc("/v1/requests/cancel", api.handleCancelRequest)
	mux.HandleFunc("/v1/requests/", api.handleRequestReceipt)
	mux.HandleFunc("/v1/config/reload", api.handleConfigReload)
	mux.HandleFunc("/v1/agent/state", api.handleAgentState)
	mux.HandleFunc("/v1/agent/activate", api.handleAgentActivate)
	mux.HandleFunc("/v1/agent/deactivate", api.handleAgentDeactivate)
	mux.HandleFunc("/v1/agent/new-chat", api.handleAgentNewChat)
	mux.HandleFunc("/v1/agent/command", api.handleAgentCommand)
	mux.HandleFunc("/v1/agent/events", api.handleAgentEvents)
	mux.HandleFunc("/v1/agent/report", api.handleAgentReport)
	api.handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
		if r.Header.Get("X-SDT-Protocol") != fmt.Sprint(agentipc.ProtocolVersion) {
			http.Error(w, "unsupported SDT IPC protocol", http.StatusUpgradeRequired)
			return
		}
		mux.ServeHTTP(w, r)
	})
	return api
}

func (api taskAPI) handleTaskMessages(w http.ResponseWriter, r *http.Request) {
	const suffix = "/messages"
	path := strings.TrimPrefix(r.URL.Path, "/v1/tasks/")
	if !strings.HasSuffix(path, suffix) {
		http.NotFound(w, r)
		return
	}
	taskID := strings.TrimSuffix(path, suffix)
	if taskID == "" || strings.Contains(taskID, "/") {
		http.NotFound(w, r)
		return
	}
	switch r.Method {
	case http.MethodGet:
		participant := r.URL.Query().Get("as")
		if participant == "" {
			participant = "principal"
		}
		messages, err := api.store.ListMessages(taskID, participant)
		if err != nil {
			http.Error(w, "task messages unavailable", http.StatusNotFound)
			return
		}
		writeBrokerIPCJSON(w, messages)
	case http.MethodPost:
		var request struct {
			RequestID string `json:"request_id"`
			To        string `json:"to"`
			Text      string `json:"text"`
			Artifact  string `json:"artifact,omitempty"`
		}
		if err := decodeIPCRequest(w, r, &request); err != nil {
			http.Error(w, "invalid task message", http.StatusBadRequest)
			return
		}
		task, err := api.store.Read(taskID)
		if err != nil {
			http.Error(w, "task not found", http.StatusNotFound)
			return
		}
		if request.To != "principal" && task.Status != delegation.TaskRunning {
			http.Error(w, "subagent messages can only be queued while the task is running", http.StatusConflict)
			return
		}
		message, err := api.store.SendMessageWithID(taskID, request.RequestID, "principal", request.To, request.Text, request.Artifact)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeBrokerIPCJSON(w, message)
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (api *taskAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) { api.handler.ServeHTTP(w, r) }

func (api taskAPI) handleConfigReload(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	var request struct {
		RequestID string `json:"request_id"`
	}
	if err := decodeIPCRequest(w, r, &request); err != nil {
		http.Error(w, "invalid configuration reload request", http.StatusBadRequest)
		return
	}
	var receipt delegation.RequestReceipt
	err := api.store.WithRequestLock(request.RequestID, func() error {
		current, _, err := api.store.BeginRequest(request.RequestID, "config.reload", []byte("{}"))
		if err != nil {
			return err
		}
		if current.Status == delegation.RequestComplete {
			receipt = current
			return nil
		}
		candidate, err := loadAgentConfigCandidate(api.root)
		if err != nil {
			return err
		}
		active, err := api.store.ActivateConfig(candidate)
		if err != nil {
			return err
		}
		result, err := json.Marshal(struct {
			Revision    uint64    `json:"revision"`
			Digest      string    `json:"digest"`
			ActivatedAt time.Time `json:"activated_at"`
		}{Revision: active.Revision, Digest: active.Digest, ActivatedAt: active.ActivatedAt})
		if err != nil {
			return err
		}
		receipt, err = api.store.CompleteRequest(request.RequestID, result)
		return err
	})
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, delegation.ErrInvalidRequest) {
			status = http.StatusBadRequest
		} else if errors.Is(err, delegation.ErrRequestConflict) {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeBrokerIPCJSON(w, receipt)
}

func loadAgentConfigCandidate(root string) ([]byte, error) {
	var cfg struct {
		Agent struct {
			Command []string `json:"command" yaml:"command"`
		} `json:"agent" yaml:"agent"`
		Delegation agentconfig.DelegationConfig `json:"delegation" yaml:"delegation"`
	}
	if err := projectconfig.Load(root, &cfg); err != nil {
		return nil, err
	}
	if err := agentconfig.ValidateDelegation(cfg.Delegation); err != nil {
		return nil, err
	}
	commands := make([][]string, 0, len(cfg.Delegation.Agents)+1)
	if len(cfg.Agent.Command) > 0 {
		commands = append(commands, cfg.Agent.Command)
	}
	for _, candidate := range cfg.Delegation.Agents {
		commands = append(commands, candidate.Command)
	}
	for _, command := range commands {
		if _, err := exec.LookPath(command[0]); err != nil {
			return nil, fmt.Errorf("configured agent executable %q is unavailable: %w", command[0], err)
		}
	}
	return json.Marshal(cfg)
}

func decodeIPCRequest(w http.ResponseWriter, r *http.Request, target any) error {
	return decodeIPCRequestLimit(w, r, target, 64*1024)
}

func decodeIPCRequestLimit(w http.ResponseWriter, r *http.Request, target any, maxBytes int64) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return fmt.Errorf("request must contain one JSON object")
	}
	return nil
}

func (api taskAPI) handleHealth(w http.ResponseWriter, r *http.Request) {
	if requireMethod(w, r, http.MethodGet) {
		writeBrokerIPCJSON(w, struct {
			Protocol int `json:"protocol"`
		}{Protocol: agentipc.ProtocolVersion})
	}
}

func (api taskAPI) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	state, err := api.store.ReadBrokerState()
	if err != nil {
		http.Error(w, "broker state unavailable", http.StatusInternalServerError)
		return
	}
	writeBrokerIPCJSON(w, brokerStatusView{Running: state.Worker != nil && state.Worker.StartToken == api.identity.StartToken, Worker: state.Worker, StartedAt: state.StartedAt, ObservedAt: state.ObservedAt, Attention: state.Attention})
}

func (api taskAPI) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	snapshot, err := api.store.TaskSnapshot()
	if err != nil {
		http.Error(w, "task snapshot unavailable", http.StatusInternalServerError)
		return
	}
	writeBrokerIPCJSON(w, snapshot)
}

func (api taskAPI) handleEvents(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	after, err := parseEventQuery(r, "after", 0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	limit, err := parseEventQuery(r, "limit", 500)
	if err != nil || limit < 1 || limit > 1000 {
		http.Error(w, "limit must be between 1 and 1000", http.StatusBadRequest)
		return
	}
	page, err := api.store.TaskEventsAfter(after, int(limit))
	if err != nil {
		http.Error(w, "task events unavailable", http.StatusInternalServerError)
		return
	}
	writeBrokerIPCJSON(w, page)
}

func (api taskAPI) handleCancelRequest(w http.ResponseWriter, r *http.Request) {
	if requireMethod(w, r, http.MethodPost) {
		cancelTaskRequest(w, r, api.store)
	}
}

func (api taskAPI) handleRequestReceipt(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodGet) {
		return
	}
	id := strings.TrimPrefix(r.URL.Path, "/v1/requests/")
	if id == "" || strings.Contains(id, "/") {
		http.Error(w, "invalid request ID", http.StatusBadRequest)
		return
	}
	receipt, err := api.store.RequestReceipt(id)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "request receipt not found", http.StatusNotFound)
		} else {
			http.Error(w, err.Error(), http.StatusBadRequest)
		}
		return
	}
	writeBrokerIPCJSON(w, receipt)
}

func cancelTaskRequest(w http.ResponseWriter, r *http.Request, store *delegation.Store) {
	var request struct {
		RequestID string `json:"request_id"`
		TaskID    string `json:"task_id"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "invalid cancellation request", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "request must contain one JSON object", http.StatusBadRequest)
		return
	}
	payload, err := json.Marshal(struct {
		TaskID string `json:"task_id"`
	}{TaskID: request.TaskID})
	if err != nil {
		http.Error(w, "could not encode cancellation request", http.StatusInternalServerError)
		return
	}
	var receipt delegation.RequestReceipt
	err = store.WithRequestLock(request.RequestID, func() error {
		_, receiptErr := store.RequestReceipt(request.RequestID)
		if os.IsNotExist(receiptErr) {
			if _, err := store.Read(request.TaskID); err != nil {
				return err
			}
		} else if receiptErr != nil {
			return receiptErr
		}
		current, _, err := store.BeginRequest(request.RequestID, "task.cancel", payload)
		if err != nil {
			return err
		}
		if current.Status == delegation.RequestComplete {
			receipt = current
			return nil
		}
		task, err := store.Read(request.TaskID)
		if err != nil {
			return err
		}
		if task.Status != delegation.TaskCancelled {
			cancelCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			err = store.Cancel(cancelCtx, request.TaskID)
			cancel()
			if err != nil {
				return err
			}
		}
		result, err := json.Marshal(struct {
			TaskID string                `json:"task_id"`
			Status delegation.TaskStatus `json:"status"`
		}{TaskID: request.TaskID, Status: delegation.TaskCancelled})
		if err != nil {
			return err
		}
		receipt, err = store.CompleteRequest(request.RequestID, result)
		return err
	})
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, delegation.ErrRequestConflict) {
			status = http.StatusConflict
		} else if errors.Is(err, delegation.ErrInvalidRequest) {
			status = http.StatusBadRequest
		} else if errors.Is(err, delegation.ErrTaskNotFound) || os.IsNotExist(err) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	writeBrokerIPCJSON(w, receipt)
}

func parseEventQuery(r *http.Request, key string, fallback uint64) (uint64, error) {
	raw := r.URL.Query().Get(key)
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("%s must be an unsigned integer", key)
	}
	return value, nil
}

func requireMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method == method {
		return true
	}
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

func writeBrokerIPCJSON(w http.ResponseWriter, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
	_ = json.NewEncoder(w).Encode(value) //nolint:errcheck // a disconnected IPC client cannot receive the response
}
