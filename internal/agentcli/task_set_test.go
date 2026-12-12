//go:build unix

package agentcli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/acpfixture"
	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
)

const taskSetFixtureScriptEnv = "SDT_TASK_SET_ACP_FIXTURE_SCRIPT"

func TestTaskSetACPFixtureHelper(t *testing.T) {
	script := acpfixture.Script(os.Getenv(taskSetFixtureScriptEnv))
	if script == "" {
		t.Skip("fixture helper only runs in the spawned ACP process")
	}
	if err := acpfixture.Serve(os.Stdin, os.Stdout, script); err != nil {
		t.Fatalf("serve ACP fixture: %v", err)
	}
}

func taskSetForScheduler() agentconfig.TaskSet {
	return agentconfig.TaskSet{
		SchemaVersion: agentconfig.TaskSetSchemaVersion,
		Limits:        agentconfig.TaskSetLimits{MaxParallel: 2, MaxAttempts: 2, MaxDuration: "1m"},
		Tasks: []agentconfig.TaskSetTask{
			{ID: "a", Role: "reviewer", Brief: "Do prerequisite"},
			{ID: "b", Role: "reviewer", Brief: "Do independent work"},
			{ID: "c", Role: "reviewer", Brief: "Do dependent work", DependsOn: []string{"a"}},
		},
	}
}

