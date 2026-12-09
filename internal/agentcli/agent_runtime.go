//go:build unix

package agentcli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/acpbridge"
)

type projectACPConfig struct {
	Agent struct {
		Command                  []string `yaml:"command"`
		Model                    string   `yaml:"model"`
		Models                   []string `yaml:"models"`
		CoordinatorNotifications string   `yaml:"coordinator_notifications"`
		Log                      string   `yaml:"log"`
	} `yaml:"agent"`
}

type agentRuntime struct {
	root          string
	mu            sync.Mutex
	configLoaded  bool
	configErr     error
	argv          []string
	models        []string
	reportProfile string
	trace         *agentTraceSink
	traceReason   string
	bridge        *acpbridge.Bridge
	statusStreams map[chan []byte]struct{}
}

type agentRuntimeState struct {
	Activated       bool     `json:"activated"`
	Connected       bool     `json:"connected"`
	Status          string   `json:"status,omitempty"`
	Session         string   `json:"session,omitempty"`
	SessionIdentity string   `json:"session_identity,omitempty"`
	Command         []string `json:"command,omitempty"`
	Models          []string `json:"models,omitempty"`
	Model           string   `json:"model,omitempty"`
	Error           string   `json:"error,omitempty"`
	HistoryNote     string   `json:"historyNote,omitempty"`
}

func newAgentRuntime(root string) *agentRuntime { return &agentRuntime{root: root} }

func (runtime *agentRuntime) loadConfig() error {
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.configLoaded {
		return runtime.configErr
	}
	runtime.configLoaded = true
	data, err := os.ReadFile(filepath.Join(runtime.root, ".sdt.yaml"))
	if err != nil {
		runtime.configErr = fmt.Errorf("read project agent configuration: %w", err)
		return runtime.configErr
	}
	var config projectACPConfig
	if err := yaml.Unmarshal(data, &config); err != nil {
		runtime.configErr = fmt.Errorf("decode project agent configuration: %w", err)
		return runtime.configErr
	}
	if len(config.Agent.Command) == 0 || strings.TrimSpace(config.Agent.Command[0]) == "" {
		runtime.configErr = errors.New("the project declares no agent: set agent.command in .sdt.yaml")
		return runtime.configErr
	}
	command, err := resolveAgentCommand(config.Agent.Command)
	if err != nil {
		runtime.configErr = err
		return err
	}
	runtime.argv = command
	runtime.reportProfile = config.Agent.CoordinatorNotifications
	runtime.trace, err = newAgentTraceSink(runtime.root, config.Agent.Log)
	if err != nil {
		runtime.traceReason = "the agent wire log is off: " + err.Error()
	}
	rawModels := config.Agent.Models
	if len(rawModels) == 0 && strings.TrimSpace(config.Agent.Model) != "" {
		rawModels = []string{config.Agent.Model}
	}
	seen := make(map[string]struct{}, len(rawModels))
	for _, model := range rawModels {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if _, ok := seen[model]; ok {
			continue
		}
		seen[model] = struct{}{}
		runtime.models = append(runtime.models, model)
	}
	return nil
}

func resolveAgentCommand(argv []string) ([]string, error) {
	if len(argv) == 0 || strings.TrimSpace(argv[0]) == "" {
		return nil, errors.New("the configured agent command cannot be run: the command is empty")
	}
	program := argv[0]
	var resolved string
	if strings.ContainsRune(program, filepath.Separator) {
		abs, err := filepath.Abs(program)
		if err != nil {
			return nil, fmt.Errorf("resolve configured agent command: %w", err)
		}
		info, err := os.Stat(abs)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
			return nil, fmt.Errorf("the configured agent command cannot be run: %q is not an executable file", program)
		}
		resolved = abs
	} else {
		found, err := exec.LookPath(program)
		if err == nil {
			resolved = found
		} else if executable, execErr := os.Executable(); execErr == nil {
			candidate := filepath.Join(filepath.Dir(executable), program)
			info, statErr := os.Stat(candidate)
			if statErr != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
				return nil, fmt.Errorf("the configured agent command cannot be run: %q is neither on PATH nor beside sdtagent", program)
			}
			resolved = candidate
		} else {
			return nil, fmt.Errorf("the configured agent command cannot be run: %q is not on PATH", program)
		}
	}
	return append([]string{resolved}, argv[1:]...), nil
}

