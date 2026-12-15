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
	// Related are additional top-level commands listed in the same compact row.
	Related []string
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
	toolboxCmdContracts     = "contracts"
	toolboxCmdDiff          = "diff"
	toolboxCmdMaterial      = "material"
	toolboxSubEdit          = "edit"
	toolboxSubTask          = "task"
	toolboxSubInspect       = "inspect"
	toolboxSubSearch        = "search"
	toolboxFlagLines        = "lines"
	toolboxFlagHost         = "host"
	toolboxReplaceHostTools = "host scripts"
	toolboxReplaceGuesswork = "guesswork"
)

// ToolboxRows is the ordered table. Order is by how often the operation comes
// up in a session, not by command name. A row is added by the phase that ships
// its verb, so the table is never ahead of the binary.
func ToolboxRows() []ToolboxRow {
	return []ToolboxRow{
		{
			Operation: "corpus",
			Display:   "`sdt context search <q>`",
			Command:   toolboxCmdContext,
			Subcommands: []string{
				toolboxSubSearch,
			},
			Replaces: "`grep`",
		},
		{
			Operation: "glossary",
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
			Replaces:  "report",
		},
		{
			Operation: "books",
			Display:   "`sdt chunk search <artifact> <q>`",
			Command:   "chunk",
			Subcommands: []string{
				toolboxSubSearch,
			},
			Replaces: "index",
		},
		{
			Operation: "read",
			Display:   "`sdt read -p <ref> [--lines a:b] [--numbered] [--count]`",
			Command:   toolboxCmdRead,
			Flags:     []string{toolboxFlagLines, "numbered", "count"},
			Replaces:  "host reader",
		},
		{
			Operation:  "filesystem",
			Display:    "`sdtx read|write|edit|find|grep|ls`",
			Executable: toolboxExecutableUtils,
			Command:    toolboxCmdRead,
			Related:    []string{"write", "edit", "find", "grep", "ls"},
			Replaces:   "host file tools",
		},
		{
			Operation:  "census",
			Display:    "`sdtx census --file <transcript.jsonl>`",
			Executable: toolboxExecutableUtils,
			Command:    "census",
			Flags:      []string{"file"},
			Replaces:   "manual transcript counting",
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
			Operation:   "ingestion",
			Display:     "`sdt context ingest list`",
			Command:     toolboxCmdContext,
			Subcommands: []string{"ingest"},
			Replaces:    "directory listing",
		},
		{
			Operation:  toolboxCmdContracts,
			Display:    "`sdtagent contracts list`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxCmdContracts,
			Path:       []string{toolboxCmdContracts, "list"},
			Replaces:   toolboxReplaceGuesswork,
		},
		{
			Operation: "glob paths",
			Display:   "`sdt find <glob>`",
			Command:   "find",
			Replaces:  "`find`",
		},
		{
			Operation: "file search",
			Display:   "`sdt grep <p> [--path <f>]`",
			Command:   "grep",
			Flags:     []string{"path"},
			Replaces:  "recursive grep",
		},
		{
			Operation:      "JSON",
			Display:        "`sdtx http` into `sdtx q get - <path>`",
			Executable:     toolboxExecutableUtils,
			Command:        "http",
			Into:           []string{"q", "get"},
			IntoExecutable: toolboxExecutableUtils,
			Replaces:       "HTTP/JSON tools",
		},
		{
			Operation:  "diff",
			Display:    "`sdtx diff <a> <b>`",
			Executable: toolboxExecutableUtils,
			Command:    toolboxCmdDiff,
			Replaces:   "`diff`",
		},
		{
			Operation: "append/row/fence",
			Display:   "`sdt context edit --append/--row/--fence`",
			Command:   toolboxCmdContext,
			Subcommands: []string{
				toolboxSubEdit,
			},
			Flags:    []string{"append", "row", "fence"},
			Replaces: "scripts",
		},
		{
			Operation: "guarded edits",
			Display:   "`sdt edit --old/--new [--regex] [--lines a:b] [--from-marker/--to-marker]`",
			Command:   "edit",
			Flags:     []string{"old", "new", "regex", "lines", "from-marker", "to-marker"},
			Replaces:  "scripts",
		},
		{
			Operation: "state",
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
			Operation:   "migration",
			Display:     "`sdt context migrate-dirs [--apply]`",
			Command:     toolboxCmdContext,
			Subcommands: []string{"migrate-dirs"},
			Flags:       []string{"apply"},
			Replaces:    "directory moves",
		},
		{
			Operation: "plan freeze",
			Display:   "`sdt context plan export <plan>`",
			Command:   toolboxCmdContext,
			Path:      []string{toolboxCmdContext, "plan", "export"},
			Replaces:  "task transcription",
		},
		{
			Operation: "SDT usage",
			Display:   "`sdt gain`",
			Command:   "gain",
			Replaces:  toolboxReplaceGuesswork,
		},
		{
			Operation:  "task tracking",
			Display:    "`sdtagent task start --role <role> --brief <goal> --plan <ref> --phase <phase>`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxSubTask,
			Path:       []string{toolboxSubTask, "start"},
			Flags:      []string{"role", "brief", "plan", "phase"},
			Replaces:   "handoff tracking",
		},
		{
			Operation:  "resume",
			Display:    "`sdtagent task list`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxSubTask,
			Path:       []string{toolboxSubTask, "list"},
			Replaces:   "task-state records",
		},
		{
			Operation:  "review",
			Display:    "`sdtagent task inspect <id>`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxSubTask,
			Path:       []string{toolboxSubTask, toolboxSubInspect},
			Replaces:   "Git status",
		},
		{
			Operation: "Git workflows",
			Display:   "`sdt repo`",
			Command:   "repo",
			Subcommands: []string{
				"capture", toolboxSubInspect, "restore", "status", toolboxCmdDiff, "history", "stash",
			},
			Replaces: "ad hoc Git",
		},
		{
			Operation:  "messages",
			Display:    "`sdtagent task message send|list <task-id>`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxSubTask,
			Path:       []string{toolboxSubTask, "message"},
			Replaces:   "manual messaging",
		},
		{
			Operation:  "apply tasks",
			Display:    "`sdtagent task apply preview|execute <task-id>`",
			Executable: toolboxExecutableAgent,
			Command:    toolboxSubTask,
			Path:       []string{toolboxSubTask, "apply"},
			Replaces:   "patch transfer",
		},
		{
			Operation:  "parallel",
			Display:    "`sdtx parallel --cmd '<json argv>'`",
			Executable: toolboxExecutableUtils,
			Command:    "parallel",
			Flags:      []string{"cmd"},
			Replaces:   "shell job control",
		},
		{
			Operation:   "TLS",
			Display:     "`sdtx cert inspect|expiry --host <host> | --file <pem>`",
			Executable:  toolboxExecutableUtils,
			Command:     "cert",
			Subcommands: []string{"inspect", "expiry"},
			Flags:       []string{toolboxFlagHost, "file"},
			Replaces:    "manual inspection",
		},
		{
			Operation:  "DNS",
			Display:    "`sdtx dns --host <host> [--type A|AAAA|MX|TXT|CNAME|NS|PTR]`",
			Executable: toolboxExecutableUtils,
			Command:    "dns",
			Flags:      []string{toolboxFlagHost, "type"},
			Replaces:   "lookup tools",
		},
		{
			Operation:  "ports",
			Display:    "`sdtx port --host <host> --port <port> [--timeout 5s]`",
			Executable: toolboxExecutableUtils,
			Command:    "port",
			Flags:      []string{toolboxFlagHost, "port", "timeout"},
			Replaces:   "connection checks",
		},
		{
			Operation:  "utilities",
			Display:    "`sdtx b32|b64|b64url|bytes|hex|conv|extract|json|html|regexp|gzip|gunzip`",
			Executable: toolboxExecutableUtils,
			Command:    "b32",
			Related:    []string{"b64", "b64url", "bytes", "hex", "conv", "extract", "json", "html", "regexp", "gzip", "gunzip"},
			Replaces:   toolboxReplaceHostTools,
		},
		{
			Operation:  "credentials",
			Display:    "`sdtx bcrypt|hmac|jwt|keypair|password|sign|verify|totp`",
			Executable: toolboxExecutableUtils,
			Command:    "bcrypt",
			Related:    []string{"hmac", "jwt", "keypair", "password", "sign", "verify", "totp"},
			Replaces:   toolboxReplaceHostTools,
		},
		{
			Operation:  "utility commands",
			Display:    "`sdtx qrcode|vman|template|tokens|truncate|env`",
			Executable: toolboxExecutableUtils,
			Command:    "qrcode",
			Related:    []string{"vman", "template", "tokens", "truncate", "env"},
			Replaces:   toolboxReplaceHostTools,
		},
		{
			Operation:  "contrast",
			Display:    "`sdtx color contrast <fg> <bg>`",
			Executable: toolboxExecutableUtils,
			Command:    "color",
			Subcommands: []string{
				"contrast",
			},
			Replaces: "a calculator",
		},
		{
			Operation:  "images",
			Display:    "`sdtx image inspect|diff`",
			Executable: toolboxExecutableUtils,
			Command:    "image",
			Subcommands: []string{
				"inspect",
				"diff",
			},
			Replaces: "image tools",
		},
		{
			Operation: "profiles",
			Display:   "`sdt material profile create|check <id> <revision>`",
			Command:   toolboxCmdMaterial,
			Path:      []string{toolboxCmdMaterial, "profile"},
			Replaces:  "YAML edits",
		},
		{
			Operation: "syllabus",
			Display:   "`sdt material package export <syllabus-id>`",
			Command:   toolboxCmdMaterial,
			Path:      []string{toolboxCmdMaterial, "package"},
			Replaces:  "ZIP tools",
		},
		{
			Operation: "privacy",
			Display:   "`sdt material privacy set|asset`",
			Command:   toolboxCmdMaterial,
			Path:      []string{toolboxCmdMaterial, "privacy"},
			Replaces:  "edits",
		},
		{
			Operation: "briefs",
			Display:   "`sdt material brief create|check|bind <material-id> <revision>`",
			Command:   toolboxCmdMaterial,
			Path:      []string{toolboxCmdMaterial, "brief"},
			Replaces:  "YAML edits",
		},
	}
}

// ToolboxMarkdown renders the rows as the `### Toolbox` section that opens the
// always-loaded block. The rendering is deterministic: no map iteration, no
// timestamps, so the golden guard stays meaningful.
func ToolboxMarkdown() string {
	var b strings.Builder
	b.WriteString("### Toolbox — what goes through `sdt`\n\n")
	b.WriteString("Choose the verb; if unavailable, name the host tool.\n\n")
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