func TestTaskSetApprovalRejectsInvalidInputAndReplaysReceipt(t *testing.T) {
	store := delegation.NewOrchestrationStore(t.TempDir())
	if _, err := store.ActivateConfig([]byte("{\n  \"delegation\": {}\n}")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ReadActiveConfig(); err != nil {
		t.Fatalf("read just-activated configuration: %v", err)
	}
	api := taskAPI{store: store}
	invalid := taskSetForScheduler()
	invalid.Tasks[0].Role = "unknown-role"
	request := taskSetApproveRequest{RequestID: "approve-invalid", TaskSet: invalid}
	response := postTaskSetApproval(t, api, request)
	if response.Code != 400 {
		t.Fatalf("invalid approval status = %d, want 400; body=%s", response.Code, response.Body.String())
	}
	if _, err := store.ReadActiveTaskSet(); err == nil {
		t.Fatal("invalid task set became active")
	}

	request = taskSetApproveRequest{RequestID: "approve-valid", TaskSet: taskSetForScheduler()}
	first := postTaskSetApproval(t, api, request)
	if first.Code != 200 {
		t.Fatalf("approval status = %d, want 200; body=%s", first.Code, first.Body.String())
	}
	var firstReceipt delegation.RequestReceipt
	if err := json.Unmarshal(first.Body.Bytes(), &firstReceipt); err != nil {
		t.Fatal(err)
	}
	second := postTaskSetApproval(t, api, request)
	if second.Code != 200 {
		t.Fatalf("retry status = %d, want 200; body=%s", second.Code, second.Body.String())
	}
	var secondReceipt delegation.RequestReceipt
	if err := json.Unmarshal(second.Body.Bytes(), &secondReceipt); err != nil {
		t.Fatal(err)
	}
	if firstReceipt.RequestID != secondReceipt.RequestID || string(firstReceipt.Result) != string(secondReceipt.Result) {
		t.Fatalf("retry did not return the original receipt: first=%+v second=%+v", firstReceipt, secondReceipt)
	}
	changed := request
	changed.TaskSet.Tasks[0].Brief = "Changed after approval"
	conflict := postTaskSetApproval(t, api, changed)
	if conflict.Code != 409 {
		t.Fatalf("request ID reuse with changed input status = %d, want 409; body=%s", conflict.Code, conflict.Body.String())
	}
	active, err := store.ReadActiveTaskSet()
	if err != nil || active.Revision != 1 {
		t.Fatalf("active task set after rejected conflict = %+v, %v", active, err)
	}
}

func TestTaskSetApprovalAcceptsBoundedLargeGuidanceContext(t *testing.T) {
	store := delegation.NewOrchestrationStore(t.TempDir())
	if _, err := store.ActivateConfig([]byte("{\"delegation\":{}}")); err != nil {
		t.Fatal(err)
	}
	set := taskSetForScheduler()
	set.AgentContext = []agentconfig.PlanSnapshotFile{
		approvedContextFile(".agents/skills/reviewer/SKILL.md", strings.Repeat("guidance ", 12*1024)),
	}
	request := taskSetApproveRequest{RequestID: "approve-guidance", TaskSet: set}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if len(encoded) <= 64*1024 {
		t.Fatalf("approval request size = %d bytes, want more than the former 64 KiB limit", len(encoded))
	}

	response := postTaskSetApproval(t, taskAPI{store: store}, request)
	if response.Code != http.StatusOK {
		t.Fatalf("approval status = %d, want 200; body=%s", response.Code, response.Body.String())
	}
	active, err := store.ReadActiveTaskSet()
	if err != nil {
		t.Fatal(err)
	}
	approved, err := store.ReadTaskSet(active.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if len(approved.TaskSet.AgentContext) != 1 || !bytes.Equal(approved.TaskSet.AgentContext[0].Content, set.AgentContext[0].Content) {
		t.Fatal("approved task set did not retain the complete guidance file")
	}
}

func TestReadProjectTaskSetFileAcceptsSnapshotSizedContext(t *testing.T) {
	root := t.TempDir()
	set := taskSetForScheduler()
	set.AgentContext = []agentconfig.PlanSnapshotFile{
		approvedContextFile("context/instructions/development.md", strings.Repeat("contract ", 12*1024)),
	}
	data, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) <= 64*1024 {
		t.Fatalf("task-set file size = %d bytes, want more than the former 64 KiB limit", len(data))
	}
	if err := os.WriteFile(filepath.Join(root, "task-set.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := readProjectTaskSetFile(root, "task-set.json")
	if err != nil {
		t.Fatalf("read bounded task-set input: %v", err)
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("read task-set length = %d, want %d", len(got), len(data))
	}
	decoded, err := decodeTaskSetInput(got)
	if err != nil {
		t.Fatalf("decode JSON task-set with guidance context: %v", err)
	}
	if len(decoded.AgentContext) != 1 || !bytes.Equal(decoded.AgentContext[0].Content, set.AgentContext[0].Content) {
		t.Fatal("decoded JSON task set did not preserve the guidance bytes")
	}
}

func TestWriteAgentContextFilesCreatesBoundedProjectPaths(t *testing.T) {
	root := t.TempDir()
	content := []byte("instruction content")
	digest := sha256.Sum256(content)
	file := agentconfig.PlanSnapshotFile{Path: "context/instructions/development.md", SHA256: hex.EncodeToString(digest[:]), Content: content}
	if err := writeAgentContextFile(root, file); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, "context", "instructions", "development.md"))
	if err != nil || string(got) != string(content) {
		t.Fatalf("materialized instruction = %q, %v", got, err)
	}

	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, ".agents")); err != nil {
		t.Fatal(err)
	}
	file.Path = ".agents/skills/reviewer/SKILL.md"
	if err := writeAgentContextFile(root, file); err == nil {
		t.Fatal("context file escaped through a symlinked directory")
	}
}

