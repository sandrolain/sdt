package markdownutil

import (
	"testing"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
)

func TestCodeBlockHasFenceCloser(t *testing.T) {
	for _, test := range []struct {
		name string
		text string
		want bool
	}{
		{name: "closed", text: "```go\nfmt.Println(1)\n```\n", want: true},
		{name: "unterminated", text: "```go\nfmt.Println(1)\n", want: false},
		{name: "tilde", text: "~~~txt\ntext\n~~~\n", want: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := []byte(test.text)
			root := parser.New().Parse(input)
			found := false
			_ = ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
				if !entering {
					return ast.WalkContinue, nil
				}
				block, ok := node.(*ast.CodeBlock)
				if ok && block.CodeBlockKind == ast.CodeBlockKindFenced {
					found = true
					if got := CodeBlockHasFenceCloser(input, block); got != test.want {
						t.Errorf("CodeBlockHasFenceCloser() = %t, want %t", got, test.want)
					}
				}
				return ast.WalkContinue, nil
			})
			if !found {
				t.Fatal("parser did not return a fenced code block")
			}
		})
	}
}
