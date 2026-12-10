package cmd

import (
	"testing"

	"github.com/sandrolain/sdt/internal/acpfixture"
	"github.com/sandrolain/sdt/internal/agentcli"
)

// TestAgentFixtureRefusesAnUnknownScript keeps the fixture's one contract: it plays a
// declared conversation, and a typo is an error rather than a silent default.
func TestAgentFixtureRefusesAnUnknownScript(t *testing.T) {
	_, err := executeStandalone(t, agentcli.NewRootCmd(), nil, "fixture", "--script", "nope")
	if err == nil {
		t.Fatal("unknown fixture script was accepted")
	}
}

// TestAgentFixtureIsHidden keeps `agent fixture` out of the help a project reads: it is
// verification infrastructure, not a verb of the workflow.
func TestAgentFixtureIsHidden(t *testing.T) {
	if !agentcli.NewFixtureCommand().Hidden {
		t.Fatal("agent fixture must stay hidden")
	}
}

// TestAgentFixturePlaysEveryDeclaredScript runs the command for each script the package
// declares. The runner's stdin is at EOF, so Serve answers the handshake-less stream with
// its own end: the command accepted the script and returned.
func TestAgentFixturePlaysEveryDeclaredScript(t *testing.T) {
	for _, script := range []acpfixture.Script{
		acpfixture.ScriptAnswer,
		acpfixture.ScriptFail,
		acpfixture.ScriptAsk,
		acpfixture.ScriptThought,
		acpfixture.ScriptEmpty,
		acpfixture.ScriptPermission,
		acpfixture.ScriptModels,
		acpfixture.ScriptRejectModel,
		acpfixture.ScriptRoleCollision,
	} {
		t.Run(string(script), func(t *testing.T) {
			if _, err := executeStandalone(t, agentcli.NewRootCmd(), nil, "fixture", "--script", string(script)); err != nil {
				t.Fatalf("sdtagent fixture failed: %v", err)
			}
		})
	}
}
