//go:build unix

package agentcli

import (
	"errors"

	"github.com/sandrolain/sdt/internal/acpfixture"
	"github.com/spf13/cobra"
)

func NewFixtureCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:    "fixture",
		Short:  "Run a scripted ACP agent over stdio",
		Hidden: true,
		Args:   cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			script := acpfixture.Script(flagString(cmd, "script", "answer"))
			switch script {
			case acpfixture.ScriptAnswer, acpfixture.ScriptFail, acpfixture.ScriptAsk,
				acpfixture.ScriptThought, acpfixture.ScriptEmpty, acpfixture.ScriptPermission,
				acpfixture.ScriptModels, acpfixture.ScriptRejectModel, acpfixture.ScriptRoleCollision:
			case "":
				script = acpfixture.ScriptAnswer
			default:
				return errors.New(`--script must be "answer", "fail", "ask", "thought", "empty", "permission", "models", "reject-model" or "role-collision"`)
			}
			if repeat := flagInt(cmd, "repeat", 1); repeat > 0 {
				acpfixture.Repeat = repeat
			}
			return acpfixture.Serve(cmd.InOrStdin(), cmd.OutOrStdout(), script)
		},
	}
	cmd.Flags().String("script", "answer", "Scenario to play: answer, fail, ask, thought, empty, permission, models, reject-model or role-collision")
	cmd.Flags().Int("repeat", 1, "How many times the answer repeats (overflows the thread)")
	return cmd
}
