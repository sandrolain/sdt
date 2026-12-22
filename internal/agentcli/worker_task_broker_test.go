//go:build unix

package agentcli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/spf13/cobra"
)

// stopTaskBrokerTolerant runs the task broker stop command, retrying the
// transient inspection failure a broker can show while it exits.
func stopTaskBrokerTolerant(t *testing.T) (string, error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		out, err := runBrokerCommand(t, "task", "broker", "stop")
		if !brokerTransientExit(err) || time.Now().After(deadline) {
			return out, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// runLegacyBrokerCommand runs the legacy-state task broker command tree.
func runLegacyBrokerCommand(t *testing.T, args ...string) (string, error) {
	t.Helper()
	command := newTaskBrokerCommand(true)
	var out strings.Builder
	command.SetOut(&out)
	command.SetErr(&out)
	command.SetArgs(args)
	err := command.Execute()
	return out.String(), err
}

func TestWorkerTaskBrokerLifecycleRunsRealBroker(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	store := delegation.NewOrchestrationStore(root)

	if out, err := runBrokerCommand(t, "task", "broker", "status"); err != nil || !strings.Contains(out, "is stopped") {
		t.Fatalf("status before start = %q, %v", out, err)
	}
	if out, err := runBrokerCommand(t, "task", "broker", "stop"); err != nil || !strings.Contains(out, "not running") {
		t.Fatalf("stop before start = %q, %v", out, err)
	}

	out, err := runBrokerCommand(t, "task", "broker", "start")
	if err != nil || !strings.Contains(out, "Task broker running (pid ") {
		t.Fatalf("start = %q, %v", out, err)
	}
	state, err := store.ReadBrokerState()
	if err != nil || state.Worker == nil {
		t.Fatalf("started state = %+v, %v", state, err)
	}
	trackBrokerWorker(t, *state.Worker)

	if out, err := runBrokerCommand(t, "task", "broker", "status"); err != nil || !strings.Contains(out, "Task broker running") || !strings.Contains(out, "0 attention items") {
		t.Fatalf("status while running = %q, %v", out, err)
	}
	if out, err := runBrokerCommand(t, "--format", "json", "task", "broker", "status"); err != nil || !strings.Contains(out, `"running":true`) {
		t.Fatalf("json status while running = %q, %v", out, err)
	}
	if out, err := runBrokerCommand(t, "--format", "yaml", "task", "broker", "status"); err != nil || !strings.Contains(out, "running: true") {
		t.Fatalf("yaml status while running = %q, %v", out, err)
	}

	// A second start while the owner is alive keeps the same worker.
	if _, err := runBrokerCommand(t, "task", "broker", "start"); err != nil {
		t.Fatalf("second start: %v", err)
	}
	again, err := store.ReadBrokerState()
	if err != nil || again.Worker == nil || again.Worker.StartToken != state.Worker.StartToken {
		t.Fatalf("second start replaced the owner: %+v -> %+v (%v)", state.Worker, again.Worker, err)
	}

	if out, err := stopTaskBrokerTolerant(t); err != nil || !strings.Contains(out, "Task broker stopped.") {
		t.Fatalf("stop = %q, %v", out, err)
	}
	stopped, err := store.ReadBrokerState()
	if err != nil || stopped.Worker != nil {
		t.Fatalf("owner not cleared after stop: %+v, %v", stopped, err)
	}
	if out, err := runBrokerCommand(t, "task", "broker", "status"); err != nil || !strings.Contains(out, "is stopped") {
		t.Fatalf("status after stop = %q, %v", out, err)
	}
}

func TestWorkerTaskBrokerLegacyNamespaceStartAndStop(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	store := delegation.NewStore(root)

	if out, err := runLegacyBrokerCommand(t, "status"); err != nil || !strings.Contains(out, "sdt agent task broker start") {
		t.Fatalf("legacy status before start = %q, %v", out, err)
	}
	if out, err := runLegacyBrokerCommand(t, "start"); err != nil || !strings.Contains(out, "Task broker running (pid ") {
		t.Fatalf("legacy start = %q, %v", out, err)
	}
	state, err := store.ReadBrokerState()
	if err != nil || state.Worker == nil {
		t.Fatalf("legacy started state = %+v, %v", state, err)
	}
	trackBrokerWorker(t, *state.Worker)
	deadline := time.Now().Add(10 * time.Second)
	for {
		out, err := runLegacyBrokerCommand(t, "stop")
		if err == nil {
			if !strings.Contains(out, "stopped") {
				t.Fatalf("legacy stop = %q", out)
			}
			break
		}
		if !brokerTransientExit(err) || time.Now().After(deadline) {
			t.Fatalf("legacy stop = %q, %v", out, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	after, err := store.ReadBrokerState()
	if err != nil || after.Worker != nil {
		t.Fatalf("legacy owner not cleared: %+v, %v", after, err)
	}
}

func TestWorkerTaskBrokerStartReportsProbeFailure(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	writeBrokerFile(t, filepath.Join(env.fake, "agent-fail"), nil)
	store := delegation.NewOrchestrationStore(root)

	// The companion exits at once, so the IPC probe never succeeds and the
	// start must clear the owner it recorded.
	if _, err := EnsureTaskBroker(root, store); err == nil || !strings.Contains(err.Error(), "IPC did not become ready") {
		t.Fatalf("start with a dead broker = %v", err)
	}
	state, err := store.ReadBrokerState()
	if err != nil || state.Worker != nil {
		t.Fatalf("failed start left an owner: %+v, %v", state, err)
	}
}

func TestWorkerTaskBrokerRefusesUnverifiableOwner(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	store := delegation.NewOrchestrationStore(root)
	bad := delegation.ProcessIdentity{PID: os.Getpid(), GroupID: 1, StartToken: strings.Repeat("a", 32)}
	if err := store.WriteBrokerState(delegation.BrokerState{Worker: &bad}); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureTaskBroker(root, store); err == nil || !strings.Contains(err.Error(), "cannot be verified") {
		t.Fatalf("ensure with an unverifiable owner = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "broker", "status"); err == nil || !strings.Contains(err.Error(), "uncertain") {
		t.Fatalf("status with an unverifiable owner = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "broker", "stop"); err == nil || !strings.Contains(err.Error(), "uncertain") {
		t.Fatalf("stop with an unverifiable owner = %v", err)
	}
}

func TestWorkerTaskBrokerReportsUnavailableIPC(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	store := delegation.NewOrchestrationStore(root)
	// A live owner without its endpoint: the broker is running but unreachable.
	hold := startBrokerHoldWorker(t, env, root)
	if err := store.WriteBrokerState(delegation.BrokerState{Worker: &hold}); err != nil {
		t.Fatal(err)
	}
	if _, err := EnsureTaskBroker(root, store); err == nil || !strings.Contains(err.Error(), "IPC is unavailable") {
		t.Fatalf("ensure with dead IPC = %v", err)
	}
	if _, err := runBrokerCommand(t, "task", "broker", "status"); err == nil || !strings.Contains(err.Error(), "IPC is unavailable") {
		t.Fatalf("status with dead IPC = %v", err)
	}
}

func TestWorkerTaskBrokerCompanionExecutableResolution(t *testing.T) {
	env := setupBrokerEnvironment(t)
	executable, err := AgentExecutable()
	if err != nil || filepath.Base(executable) != "sdtagent" {
		t.Fatalf("companion resolved as %q, %v", executable, err)
	}

	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	t.Setenv("PATH", t.TempDir())
	if _, err := EnsureTaskBroker(root, delegation.NewOrchestrationStore(root)); err == nil || !strings.Contains(err.Error(), "companion sdtagent") {
		t.Fatalf("start without a companion = %v", err)
	}
}

func TestWorkerTaskBrokerRunValidatesIdentityAndGroup(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	for _, args := range [][]string{
		{"task", "broker", "run", "--project-root", root},
		{"task", "broker", "run", "--project-root", root, "--", "--sdt-delegation-worker=short"},
		{"task", "broker", "run", "--project-root", root, "--", "--sdt-delegation-worker=" + strings.Repeat("z", 32)},
	} {
		if _, err := runBrokerCommand(t, args...); err == nil || !strings.Contains(err.Error(), "identity") {
			t.Fatalf("run %v accepted an invalid identity: %v", args, err)
		}
	}
	if syscall.Getpgrp() == os.Getpid() {
		t.Skip("the test process leads its own group, so the group check cannot refuse it")
	}
	if _, err := runBrokerCommand(t, "task", "broker", "run", "--project-root", root, "--", "--sdt-delegation-worker="+workerTestToken); err == nil || !strings.Contains(err.Error(), "could not be verified") {
		t.Fatalf("run outside its own group = %v", err)
	}
}

func TestWorkerTaskBrokerOwnershipAndOutputHelpers(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	chdirBroker(t, root)
	store := delegation.NewOrchestrationStore(root)

	identity := workerIdentity(workerTestToken)
	if err := store.WriteBrokerState(delegation.BrokerState{Worker: &identity}); err != nil {
		t.Fatal(err)
	}
	if err := waitForBrokerOwnership(store, workerTestToken); err != nil {
		t.Fatalf("persisted ownership = %v", err)
	}
	if err := waitForBrokerOwnership(store, strings.Repeat("c", 32)); err == nil || !strings.Contains(err.Error(), "ownership was not persisted") {
		t.Fatalf("absent ownership = %v", err)
	}

	closeBrokerACP(newTaskAPI(root, store, identity).agent)
	if got := observeTaskSetDispatch(context.Background(), root, store, ""); got != "" {
		t.Fatalf("observation without an active task set = %q", got)
	}

	command := &cobra.Command{Use: "probe"}
	command.Flags().String("project-root", "/fixed", "")
	if got := getFlagString(command, "project-root"); got != "/fixed" {
		t.Fatalf("flag value = %q", got)
	}
	if got := getFlagString(&cobra.Command{Use: "bare"}, "project-root"); got != "" {
		t.Fatalf("absent flag value = %q", got)
	}

	if _, err := EnsureTaskBroker(filepath.Join(root, "absent"), store); err == nil {
		t.Fatal("broker started for a missing project root")
	}
	if err := store.WriteBrokerState(delegation.BrokerState{}); err != nil {
		t.Fatal(err)
	}
	if out, err := runBrokerCommand(t, "--format", "xml", "task", "broker", "status"); err == nil || !strings.Contains(err.Error(), "unsupported format") {
		t.Fatalf("unsupported output format = %q, %v", out, err)
	}
}

func TestWorkerTaskBrokerStatusNeedsProject(t *testing.T) {
	setupBrokerEnvironment(t)
	chdirBroker(t, brokerTempDir(t))
	if _, err := runBrokerCommand(t, "task", "broker", "status"); err == nil {
		t.Fatalf("status outside a project = %v", err)
	}
}
