package cmd

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/usage"
)

// newUsageProject makes a throwaway project the usage log can resolve, and runs
// the test from inside it so nothing is written into this repository's own log.
func newUsageProject(t *testing.T) string {
	t.Helper()
	// TestMain turns the log off for the suite; this helper is how a test turns
	// it back on.
	t.Setenv(usage.EnvOff, "")
	dir := t.TempDir()
	config := "project: test\ngroup: test\n"
	if err := os.WriteFile(filepath.Join(dir, ".sdt.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	return dir
}

// usageLines returns the records written under root, one string per line.
func usageLines(t *testing.T, root string) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(usage.Dir(root), "usage-*.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, path := range paths {
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(content)), "\n") {
			if line != "" {
				lines = append(lines, line)
			}
		}
	}
	return lines
}

// TestUsageRecordHoldsNoArguments is the privacy contract: the record holds
// command and executable identity, bounded metrics, and no captured argv by default.
func TestUsageRecordHoldsNoArguments(t *testing.T) {
	root := newUsageProject(t)

	out, _, err := runRoot(t, "version", "--input", "supersecret", "--progress", "none")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out, `"version"`) {
		t.Fatalf("stdout = %q", out)
	}

	lines := usageLines(t, root)
	if len(lines) != 1 {
		t.Fatalf("expected one record, got %d: %q", len(lines), lines)
	}
	if strings.Contains(lines[0], "supersecret") {
		t.Fatalf("the record carries the argument: %s", lines[0])
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal([]byte(lines[0]), &record); err != nil {
		t.Fatalf("record is not JSON: %v", err)
	}
	var keys []string
	for key := range record {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	want := []string{"cmd", "executable", "exit", "ms", "out", "ts"}
	if len(keys) < len(want) || len(keys) > len(want)+5 {
		t.Fatalf("unexpected record keys: %v", keys)
	}
	for _, key := range want {
		if _, ok := record[key]; !ok {
			t.Fatalf("record is missing %q: %v", key, keys)
		}
	}
	for _, key := range keys {
		if key != "cmd" && key != "executable" && key != "exit" && key != "ms" && key != "out" && key != "ts" && key != "hits" && key != "source" && key != "rss_bytes" && key != "go_allocated_bytes" {
			t.Fatalf("unexpected record field %q", key)
		}
	}
	var cmd string
	if err := json.Unmarshal(record["cmd"], &cmd); err != nil {
		t.Fatal(err)
	}
	if cmd != "version" {
		t.Fatalf("cmd = %q, want the command path", cmd)
	}
	var executable string
	if err := json.Unmarshal(record["executable"], &executable); err != nil || executable != "sdt" {
		t.Fatalf("executable = %q, error = %v", executable, err)
	}
}

func TestUsageArgumentsAndMetricsAreConfigurableAndGainHidesArgv(t *testing.T) {
	root := newUsageProject(t)
	config := "project: test\ngroup: test\nusage:\n  arguments: true\n  memory: true\n  cpu: true\n"
	if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	originalArgs := os.Args
	os.Args = []string{"sdt", "version", "--input", "private query", "--progress", "none"}
	t.Cleanup(func() { os.Args = originalArgs })
	if _, _, err := runRoot(t, "version", "--input", "private query", "--progress", "none"); err != nil {
		t.Fatal(err)
	}
	lines := usageLines(t, root)
	if len(lines) != 1 {
		t.Fatalf("records = %v", lines)
	}
	var record map[string]json.RawMessage
	if err := json.Unmarshal([]byte(lines[0]), &record); err != nil {
		t.Fatal(err)
	}
	var argv []string
	if err := json.Unmarshal(record["argv"], &argv); err != nil {
		t.Fatalf("argv missing or invalid: %v", err)
	}
	if !strings.Contains(strings.Join(argv, " "), "private query") {
		t.Fatalf("argv = %q", argv)
	}
	for _, key := range []string{"go_allocated_bytes"} {
		if _, ok := record[key]; !ok {
			t.Errorf("record missing %s: %s", key, lines[0])
		}
	}
	for _, key := range []string{"rss_bytes", "cpu_user_ms", "cpu_system_ms", "cpu_peak_percent"} {
		_, present := record[key]
		if supported := runtime.GOOS == "darwin" || runtime.GOOS == "linux"; supported != present {
			t.Errorf("platform %s support for %s = %v: %s", runtime.GOOS, key, present, lines[0])
		}
	}
	out, _, err := runRoot(t, "gain", "--since", "all", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "private query") || strings.Contains(out, "argv") {
		t.Fatalf("gain leaked argv: %s", out)
	}
	var payload gainPayload
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.GoAllocatedBytes == nil || *payload.GoAllocatedBytes <= 0 || payload.CPUPeakPercent == nil {
		t.Fatalf("resource report = %+v", payload)
	}
}

func TestGainReportsDurationAndMemory(t *testing.T) {
	root := newUsageProject(t)
	firstRSS := int64(1024)
	secondRSS := int64(2048)
	entries := []usage.Entry{
		{TS: "2026-10-30T06:00:00Z", Cmd: "read", MS: 5, RSSBytes: &firstRSS},
		{TS: "2026-10-30T06:00:01Z", Cmd: "read", MS: 15, RSSBytes: &secondRSS},
		{TS: "2026-10-30T06:00:02Z", Cmd: "write", MS: 20},
	}
	for _, entry := range entries {
		if err := usage.Append(root, entry); err != nil {
			t.Fatal(err)
		}
	}

	for _, format := range []string{"json", "yaml"} {
		out, _, err := runRoot(t, "gain", "--since", "all", "--format", format)
		if err != nil {
			t.Fatalf("gain --format %s: %v", format, err)
		}
		for _, want := range []string{"min_ms", "mean_ms", "max_ms", "peak_rss_bytes"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s output missing %q: %s", format, want, out)
			}
		}
	}
	out, _, err := runRoot(t, "gain", "--since", "all")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"duration ms min 5, mean 13.3, max 20", "peak process RSS", "2.0K"} {
		if !strings.Contains(out, want) {
			t.Errorf("text output missing %q: %s", want, out)
		}
	}
}

