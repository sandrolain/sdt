//go:build unix

package agentcli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/acpbridge"
	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

func TestCoordinatorScheduleValidationOccurrenceAndMatching(t *testing.T) {
	due := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	schedule := coordinatorSchedule{ID: "daily_review", Plan: "context/plan/current.md", Phase: "review", WorkID: "item-1", Role: "reviewer", DueAt: due.Format(time.RFC3339), Every: "1h", Expires: due.Add(5 * time.Hour).Format(time.RFC3339)}
	parsed, every, expires, err := validateCoordinatorSchedule(schedule)
	if err != nil || !parsed.Equal(due) || every != time.Hour || !expires.Equal(due.Add(5*time.Hour)) {
		t.Fatalf("schedule validation = %v, %s, %v, %v", parsed, every, expires, err)
	}
	for _, edit := range []func(*coordinatorSchedule){
		func(s *coordinatorSchedule) { s.ID = "bad id" },
		func(s *coordinatorSchedule) { s.Plan = "../outside" },
		func(s *coordinatorSchedule) { s.Role = "unknown-role" },
		func(s *coordinatorSchedule) { s.DueAt = "yesterday" },
		func(s *coordinatorSchedule) { s.Every = "0s" },
		func(s *coordinatorSchedule) { s.Expires = due.Add(-time.Second).Format(time.RFC3339) },
	} {
		candidate := schedule
		edit(&candidate)
		if _, _, _, err := validateCoordinatorSchedule(candidate); err == nil {
			t.Errorf("invalid schedule accepted: %+v", candidate)
		}
	}
	if _, _, _, err := coordinatorScheduleOccurrence(due, due, time.Hour, time.Time{}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, skipped, dueNow, err := coordinatorScheduleOccurrence(due.Add(4*time.Hour), due, time.Hour, time.Time{}, due.Add(time.Hour)); err != nil || !dueNow || skipped != 2 {
		t.Fatalf("recurring occurrence skipped=%d due=%v err=%v", skipped, dueNow, err)
	}
	if _, _, ok, err := coordinatorScheduleOccurrence(due.Add(time.Hour), due, time.Hour, due.Add(30*time.Minute), time.Time{}); err != nil || ok {
		t.Fatalf("expired occurrence due=%v err=%v", ok, err)
	}
	if _, _, ok, err := coordinatorScheduleOccurrence(due, due, 0, time.Time{}, due); err != nil || ok {
		t.Fatalf("one-shot duplicate occurrence due=%v err=%v", ok, err)
	}
	if _, err := coordinatorDurationCount(-time.Second); err == nil {
		t.Fatal("negative occurrence count accepted")
	}
	if coordinatorScheduleEventID(schedule.ID, due) == coordinatorScheduleEventID(schedule.ID, due.Add(time.Second)) {
		t.Fatal("schedule event identity did not bind the occurrence")
	}
	if _, ok := activeCoordinatorSchedule([]coordinatorSchedule{schedule}, schedule.ID); !ok {
		t.Fatal("unique active schedule not found")
	}
	if _, ok := activeCoordinatorSchedule([]coordinatorSchedule{schedule, schedule}, schedule.ID); ok {
		t.Fatal("ambiguous active schedule accepted")
	}
	if coordinatorScheduleMatchesEvent(schedule, delegation.CoordinatorEvent{ScheduleID: schedule.ID, OccurrenceAt: due.Add(time.Hour), Payload: schedulePayload(t, schedule)}, due.Add(2*time.Hour)) == false {
		t.Fatal("matching scheduled event rejected")
	}
	if coordinatorScheduleMatchesEvent(schedule, delegation.CoordinatorEvent{ScheduleID: schedule.ID, OccurrenceAt: due.Add(30 * time.Minute), Payload: schedulePayload(t, schedule)}, due.Add(time.Hour)) {
		t.Fatal("off-cadence scheduled event accepted")
	}
}

func TestTaskAPIValidatesProtocolMethodsAndMalformedRequests(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(root+"/.sdt.yaml", []byte("project: test\ngroup: test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := delegation.NewOrchestrationStore(root)
	api := newTaskAPI(root, store, delegation.ProcessIdentity{PID: 1, GroupID: 1, StartToken: "owner"})
	tests := []struct {
		name, method, path, body string
		protocol                 bool
		status                   int
	}{
		{"protocol required", http.MethodGet, "/v1/health", "", false, http.StatusUpgradeRequired},
		{"health", http.MethodGet, "/v1/health", "", true, http.StatusOK},
		{"status method", http.MethodPost, "/v1/status", "", true, http.StatusMethodNotAllowed},
		{"status", http.MethodGet, "/v1/status", "", true, http.StatusOK},
		{"snapshot", http.MethodGet, "/v1/snapshot", "", true, http.StatusOK},
		{"events malformed cursor", http.MethodGet, "/v1/events?after=bad", "", true, http.StatusBadRequest},
		{"events invalid limit", http.MethodGet, "/v1/events?limit=1001", "", true, http.StatusBadRequest},
		{"events page", http.MethodGet, "/v1/events?after=0&limit=10", "", true, http.StatusOK},
		{"task start malformed", http.MethodPost, "/v1/tasks/start", "{", true, http.StatusBadRequest},
		{"task message missing suffix", http.MethodGet, "/v1/tasks/task-1", "", true, http.StatusNotFound},
		{"task message malformed", http.MethodPost, "/v1/tasks/task-1/messages", "{", true, http.StatusBadRequest},
		{"task message unknown task", http.MethodGet, "/v1/tasks/missing/messages", "", true, http.StatusNotFound},
		{"task message unsupported method", http.MethodPut, "/v1/tasks/task-1/messages", "", true, http.StatusMethodNotAllowed},
		{"task set malformed", http.MethodPost, "/v1/task-sets/approve", "{", true, http.StatusBadRequest},
		{"cancel malformed", http.MethodPost, "/v1/requests/cancel", "{", true, http.StatusBadRequest},
		{"receipt missing", http.MethodGet, "/v1/requests/missing", "", true, http.StatusNotFound},
		{"config reload malformed", http.MethodPost, "/v1/config/reload", "{", true, http.StatusBadRequest},
		{"config reload", http.MethodPost, "/v1/config/reload", `{"request_id":"reload-1"}`, true, http.StatusOK},
		{"agent state method", http.MethodPost, "/v1/agent/state", "", true, http.StatusMethodNotAllowed},
		{"agent activate malformed", http.MethodPost, "/v1/agent/activate", "{", true, http.StatusBadRequest},
		{"agent deactivate method", http.MethodGet, "/v1/agent/deactivate", "", true, http.StatusMethodNotAllowed},
		{"agent new chat method", http.MethodGet, "/v1/agent/new-chat", "", true, http.StatusMethodNotAllowed},
		{"agent command malformed", http.MethodPost, "/v1/agent/command", "{", true, http.StatusBadRequest},
		{"agent report malformed", http.MethodPost, "/v1/agent/report", "{", true, http.StatusBadRequest},
		{"agent events not activated", http.MethodGet, "/v1/agent/events", "", true, http.StatusConflict},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			if test.protocol {
				request.Header.Set("X-SDT-Protocol", "1")
			}
			response := httptest.NewRecorder()
			api.ServeHTTP(response, request)
			if response.Code != test.status {
				t.Fatalf("HTTP status = %d, want %d; body=%s", response.Code, test.status, response.Body.String())
			}
		})
	}
	for range 2 {
		request := httptest.NewRequest(http.MethodPost, "/v1/config/reload", strings.NewReader(`{"request_id":"reload-replay"}`))
		request.Header.Set("X-SDT-Protocol", "1")
		response := httptest.NewRecorder()
		api.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Fatalf("idempotent reload status=%d body=%s", response.Code, response.Body.String())
		}
	}
	start := httptest.NewRequest(http.MethodPost, "/v1/tasks/start", strings.NewReader(`{"request_id":"start-1","task_id":"task-1","role":"reviewer","brief":"Review"}`))
	start.Header.Set("X-SDT-Protocol", "1")
	startResponse := httptest.NewRecorder()
	api.ServeHTTP(startResponse, start)
	if startResponse.Code != http.StatusBadRequest {
		t.Fatalf("task start without configured role status=%d body=%s", startResponse.Code, startResponse.Body.String())
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("API store root disappeared: %v", err)
	}
}

