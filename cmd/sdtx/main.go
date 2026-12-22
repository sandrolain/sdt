package main

import "github.com/sandrolain/sdt/internal/toolbox"

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
)

func main() {
	run()
}

func run() {
	toolbox.SetVersion(version, commit, date)
	toolbox.Execute()
}
