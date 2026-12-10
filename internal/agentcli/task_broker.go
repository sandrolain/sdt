//go:build unix

package agentcli

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/agentipc"
	"github.com/sandrolain/sdt/internal/delegation"
	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/spf13/cobra"
)

const (
	brokerCommand   = "broker"
	brokerWorkerArg = "--sdt-delegation-worker="
)

type brokerStatusView struct {
	Running    bool                        `json:"running"`
	Worker     *delegation.ProcessIdentity `json:"worker,omitempty"`
	StartedAt  time.Time                   `json:"started_at,omitempty"`
	ObservedAt time.Time                   `json:"observed_at,omitempty"`
	Attention  int                         `json:"attention_count"`
}

// NewTaskBrokerCommand builds the first-release task-broker command group.
func NewTaskBrokerCommand() *cobra.Command {
	return newTaskBrokerCommand(false)
}

func newTaskBrokerCommand(legacy bool) *cobra.Command {
	broker := &cobra.Command{Use: brokerCommand, Short: "Manage the project-local task observer"}
	start := &cobra.Command{Use: startCommandName, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return runTaskBrokerStart(cmd, legacy) }}
	reload := &cobra.Command{Use: "reload", Short: "Reload and activate the project ACP configuration", Args: cobra.NoArgs, RunE: runTaskBrokerReload}
	stop := &cobra.Command{Use: "stop", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return runTaskBrokerStop(cmd, legacy) }}
	status := &cobra.Command{Use: "status", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return runTaskBrokerStatus(cmd, legacy) }}
	run := &cobra.Command{Use: "run", Hidden: true, Args: cobra.ArbitraryArgs, RunE: runTaskBroker}
	run.Flags().String("project-root", "", "Project root")
	run.Flags().Bool("legacy-state", false, "Use the previous delegation state namespace")
	broker.AddCommand(start, reload, stop, status, run)
	return broker
}

func taskStore(legacy bool) (*delegation.Store, string, error) {
	root, err := projectconfig.FindRoot("")
	if err != nil {
		return nil, "", fmt.Errorf("delegation requires a valid project .sdt.yaml: %w", err)
	}
	if legacy {
		return delegation.NewStore(root), root, nil
	}
	return delegation.NewOrchestrationStore(root), root, nil
}

// EnsureTaskBroker starts or attaches to the broker for first-release state.
func EnsureTaskBroker(root string, store *delegation.Store) (delegation.BrokerState, error) {
	return ensureTaskBroker(root, store, []string{taskCommandName, brokerCommand}, false)
}

// EnsureLegacyTaskBroker starts or attaches to the broker for legacy state.
func EnsureLegacyTaskBroker(root string, store *delegation.Store) (delegation.BrokerState, error) {
	return ensureTaskBroker(root, store, []string{taskCommandName, brokerCommand}, true)
}

// AgentExecutable resolves the companion sdtagent binary beside the current
// executable, then falls back to PATH for development or split installations.
func AgentExecutable() (string, error) {
	current, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locate current SDT executable: %w", err)
	}
	adjacent := filepath.Join(filepath.Dir(current), "sdtagent")
	if info, err := os.Stat(adjacent); err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
		return adjacent, nil
	}
	resolved, err := exec.LookPath("sdtagent")
	if err != nil {
		return "", fmt.Errorf("locate companion sdtagent executable: %w", err)
	}
	return resolved, nil
}

func ensureTaskBroker(root string, store *delegation.Store, commandPath []string, legacy bool) (delegation.BrokerState, error) {
	canonical, err := projectconfig.CanonicalRoot(root)
	if err != nil {
		return delegation.BrokerState{}, err
	}
	var state delegation.BrokerState
	err = store.WithLock("broker_start", func() error {
		var err error
		state, err = ensureTaskBrokerLocked(canonical, store, commandPath, legacy)
		return err
	})
	return state, err
}

func ensureTaskBrokerLocked(root string, store *delegation.Store, commandPath []string, legacy bool) (delegation.BrokerState, error) {
	state, err := store.ReadBrokerState()
	if err != nil {
		return delegation.BrokerState{}, err
	}
	if state.Worker != nil {
		alive, inspectErr := delegation.InspectWorker(*state.Worker)
		if inspectErr != nil {
			return delegation.BrokerState{}, fmt.Errorf("existing task broker cannot be verified: %w", inspectErr)
		}
		if alive {
			if !legacy {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				err := agentipc.Probe(ctx, root)
				cancel()
				if err != nil {
					return delegation.BrokerState{}, fmt.Errorf("existing task broker is running but IPC is unavailable: %w", err)
				}
			}
			return state, nil
		}
	}
	executable, err := AgentExecutable()
	if err != nil {
		return delegation.BrokerState{}, err
	}
	workerArgs := brokerWorkerArgs(commandPath, root, legacy)
	identity, err := delegation.StartWorker(executable, root, filepath.Join(store.Root(), "broker.log"), workerArgs...)
	if err != nil {
		return delegation.BrokerState{}, fmt.Errorf("start task broker: %w", err)
	}
	state.Worker = &identity
	state.StartedAt = time.Now().UTC()
	if state.Revisions == nil {
		state.Revisions = map[string]uint64{}
	}
	if err := store.WriteBrokerState(state); err != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = delegation.StopWorkerGroup(ctx, identity) //nolint:errcheck
		cancel()
		return delegation.BrokerState{}, err
	}
	if !legacy {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var probeErr error
		for {
			probeErr = agentipc.Probe(ctx, root)
			if probeErr == nil {
				break
			}
			select {
			case <-ctx.Done():
				stopCtx, stopCancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = delegation.StopWorkerGroup(stopCtx, identity) //nolint:errcheck
				stopCancel()
				state.Worker = nil
				_ = store.WriteBrokerState(state) //nolint:errcheck
				return delegation.BrokerState{}, fmt.Errorf("sdtagent broker IPC did not become ready: %w", probeErr)
			case <-time.After(25 * time.Millisecond):
			}
		}
	}
	return state, nil
}

