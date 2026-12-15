package census

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestParseNormalizedAndRuntimeRecords(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "nested")
	if err := os.Mkdir(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"ts":"2026-12-01T10:00:00Z","command":"sed -i 's/a/b/' f","cwd":"` + inside + `","source":"normalized"}`,
		`{"type":"event_msg","timestamp":"2026-12-01T10:01:00Z","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"codex-1","cwd":"` + inside + `","argv":["/bin/zsh","-lc","echo codex"]}}}`,
		`{"type":"event_msg","timestamp":"2026-12-01T10:01:00Z","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"codex-1","cwd":"` + inside + `","argv":["/bin/zsh","-lc","echo codex"]}}}`,
		`{"type":"assistant","timestamp":"2026-12-01T10:02:00Z","cwd":"` + inside + `","sessionId":"claude-s","message":{"content":[{"type":"tool_use","id":"claude-1","name":"Bash","input":{"command":"echo claude"}}]}}`,
		`{"type":"user","sessionId":"claude-s","message":{"content":[{"type":"tool_result","tool_use_id":"claude-1"}]}}`,
		`{"type":"tool.execution_start","timestamp":"2026-12-01T10:03:00Z","session_id":"copilot-s","data":{"tool_name":"bash","tool_call_id":"copilot-1","cwd":"` + inside + `","arguments":{"command":"echo copilot"}}}`,
		`{"type":"tool.execution_complete","session_id":"copilot-s","data":{"tool_call_id":"copilot-1"}}`,
		`{"type":"event_msg","timestamp":"2026-12-01T10:04:00Z","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"outside","cwd":"/tmp/other","argv":["echo","ignored"]}}}`,
	}
	data := make([][]byte, len(lines))
	for i, line := range lines {
		data[i] = []byte(line)
	}
	got, unsupported, err := ParseJSONL(data, root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("got %d records (%+v), want normalized + three adapters", len(got), got)
	}
	if got[1].Source != "codex" || got[1].Command != "echo codex" || got[2].Source != "claude" || got[3].Source != "copilot" {
		t.Fatalf("records = %+v", got)
	}
	if unsupported != 0 {
		t.Fatalf("unsupported = %d, want 0", unsupported)
	}
}

func TestParseJSONLRejectsMalformedAndCountsIncomplete(t *testing.T) {
	if _, _, err := ParseJSONL([][]byte{[]byte("{")}, t.TempDir()); err == nil {
		t.Fatal("malformed JSON was accepted")
	}
	root := t.TempDir()
	line := fmt.Sprintf(`{"type":"assistant","timestamp":"2026-12-01T10:00:00Z","cwd":%q,"sessionId":"s","message":{"content":[{"type":"tool_use","id":"pending","name":"Bash","input":{"command":"echo pending"}}]}}`, root)
	got, unsupported, err := ParseJSONL([][]byte{[]byte(line)}, root)
	if err != nil || len(got) != 0 || unsupported != 1 {
		t.Fatalf("ParseJSONL = %+v, %d, %v; want incomplete call excluded and counted", got, unsupported, err)
	}
}

func TestCopilotWorkspaceMetadataResolvesSessionProject(t *testing.T) {
	root := t.TempDir()
	workspace, err := WorkspaceRoots([]byte("sessions:\n  - session_id: copilot-s\n    cwd: " + root + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	lines := [][]byte{
		[]byte(`{"type":"tool.execution_start","timestamp":"2026-12-01T10:00:00Z","session_id":"copilot-s","data":{"tool_name":"bash","tool_call_id":"call-1","arguments":{"command":"echo hi"}}}`),
		[]byte(`{"type":"tool.execution_complete","session_id":"copilot-s","data":{"tool_call_id":"call-1"}}`),
	}
	got, unsupported, err := ParseJSONLWithWorkspace(lines, root, workspace)
	if err != nil || len(got) != 1 || got[0].Source != "copilot" || unsupported != 0 {
		t.Fatalf("ParseJSONLWithWorkspace = %+v, %d, %v", got, unsupported, err)
	}
}
