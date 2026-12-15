package census

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
)

// Record is one completed shell invocation extracted from a supported
// transcript event. Cwd is required for project attribution.
type Record struct {
	Timestamp string
	Command   string
	Cwd       string
	SessionID string
	ToolID    string
	Source    string
}

// ParseJSONL adapts normalized records and structured Codex, Claude Code and
// Copilot CLI events. Tool-use records are counted only when a matching
// completion/result event exists. Unsupported and incomplete lines are
// reported separately rather than guessed.
func ParseJSONL(lines [][]byte, projectRoot string) ([]Record, int, error) {
	return ParseJSONLWithWorkspace(lines, projectRoot, nil)
}

// ParseJSONLWithWorkspace accepts session-to-workspace roots collected from a
// Copilot workspace.yaml file when the event itself has no cwd.
//
//nolint:gocognit,gocyclo // This decoder keeps source-specific field ownership and pairing logic auditable together.
func ParseJSONLWithWorkspace(lines [][]byte, projectRoot string, workspace map[string]string) ([]Record, int, error) {
	type candidate struct {
		record Record
		ready  bool
	}
	candidates := map[string]candidate{}
	var direct []Record
	unsupported := 0
	for i, line := range lines {
		var obj map[string]any
		if err := json.Unmarshal(line, &obj); err != nil {
			return nil, unsupported, fmt.Errorf("line %d: not JSON: %w", i+1, err)
		}
		if ts, command := text(obj["ts"]), text(obj["command"]); ts != "" && command != "" {
			r := Record{Timestamp: ts, Command: command, Cwd: first(text(obj["cwd"]), text(obj["workdir"])), SessionID: text(obj["session_id"]), ToolID: text(obj["tool_id"]), Source: first(text(obj["source"]), "normalized")}
			if r.Cwd == "" {
				r.Cwd = projectRoot
			}
			if projectMatch(projectRoot, r.Cwd) {
				direct = append(direct, r)
			}
			continue
		}
		payload := object(obj["payload"])
		item := object(payload["item"])
		if text(obj["type"]) == "event_msg" && text(payload["type"]) == "item_completed" && text(item["type"]) == "CommandExecution" {
			argv := stringsFrom(item["argv"])
			if len(argv) == 0 {
				unsupported++
				continue
			}
			r := Record{Timestamp: first(text(obj["timestamp"]), text(obj["ts"])), Command: commandFromArgv(argv), Cwd: text(item["cwd"]), SessionID: first(text(obj["session_id"]), text(object(obj["session"])["id"])), ToolID: first(text(item["id"]), text(item["execution_id"])), Source: "codex"}
			if projectMatch(projectRoot, r.Cwd) {
				direct = append(direct, r)
			}
			continue
		}
		if text(obj["type"]) == "assistant" {
			msg := object(obj["message"])
			for _, part := range objects(msg["content"]) {
				if text(part["type"]) != "tool_use" || text(part["name"]) != "Bash" {
					continue
				}
				id := text(part["id"])
				r := Record{Timestamp: first(text(obj["timestamp"]), text(obj["ts"])), Command: text(object(part["input"])["command"]), Cwd: first(text(obj["cwd"]), text(msg["cwd"])), SessionID: first(text(obj["sessionId"]), text(obj["session_id"])), ToolID: id, Source: "claude"}
				if id == "" || r.Command == "" || !projectMatch(projectRoot, r.Cwd) {
					unsupported++
					continue
				}
				key := "claude:" + r.SessionID + ":" + id
				candidates[key] = candidate{record: r}
			}
			continue
		}
		if text(obj["type"]) == "user" {
			msg := object(obj["message"])
			for _, part := range objects(msg["content"]) {
				if text(part["type"]) == "tool_result" {
					key := "claude:" + first(text(obj["sessionId"]), text(obj["session_id"])) + ":" + text(part["tool_use_id"])
					if entry, ok := candidates[key]; ok {
						entry.ready = true
						candidates[key] = entry
					}
				}
			}
			continue
		}
		event := text(obj["type"])
		data := object(obj["data"])
		if event == "tool.execution_start" {
			args := object(data["arguments"])
			if !strings.EqualFold(text(data["tool_name"]), "bash") && !strings.EqualFold(text(data["name"]), "bash") {
				unsupported++
				continue
			}
			id := first(text(data["tool_call_id"]), text(data["id"]))
			session := first(text(obj["session_id"]), text(object(obj["session"])["id"]))
			r := Record{Timestamp: first(text(obj["timestamp"]), text(obj["ts"])), Command: text(args["command"]), Cwd: first(text(data["cwd"]), text(data["git_root"]), text(obj["cwd"]), workspace[session], workspace[""]), SessionID: session, ToolID: id, Source: "copilot"}
			if id == "" || r.Command == "" || !projectMatch(projectRoot, r.Cwd) {
				unsupported++
				continue
			}
			candidates["copilot:"+session+":"+id] = candidate{record: r}
			continue
		}
		if event == "tool.execution_complete" || event == "tool.execution_end" {
			id := first(text(data["tool_call_id"]), text(data["id"]))
			session := first(text(obj["session_id"]), text(object(obj["session"])["id"]))
			key := "copilot:" + session + ":" + id
			if entry, ok := candidates[key]; ok {
				entry.ready = true
				candidates[key] = entry
			}
			continue
		}
		unsupported++
	}
	seen := map[string]bool{}
	result := make([]Record, 0, len(direct)+len(candidates))
	add := func(r Record) {
		key := r.Source + ":" + r.SessionID + ":" + r.ToolID
		if r.ToolID != "" && seen[key] {
			return
		}
		if r.ToolID != "" {
			seen[key] = true
		}
		result = append(result, r)
	}
	for _, r := range direct {
		add(r)
	}
	for _, entry := range candidates {
		if entry.ready {
			add(entry.record)
		} else {
			unsupported++
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Timestamp != result[j].Timestamp {
			return result[i].Timestamp < result[j].Timestamp
		}
		if result[i].Source != result[j].Source {
			return result[i].Source < result[j].Source
		}
		return result[i].ToolID < result[j].ToolID
	})
	return result, unsupported, nil
}