func brokerWorkerArgs(commandPath []string, root string, legacy bool) []string {
	args := append(append([]string(nil), commandPath...), "run", "--project-root", root)
	if legacy {
		args = append(args, "--legacy-state")
	}
	return args
}

func runTaskBrokerStart(cmd *cobra.Command, legacy bool) error {
	store, root, err := taskStore(legacy)
	if err != nil {
		return err
	}
	var state delegation.BrokerState
	if legacy {
		state, err = EnsureLegacyTaskBroker(root, store)
	} else {
		state, err = EnsureTaskBroker(root, store)
	}
	if err != nil {
		return err
	}
	return outputAction(cmd, fmt.Sprintf("Task broker running (pid %d)\n", state.Worker.PID), brokerStatusView{Running: true, Worker: state.Worker, StartedAt: state.StartedAt, ObservedAt: state.ObservedAt, Attention: state.Attention})
}

func runTaskBrokerStop(cmd *cobra.Command, legacy bool) error {
	store, _, err := taskStore(legacy)
	if err != nil {
		return err
	}
	state, err := store.ReadBrokerState()
	if err != nil {
		return err
	}
	if state.Worker == nil {
		return outputAction(cmd, "Task broker is not running.\n", brokerStatusView{})
	}
	alive, err := delegation.InspectWorker(*state.Worker)
	if err != nil {
		return fmt.Errorf("task broker state is uncertain: %w", err)
	}
	if alive {
		ctx, cancel := context.WithTimeout(cmd.Context(), 10*time.Second)
		err = delegation.StopWorkerGroup(ctx, *state.Worker)
		cancel()
		if err != nil {
			return err
		}
	}
	state.Worker = nil
	if err := store.WriteBrokerState(state); err != nil {
		return err
	}
	return outputAction(cmd, "Task broker stopped.\n", brokerStatusView{Attention: state.Attention})
}

func runTaskBrokerStatus(cmd *cobra.Command, legacy bool) error {
	store, root, err := taskStore(legacy)
	if err != nil {
		return err
	}
	state, err := store.ReadBrokerState()
	if err != nil {
		return err
	}
	view := brokerStatusView{Worker: state.Worker, StartedAt: state.StartedAt, ObservedAt: state.ObservedAt, Attention: state.Attention}
	if state.Worker != nil {
		view.Running, err = delegation.InspectWorker(*state.Worker)
		if err != nil {
			return fmt.Errorf("task broker state is uncertain: %w", err)
		}
		if view.Running && !legacy {
			ctx, cancel := context.WithTimeout(cmd.Context(), time.Second)
			err = agentipc.GetJSON(ctx, root, "/v1/status", &view)
			cancel()
			if err != nil {
				return fmt.Errorf("task broker IPC is unavailable: %w", err)
			}
		}
	}
	if getFormat(cmd) == formatText {
		if view.Running {
			return outputAction(cmd, fmt.Sprintf("Task broker running (pid %d); %d attention items\n", state.Worker.PID, state.Attention), view)
		}
		command := "sdtagent task broker start"
		if legacy {
			command = "sdt agent task broker start"
		}
		return outputAction(cmd, fmt.Sprintf("Task broker is stopped. Run `%s` to resume observation.\n", command), view)
	}
	return outputValue(cmd, view)
}

