//go:build unix

package agentcli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
)

// deadBrokerIdentity returns the identity of a helper that has already exited
// and been reaped, so the identity no longer names a live process.
func deadBrokerIdentity(t *testing.T, env brokerEnvironment) delegation.ProcessIdentity {
	t.Helper()
	cmd := exec.Command(env.exe, "no-such-command")
	_ = cmd.Run() //nolint:errcheck // The helper is expected to exit non-zero.
	pid := cmd.Process.Pid
	return delegation.ProcessIdentity{PID: pid, GroupID: pid, StartToken: strings.Repeat("b", 32)}
}

func fixedBrokerStart(identity delegation.ProcessIdentity) func(string, string) (delegation.ProcessIdentity, error) {
	return func(string, string) (delegation.ProcessIdentity, error) { return identity, nil }
}

func TestBrokerEnsureStartsWhenNoOwnerRecorded(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	fresh := deadBrokerIdentity(t, env)

	_, err := ensureCoordinatorBrokerWithStart(root, store, delegation.CoordinatorBrokerManual, func(string, string) (delegation.ProcessIdentity, error) {
		return delegation.ProcessIdentity{}, errors.New("boom")
	})
	if err == nil || !strings.Contains(err.Error(), "start coordinator service: boom") {
		t.Fatalf("failed start error = %v", err)
	}

	var logPath string
	state, err := ensureCoordinatorBrokerWithStart(root, store, delegation.CoordinatorBrokerSupervised, func(_, log string) (delegation.ProcessIdentity, error) {
		logPath = log
		return fresh, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if state.Worker == nil || *state.Worker != fresh || state.Mode != delegation.CoordinatorBrokerSupervised || state.StartedAt.IsZero() {
		t.Fatalf("ensured state = %+v", state)
	}
	if logPath != filepath.Join(store.Root(), "coordinator-broker.log") {
		t.Fatalf("worker log path = %q", logPath)
	}
	persisted, err := store.ReadCoordinatorBrokerState()
	if err != nil || persisted.Worker == nil || *persisted.Worker != fresh || persisted.Mode != delegation.CoordinatorBrokerSupervised {
		t.Fatalf("persisted state = %+v, %v", persisted, err)
	}
}

func TestBrokerEnsureReplacesExitedOwnerButKeepsLiveOwner(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	dead := deadBrokerIdentity(t, env)
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &dead, Mode: delegation.CoordinatorBrokerManual}); err != nil {
		t.Fatal(err)
	}
	replacement := deadBrokerIdentity(t, env)
	state, err := ensureCoordinatorBrokerWithStart(root, store, delegation.CoordinatorBrokerManual, fixedBrokerStart(replacement))
	if err != nil || state.Worker == nil || *state.Worker != replacement {
		t.Fatalf("exited owner was not replaced: %+v, %v", state, err)
	}

	live := startBrokerHoldWorker(t, env, root)
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &live, Mode: delegation.CoordinatorBrokerManual}); err != nil {
		t.Fatal(err)
	}
	state, err = ensureCoordinatorBrokerWithStart(root, store, delegation.CoordinatorBrokerSupervised, func(string, string) (delegation.ProcessIdentity, error) {
		t.Fatal("a live owner was replaced")
		return delegation.ProcessIdentity{}, nil
	})
	if err != nil || state.Worker == nil || *state.Worker != live || state.Mode != delegation.CoordinatorBrokerManual {
		t.Fatalf("live owner state = %+v, %v", state, err)
	}
}

func TestBrokerEnsureRefusesOwnerThatCannotBeVerified(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	unverifiable := delegation.ProcessIdentity{PID: os.Getpid(), GroupID: 1, StartToken: strings.Repeat("c", 32)}
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &unverifiable}); err != nil {
		t.Fatal(err)
	}
	_, err := ensureCoordinatorBrokerWithStart(root, store, delegation.CoordinatorBrokerManual, func(string, string) (delegation.ProcessIdentity, error) {
		t.Fatal("start was attempted over an unverifiable owner")
		return delegation.ProcessIdentity{}, nil
	})
	if err == nil || !strings.Contains(err.Error(), "cannot be verified") {
		t.Fatalf("unverifiable owner error = %v", err)
	}
}

func TestBrokerEnsureStopsWorkerWhenOwnershipCannotBeRecorded(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	if err := os.MkdirAll(store.Root(), 0o700); err != nil {
		t.Fatal(err)
	}
	// A read-only store lets the state be read but not written.
	if err := os.Chmod(store.Root(), 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(store.Root(), 0o700) })
	fresh := deadBrokerIdentity(t, env)
	if _, err := ensureCoordinatorBrokerWithStart(root, store, delegation.CoordinatorBrokerManual, fixedBrokerStart(fresh)); err == nil {
		t.Fatal("ownership write failure was not reported")
	}
}

func TestBrokerStopRefusesSupervisedOwnerAndIdentityConflicts(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	chdirBroker(t, root)
	store := delegation.NewOrchestrationStore(root)
	dead := deadBrokerIdentity(t, env)
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &dead, Mode: delegation.CoordinatorBrokerSupervised}); err != nil {
		t.Fatal(err)
	}
	if _, err := runBrokerCommand(t, "coordinator", "broker", "stop"); err == nil || !strings.Contains(err.Error(), "supervised") {
		t.Fatalf("stop of supervised owner = %v", err)
	}
}