func TestApprovedTaskSetContextIsMaterializedIntoTaskWorkspace(t *testing.T) {
	files := []agentconfig.PlanSnapshotFile{
		approvedContextFile("context/plan/p.md", "approved plan revision"),
		approvedContextFile("AGENTS.md", "project instructions"),
		approvedContextFile("context/instructions/development.md", "development contract"),
		approvedContextFile("context/roles/reviewer.md", "reviewer role"),
		approvedContextFile(".agents/skills/reviewer/SKILL.md", "review skill"),
		approvedContextFile(".agents/skills/reviewer/references/checklist.md", "nested skill resource"),
	}
	set, err := agentconfig.NormalizeTaskSet(agentconfig.TaskSet{
		SchemaVersion: agentconfig.TaskSetSchemaVersion,
		Limits:        agentconfig.TaskSetLimits{MaxParallel: 1, MaxAttempts: 1, MaxDuration: "1m"},
		Source:        &agentconfig.TaskSetSource{Project: "project", Group: "group", Plan: "context/plan/p.md", Revision: strings.Repeat("a", 64)},
		AgentContext:  files,
		Tasks:         []agentconfig.TaskSetTask{{ID: "task-1", Role: "reviewer", Brief: "Review"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	store := delegation.NewOrchestrationStore(t.TempDir())
	approved, err := store.ApproveTaskSet(set, strings.Repeat("b", 64))
	if err != nil {
		t.Fatal(err)
	}
	workspace := t.TempDir()
	request := taskStartRequest{TaskSetRevision: approved.Revision, TaskSetDigest: approved.Digest}
	if err := materializeTaskSetAgentContext(store, request, workspace); err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		got, err := os.ReadFile(filepath.Join(workspace, filepath.FromSlash(file.Path)))
		if err != nil || string(got) != string(file.Content) {
			t.Errorf("materialized approved context %s = %q, %v", file.Path, got, err)
		}
	}
}

func approvedContextFile(path, content string) agentconfig.PlanSnapshotFile {
	data := []byte(content)
	digest := sha256.Sum256(data)
	return agentconfig.PlanSnapshotFile{Path: path, SHA256: hex.EncodeToString(digest[:]), Content: data}
}

func TestTaskSetImportBuildsUnapprovedCandidateFromPendingSnapshotItems(t *testing.T) {
	content := []byte("plan source")
	digest := sha256.Sum256(content)
	file := agentconfig.PlanSnapshotFile{Path: "context/plan/p.md", SHA256: hex.EncodeToString(digest[:]), Content: content}
	guidanceContent := []byte("project guidance")
	guidanceDigest := sha256.Sum256(guidanceContent)
	guidance := agentconfig.PlanSnapshotFile{Path: "AGENTS.md", SHA256: hex.EncodeToString(guidanceDigest[:]), Content: guidanceContent}
	snapshot := agentconfig.PlanSnapshot{
		SchemaVersion: agentconfig.PlanSnapshotSchemaVersion,
		Source:        agentconfig.PlanSnapshotSource{Project: "project-a", Group: "group-a", Plan: file.Path},
		Files:         []agentconfig.PlanSnapshotFile{file},
		GuidanceFiles: []agentconfig.PlanSnapshotFile{guidance},
		Items: []agentconfig.PlanSnapshotItem{
			{ID: agentconfig.PlanSnapshotItemID("project-a", "group-a", file.Path, "c1"), Source: file.Path, ChecklistID: "c1", Phase: "1", Text: "Do pending work", Status: "todo"},
			{ID: agentconfig.PlanSnapshotItemID("project-a", "group-a", file.Path, "c2"), Source: file.Path, ChecklistID: "c2", Phase: "1", Text: "Already active", Status: "wip"},
			{ID: agentconfig.PlanSnapshotItemID("project-a", "group-a", file.Path, "c3"), Source: file.Path, ChecklistID: "c3", Phase: "2", Text: "Already done", Status: "done"},
		},
	}
	snapshot.Source.Revision = agentconfig.PlanSnapshotRevision(snapshot.Source.Project, snapshot.Source.Group, snapshot.Source.Plan, snapshot.Files, snapshot.GuidanceFiles)
	set, err := taskSetFromPlanSnapshot(snapshot, "reviewer", []string{"read"}, agentconfig.TaskSetLimits{MaxParallel: 2, MaxAttempts: 1, MaxDuration: "30m"})
	if err != nil {
		t.Fatal(err)
	}
	if set.Source == nil || set.Source.Project != "project-a" || set.Source.Revision != snapshot.Source.Revision {
		t.Fatalf("imported source binding = %+v", set.Source)
	}
	if len(set.Tasks) != 1 || set.Tasks[0].ID != snapshot.Items[0].ID || set.Tasks[0].Brief != snapshot.Items[0].Text || set.Tasks[0].Role != "reviewer" {
		t.Fatalf("imported task set = %+v; want only the pending item with a stable id", set)
	}
	if set.Limits.MaxParallel != 2 || set.Limits.MaxAttempts != 1 || set.Limits.MaxDuration != "30m0s" {
		t.Fatalf("imported limits = %+v", set.Limits)
	}
	if got, want := len(set.AgentContext), len(snapshot.Files)+len(snapshot.GuidanceFiles); got != want {
		t.Fatalf("imported agent context contains %d files, want %d source and guidance files", got, want)
	}
}

func planSnapshotFixture(text, fileDigest string) agentconfig.PlanSnapshot {
	content := []byte(fileDigest)
	digest := sha256.Sum256(content)
	file := agentconfig.PlanSnapshotFile{Path: "context/plan/p.md", SHA256: hex.EncodeToString(digest[:]), Content: content}
	guidanceContent := []byte("project instruction revision " + fileDigest)
	guidanceDigest := sha256.Sum256(guidanceContent)
	guidance := agentconfig.PlanSnapshotFile{Path: "AGENTS.md", SHA256: hex.EncodeToString(guidanceDigest[:]), Content: guidanceContent}
	snapshot := agentconfig.PlanSnapshot{
		SchemaVersion: agentconfig.PlanSnapshotSchemaVersion,
		Source:        agentconfig.PlanSnapshotSource{Project: "project-a", Group: "group-a", Plan: file.Path},
		Files:         []agentconfig.PlanSnapshotFile{file},
		GuidanceFiles: []agentconfig.PlanSnapshotFile{guidance},
		Items: []agentconfig.PlanSnapshotItem{{
			ID:     agentconfig.PlanSnapshotItemID("project-a", "group-a", file.Path, "c1"),
			Source: file.Path, ChecklistID: "c1", Phase: "1", Text: text, Status: "todo",
		}},
	}
	snapshot.Source.Revision = agentconfig.PlanSnapshotRevision(snapshot.Source.Project, snapshot.Source.Group, snapshot.Source.Plan, snapshot.Files, snapshot.GuidanceFiles)
	return snapshot
}

func importedPlanFixture(t *testing.T, snapshot agentconfig.PlanSnapshot) agentconfig.TaskSet {
	t.Helper()
	set, err := taskSetFromPlanSnapshot(snapshot, "reviewer", nil, agentconfig.TaskSetLimits{MaxParallel: 1, MaxAttempts: 1, MaxDuration: "1m"})
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func TestTaskSetRepeatImportAndChangedRevisionRequireApproval(t *testing.T) {
	snapshot := planSnapshotFixture("Original approved work", strings.Repeat("a", 64))
	first := importedPlanFixture(t, snapshot)
	repeated := importedPlanFixture(t, snapshot)
	firstJSON, err := json.Marshal(first)
	if err != nil {
		t.Fatal(err)
	}
	repeatedJSON, err := json.Marshal(repeated)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(firstJSON, repeatedJSON) {
		t.Fatalf("repeat import changed candidate: first=%s repeated=%s", firstJSON, repeatedJSON)
	}

	store := delegation.NewOrchestrationStore(t.TempDir())
	approvedFirst, err := store.ApproveTaskSet(first, strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	changed := planSnapshotFixture("Changed after source revision", strings.Repeat("b", 64))
	second := importedPlanFixture(t, changed)
	if second.Tasks[0].ID != first.Tasks[0].ID || second.Source.Revision == first.Source.Revision {
		t.Fatalf("changed import lost stable task ID or source revision: first=%+v second=%+v", first, second)
	}
	firstAssignment, err := taskSetAssignmentDigest(first, first.Tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	secondAssignment, err := taskSetAssignmentDigest(second, second.Tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	if firstAssignment == secondAssignment {
		t.Fatal("changed instruction snapshot kept the task assignment digest")
	}
	active, err := store.ReadActiveTaskSet()
	if err != nil || active.Revision != approvedFirst.Revision {
		t.Fatalf("import alone changed active approval: active=%+v err=%v", active, err)
	}
	approvedSecond, err := store.ApproveTaskSet(second, strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	if approvedSecond.Revision != approvedFirst.Revision+1 {
		t.Fatalf("changed task set revision = %d, want explicit new revision after %d", approvedSecond.Revision, approvedFirst.Revision)
	}
}

func TestTaskSetResultExportStaysBoundToImportedPlanRevision(t *testing.T) {
	snapshot := planSnapshotFixture("Original approved work", strings.Repeat("a", 64))
	first := importedPlanFixture(t, snapshot)
	second := importedPlanFixture(t, planSnapshotFixture("Changed after source revision", strings.Repeat("b", 64)))
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, ".sdt.yaml"), []byte("project: project-a\ngroup: group-a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := delegation.NewOrchestrationStore(project)
	approvedFirst, err := store.ApproveTaskSet(first, strings.Repeat("d", 64))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApproveTaskSet(second, strings.Repeat("d", 64)); err != nil {
		t.Fatal(err)
	}
	assignmentDigest, err := taskSetAssignmentDigest(approvedFirst.TaskSet, approvedFirst.TaskSet.Tasks[0])
	if err != nil {
		t.Fatal(err)
	}
	resultTask := delegation.Task{
		ID: "taskset-result-fixture", TaskSetRevision: approvedFirst.Revision,
		TaskSetDigest: approvedFirst.Digest, TaskSetTaskID: first.Tasks[0].ID,
		TaskSetTaskDigest: assignmentDigest,
		Artifacts:         []delegation.Artifact{{Name: "answer.md", Path: "artifacts/answer.md"}},
	}
	if err := store.Create(resultTask); err != nil {
		t.Fatal(err)
	}
	artifactPath := filepath.Join(store.Root(), "tasks", resultTask.ID, "artifacts", "answer.md")
	if err := os.MkdirAll(filepath.Dir(artifactPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(artifactPath, []byte("Fixture answer"), 0o600); err != nil {
		t.Fatal(err)
	}
	exported, err := buildTaskResultExport(store, resultTask, "")
	if err != nil {
		t.Fatal(err)
	}
	if exported.TaskSet == nil || exported.TaskSet.Revision != approvedFirst.Revision || exported.TaskSet.PlanSource == nil || exported.TaskSet.PlanSource.Revision != snapshot.Source.Revision {
		t.Fatalf("result export lost its imported plan revision after reapproval: %+v", exported.TaskSet)
	}
	if len(exported.Artifacts) != 1 || exported.Artifacts[0].Content != "Fixture answer" {
		t.Fatalf("result export artifacts = %+v", exported.Artifacts)
	}
	t.Chdir(project)
	root := NewRootCmd()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"task", "result", resultTask.ID, "--export", "--format", "json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var commandExport taskResultExport
	if err := json.Unmarshal(output.Bytes(), &commandExport); err != nil {
		t.Fatalf("decode result export: %v\n%s", err, output.String())
	}
	if commandExport.TaskSet == nil || commandExport.TaskSet.PlanSource == nil || commandExport.TaskSet.PlanSource.Revision != snapshot.Source.Revision {
		t.Fatalf("CLI result export lost imported source revision: %+v", commandExport.TaskSet)
	}
}

func TestApprovedTaskSetMandateSurvivesPlanEditOrRemoval(t *testing.T) {
	for _, change := range []string{"edit", "remove"} {
		t.Run(change, func(t *testing.T) {
			project := t.TempDir()
			planPath := filepath.Join(project, "context", "plan", "p.md")
			if err := os.MkdirAll(filepath.Dir(planPath), 0o700); err != nil {
				t.Fatal(err)
			}
			originalPlan := []byte("Original plan")
			if err := os.WriteFile(planPath, originalPlan, 0o600); err != nil {
				t.Fatal(err)
			}
			planDigest := sha256.Sum256(originalPlan)
			snapshot := planSnapshotFixture("Original approved mandate", hex.EncodeToString(planDigest[:]))
			set := importedPlanFixture(t, snapshot)
			store := delegation.NewOrchestrationStore(project)
			config, err := store.ActivateConfig([]byte(`{"delegation":{}}`))
			if err != nil {
				t.Fatal(err)
			}
			approved, err := store.ApproveTaskSet(set, config.Digest)
			if err != nil {
				t.Fatal(err)
			}
			switch change {
			case "edit":
				if err := os.WriteFile(planPath, []byte("Edited plan with different tasks"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "remove":
				if err := os.Remove(planPath); err != nil {
					t.Fatal(err)
				}
			}
			var dispatched []taskStartRequest
			err = dispatchActiveTaskSetWithStart(context.Background(), project, store, func(_ context.Context, request taskStartRequest) error {
				dispatched = append(dispatched, request)
				return createScheduledTask(store, request)
			})
			if err != nil {
				t.Fatal(err)
			}
			if len(dispatched) != 1 || dispatched[0].Brief != "Original approved mandate" || dispatched[0].TaskSetRevision != approved.Revision {
				t.Fatalf("dispatch after source %s changed = %+v; want original approved mandate", change, dispatched)
			}
			retained, err := store.ReadTaskSet(approved.Revision)
			if err != nil {
				t.Fatal(err)
			}
			if retained.TaskSet.Source == nil || retained.TaskSet.Source.Revision != snapshot.Source.Revision || retained.TaskSet.Tasks[0].Brief != "Original approved mandate" {
				t.Fatalf("approved mandate changed after plan %s: %+v", change, retained.TaskSet)
			}
		})
	}
}

func TestTaskSetImportCommandReadsConfinedSnapshotAndDoesNotApprove(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, ".sdt.yaml"), []byte("project: project-a\ngroup: group-a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	snapshot := planSnapshotFixture("Imported work", "initial")
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(project, "context", ".tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "context", ".tmp", "snapshot.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(project)
	root := NewRootCmd()
	var output bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"task", "set", "import", "--file", "context/.tmp/snapshot.json", "--role", "reviewer", "--capability", "read", "--max-parallel", "1", "--max-attempts", "1", "--max-duration", "1m", "--format", "json"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	var imported agentconfig.TaskSet
	if err := json.Unmarshal(output.Bytes(), &imported); err != nil {
		t.Fatalf("decode imported task set: %v\n%s", err, output.String())
	}
	if imported.Source == nil || imported.Source.Revision != snapshot.Source.Revision || len(imported.Tasks) != 1 || imported.Tasks[0].ID != snapshot.Items[0].ID {
		t.Fatalf("import command result = %+v", imported)
	}
	store := delegation.NewOrchestrationStore(project)
	if _, err := store.ReadActiveTaskSet(); err == nil {
		t.Fatal("import command approved a task set without principal action")
	}
}

func postTaskSetApproval(t *testing.T, api taskAPI, request taskSetApproveRequest) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/v1/task-sets/approve", strings.NewReader(string(data)))
	response := httptest.NewRecorder()
	api.handleTaskSetApprove(response, req)
	return response
}

func TestTaskSetSchedulerRetriesPartialDispatchAndWaitsForAcceptedDependency(t *testing.T) {
	store := delegation.NewOrchestrationStore(t.TempDir())
	config, err := store.ActivateConfig([]byte(`{"delegation":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.ApproveTaskSet(taskSetForScheduler(), config.Digest)
	if err != nil {
		t.Fatal(err)
	}
	var firstRequests []taskStartRequest
	failedB := false
	start := func(_ context.Context, request taskStartRequest) error {
		firstRequests = append(firstRequests, request)
		if request.TaskSetTaskID == "b" && !failedB {
			failedB = true
			return errors.New("simulated transient dispatch failure")
		}
		return createScheduledTask(store, request)
	}
	if err := dispatchActiveTaskSetWithStart(context.Background(), t.TempDir(), store, start); err == nil {
		t.Fatal("first dispatch should report the injected partial failure")
	}
	if len(firstRequests) != 2 || firstRequests[0].TaskSetTaskID != "a" || firstRequests[1].TaskSetTaskID != "b" {
		t.Fatalf("initial dispatch requests = %#v; want a then failing b", firstRequests)
	}
	firstA := firstRequests[0]

	var retryRequests []taskStartRequest
	retry := func(_ context.Context, request taskStartRequest) error {
		retryRequests = append(retryRequests, request)
		return createScheduledTask(store, request)
	}
	if err := dispatchActiveTaskSetWithStart(context.Background(), t.TempDir(), store, retry); err != nil {
		t.Fatal(err)
	}
	if len(retryRequests) != 1 || retryRequests[0].TaskSetTaskID != "b" {
		t.Fatalf("retry requests = %#v; want only b while a is retained and c is blocked", retryRequests)
	}
	if retryRequests[0].TaskID != firstRequests[1].TaskID || retryRequests[0].RequestID != firstRequests[1].RequestID {
		t.Fatalf("retry identity changed: first=%+v retry=%+v", firstRequests[1], retryRequests[0])
	}
	for _, request := range firstRequests[:1] {
		if request.TaskID != firstA.TaskID || request.RequestID != firstA.RequestID {
			t.Fatalf("stable task identity changed: first=%+v", request)
		}
	}

	if err := store.Update(firstA.TaskID, "worker_started", "test worker started", func(task *delegation.Task) error {
		task.Status = delegation.TaskRunning
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(firstA.TaskID, "result_ready", "test result ready", func(task *delegation.Task) error {
		task.Status = delegation.TaskResultReady
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update(firstA.TaskID, "principal_accepted", "principal accepted test result", func(task *delegation.Task) error {
		task.Status = delegation.TaskAccepted
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var dependent []taskStartRequest
	if err := dispatchActiveTaskSetWithStart(context.Background(), t.TempDir(), store, func(_ context.Context, request taskStartRequest) error {
		dependent = append(dependent, request)
		return createScheduledTask(store, request)
	}); err != nil {
		t.Fatal(err)
	}
	if len(dependent) != 1 || dependent[0].TaskSetTaskID != "c" {
		t.Fatalf("dispatch after dependency acceptance = %#v; want c", dependent)
	}
}

func TestTaskSetSchedulerRequiresReapprovalAfterConfigChange(t *testing.T) {
	store := delegation.NewOrchestrationStore(t.TempDir())
	config, err := store.ActivateConfig([]byte(`{"delegation":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	set := agentconfig.TaskSet{
		SchemaVersion: agentconfig.TaskSetSchemaVersion,
		Limits:        agentconfig.TaskSetLimits{MaxParallel: 1, MaxAttempts: 1, MaxDuration: "1m"},
		Tasks:         []agentconfig.TaskSetTask{{ID: "only", Role: "reviewer", Brief: "Run the approved task"}},
	}
	if _, err := store.ApproveTaskSet(set, config.Digest); err != nil {
		t.Fatal(err)
	}
	changed, err := store.ActivateConfig([]byte(`{"delegation":{"trace":true}}`))
	if err != nil {
		t.Fatal(err)
	}
	var started int
	start := func(context.Context, taskStartRequest) error { started++; return nil }
	if err := dispatchActiveTaskSetWithStart(context.Background(), t.TempDir(), store, start); err == nil || !strings.Contains(err.Error(), "approve the task set again") {
		t.Fatalf("dispatch after config change error = %v, want explicit reapproval requirement", err)
	}
	if started != 0 {
		t.Fatalf("dispatched %d tasks after config change, want zero", started)
	}
	if _, err := store.ApproveTaskSet(set, changed.Digest); err != nil {
		t.Fatal(err)
	}
	if err := dispatchActiveTaskSetWithStart(context.Background(), t.TempDir(), store, start); err != nil {
		t.Fatal(err)
	}
	if started != 1 {
		t.Fatalf("dispatches after renewed approval = %d, want 1", started)
	}
}

func TestTaskSetDispatchRunsACPAndRetainsResultWithoutCorpus(t *testing.T) {
	project := t.TempDir()
	command := []string{os.Args[0], "-test.run=^TestTaskSetACPFixtureHelper$"}
	config := agentconfig.DelegationConfig{
		Agents: []agentconfig.DelegationAgentConfig{{
			Name: "fixture", Command: command, Model: "fixture/alternate", Roles: []string{"reviewer"},
			Capabilities: []string{"read"}, Concurrency: 1, Cooldown: "1s",
		}},
		MaxAttempts: 1, MaxDuration: "1m",
	}
	configFile, err := yaml.Marshal(struct {
		Delegation agentconfig.DelegationConfig `yaml:"delegation"`
	}{Delegation: config})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".sdt.yaml"), configFile, 0o600); err != nil {
		t.Fatal(err)
	}
	candidate, err := loadAgentConfigCandidate(project)
	if err != nil {
		t.Fatal(err)
	}
	store := delegation.NewOrchestrationStore(project)
	activeConfig, err := store.ActivateConfig(candidate)
	if err != nil {
		t.Fatal(err)
	}
	set := agentconfig.TaskSet{
		SchemaVersion: agentconfig.TaskSetSchemaVersion,
		Limits:        agentconfig.TaskSetLimits{MaxParallel: 1, MaxAttempts: 1, MaxDuration: "1m"},
		Tasks:         []agentconfig.TaskSetTask{{ID: "only", Role: "reviewer", Brief: "Use the offline ACP fixture", Capabilities: []string{"read"}}},
	}
	approved, err := store.ApproveTaskSet(set, activeConfig.Digest)
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Join(project, ".sdt", "agent", "fixture-workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(taskSetFixtureScriptEnv, string(acpfixture.ScriptAnswer))
	var dispatched int
	err = dispatchActiveTaskSetWithStart(context.Background(), project, store, func(_ context.Context, request taskStartRequest) error {
		dispatched++
		task := delegation.Task{
			ID: request.TaskID, Brief: request.Brief, Role: request.Role,
			TaskSetRevision: request.TaskSetRevision, TaskSetDigest: request.TaskSetDigest,
			TaskSetTaskID: request.TaskSetTaskID, TaskSetTaskDigest: request.TaskSetTaskDigest,
		}
		if err := store.Create(task); err != nil {
			return err
		}
		attemptID := "fixture-attempt"
		if err := store.Update(request.TaskID, "worker_started", "ACP fixture worker started", func(task *delegation.Task) error {
			task.Status = delegation.TaskRunning
			task.Attempts = append(task.Attempts, delegation.Attempt{ID: attemptID, Agent: "fixture", Model: "fixture/alternate", Status: string(delegation.TaskRunning), StartedAt: time.Now().UTC()})
			return nil
		}); err != nil {
			return err
		}
		return delegation.RunACPAttempt(context.Background(), delegation.ACPWorkerOptions{
			Store: store, TaskID: request.TaskID, AttemptID: attemptID, Agent: "fixture", Model: "fixture/alternate",
			Command: command, Workspace: workspace, Brief: request.Brief,
		})
	})
	if err != nil {
		t.Fatal(err)
	}
	if dispatched != 1 {
		t.Fatalf("dispatched tasks = %d, want 1", dispatched)
	}
	tasks, err := store.List()
	if err != nil || len(tasks) != 1 {
		t.Fatalf("retained tasks = %d, err=%v; want one task", len(tasks), err)
	}
	result := tasks[0]
	if result.TaskSetRevision != approved.Revision || result.TaskSetTaskID != "only" || result.Status != delegation.TaskResultReady {
		t.Fatalf("retained task does not match the approved dispatch: %+v", result)
	}
	if len(result.Artifacts) == 0 {
		t.Fatal("ACP result artifact was not retained")
	}
	artifact, err := store.ReadArtifact(result.ID, result.Artifacts[len(result.Artifacts)-1].Name+".md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(artifact), "Fixture answer") {
		t.Fatalf("retained result artifact does not contain the fixture answer: %q", artifact[:min(len(artifact), 120)])
	}
	if _, err := os.Stat(filepath.Join(project, "context")); !os.IsNotExist(err) {
		t.Fatalf("orchestration-only project unexpectedly has context directory: %v", err)
	}
}

func createScheduledTask(store *delegation.Store, request taskStartRequest) error {
	return store.Create(delegation.Task{
		ID: request.TaskID, Brief: request.Brief, Role: request.Role,
		TaskSetRevision: request.TaskSetRevision, TaskSetDigest: request.TaskSetDigest,
		TaskSetTaskID: request.TaskSetTaskID, TaskSetTaskDigest: request.TaskSetTaskDigest,
	})
}
