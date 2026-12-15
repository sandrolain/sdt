package markdownutil

import (
	"bytes"

	"github.com/yuin/goldmark/v2/ast"
)

// CodeBlockHasFenceCloser reports whether a fenced code block has a matching
// closing fence in its source.
func CodeBlockHasFenceCloser(source []byte, block *ast.CodeBlock) bool {
	pos := block.Pos()
	if pos < 0 || pos >= len(source) {
		return false
	}
	openLineEnd := bytes.IndexByte(source[pos:], '\n')
	if openLineEnd < 0 {
		openLineEnd = len(source)
	} else {
		openLineEnd += pos
	}
	marker, length, ok := openingFence(source[pos:openLineEnd])
	if !ok {
		return false
	}

	lineStart, ok := nextMarkdownLine(source, openLineEnd)
	if !ok {
		return false
	}
	segments := block.Value.Segments()
	if len(segments) > 0 {
		lineStart, ok = nextMarkdownLine(source, segments[len(segments)-1].Stop)
		if !ok {
			return false
		}
	}
	if lineStart >= len(source) {
		return false
	}
	lineEnd := bytes.IndexByte(source[lineStart:], '\n')
	if lineEnd < 0 {
		lineEnd = len(source)
	} else {
		lineEnd += lineStart
	}
	line := bytes.TrimSuffix(source[lineStart:lineEnd], []byte{'\r'})
	return closingFence(line, marker, length)
}

func openingFence(line []byte) (byte, int, bool) {
	for i := 0; i < len(line); i++ {
		if line[i] != '`' && line[i] != '~' {
			continue
		}
		marker := line[i]
		j := i + 1
		for j < len(line) && line[j] == marker {
			j++
		}
		if j-i >= 3 {
			return marker, j - i, true
		}
		i = j - 1
	}
	return 0, 0, false
}

func closingFence(line []byte, marker byte, minimum int) bool {
	for {
		line = bytes.TrimLeft(line, " \t")
		if len(line) == 0 || line[0] != '>' {
			break
		}
		line = line[1:]
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			line = line[1:]
		}
	}
	line = bytes.TrimLeft(line, " \t")
	i := 0
	for i < len(line) && line[i] == marker {
		i++
	}
	if i < minimum {
		return false
	}
	return len(bytes.Trim(line[i:], " \t")) == 0
}

func nextMarkdownLine(source []byte, offset int) (int, bool) {
	if offset < 0 || offset >= len(source) {
		return 0, false
	}
	if offset > 0 && source[offset-1] == '\n' {
		return offset, true
	}
	n := bytes.IndexByte(source[offset:], '\n')
	if n < 0 {
		return 0, false
	}
	return offset + n + 1, true
}
