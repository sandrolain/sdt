//go:build unix

package agentcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

// recoveryRetainArtifact records a retained artifact with content on the task.
func recoveryRetainArtifact(t *testing.T, store *delegation.Store, id, name, content string) {
	t.Helper()
	dir := filepath.Join(store.Root(), "tasks", id, "artifacts")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeBrokerFile(t, filepath.Join(dir, name), []byte(content))
	recoveryMutate(t, store, id, func(task *delegation.Task) {
		task.Artifacts = append(task.Artifacts, delegation.Artifact{Name: name, Path: filepath.Join("artifacts", name)})
	})
}

func TestRecoveryStatusAndListRender(t *testing.T) {
	_, _, store := recoveryProject(t)
	recoveryPutTask(t, store, delegation.Task{ID: "read-status", Role: "reviewer"})
	recoveryMutate(t, store, "read-status", func(task *delegation.Task) {
		task.PlanReference = "context/plan/p.md"
		task.PlanPhase = "phase-1"
	})

	out, err := runBrokerCommand(t, "task", "status", "read-status")
	if err != nil || !strings.Contains(out, "read-status queued role=reviewer") {
		t.Fatalf("status text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "status", "read-status")
	if err != nil || !strings.Contains(out, `"read-status"`) {
		t.Fatalf("status json = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "task", "list")
	if err != nil || !strings.Contains(out, "read-status queued role=reviewer plan=context/plan/p.md phase=phase-1") {
		t.Fatalf("list text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "list")
	if err != nil || !strings.Contains(out, "read-status") {
		t.Fatalf("list json = %q, %v", out, err)
	}
	if _, err := runBrokerCommand(t, "task", "status", "absent-task"); err == nil {
		t.Fatal("status of an absent task succeeded")
	}
}

func TestRecoveryResultReadsArtifactsAndLog(t *testing.T) {
	_, _, store := recoveryProject(t)
	recoveryPutTask(t, store, delegation.Task{ID: "read-result"})
	if _, err := runBrokerCommand(t, "task", "result", "read-result"); err == nil || !strings.Contains(err.Error(), "no retained artifacts") {
		t.Fatalf("no artifacts error = %v", err)
	}
	recoveryRetainArtifact(t, store, "read-result", "report.md", "# Review\n")
	writeBrokerFile(t, filepath.Join(store.Root(), "tasks", "read-result", "artifacts", "worker.log"), []byte("worker output\n"))

	out, err := runBrokerCommand(t, "--format", "json", "task", "result", "read-result")
	if err != nil || !strings.Contains(out, "report.md") {
		t.Fatalf("artifact list = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "task", "result", "read-result", "report.md")
	if err != nil || out != "# Review\n" {
		t.Fatalf("artifact text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "result", "read-result", "report.md")
	if err != nil || !strings.Contains(out, "# Review") || !strings.Contains(out, `"artifact"`) {
		t.Fatalf("artifact json = %q, %v", out, err)
	}
	if _, err := runBrokerCommand(t, "task", "result", "read-result", "absent.md"); err == nil || !strings.Contains(err.Error(), "not recorded") {
		t.Fatalf("absent artifact error = %v", err)
	}
	out, err = runBrokerCommand(t, "task", "result", "read-result", "--log")
	if err != nil || out != "worker output\n" {
		t.Fatalf("worker log = %q, %v", out, err)
	}
}

func TestRecoveryResultExportValidatesFlags(t *testing.T) {
	_, _, store := recoveryProject(t)
	recoveryPutTask(t, store, delegation.Task{ID: "read-export"})
	recoveryRetainArtifact(t, store, "read-export", "notes.md", "notes\n")
	if _, err := runBrokerCommand(t, "task", "result", "read-export", "--export"); err == nil || !strings.Contains(err.Error(), "requires --format json or yaml") {
		t.Fatalf("text export error = %v", err)
	}
	if _, err := runBrokerCommand(t, "--format", "json", "task", "result", "read-export", "--export", "--log"); err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("export with log error = %v", err)
	}
	out, err := runBrokerCommand(t, "--format", "json", "task", "result", "read-export", "--export")
	if err != nil || !strings.Contains(out, "read-export") || !strings.Contains(out, "notes\\n") {
		t.Fatalf("export json = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "result", "read-export", "notes.md", "--export")
	if err != nil || !strings.Contains(out, "notes.md") {
		t.Fatalf("named export = %q, %v", out, err)
	}
	if _, err := runBrokerCommand(t, "--format", "json", "task", "result", "read-export", "absent.md", "--export"); err == nil || !strings.Contains(err.Error(), "not recorded") {
		t.Fatalf("absent export error = %v", err)
	}
	recoveryPutTask(t, store, delegation.Task{ID: "read-export-empty"})
	if _, err := runBrokerCommand(t, "--format", "json", "task", "result", "read-export-empty", "--export"); err == nil || !strings.Contains(err.Error(), "no retained artifacts") {
		t.Fatalf("empty export error = %v", err)
	}
}

func TestRecoveryInboxAndAvailabilityOutput(t *testing.T) {
	_, _, store := recoveryProject(t)
	out, err := runBrokerCommand(t, "task", "inbox", "list")
	if err != nil || !strings.Contains(out, "No task decisions are pending.") {
		t.Fatalf("empty inbox = %q, %v", out, err)
	}
	recoveryPutTask(t, store, delegation.Task{ID: "inbox-ready"})
	recoveryMoveTo(t, store, "inbox-ready", delegation.TaskResultReady)
	out, err = runBrokerCommand(t, "task", "inbox", "list")
	if err != nil || !strings.Contains(out, "inbox-ready result_ready") || !strings.Contains(out, "Next:") {
		t.Fatalf("inbox text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "inbox", "list")
	if err != nil || !strings.Contains(out, "inbox-ready") {
		t.Fatalf("inbox json = %q, %v", out, err)
	}

	now := time.Now()
	signal := delegation.FailureSignal{Kind: delegation.FailureQuota, Scope: "entry", Until: now.Add(time.Hour)}
	if _, err := store.RecordAvailabilityFailure("reviewer", "", signal, time.Hour, now); err != nil {
		t.Fatal(err)
	}
	out, err = runBrokerCommand(t, "task", "availability", "list")
	if err != nil || !strings.Contains(out, "entry:reviewer agent=reviewer") {
		t.Fatalf("availability text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "availability", "list")
	if err != nil || !strings.Contains(out, "entry:reviewer") {
		t.Fatalf("availability json = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "task", "availability", "reset", "entry:reviewer")
	if err != nil || !strings.Contains(out, "Availability exclusion reset: entry:reviewer") {
		t.Fatalf("reset text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "availability", "reset", "entry:reviewer")
	if err != nil || !strings.Contains(out, `"reset"`) {
		t.Fatalf("reset json = %q, %v", out, err)
	}
}

func TestRecoveryMessagesRoundTripAndSanitize(t *testing.T) {
	env, root, _ := recoveryProject(t)
	store := createWorkerTask(t, root, "msg-task", workerDelegation(env.exe))
	recoveryRetainArtifact(t, store, "msg-task", "brief.md", "brief\n")

	out, err := runBrokerCommand(t, "task", "message", "send", "msg-task", "--from", "principal", "--to", "reviewer", "--text", "hello\x07 there", "--artifact", "brief.md")
	if err != nil || !strings.Contains(out, "Task message 1 recorded") {
		t.Fatalf("send text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "task", "message", "list", "msg-task")
	if err != nil || !strings.Contains(out, "hello there") || strings.Contains(out, "\x07") || !strings.Contains(out, "Artifact: brief.md") {
		t.Fatalf("list text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "task", "message", "list", "msg-task", "--as", "reviewer")
	if err != nil || !strings.Contains(out, "hello") {
		t.Fatalf("filtered list = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "message", "send", "msg-task", "--from", "principal", "--to", "reviewer", "--text", "second")
	if err != nil || !strings.Contains(out, "second") {
		t.Fatalf("send json = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "message", "list", "msg-task")
	if err != nil || !strings.Contains(out, "second") {
		t.Fatalf("list json = %q, %v", out, err)
	}
	if _, err := runBrokerCommand(t, "task", "message", "send", "msg-task", "--from", "principal", "--to", "reviewer", "--text", "x", "--artifact", "absent.md"); err == nil {
		t.Fatal("message referencing an absent artifact was recorded")
	}
}

func TestRecoveryWaitReportsCompletionAndTimeout(t *testing.T) {
	_, _, store := recoveryProject(t)
	recoveryPutTask(t, store, delegation.Task{ID: "wait-done"})
	recoveryMoveTo(t, store, "wait-done", delegation.TaskCompleted)
	recoveryPutTask(t, store, delegation.Task{ID: "wait-queued"})

	out, err := runBrokerCommand(t, "task", "wait", "wait-done", "--timeout", "5s")
	if err != nil || !strings.Contains(out, "satisfied=true") {
		t.Fatalf("wait completed text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "task", "wait", "wait-done", "wait-queued", "--all", "--timeout", "200ms")
	if !strings.Contains(out, "wait-done") || !strings.Contains(out, "timed_out") {
		t.Fatalf("wait all json = %q, %v", out, err)
	}
	if _, err := runBrokerCommand(t, "task", "wait", "wait-done", "--any", "--all"); err == nil {
		t.Fatal("mutually exclusive wait modes accepted")
	}
}

func TestRecoverySafeTaskMessageTextKeepsLayout(t *testing.T) {
	if got := safeTaskMessageText("a\x00b\tc\nd\x1b[0m"); got != "ab\tc\nd[0m" {
		t.Fatalf("sanitized text = %q", got)
	}
}
