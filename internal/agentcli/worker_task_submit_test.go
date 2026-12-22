//go:build unix

package agentcli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
)

const workerStartBody = `{"request_id":"req-ok","task_id":"task-ok","role":"reviewer","brief":"Review the design","capabilities":["read"]}`

func TestWorkerTaskSubmitRejectsMalformedAndUnusableRequests(t *testing.T) {
	root, store := workerService(t)
	api := taskAPI{root: root, store: store}
	cases := []struct {
		name, method, body string
		status             int
	}{
		{"wrong method", http.MethodGet, "", http.StatusMethodNotAllowed},
		{"malformed body", http.MethodPost, "{", http.StatusBadRequest},
		{"phase without plan", http.MethodPost, `{"request_id":"r1","task_id":"t1","role":"reviewer","brief":"x","phase":"Phase 1"}`, http.StatusBadRequest},
		{"unknown role", http.MethodPost, `{"request_id":"r2","task_id":"t2","role":"astronaut","brief":"x"}`, http.StatusBadRequest},
		{"empty brief", http.MethodPost, `{"request_id":"r3","task_id":"t3","role":"reviewer","brief":"  "}`, http.StatusBadRequest},
		{"no matching agent", http.MethodPost, `{"request_id":"r4","task_id":"t4","role":"reviewer","brief":"x","capabilities":["write"]}`, http.StatusBadRequest},
		{"unknown commit", http.MethodPost, `{"request_id":"r5","task_id":"t5","role":"reviewer","brief":"x","commit":"no-such-commit"}`, http.StatusBadRequest},
		{"include with absent worktree", http.MethodPost, `{"request_id":"r6","task_id":"t6","role":"reviewer","brief":"x","worktree":"` + filepath.Join(root, "absent") + `","include":["a.txt"]}`, http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := postWorkerTaskStart(api, tc.method, tc.body)
			if response.Code != tc.status {
				t.Fatalf("status = %d, want %d; body=%s", response.Code, tc.status, response.Body)
			}
		})
	}
}

func TestWorkerTaskSubmitRequiresActiveConfiguration(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	commitWorkerProject(t, root)
	api := taskAPI{root: root, store: delegation.NewOrchestrationStore(root)}
	response := postWorkerTaskStart(api, http.MethodPost, workerStartBody)
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "not active") {
		t.Fatalf("start without active configuration = %d %s", response.Code, response.Body)
	}
}

