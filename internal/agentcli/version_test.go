//go:build unix

package agentcli

import (
	"bytes"
	"strings"
	"testing"
)

func TestVersionCommandReportsBuildMetadata(t *testing.T) {
	previous := versionInfo{Version: buildVersion, Commit: buildCommit, Date: buildDate}
	SetVersion("1.2.3", "abc123", "2026-12-09")
	t.Cleanup(func() { SetVersion(previous.Version, previous.Commit, previous.Date) })

	for _, test := range []struct {
		name string
		args []string
		want []string
	}{
		{name: "text", args: []string{"version"}, want: []string{"1.2.3", "abc123", "2026-12-09"}},
		{name: "json", args: []string{"--format", "json", "version"}, want: []string{`"version":"1.2.3"`, `"commit":"abc123"`, `"date":"2026-12-09"`}},
		{name: "short", args: []string{"version", "--short"}, want: []string{"1.2.3"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := NewRootCmd()
			root.PersistentPreRunE = nil
			root.SetArgs(test.args)
			var output bytes.Buffer
			root.SetOut(&output)
			if err := root.Execute(); err != nil {
				t.Fatalf("execute version: %v", err)
			}
			for _, want := range test.want {
				if !strings.Contains(output.String(), want) {
					t.Errorf("version output %q does not contain %q", output.String(), want)
				}
			}
		})
	}
}
