//go:build unix

package agentcli

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type commandSchema struct {
	Command     string       `json:"command" yaml:"command"`
	Description string       `json:"description,omitempty" yaml:"description,omitempty"`
	Flags       schemaObject `json:"flags" yaml:"flags"`
}

type schemaObject struct {
	Type       string                    `json:"type" yaml:"type"`
	Properties map[string]schemaProperty `json:"properties,omitempty" yaml:"properties,omitempty"`
}

type schemaProperty struct {
	Description string `json:"description,omitempty" yaml:"description,omitempty"`
	Type        string `json:"type" yaml:"type"`
	Default     any    `json:"default,omitempty" yaml:"default,omitempty"`
}

func newSchemaCommand() *cobra.Command {
	command := &cobra.Command{
		Use:   "schema [command path]",
		Short: "Describe sdtagent commands and flags",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := cmd.Flags().GetString("command")
			if err != nil {
				return err
			}
			if len(args) > 0 {
				if path != "" {
					return fmt.Errorf("name the command positionally or with --command, not both")
				}
				path = strings.Join(args, " ")
			}
			root := cmd.Root()
			format := getFormat(cmd)
			if path != "" {
				target, ok := findSchemaCommand(root, path)
				if !ok {
					return fmt.Errorf("command %q not found", path)
				}
				return writeSchema(cmd, makeCommandSchema(target), format)
			}
			var all []commandSchema
			for _, child := range root.Commands() {
				collectAgentSchemas(child, &all)
			}
			return writeSchema(cmd, map[string]any{"$schema": "http://json-schema.org/draft-07/schema#", "commands": all}, format)
		},
	}
	command.Flags().String("command", "", "Command path (for example: task start)")
	return command
}

func findSchemaCommand(root *cobra.Command, path string) (*cobra.Command, bool) {
	current := root
	for _, part := range strings.Fields(path) {
		var next *cobra.Command
		for _, child := range current.Commands() {
			if child.Name() == part {
				next = child
				break
			}
		}
		if next == nil {
			return nil, false
		}
		current = next
	}
	return current, current != root
}

func makeCommandSchema(command *cobra.Command) commandSchema {
	properties := map[string]schemaProperty{}
	local := map[string]bool{}
	command.LocalFlags().VisitAll(func(flag *pflag.Flag) {
		if !flag.Hidden {
			local[flag.Name] = true
			properties[flag.Name] = makeSchemaProperty(flag)
		}
	})
	command.InheritedFlags().VisitAll(func(flag *pflag.Flag) {
		if !flag.Hidden && !local[flag.Name] {
			properties[flag.Name] = makeSchemaProperty(flag)
		}
	})
	return commandSchema{
		Command:     strings.TrimPrefix(command.CommandPath(), command.Root().Name()+" "),
		Description: command.Short,
		Flags:       schemaObject{Type: "object", Properties: properties},
	}
}

func makeSchemaProperty(flag *pflag.Flag) schemaProperty {
	typeName := "string"
	switch flag.Value.Type() {
	case "bool":
		typeName = "boolean"
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "float32", "float64":
		typeName = "number"
	case "stringArray", "stringSlice":
		typeName = "array"
	}
	property := schemaProperty{Description: flag.Usage, Type: typeName}
	if flag.DefValue != "" && flag.DefValue != "[]" && flag.DefValue != "false" {
		property.Default = flag.DefValue
	}
	return property
}

func collectAgentSchemas(command *cobra.Command, schemas *[]commandSchema) {
	children := command.Commands()
	if command.Hidden {
		return
	}
	if len(children) == 0 {
		if command.Run != nil || command.RunE != nil {
			*schemas = append(*schemas, makeCommandSchema(command))
		}
		return
	}
	for _, child := range children {
		collectAgentSchemas(child, schemas)
	}
}

func writeSchema(cmd *cobra.Command, value any, format string) error {
	var data []byte
	var err error
	if format == formatYAML {
		data, err = yaml.Marshal(value)
	} else {
		data, err = json.MarshalIndent(value, "", "  ")
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(cmd.OutOrStdout(), string(data))
	return err
}