func TestWorkerTaskSubmitPlacesBriefAndReplaysReceipt(t *testing.T) {
	root, store := workerService(t)
	api := taskAPI{root: root, store: store}
	if err := os.MkdirAll(filepath.Join(root, "notes"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeBrokerFile(t, filepath.Join(root, "notes", "design.md"), []byte("# Design\n"))
	body := `{"request_id":"req-refs","task_id":"task-refs","role":"reviewer","brief":"Review the design","capabilities":["read"],"references":["notes/design.md"],"review_target":"notes/design.md","author_model":"fixture/author","plan":"context/plan/p.md","phase":"Phase 2"}`

	first := postWorkerTaskStart(api, http.MethodPost, body)
	if first.Code != http.StatusOK {
		t.Fatalf("start with references = %d %s", first.Code, first.Body)
	}
	trackStartedWorker(t, store, "task-refs")
	brief, err := store.ReadArtifact("task-refs", "brief.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## Stable references", "## Independent review target", "Author model (caller-declared): fixture/author", "## Linked plan", "context/plan/p.md (Phase 2)"} {
		if !strings.Contains(string(brief), want) {
			t.Fatalf("brief lacks %q:\n%s", want, brief)
		}
	}

	replay := postWorkerTaskStart(api, http.MethodPost, body)
	if replay.Code != http.StatusOK || replay.Body.String() != first.Body.String() {
		t.Fatalf("replay = %d %s, want %s", replay.Code, replay.Body, first.Body)
	}

	conflict := postWorkerTaskStart(api, http.MethodPost, strings.Replace(body, "Review the design", "Review something else", 1))
	if conflict.Code != http.StatusConflict {
		t.Fatalf("conflicting replay = %d %s", conflict.Code, conflict.Body)
	}
}

func TestWorkerTaskSubmitRecordsSetupFailureThenRefusesRetry(t *testing.T) {
	root, store := workerService(t)
	api := taskAPI{root: root, store: store}
	body := `{"request_id":"req-missing","task_id":"task-missing","role":"reviewer","brief":"Review the missing reference","references":["notes/absent.md"]}`

	first := postWorkerTaskStart(api, http.MethodPost, body)
	if first.Code != http.StatusInternalServerError {
		t.Fatalf("start with absent reference = %d %s", first.Code, first.Body)
	}
	task, err := store.Read("task-missing")
	if err != nil || task.Status != delegation.TaskInterventionRequired {
		t.Fatalf("setup failure state = %+v, %v", task, err)
	}

	retry := postWorkerTaskStart(api, http.MethodPost, body)
	if retry.Code != http.StatusInternalServerError || !strings.Contains(retry.Body.String(), "without a recorded worker") {
		t.Fatalf("retry of failed setup = %d %s", retry.Code, retry.Body)
	}
}

func TestWorkerTaskSubmitResumesPendingRequests(t *testing.T) {
	root, store := workerService(t)
	api := taskAPI{root: root, store: store}

	// A launched task whose receipt was never completed is resumed, not restarted.
	launched := taskStartRequest{RequestID: "req-launched", TaskID: "task-launched", Role: "reviewer", Brief: "Launched earlier"}
	payload, err := taskStartPayload(launched)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginRequest(launched.RequestID, "task.start", payload); err != nil {
		t.Fatal(err)
	}
	if err := store.Create(delegation.Task{ID: "task-launched", Role: "reviewer", Brief: "Launched earlier"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetWorker("task-launched", workerIdentity(workerTestToken)); err != nil {
		t.Fatal(err)
	}
	receipt, err := api.acceptTaskStart(context.Background(), launched)
	if err != nil || receipt.Status != delegation.RequestComplete {
		t.Fatalf("resumed launched task = %+v, %v", receipt, err)
	}
	var resumed taskStartResult
	if err := json.Unmarshal(receipt.Result, &resumed); err != nil || resumed.ID != "task-launched" {
		t.Fatalf("resumed result = %+v, %v", resumed, err)
	}

	// A pending request with no task yet starts the task from scratch.
	fresh := taskStartRequest{RequestID: "req-fresh", TaskID: "task-fresh", Role: "reviewer", Brief: "Fresh start"}
	payload, err = taskStartPayload(fresh)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.BeginRequest(fresh.RequestID, "task.start", payload); err != nil {
		t.Fatal(err)
	}
	receipt, err = api.acceptTaskStart(context.Background(), fresh)
	if err != nil || receipt.Status != delegation.RequestComplete {
		t.Fatalf("pending request without task = %+v, %v", receipt, err)
	}
	trackStartedWorker(t, store, "task-fresh")
}

func TestWorkerTaskSubmitAdoptsExistingWorktree(t *testing.T) {
	root, store := workerService(t)
	api := taskAPI{root: root, store: store}
	worktree := filepath.Join(root, ".sdt", "delegation", "worktrees", "task-adopt")
	runWorkerGit(t, root, "worktree", "add", "-q", "-b", "sdt/delegation/task-adopt", worktree, "HEAD")

	withInclude := `{"request_id":"req-include","task_id":"task-adopt","role":"reviewer","brief":"Adopt","worktree":"` + worktree + `","include":["x.txt"]}`
	if response := postWorkerTaskStart(api, http.MethodPost, withInclude); response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "include requires a new task worktree") {
		t.Fatalf("include with adopted worktree = %d %s", response.Code, response.Body)
	}

	adopt := `{"request_id":"req-adopt","task_id":"task-adopt","role":"reviewer","brief":"Adopt","worktree":"` + worktree + `"}`
	response := postWorkerTaskStart(api, http.MethodPost, adopt)
	if response.Code != http.StatusOK {
		t.Fatalf("adopt existing worktree = %d %s", response.Code, response.Body)
	}
	trackStartedWorker(t, store, "task-adopt")
	task, err := store.Read("task-adopt")
	if err != nil || task.Source.Workspace != worktree {
		t.Fatalf("adopted workspace = %+v, %v", task.Source, err)
	}
}

func TestWorkerTaskSubmitRecordsLaunchFailure(t *testing.T) {
	root, store := workerService(t)
	api := taskAPI{root: root, store: store}
	// Only git is reachable, so the companion sdtagent cannot be located.
	bin := t.TempDir()
	if workerGitBinary == "" {
		t.Skip("git is not installed")
	}
	if err := os.Symlink(workerGitBinary, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)

	response := postWorkerTaskStart(api, http.MethodPost, `{"request_id":"req-launch","task_id":"task-launch","role":"reviewer","brief":"Launch"}`)
	if response.Code != http.StatusInternalServerError {
		t.Fatalf("launch without companion = %d %s", response.Code, response.Body)
	}
	task, err := store.Read("task-launch")
	if err != nil || task.Status != delegation.TaskInterventionRequired {
		t.Fatalf("launch failure state = %+v, %v", task, err)
	}
}

func TestWorkerTaskSubmitStatusAndHelpers(t *testing.T) {
	statuses := map[error]int{
		errInvalidTaskStart:           http.StatusBadRequest,
		delegation.ErrInvalidRequest:  http.StatusBadRequest,
		delegation.ErrRequestConflict: http.StatusConflict,
		delegation.ErrTaskNotFound:    http.StatusNotFound,
		errors.New("disk full"):       http.StatusInternalServerError,
	}
	for err, want := range statuses {
		if got := taskStartHTTPStatus(err); got != want {
			t.Fatalf("status for %v = %d, want %d", err, got, want)
		}
	}

	for _, tc := range []struct {
		reference, phase string
		want             string
		fails            bool
	}{
		{reference: "", phase: "", want: ""},
		{reference: "", phase: "Phase 1", fails: true},
		{reference: "/abs/plan.md", fails: true},
		{reference: "..", fails: true},
		{reference: "../plan.md", fails: true},
		{reference: "plan\nx.md", fails: true},
		{reference: "./context/plan/../plan/p.md", want: "context/plan/p.md"},
	} {
		got, err := validateOpaquePlanReference(tc.reference, tc.phase)
		if tc.fails != (err != nil) || got != tc.want {
			t.Fatalf("validateOpaquePlanReference(%q,%q) = %q, %v", tc.reference, tc.phase, got, err)
		}
	}

	if containsValue([]string{"read"}, "write") || !containsValue([]string{"read"}, "read") {
		t.Fatal("containsValue is wrong")
	}

	cfg := agentconfig.DelegationConfig{Agents: []agentconfig.DelegationAgentConfig{{Name: "writer", Roles: []string{"backend"}, Capabilities: []string{"write"}}}}
	if _, err := selectTaskAgent(cfg, "reviewer", nil); err == nil {
		t.Fatal("role with no agent selected an agent")
	}
	if _, err := selectTaskAgent(cfg, "backend", []string{"read"}); err == nil {
		t.Fatal("missing capability selected an agent")
	}
	if agent, err := selectTaskAgent(cfg, "backend", []string{"write"}); err != nil || agent.Name != "writer" {
		t.Fatalf("matching agent = %+v, %v", agent, err)
	}

	applied := agentconfig.DelegationConfig{MaxAttempts: 3, MaxDuration: "1m"}
	if err := applyTaskSetConfig(&applied, taskStartRequest{}); err != nil || applied.MaxAttempts != 3 {
		t.Fatalf("nil limits changed config: %+v, %v", applied, err)
	}
	limits := &agentconfig.TaskSetLimits{MaxAttempts: 1, MaxDuration: "30s"}
	policy := []agentconfig.DelegationPermissionRule{{Capability: "read", Decision: "allow"}}
	if err := applyTaskSetConfig(&applied, taskStartRequest{TaskSetLimits: limits, TaskSetPolicy: policy}); err != nil {
		t.Fatal(err)
	}
	if applied.MaxAttempts != 1 || applied.MaxDuration != "30s" || len(applied.PermissionPolicy) != 1 {
		t.Fatalf("task-set limits not applied: %+v", applied)
	}
	if err := applyTaskSetConfig(&applied, taskStartRequest{TaskSetLimits: &agentconfig.TaskSetLimits{MaxAttempts: 1, MaxDuration: "0s"}}); err == nil {
		t.Fatal("non-positive task-set duration accepted")
	}
	if err := applyTaskSetConfig(&agentconfig.DelegationConfig{MaxDuration: "bad"}, taskStartRequest{TaskSetLimits: &agentconfig.TaskSetLimits{MaxDuration: "1m"}}); err == nil {
		t.Fatal("unparseable configured duration accepted")
	}

	if err := materializeTaskSetAgentContext(delegation.NewOrchestrationStore(t.TempDir()), taskStartRequest{}, t.TempDir()); err != nil {
		t.Fatalf("task start without a task set = %v", err)
	}
	if err := materializeTaskSetAgentContext(delegation.NewOrchestrationStore(t.TempDir()), taskStartRequest{TaskSetRevision: 9, TaskSetDigest: "x"}, t.TempDir()); err == nil {
		t.Fatal("absent approved task set materialized")
	}
}

func TestWorkerTaskSubmitBriefAndExistingTaskHelpers(t *testing.T) {
	workspace := delegation.Workspace{Path: "/work/task", Commit: "abc123"}
	candidate := agentconfig.DelegationAgentConfig{Name: "reviewer"}
	request := taskStartRequest{TaskID: "task-brief", Role: "reviewer", Brief: "Check it", Capabilities: []string{"read", "write"}, Plan: "context/plan/p.md"}
	brief := renderTaskStartBrief(request, workspace, candidate, nil, nil)
	for _, want := range []string{"# Delegated task task-brief", "Required capabilities: read, write", "Assigned agent: reviewer", "Source commit: abc123", "## Linked plan\n\ncontext/plan/p.md\n"} {
		if !strings.Contains(brief, want) {
			t.Fatalf("brief lacks %q:\n%s", want, brief)
		}
	}
	if strings.Contains(brief, "## Stable references") || strings.Contains(brief, "## Independent review target") {
		t.Fatalf("brief has optional sections without inputs:\n%s", brief)
	}

	_, store := workerService(t)
	if err := store.Create(delegation.Task{ID: "task-existing", Role: "reviewer", Brief: "Original", PlanReference: "context/plan/p.md", PlanPhase: "Phase 1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := existingTaskStartResult(store, taskStartRequest{TaskID: "task-existing", Role: "reviewer", Brief: "Changed", Plan: "context/plan/p.md", Phase: "Phase 1"}); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("mismatched replay = %v", err)
	}
	if _, err := existingTaskStartResult(store, taskStartRequest{TaskID: "task-existing", Role: "reviewer", Brief: "Original", Plan: "context/plan/p.md", Phase: "Phase 1"}); err == nil || !strings.Contains(err.Error(), "without a recorded worker") {
		t.Fatalf("replay without worker = %v", err)
	}
	if _, err := existingTaskStartResult(store, taskStartRequest{TaskID: "task-absent"}); !errors.Is(err, delegation.ErrTaskNotFound) {
		t.Fatalf("replay of an absent task = %v", err)
	}

	if err := failTaskStart(store, "task-existing", errors.New("setup broke")); err != nil {
		t.Fatal(err)
	}
	task, err := store.Read("task-existing")
	if err != nil || task.Status != delegation.TaskInterventionRequired {
		t.Fatalf("failed start = %+v, %v", task, err)
	}
}

func TestWorkerAgentContextFilesAreMaterializedSafely(t *testing.T) {
	root := brokerTempDir(t)
	file := func(path, content string) agentconfig.PlanSnapshotFile {
		return agentconfig.PlanSnapshotFile{Path: path, SHA256: digestHex(content), Content: []byte(content)}
	}
	if err := writeAgentContextFile(root, file("context/plan/nested/guide.md", "guide\n")); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "context", "plan", "nested", "guide.md")); err != nil || string(data) != "guide\n" {
		t.Fatalf("materialized guidance = %q, %v", data, err)
	}
	if err := writeAgentContextFile(root, file("context/plan/nested/guide.md", "changed\n")); err != nil {
		t.Fatalf("rewrite of a regular guidance file = %v", err)
	}

	if err := os.MkdirAll(filepath.Join(root, "context", "plan", "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeAgentContextFile(root, file("context/plan/dir", "not a file\n")); err == nil {
		t.Fatal("directory accepted as a guidance file")
	}

	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := writeAgentContextFile(root, file("linked/plan/x.md", "x\n")); err == nil {
		t.Fatal("symlinked parent accepted for a guidance file")
	}
	if err := writeAgentContextFile(root, file("../escape.md", "x\n")); err == nil {
		t.Fatal("escaping guidance path accepted")
	}
}

// digestHex returns the SHA-256 hex digest the plan snapshot validation expects.
func digestHex(content string) string {
	digest := sha256.Sum256([]byte(content))
	return hex.EncodeToString(digest[:])
}
