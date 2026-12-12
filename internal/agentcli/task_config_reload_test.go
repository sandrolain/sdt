//go:build unix

package agentcli

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/agentconfig"
	"github.com/sandrolain/sdt/internal/delegation"
)

func taskConfigReloadProject(t *testing.T) string {
	t.Helper()
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(workingDirectory, "..", "..", "context", ".tmp")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "agent-config-reload-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove test project root: %v", err)
		}
	})
	return root
}

func TestConfigReloadIsValidatedAtomicAndReplayable(t *testing.T) {
	root := taskConfigReloadProject(t)
	configPath := filepath.Join(root, ".sdt.yaml")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	config := configReloadFixture(executable, false)
	writeConfigReloadFixture(t, configPath, config)
	store := delegation.NewOrchestrationStore(root)
	api := taskAPI{root: root, store: store}

	first := postConfigReload(t, api, "reload-first")
	if first.Code != 200 {
		t.Fatalf("initial reload status=%d body=%s", first.Code, first.Body)
	}
	firstReceipt := decodeConfigReloadReceipt(t, first)
	firstActive, err := store.ReadActiveConfig()
	if err != nil || firstActive.Revision != 1 {
		t.Fatalf("initial active config = %+v, %v", firstActive, err)
	}
	if err := store.Create(delegation.Task{ID: "config-pinned", Role: "reviewer", ConfigSnapshot: firstActive.Config}); err != nil {
		t.Fatal(err)
	}
	if err := store.Update("config-pinned", "worker_started", "Worker started", func(task *delegation.Task) error {
		task.Status = delegation.TaskRunning
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// Simulate a lost response by replaying the stable request after the active
	// config has already been committed.
	retry := postConfigReload(t, api, "reload-first")
	if retry.Code != 200 {
		t.Fatalf("reload retry status=%d body=%s", retry.Code, retry.Body)
	}
	retryReceipt := decodeConfigReloadReceipt(t, retry)
	if retryReceipt.Status != delegation.RequestComplete || string(retryReceipt.Result) != string(firstReceipt.Result) {
		t.Fatalf("reload retry receipt = %+v, want the original result", retryReceipt)
	}

	invalid := "delegation:\n  agents:\n    - name: incomplete\n"
	if err := os.WriteFile(configPath, []byte(invalid), 0o600); err != nil {
		t.Fatal(err)
	}
	bad := postConfigReload(t, api, "reload-invalid")
	if bad.Code == 200 {
		t.Fatal("invalid candidate was activated")
	}
	unchanged, err := store.ReadActiveConfig()
	if err != nil || unchanged.Revision != firstActive.Revision || unchanged.Digest != firstActive.Digest {
		t.Fatalf("invalid reload changed active config: %+v, %v", unchanged, err)
	}

	config.Delegation.Trace = true
	writeConfigReloadFixture(t, configPath, config)
	updated := postConfigReload(t, api, "reload-updated")
	if updated.Code != 200 {
		t.Fatalf("updated reload status=%d body=%s", updated.Code, updated.Body)
	}
	secondActive, err := store.ReadActiveConfig()
	if err != nil || secondActive.Revision != 2 || secondActive.Digest == firstActive.Digest {
		t.Fatalf("updated active config = %+v, %v", secondActive, err)
	}
	pinnedTask, err := store.Read("config-pinned")
	var pinnedConfig, expectedConfig any
	if err == nil {
		err = json.Unmarshal(pinnedTask.ConfigSnapshot, &pinnedConfig)
	}
	if err == nil {
		err = json.Unmarshal(firstActive.Config, &expectedConfig)
	}
	if err != nil || !reflect.DeepEqual(pinnedConfig, expectedConfig) {
		t.Fatalf("running task launch config changed across reload: %+v, %v", pinnedTask.ConfigSnapshot, err)
	}
}

func configReloadFixture(executable string, trace bool) struct {
	Agent struct {
		Command []string `yaml:"command"`
	} `yaml:"agent"`
	Delegation agentconfig.DelegationConfig `yaml:"delegation"`
} {
	var config struct {
		Agent struct {
			Command []string `yaml:"command"`
		} `yaml:"agent"`
		Delegation agentconfig.DelegationConfig `yaml:"delegation"`
	}
	config.Agent.Command = []string{executable}
	config.Delegation = agentconfig.DelegationConfig{
		Agents: []agentconfig.DelegationAgentConfig{{
			Name: "fixture", Command: []string{executable}, Model: "fixture/test",
			Roles: []string{"reviewer"}, Capabilities: []string{"read"},
			Concurrency: 1, Cooldown: "1s",
		}},
		MaxAttempts: 1, MaxDuration: "1m", Trace: trace,
	}
	return config
}

func writeConfigReloadFixture(t *testing.T, path string, config any) {
	t.Helper()
	data, err := yaml.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func postConfigReload(t *testing.T, api taskAPI, requestID string) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"request_id":"` + requestID + `"}`
	request := httptest.NewRequest("POST", "/v1/config/reload", strings.NewReader(body))
	response := httptest.NewRecorder()
	api.handleConfigReload(response, request)
	return response
}

func decodeConfigReloadReceipt(t *testing.T, response *httptest.ResponseRecorder) delegation.RequestReceipt {
	t.Helper()
	var receipt delegation.RequestReceipt
	if err := json.Unmarshal(response.Body.Bytes(), &receipt); err != nil {
		t.Fatalf("decode config reload receipt: %v; body=%s", err, response.Body)
	}
	return receipt
}
