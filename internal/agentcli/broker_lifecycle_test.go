//go:build unix

package agentcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
)

func TestBrokerStartStatusStopLifecycleUsesOwnedWorker(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	chdirBroker(t, root)
	store := delegation.NewOrchestrationStore(root)

	out, err := runBrokerCommand(t, "coordinator", "broker", "status")
	if err != nil || !strings.Contains(out, "stopped") {
		t.Fatalf("status before start = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "coordinator", "broker", "stop")
	if err != nil || !strings.Contains(out, "not running") {
		t.Fatalf("stop before start = %q, %v", out, err)
	}

	out, err = runBrokerCommand(t, "coordinator", "broker", "start")
	if err != nil || !strings.Contains(out, "Coordinator service running (pid ") {
		t.Fatalf("start = %q, %v", out, err)
	}
	first, err := store.ReadCoordinatorBrokerState()
	if err != nil || first.Worker == nil || first.Mode != delegation.CoordinatorBrokerManual {
		t.Fatalf("started state = %+v, %v", first, err)
	}
	trackBrokerWorker(t, *first.Worker)
	waitBroker(t, "worker to be reported running", func() bool {
		return store.ReadCoordinatorBrokerHealth().Status == delegation.CoordinatorBrokerRunning
	})

	out, err = runBrokerCommand(t, "coordinator", "broker", "status")
	if err != nil || !strings.Contains(out, "Coordinator service running") {
		t.Fatalf("status while running = %q, %v", out, err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "coordinator", "broker", "status")
	if err != nil || !strings.Contains(out, `"running":true`) {
		t.Fatalf("json status while running = %q, %v", out, err)
	}

	// A second start while the owner is alive must keep the same worker.
	if _, err = runBrokerCommand(t, "coordinator", "broker", "start"); err != nil {
		t.Fatalf("second start: %v", err)
	}
	second, err := store.ReadCoordinatorBrokerState()
	if err != nil || second.Worker == nil || second.Worker.StartToken != first.Worker.StartToken {
		t.Fatalf("second start replaced the owner: %+v -> %+v (%v)", first.Worker, second.Worker, err)
	}

	out, err = stopBrokerCommandTolerant(t)
	if err != nil || !strings.Contains(out, "Coordinator service stopped.") {
		t.Fatalf("stop = %q, %v", out, err)
	}
	stopped, err := store.ReadCoordinatorBrokerState()
	if err != nil || stopped.Worker != nil {
		t.Fatalf("owner not cleared after stop: %+v, %v", stopped, err)
	}
	out, err = runBrokerCommand(t, "coordinator", "broker", "status")
	if err != nil || !strings.Contains(out, "stopped") {
		t.Fatalf("status after stop = %q, %v", out, err)
	}
}

func TestBrokerStatusReportsUnknownOwnerState(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	chdirBroker(t, root)
	store := delegation.NewOrchestrationStore(root)
	if err := os.MkdirAll(store.Root(), 0o700); err != nil {
		t.Fatal(err)
	}

	// A worker identity whose group does not match its PID cannot be verified.
	bad := delegation.ProcessIdentity{PID: os.Getpid(), GroupID: 1, StartToken: strings.Repeat("a", 32)}
	if err := store.WriteCoordinatorBrokerState(delegation.CoordinatorBrokerState{Worker: &bad}); err != nil {
		t.Fatal(err)
	}
	out, err := runBrokerCommand(t, "coordinator", "broker", "status")
	if err != nil || !strings.Contains(out, "state is unknown") {
		t.Fatalf("unknown status = %q, %v", out, err)
	}
	if _, err = runBrokerCommand(t, "coordinator", "broker", "stop"); err == nil || !strings.Contains(err.Error(), "state is uncertain") {
		t.Fatalf("stop with uncertain state = %v, want uncertain-state refusal", err)
	}
	out, err = runBrokerCommand(t, "--format", "json", "coordinator", "broker", "status")
	if err != nil || !strings.Contains(out, `"status":"unknown"`) {
		t.Fatalf("json unknown status = %q, %v", out, err)
	}
}

func TestBrokerStartRequiresValidProjectConfiguration(t *testing.T) {
	env := setupBrokerEnvironment(t)
	outside := t.TempDir()
	chdirBroker(t, outside)
	if _, err := runBrokerCommand(t, "coordinator", "broker", "start"); err == nil {
		t.Fatal("start outside a project succeeded")
	}

	cases := map[string]string{
		"missing agent command": "project: broker-test\ngroup: broker-test\n",
		"blank agent command":   "project: broker-test\ngroup: broker-test\nagent:\n  command: [\" \"]\n",
		"unresolvable agent":    "project: broker-test\ngroup: broker-test\nagent:\n  command: [\"/definitely/missing/agent\"]\n",
		"no delegation roles":   "project: broker-test\ngroup: broker-test\nagent:\n  command: [" + `"` + env.exe + `"` + "]\n",
	}
	for name, config := range cases {
		root := t.TempDir()
		if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		chdirBroker(t, root)
		if _, err := runBrokerCommand(t, "coordinator", "broker", "start"); err == nil {
			t.Fatalf("%s: start succeeded", name)
		}
	}
}

func TestBrokerValidateConfigRejectsBadDelegation(t *testing.T) {
	env := setupBrokerEnvironment(t)
	valid := &coordinatorProjectConfig{Agent: coordinatorAgentConfig{Command: []string{env.exe}}}
	valid.Delegation = agentconfig.DelegationConfig{MaxAttempts: 1, MaxDuration: "1m", Agents: []agentconfig.DelegationAgentConfig{{
		Name: "reviewer", Command: []string{env.exe}, Model: "fixture", Roles: []string{"reviewer"}, Capabilities: []string{"read"}, Concurrency: 1, Cooldown: "1s",
	}}}
	if err := validateCoordinatorBrokerConfig(valid); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	invalid := *valid
	invalid.Delegation = agentconfig.DelegationConfig{MaxAttempts: 0, MaxDuration: "1m", Agents: valid.Delegation.Agents}
	if err := validateCoordinatorBrokerConfig(&invalid); err == nil {
		t.Fatal("zero max_attempts accepted")
	}
	noRoles := *valid
	noRoles.Delegation = agentconfig.DelegationConfig{MaxAttempts: 1, MaxDuration: "1m", Agents: []agentconfig.DelegationAgentConfig{{
		Name: "reviewer", Command: []string{env.exe}, Model: "fixture", Concurrency: 1, Cooldown: "1s",
	}}}
	if err := validateCoordinatorBrokerConfig(&noRoles); err == nil {
		t.Fatal("agent without roles accepted")
	}
}

func TestBrokerRunRejectsInvalidWorkerIdentity(t *testing.T) {
	env := setupBrokerEnvironment(t)
	root := writeBrokerProject(t, env, "")
	chdirBroker(t, root)
	for _, args := range [][]string{
		{"coordinator", "broker", "run", "--project-root", root},
		{"coordinator", "broker", "run", "--project-root", root, "--", "--sdt-delegation-worker=short"},
		{"coordinator", "broker", "run", "--project-root", root, "--", "--sdt-delegation-worker=" + strings.Repeat("z", 32)},
	} {
		if _, err := runBrokerCommand(t, args...); err == nil || !strings.Contains(err.Error(), "identity is invalid") {
			t.Fatalf("run %v accepted an invalid identity: %v", args, err)
		}
	}
}

func TestBrokerWorkerTokenValidation(t *testing.T) {
	if !validWorkerToken(strings.Repeat("0a", 16)) {
		t.Fatal("valid 32-hex token rejected")
	}
	for _, token := range []string{"", strings.Repeat("a", 31), strings.Repeat("g", 32)} {
		if validWorkerToken(token) {
			t.Fatalf("token %q accepted", token)
		}
	}
}
