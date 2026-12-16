package main

import "github.com/sandrolain/sdt/cli/cmd"

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	cmd.SetVersion(version, commit, date)
	cmd.ExecuteKnowledge()
}
