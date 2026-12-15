package cmd

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/agentcli"
	"github.com/sandrolain/sdt/internal/templates"
	"github.com/sandrolain/sdt/internal/toolbox"
	"github.com/spf13/cobra"
)

func findTopCommandIn(root *cobra.Command, name string) *cobra.Command {
	for _, c := range root.Commands() {
		if c.Name() == name {
			return c
		}
	}
	return nil
}

func TestTransferredUtilitiesHaveOneExecutableOwner(t *testing.T) {
	sdtxRoot := toolbox.NewRootCmd()
	for _, command := range []struct {
		name    string
		aliases []string
	}{
		{name: "parallel"},
		{name: "http", aliases: []string{"request", "req"}},
		{name: "ipinfo", aliases: []string{"ip"}},
		{name: "cert"},
		{name: "dns"},
		{name: "port"},
		{name: "b32"},
		{name: "b64"},
		{name: "b64url"},
		{name: "bytes"},
		{name: "hex"},
		{name: "html"},
		{name: "conv"},
		{name: "extract"},
		{name: "json"},
		{name: "regexp", aliases: []string{"re"}},
		{name: "gzip", aliases: []string{"gz"}},
		{name: "gunzip", aliases: []string{"guz"}},
		{name: "bcrypt"},
		{name: "hmac"},
		{name: "jwt"},
		{name: "keypair", aliases: []string{"kp"}},
		{name: "password", aliases: []string{"pwd"}},
		{name: "sign"},
		{name: "verify"},
		{name: "totp"},
		{name: "qrcode", aliases: []string{"qr"}},
		{name: "vman", aliases: []string{"v"}},
		{name: "template"},
		{name: "tokens"},
		{name: "truncate"},
		{name: "env"},
		{name: "diff"},
	} {
		if findTopCommandIn(rootCmd, command.name) != nil {
			t.Errorf("sdt still registers %q", command.name)
		}
		moved := findTopCommandIn(sdtxRoot, command.name)
		if moved == nil {
			t.Errorf("sdtx does not register %q", command.name)
			continue
		}
		if !slices.Equal(moved.Aliases, command.aliases) {
			t.Errorf("sdtx %s aliases = %v, want %v", command.name, moved.Aliases, command.aliases)
		}
	}
}

// findManifestCommand walks a CommandManifest tree by name path.
func findManifestCommand(m CommandManifest, path ...string) *CommandManifest {
	cur := &m
	for _, name := range path {
		var next *CommandManifest
		for i := range cur.Subcommands {
			if cur.Subcommands[i].Name == name {
				next = &cur.Subcommands[i]
				break
			}
		}
		if next == nil {
			return nil
		}
		cur = next
	}
	return cur
}

// commandHasFlag reports whether name is declared on c or anywhere in its
// subtree: a row may name `context edit --append`, where the flag lives one
// level below the command the row points at.
func commandHasFlag(c *cobra.Command, name string) bool {
	if c.LocalFlags().Lookup(name) != nil {
		return true
	}
	for _, sub := range c.Commands() {
		if commandHasFlag(sub, name) {
			return true
		}
	}
	return false
}

// manifestHasFlag is commandHasFlag over a manifest entry.
func manifestHasFlag(m *CommandManifest, name string) bool {
	for _, f := range m.Flags {
		if f.Name == name {
			return true
		}
	}
	for i := range m.Subcommands {
		if manifestHasFlag(&m.Subcommands[i], name) {
			return true
		}
	}
	return false
}

var toolboxFlagRe = regexp.MustCompile(`--([a-z0-9-]+)`)

