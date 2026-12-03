package acpfixture

import (
	"encoding/json"
	"fmt"
	"strings"
)

const (
	updateField         = "update"
	sessionUpdateField  = "sessionUpdate"
	contentField        = "content"
	textField           = "text"
	textBlockType       = "text"
	stopReasonField     = "stopReason"
	kindField           = "kind"
	nameField           = "name"
	messageIDField      = "messageId"
	optionIDField       = "optionId"
	sessionUpdateMethod = "session/update"
	fixtureCollisionID  = "fixture-collision"
	stopReasonEndTurn   = "end_turn"
	agentMessageChunk   = "agent_message_chunk"
	agentThoughtChunk   = "agent_thought_chunk"
	userMessageChunk    = "user_message_chunk"
)

// Event is one ACP notification produced by a scripted scenario.
type Event struct {
	Method string
	ID     json.RawMessage
	Params any
}

// RPCError is a JSON-RPC error response produced by a scripted scenario.
type RPCError struct {
	Code    int
	Message string
	Data    any
}

// Response is the common result of running one request against a scenario. Both the
// stdio fixture and the controlled test peer use it so their protocol events agree.
type Response struct {
	Result        any
	Error         *RPCError
	Notifications []Event
}

// Scenario holds per-agent state for one named ACP script.
type Scenario struct {
	Script    Script
	sessionID string
	sessions  int
}

// NewScenario creates a deterministic peer script with one stable session.
func NewScenario(script Script) *Scenario { return &Scenario{Script: script} }

