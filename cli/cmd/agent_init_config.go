package cmd

import (
	"bufio"
	"io"
	"strings"

	"github.com/spf13/cobra"
)

// agentInitWizard shares one buffered reader across the small set of init
// prompts, so terminal input is not consumed by a later prompt accidentally.
type agentInitWizard struct {
	cmd         *cobra.Command
	interactive bool
	reader      *bufio.Reader
}

func newAgentInitWizard(cmd *cobra.Command, yes bool) *agentInitWizard {
	return &agentInitWizard{cmd: cmd, interactive: !yes && stdinIsTTY(), reader: bufio.NewReader(cmd.InOrStdin())}
}

func (w *agentInitWizard) value(label, def string) string {
	if !w.interactive {
		return def
	}
	w.cmd.PrintErrf("%s [%s]: ", label, def)
	line, err := w.reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return def
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return def
	}
	if line == "!clear" {
		return ""
	}
	return line
}

func (w *agentInitWizard) boolean(label string, def bool) bool {
	value := "n"
	if def {
		value = "y"
	}
	switch strings.ToLower(w.value(label+" (y/n)", value)) {
	case "y", "yes", "true", "1":
		return true
	case "n", "no", "false", "0":
		return false
	default:
		return def
	}
}
