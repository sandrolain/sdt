//go:build unix

package agentcli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/acpfixture"
	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
)

// brokerHelperEnv marks a process re-executed from this test binary. Children
// inherit it, so the same binary serves as the coordinator worker, a fake sdt
// companion, and a fake sdtagent companion, selected by argv[0] or argv.
const brokerHelperEnv = "SDT_AGENTCLI_BROKER_HELPER"

// brokerFakeDirEnv names the directory where fake companions read their canned
// answers and append their invocations.
const brokerFakeDirEnv = "SDT_AGENTCLI_FAKE_DIR"

func TestMain(m *testing.M) {
	if os.Getenv(brokerHelperEnv) == "" {
		os.Exit(m.Run())
	}
	os.Exit(runBrokerHelper(os.Args))
}

// brokerACPScriptEnv names the scripted ACP fixture played by the "acp" helper.
const brokerACPScriptEnv = "SDT_AGENTCLI_ACP_SCRIPT"

func runBrokerHelper(args []string) int {
	switch filepath.Base(args[0]) {
	case "sdt":
		return brokerFakeSDT(args[1:])
	case "sdtagent":
		if !brokerServesRealBroker(args[1:]) {
			return brokerFakeAgent(args[1:])
		}
	}
	if len(args) > 1 && args[1] == "hold" {
		// A long-lived stand-in for a coordinator worker; the test stops its group.
		time.Sleep(time.Minute)
		return 0
	}
	if len(args) > 1 && args[1] == "acp" {
		// A scripted ACP agent stands in for a configured worker command.
		if err := acpfixture.Serve(os.Stdin, os.Stdout, acpfixture.Script(os.Getenv(brokerACPScriptEnv))); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
	root := NewRootCmd()
	root.SetArgs(args[1:])
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// brokerFakeSDT answers the two sdt queries the coordinator makes: the active
// plan list and the plan snapshot export.
func brokerFakeSDT(args []string) int {
	dir := os.Getenv(brokerFakeDirEnv)
	logBrokerInvocation(dir, "sdt", args)
	if brokerFileExists(filepath.Join(dir, "sdt-fail")) {
		fmt.Fprintln(os.Stderr, "fake sdt failure")
		return 1
	}
	switch {
	case len(args) >= 2 && args[0] == "context" && args[1] == "list":
		return brokerCopyFile(filepath.Join(dir, "list.json"))
	case len(args) >= 3 && args[0] == "context" && args[1] == "plan" && args[2] == "export":
		return brokerCopyFile(filepath.Join(dir, "snapshot.json"))
	}
	fmt.Fprintf(os.Stderr, "fake sdt: unexpected arguments %q\n", args)
	return 2
}

// brokerServesRealBroker reports whether a sdtagent invocation must run the real
// task broker: its IPC endpoint only exists in a child process. A test that
// injects failure keeps the fake so the start-up probe can fail.
func brokerServesRealBroker(args []string) bool {
	if len(args) < 3 || args[0] != "task" || args[1] != "broker" || args[2] != "run" {
		return false
	}
	return !brokerFileExists(filepath.Join(os.Getenv(brokerFakeDirEnv), "agent-fail"))
}

// brokerFakeAgent stands in for the sdtagent companion used by dispatch. It
// succeeds unless the test requests a failure.
func brokerFakeAgent(args []string) int {
	dir := os.Getenv(brokerFakeDirEnv)
	logBrokerInvocation(dir, "sdtagent", args)
	if brokerFileExists(filepath.Join(dir, "agent-fail")) {
		fmt.Fprintln(os.Stderr, "fake sdtagent failure")
		return 3
	}
	return 0
}

func logBrokerInvocation(dir, name string, args []string) {
	line, err := json.Marshal(append([]string{name}, args...))
	if err != nil {
		return
	}
	file, err := os.OpenFile(filepath.Join(dir, "invocations.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close() //nolint:errcheck // Best-effort test journal.
	_, _ = file.Write(append(line, '\n'))
}

func brokerFileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func brokerCopyFile(path string) int {
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	_, _ = os.Stdout.Write(data)
	return 0
}

// brokerEnvironment is the hermetic process environment for broker tests: HOME
// and PATH point into temporary directories, and PATH resolves only the fake
// sdt and sdtagent companions.
type brokerEnvironment struct {
	exe  string
	fake string
}

func setupBrokerEnvironment(t *testing.T) brokerEnvironment {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	fake := t.TempDir()
	writeBrokerFile(t, filepath.Join(fake, "list.json"), []byte("[]"))
	t.Setenv(brokerFakeDirEnv, fake)
	t.Setenv(brokerHelperEnv, "1")
	bin := t.TempDir()
	for _, name := range []string{"sdt", "sdtagent"} {
		if err := os.Symlink(exe, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	if workerGitBinary != "" {
		// Git-backed task workspaces run in-process, so PATH must still reach git.
		if err := os.Symlink(workerGitBinary, filepath.Join(bin, "git")); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	return brokerEnvironment{exe: exe, fake: fake}
}

// writeBrokerProject creates a project whose agent and delegation reviewer both
// use an executable that exists; extra is appended as top-level YAML.
func writeBrokerProject(t *testing.T, env brokerEnvironment, extra string) string {
	t.Helper()
	root := brokerTempDir(t)
	config := fmt.Sprintf(`project: broker-test
group: broker-test
agent:
  command: [%q]
  model: fixture
delegation:
  max_attempts: 1
  max_duration: 1m
  agents:
    - name: reviewer
      command: [%q]
      model: fixture
      roles: [reviewer]
      capabilities: [read]
      concurrency: 1
      cooldown: 1s
%s`, env.exe, env.exe, extra)
	if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { brokerMakeWritable(root) })
	return root
}

// brokerMakeWritable restores owner write permission under root so that the
// read-only snapshot staging the service materializes can be removed.
func brokerMakeWritable(root string) {
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		mode := os.FileMode(0o600)
		if entry.IsDir() {
			mode = 0o700
		}
		_ = os.Chmod(path, mode) //nolint:errcheck // Best-effort cleanup for the test temp directory.
		return nil
	})
}

// brokerTempDir returns a temporary directory with symbolic links resolved, the
// canonical form the project loader reports (/var is /private/var on macOS).
func brokerTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// chdirBroker makes dir the working directory for the test, which the
// project-scoped commands resolve from.
func chdirBroker(t *testing.T, dir string) {
	t.Helper()
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })
}

// publishBrokerPlan makes the fake sdt report one active plan whose first
// checklist item c1 is eligible for the reviewer role in Phase 1.
func publishBrokerPlan(t *testing.T, env brokerEnvironment, text string) {
	t.Helper()
	publishBrokerSnapshot(t, env, planSnapshotFixture(text, "digest"))
}

// publishBrokerSnapshot makes the fake sdt report the given plan snapshot.
func publishBrokerSnapshot(t *testing.T, env brokerEnvironment, snapshot agentconfig.PlanSnapshot) {
	t.Helper()
	data, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	writeBrokerFile(t, filepath.Join(env.fake, "snapshot.json"), data)
	writeBrokerFile(t, filepath.Join(env.fake, "list.json"), []byte(`["context/plan/p.md"]`))
}

func writeBrokerFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// brokerInvocations returns the fake companion invocations in order, each as a
// slice whose first element is the companion name.
func brokerInvocations(t *testing.T, env brokerEnvironment) [][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(env.fake, "invocations.log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		var call []string
		if err := json.Unmarshal([]byte(line), &call); err != nil {
			t.Fatal(err)
		}
		calls = append(calls, call)
	}
	return calls
}

// runBrokerCommand executes the standalone sdtagent command tree in the current
// working directory and returns its combined output.
func runBrokerCommand(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRootCmd()
	var out strings.Builder
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

// startBrokerHoldWorker starts a real, owned, long-lived worker in root and
// returns its identity. The group is stopped when the test ends.
func startBrokerHoldWorker(t *testing.T, env brokerEnvironment, root string) delegation.ProcessIdentity {
	t.Helper()
	store := delegation.NewOrchestrationStore(root)
	if err := os.MkdirAll(store.Root(), 0o700); err != nil {
		t.Fatal(err)
	}
	identity, err := delegation.StartWorker(env.exe, root, filepath.Join(store.Root(), "hold.log"), "hold")
	if err != nil {
		t.Fatal(err)
	}
	trackBrokerWorker(t, identity)
	return identity
}

// trackBrokerWorker reaps a worker the test spawned and stops its group at
// cleanup. The worker's parent is this test process, so an exited worker would
// otherwise remain a zombie whose arguments cannot be read on macOS.
func trackBrokerWorker(t *testing.T, identity delegation.ProcessIdentity) {
	t.Helper()
	pid := identity.PID
	go func() {
		var status syscall.WaitStatus
		_, _ = syscall.Wait4(pid, &status, 0, nil) //nolint:errcheck // Reaping only; the exit status is not needed.
	}()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = delegation.StopWorkerGroup(ctx, identity) //nolint:errcheck // Cleanup of a test-owned process.
	})
}

// waitBroker polls cond until it holds, failing after a bounded wait.
func waitBroker(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// brokerTransientExit reports the inspection failure a worker can show while it
// exits under SIGTERM: on macOS the process can vanish between the existence
// probe and the argument read, which sysctl reports as EINVAL. StopWorkerGroup
// does not retry it, so the tests treat it as transient and assert the state
// the stop must reach.
func brokerTransientExit(err error) bool {
	return err != nil && strings.Contains(err.Error(), "invalid argument")
}

// stopBrokerCommandTolerant runs the stop command, retrying the transient exit
// inspection failure within a bound. A failed stop leaves ownership recorded, so
// a retry is the same operation.
func stopBrokerCommandTolerant(t *testing.T) (string, error) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		out, err := runBrokerCommand(t, "coordinator", "broker", "stop")
		if !brokerTransientExit(err) || time.Now().After(deadline) {
			return out, err
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// waitBrokerGone waits until the identity no longer names a live process.
func waitBrokerGone(t *testing.T, identity delegation.ProcessIdentity) {
	t.Helper()
	waitBroker(t, "worker to exit", func() bool {
		alive, err := delegation.InspectWorker(identity)
		return err == nil && !alive
	})
}
