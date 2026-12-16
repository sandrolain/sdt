package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestAgentInitPreservesExistingGitIgnore(t *testing.T) {
	for _, initial := range []struct {
		name string
		data string
	}{
		{"managed", "user-rule/\n" + gitIgnoreBlockStart + "\n# sdt:scope=context\n/context/\n" + gitIgnoreBlockEnd + "\n"},
		{"unmanaged", "private/\ncustom-rule/"},
	} {
		for _, rerun := range []struct {
			name string
			args []string
			tty  bool
		}{
			{"noninteractive", nil, false},
			{"force", []string{"--force"}, false},
			{"yes", []string{"--yes"}, false},
			{"force-yes", []string{"--force", "--yes"}, false},
			{"prompt-eof", []string{"--force"}, true},
		} {
			t.Run(initial.name+"/"+rerun.name, func(t *testing.T) {
				dir := runInTempDir(t)
				writeTestFile(t, ".gitignore", initial.data)
				run := func() {
					args := append([]string{"--project", "p", "--group", "g"}, rerun.args...)
					executeWithoutProject(t, agentInitCmd, nil, args...)
				}
				if rerun.tty {
					withTTYPrompt(t, func(_ *cobra.Command) { run() })
				} else {
					run()
				}
				got, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
				if err != nil {
					t.Fatal(err)
				}
				if string(got) != initial.data {
					t.Fatalf(".gitignore changed: got %q, want %q", got, initial.data)
				}
			})
		}
	}
}

func TestAgentInitGitIgnoreExplicitScopeAndDefault(t *testing.T) {
	dir := runInTempDir(t)
	readIgnore := func() string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, ".gitignore"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	executeWithoutProject(t, agentInitCmd, nil, "--project", "p", "--group", "g", "--yes")
	if got := readIgnore(); !strings.Contains(got, "# sdt:scope=work") {
		t.Fatalf("first run did not use work scope: %q", got)
	}
	for _, scope := range []string{gitIgnoreModeContext, gitIgnoreModeWork} {
		executeWithoutProject(t, agentInitCmd, nil, "--project", "p", "--group", "g", "--yes", "--gitignore", scope)
		if got := readIgnore(); !strings.Contains(got, "# sdt:scope="+scope) {
			t.Fatalf("explicit scope %q was not applied: %q", scope, got)
		}
	}
}