// checkToolboxPath verifies a nested invocation a row names whole, e.g.
// `sdt context wiki glossary`: the sibling set cannot express it, and an unverified
// path would be the one advertisement the gate does not cover.
func checkToolboxPath(t *testing.T, manifest CommandManifest, row templates.ToolboxRow) {
	t.Helper()
	if len(row.Path) == 0 {
		return
	}
	joined := strings.Join(row.Path, " ")
	if findManifestCommand(manifest, row.Path...) == nil {
		t.Errorf("toolbox row %q: `%s %s` is not in command manifest", row.Operation, toolboxExecutable(row), joined)
	}
	current := findTopCommandIn(toolboxRoot(row), row.Path[0])
	for i, sub := range row.Path[1:] {
		if current == nil {
			break
		}
		var next *cobra.Command
		for _, c := range current.Commands() {
			if c.Name() == sub {
				next = c
				break
			}
		}
		if next == nil {
			t.Errorf("toolbox row %q: `%s %s` has no subcommand %q", row.Operation, toolboxExecutable(row), strings.Join(row.Path[:i+1], " "), sub)
			break
		}
		current = next
	}
	if !strings.Contains(row.Display, toolboxExecutable(row)+" "+joined) {
		t.Errorf("toolbox row %q: display %q does not invoke `%s %s`", row.Operation, row.Display, toolboxExecutable(row), joined)
	}
}

func toolboxRoot(row templates.ToolboxRow) *cobra.Command {
	if row.Executable != "" {
		switch row.Executable {
		case "sdtagent":
			return agentcli.NewRootCmd()
		case "sdtx":
			return toolbox.NewRootCmd()
		}
	}
	return rootCmd
}

func toolboxExecutable(row templates.ToolboxRow) string {
	if row.Executable != "" {
		return row.Executable
	}
	if row.Executable == "" {
		return "sdt"
	}
	return row.Executable
}