func (runtime *agentRuntime) ensureBridge() (*acpbridge.Bridge, error) {
	if err := runtime.loadConfig(); err != nil {
		return nil, err
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if runtime.bridge == nil {
		runtime.bridge = acpbridge.New(acpbridge.Options{Root: runtime.root, Version: "dev", Models: append([]string(nil), runtime.models...)})
		if runtime.trace != nil {
			runtime.bridge.SetTrace(runtime.trace)
		}
		runtime.bridge.ListenStatus(runtime.broadcastStatus)
	}
	return runtime.bridge, nil
}

func (runtime *agentRuntime) broadcastStatus(posture acpbridge.Posture) {
	state := runtime.state(posture.SessionID)
	payload, err := acpbridge.EncodeStatus(acpbridge.StatusEnvelope{
		Activated: state.Activated, Connected: state.Connected, Status: state.Status,
		SessionID: state.Session, Model: state.Model, Error: state.Error,
	})
	if err != nil {
		return
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	for stream := range runtime.statusStreams {
		pushAgentFrame(stream, payload)
	}
}

func (runtime *agentRuntime) subscribeStatus() (chan []byte, func()) {
	stream := make(chan []byte, 1)
	runtime.mu.Lock()
	if runtime.statusStreams == nil {
		runtime.statusStreams = make(map[chan []byte]struct{})
	}
	runtime.statusStreams[stream] = struct{}{}
	runtime.mu.Unlock()
	return stream, func() {
		runtime.mu.Lock()
		delete(runtime.statusStreams, stream)
		runtime.mu.Unlock()
	}
}

func (runtime *agentRuntime) state(session string) agentRuntimeState {
	state := agentRuntimeState{Status: string(acpbridge.StatusIdle)}
	if err := runtime.loadConfig(); err != nil {
		state.Error = err.Error()
		return state
	}
	runtime.mu.Lock()
	state.Command = append([]string(nil), runtime.argv...)
	state.Models = append([]string(nil), runtime.models...)
	bridge := runtime.bridge
	runtime.mu.Unlock()
	if bridge == nil {
		return state
	}
	status, note := bridge.Status()
	state.Status = string(status)
	state.Activated = bridge.Activated()
	state.Model = bridge.Posture().Model
	if state.Model == "" && len(state.Models) > 0 {
		state.Model = state.Models[0]
	}
	if session == "" {
		session = bridge.SessionID()
	}
	if session != "" {
		state.Session, state.Connected = session, true
		state.SessionIdentity = "direct:" + session
	}
	state.Error = note
	if state.Error == "" {
		state.Error = runtime.traceReason
	}
	if state.Error == "" && runtime.trace != nil {
		state.Error = runtime.trace.issueSentence()
	}
	return state
}

func (runtime *agentRuntime) activate(ctx context.Context, restoreSession string) (agentRuntimeState, error) {
	bridge, err := runtime.ensureBridge()
	if err != nil {
		return runtime.state(""), err
	}
	runtime.mu.Lock()
	command := append([]string(nil), runtime.argv...)
	runtime.mu.Unlock()
	session, restored, restoreNote, err := bridge.EnsureStartedWithSession(ctx, command, runtime.root, restoreSession)
	if err != nil {
		return runtime.state(""), err
	}
	if _, err := bridge.CurrentSession(ctx); err != nil {
		return runtime.state(""), err
	}
	state := runtime.state(session)
	if restoreSession != "" {
		switch {
		case restored:
			state.HistoryNote = "The saved ACP conversation was restored."
		case restoreNote != "":
			state.HistoryNote = "The prior ACP conversation is visible, but the provider could not restore its context."
		}
	}
	return state, nil
}

func (runtime *agentRuntime) deactivate() error {
	runtime.mu.Lock()
	bridge := runtime.bridge
	runtime.mu.Unlock()
	if bridge == nil {
		return nil
	}
	return bridge.Stop()
}

func (runtime *agentRuntime) newConversation(ctx context.Context) (agentRuntimeState, error) {
	runtime.mu.Lock()
	bridge := runtime.bridge
	runtime.mu.Unlock()
	if bridge == nil || !bridge.Activated() {
		return runtime.state(""), acpbridge.ErrNotActivated
	}
	session, err := bridge.NewConversation(ctx)
	if err != nil {
		return runtime.state(""), err
	}
	return runtime.state(session), nil
}

func (runtime *agentRuntime) close() error {
	runtime.mu.Lock()
	bridge := runtime.bridge
	runtime.mu.Unlock()
	var closeErr error
	if bridge != nil {
		closeErr = bridge.Close()
	}
	if runtime.trace != nil {
		closeErr = errors.Join(closeErr, runtime.trace.close())
	}
	return closeErr
}