// WorkspaceRoots extracts session identifiers and their workspace directory
// from a Copilot workspace.yaml document. It accepts nested maps and lists so
// surrounding schema versions can add envelope fields without changing the
// command parser.
func WorkspaceRoots(data []byte) (map[string]string, error) {
	var value any
	if err := yaml.Unmarshal(data, &value); err != nil {
		return nil, err
	}
	out := map[string]string{}
	var visit func(any)
	visit = func(node any) {
		switch current := node.(type) {
		case map[string]any:
			session := first(text(current["session_id"]), text(current["sessionId"]), text(current["session"]), text(current["id"]))
			cwd := first(text(current["cwd"]), text(current["working_directory"]), text(current["workingDirectory"]), text(current["git_root"]), text(current["gitRoot"]), text(current["root"]))
			if cwd != "" {
				out[session] = cwd
			}
			for _, child := range current {
				visit(child)
			}
		case []any:
			for _, child := range current {
				visit(child)
			}
		}
	}
	visit(value)
	return out, nil
}

func projectMatch(root, cwd string) bool {
	if root == "" || cwd == "" {
		return false
	}
	var err error
	root, err = filepath.Abs(root)
	if err != nil {
		return false
	}
	cwd, err = filepath.Abs(cwd)
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		cwd = resolved
	}
	rel, err := filepath.Rel(root, cwd)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func commandFromArgv(argv []string) string {
	base := strings.ToLower(filepath.Base(argv[0]))
	if (base == "sh" || base == "bash" || base == "zsh" || base == "fish") && len(argv) >= 3 {
		for i := 1; i < len(argv)-1; i++ {
			if argv[i] == "-c" || argv[i] == "-lc" || argv[i] == "-ic" {
				return argv[i+1]
			}
		}
	}
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		quoted[i] = fmt.Sprintf("%q", arg)
	}
	return strings.Join(quoted, " ")
}

func object(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func objects(v any) []map[string]any {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if m, ok := item.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func stringsFrom(v any) []string {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func text(v any) string {
	s, ok := v.(string)
	if !ok {
		return ""
	}
	return s
}

func first(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
