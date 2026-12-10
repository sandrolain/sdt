//go:build unix

package agentcli

import "github.com/spf13/cobra"

func outputCoordinatorTask(cmd *cobra.Command, value any) error {
	return outputValue(cmd, value)
}
