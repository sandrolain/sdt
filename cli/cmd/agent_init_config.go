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
	value, _ := w.booleanSelection(label, def)
	return value
}

func (w *agentInitWizard) booleanSelection(label string, def bool) (bool, bool) {
	value := "n"
	if def {
		value = "y"
	}
	if !w.interactive {
		return def, false
	}
	w.cmd.PrintErrf("%s (y/n) [%s]: ", label, value)
	line, err := w.reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return def, false
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return def, false
	}
	switch strings.ToLower(line) {
	case "y", "yes", "true", "1":
		return true, true
	case "n", "no", "false", "0":
		return false, true
	default:
		return def, false
	}
}
