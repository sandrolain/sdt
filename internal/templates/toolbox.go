package templates

import "strings"

// ToolboxRow is one line of the Toolbox table that opens the always-loaded
// block: the operation the agent is about to perform, the verb that owns it,
// and the host tool it replaces.
//
// Command, Subcommands and Flags are the machine-readable half. They bind the
// row to the command tree, so TestToolboxRowsExistInManifest fails when a row
// advertises something the binary cannot do — the table is data, not prose, and
// a verb named in a generated surface must exist.
type ToolboxRow struct {
	// Operation is the work, in the agent's words.
	Operation string
	// Display is the markdown cell: the invocation as the agent should type it.
	Display string
	// Executable is the CLI binary name; empty means the main sdt binary.
	Executable string
	// Command is the top-level command name the row depends on.
	Command string
	// Subcommands are the subcommands the Display names, if any.
	Subcommands []string
	// Path is a nested invocation the Display names whole (`context wiki glossary`),
	// which the sibling set above cannot express: the gate walks it verb by verb.
	Path []string
	// Into is a second verb the row writes into, when the row spans two
	// invocations: the full command path after its executable.
	Into []string
	// IntoExecutable is the executable for Into; empty means sdt.
	IntoExecutable string
	// Flags are the flag names the Display advertises.
	Flags []string
	// Replaces is the markdown cell naming the host tool this makes redundant.
	Replaces string
}

// The command names that appear on more than one row, so the table's data and
// the gate's lookups agree on one spelling.
const (
	toolboxExecutableAgent  = "sdtagent"
	toolboxExecutableUtils  = "sdtx"
	toolboxCmdContext       = "context"
	toolboxCmdRead          = "read"
	toolboxCmdAgent         = "agent"
	toolboxCmdDiff          = "diff"
	toolboxCmdMaterial      = "material"
	toolboxSubEdit          = "edit"
	toolboxSubTask          = "task"
	toolboxSubInspect       = "inspect"
	toolboxReplaceGuesswork = "guesswork"
)

