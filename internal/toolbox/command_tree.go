package toolbox

import "github.com/spf13/cobra"

type leafCommand struct {
	path string
	c    *cobra.Command
}

var cobraBuiltins = map[string]struct{}{"help": {}, "completion": {}}

func collectCommandTree(c *cobra.Command, path string, out *[]leafCommand) {
	if c.Hidden {
		return
	}
	if _, builtin := cobraBuiltins[c.Name()]; builtin {
		return
	}
	full := c.Name()
	if path != "" {
		full = path + " " + c.Name()
	}
	if c.Run != nil || c.RunE != nil {
		*out = append(*out, leafCommand{path: full, c: c})
	}
	for _, sub := range c.Commands() {
		collectCommandTree(sub, full, out)
	}
}