func TestOfflineTaskReadersAndDecisionCommands(t *testing.T) {
	rootDir := t.TempDir()
	if err := os.WriteFile(rootDir+"/.sdt.yaml", []byte("project: test\ngroup: test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(rootDir)
	for _, test := range []struct {
		args []string
		want string
		fail bool
	}{
		{[]string{"task", "list"}, "", false},
		{[]string{"task", "inbox", "list"}, "No task decisions are pending.", false},
		{[]string{"task", "availability", "list"}, "", false},
		{[]string{"task", "status", "missing"}, "", true},
		{[]string{"task", "result", "missing"}, "", true},
		{[]string{"task", "permissions", "list", "missing"}, "", true},
		{[]string{"task", "message", "list", "missing"}, "", true},
		{[]string{"task", "message", "send", "missing", "--from", "principal", "--to", "reviewer", "--text", "hello"}, "", true},
		{[]string{"task", "fail", "missing"}, "--reason is required", true},
		{[]string{"task", "discard", "missing"}, "--reason is required", true},
		{[]string{"task", "wait", "missing", "--timeout", "0s"}, "--timeout must be positive", true},
		{[]string{"task", "availability", "reset", "unknown"}, "", true},
		{[]string{"task", "events", "list"}, "", false},
	} {
		command := NewRootCmd()
		command.PersistentPreRunE = nil
		command.SetArgs(test.args)
		var output bytes.Buffer
		command.SetOut(&output)
		command.SetErr(&bytes.Buffer{})
		err := command.Execute()
		if (err != nil) != test.fail || (test.want != "" && !strings.Contains(output.String()+fmt.Sprint(err), test.want)) {
			t.Fatalf("args=%v output=%q error=%v", test.args, output.String(), err)
		}
	}
}

func TestTaskSetImportValidatesAndRendersFrozenSnapshot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(root+"/.sdt.yaml", []byte("project: test\ngroup: test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(root)
	content := []byte("plan body")
	digest := sha256.Sum256(content)
	file := agentconfig.PlanSnapshotFile{Path: "context/plan/current.md", SHA256: hex.EncodeToString(digest[:]), Content: content}
	snapshot := agentconfig.PlanSnapshot{
		SchemaVersion: agentconfig.PlanSnapshotSchemaVersion,
		Source:        agentconfig.PlanSnapshotSource{Project: "test", Group: "test", Plan: file.Path},
		Files:         []agentconfig.PlanSnapshotFile{file},
		Items: []agentconfig.PlanSnapshotItem{{
			ID: agentconfig.PlanSnapshotItemID("test", "test", file.Path, "c1"), Source: file.Path,
			ChecklistID: "c1", Text: "Implement the tested behavior", Status: "todo",
		}},
	}
	snapshot.Source.Revision = agentconfig.PlanSnapshotRevision("test", "test", file.Path, snapshot.Files)
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root+"/context/plan", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root+"/context/plan/snapshot.json", data, 0o600); err != nil {
		t.Fatal(err)
	}
	command := NewTaskSetCommand()
	command.PersistentFlags().String("format", formatJSON, "format")
	command.SetArgs([]string{"import", "--file", "context/plan/snapshot.json", "--role", "reviewer", "--capability", "test", "--max-parallel", "1", "--max-attempts", "2", "--max-duration", "1m"})
	var output bytes.Buffer
	command.SetOut(&output)
	if err := command.Execute(); err != nil {
		t.Fatalf("valid plan snapshot import: %v", err)
	}
	if !strings.Contains(output.String(), "Implement the tested behavior") || !strings.Contains(output.String(), "reviewer") {
		t.Fatalf("import output = %s", output.String())
	}
	command = NewTaskSetCommand()
	command.PersistentFlags().String("format", formatJSON, "format")
	command.SetArgs([]string{"import", "--file", "../outside", "--role", "reviewer", "--max-parallel", "1", "--max-attempts", "1", "--max-duration", "1m"})
	if err := command.Execute(); err == nil {
		t.Fatal("escaping snapshot input was accepted")
	}
}

func TestTaskReferenceSnapshotsAndTaskStartHelpers(t *testing.T) {
	project := t.TempDir()
	workspace := t.TempDir()
	if err := os.MkdirAll(project+"/docs", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(project+"/docs/review.md", []byte("review target"), 0o600); err != nil {
		t.Fatal(err)
	}
	target, model, references, err := prepareTaskReferenceInputs(project, []string{"docs/review.md", "docs/./review.md"}, "docs/review.md", "author-model")
	if err != nil || target != "docs/review.md" || model != "author-model" || len(references) != 1 {
		t.Fatalf("prepared references=%v target=%q model=%q err=%v", references, target, model, err)
	}
	snapshots, err := materializeTaskReferences(project, workspace, references)
	if err != nil || len(snapshots) != 1 || snapshots[0].SHA256 == "" {
		t.Fatalf("materialized reference snapshots=%+v err=%v", snapshots, err)
	}
	copy, err := os.ReadFile(workspace + "/" + filepath.FromSlash(snapshots[0].WorkspacePath))
	if err != nil || string(copy) != "review target" {
		t.Fatalf("copied reference=%q err=%v", copy, err)
	}
	if taskReviewEvidence(snapshots, target, model) == nil || taskReviewEvidence(snapshots, "missing", model) != nil {
		t.Fatal("review evidence target matching failed")
	}
	for _, input := range []struct {
		refs          []string
		target, model string
	}{
		{nil, "docs/review.md", ""},
		{[]string{"../outside"}, "", ""},
		{nil, "docs/review.md", "bad\nmodel"},
		{nil, "missing.md", "author"},
	} {
		if _, _, _, err := prepareTaskReferenceInputs(project, input.refs, input.target, input.model); err == nil {
			t.Errorf("invalid review inputs accepted: %+v", input)
		}
	}
	if _, err := materializeTaskReferences(project, workspace, []string{"missing.md"}); err == nil {
		t.Fatal("missing reference accepted")
	}
	if clean, err := cleanTaskReference("docs/../docs/review.md"); err != nil || clean != "docs/review.md" {
		t.Fatalf("clean reference=%q err=%v", clean, err)
	}

	cfg := agentconfig.DelegationConfig{MaxAttempts: 4, MaxDuration: "10m"}
	if err := applyTaskSetConfig(&cfg, taskStartRequest{TaskSetLimits: &agentconfig.TaskSetLimits{MaxAttempts: 2, MaxDuration: "1m"}}); err != nil || cfg.MaxAttempts != 2 || cfg.MaxDuration != "1m0s" {
		t.Fatalf("task-set limits config=%+v err=%v", cfg, err)
	}
	candidate := agentconfig.DelegationAgentConfig{Name: "worker", Roles: []string{"reviewer"}, Capabilities: []string{"read", "test"}}
	selected, err := selectTaskAgent(agentconfig.DelegationConfig{Agents: []agentconfig.DelegationAgentConfig{candidate}}, "reviewer", []string{"read"})
	if err != nil || selected.Name != candidate.Name {
		t.Fatalf("agent selection = %+v, %v", selected, err)
	}
	if _, err := selectTaskAgent(agentconfig.DelegationConfig{Agents: []agentconfig.DelegationAgentConfig{candidate}}, "backend", nil); err == nil {
		t.Fatal("agent without requested role selected")
	}
	brief := renderTaskStartBrief(taskStartRequest{TaskID: "task-1", Brief: "Review", Role: "reviewer", Plan: "context/plan/current.md", Phase: "phase-a"}, delegation.Workspace{Commit: "abc", Path: workspace}, candidate, snapshots, taskReviewEvidence(snapshots, target, model))
	for _, want := range []string{"# Delegated task task-1", "Stable references", "Independent review target", "phase-a"} {
		if !strings.Contains(brief, want) {
			t.Errorf("rendered task brief lacks %q", want)
		}
	}
}

func schedulePayload(t *testing.T, schedule coordinatorSchedule) []byte {
	t.Helper()
	data, err := json.Marshal(map[string]string{"schedule_id": schedule.ID, "plan": schedule.Plan, "phase": schedule.Phase, "work_id": schedule.WorkID, "role": schedule.Role})
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestCoordinatorSmallHelpersAndReporterRejectUnsafeOutput(t *testing.T) {
	if !validWorkerToken(strings.Repeat("a", 32)) || validWorkerToken("short") || validWorkerToken(strings.Repeat("z", 32)) {
		t.Fatal("worker token validation did not enforce 32 hexadecimal characters")
	}
	roles := coordinatorConfiguredRoles(agentconfig.DelegationConfig{Agents: []agentconfig.DelegationAgentConfig{{Roles: []string{"reviewer", "backend"}}, {Roles: []string{"backend", ""}}}})
	if strings.Join(roles, ",") != "reviewer,backend" {
		t.Fatalf("configured roles = %v", roles)
	}
	good := "verified text"
	begin, end := coordinatorReportDelimiters("receipt")
	if got, err := decodeCoordinatorReport("untrusted prefix\n"+begin+"\n{\"notification\":\"  "+good+"  \"}\n"+end, "receipt"); err != nil || got != good {
		t.Fatalf("decode report = %q, %v", got, err)
	}
	for _, raw := range []string{
		"missing frame", begin + "\n{\"notification\":\"ok\",\"extra\":true}\n" + end,
		begin + "\n{\"notification\":\"\"}\n" + end,
		begin + "\n{\"notification\":\"ok\"} trailing\n" + end,
	} {
		if _, err := decodeCoordinatorReport(raw, "receipt"); !errors.Is(err, errCoordinatorReportReply) {
			t.Errorf("unsafe report %q error = %v", raw, err)
		}
	}
	if _, err := coordinatorReporterText([]acpbridge.Message{{Role: acpbridge.RoleAssistant, Parts: []acpbridge.Part{{ToolCall: &acpbridge.ToolCall{}}}}}, "receipt"); !errors.Is(err, errCoordinatorReportTool) {
		t.Fatalf("tool-bearing report error = %v", err)
	}
}

func TestScheduledTurnAndTaskSnapshotRequireExactMandate(t *testing.T) {
	schedule := coordinatorSchedule{WorkID: "work-7", Role: "reviewer"}
	_, raw, err := coordinatorScheduledTurn(schedule)(context.Background(), "", "")
	if err != nil || !strings.Contains(raw, `"work_id":"work-7"`) || !strings.Contains(raw, `"role":"reviewer"`) {
		t.Fatalf("scheduled turn decision=%q err=%v", raw, err)
	}
	left := delegation.CoordinatorWorkItem{ID: "work-7", Brief: "Review", Plan: "p", Phase: "review", Roles: []string{"reviewer"}, Capabilities: []string{"test"}}
	right := left
	right.Roles = append([]string(nil), left.Roles...)
	right.Capabilities = append([]string(nil), left.Capabilities...)
	if !sameCoordinatorWorkItemSnapshot(left, right) {
		t.Fatal("equivalent task item snapshots differ")
	}
	right.Brief = "Changed"
	if sameCoordinatorWorkItemSnapshot(left, right) {
		t.Fatal("changed task brief retained the same snapshot")
	}
	if !sameStrings([]string{"a", "b"}, []string{"a", "b"}) || sameStrings([]string{"a"}, []string{"b"}) || !sameStrings(nil, []string{}) {
		t.Fatal("ordered slice equality has incorrect behavior")
	}
}

func TestCoordinatorBrokerStartAndScheduleQueueUseDurableStore(t *testing.T) {
	root := t.TempDir()
	store := delegation.NewOrchestrationStore(root)
	started := false
	state, err := ensureCoordinatorBrokerWithStart(root, store, delegation.CoordinatorBrokerManual, func(gotRoot, logPath string) (delegation.ProcessIdentity, error) {
		started = true
		if gotRoot != root || !strings.HasSuffix(logPath, "coordinator-broker.log") {
			t.Errorf("start arguments root=%q log=%q", gotRoot, logPath)
		}
		return delegation.ProcessIdentity{PID: 123, GroupID: 123, StartToken: strings.Repeat("a", 32)}, nil
	})
	if err != nil || !started || state.Worker == nil || state.Mode != delegation.CoordinatorBrokerManual {
		t.Fatalf("coordinator broker state=%+v started=%v err=%v", state, started, err)
	}
	if err := ensureCLIProjectCoordinatorConversation(store); err != nil {
		t.Fatal(err)
	}
	if err := verifyCoordinatorOwnership(store, delegation.ProcessIdentity{StartToken: "different"}); err == nil {
		t.Fatal("changed coordinator ownership was accepted")
	}

	due := time.Now().UTC().Add(-time.Hour).Truncate(time.Second)
	schedule := coordinatorSchedule{ID: "schedule-1", Plan: "context/plan/current.md", Phase: "phase-a", WorkID: "work-1", Role: "reviewer", DueAt: due.Format(time.RFC3339)}
	if err := enqueueDueCoordinatorSchedules(time.Now().UTC(), []coordinatorSchedule{schedule}, store); err != nil {
		t.Fatalf("enqueue due schedule: %v", err)
	}
	events, err := store.CoordinatorEvents()
	if err != nil || len(events) != 1 || events[0].ScheduleID != schedule.ID {
		t.Fatalf("scheduled events=%+v err=%v", events, err)
	}
	if err := enqueueDueCoordinatorSchedules(time.Now().UTC(), []coordinatorSchedule{schedule, schedule}, store); err == nil {
		t.Fatal("duplicate configured schedule accepted")
	}
	state = delegation.CoordinatorBrokerState{}
	scheduleState := delegation.CoordinatorScheduleState{Cursors: map[string]time.Time{schedule.ID: due}}
	if err := enqueueDueCoordinatorSchedule(time.Now().UTC(), schedule, &scheduleState, store); err != nil {
		t.Fatalf("already-consumed one-shot event should be skipped: %v", err)
	}
}

func TestTaskSetShowAndPermissionBatchInput(t *testing.T) {
	rootDir := t.TempDir()
	if err := os.WriteFile(rootDir+"/.sdt.yaml", []byte("project: test\ngroup: test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(rootDir)
	store := delegation.NewOrchestrationStore(rootDir)
	approved, err := store.ApproveTaskSet(agentconfig.TaskSet{
		SchemaVersion: agentconfig.TaskSetSchemaVersion,
		Limits:        agentconfig.TaskSetLimits{MaxParallel: 1, MaxAttempts: 1, MaxDuration: "1m"},
		Tasks:         []agentconfig.TaskSetTask{{ID: "task-a", Role: "reviewer", Brief: "Review"}},
	}, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	command := NewTaskSetCommand()
	command.PersistentFlags().String("format", formatText, "format")
	command.SetArgs([]string{"show"})
	var output bytes.Buffer
	command.SetOut(&output)
	if err := command.Execute(); err != nil || !strings.Contains(output.String(), "revision 1") {
		t.Fatalf("active task set output=%q err=%v", output.String(), err)
	}
	command = NewTaskSetCommand()
	command.PersistentFlags().String("format", formatJSON, "format")
	command.SetArgs([]string{"show", "1"})
	output.Reset()
	command.SetOut(&output)
	if err := command.Execute(); err != nil || !strings.Contains(output.String(), approved.Digest) {
		t.Fatalf("revision task set output=%q err=%v", output.String(), err)
	}
	if _, err := decodeTaskSetInput([]byte("{}\n{}")); err == nil {
		t.Fatal("multiple task-set documents accepted")
	}
	permissionCmd := NewTaskPermissionsCommand().Commands()[2]
	if err := permissionCmd.Flags().Set("decisions", `{"decisions":[{"request_id":"r1","option_id":"allow"}]}`); err != nil {
		t.Fatal(err)
	}
	input, err := decodePermissionBatch(permissionCmd)
	if err != nil || len(input.Decisions) != 1 || input.Decisions[0].RequestID != "r1" {
		t.Fatalf("decoded permission batch=%+v err=%v", input, err)
	}
	if err := permissionCmd.Flags().Set("decisions-file", "missing.json"); err != nil {
		t.Fatal(err)
	}
	if _, err := decodePermissionBatch(permissionCmd); err == nil {
		t.Fatal("simultaneous inline and file permission input accepted")
	}
	if _, err := currentPermissionPolicyVersion(rootDir); err != nil {
		t.Fatalf("current permission policy version: %v", err)
	}
}

func TestWorkerAndTaskInspectionBoundaries(t *testing.T) {
	if workerToken([]string{"other", "--sdt-delegation-worker=abc"}) != "abc" || workerToken(nil) != "" {
		t.Fatal("worker token argument extraction failed")
	}
	configRoot := t.TempDir()
	if err := os.WriteFile(configRoot+"/.sdt.yaml", []byte("delegation:\n  agents:\n    - name: reviewer\n      command: [agent]\n      model: fixture\n      roles: [reviewer]\n      capabilities: [read]\n      concurrency: 1\n      cooldown: 1s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := readWorkerConfig(configRoot)
	if err != nil || len(loaded.Delegation.Agents) != 1 {
		t.Fatalf("worker configuration=%+v err=%v", loaded, err)
	}
	if !hasConfiguredAgent(loaded.Delegation.Agents, "reviewer") || hasConfiguredAgent(loaded.Delegation.Agents, "other") {
		t.Fatal("configured agent lookup failed")
	}
	candidates := workerCandidates(loaded.Delegation)
	if len(candidates) != 1 || candidates[0].Name != "reviewer" {
		t.Fatalf("worker candidates=%+v", candidates)
	}
	if snapshot, err := taskConfigSnapshot(json.RawMessage(`{"max_attempts":2}`)); err != nil || snapshot.MaxAttempts != 2 {
		t.Fatalf("task config snapshot=%+v err=%v", snapshot, err)
	}
	if _, err := taskConfigSnapshot(json.RawMessage("{")); err == nil {
		t.Fatal("malformed task config snapshot accepted")
	}

	store := delegation.NewOrchestrationStore(configRoot)
	if err := store.Create(delegation.Task{ID: "task-1", Role: "reviewer", Brief: "Review"}); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := waitForWorkerAssignment(canceled, store, "task-1", delegation.ProcessIdentity{PID: 1, StartToken: "not-recorded"}); err == nil {
		t.Fatal("unassigned worker identity was accepted")
	}
	if _, err := waitForWorkerAssignment(context.Background(), store, "missing", delegation.ProcessIdentity{}); err == nil {
		t.Fatal("missing task worker assignment accepted")
	}

	canonicalRoot, err := filepath.EvalSymlinks(configRoot)
	if err != nil {
		t.Fatal(err)
	}
	worktreeRoot := canonicalRoot + "/.sdt/delegation/worktrees/task-1"
	if err := os.MkdirAll(worktreeRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	workspace, err := resolveTaskInspectionWorkspace(configRoot, delegation.Task{ID: "task-1", Source: delegation.SourceSnapshot{Workspace: worktreeRoot}})
	if err != nil || workspace != worktreeRoot {
		t.Fatalf("resolved workspace=%q err=%v", workspace, err)
	}
	if _, err := resolveTaskInspectionWorkspace(configRoot, delegation.Task{ID: "task-1", Source: delegation.SourceSnapshot{Workspace: canonicalRoot + "/outside"}}); err == nil {
		t.Fatal("task worktree outside retained path accepted")
	}
	if emptyTaskInspectionValue(" \n") != "(none)\n" || emptyTaskInspectionValue("diff") != "diff" {
		t.Fatal("empty inspection output normalization failed")
	}
	output := &boundedInspectionOutput{limit: 3}
	if n, err := output.Write([]byte("abc")); n != 3 || err != nil {
		t.Fatalf("bounded write n=%d err=%v", n, err)
	}
	if _, err := output.Write([]byte("d")); err == nil {
		t.Fatal("inspection output exceeded its bound")
	}
}

func TestCoordinatorTaskDispatcherUsesFixedArgvAndChecksReplay(t *testing.T) {
	root := t.TempDir()
	var calls [][]string
	dispatch := coordinatorTaskDispatcherWithExecutable(root, func() (string, error) { return "/bin/sdtagent", nil }, func(_ context.Context, gotRoot, executable string, args []string) error {
		if gotRoot != root || executable != "/bin/sdtagent" {
			t.Errorf("dispatch root=%q executable=%q", gotRoot, executable)
		}
		calls = append(calls, append([]string(nil), args...))
		return nil
	})
	item := delegation.CoordinatorWorkItem{ID: "task-1", Brief: "Review", Plan: "context/plan/current.md", Phase: "phase-a", Capabilities: []string{"read", "test"}}
	if err := dispatch(context.Background(), "task-1", item, "reviewer"); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 2 || strings.Join(calls[0], " ") != "task broker reload" || !strings.Contains(strings.Join(calls[1], " "), "--capability read --capability test") {
		t.Fatalf("dispatch argv = %v", calls)
	}
	store := delegation.NewOrchestrationStore(root)
	if err := store.Create(delegation.Task{ID: "task-1", Role: "reviewer", Brief: "Review", PlanReference: item.Plan, PlanPhase: item.Phase, RequiredCapabilities: item.Capabilities}); err != nil {
		t.Fatal(err)
	}
	calls = nil
	if err := dispatch(context.Background(), "task-1", item, "reviewer"); err != nil || len(calls) != 0 {
		t.Fatalf("matching replay calls=%v err=%v", calls, err)
	}
	if err := dispatch(context.Background(), "task-1", item, "backend"); err == nil {
		t.Fatal("conflicting replay accepted")
	}
	if err := coordinatorTaskDispatcherWithExecutable(root, func() (string, error) { return "", errors.New("unavailable") }, func(context.Context, string, string, []string) error {
		t.Fatal("runner called after resolver error")
		return nil
	})(context.Background(), "new-task", item, "reviewer"); err == nil {
		t.Fatal("executable resolution error ignored")
	}
}

func TestAgentRuntimeInactiveAndTaskConfigurationFailurePaths(t *testing.T) {
	runtime := newAgentRuntime(t.TempDir())
	if err := runtime.deactivate(); err != nil {
		t.Fatalf("deactivate inactive runtime: %v", err)
	}
	if _, err := runtime.newConversation(context.Background()); !errors.Is(err, acpbridge.ErrNotActivated) {
		t.Fatalf("new conversation inactive error=%v", err)
	}
	if err := runtime.close(); err != nil {
		t.Fatalf("close inactive runtime: %v", err)
	}
	if err := applyTaskSetConfig(&agentconfig.DelegationConfig{MaxDuration: "bad"}, taskStartRequest{TaskSetLimits: &agentconfig.TaskSetLimits{MaxAttempts: 1, MaxDuration: "1m"}}); err == nil {
		t.Fatal("invalid active aggregate duration accepted")
	}
	if err := applyTaskSetConfig(&agentconfig.DelegationConfig{MaxDuration: "1m"}, taskStartRequest{TaskSetLimits: &agentconfig.TaskSetLimits{MaxAttempts: 1, MaxDuration: "0s"}}); err == nil {
		t.Fatal("invalid approved task-set duration accepted")
	}
	if !pathWithinRoot("/workspace", "/workspace/task") || pathWithinRoot("/workspace", "/workspace-other/task") {
		t.Fatal("task path confinement boundary failed")
	}
	preview := makeTaskCleanupPreview(delegation.NewOrchestrationStore(t.TempDir()), delegation.Task{ID: "task-1", Status: delegation.TaskFailed, Source: delegation.SourceSnapshot{Workspace: "/worktree", Branch: "task-branch"}})
	if preview.TaskID != "task-1" || preview.Branch != "task-branch" || len(preview.Artifacts) != 1 {
		t.Fatalf("cleanup preview=%+v", preview)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "untrusted-config")
	foundSafeConfig := false
	for _, entry := range taskInspectionGitEnv() {
		if entry == "GIT_CONFIG_GLOBAL=/dev/null" {
			foundSafeConfig = true
		}
		if entry == "GIT_CONFIG_GLOBAL=untrusted-config" {
			t.Fatal("inspection environment inherited the caller's global Git config")
		}
	}
	if !foundSafeConfig {
		t.Fatal("inspection environment did not disable global Git config")
	}
}

func TestTaskCommandPureValidationHelpers(t *testing.T) {
	if got := safeTaskMessageText("hello\x00\nworld\t"); got != "hello\nworld\t" {
		t.Fatalf("safe message text = %q", got)
	}
	if taskStartHTTPStatus(errInvalidTaskStart) != 400 || taskStartHTTPStatus(delegation.ErrRequestConflict) != 409 || taskStartHTTPStatus(delegation.ErrTaskNotFound) != 404 || taskStartHTTPStatus(errors.New("unexpected")) != 500 {
		t.Fatal("task start error status mapping changed")
	}
	if _, err := validateOpaquePlanReference("../outside", "phase"); err == nil {
		t.Fatal("escaping plan reference accepted")
	}
	if plan, err := validateOpaquePlanReference("context/plan/current.md", "phase-a"); err != nil || plan != "context/plan/current.md" {
		t.Fatalf("valid plan reference = %q, %v", plan, err)
	}
	if err := validatePermissionAuthority("principal", "", ""); err == nil {
		t.Fatal("permission authority without rationale accepted")
	}
	if err := validatePermissionAuthority(delegation.PermissionSourcePrincipal, "reviewed", "decision-1"); err != nil {
		t.Fatalf("valid permission authority rejected: %v", err)
	}
	if _, err := pendingPermission([]delegation.PermissionRecord{{RequestID: "r1", Disposition: delegation.PermissionPending}}, "missing"); err == nil {
		t.Fatal("missing permission request accepted")
	}
}

func TestContractsCommandsRenderTextAndStructuredOutput(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"list", []string{"list"}, "project-tester-reviewer"},
		{"show", []string{"show", "project-tester-reviewer"}, "Responsibilities:"},
		{"capabilities", []string{"capabilities", "acp"}, "acp-transport"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := NewContractsCommand()
			root.PersistentFlags().String("format", formatText, "format")
			var output bytes.Buffer
			root.SetOut(&output)
			root.SetArgs(test.args)
			if err := root.Execute(); err != nil || !strings.Contains(output.String(), test.want) {
				t.Fatalf("output=%q err=%v, want %q", output.String(), err, test.want)
			}
		})
	}
	root := NewContractsCommand()
	root.PersistentFlags().String("format", formatJSON, "format")
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetArgs([]string{"show", "project-tester-reviewer"})
	if err := root.Execute(); err != nil || !strings.Contains(output.String(), `"id"`) {
		t.Fatalf("JSON contract output=%q err=%v", output.String(), err)
	}
	root = NewContractsCommand()
	root.PersistentFlags().String("format", "xml", "format")
	root.SetArgs([]string{"list"})
	root.SilenceErrors, root.SilenceUsage = true, true
	if err := root.Execute(); err == nil {
		t.Fatal("unsupported contract format accepted")
	}
	command := &cobra.Command{Use: "root"}
	command.PersistentFlags().String("format", formatText, "format")
	if err := runContractsCapabilities(command, []string{"invented"}); err == nil {
		t.Fatal("unknown capability adapter accepted")
	}
}

func TestTaskDecisionOutputAndCoordinatorTimerTimestampValidation(t *testing.T) {
	command := &cobra.Command{Use: "root"}
	command.PersistentFlags().String("format", formatText, "format")
	var output bytes.Buffer
	command.SetOut(&output)
	if err := writeTaskDecision(command, "task-1", delegation.TaskAccepted, "Result accepted"); err != nil || output.String() != "Result accepted: task-1\n" {
		t.Fatalf("text decision output=%q err=%v", output.String(), err)
	}
	if err := command.PersistentFlags().Set("format", formatJSON); err != nil {
		t.Fatal(err)
	}
	output.Reset()
	if err := writeTaskDecision(command, "task-1", delegation.TaskAccepted, "Result accepted"); err != nil || !strings.Contains(output.String(), `"status":"accepted"`) {
		t.Fatalf("JSON decision output=%q err=%v", output.String(), err)
	}
	for _, value := range []string{"2026-12-21T09:00:00Z", "2026-12-21T09:00:00+05:30", "2026-12-21T09:00:00.123Z"} {
		if err := validateCoordinatorTimerTimestamp(value); err != nil {
			t.Errorf("valid timestamp %q rejected: %v", value, err)
		}
	}
	for _, value := range []string{"2026-12-21T9:00:00Z", "2026-12-21T09:00:00+24:00", "2026-12-21T09:00:00+05:60", "2026-12-21T09:00:00,1Z"} {
		if err := validateCoordinatorTimerTimestamp(value); err == nil {
			t.Errorf("invalid timestamp %q accepted", value)
		}
	}
}

func TestSchemaCommandSerializesLeafAndWholeCommandTree(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		want string
	}{
		{"all JSON", []string{"schema"}, `"commands"`},
		{"leaf JSON", []string{"schema", "task", "permissions", "resolve"}, `"command": "task permissions resolve"`},
		{"leaf YAML", []string{"--format", "yaml", "schema", "version"}, "command: version"},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := NewRootCmd()
			root.PersistentPreRunE = nil
			root.SetArgs(test.args)
			var output bytes.Buffer
			root.SetOut(&output)
			root.SetErr(&bytes.Buffer{})
			if err := root.Execute(); err != nil || !strings.Contains(output.String(), test.want) {
				t.Fatalf("schema output lacks %q: err=%v output=%q", test.want, err, output.String())
			}
		})
	}
	for _, args := range [][]string{{"schema", "missing"}, {"schema", "version", "--command", "task list"}} {
		root := NewRootCmd()
		root.PersistentPreRunE = nil
		root.SetArgs(args)
		root.SetErr(&bytes.Buffer{})
		if err := root.Execute(); err == nil {
			t.Errorf("invalid schema invocation %v succeeded", args)
		}
	}
}
