package diffutil

import (
	"fmt"
	"strings"
)

type op struct {
	kind rune
	line string
}

// numberedOp is an op with its line number on each side. On the side the op does
// not touch, the number is that of the last line before it (0 at the start).
type numberedOp struct {
	kind             rune
	line             string
	oldLine, newLine int
}

func lcs(a, b []string) [][]int {
	m, n := len(a), len(b)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			if a[i-1] == b[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else if dp[i-1][j] >= dp[i][j-1] {
				dp[i][j] = dp[i-1][j]
			} else {
				dp[i][j] = dp[i][j-1]
			}
		}
	}
	return dp
}

func backtrack(dp [][]int, a, b []string) []op {
	var ops []op
	i, j := len(a), len(b)
	for i > 0 || j > 0 {
		if i > 0 && j > 0 && a[i-1] == b[j-1] {
			ops = append(ops, op{' ', a[i-1]})
			i--
			j--
		} else if j > 0 && (i == 0 || dp[i][j-1] >= dp[i-1][j]) {
			ops = append(ops, op{'+', b[j-1]})
			j--
		} else {
			ops = append(ops, op{'-', a[i-1]})
			i--
		}
	}
	for left, right := 0, len(ops)-1; left < right; left, right = left+1, right-1 {
		ops[left], ops[right] = ops[right], ops[left]
	}
	return ops
}

func number(ops []op) []numberedOp {
	oldPos, newPos := 0, 0
	out := make([]numberedOp, 0, len(ops))
	for _, current := range ops {
		if current.kind != '+' {
			oldPos++
		}
		if current.kind != '-' {
			newPos++
		}
		out = append(out, numberedOp{current.kind, current.line, oldPos, newPos})
	}
	return out
}

func emit(builder *strings.Builder, chunk []numberedOp) {
	oldCount, newCount := 0, 0
	for _, current := range chunk {
		if current.kind != '+' {
			oldCount++
		}
		if current.kind != '-' {
			newCount++
		}
	}
	// A side with no lines starts at the line before the hunk, as in GNU diff.
	oldStart, newStart := chunk[0].oldLine, chunk[0].newLine
	if chunk[0].kind == '+' && oldCount > 0 {
		oldStart++
	}
	if chunk[0].kind == '-' && newCount > 0 {
		newStart++
	}
	fmt.Fprintf(builder, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
	for _, current := range chunk {
		fmt.Fprintf(builder, "%c%s\n", current.kind, current.line)
	}
}

// Unified produces a simplified unified diff between two line slices.
func Unified(oldName, newName string, oldLines, newLines []string, context int) string {
	ops := number(backtrack(lcs(oldLines, newLines), oldLines, newLines))
	changed := make([]bool, len(ops))
	for i, current := range ops {
		changed[i] = current.kind != ' '
	}

	var builder strings.Builder
	fmt.Fprintf(&builder, "--- %s\n+++ %s\n", oldName, newName)
	for i := 0; i < len(ops); i++ {
		if !changed[i] {
			continue
		}
		start := max(i-context, 0)
		lastChange := i
		// The window moves with the last change found, so a hunk ends only where
		// more than 2*context unchanged lines follow and the next cannot overlap.
		for k := i + 1; k < len(ops) && k <= lastChange+context*2+1; k++ {
			if changed[k] {
				lastChange = k
			}
		}
		end := min(lastChange+context, len(ops)-1)
		emit(&builder, ops[start:end+1])
		i = end
	}
	return builder.String()
}