// Handle answers one agent request and returns any notifications that must be sent
// before its response. The transport adapters own framing and process lifetime.
func (s *Scenario) Handle(method string, params json.RawMessage) Response {
	switch method {
	case "initialize":
		capabilities := map[string]any{}
		if s.Script == ScriptLoadable || s.Script == ScriptLoadRefuse {
			capabilities["loadSession"] = true
		}
		return Response{Result: map[string]any{"protocolVersion": 1, "agentCapabilities": capabilities, "authMethods": []any{}}}
	case "session/new":
		if s.Script == ScriptLoadable || s.Script == ScriptLoadRefuse {
			s.sessions++
			prefix := "fixture-session"
			if s.Script == ScriptLoadRefuse {
				prefix = "fixture-fresh"
			}
			s.sessionID = fmt.Sprintf("%s-%d", prefix, s.sessions)
		} else {
			s.sessionID = "fixture-session"
		}
		result := map[string]any{sessionIDField: s.sessionID}
		if s.Script == ScriptModels || s.Script == ScriptRejectModel {
			result["configOptions"] = []any{modelOption("fixture/default", "fixture/default", "fixture/alternate")}
		}
		return Response{Result: result}
	case "session/load":
		if s.Script == ScriptLoadRefuse {
			return Response{Error: &RPCError{Code: -32602, Message: "fixture does not retain this session"}}
		}
		var request struct {
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal(params, &request); err != nil || request.SessionID == "" {
			return Response{Error: &RPCError{Code: -32602, Message: "invalid fixture session"}}
		}
		s.sessionID = request.SessionID
		return Response{Result: map[string]any{}}
	case "session/set_config_option":
		if s.Script == ScriptRejectModel {
			return Response{Error: &RPCError{Code: -32602, Message: "fixture model rejected"}}
		}
		var request struct {
			Value string `json:"value"`
		}
		if err := json.Unmarshal(params, &request); err != nil {
			return Response{Error: &RPCError{Code: -32602, Message: "invalid model configuration request"}}
		}
		return Response{Result: map[string]any{"configOptions": []any{modelOption(request.Value, "fixture/default", "fixture/alternate")}}}
	case "session/cancel":
		return Response{Result: nil}
	case "session/prompt":
		return s.prompt()
	default:
		return Response{Error: &RPCError{Code: -32601, Message: "method not found: " + method}}
	}
}

func (s *Scenario) prompt() Response {
	if s.Script == ScriptFail {
		return Response{Error: &RPCError{Code: -32000, Message: "provider.free-limit: free usage limit reached (fixture)"}}
	}
	var events []Event
	switch s.Script {
	case ScriptAsk:
		events = append(events, Event{Method: "elicitation/create", ID: json.RawMessage(`"fixture-question-rpc"`), Params: map[string]any{
			"requestId": "fixture-question", sessionIDField: s.sessionID,
			modeField: "form", "message": "Which fixture mode should run?",
			"schema": map[string]any{typeField: "object", "properties": map[string]any{
				modeField: map[string]any{typeField: "string", "title": "Mode", "enum": []string{"answer", "fail"}},
			}, "required": []string{modeField}},
		}})
	case ScriptPermission:
		events = append(events, Event{Method: "session/request_permission", ID: json.RawMessage(`"fixture-permission-rpc"`), Params: map[string]any{
			sessionIDField: s.sessionID,
			"toolCall":     map[string]any{"toolCallId": "fixture-call", kindField: "edit", "title": "Write fixture output", "rawInput": map[string]any{"path": "fixture.txt"}},
			"options": []any{
				map[string]any{optionIDField: "allow_once", nameField: "Allow once", kindField: "allow_once"},
				map[string]any{optionIDField: "reject_once", nameField: "Reject", kindField: "reject_once"},
			},
		}})
	case ScriptRoleCollision:
		events = append(events,
			Event{Method: sessionUpdateMethod, Params: map[string]any{
				sessionIDField: s.sessionID, updateField: map[string]any{
					sessionUpdateField: userMessageChunk, messageIDField: fixtureCollisionID,
					contentField: map[string]any{typeField: textBlockType, textField: "User echo."},
				},
			}},
			Event{Method: sessionUpdateMethod, Params: map[string]any{
				sessionIDField: s.sessionID, updateField: map[string]any{
					sessionUpdateField: agentThoughtChunk, messageIDField: fixtureCollisionID,
					contentField: map[string]any{typeField: textBlockType, textField: "Assistant thought."},
				},
			}},
			Event{Method: sessionUpdateMethod, Params: map[string]any{
				sessionIDField: s.sessionID, updateField: map[string]any{
					sessionUpdateField: agentMessageChunk, messageIDField: fixtureCollisionID,
					contentField: map[string]any{typeField: textBlockType, textField: "Assistant text."},
				},
			}},
		)
	}
	if s.Script == ScriptEmpty {
		return Response{Result: map[string]any{stopReasonField: stopReasonEndTurn}, Notifications: events}
	}
	if s.Script == ScriptRoleCollision {
		return Response{Result: map[string]any{stopReasonField: stopReasonEndTurn}, Notifications: events}
	}
	if s.Script == ScriptThought {
		events = append(events, Event{Method: sessionUpdateMethod, Params: map[string]any{
			sessionIDField: s.sessionID, updateField: map[string]any{
				sessionUpdateField: agentThoughtChunk,
				contentField:       map[string]any{typeField: textBlockType, textField: "Checking the fixture path."},
			},
		}})
	}
	if s.Script != ScriptThought && s.Script != ScriptAnswer && s.Script != ScriptAsk && s.Script != ScriptPermission && s.Script != ScriptRoleCollision && s.Script != ScriptModels && s.Script != ScriptRejectModel {
		return Response{Error: &RPCError{Code: -32602, Message: "unknown fixture script"}}
	}
	text := "Fixture answer."
	if s.Script == ScriptAnswer {
		text = strings.Repeat(LongAnswer, Repeat)
	}
	texts := []string{text}
	if s.Script == ScriptAnswer {
		texts = chunks(text)
	}
	for _, chunk := range texts {
		events = append(events, Event{Method: sessionUpdateMethod, Params: map[string]any{
			sessionIDField: s.sessionID, updateField: map[string]any{
				sessionUpdateField: agentMessageChunk,
				contentField:       map[string]any{typeField: textBlockType, textField: chunk},
			},
		}})
	}
	return Response{Result: map[string]any{stopReasonField: stopReasonEndTurn}, Notifications: events}
}

func chunks(text string) []string {
	lines := strings.SplitAfter(text, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func modelOption(current string, choices ...string) map[string]any {
	options := make([]map[string]any, 0, len(choices))
	for _, choice := range choices {
		options = append(options, map[string]any{"value": choice, nameField: choice})
	}
	return map[string]any{"id": "model", nameField: "Model", "category": "model", typeField: "select", "currentValue": current, "options": options}
}
