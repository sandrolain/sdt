package main

import (
	"context"
	"os"

	"github.com/sandrolain/sdt/internal/webcli"
)

var (
	version = "dev"
	commit  = "none"
	date    = "unknown"
	exit    = os.Exit
)

func main() {
	webcli.SetBuildMetadata(version, commit, date)
	exit(webcli.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
