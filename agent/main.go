//go:build unix

package main

import "github.com/sandrolain/sdt/internal/agentcli"

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	agentcli.SetVersion(version, commit, date)
	agentcli.Execute()
}
