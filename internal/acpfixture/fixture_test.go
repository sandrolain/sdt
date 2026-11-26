package acpfixture

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

// TestServeAnswersTheHandshakeAndStreamsTheScript drives the fixture the way the bridge
// does: requests one per line, notifications and results back.
func TestServeAnswersTheHandshakeAndStreamsTheScript(t *testing.T) {
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
		`{"jsonrpc":"2.0","id":2,"method":"session/new"}`,
		`{"jsonrpc":"2.0","id":3,"method":"session/prompt"}`,
	}, "\n") + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(in), &out, ScriptAnswer); err != nil {
		t.Fatalf("serve: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) < 4 {
		t.Fatalf("output = %d lines, want the handshake and the stream", len(lines))
	}
	var chunks int
	var sawEnd bool
	for _, line := range lines {
		var msg map[string]any
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			t.Fatalf("line is not JSON: %q", line)
		}
		if msg["method"] == "session/update" {
			chunks++
		}
		if result, ok := msg["result"].(map[string]any); ok && result["stopReason"] == "end_turn" {
			sawEnd = true
		}
	}
	if chunks == 0 || !sawEnd {
		t.Fatalf("chunks=%d end=%v, want a streamed answer and an end_turn", chunks, sawEnd)
	}
}

func TestServeRefusesTheTurnOnTheFailScript(t *testing.T) {
	in := `{"jsonrpc":"2.0","id":3,"method":"session/prompt"}` + "\n"
	var out bytes.Buffer
	if err := Serve(strings.NewReader(in), &out, ScriptFail); err != nil {
		t.Fatalf("serve: %v", err)
	}
	if !strings.Contains(out.String(), "provider.free-limit") {
		t.Fatalf("the failure script must carry the provider sentence: %s", out.String())
	}
}

func TestNamedScenariosShareStableProtocolEvents(t *testing.T) {
	tests := []struct {
		script      Script
		method      string
		wantEvent   string
		wantText    string
		wantError   string
		wantNoEvent bool
	}{
		{script: ScriptThought, method: "session/prompt", wantEvent: "session/update", wantText: "Checking the fixture path."},
		{script: ScriptEmpty, method: "session/prompt", wantNoEvent: true},
		{script: ScriptAsk, method: "session/prompt", wantEvent: "elicitation/create", wantText: "Which fixture mode should run?"},
		{script: ScriptPermission, method: "session/prompt", wantEvent: "session/request_permission", wantText: "Allow once"},
		{script: ScriptModels, method: "session/new", wantText: "fixture/alternate"},
		{script: ScriptRejectModel, method: "session/set_config_option", wantError: "fixture model rejected"},
		{script: ScriptRoleCollision, method: "session/prompt", wantEvent: "session/update", wantText: "fixture-collision"},
	}
	for _, tt := range tests {
		t.Run(string(tt.script), func(t *testing.T) {
			scenario := NewScenario(tt.script)
			scenario.Handle("session/new", nil)
			response := scenario.Handle(tt.method, json.RawMessage(`{"value":"fixture/alternate"}`))
			if tt.wantError != "" {
				if response.Error == nil || response.Error.Message != tt.wantError {
					t.Fatalf("error = %+v, want %q", response.Error, tt.wantError)
				}
				return
			}
			if tt.wantNoEvent && len(response.Notifications) != 0 {
				t.Fatalf("empty output emitted events: %+v", response.Notifications)
			}
			if tt.wantEvent != "" {
				found := false
				for _, event := range response.Notifications {
					if event.Method != tt.wantEvent {
						continue
					}
					encoded, err := json.Marshal(event.Params)
					if err != nil {
						t.Fatal(err)
					}
					if strings.Contains(string(encoded), tt.wantText) {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("events = %+v, missing %s", response.Notifications, tt.wantEvent)
				}
			}
			if tt.script == ScriptModels {
				encoded, _ := json.Marshal(response.Result)
				if !strings.Contains(string(encoded), tt.wantText) {
					t.Fatalf("model choices = %s", encoded)
				}
			}
			if tt.script == ScriptRoleCollision {
				if len(response.Notifications) != 3 {
					t.Fatalf("collision events = %+v, want user, thought and text", response.Notifications)
				}
				for i, update := range []string{"user_message_chunk", "agent_thought_chunk", "agent_message_chunk"} {
					params, _ := json.Marshal(response.Notifications[i].Params)
					if !strings.Contains(string(params), `"messageId":"`+fixtureCollisionID+`"`) || !strings.Contains(string(params), update) {
						t.Fatalf("collision event %d = %s, want id and %s", i, params, update)
					}
				}
			}
		})
	}
}

func TestScenarioRejectsMalformedModelConfigurationWithoutEchoingInput(t *testing.T) {
	response := NewScenario(ScriptModels).Handle("session/set_config_option", json.RawMessage(`{"value":`))
	if response.Error == nil || response.Error.Code != -32602 || response.Error.Message != "invalid model configuration request" {
		t.Fatalf("malformed model configuration response = %+v", response.Error)
	}
}
