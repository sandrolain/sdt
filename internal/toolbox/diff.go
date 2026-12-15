package toolbox

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/sandrolain/sdt/internal/diffutil"
	"github.com/spf13/cobra"
)

type jsonPatchOp struct {
	Op    string      `json:"op"`
	Path  string      `json:"path"`
	Value interface{} `json:"value,omitempty"`
}

func jsonPatch(aPath, bPath string) ([]jsonPatchOp, error) {
	aData, err := os.ReadFile(aPath) //#nosec G304 -- user-controlled path
	if err != nil {
		return nil, err
	}
	bData, err := os.ReadFile(bPath) //#nosec G304 -- user-controlled path
	if err != nil {
		return nil, err
	}
	var a, b interface{}
	if err := json.Unmarshal(aData, &a); err != nil {
		return nil, fmt.Errorf("file-a is not valid JSON: %w", err)
	}
	if err := json.Unmarshal(bData, &b); err != nil {
		return nil, fmt.Errorf("file-b is not valid JSON: %w", err)
	}
	var ops []jsonPatchOp
	diffJSON("/", a, b, &ops)
	return ops, nil
}

func diffJSON(path string, a, b interface{}, ops *[]jsonPatchOp) {
	switch av := a.(type) {
	case map[string]interface{}:
		bm, ok := b.(map[string]interface{})
		if !ok {
			*ops = append(*ops, jsonPatchOp{Op: cmdReplace, Path: path, Value: b})
			return
		}
		for k, av2 := range av {
			childPath := path + k
			if bv2, exists := bm[k]; exists {
				diffJSON(childPath+"/", av2, bv2, ops)
			} else {
				*ops = append(*ops, jsonPatchOp{Op: "remove", Path: childPath})
			}
		}
		for k, bv2 := range bm {
			if _, exists := av[k]; !exists {
				*ops = append(*ops, jsonPatchOp{Op: "add", Path: path + k, Value: bv2})
			}
		}
	default:
		if fmt.Sprintf("%v", a) != fmt.Sprintf("%v", b) {
			p := strings.TrimSuffix(path, "/")
			*ops = append(*ops, jsonPatchOp{Op: cmdReplace, Path: p, Value: b})
		}
	}
}

var diffCmd = &cobra.Command{
	Use:   "diff",
	Short: "Compare two files and output differences",
	Long: `Compare two files. Supported output formats:
  unified    — standard unified diff (default)
  json-patch — RFC 6902-style JSON patch operations (both inputs must be JSON)`,
	Run: func(cmd *cobra.Command, args []string) {
		aPath := getStringFlag(cmd, "a", false)
		bPath := getStringFlag(cmd, "b", false)
		format := getStringFlag(cmd, "diff-format", false)

		if aPath == "" || bPath == "" {
			exitWithError(cmd, fmt.Errorf("--a and --b are required"))
			return
		}

		switch format {
		case "json-patch":
			ops, err := jsonPatch(aPath, bPath)
			exitWithError(cmd, err)
			out, err := json.MarshalIndent(ops, "", "  ")
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		default:
			aData, err := os.ReadFile(aPath) //#nosec G304 -- user-controlled path
			exitWithError(cmd, err)
			bData, err := os.ReadFile(bPath) //#nosec G304 -- user-controlled path
			exitWithError(cmd, err)
			aLines := strings.Split(strings.TrimRight(string(aData), "\n"), "\n")
			bLines := strings.Split(strings.TrimRight(string(bData), "\n"), "\n")
			ctx := getIntFlag(cmd, "context", false)
			outputString(cmd, diffutil.Unified(aPath, bPath, aLines, bLines, ctx))
		}
	},
}

func init() {
	diffCmd.Flags().String("a", "", "Path to first file")
	diffCmd.Flags().String("b", "", "Path to second file")
	diffCmd.Flags().String("diff-format", "unified", "Output format: unified or json-patch")
	diffCmd.Flags().Int("context", 3, "Lines of context around changes (unified diff only)")
	rootCmd.AddCommand(diffCmd)
}
