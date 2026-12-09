//go:build unix

package agentcli

import (
	"fmt"

	"github.com/spf13/cobra"
)

var (
	buildVersion = "dev"
	buildCommit  = "none"
	buildDate    = "unknown"
)

type versionInfo struct {
	Version string `json:"version" yaml:"version"`
	Commit  string `json:"commit" yaml:"commit"`
	Date    string `json:"date" yaml:"date"`
}

// SetVersion installs the metadata compiled into the standalone executable.
func SetVersion(version, commit, date string) {
	buildVersion, buildCommit, buildDate = version, commit, date
}

func NewVersionCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "version",
		Short: "Print sdtagent build metadata",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			short, err := cmd.Flags().GetBool("short")
			if err != nil {
				return err
			}
			if short {
				_, err := fmt.Fprintln(cmd.OutOrStdout(), buildVersion)
				return err
			}
			info := versionInfo{Version: buildVersion, Commit: buildCommit, Date: buildDate}
			return outputAction(cmd, fmt.Sprintf("%s (commit %s, %s)\n", info.Version, info.Commit, info.Date), info)
		},
	}
	command.Flags().BoolP("short", "s", false, "Print only the version")
	return command
}
