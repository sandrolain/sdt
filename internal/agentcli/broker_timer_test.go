//go:build unix

package agentcli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

func TestBrokerTimerTimestampForms(t *testing.T) {
	accepted := []string{"2030-01-01T00:00:00Z", "2030-01-01T10:00:00+02:00", "2030-01-01T10:00:00.250-05:30", "2030-01-01T10:00:00.5Z"}
	for _, value := range accepted {
		if err := validateCoordinatorTimerTimestamp(value); err != nil {
			t.Fatalf("%q rejected: %v", value, err)
		}
	}
	rejected := []string{
		"2030-01-01T0:00:00Z",       // one-digit hour
		"2030-01-01T00:00:00,5Z",    // comma fraction
		"2030-01-01T00:00:00+0200",  // offset without colon
		"2030-01-01T00:00:00+02:0x", // non-digit offset
		"2030-01-01T00:00:00+24:00", // hour out of range
		"2030-01-01T00:00:00+02:60", // minute out of range
		"2030-01-01T00",             // too short
	}
	for _, value := range rejected {
		if err := validateCoordinatorTimerTimestamp(value); err == nil {
			t.Fatalf("%q accepted", value)
		}
	}
}

func TestBrokerTimerLifecycleCreateListCancel(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	chdirBroker(t, root)
	publishBrokerPlan(t, env, "Timed work")
	due := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)

	if _, err := runBrokerCommand(t, "coordinator", "timer", "create", "--id", "t1", "--due-at", due, "--work-id", "nope", "--role", "reviewer"); err == nil || !strings.Contains(err.Error(), "not eligible") {
		t.Fatalf("timer for an ineligible assignment = %v", err)
	}
	if _, err := runBrokerCommand(t, "coordinator", "timer", "create", "--id", "t1", "--due-at", "tomorrow", "--work-id", "c1", "--role", "reviewer"); err == nil || !strings.Contains(err.Error(), "RFC3339") {
		t.Fatalf("timer with an invalid due-at = %v", err)
	}
	if _, err := runBrokerCommand(t, "coordinator", "timer", "create", "--id", "t1", "--due-at", "2030-01-01T10:00:00+25:00", "--work-id", "c1", "--role", "reviewer"); err == nil || !strings.Contains(err.Error(), "RFC3339") {
		t.Fatalf("timer with an out-of-range offset = %v", err)
	}

	out, err := runBrokerCommand(t, "coordinator", "timer", "create", "--id", "t1", "--due-at", due, "--work-id", "c1", "--role", "reviewer")
	if err != nil || !strings.Contains(out, "Timer t1 is scheduled") || !strings.Contains(out, "not running") {
		t.Fatalf("timer create = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "coordinator", "timer", "list")
	if err != nil || !strings.Contains(out, "t1 scheduled due_at=") || !strings.Contains(out, "target=context/plan/p.md#Phase 1/c1 role=reviewer") {
		t.Fatalf("timer list text = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "coordinator", "timer", "list")
	if err != nil {
		t.Fatalf("timer list json: %v", err)
	}
	var timers []delegation.CoordinatorTimer
	if err := json.Unmarshal([]byte(out), &timers); err != nil || len(timers) != 1 || timers[0].ID != "t1" {
		t.Fatalf("timer list json = %q (%v)", out, err)
	}

	out, err = runBrokerCommand(t, "coordinator", "timer", "cancel", "--id", "t1")
	if err != nil || !strings.Contains(out, "Timer t1 is cancelled.") {
		t.Fatalf("timer cancel = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "coordinator", "timer", "create", "--id", "t1", "--due-at", due, "--work-id", "c1", "--role", "reviewer")
	if err != nil || !strings.Contains(out, "cannot be reused") {
		t.Fatalf("reusing a cancelled timer ID = %q, %v", out, err)
	}
	if _, err := runBrokerCommand(t, "coordinator", "timer", "cancel", "--id", "missing"); err == nil {
		t.Fatal("cancelling an unknown timer succeeded")
	}
}

func TestBrokerTimerRequiresUsableAgentAndMandate(t *testing.T) {
	env := setupBrokerEnvironment(t)
	due := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)

	noAgent := brokerTempDir(t)
	writeBrokerFile(t, filepath.Join(noAgent, ".sdt.yaml"), []byte("project: broker-test\ngroup: broker-test\n"))
	chdirBroker(t, noAgent)
	if _, err := runBrokerCommand(t, "coordinator", "timer", "create", "--id", "t1", "--due-at", due, "--work-id", "c1", "--role", "reviewer"); err == nil || !strings.Contains(err.Error(), "agent.command") {
		t.Fatalf("timer without agent = %v", err)
	}

	missingAgent := brokerTempDir(t)
	writeBrokerFile(t, filepath.Join(missingAgent, ".sdt.yaml"), []byte("project: broker-test\ngroup: broker-test\nagent:\n  command: [\"/definitely/missing/agent\"]\n"))
	chdirBroker(t, missingAgent)
	if _, err := runBrokerCommand(t, "coordinator", "timer", "create", "--id", "t1", "--due-at", due, "--work-id", "c1", "--role", "reviewer"); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("timer with missing agent = %v", err)
	}

	root := writeBrokerProject(t, env, "")
	chdirBroker(t, root)
	publishBrokerPlan(t, env, "Timed work")
	if _, err := runBrokerCommand(t, "coordinator", "timer", "create", "--id", "t1", "--due-at", due, "--work-id", "c1", "--role", "backend"); err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("timer for an unauthorized role = %v", err)
	}
}

func TestBrokerTimerPublishesAndReportsRejection(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	chdirBroker(t, root)
	publishBrokerPlan(t, env, "Timed work")
	store := delegation.NewOrchestrationStore(root)
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	if _, err := runBrokerCommand(t, "coordinator", "timer", "create", "--id", "due1", "--due-at", past, "--work-id", "c1", "--role", "reviewer"); err != nil {
		t.Fatalf("create due timer: %v", err)
	}
	roles := []string{"reviewer"}
	if err := reconcileDueCoordinatorTimers(time.Now().UTC(), root, roles, store); err != nil {
		t.Fatalf("reconcile due timer: %v", err)
	}
	out, err := runBrokerCommand(t, "coordinator", "timer", "list")
	if err != nil || !strings.Contains(out, "due1 published") || !strings.Contains(out, "event=") {
		t.Fatalf("published timer list = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "coordinator", "timer", "cancel", "--id", "due1")
	if err != nil || !strings.Contains(out, "use existing task controls") {
		t.Fatalf("cancel of published timer = %q, %v", out, err)
	}

	// A later timer whose assignment changes is rejected with a stated reason.
	future := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if _, err := runBrokerCommand(t, "coordinator", "timer", "create", "--id", "drift", "--due-at", future, "--work-id", "c1", "--role", "reviewer"); err != nil {
		t.Fatalf("create drift timer: %v", err)
	}
	// Moving the checklist item to a later phase takes the timer's assignment out
	// of the active scope.
	revised := planSnapshotFixture("Revised work", "digest")
	revised.Items[0].Phase = "2"
	publishBrokerSnapshot(t, env, revised)
	// Reconcile at an instant after the drifted timer is due.
	if err := reconcileDueCoordinatorTimers(time.Now().Add(2*time.Hour).UTC(), root, roles, store); err != nil {
		t.Fatalf("reconcile drifted timer: %v", err)
	}
	out, err = runBrokerCommand(t, "coordinator", "timer", "list")
	if err != nil || !strings.Contains(out, "drift") || !strings.Contains(out, "reason=") {
		t.Fatalf("rejected timer list = %q, %v", out, err)
	}
}
