package cmd

import "strings"

const (
	projectStepLint = "lint"
	projectStepTest = "test"
)

// indexOfTrimmedLine returns the first index in [from, to) whose trimmed line
// equals want, or -1.
func indexOfTrimmedLine(lines []string, want string, from, to int) int {
	if to > len(lines) {
		to = len(lines)
	}
	for i := from; i < to; i++ {
		if strings.TrimSpace(lines[i]) == want {
			return i
		}
	}
	return -1
}

func headingLevel(line string) int {
	t := strings.TrimSpace(line)
	n := 0
	for n < len(t) && t[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || (n < len(t) && t[n] != ' ') {
		return 0
	}
	return n
}

func sectionEnd(lines []string, start, maxLevel int) int {
	for i := start + 1; i < len(lines); i++ {
		if lvl := headingLevel(lines[i]); lvl > 0 && lvl <= maxLevel {
			return i
		}
	}
	return len(lines)
}

func sectionAppendIndex(lines []string, end int) int {
	if end >= len(lines) {
		return len(lines)
	}
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return end
}

func insertAt(lines []string, i int, block ...string) []string {
	out := make([]string, 0, len(lines)+len(block))
	out = append(out, lines[:i]...)
	out = append(out, block...)
	out = append(out, lines[i:]...)
	return out
}
