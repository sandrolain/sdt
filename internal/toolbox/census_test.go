package toolbox

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCensusUsesNormalizedAndRuntimeRecords(t *testing.T) {
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), []byte("project: census-test\ngroup: census-test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })

	lines := []string{
		`{"ts":"2026-12-01T10:00:00Z","command":"sed -i 's/a/b/' f"}`,
		fmt.Sprintf(`{"type":"event_msg","timestamp":"2026-12-01T10:01:00Z","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c1","cwd":%q,"argv":["/bin/zsh","-lc","echo codex"]}}}`, root),
		fmt.Sprintf(`{"type":"assistant","timestamp":"2026-12-01T10:02:00Z","cwd":%q,"sessionId":"claude-s","message":{"content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"echo claude"}}]}}`, root),
		`{"type":"user","sessionId":"claude-s","message":{"content":[{"type":"tool_result","tool_use_id":"t1"}]}}`,
		fmt.Sprintf(`{"type":"tool.execution_start","timestamp":"2026-12-01T10:03:00Z","session_id":"copilot-s","data":{"tool_name":"bash","tool_call_id":"t1","cwd":%q,"arguments":{"command":"echo copilot"}}}`, root),
		`{"type":"tool.execution_complete","session_id":"copilot-s","data":{"tool_call_id":"t1"}}`,
		`{"type":"unknown.event"}`,
	}
	input := strings.Join(lines, "\n")
	census, _, _ := rootCmd.Find([]string{"census"})
	out := string(execute(t, census, []byte(input), "--format", "json", "--since", "2026-12-01"))
	var result struct {
		Total       int `json:"total"`
		Unsupported int `json:"unsupported"`
		Shapes      []struct {
			Name  string `json:"name"`
			Count int    `json:"count"`
		} `json:"shapes"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("census JSON: %v\n%s", err, out)
	}
	if result.Total != 4 || result.Unsupported != 1 {
		t.Fatalf("census summary = %+v", result)
	}
	filtered := string(execute(t, census, []byte(input), "--format", "json", "--since", "2026-12-01T10:01:00Z"))
	if err := json.Unmarshal([]byte(filtered), &result); err != nil {
		t.Fatalf("filtered census JSON: %v\n%s", err, filtered)
	}
	if result.Total != 3 {
		t.Fatalf("date-filtered total = %d, want 3", result.Total)
	}
}
