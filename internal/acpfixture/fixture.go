// Package acpfixture runs a scripted ACP agent over a byte stream.
//
// It exists so the agent panel can be verified offline: the viewer spawns it like any
// other agent (`agent.command: ["sdt", "agent", "fixture"]`), and it answers initialize,
// session/new and session/prompt with a canned conversation — a long markdown answer or a
// provider refusal. No socket, no test harness, no network: a browser cell that used to
// need a paid turn runs against this.
package acpfixture

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// The protocol tags these messages carry.
const (
	jsonrpcField   = "jsonrpc"
	jsonrpcVersion = "2.0"
	sessionIDField = "sessionId"
	modeField      = "mode"
	typeField      = "type"
)

// Repeat is how many times the answer script repeats its text. The default 1 fits a tall
// panel; the follow-bottom cell sets it so the reply overflows and the scroll can be watched.
var Repeat = 1

// Script is the conversation the fixture plays.
type Script string

const (
	// ScriptAnswer streams a long markdown answer: enough prose to overflow the thread,
	// with a code fence, a table, a callout and a mermaid diagram.
	ScriptAnswer Script = "answer"
	// ScriptFail refuses the turn the way a provider out of quota does.
	ScriptFail Script = "fail"
	// ScriptAsk asks a question (elicitation) and then answers, so the panel's question
	// card can be driven without an agent that has one.
	ScriptAsk Script = "ask"
	// ScriptThought streams a thought and a short text answer.
	ScriptThought Script = "thought"
	// ScriptEmpty completes a turn without assistant chunks.
	ScriptEmpty Script = "empty"
	// ScriptPermission asks for one of two permission options before answering.
	ScriptPermission Script = "permission"
	// ScriptModels offers a model choice and accepts configuration changes.
	ScriptModels Script = "models"
	// ScriptRejectModel offers models and refuses a configuration change.
	ScriptRejectModel Script = "reject-model"
	// ScriptRoleCollision reuses one user message id for assistant thought and text chunks.
	ScriptRoleCollision Script = "role-collision"
	// ScriptLoadable supports session/load and names each new session distinctly.
	ScriptLoadable Script = "loadable"
	// ScriptLoadRefuse advertises session/load but refuses the saved provider session.
	ScriptLoadRefuse Script = "load-refuse"
)

// LongAnswer is the text ScriptAnswer streams. It is deliberately longer than the panel's
// viewport at any width, so follow-the-bottom can be watched rather than inferred.
const LongAnswer = `## Fixture answer

This answer is streamed by the acceptance fixture, not by a provider. It exists so the
panel's thread can be driven offline: it is long enough to overflow, it carries every
block the panel renders, and it is the same text on every run.

The first paragraph repeats itself a few times so the follow-bottom rule has something to
follow. A reader who scrolls up should stop following; a reader at the bottom should stay
there as each chunk arrives.

A list, for the spacing:

- one item, short;
- a second item with **bold** and ` + "`inline code`" + `;
- a third with a [link](https://example.com).

` + "```go" + `
func meaning(x int) int {
	if x == 0 {
		return 0
	}
	return meaning(x-1) + 1
}
` + "```" + `

| Block | Rendered by | Checked |
|---|---|---|
| code fence | the panel's markdown | yes |
| table | the panel's markdown | yes |
| callout | the panel's markdown | yes |

> [!NOTE]
> The fixture exists for the cells a paid turn could not run: the answer overflows, so
> follow-bottom is observable, and the blocks are the ones the stylesheet styles.

` + "```mermaid" + `
graph LR
  A[fixture] --> B[panel]
  B --> C[answer]
` + "```" + `

Closing paragraph: the stream ends here, with a stop reason of end_turn.
`

// Serve reads JSON-RPC requests, one per line, and writes the scripted answers until the
// reader ends. Writes are newline-delimited JSON, the transport the bridge speaks.
func Serve(r io.Reader, w io.Writer, script Script) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
	// Unbuffered on purpose: the client waits for each line as it is produced, and a
	// buffered writer that flushes at exit would deadlock the handshake.
	scenario := NewScenario(script)
	for scanner.Scan() {
		if err := serveLine(w, scanner.Text(), scenario); err != nil {
			return err
		}
	}
	return scanner.Err()
}

type rpcRequest struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

func serveLine(w io.Writer, line string, scenario *Scenario) error {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil
	}
	var request rpcRequest
	if err := json.Unmarshal([]byte(line), &request); err != nil {
		return fmt.Errorf("acpfixture: request: %w", err)
	}
	if request.Method == "" {
		// A response to a fixture request is not a new request for the peer to answer.
		return nil
	}
	return writeScenarioResponse(w, request.ID, scenario.Handle(request.Method, request.Params))
}

func writeScenarioResponse(w io.Writer, id json.RawMessage, response Response) error {
	for _, event := range response.Notifications {
		if len(event.ID) > 0 {
			if err := write(w, map[string]any{jsonrpcField: jsonrpcVersion, "id": event.ID, "method": event.Method, "params": event.Params}); err != nil {
				return err
			}
			continue
		}
		if err := notify(w, event.Method, event.Params); err != nil {
			return err
		}
	}
	if response.Error != nil {
		return replyError(w, id, response.Error.Code, response.Error.Message)
	}
	return reply(w, id, response.Result)
}

func reply(w io.Writer, id json.RawMessage, result any) error {
	return write(w, map[string]any{jsonrpcField: jsonrpcVersion, "id": json.RawMessage(id), "result": result})
}

func replyError(w io.Writer, id json.RawMessage, code int, message string) error {
	return write(w, map[string]any{
		jsonrpcField: jsonrpcVersion,
		"id":         json.RawMessage(id),
		"error":      map[string]any{"code": code, "message": message},
	})
}

func notify(w io.Writer, method string, params any) error {
	return write(w, map[string]any{jsonrpcField: jsonrpcVersion, "method": method, "params": params})
}

func write(w io.Writer, payload map[string]any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("acpfixture: encode: %w", err)
	}
	if _, err := w.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("acpfixture: write: %w", err)
	}
	return nil
}
