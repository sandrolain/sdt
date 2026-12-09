//go:build unix

package agentcli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/acpfixture"
	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
)

const agentRuntimeFixtureEnv = "SDT_AGENT_RUNTIME_FIXTURE_SCRIPT"

func TestACPAgentRuntimeFixtureHelper(t *testing.T) {
	script := acpfixture.Script(os.Getenv(agentRuntimeFixtureEnv))
	if script == "" {
		t.Skip("fixture helper only runs in the spawned ACP process")
	}
	if err := acpfixture.Serve(os.Stdin, os.Stdout, script); err != nil {
		t.Fatalf("serve ACP fixture: %v", err)
	}
}

func TestAgentIPCStartsRestrictedCoordinatorReporter(t *testing.T) {
	t.Setenv(agentRuntimeFixtureEnv, string(acpfixture.ScriptModels))
	root := t.TempDir()
	command := filepath.Join(root, "copilot")
	script := fmt.Sprintf("#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'GitHub Copilot CLI 1.0.118'; exit 0; fi\nexec %q -test.run=^TestACPAgentRuntimeFixtureHelper$\n", os.Args[0])
	if err := os.WriteFile(command, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	config := projectACPConfig{}
	config.Agent.Command = []string{command, "--acp"}
	config.Agent.CoordinatorNotifications = coordinatorReportProfile
	content, err := yaml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	api := newTaskAPI(root, delegation.NewOrchestrationStore(root), delegation.ProcessIdentity{})
	t.Cleanup(func() { _ = api.agent.close() })
	state, err := api.agent.activate(context.Background(), "")
	if err != nil || !state.Activated {
		t.Fatalf("activate agent: state=%+v err=%v", state, err)
	}
	body := fmt.Sprintf(`{"session_id":%q,"fact":"A result is ready."}`, state.Session)
	request := httptest.NewRequest(http.MethodPost, "/v1/agent/report", strings.NewReader(body))
	request.Header.Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
	response := httptest.NewRecorder()
	api.ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("Coordinator report status = %d, body %s", response.Code, response.Body.String())
	}
	var report coordinatorReportResult
	if err := json.Unmarshal(response.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if !report.Submitted || report.Error == "" {
		t.Fatalf("fixture report = %+v, want a submitted but unframed fixture reply", report)
	}
}

func TestAgentIPCControlsACPProcessAndSession(t *testing.T) {
	t.Setenv(agentRuntimeFixtureEnv, string(acpfixture.ScriptAnswer))
	root := t.TempDir()
	command := []string{os.Args[0], "-test.run=^TestACPAgentRuntimeFixtureHelper$"}
	config := projectACPConfig{}
	config.Agent.Command = command
	config.Agent.Model = "fixture/alternate"
	config.Agent.Log = ".sdt/tmp/agent-wire.jsonl"
	content, err := yaml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	api := newTaskAPI(root, delegation.NewOrchestrationStore(root), delegation.ProcessIdentity{})
	t.Cleanup(func() { _ = api.agent.close() })

	activate := httptest.NewRequest(http.MethodPost, "/v1/agent/activate", strings.NewReader(`{}`))
	activate.Header.Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
	activated := httptest.NewRecorder()
	api.ServeHTTP(activated, activate)
	if activated.Code != http.StatusOK {
		t.Fatalf("agent activation status = %d, body %s", activated.Code, activated.Body.String())
	}
	var state agentRuntimeState
	if err := json.Unmarshal(activated.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if !state.Activated || state.Session == "" || state.Model != "fixture/alternate" {
		t.Fatalf("activated state = %+v", state)
	}
	server := httptest.NewServer(api)
	defer server.Close()
	streamCtx, cancelStream := context.WithCancel(context.Background())
	streamRequest, err := http.NewRequestWithContext(streamCtx, http.MethodGet, server.URL+"/v1/agent/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	streamRequest.Header.Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
	streamResponse, err := http.DefaultClient.Do(streamRequest)
	if err != nil {
		cancelStream()
		t.Fatal(err)
	}
	if streamResponse.StatusCode != http.StatusOK {
		cancelStream()
		t.Fatalf("agent event stream status = %d", streamResponse.StatusCode)
	}
	streamLine, err := bufio.NewReader(streamResponse.Body).ReadString('\n')
	cancelStream()
	_ = streamResponse.Body.Close()
	if err != nil || !strings.Contains(streamLine, `"type":"state"`) {
		t.Fatalf("initial agent stream frame = %q, err %v", streamLine, err)
	}
	trace, err := os.ReadFile(filepath.Join(root, ".sdt", "tmp", "agent-wire.jsonl"))
	if err != nil || len(trace) == 0 {
		t.Fatalf("broker ACP wire trace missing: bytes=%d err=%v", len(trace), err)
	}

	commandBody := `{"type":"prompt","sessionId":"` + state.Session + `","text":"hello from IPC"}`
	commandRequest := httptest.NewRequest(http.MethodPost, "/v1/agent/command", strings.NewReader(commandBody))
	commandRequest.Header.Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
	commandResponse := httptest.NewRecorder()
	api.ServeHTTP(commandResponse, commandRequest)
	if commandResponse.Code != http.StatusOK {
		t.Fatalf("agent command status = %d, body %s", commandResponse.Code, commandResponse.Body.String())
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		bridge := api.agent.bridge
		session, ok := bridge.Session(state.Session)
		if ok {
			thread := session.State().Snapshot()
			if !thread.Running && len(thread.Messages) >= 2 {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("ACP fixture did not finish the prompt received over broker IPC")
}

func TestAgentRuntimeRejectsMissingCommand(t *testing.T) {
	runtime := newAgentRuntime(t.TempDir())
	state := runtime.state("")
	if state.Error == "" || state.Activated {
		t.Fatalf("state without project config = %+v", state)
	}
}

func TestAgentIPCProtocolHeaderRequiredForState(t *testing.T) {
	api := newTaskAPI(t.TempDir(), delegation.NewOrchestrationStore(t.TempDir()), delegation.ProcessIdentity{})
	request := httptest.NewRequest(http.MethodGet, "/v1/agent/state", nil)
	response := httptest.NewRecorder()
	api.ServeHTTP(response, request)
	if response.Code != http.StatusUpgradeRequired {
		t.Fatalf("missing protocol header status = %d, want %d", response.Code, http.StatusUpgradeRequired)
	}
}

func TestTaskMessageIPCExposesQueuedAndDeliveredSubagentStatus(t *testing.T) {
	root := t.TempDir()
	store := delegation.NewOrchestrationStore(root)
	if err := store.Create(delegation.Task{ID: "message-task", Role: "reviewer", Status: delegation.TaskRunning, Attempts: []delegation.Attempt{{ID: "attempt-1", Agent: "copilot", Status: "running"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("message-task", "attempt_started", "Attempt started", func(task *delegation.Task) error {
		task.Status = delegation.TaskRunning
		task.Attempts = []delegation.Attempt{{ID: "attempt-1", Agent: "copilot", Status: "running"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	api := newTaskAPI(root, store, delegation.ProcessIdentity{})
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-SDT-Protocol", fmt.Sprint(agentipc.ProtocolVersion))
		response := httptest.NewRecorder()
		api.ServeHTTP(response, req)
		return response
	}
	queued := call(http.MethodPost, "/v1/tasks/message-task/messages", `{"request_id":"message-request-1","to":"copilot","text":"Check this finding"}`)
	if queued.Code != http.StatusOK || !strings.Contains(queued.Body.String(), `"status":"queued"`) {
		t.Fatalf("queue task message = %d %s", queued.Code, queued.Body.String())
	}
	if err := store.SetMessageStatus("message-task", 1, delegation.TaskMessageDelivered, "acp-session-1", "subagent:message-task:attempt-1:acp-session-1", ""); err != nil {
		t.Fatal(err)
	}
	listed := call(http.MethodGet, "/v1/tasks/message-task/messages?as=principal", "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"status":"delivered"`) || !strings.Contains(listed.Body.String(), `"session_identity":"subagent:message-task:attempt-1:acp-session-1"`) {
		t.Fatalf("list task message state = %d %s", listed.Code, listed.Body.String())
	}
}
