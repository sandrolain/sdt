//go:build unix

package agentcli

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

// recoveryPermissionRecords is a fixed set of permission records covering each
// disposition and the escalation filter.
func recoveryPermissionRecords() []delegation.PermissionRecord {
	return []delegation.PermissionRecord{
		{RequestID: "req-pending", AttemptID: "attempt-1", Capability: "fs.write", Operation: "write", Scope: "src", Source: delegation.PermissionSourcePrincipal, Disposition: delegation.PermissionPending},
		{RequestID: "req-user", AttemptID: "attempt-1", Capability: "net", Operation: "fetch", Scope: "host", Source: delegation.PermissionUser, Disposition: delegation.PermissionPending, Escalation: "outside mandate"},
		{RequestID: "req-stale", AttemptID: "attempt-1", Capability: "shell", Operation: "run", Scope: "tests", Source: delegation.PermissionSourcePrincipal, Disposition: "stale"},
	}
}

func TestRecoveryPermissionListFilters(t *testing.T) {
	_, _, store := recoveryProject(t)
	recoveryPutTask(t, store, delegation.Task{ID: "perm-task"})
	recoveryMutate(t, store, "perm-task", func(task *delegation.Task) { task.Permissions = recoveryPermissionRecords() })

	out, err := runBrokerCommand(t, "task", "permissions", "list", "perm-task")
	if err != nil || !strings.Contains(out, "req-pending pending fs.write/write/src source=principal") || !strings.Contains(out, "req-stale stale") {
		t.Fatalf("list text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "task", "permissions", "list", "perm-task", "--source", "user")
	if err != nil || strings.Contains(out, "req-pending") || !strings.Contains(out, `escalation="outside mandate"`) {
		t.Fatalf("source filter = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "task", "permissions", "list", "perm-task", "--outcome", "stale")
	if err != nil || !strings.Contains(out, "req-stale") || strings.Contains(out, "req-user") {
		t.Fatalf("outcome filter = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "task", "permissions", "list", "perm-task", "--escalated")
	if err != nil || !strings.Contains(out, "req-user") || strings.Contains(out, "req-pending") {
		t.Fatalf("escalated filter = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "permissions", "list", "perm-task", "--escalated")
	if err != nil || !strings.Contains(out, "req-user") || strings.Contains(out, "req-pending") {
		t.Fatalf("json escalated = %q, %v", out, err)
	}
}

func TestRecoveryPermissionResolveRefusals(t *testing.T) {
	_, _, store := recoveryProject(t)
	recoveryPutTask(t, store, delegation.Task{ID: "perm-resolve"})
	recoveryMutate(t, store, "perm-resolve", func(task *delegation.Task) { task.Permissions = recoveryPermissionRecords() })

	for _, args := range [][]string{
		{"task", "permissions", "resolve", "perm-resolve", "req-pending", "--source", "bogus", "--rationale", "why"},
		{"task", "permissions", "resolve", "perm-resolve", "req-pending", "--source", "user"},
		{"task", "permissions", "resolve", "perm-resolve", "req-pending", "--source", "principal", "--rationale", "why"},
	} {
		if _, err := runBrokerCommand(t, args...); err == nil {
			t.Fatalf("invalid authority accepted: %v", args)
		}
	}
	if _, err := runBrokerCommand(t, "task", "permissions", "resolve", "perm-resolve", "req-stale", "--source", "user", "--rationale", "why"); err == nil || !strings.Contains(err.Error(), "is not pending") {
		t.Fatalf("non-pending resolve error = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "permissions", "resolve", "perm-resolve", "req-pending", "--source", "user", "--rationale", "why"); err == nil {
		t.Fatal("resolve without a live attempt succeeded")
	}
}

func TestRecoveryPermissionResolveBatchInput(t *testing.T) {
	_, root, store := recoveryProject(t)
	recoveryPutTask(t, store, delegation.Task{ID: "perm-batch"})
	base := []string{"task", "permissions", "resolve-batch", "perm-batch", "--source", "user", "--rationale", "reviewed"}
	withArgs := func(extra ...string) []string { return append(append([]string(nil), base...), extra...) }

	if _, err := runBrokerCommand(t, withArgs("--decisions", "decisions: []")...); err == nil || !strings.Contains(err.Error(), "at least one decision") {
		t.Fatalf("empty decisions error = %v", err)
	}
	if _, err := runBrokerCommand(t, withArgs("--decisions", "decisions: [")...); err == nil || !strings.Contains(err.Error(), "decode permission batch input") {
		t.Fatalf("malformed decisions error = %v", err)
	}
	if _, err := runBrokerCommand(t, withArgs("--decisions", "x", "--decisions-file", "y")...); err == nil || !strings.Contains(err.Error(), "use either") {
		t.Fatalf("both inputs error = %v", err)
	}
	if _, err := runBrokerCommand(t, withArgs()...); err == nil || !strings.Contains(err.Error(), "is required") {
		t.Fatalf("missing input error = %v", err)
	}
	if _, err := runBrokerCommand(t, withArgs("--decisions-file", filepath.Join(root, "absent.yaml"))...); err == nil {
		t.Fatal("absent decisions file accepted")
	}
	decisions := filepath.Join(root, "decisions.yaml")
	writeBrokerFile(t, decisions, []byte("decisions:\n  - request_id: req-1\n    option_id: allow\n"))
	if _, err := runBrokerCommand(t, withArgs("--decisions-file", decisions)...); err == nil || !strings.Contains(err.Error(), "has no attempt with pending permissions") {
		t.Fatalf("no attempt error = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "permissions", "resolve-batch", "perm-batch", "--decisions", "decisions: []", "--source", "bogus", "--rationale", "x"); err == nil || !strings.Contains(err.Error(), "--source must be") {
		t.Fatalf("authority checked after input error = %v", err)
	}
}

func TestRecoveryPermissionHelpers(t *testing.T) {
	for _, test := range []struct {
		source, rationale, mandate string
		wantErr                    string
	}{
		{"principal", "why", "mandate-1", ""},
		{"user", "why", "", ""},
		{"robot", "why", "", "--source must be"},
		{"user", "  ", "", "--rationale"},
		{"principal", "why", "", "--mandate"},
	} {
		err := validatePermissionAuthority(test.source, test.rationale, test.mandate)
		if (err == nil) != (test.wantErr == "") || (err != nil && !strings.Contains(err.Error(), test.wantErr)) {
			t.Errorf("validatePermissionAuthority(%+v) = %v", test, err)
		}
	}

	records := recoveryPermissionRecords()
	if record, err := pendingPermission(records, "req-user"); err != nil || record.RequestID != "req-user" {
		t.Fatalf("pending lookup = %+v, %v", record, err)
	}
	if _, err := pendingPermission(records, "req-stale"); err == nil {
		t.Fatal("stale permission reported as pending")
	}

	root := brokerTempDir(t)
	if _, err := currentPermissionPolicyVersion(root); err == nil {
		t.Fatal("policy version read without a project configuration")
	}
	writeBrokerFile(t, filepath.Join(root, ".sdt.yaml"), []byte("project: p\ngroup: p\n"))
	first, err := currentPermissionPolicyVersion(root)
	if err != nil || len(first) != 64 {
		t.Fatalf("policy version = %q, %v", first, err)
	}
	again, err := currentPermissionPolicyVersion(root)
	if err != nil || again != first {
		t.Fatalf("policy version is not stable: %q != %q (%v)", again, first, err)
	}
}

func TestRecoveryOutputPermissionResolution(t *testing.T) {
	_, _, store := recoveryProject(t)
	recoveryPutTask(t, store, delegation.Task{ID: "perm-output"})

	text := &cobra.Command{Use: "test"}
	text.PersistentFlags().String("format", formatText, "format")
	var textOut bytes.Buffer
	text.SetOut(&textOut)
	if err := outputPermissionResolution(text, "perm-output", []string{"req-1", "req-2"}); err != nil || !strings.Contains(textOut.String(), "Recorded 2 permission decision(s)") {
		t.Fatalf("text resolution = %q, %v", textOut.String(), err)
	}

	jsonCmd := &cobra.Command{Use: "test"}
	jsonCmd.PersistentFlags().String("format", formatJSON, "format")
	var jsonOut bytes.Buffer
	jsonCmd.SetOut(&jsonOut)
	if err := outputPermissionResolution(jsonCmd, "perm-output", []string{"req-1"}); err != nil || !strings.Contains(jsonOut.String(), "req-1") {
		t.Fatalf("json resolution = %q, %v", jsonOut.String(), err)
	}
	if err := outputPermissionResolution(jsonCmd, "absent-task", nil); err == nil {
		t.Fatal("resolution output for an absent task succeeded")
	}
}

func TestRecoveryTaskSetInspectionAndErrors(t *testing.T) {
	_, root, _ := recoveryProject(t)
	store := delegation.NewOrchestrationStore(root)
	if _, err := runBrokerCommand(t, "task", "set", "show"); err == nil {
		t.Fatal("show without an active task set succeeded")
	}
	if _, err := runBrokerCommand(t, "task", "set", "show", "abc"); err == nil || !strings.Contains(err.Error(), "invalid task-set revision") {
		t.Fatalf("invalid revision error = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "set", "show", "0"); err == nil {
		t.Fatal("revision zero accepted")
	}
	active, err := store.ActivateConfig([]byte(`{"delegation":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApproveTaskSet(taskSetForScheduler(), active.Digest); err != nil {
		t.Fatal(err)
	}
	out, err := runBrokerCommand(t, "task", "set", "show")
	if err != nil || !strings.Contains(out, "task set revision 1 (active=true, tasks=3") {
		t.Fatalf("active show = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "set", "show", "1")
	if err != nil || !strings.Contains(out, `"revision"`) {
		t.Fatalf("json show = %q, %v", out, err)
	}
	if _, err := runBrokerCommand(t, "task", "set", "show", "9"); err == nil {
		t.Fatal("absent revision shown")
	}

	if _, err := runBrokerCommand(t, "task", "set", "approve"); err == nil || !strings.Contains(err.Error(), "--file is required") {
		t.Fatalf("approve without file error = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "set", "approve", "--file", "../outside.json"); err == nil || !strings.Contains(err.Error(), "must stay inside the project") {
		t.Fatalf("approve escaping file error = %v", err)
	}
}

func TestRecoveryTaskSetCommandsRequireProject(t *testing.T) {
	outside := t.TempDir()
	t.Chdir(outside)
	if _, err := runBrokerCommand(t, "task", "set", "show"); err == nil || !strings.Contains(err.Error(), "no SDT project found") {
		t.Fatalf("show outside project error = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "set", "approve", "--file", "x.json"); err == nil || !strings.Contains(err.Error(), "no SDT project found") {
		t.Fatalf("approve outside project error = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "set", "import", "--file", "x.json", "--role", "reviewer", "--max-parallel", "1", "--max-attempts", "1", "--max-duration", "1m"); err == nil || !strings.Contains(err.Error(), "no SDT project found") {
		t.Fatalf("import outside project error = %v", err)
	}
}

func TestRecoveryTaskSetImportYAMLSnapshot(t *testing.T) {
	_, root, _ := recoveryProject(t)
	data, err := yaml.Marshal(planSnapshotFixture("Review the YAML plan", "yaml-digest"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "context", "plan"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeBrokerFile(t, filepath.Join(root, "context", "plan", "snapshot.yaml"), data)
	out, err := runBrokerCommand(t, "--format", "json", "task", "set", "import", "--file", "context/plan/snapshot.yaml", "--role", "reviewer", "--max-parallel", "1", "--max-attempts", "1", "--max-duration", "1m")
	if err != nil || !strings.Contains(out, "Review the YAML plan") {
		t.Fatalf("yaml import = %q, %v", out, err)
	}
	writeBrokerFile(t, filepath.Join(root, "context", "plan", "two.yaml"), append(append([]byte(nil), data...), []byte("---\nextra: 1\n")...))
	if _, err := runBrokerCommand(t, "task", "set", "import", "--file", "context/plan/two.yaml", "--role", "reviewer", "--max-parallel", "1", "--max-attempts", "1", "--max-duration", "1m"); err == nil || !strings.Contains(err.Error(), "exactly one document") {
		t.Fatalf("multi-document import error = %v", err)
	}
}

func TestRecoveryDecodeTaskSetInput(t *testing.T) {
	if _, err := decodeTaskSetInput([]byte(`{"schema_version":1}`)); err != nil {
		t.Fatalf("valid JSON task set: %v", err)
	}
	for _, input := range []string{`{"unknown": true}`, `{} {}`, "bogus: 1\n", "a: [\n", "---\n{}\n---\n{}\n"} {
		if _, err := decodeTaskSetInput([]byte(input)); err == nil {
			t.Errorf("malformed task-set input accepted: %q", input)
		}
	}
}

func TestRecoveryReadConfinedProjectFileBoundaries(t *testing.T) {
	root := brokerTempDir(t)
	writeBrokerFile(t, filepath.Join(root, "small.json"), []byte("12345"))
	if err := os.MkdirAll(filepath.Join(root, "dir"), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside.json")
	writeBrokerFile(t, outside, []byte("escape"))
	if err := os.Symlink(outside, filepath.Join(root, "escape.json")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/etc/passwd", "..", ".", "../outside.json", "absent.json", "dir", "escape.json", "small.json"} {
		if _, err := readConfinedProjectFile(root, path, "task-set", 3); err == nil {
			t.Errorf("readConfinedProjectFile(%q) accepted", path)
		}
	}
	if data, err := readConfinedProjectFile(root, "small.json", "task-set", 16); err != nil || string(data) != "12345" {
		t.Fatalf("confined read = %q, %v", data, err)
	}
}

func TestRecoveryTaskSetApproveHTTPStatusAndMethod(t *testing.T) {
	for _, test := range []struct {
		err  error
		want int
	}{
		{delegation.ErrInvalidRequest, http.StatusBadRequest},
		{errors.Join(errors.New("wrapped"), delegation.ErrRequestConflict), http.StatusConflict},
		{errors.New("disk failure"), http.StatusInternalServerError},
	} {
		if got := taskSetApproveHTTPStatus(test.err); got != test.want {
			t.Errorf("status(%v) = %d, want %d", test.err, got, test.want)
		}
	}

	api := taskAPI{}
	response := httptest.NewRecorder()
	api.handleTaskSetApprove(response, httptest.NewRequest(http.MethodGet, "/v1/task-sets/approve", nil))
	if response.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET approval status = %d, want 405", response.Code)
	}
	response = httptest.NewRecorder()
	api.handleTaskSetApprove(response, httptest.NewRequest(http.MethodPost, "/v1/task-sets/approve", strings.NewReader("{not json")))
	if response.Code != http.StatusBadRequest {
		t.Fatalf("malformed approval status = %d, want 400", response.Code)
	}
}

func TestRecoveryTaskSetFromPlanSnapshotBuildsTasks(t *testing.T) {
	if _, err := taskSetFromPlanSnapshot(planSnapshotFixture("Plan", "d"), "reviewer", []string{"read"}, agentconfig.TaskSetLimits{MaxParallel: 1, MaxAttempts: 1, MaxDuration: "1m"}); err != nil {
		t.Fatalf("task set from snapshot: %v", err)
	}
}