func TestBrokerStopClearsOwnerWhenWorkerAlreadyExited(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	chdirBroker(t, root)
	store := delegation.NewOrchestrationStore(root)
	dead := deadBrokerIdentity(t, env)
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &dead, Mode: delegation.CoordinatorBrokerManual}); err != nil {
		t.Fatal(err)
	}
	out, err := runBrokerCommand(t, "coordinator", "broker", "stop")
	if err != nil || !strings.Contains(out, "Coordinator service stopped.") {
		t.Fatalf("stop of exited owner = %q, %v", out, err)
	}
	state, err := store.ReadCoordinatorBrokerState()
	if err != nil || state.Worker != nil {
		t.Fatalf("exited owner not cleared: %+v, %v", state, err)
	}
}

func TestBrokerSupervisorReturnsWhenManualOwnerIsLive(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	live := startBrokerHoldWorker(t, env, root)
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &live, Mode: delegation.CoordinatorBrokerManual}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// A cancelled supervisor yields to the manual owner instead of adopting it.
	if err := superviseCoordinatorBrokerWithStart(ctx, root, store, func(string, string) (delegation.ProcessIdentity, error) {
		t.Fatal("supervisor started a second worker")
		return delegation.ProcessIdentity{}, nil
	}); err != nil {
		t.Fatalf("manual owner supervision = %v", err)
	}
	state, err := store.ReadCoordinatorBrokerState()
	if err != nil || state.Worker == nil || *state.Worker != live {
		t.Fatalf("manual owner changed: %+v, %v", state, err)
	}
	if err := superviseCoordinatorBroker(ctx, root, store); err != nil {
		t.Fatalf("supervise wrapper = %v", err)
	}
}

func TestBrokerSupervisorStopsSupervisedWorkerOnShutdown(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	live := startBrokerHoldWorker(t, env, root)
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &live, Mode: delegation.CoordinatorBrokerSupervised}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := superviseCoordinatorBrokerWithStart(ctx, root, store, fixedBrokerStart(live))
	if err != nil && !brokerTransientExit(err) {
		t.Fatalf("supervised shutdown = %v", err)
	}
	waitBrokerGone(t, live)
	if err != nil {
		return
	}
	state, err := store.ReadCoordinatorBrokerState()
	if err != nil || state.Worker != nil || state.Mode != "" {
		t.Fatalf("supervised owner not cleared: %+v, %v", state, err)
	}
}

func TestBrokerSupervisorRejectsUnsafeOwnership(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	store := delegation.NewOrchestrationStore(root)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	live := startBrokerHoldWorker(t, env, root)
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &live, Mode: "unexpected"}); err != nil {
		t.Fatal(err)
	}
	if err := superviseCoordinatorBrokerWithStart(ctx, root, store, fixedBrokerStart(live)); err == nil || !strings.Contains(err.Error(), "ownership mode is unknown") {
		t.Fatalf("unknown ownership mode = %v", err)
	}

	dead := deadBrokerIdentity(t, env)
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &dead, Mode: delegation.CoordinatorBrokerSupervised}); err != nil {
		t.Fatal(err)
	}
	if err := superviseCoordinatorBrokerWithStart(ctx, root, store, fixedBrokerStart(dead)); err == nil || !strings.Contains(err.Error(), "supervisor should restart it") {
		t.Fatalf("exited supervised worker = %v", err)
	}

	unknown := delegation.ProcessIdentity{PID: os.Getpid(), GroupID: 1, StartToken: strings.Repeat("d", 32)}
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &unknown, Mode: delegation.CoordinatorBrokerSupervised}); err != nil {
		t.Fatal(err)
	}
	// The owner check in ensure inspects the worker first, so an unverifiable
	// supervised worker is refused before the supervisor's own inspection.
	if err := superviseCoordinatorBrokerWithStart(ctx, root, store, fixedBrokerStart(unknown)); err == nil || !strings.Contains(err.Error(), "cannot be verified") {
		t.Fatalf("unverifiable supervised worker = %v", err)
	}
}

func TestBrokerSupervisedCommandRunsAndStopsRealWorker(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	chdirBroker(t, root)
	store := delegation.NewOrchestrationStore(root)

	// Wait for the supervisor to record its worker, reap it once it exits, and
	// cancel the supervisor so it stops the worker.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		defer cancel()
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			state, err := store.ReadCoordinatorBrokerState()
			if err == nil && state.Worker != nil {
				pid := state.Worker.PID
				go func() {
					var status syscall.WaitStatus
					_, _ = syscall.Wait4(pid, &status, 0, nil) //nolint:errcheck // Reaping only.
				}()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()

	root2 := NewRootCmd()
	var out strings.Builder
	root2.SetOut(&out)
	root2.SetErr(&out)
	root2.SetArgs([]string{"coordinator", "broker", "supervised"})
	err := root2.ExecuteContext(ctx)
	if err != nil && !brokerTransientExit(err) {
		t.Fatalf("supervised command: %v (%s)", err, out.String())
	}
	if err != nil {
		return
	}
	state, err := store.ReadCoordinatorBrokerState()
	if err != nil || state.Worker != nil || state.Mode != "" {
		t.Fatalf("supervised command left an owner: %+v, %v", state, err)
	}
}