// ToolboxRows is the ordered table. Order is by how often the operation comes
// up in a session, not by command name. A row is added by the phase that ships
// its verb, so the table is never ahead of the binary.
func ToolboxRows() []ToolboxRow {
	return []ToolboxRow{
		{
			Operation: "corpus, by meaning",
			Display:   "`sdt context search <q>`",
			Command:   toolboxCmdContext,
			Subcommands: []string{
				"search",
			},
			Replaces: "`grep`",
		},
		{
			Operation: "term meaning",
			Display:   "`sdt context wiki glossary`",
			Command:   toolboxCmdContext,
			Path: []string{
				"context",
				"wiki",
				"glossary",
			},
			Replaces: "memory",
		},
		{
			Operation: "inventory",
			Display:   "`sdt context map`",
			Command:   toolboxCmdContext,
			Subcommands: []string{
				"map",
			},
			Replaces: toolboxReplaceGuesswork,
		},
		{
			Operation: "worklog",
			Display:   "`sdt context worklog report`",
			Command:   toolboxCmdContext,
			Path:      []string{toolboxCmdContext, "worklog", "report"},
			Replaces:  "manual report",
		},
		{
			Operation: "book search",
			Display:   "`sdt chunk search <artifact> <q>`",
			Command:   "chunk",
			Subcommands: []string{
				"search",
			},
			Replaces: "index",
		},
		{
			Operation: "line read",
			Display:   "`sdt read -p <ref> [--lines a:b] [--numbered] [--count]`",
			Command:   toolboxCmdRead,
			Flags:     []string{"lines", "numbered", "count"},
			Replaces:  "`cat`/`sed -n`/host reader",
		},
		{
			Operation:  "checksum",
			Display:    "`sdtx sha256 <file> --hex`",
			Executable: toolboxExecutableUtils,
			Command:    "sha256",
			Replaces:   "`shasum`",
		},
		{
			Operation: "listing",
			Display:   "`sdt ls --stat`",
			Command:   "ls",
			Flags:     []string{"stat"},
			Replaces:  "`ls -la`",
		},
		{
			Operation:   "ingestion queue",
			Display:     "`sdt context ingest list`",
			Command:     toolboxCmdContext,
			Subcommands: []string{"ingest"},
			Replaces:    "`ls` of context/ingestion",
		},
		{
			Operation:  "agent contracts",
			Display:    "`sdtagent contracts list`",
			Executable: toolboxExecutableAgent,
			Command:    "contracts",
			Path:       []string{"contracts", "list"},
			Replaces:   toolboxReplaceGuesswork,
		},
		{
			Operation: "paths by glob",
			Display:   "`sdt find <glob>`",
			Command:   "find",
			Replaces:  "`find`",
		},
		{
			Operation: "tree search, one file",
			Display:   "`sdt grep <p> [--path <f>]`",
			Command:   "grep",
			Flags:     []string{"path"},
			Replaces:  "`grep -r`/`grep -n`",
		},
		{
			Operation:      "JSON, API",
			Display:        "`sdtx http` into `sdtx q get - <path>`",
			Executable:     toolboxExecutableUtils,
			Command:        "http",
			Into:           []string{"q", "get"},
			IntoExecutable: toolboxExecutableUtils,
			Replaces:       "`curl`/`jq`",
		},
		{
			Operation: "two files",
			Display:   "`sdt diff <a> <b>`",
			Command:   toolboxCmdDiff,
			Replaces:  "`diff`",
		},
		{
			Operation: "append, table row, fence",
			Display:   "`sdt context edit --append/--row/--fence`",
			Command:   toolboxCmdContext,
			Subcommands: []string{
				toolboxSubEdit,
			},
			Flags:    []string{"append", "row", "fence"},
			Replaces: "`cat >>`/`python3`",
		},
		{
			Operation: "literal, pattern, batch or block",
			Display:   "`sdt edit --old/--new [--regex] [--lines a:b] [--from-marker/--to-marker]`",
			Command:   "edit",
			Flags:     []string{"old", "new", "regex", "lines", "from-marker", "to-marker"},
			Replaces:  "`python3`/`sed -i`",
		},
		{
			Operation: "document state",
			Display:   "`sdt context check/status/close`",
			Command:   toolboxCmdContext,
			Subcommands: []string{
				"check",
				"status",
				"close",
			},
			Replaces: "none",
		},
		{
			Operation:   "context storage migration",
			Display:     "`sdt context migrate-dirs [--apply]`",
			Command:     toolboxCmdContext,
			Subcommands: []string{"migrate-dirs"},
			Flags:       []string{"apply"},
			Replaces:    "manual directory moves",
		},
		{
			Operation: "freeze a plan revision for agent import",
			Display:   "`sdt context plan export <plan>`",
			Command:   toolboxCmdContext,
			Path:      []string{toolboxCmdContext, "plan", "export"},
			Replaces:  "manual task-set transcription",
		},
		{
			Operation: "what SDT actually did",
			Display:   "`sdt gain`",
			Command:   "gain",
			Replaces:  toolboxReplaceGuesswork,
		},
		{
			Operation:  "track delegated work",
			Display:    "`sdtagent task start --role <role> --brief <goal> --plan <ref> --phase <phase>`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxSubTask,
			Path:       []string{toolboxSubTask, "start"},
			Flags:      []string{"role", "brief", "plan", "phase"},
			Replaces:   "manual agent handoffs and status polling",
		},
		{
			Operation:  "resume delegated work",
			Display:    "`sdtagent task list`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxSubTask,
			Path:       []string{toolboxSubTask, "list"},
			Replaces:   "manual task-state reconstruction",
		},
		{
			Operation:  "delegated worktree review",
			Display:    "`sdtagent task inspect <id>`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxSubTask,
			Path:       []string{toolboxSubTask, toolboxSubInspect},
			Replaces:   "Git status/diff",
		},
		{
			Operation: "repository Git workflows",
			Display:   "`sdt repo`",
			Command:   "repo",
			Subcommands: []string{
				"capture", toolboxSubInspect, "restore", "status", toolboxCmdDiff, "history", "stash",
			},
			Replaces: "ad hoc Git",
		},
		{
			Operation:  "coordinate delegated work",
			Display:    "`sdtagent task message send|list <task-id>`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxSubTask,
			Path:       []string{toolboxSubTask, "message"},
			Replaces:   "untracked agent handoffs",
		},
		{
			Operation:  "apply accepted delegated changes",
			Display:    "`sdtagent task apply preview|execute <task-id>`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxSubTask,
			Path:       []string{toolboxSubTask, "apply"},
			Replaces:   "manual worktree patch transfer",
		},
		{
			Operation:  "parallel commands",
			Display:    "`sdtx parallel --cmd '<json argv>'`",
			Executable: toolboxExecutableUtils,
			Command:    "parallel",
			Flags:      []string{"cmd"},
			Replaces:   "shell job control",
		},
		{
			Operation:   "TLS certificate inspection and expiry",
			Display:     "`sdtx cert inspect|expiry --host <host> | --file <pem>`",
			Executable:  toolboxExecutableUtils,
			Command:     "cert",
			Subcommands: []string{"inspect", "expiry"},
			Flags:       []string{"host", "file"},
			Replaces:    "manual TLS certificate inspection",
		},
		{
			Operation:  "DNS lookup",
			Display:    "`sdtx dns --host <host> [--type A|AAAA|MX|TXT|CNAME|NS|PTR]`",
			Executable: toolboxExecutableUtils,
			Command:    "dns",
			Flags:      []string{"host", "type"},
			Replaces:   "separate DNS lookup tools",
		},
		{
			Operation:  "TCP port availability",
			Display:    "`sdtx port --host <host> --port <port> [--timeout 5s]`",
			Executable: toolboxExecutableUtils,
			Command:    "port",
			Flags:      []string{"host", "port", "timeout"},
			Replaces:   "manual TCP connection checks",
		},
		{
			Operation:  "colour contrast",
			Display:    "`sdtx color contrast <fg> <bg>`",
			Executable: toolboxExecutableUtils,
			Command:    "color",
			Subcommands: []string{
				"contrast",
			},
			Replaces: "a calculator",
		},
		{
			Operation:  "image size and pixel diff",
			Display:    "`sdtx image inspect|diff`",
			Executable: toolboxExecutableUtils,
			Command:    "image",
			Subcommands: []string{
				"inspect",
				"diff",
			},
			Replaces: "`magick`/`sharp`",
		},
		{
			Operation: "manage recipient profiles",
			Display:   "`sdt material profile create|check <id> <revision>`",
			Command:   toolboxCmdMaterial,
			Path:      []string{toolboxCmdMaterial, "profile"},
			Replaces:  "manual YAML",
		},
		{
			Operation: "export a syllabus ZIP",
			Display:   "`sdt material package export <syllabus-id>`",
			Command:   toolboxCmdMaterial,
			Path:      []string{toolboxCmdMaterial, "package"},
			Replaces:  "manual ZIP",
		},
		{
			Operation: "material/asset privacy",
			Display:   "`sdt material privacy set|asset`",
			Command:   toolboxCmdMaterial,
			Path:      []string{toolboxCmdMaterial, "privacy"},
			Replaces:  "manual edits",
		},
		{
			Operation: "manage source-linked briefs",
			Display:   "`sdt material brief create|check|bind <material-id> <revision>`",
			Command:   toolboxCmdMaterial,
			Path:      []string{toolboxCmdMaterial, "brief"},
			Replaces:  "manual YAML",
		},
	}
}

// ToolboxMarkdown renders the rows as the `### Toolbox` section that opens the
// always-loaded block. The rendering is deterministic: no map iteration, no
// timestamps, so the golden guard stays meaningful.
func ToolboxMarkdown() string {
	var b strings.Builder
	b.WriteString("### Toolbox — what goes through `sdt`\n\n")
	b.WriteString("Pick by the operation; if the verb cannot, use the host tool and say so.\n\n")
	b.WriteString("| Need | Verb | Instead of |\n")
	b.WriteString("|---|---|---|\n")
	for _, row := range ToolboxRows() {
		b.WriteString("| ")
		b.WriteString(row.Operation)
		b.WriteString(" | ")
		b.WriteString(row.Display)
		b.WriteString(" | ")
		b.WriteString(row.Replaces)
		b.WriteString(" |\n")
	}
	return b.String()
}