func runTaskBroker(cmd *cobra.Command, args []string) error {
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	token, err := brokerWorkerToken(args)
	if err != nil {
		return err
	}
	if syscall.Getpgrp() != os.Getpid() {
		return fmt.Errorf("broker worker process group could not be verified")
	}
	root, err := projectconfig.CanonicalRoot(getFlagString(cmd, "project-root"))
	if err != nil {
		return err
	}
	store := delegation.NewOrchestrationStore(root)
	legacy, err := cmd.Flags().GetBool("legacy-state")
	if err != nil {
		return err
	}
	if legacy {
		store = delegation.NewStore(root)
	}
	identity := delegation.ProcessIdentity{PID: os.Getpid(), GroupID: os.Getpid(), StartToken: token}
	if err := waitForBrokerOwnership(store, token); err != nil {
		return err
	}
	var serveErr <-chan error
	if !legacy {
		listener, err := agentipc.Listen(root)
		if err != nil {
			return err
		}
		defer agentipc.Cleanup(listener)
		api := newTaskAPI(root, store, identity)
		defer closeBrokerACP(api.agent)
		server := &http.Server{Handler: api, ReadHeaderTimeout: 5 * time.Second}
		results := make(chan error, 1)
		serveErr = results
		go func() { results <- server.Serve(listener) }()
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = server.Shutdown(shutdownCtx) //nolint:errcheck // process shutdown owns endpoint cleanup
		}()
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	lastTaskSetError := ""
	for {
		if !legacy {
			lastTaskSetError = observeTaskSetDispatch(ctx, root, store, lastTaskSetError)
		}
		if err := recordBrokerObservation(store, identity); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-serveErr:
			if err != nil && err != http.ErrServerClosed {
				return fmt.Errorf("task broker IPC stopped: %w", err)
			}
			return fmt.Errorf("task broker IPC stopped unexpectedly")
		case <-ticker.C:
		}
	}
}

func brokerWorkerToken(args []string) (string, error) {
	token := ""
	for _, arg := range args {
		if strings.HasPrefix(arg, brokerWorkerArg) {
			token = strings.TrimPrefix(arg, brokerWorkerArg)
		}
	}
	if token == "" {
		return "", fmt.Errorf("broker worker identity token is missing")
	}
	if len(token) != 32 {
		return "", fmt.Errorf("broker worker identity token is invalid")
	}
	if _, err := hex.DecodeString(token); err != nil {
		return "", fmt.Errorf("broker worker identity token is invalid")
	}
	return token, nil
}

func waitForBrokerOwnership(store *delegation.Store, token string) error {
	deadline := time.Now().Add(3 * time.Second)
	for {
		state, err := store.ReadBrokerState()
		if err != nil {
			return err
		}
		if state.Worker != nil && state.Worker.StartToken == token {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("broker ownership was not persisted")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func closeBrokerACP(runtime *agentRuntime) {
	if err := runtime.close(); err != nil {
		slog.Warn("close broker ACP runtime", "error", err)
	}
}

func observeTaskSetDispatch(ctx context.Context, root string, store *delegation.Store, lastError string) string {
	err := dispatchActiveTaskSet(ctx, root, store)
	if err == nil {
		return ""
	}
	message := err.Error()
	if message != lastError {
		slog.Warn("approved task-set dispatch deferred", "error", err)
	}
	return message
}

func recordBrokerObservation(store *delegation.Store, identity delegation.ProcessIdentity) error {
	tasks, err := store.List()
	if err != nil {
		return err
	}
	for _, task := range tasks {
		if task.Status == delegation.TaskQueued || task.Status == delegation.TaskRunning || task.Status == delegation.TaskCancelling {
			if _, err := store.Reconcile(task.ID); err != nil {
				return fmt.Errorf("reconcile task %s: %w", task.ID, err)
			}
		}
	}
	tasks, err = store.List()
	if err != nil {
		return err
	}
	inbox, err := store.Inbox()
	if err != nil {
		return err
	}
	state, err := store.ReadBrokerState()
	if err != nil {
		return err
	}
	if state.Worker == nil || state.Worker.StartToken != identity.StartToken {
		return fmt.Errorf("broker ownership changed")
	}
	revisions := make(map[string]uint64, len(tasks))
	changed := len(state.Revisions) != len(tasks) || state.Attention != len(inbox)
	for _, task := range tasks {
		revisions[task.ID] = task.Revision
		if state.Revisions[task.ID] != task.Revision {
			changed = true
		}
	}
	if !changed {
		return nil
	}
	state.Revisions = revisions
	state.Attention = len(inbox)
	state.ObservedAt = time.Now().UTC()
	return store.WriteBrokerState(state)
}

func getFormat(cmd *cobra.Command) string {
	value, err := cmd.Root().PersistentFlags().GetString("format")
	if err != nil {
		return formatText
	}
	return value
}

func getFlagString(cmd *cobra.Command, name string) string {
	value, err := cmd.Flags().GetString(name)
	if err != nil {
		return ""
	}
	return value
}

func outputAction(cmd *cobra.Command, text string, value any) error {
	if getFormat(cmd) == formatText {
		_, err := fmt.Fprint(cmd.OutOrStdout(), text)
		return err
	}
	return outputValue(cmd, value)
}

func outputValue(cmd *cobra.Command, value any) error {
	var (
		data []byte
		err  error
	)
	switch getFormat(cmd) {
	case formatJSON:
		data, err = json.Marshal(value)
	case formatYAML:
		data, err = yaml.Marshal(value)
	default:
		return fmt.Errorf("unsupported format %q", getFormat(cmd))
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimRight(string(data), "\n"))
	return err
}
