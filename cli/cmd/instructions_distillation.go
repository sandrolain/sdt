package cmd

import "github.com/sandrolain/sdt/internal/templates"

var (
	instrDistillationTemplate       = templates.Must("instructions/distillation.md.tmpl", nil, nil)
	instrDistillationBridgeTemplate = templates.Must("instructions/distillation-bridge.md.tmpl", nil, nil)
)
