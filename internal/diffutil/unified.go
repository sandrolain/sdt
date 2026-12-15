package diffutil

import (
	"fmt"
	"strings"
)

type op struct {
	kind rune
	line string
}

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
		var oldLine, newLine int
		switch current.kind {
		case ' ':
			oldPos++
			newPos++
			oldLine, newLine = oldPos, newPos
		case '-':
			oldPos++
			oldLine = oldPos
		case '+':
			newPos++
			newLine = newPos
		}
		out = append(out, numberedOp{current.kind, current.line, oldLine, newLine})
	}
	return out
}

func startLine(chunk []numberedOp, zeroKind rune, line func(numberedOp) int) int {
	if chunk[0].kind != zeroKind {
		return line(chunk[0])
	}
	for _, current := range chunk {
		if value := line(current); value > 0 {
			return value
		}
	}
	return 1
}

func emit(builder *strings.Builder, chunk []numberedOp) {
	oldStart := startLine(chunk, '+', func(current numberedOp) int { return current.oldLine })
	newStart := startLine(chunk, '-', func(current numberedOp) int { return current.newLine })
	oldCount, newCount := 0, 0
	for _, current := range chunk {
		if current.kind != '+' {
			oldCount++
		}
		if current.kind != '-' {
			newCount++
		}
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
		for k := i + 1; k < len(ops) && k <= i+context*2; k++ {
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
