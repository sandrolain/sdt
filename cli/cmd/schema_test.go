package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"
)

func TestSchemaCmd_all(t *testing.T) {
	out := execute(t, schemaCmd, nil, "--format", "json")
	var result struct {
		Commands []map[string]interface{} `json:"commands"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("invalid JSON: %v\nout: %s", err, out)
	}
	if len(result.Commands) == 0 {
		t.Error("expected non-empty commands array")
	}
	for _, command := range result.Commands {
		if _, ok := command["details"]; ok {
			t.Errorf("tree schema should omit command details: %v", command["command"])
		}
	}
}

func TestCommandSchemaDetails(t *testing.T) {
	command := &cobra.Command{
		Use:     "sample",
		Short:   "Short description",
		Long:    "  Long description.  ",
		Example: "  sdt sample --input value  ",
	}
	schema := buildCommandSchema(command)
	if want := "Long description.\nsdt sample --input value"; schema.Details != want {
		t.Errorf("details = %q, want %q", schema.Details, want)
	}

	command.Long = command.Short
	command.Example = ""
	schema = buildCommandSchema(command)
	if schema.Details != "" {
		t.Errorf("details equal to short description should be omitted, got %q", schema.Details)
	}
}

func TestSchemaCmd_singleCommand(t *testing.T) {
	out := execute(t, schemaCmd, nil, "--command", "gain", "--format", "json")
	var result CommandSchema
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("invalid JSON: %v\nout: %s", err, out)
	}
	if !strings.Contains(result.Command, "gain") {
		t.Errorf("expected command to contain 'gain', got %q", result.Command)
	}
	if result.Flags == nil {
		t.Error("expected flags schema")
	}
}

func TestSchemaCmd_singleCommandIncludesDetails(t *testing.T) {
	out := execute(t, schemaCmd, nil, "learn quiz", "--format", "json")
	var result CommandSchema
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("invalid JSON: %v\nout: %s", err, out)
	}
	if !strings.Contains(result.Details, "Build a quiz manifest") || !strings.Contains(result.Details, "sdt learn quiz --validate quiz.yaml") {
		t.Errorf("single-command details should include trimmed long text and example, got %q", result.Details)
	}

	yamlOut, err := yaml.Marshal(result)
	if err != nil {
		t.Fatalf("marshal YAML: %v", err)
	}
	if !strings.Contains(string(yamlOut), "details:") || !strings.Contains(string(yamlOut), "sdt learn quiz --validate quiz.yaml") {
		t.Errorf("YAML schema omitted details:\n%s", yamlOut)
	}
}

// TestSchemaCmd_positionalCommand proves the natural spelling works: the command
// named as arguments answers for that command, and naming it twice is refused
// rather than silently resolved one way.
func TestSchemaCmd_positionalCommand(t *testing.T) {
	out := execute(t, schemaCmd, nil, "gain", "--format", "json")
	var result CommandSchema
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatalf("invalid JSON: %v\nout: %s", err, out)
	}
	if !strings.Contains(result.Command, "gain") {
		t.Errorf("positional command resolved to %q", result.Command)
	}

	multi := execute(t, schemaCmd, nil, "context", "map", "--format", "json")
	if err := json.Unmarshal(multi, &result); err != nil {
		t.Fatalf("invalid JSON for a two-word command: %v\nout: %s", err, multi)
	}
	if result.Command != "context map" {
		t.Errorf("two-word positional resolved to %q, want \"context map\"", result.Command)
	}

	shouldExitWithCode(t, 1, func() string {
		execute(t, schemaCmd, nil, "gain", "--command", "gain")
		return ""
	})
}

func TestSchemaCmd_unknownCommand(t *testing.T) {
	shouldExitWithCode(t, 1, func() string {
		execute(t, schemaCmd, nil, "--command", "nonexistent-xyz")
		return ""
	})
}

func TestCobraFlagTypeToJSONType(t *testing.T) {
	cases := []struct{ in, want string }{
		{"int", "number"},
		{"bool", "boolean"},
		{"string", "string"},
		{"stringArray", "array"},
	}
	for _, c := range cases {
		got := cobraFlagTypeToJSONType(c.in)
		if got != c.want {
			t.Errorf("cobraFlagTypeToJSONType(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
