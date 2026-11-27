package cmd

import "strings"

// lintCloseoutSignalReview flags only the generated Signal review marker inside
// a crystallized plan closeout. It is advisory: closing a plan remains valid.
func lintCloseoutSignalReview(path, content, kind string) []ctxLintIssue {
	if kind != ctxTypeWorklog {
		return nil
	}

	marker := "_" + closeoutMarker("Signal review") + "_"
	var issues []ctxLintIssue
	inCloseout := false
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "### Closeout — ") {
			inCloseout = true
			continue
		}
		if inCloseout && isHeadingAtMostLevel(trimmed, 3) {
			inCloseout = false
		}
		if !inCloseout || !strings.HasPrefix(trimmed, "- **Signal review**:") {
			continue
		}
		value := strings.TrimSpace(strings.TrimPrefix(trimmed, "- **Signal review**:"))
		if value == marker {
			issues = append(issues, ctxLintIssue{
				Path:     path,
				Priority: ctxLintSuggestion,
				Message:  "plan closeout Signal review remains the generated placeholder (record a routed destination or `none`)",
			})
		}
	}
	return issues
}

func closeoutMarker(label string) string {
	for _, field := range closeoutHumanFields {
		if field.Label == label {
			return field.Marker
		}
	}
	return ""
}

func isHeadingAtMostLevel(line string, max int) bool {
	level := 0
	for level < len(line) && level < max && line[level] == '#' {
		level++
	}
	return level > 0 && level <= max && len(line) > level && line[level] == ' '
}