func TestGainCombinesLegacyAndExecutableScopedRecords(t *testing.T) {
	root := newUsageProject(t)
	now := time.Now().UTC().Format(time.RFC3339)
	for _, entry := range []usage.Entry{
		{TS: now, Cmd: "read"},
		{TS: now, Executable: "sdtx", Cmd: "read"},
	} {
		if err := usage.Append(root, entry); err != nil {
			t.Fatal(err)
		}
	}
	out, _, err := runRoot(t, "gain", "--since", "all", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var payload gainPayload
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.Calls != 2 || len(payload.Commands) != 2 {
		t.Fatalf("gain report = %+v", payload)
	}
	identities := map[string]int{}
	for _, row := range payload.Commands {
		identities[row.Executable+":"+row.Command] = row.Calls
	}
	if identities[":read"] != 1 || identities["sdtx:read"] != 1 {
		t.Fatalf("command identities = %+v", payload.Commands)
	}
	text, _, err := runRoot(t, "gain", "--since", "all")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "sdtx read") || !strings.Contains(text, "read") {
		t.Fatalf("text report lost executable identity: %s", text)
	}
}

func TestUsageOffByEnvAndConfig(t *testing.T) {
	t.Run("SDT_USAGE=off", func(t *testing.T) {
		root := newUsageProject(t)
		t.Setenv(usage.EnvOff, "off")
		if _, _, err := runRoot(t, "version", "--input", "hi", "--progress", "none"); err != nil {
			t.Fatalf("run: %v", err)
		}
		if lines := usageLines(t, root); len(lines) != 0 {
			t.Fatalf("expected no record, got %q", lines)
		}
	})
	t.Run("usage.enabled false", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv(usage.EnvOff, "")
		config := "project: test\ngroup: test\nusage:\n  enabled: false\n"
		if err := os.WriteFile(filepath.Join(root, ".sdt.yaml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Chdir(root)
		if _, _, err := runRoot(t, "version", "--input", "hi", "--progress", "none"); err != nil {
			t.Fatalf("run: %v", err)
		}
		if lines := usageLines(t, root); len(lines) != 0 {
			t.Fatalf("expected no record, got %q", lines)
		}
	})
}

// TestUsageFailureLeavesTheCommandIntact pins the rule that the log is a
// measurement: a directory it cannot write never changes the result or the
// exit status.
func TestUsageFailureLeavesTheCommandIntact(t *testing.T) {
	root := newUsageProject(t)
	// .sdt is a regular file, so the usage directory cannot be created under it.
	if err := os.WriteFile(filepath.Join(root, ".sdt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, _, err := runRoot(t, "version", "--input", "hello", "--progress", "none")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out, `"version"`) {
		t.Fatalf("stdout = %q, want the result unchanged", out)
	}
}

func TestGainExcludesItselfAndInternalCalls(t *testing.T) {
	root := newUsageProject(t)
	zero := 0
	entries := []usage.Entry{
		{TS: "2026-10-30T06:00:00Z", Cmd: "context search", Out: 120, Hits: &zero},
		{TS: "2026-10-30T06:00:01Z", Cmd: "gain", Out: 500},
		{TS: "2026-10-30T06:00:02Z", Cmd: "context status set", Source: usage.SourceInternal, Out: 40},
	}
	for _, e := range entries {
		if err := usage.Append(root, e); err != nil {
			t.Fatal(err)
		}
	}

	out, _, err := runRoot(t, "gain", "--since", "all", "--json")
	if err != nil {
		t.Fatalf("gain: %v", err)
	}
	var payload gainPayload
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("gain --json is not JSON: %v\n%s", err, out)
	}
	if payload.Calls != 1 {
		t.Fatalf("calls = %d, want the recorded call only", payload.Calls)
	}
	if payload.ExcludedSelf != 1 || payload.ExcludedInternal != 1 {
		t.Fatalf("excluded = %d self, %d internal", payload.ExcludedSelf, payload.ExcludedInternal)
	}
	if payload.HitsReported != 1 || payload.HitsFound != 0 {
		t.Fatalf("a reported zero must count as a miss: %+v", payload)
	}

	allOut, _, err := runRoot(t, "gain", "--since", "all", "--all", "--json")
	if err != nil {
		t.Fatalf("gain --all: %v", err)
	}
	var allPayload gainPayload
	if err := json.Unmarshal([]byte(allOut), &allPayload); err != nil {
		t.Fatal(err)
	}
	if allPayload.Calls < 3 {
		t.Fatalf("--all calls = %d, want the excluded rows back", allPayload.Calls)
	}
}

func TestGainTextStatesNoCounterfactual(t *testing.T) {
	newUsageProject(t)
	out, _, err := runRoot(t, "gain")
	if err != nil {
		t.Fatalf("gain: %v", err)
	}
	if !strings.Contains(out, "No counterfactual saving is computed") {
		t.Fatalf("the report must refuse the counterfactual:\n%s", out)
	}
	if !strings.Contains(out, "window") {
		t.Fatalf("the report must name its window:\n%s", out)
	}
	if !strings.Contains(out, "duration ms: unavailable") {
		t.Fatalf("an empty window must not report zero as a measured duration:\n%s", out)
	}
	jsonOut, _, err := runRoot(t, "gain", "--since", "all", "--format", "json")
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jsonOut), &payload); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"min_ms", "mean_ms", "max_ms"} {
		if _, ok := payload[key]; ok {
			t.Errorf("empty window unexpectedly reports %s", key)
		}
	}
}

func TestGainRejectsUnparsableWindow(t *testing.T) {
	newUsageProject(t)
	var stderr string
	shouldExitWithCode(t, 1, func() string {
		_, stderr, _ = runRoot(t, "gain", "--since", "whenever")
		return ""
	})
	if !strings.Contains(stderr, "invalid --since") {
		t.Fatalf("expected an invalid --since error, got %q", stderr)
	}
}
