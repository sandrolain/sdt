//go:build unix

package agentcli

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

// brokerIdentity returns an identity whose token is what verifyCoordinatorOwnership
// compares; the PID is never inspected by the service pass itself.
func brokerIdentity(token string) delegation.ProcessIdentity {
	return delegation.ProcessIdentity{PID: 2147483646, GroupID: 2147483646, StartToken: token}
}

func recordBrokerOwner(t *testing.T, store *delegation.Store, identity delegation.ProcessIdentity) {
	t.Helper()
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &identity, Mode: delegation.CoordinatorBrokerManual}); err != nil {
		t.Fatal(err)
	}
}

// runBrokerServiceFor runs one or more service passes and returns after the
// bounded context expires, which is how the service exits.
func runBrokerServiceFor(t *testing.T, root string, store *delegation.Store, identity delegation.ProcessIdentity, budget time.Duration) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	return runCoordinatorService(ctx, root, store, identity)
}

const brokerDueSchedule = `coordinator:
  schedules:
    - id: nightly
      plan: context/plan/p.md
      phase: Phase 1
      work_id: c1
      role: reviewer
      due_at: "2020-01-01T00:00:00Z"
`

func findBrokerEvent(t *testing.T, store *delegation.Store, match func(delegation.CoordinatorEvent) bool) (delegation.CoordinatorEvent, bool) {
	t.Helper()
	events, err := store.CoordinatorEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if match(event) {
			return event, true
		}
	}
	return delegation.CoordinatorEvent{}, false
}

func TestBrokerServicePassDispatchesDueScheduleThroughAgent(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, brokerDueSchedule)
	publishBrokerPlan(t, env, "Scheduled work")
	store := delegation.NewOrchestrationStore(root)
	identity := brokerIdentity(strings.Repeat("e", 32))
	recordBrokerOwner(t, store, identity)

	if err := runBrokerServiceFor(t, root, store, identity, 1500*time.Millisecond); err != nil {
		t.Fatalf("service pass = %v", err)
	}
	event, ok := findBrokerEvent(t, store, func(event delegation.CoordinatorEvent) bool { return event.ScheduleID == "nightly" })
	if !ok {
		t.Fatal("due schedule did not enqueue an event")
	}
	if event.Status != delegation.CoordinatorEventAcknowledged || event.Kind != delegation.CoordinatorEventTimer {
		t.Fatalf("scheduled event = %+v", event)
	}
	var sawStart bool
	for _, call := range brokerInvocations(t, env) {
		if len(call) >= 4 && call[0] == "sdtagent" && call[1] == "task" && call[2] == "start" {
			sawStart = true
			if !strings.Contains(strings.Join(call, " "), "--role reviewer") || !strings.Contains(strings.Join(call, " "), "--phase Phase 1") {
				t.Fatalf("dispatch arguments = %q", call)
			}
		}
	}
	if !sawStart {
		t.Fatalf("scheduled work was not dispatched; invocations = %q", brokerInvocations(t, env))
	}
}

func TestBrokerServiceRecordsDispatchFailureOnScheduledEvent(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, brokerDueSchedule)
	publishBrokerPlan(t, env, "Scheduled work")
	writeBrokerFile(t, filepath.Join(env.fake, "agent-fail"), nil)
	store := delegation.NewOrchestrationStore(root)
	identity := brokerIdentity(strings.Repeat("f", 32))
	recordBrokerOwner(t, store, identity)

	if err := runBrokerServiceFor(t, root, store, identity, 1500*time.Millisecond); err != nil {
		t.Fatalf("service pass = %v", err)
	}
	event, ok := findBrokerEvent(t, store, func(event delegation.CoordinatorEvent) bool { return event.ScheduleID == "nightly" })
	if !ok {
		t.Fatal("due schedule did not enqueue an event")
	}
	if event.Status == delegation.CoordinatorEventAcknowledged || event.LastError == "" {
		t.Fatalf("dispatch failure was not recorded on the event: %+v", event)
	}
}

func TestBrokerServiceCancelsScheduleThatIsNoLongerEligible(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, strings.Replace(brokerDueSchedule, "work_id: c1", "work_id: missing", 1))
	publishBrokerPlan(t, env, "Scheduled work")
	store := delegation.NewOrchestrationStore(root)
	identity := brokerIdentity(strings.Repeat("0", 32))
	recordBrokerOwner(t, store, identity)

	if err := runBrokerServiceFor(t, root, store, identity, 1500*time.Millisecond); err != nil {
		t.Fatalf("service pass = %v", err)
	}
	event, ok := findBrokerEvent(t, store, func(event delegation.CoordinatorEvent) bool { return event.ScheduleID == "nightly" })
	if !ok || event.Status != delegation.CoordinatorEventCancelled || !strings.Contains(event.LastError, "no longer eligible") {
		t.Fatalf("ineligible scheduled event = %+v (found %v)", event, ok)
	}
	for _, call := range brokerInvocations(t, env) {
		if len(call) > 1 && call[0] == "sdtagent" {
			t.Fatalf("ineligible work was dispatched: %q", call)
		}
	}
}

