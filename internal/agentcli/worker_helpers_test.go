//go:build unix

package agentcli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
)

// workerTestToken is a well-formed worker identity token for worker tests.
var workerTestToken = strings.Repeat("ab", 16)

// workerGitBinary is git resolved before any test narrows PATH; empty when git
// is not installed, in which case the git-backed tests skip.
var workerGitBinary, _ = exec.LookPath("git")

// workerDelegation is the delegation policy the worker tests activate: one
// reviewer agent that runs this test binary as a scripted ACP agent.
func workerDelegation(exe string) agentconfig.DelegationConfig {
	return agentconfig.DelegationConfig{
		MaxAttempts: 1,
		MaxDuration: "1m",
		Agents: []agentconfig.DelegationAgentConfig{{
			Name: "reviewer", Command: []string{exe, "acp"}, Model: "fixture/test",
			Roles: []string{"reviewer"}, Capabilities: []string{"read"}, Concurrency: 1, Cooldown: "1s",
		}},
	}
}

// writeWorkerProject writes a project whose .sdt.yaml declares the given
// delegation policy, in a short canonical temporary directory.
func writeWorkerProject(t *testing.T, exe string, delegationConfig agentconfig.DelegationConfig) string {
	t.Helper()
	root := brokerTempDir(t)
	t.Cleanup(func() { brokerMakeWritable(root) })
	config := map[string]any{
		"project":    "worker-test",
		"group":      "worker-test",
		"agent":      map[string]any{"command": []string{exe}, "model": "fixture"},
		"delegation": delegationConfig,
	}
	data, err := yaml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	writeBrokerFile(t, filepath.Join(root, ".sdt.yaml"), data)
	return root
}

// runWorkerGit runs git in dir with a fixed identity and returns its output.
func runWorkerGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if workerGitBinary == "" {
		t.Skip("git is not installed")
	}
	cmd := exec.Command(workerGitBinary, args...) //nolint:gosec // Resolved git binary with test-controlled arguments.
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// commitWorkerProject turns root into a repository whose HEAD holds the project
// configuration, the commit the task start resolves by default.
func commitWorkerProject(t *testing.T, root string) string {
	t.Helper()
	runWorkerGit(t, root, "init", "-q")
	runWorkerGit(t, root, "add", ".sdt.yaml")
	runWorkerGit(t, root, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base")
	return strings.TrimSpace(runWorkerGit(t, root, "rev-parse", "HEAD"))
}

// workerIdentity names the calling test process as a worker with the token.
func workerIdentity(token string) delegation.ProcessIdentity {
	return delegation.ProcessIdentity{PID: os.Getpid(), GroupID: os.Getpid(), StartToken: token}
}

// createWorkerTask records a queued reviewer task with a stable brief and the
// given launch snapshot, as the start path would before a worker is assigned.
func createWorkerTask(t *testing.T, root, id string, cfg agentconfig.DelegationConfig) *delegation.Store {
	t.Helper()
	store := delegation.NewOrchestrationStore(root)
	snapshot, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Create(delegation.Task{ID: id, Role: "reviewer", Brief: "Review the change", Deadline: time.Now().Add(time.Minute).UTC(), ConfigSnapshot: snapshot}); err != nil {
		t.Fatal(err)
	}
	briefPath := filepath.Join(store.Root(), "tasks", id, "artifacts", "brief.md")
	if err := os.MkdirAll(filepath.Dir(briefPath), 0o700); err != nil {
		t.Fatal(err)
	}
	writeBrokerFile(t, briefPath, []byte("# Brief\n\nReview the change.\n"))
	return store
}

// startWorkerBrokerStandIn makes root look like it has a live task broker. A
// real owned process is recorded as the owner, and the task API is served from
// this process, so requests the CLI sends run where coverage is measured.
func startWorkerBrokerStandIn(t *testing.T, env brokerEnvironment, root string) *taskAPI {
	t.Helper()
	store := delegation.NewOrchestrationStore(root)
	identity := startBrokerHoldWorker(t, env, root)
	if err := store.WriteBrokerState(delegation.BrokerState{Worker: &identity, Revisions: map[string]uint64{}}); err != nil {
		t.Fatal(err)
	}
	listener, err := agentipc.Listen(root)
	if err != nil {
		t.Fatal(err)
	}
	api := newTaskAPI(root, store, identity)
	server := &http.Server{Handler: api, ReadHeaderTimeout: 5 * time.Second}
	served := make(chan struct{})
	go func() {
		_ = server.Serve(listener) // Shutdown below ends the serve loop.
		close(served)
	}()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(ctx) // Cleanup of a test-owned endpoint.
		select {
		case <-served:
		case <-ctx.Done():
		}
		agentipc.Cleanup(listener)
		closeBrokerACP(api.agent)
	})
	return api
}

// workerService prepares a committed project with an activated reviewer policy
// and an in-process broker, and returns its root and orchestration store.
func workerService(t *testing.T) (string, *delegation.Store) {
	t.Helper()
	env := setupBrokerEnvironment(t)
	root := writeWorkerProject(t, env.exe, workerDelegation(env.exe))
	commitWorkerProject(t, root)
	chdirBroker(t, root)
	startWorkerBrokerStandIn(t, env, root)
	if _, err := runBrokerCommand(t, "task", "broker", "reload"); err != nil {
		t.Fatalf("activate configuration: %v", err)
	}
	return root, delegation.NewOrchestrationStore(root)
}

// trackStartedWorker reaps and stops the fake worker a task start launched.
func trackStartedWorker(t *testing.T, store *delegation.Store, id string) {
	t.Helper()
	task, err := store.Read(id)
	if err != nil {
		t.Fatal(err)
	}
	if task.Worker != nil {
		trackBrokerWorker(t, *task.Worker)
	}
}

// postWorkerTaskStart sends a raw start request to the handler without the
// HTTP transport and returns the recorder for status and body checks.
func postWorkerTaskStart(api taskAPI, method, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "/v1/tasks/start", strings.NewReader(body))
	response := httptest.NewRecorder()
	api.handleTaskStart(response, request)
	return response
}
