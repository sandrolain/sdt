//go:build unix

package agentcli

import "testing"

func TestCoordinatorCommandsBelongToStandaloneRoot(t *testing.T) {
	root := NewRootCmd()
	for _, path := range [][]string{{"coordinator", "broker", "start"}, {"coordinator", "timer", "create"}} {
		command, _, err := root.Find(path)
		if err != nil || command == nil || command.Name() != path[len(path)-1] {
			t.Fatalf("command path %v resolved to %v, %v", path, command, err)
		}
	}
	if command, _, err := root.Find([]string{"agent", "coordinator"}); err == nil && command != nil {
		t.Fatalf("legacy sdt command path unexpectedly exists in sdtagent: %v", command.CommandPath())
	}
}