func TestBrokerServiceRejectsConfigurationDrift(t *testing.T) {
	env := setupBrokerEnvironment(t)
	store := func(root string) *delegation.Store { return delegation.NewOrchestrationStore(root) }

	noAgent := brokerTempDir(t)
	writeBrokerFile(t, noAgent+"/.sdt.yaml", []byte("project: broker-test\ngroup: broker-test\n"))
	if err := runBrokerServiceFor(t, noAgent, store(noAgent), brokerIdentity(strings.Repeat("1", 32)), time.Second); err == nil || !strings.Contains(err.Error(), "agent.command") {
		t.Fatalf("service without agent command = %v", err)
	}

	noRoles := brokerTempDir(t)
	writeBrokerFile(t, noRoles+"/.sdt.yaml", []byte("project: broker-test\ngroup: broker-test\nagent:\n  command: [\""+env.exe+"\"]\n"))
	if err := runBrokerServiceFor(t, noRoles, store(noRoles), brokerIdentity(strings.Repeat("2", 32)), time.Second); err == nil || !strings.Contains(err.Error(), "delegation.agents") {
		t.Fatalf("service without roles = %v", err)
	}

	root := writeBrokerProject(t, env, "")
	owner := store(root)
	recordBrokerOwner(t, owner, brokerIdentity(strings.Repeat("3", 32)))
	if err := runBrokerServiceFor(t, root, owner, brokerIdentity(strings.Repeat("4", 32)), time.Second); err == nil || !strings.Contains(err.Error(), "ownership changed") {
		t.Fatalf("service with a superseded owner = %v", err)
	}
}

func TestBrokerProcessEventRequiresInitializedConversation(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	cfg, _, err := loadCoordinatorProject(root)
	if err != nil {
		t.Fatal(err)
	}
	err = processCLIProjectCoordinatorEvent(context.Background(), root, store, cfg, []string{"reviewer"}, "owner", delegation.CoordinatorEvent{ID: "e1"})
	if err == nil || !strings.Contains(err.Error(), "conversation is not initialized") {
		t.Fatalf("event without conversation = %v", err)
	}
}

func TestBrokerProcessProjectCancelsOrphanedAndInvalidSchedules(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, brokerDueSchedule)
	publishBrokerPlan(t, env, "Scheduled work")
	store := delegation.NewOrchestrationStore(root)
	if err := store.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	orphan := delegation.CoordinatorEvent{ID: "orphan1", Kind: delegation.CoordinatorEventTimer, ConversationID: "projectbot",
		DestinationChatID: delegation.CoordinatorChatMain, ScheduleID: "removed", OccurrenceAt: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), Payload: []byte(`{}`)}
	if err := store.EnqueueCoordinatorEvent(orphan); err != nil {
		t.Fatal(err)
	}
	cfg, projectRoot, err := loadCoordinatorProject(root)
	if err != nil || projectRoot != root {
		t.Fatal(err)
	}
	if err := processProjectCoordinator(context.Background(), root, store, cfg, []string{"reviewer"}, "owner"); err != nil {
		t.Fatalf("process with due schedule = %v", err)
	}
	event, ok := findBrokerEvent(t, store, func(event delegation.CoordinatorEvent) bool { return event.ID == "orphan1" })
	if !ok || event.Status != delegation.CoordinatorEventCancelled {
		t.Fatalf("orphaned schedule event = %+v", event)
	}

	invalid := writeBrokerProject(t, env, "coordinator:\n  schedules:\n    - id: bad\n      plan: context/plan/p.md\n      phase: Phase 1\n      work_id: c1\n      role: reviewer\n      due_at: \"2020-01-01T00:00:00Z\"\n      every: never\n")
	invalidStore := delegation.NewOrchestrationStore(invalid)
	if err := invalidStore.SetCoordinatorConversation(delegation.CoordinatorConversation{ID: "projectbot"}); err != nil {
		t.Fatal(err)
	}
	invalidCfg, _, err := loadCoordinatorProject(invalid)
	if err != nil {
		t.Fatal(err)
	}
	if err := processProjectCoordinator(context.Background(), invalid, invalidStore, invalidCfg, []string{"reviewer"}, "owner"); err == nil || !strings.Contains(err.Error(), "every must be a positive duration") {
		t.Fatalf("invalid schedule error = %v", err)
	}
}