// TestToolboxRowsExistInManifest is the gate behind the generated Toolbox
// table: the analysis measured that a rule naming a verb the binary cannot
// perform is dropped wholesale, so a row must be checkable against the binary
// rather than trusted. The row's Command, Subcommands and Flags are the claim;
// the cobra tree and the manifest are the evidence.
func TestToolboxRowsExistInManifest(t *testing.T) {
	rows := templates.ToolboxRows()
	if len(rows) < 8 {
		t.Fatalf("toolbox has %d rows; the shipped surface is at least 8", len(rows))
	}

	for _, row := range rows {
		root := toolboxRoot(row)
		manifest := buildCommandManifest(root)
		// The manifest is what an agent discovers the CLI through: a verb
		// missing there is invisible even if it runs.
		m := findManifestCommand(manifest, row.Command)
		if m == nil {
			t.Errorf("toolbox row %q: %q is not in %s manifest", row.Operation, row.Command, toolboxExecutable(row))
			continue
		}

		// The cobra tree is what actually parses the invocation.
		cmd := findTopCommandIn(root, row.Command)
		if cmd == nil {
			t.Errorf("toolbox row %q: %q is not a command", row.Operation, row.Command)
			continue
		}
		for _, sub := range row.Subcommands {
			found := false
			for _, c := range cmd.Commands() {
				if c.Name() == sub {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("toolbox row %q: %q has no subcommand %q", row.Operation, row.Command, sub)
			}
			if findManifestCommand(manifest, row.Command, sub) == nil {
				t.Errorf("toolbox row %q: %q %s is not in sdt manifest", row.Operation, row.Command, sub)
			}
		}

		checkToolboxPath(t, manifest, row)

		if !strings.Contains(row.Display, toolboxExecutable(row)+" "+row.Command) {
			t.Errorf("toolbox row %q: display %q does not invoke %s %q", row.Operation, row.Display, toolboxExecutable(row), row.Command)
		}
		checkToolboxRelatedCommands(t, row, root, manifest)

		for _, name := range row.Flags {
			if !commandHasFlag(cmd, name) {
				t.Errorf("toolbox row %q: %q has no flag --%s", row.Operation, row.Command, name)
			}
			if !strings.Contains(row.Display, "--"+name) {
				t.Errorf("toolbox row %q: flag --%s is declared but absent from the display", row.Operation, name)
			}
			if !manifestHasFlag(m, name) {
				t.Errorf("toolbox row %q: flag --%s is missing from sdt manifest", row.Operation, name)
			}
		}

		// A row that spans two verbs gates both: Into is the full path of the
		// second invocation the display names.
		if len(row.Into) > 0 {
			into := strings.Join(row.Into, " ")
			intoExecutable := row.IntoExecutable
			if intoExecutable == "" {
				intoExecutable = "sdt"
			}
			intoRoot := root
			if row.IntoExecutable != "" {
				intoRoot = toolboxRoot(templates.ToolboxRow{Executable: row.IntoExecutable})
			}
			intoManifest := buildCommandManifest(intoRoot)
			if findManifestCommand(intoManifest, row.Into...) == nil {
				t.Errorf("toolbox row %q: `%s %s` is not in %s manifest", row.Operation, intoExecutable, into, intoExecutable)
			}
			intoCmd := findTopCommandIn(intoRoot, row.Into[0])
			if intoCmd == nil {
				t.Errorf("toolbox row %q: %q is not a command in %s", row.Operation, row.Into[0], intoExecutable)
			} else {
				for _, sub := range row.Into[1:] {
					found := false
					for _, c := range intoCmd.Commands() {
						if c.Name() == sub {
							found = true
							break
						}
					}
					if !found {
						t.Errorf("toolbox row %q: %q has no subcommand %q", row.Operation, row.Into[0], sub)
					}
				}
			}
			if !strings.Contains(row.Display, intoExecutable+" "+into) {
				t.Errorf("toolbox row %q: display %q does not invoke `%s %s`", row.Operation, row.Display, intoExecutable, into)
			}
		}

		// Every flag the display advertises must be declared, or the row
		// teaches a flag that does not exist.
		for _, match := range toolboxFlagRe.FindAllStringSubmatch(row.Display, -1) {
			if !commandHasFlag(cmd, match[1]) {
				t.Errorf("toolbox row %q: display advertises --%s, which %q does not declare", row.Operation, match[1], row.Command)
			}
		}
	}
}

func checkToolboxRelatedCommands(t *testing.T, row templates.ToolboxRow, root *cobra.Command, manifest CommandManifest) {
	t.Helper()
	for _, related := range row.Related {
		if findManifestCommand(manifest, related) == nil || findTopCommandIn(root, related) == nil {
			t.Errorf("toolbox row %q: related command %q is not in %s", row.Operation, related, toolboxExecutable(row))
		}
		if !strings.Contains(row.Display, related) {
			t.Errorf("toolbox row %q: related command %q is absent from display", row.Operation, related)
		}
	}
}

func TestUtilityCommandsAreOwnedOnlyBySDTX(t *testing.T) {
	for _, name := range []string{"sha1", "sha256", "sha384", "sha512", "md5", "q", "time", "color", "url", "uid", "string", "image"} {
		if findTopCommandIn(rootCmd, name) != nil {
			t.Errorf("sdt still registers moved utility %q", name)
		}
		if findTopCommandIn(toolbox.NewRootCmd(), name) == nil {
			t.Errorf("sdtx does not register moved utility %q", name)
		}
	}
	if got := findTopCommandIn(toolbox.NewRootCmd(), "time").Aliases; !slices.Contains(got, "tm") {
		t.Errorf("sdtx time aliases = %v, want tm", got)
	}
	url := findTopCommandIn(toolbox.NewRootCmd(), "url")
	if got := findSubcommand(url, "encode").Aliases; !slices.Contains(got, "enc") {
		t.Errorf("sdtx url encode aliases = %v, want enc", got)
	}
	if got := findSubcommand(url, "formencode").Aliases; !slices.Contains(got, "formenc") {
		t.Errorf("sdtx url formencode aliases = %v, want formenc", got)
	}
	if got := findSubcommand(url, "decode").Aliases; !slices.Contains(got, "dec") {
		t.Errorf("sdtx url decode aliases = %v, want dec", got)
	}
	timeHTTP := findSubcommand(findTopCommandIn(toolbox.NewRootCmd(), "time"), "http")
	for _, alias := range []string{"gmt", "utc", "header"} {
		if !slices.Contains(timeHTTP.Aliases, alias) {
			t.Errorf("sdtx time http aliases = %v, want %s", timeHTTP.Aliases, alias)
		}
	}
	if got := findTopCommandIn(toolbox.NewRootCmd(), "time").PersistentFlags().Lookup("time").Shorthand; got != "t" {
		t.Errorf("sdtx time --time shorthand = %q, want t", got)
	}
	if got := findTopCommandIn(toolbox.NewRootCmd(), "time").PersistentFlags().Lookup("millis").Shorthand; got != "m" {
		t.Errorf("sdtx time --millis shorthand = %q, want m", got)
	}
	if got := findTopCommandIn(toolbox.NewRootCmd(), "time").PersistentFlags().Lookup("diff").Shorthand; got != "d" {
		t.Errorf("sdtx time --diff shorthand = %q, want d", got)
	}
	uid := findTopCommandIn(toolbox.NewRootCmd(), "uid")
	if got := findSubcommand(uid, "ks").Aliases; !slices.Contains(got, "ksuid") || !slices.Contains(got, "sortable") {
		t.Errorf("sdtx uid ks aliases = %v, want ksuid and sortable", got)
	}
	stringCmd := findTopCommandIn(toolbox.NewRootCmd(), "string")
	stringFlags := stringCmd.PersistentFlags()
	for name, shorthand := range map[string]string{"start": "s", "end": "e"} {
		if got := stringFlags.Lookup(name).Shorthand; got != shorthand {
			t.Errorf("sdtx string --%s shorthand = %q, want %s", name, got, shorthand)
		}
	}
	if got := findSubcommand(stringCmd, "replacespace").PersistentFlags().Lookup("replace").Shorthand; got != "r" {
		t.Errorf("sdtx string replacespace --replace shorthand = %q, want r", got)
	}
}

// TestToolboxSkillTableMatchesRows keeps the sdt-toolbox skill's copy of the
// table in step with the generated one: the skill is a second surface for the
// same rows, so a row added or reworded in toolbox.go must reach it too.
func TestToolboxSkillTableMatchesRows(t *testing.T) {
	body := templates.Must("skills/sdt-toolbox/SKILL.md.tmpl", nil, nil)
	md := templates.ToolboxMarkdown()
	i := strings.Index(md, "| Need |")
	if i < 0 {
		t.Fatal("toolbox markdown has no table header")
	}
	table := strings.TrimRight(md[i:], "\n")
	if !strings.Contains(body, table) {
		t.Error("sdt-toolbox skill table drifted from ToolboxRows")
	}
}

// TestToolboxMarkdownRendersEveryRow keeps the renderer honest: a row that is
// data but never printed is a silent omission.
func TestToolboxMarkdownRendersEveryRow(t *testing.T) {
	md := templates.ToolboxMarkdown()
	if !strings.HasPrefix(md, "### Toolbox") {
		t.Fatalf("toolbox markdown does not open with its heading:\n%s", md)
	}
	for _, row := range templates.ToolboxRows() {
		if !strings.Contains(md, row.Display) {
			t.Errorf("row %q (%s) missing from the rendered table", row.Operation, row.Display)
		}
		if !strings.Contains(md, row.Replaces) {
			t.Errorf("row %q (%s) missing its host equivalent", row.Operation, row.Replaces)
		}
	}
	if got, want := strings.Count(md, "\n| "), len(templates.ToolboxRows())+1; got != want {
		// +1 for the header row; the separator starts with "|-" and is not counted.
		t.Errorf("toolbox table has %d table lines, want %d", got, want)
	}
}
