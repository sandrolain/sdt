package toolbox

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/sandrolain/sdt/internal/filesystem"
	"github.com/sandrolain/sdt/internal/search"
	"github.com/sandrolain/sdt/internal/usage"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

func init() {
	rootCmd.AddCommand(newReadCommand(), newWriteCommand(), newEditCommand(), newFindCommand(), newGrepCommand(), newListCommand(), newCensusCommand())
}

func newReadCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "read", Short: "Read a filesystem path", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		path := getStringFlag(cmd, "file", true)
		data, err := filesystem.Read(path)
		if err != nil {
			return err
		}
		lines, start, err := filesystem.SelectLines(string(data), getStringFlag(cmd, "lines", false))
		if err != nil {
			return err
		}
		usage.Hits(len(lines))
		if getBoolFlag(cmd, "count", false) {
			return outputLineCountToolbox(cmd, len(lines))
		}
		numbered := getBoolFlag(cmd, "numbered", false)
		if numbered {
			lines = filesystem.NumberLines(lines, start)
		}
		switch getFormat(cmd) {
		case fmtJSON:
			out, err := json.MarshalIndent(struct {
				Path     string   `json:"path"`
				Lines    []string `json:"lines"`
				Count    int      `json:"count"`
				Numbered bool     `json:"numbered"`
			}{path, lines, len(lines), numbered}, "", "  ")
			if err != nil {
				return err
			}
			outputBytes(cmd, append(out, '\n'))
		case fmtYAML:
			out, err := yaml.Marshal(struct {
				Path     string   `yaml:"path"`
				Lines    []string `yaml:"lines"`
				Count    int      `yaml:"count"`
				Numbered bool     `yaml:"numbered"`
			}{path, lines, len(lines), numbered})
			if err != nil {
				return err
			}
			outputBytes(cmd, out)
		default:
			if cmd.Flags().Changed("lines") || numbered {
				outputString(cmd, strings.Join(lines, "\n")+"\n")
			} else {
				outputBytes(cmd, data)
			}
		}
		return nil
	}}
	cmd.Flags().StringP("file", "p", "", "Filesystem path")
	if err := cmd.MarkFlagRequired("file"); err != nil {
		panic(err)
	}
	cmd.Flags().String("lines", "", "Print a 1-based inclusive line range")
	cmd.Flags().BoolP("numbered", "n", false, "Prefix lines with their source line number")
	cmd.Flags().Bool("count", false, "Print the number of selected lines")
	return cmd
}

func outputLineCountToolbox(cmd *cobra.Command, count int) error {
	switch getFormat(cmd) {
	case fmtJSON:
		out, err := json.Marshal(struct {
			Count int `json:"count"`
		}{count})
		if err != nil {
			return err
		}
		outputBytes(cmd, append(out, '\n'))
	case fmtYAML:
		out, err := yaml.Marshal(struct {
			Count int `yaml:"count"`
		}{count})
		if err != nil {
			return err
		}
		outputBytes(cmd, out)
	default:
		outputString(cmd, fmt.Sprintf("%d\n", count))
	}
	return nil
}

//nolint:gocognit // Input precedence and multi-file writes remain in one auditable command path.
func newWriteCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "write", Short: "Write bytes to a filesystem path", Args: cobra.ArbitraryArgs, RunE: func(cmd *cobra.Command, args []string) error {
		path := getStringFlag(cmd, "file", true)
		appendMode := getBoolFlag(cmd, "append", false)
		if appendMode && getBoolFlag(cmd, "overwrite", false) {
			return fmt.Errorf("--append and --overwrite are different asks")
		}
		if appendMode && getBoolFlag(cmd, "multi", false) {
			return fmt.Errorf("--append takes one file: drop --multi")
		}
		data, err := toolboxWriteInput(cmd, args)
		if err != nil {
			return err
		}
		binary := getBoolFlag(cmd, "binary", false)
		var contents [][]byte
		if getBoolFlag(cmd, "multi", false) {
			var values []string
			if err := json.Unmarshal(data, &values); err != nil {
				return err
			}
			contents = make([][]byte, len(values))
			for i, value := range values {
				if binary {
					contents[i], err = base64.StdEncoding.DecodeString(value)
					if err != nil {
						return err
					}
				} else {
					contents[i] = []byte(value)
				}
			}
		} else if binary {
			value, err := base64.StdEncoding.DecodeString(string(data))
			if err != nil {
				return err
			}
			contents = [][]byte{value}
		} else {
			contents = [][]byte{data}
		}
		paths := strings.Split(path, ",")
		if appendMode && len(paths) != 1 {
			return fmt.Errorf("--append takes one file: name one path")
		}
		if len(contents) != len(paths) {
			return fmt.Errorf("%d path(s) but %d input value(s)", len(paths), len(contents))
		}
		written := make([]string, len(paths))
		for i, name := range paths {
			abs, err := filepath.Abs(strings.TrimSpace(name))
			if err != nil {
				return err
			}
			if err := filesystem.Write(abs, contents[i], getBoolFlag(cmd, "overwrite", false), appendMode, nil); err != nil {
				return err
			}
			written[i] = abs
		}
		outputString(cmd, strings.Join(written, "\n"))
		return nil
	}}
	cmd.Flags().StringP("file", "p", "", "Destination file path (comma-separated with --multi)")
	if err := cmd.MarkFlagRequired("file"); err != nil {
		panic(err)
	}
	cmd.Flags().BoolP("multi", "m", false, "Input a JSON array with one content per destination")
	cmd.Flags().BoolP("overwrite", "o", false, "Replace an existing destination")
	cmd.Flags().BoolP("binary", "b", false, "Decode input content from Base64")
	cmd.Flags().Bool("append", false, "Append to one destination, creating it when absent")
	cmd.Flags().String("source", "", "Read exact bytes from a source file")
	return cmd
}

func toolboxWriteInput(cmd *cobra.Command, args []string) ([]byte, error) {
	if cmd.Flags().Changed("source") {
		return filesystem.Read(getStringFlag(cmd, "source", true))
	}
	if cmd.Flags().Changed("input") {
		return []byte(getStringFlag(cmd, "input", false)), nil
	}
	if cmd.Flags().Changed("inb64") {
		return getBytesBase64Flag(cmd, "inb64", true), nil
	}
	if len(args) > 0 {
		return []byte(strings.Join(args, "")), nil
	}
	return io.ReadAll(cmd.InOrStdin())
}

func newEditCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "edit", Short: "Apply a guarded atomic edit to a file", Args: cobra.NoArgs, RunE: runToolboxEdit}
	cmd.Flags().StringP("file", "p", "", "File to edit")
	if err := cmd.MarkFlagRequired("file"); err != nil {
		panic(err)
	}
	cmd.Flags().String("old", "", "Literal text to replace; must occur exactly once")
	cmd.Flags().String("new", "", "Replacement text; empty deletes")
	cmd.Flags().String("old-file", "", "Read the literal or regular expression from a file")
	cmd.Flags().String("new-file", "", "Read replacement text from a file")
	cmd.Flags().Bool("all", false, "Replace every occurrence")
	cmd.Flags().Bool("regex", false, "Treat --old as an RE2 pattern and expand captures in --new")
	cmd.Flags().String("lines", "", "Replace the line range a:b (1-based, inclusive)")
	cmd.Flags().String("from-marker", "", "Literal opening marker for a block edit")
	cmd.Flags().String("to-marker", "", "Literal closing marker for a block edit")
	cmd.Flags().String("expect", "", "Require the addressed block sha256 prefix to match")
	cmd.Flags().Bool("dry-run", false, "Print that no write was performed")
	return cmd
}

func runToolboxEdit(cmd *cobra.Command, _ []string) error {
	path := getStringFlag(cmd, "file", true)
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	content, err := filesystem.Read(path)
	if err != nil {
		return err
	}
	if bytes.IndexByte(content, 0) >= 0 || !utf8.Valid(content) {
		return fmt.Errorf("%s is binary or not valid UTF-8: a text edit would corrupt it", path)
	}
	updated, err := applyToolboxEdit(cmd, string(content))
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if getBoolFlag(cmd, "dry-run", false) {
		outputString(cmd, "no write: dry run\n")
		return nil
	}
	if updated == string(content) {
		outputString(cmd, "no change\n")
		return nil
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := filesystem.WriteAtomic(abs, []byte(updated), info.Mode().Perm()); err != nil {
		return err
	}
	outputString(cmd, "updated "+abs+"\n")
	return nil
}

//nolint:gocognit,gocyclo // Validate mutually exclusive edit modes before the atomic write.
func applyToolboxEdit(cmd *cobra.Command, content string) (string, error) {
	f := cmd.Flags()
	modes := 0
	for _, name := range []string{"regex", "lines"} {
		if f.Changed(name) {
			modes++
		}
	}
	markers := f.Changed("from-marker") || f.Changed("to-marker")
	if markers {
		modes++
	}
	if modes > 1 {
		return "", fmt.Errorf("--regex, --lines and marker flags address different regions: pass one mode")
	}
	if f.Changed("old") && f.Changed("old-file") {
		return "", fmt.Errorf("--old and --old-file both name the old value: pass one")
	}
	if f.Changed("new") && f.Changed("new-file") {
		return "", fmt.Errorf("--new and --new-file both name the replacement: pass one")
	}
	newText := getStringFlag(cmd, "new", false)
	if f.Changed("new-file") {
		data, err := filesystem.Read(getStringFlag(cmd, "new-file", true))
		if err != nil {
			return "", err
		}
		newText = string(data)
	}
	if !f.Changed("new") && !f.Changed("new-file") {
		return "", fmt.Errorf("no replacement: pass --new or --new-file (empty deletes)")
	}
	crlf := strings.Contains(content, "\r\n")
	if crlf {
		newText = strings.ReplaceAll(strings.ReplaceAll(newText, "\r\n", "\n"), "\n", "\r\n")
	}
	oldText := getStringFlag(cmd, "old", false)
	if f.Changed("old-file") {
		data, err := filesystem.Read(getStringFlag(cmd, "old-file", true))
		if err != nil {
			return "", err
		}
		oldText = string(data)
	}
	if markers {
		if f.Changed("old") || f.Changed("old-file") {
			return "", fmt.Errorf("--old and marker boundaries address different things: pass one mode")
		}
		from, to := getStringFlag(cmd, "from-marker", false), getStringFlag(cmd, "to-marker", false)
		if from == "" || to == "" || strings.Count(content, from) != 1 || strings.Count(content, to) != 1 {
			return "", fmt.Errorf("each non-empty marker must occur exactly once")
		}
		startAt := strings.Index(content, from) + len(from)
		endAt := strings.Index(content, to)
		if endAt < startAt {
			return "", fmt.Errorf("the closing marker precedes the opening marker")
		}
		region := content[startAt:endAt]
		if err := checkToolboxExpect(f, region); err != nil {
			return "", err
		}
		return content[:startAt] + newText + content[endAt:], nil
	}
	if f.Changed("lines") {
		if f.Changed("old") || f.Changed("old-file") {
			return "", fmt.Errorf("--old and --lines address different things: pass one mode")
		}
		from, to, err := filesystem.ParseLineRange(getStringFlag(cmd, "lines", true))
		if err != nil {
			return "", err
		}
		startAt, endAt, err := toolboxLineOffsets(content, from, to)
		if err != nil {
			return "", err
		}
		region := content[startAt:endAt]
		if err := checkToolboxExpect(f, region); err != nil {
			return "", err
		}
		if newText != "" && !strings.HasSuffix(newText, "\n") && !strings.HasSuffix(newText, "\r\n") {
			newText += lineEnding(content)
		}
		return content[:startAt] + newText + content[endAt:], nil
	}
	if f.Changed("expect") {
		return "", fmt.Errorf("--expect requires --lines or marker boundaries")
	}
	if f.Changed("regex") {
		if f.Changed("old-file") {
			return "", fmt.Errorf("--regex takes the pattern as --old, not --old-file")
		}
		if oldText == "" {
			return "", fmt.Errorf("--regex takes a non-empty --old pattern")
		}
		re, err := regexp.Compile(oldText)
		if err != nil || re.MatchString("") {
			return "", fmt.Errorf("--regex pattern must compile and require at least one character")
		}
		matches := re.FindAllStringIndex(content, -1)
		if len(matches) == 0 || len(matches) > 1 && !getBoolFlag(cmd, "all", false) {
			return "", fmt.Errorf("the pattern matches %d times; pass --all to replace multiple matches", len(matches))
		}
		if getBoolFlag(cmd, "all", false) {
			return re.ReplaceAllString(content, newText), nil
		}
		loc := re.FindStringSubmatchIndex(content)
		return content[:loc[0]] + string(re.ExpandString(nil, newText, content, loc)) + content[loc[1]:], nil
	}
	if f.Changed("old-file") || f.Changed("old") {
		updated, _, _, err := filesystem.ReplaceLiteral(content, oldText, newText, getBoolFlag(cmd, "all", false))
		return updated, err
	}
	return "", fmt.Errorf("nothing to replace: pass --old, --regex, --lines or marker boundaries")
}

func checkToolboxExpect(flags *pflag.FlagSet, region string) error {
	if !flags.Changed("expect") {
		return nil
	}
	wantValue, err := flags.GetString("expect")
	if err != nil {
		return err
	}
	want := strings.ToLower(strings.TrimSpace(wantValue))
	if len(want) < 8 {
		return fmt.Errorf("--expect needs at least 8 hex characters of the addressed block sha256")
	}
	if _, err := hex.DecodeString(want); err != nil {
		return fmt.Errorf("--expect must be a hexadecimal sha256 prefix")
	}
	sum := sha256.Sum256([]byte(region))
	got := hex.EncodeToString(sum[:])
	if !strings.HasPrefix(got, want) {
		return fmt.Errorf("block hash mismatch: expected %s…, the block is %s", want, got)
	}
	return nil
}

func toolboxLineOffsets(content string, from, to int) (int, int, error) {
	sep := lineEnding(content)
	lines := strings.SplitAfter(content, sep)
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if from > len(lines) || to > len(lines) {
		return 0, 0, fmt.Errorf("--lines %d:%d is past the file's %d line(s)", from, to, len(lines))
	}
	start, end := 0, 0
	for i := 0; i < from-1; i++ {
		start += len(lines[i])
	}
	for i := 0; i < to; i++ {
		end += len(lines[i])
	}
	return start, end, nil
}

func lineEnding(content string) string {
	if strings.Contains(content, "\r\n") {
		return "\r\n"
	}
	return "\n"
}

func newFindCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "find [glob]", Short: "Find filesystem paths", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		root := getStringFlag(cmd, "dir", false)
		pattern := ""
		if len(args) > 0 {
			pattern = args[0]
		}
		var skip []string
		if getBoolFlag(cmd, "refs", false) {
			skip = search.DefaultSkipPathsNoRefs
		}
		res, err := search.Find(search.FindOptions{Root: root, Pattern: pattern, IncludeDirs: getBoolFlag(cmd, "dirs", false), Max: getIntFlag(cmd, "limit", false), SkipPaths: skip})
		if err != nil {
			return err
		}
		usage.Hits(len(res))
		switch getFormat(cmd) {
		case fmtJSON:
			out, err := json.MarshalIndent(res, "", "  ")
			if err != nil {
				return err
			}
			outputBytes(cmd, append(out, '\n'))
		case fmtYAML:
			out, err := yaml.Marshal(res)
			if err != nil {
				return err
			}
			outputBytes(cmd, out)
		default:
			lines := make([]string, len(res))
			for i, row := range res {
				lines[i] = row.Path
				if row.IsDir {
					lines[i] += string(filepath.Separator)
				}
			}
			outputString(cmd, strings.Join(lines, "\n"))
		}
		return nil
	}}
	cmd.Flags().String("dir", "", "Directory to search (default: current directory)")
	cmd.Flags().Bool("dirs", false, "Include directories in the result")
	cmd.Flags().Int("limit", 0, "Maximum paths reported (0: package default)")
	cmd.Flags().Bool("refs", false, "Include captured reference trees")
	cmd.Flags().Bool("no-ignore", false, "Accepted for compatibility; the raw tree is searched")
	return cmd
}

//nolint:gocognit // Search option validation and output modes stay adjacent to their shared search call.
func newGrepCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "grep <pattern>", Short: "Search file contents", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		before, after := getIntFlag(cmd, "before", false), getIntFlag(cmd, "after", false)
		if context := getIntFlag(cmd, "context", false); context > 0 {
			if !cmd.Flags().Changed("before") {
				before = context
			}
			if !cmd.Flags().Changed("after") {
				after = context
			}
		}
		var skip []string
		if !getBoolFlag(cmd, "refs", false) {
			skip = nil
		} else {
			skip = search.DefaultSkipPathsNoRefs
		}
		res, err := search.Grep(search.GrepOptions{Root: getStringFlag(cmd, "dir", false), Path: getStringFlag(cmd, "path", false), Pattern: args[0], Include: getStringFlag(cmd, "include", false), Exclude: getStringFlag(cmd, "exclude", false), SkipPaths: skip, Max: getIntFlag(cmd, "limit", false), MaxCountPerFile: getIntFlag(cmd, "max-count", false), CaseInsensitive: getBoolFlag(cmd, "ignore-case", false), Before: before, After: after, FilesWithMatches: getBoolFlag(cmd, "files-with-matches", false), CountOnly: getBoolFlag(cmd, "count", false)})
		if err != nil {
			return err
		}
		if res.Count != nil {
			usage.Hits(*res.Count)
		} else {
			usage.Hits(len(res.Matches))
		}
		switch getFormat(cmd) {
		case fmtJSON:
			out, err := json.MarshalIndent(res, "", "  ")
			if err != nil {
				return err
			}
			outputBytes(cmd, out)
		case fmtYAML:
			out, err := yaml.Marshal(res)
			if err != nil {
				return err
			}
			outputBytes(cmd, out)
		default:
			if res.Count != nil {
				return outputLineCountToolbox(cmd, *res.Count)
			}
			if len(res.Paths) > 0 {
				outputString(cmd, strings.Join(res.Paths, "\n")+"\n")
				return nil
			}
			lines := make([]string, 0, len(res.Matches))
			for _, match := range res.Matches {
				for _, contextLine := range match.Before {
					lines = append(lines, fmt.Sprintf("%s-%d-%s", match.Path, contextLine.Line, contextLine.Text))
				}
				lines = append(lines, fmt.Sprintf("%s:%d:%s", match.Path, match.Line, match.Text))
				for _, contextLine := range match.After {
					lines = append(lines, fmt.Sprintf("%s-%d-%s", match.Path, contextLine.Line, contextLine.Text))
				}
			}
			if len(lines) > 0 {
				outputString(cmd, strings.Join(lines, "\n")+"\n")
			}
		}
		return nil
	}}
	cmd.Flags().String("dir", "", "Directory to search")
	cmd.Flags().String("path", "", "Search exactly one file")
	cmd.Flags().String("include", "", "Only search paths matching this glob")
	cmd.Flags().String("exclude", "", "Skip paths matching this glob")
	cmd.Flags().Int("limit", 0, "Maximum matches reported overall")
	cmd.Flags().Int("max-count", 0, "Maximum matches per file")
	cmd.Flags().BoolP("ignore-case", "i", false, "Case-insensitive match")
	cmd.Flags().IntP("after", "A", 0, "Print N lines after each match")
	cmd.Flags().IntP("before", "B", 0, "Print N lines before each match")
	cmd.Flags().IntP("context", "C", 0, "Print N lines before and after each match")
	cmd.Flags().BoolP("files-with-matches", "l", false, "Print matching file paths only")
	cmd.Flags().BoolP("count", "c", false, "Print matching line count")
	cmd.Flags().Bool("refs", false, "Include captured reference trees")
	cmd.Flags().Bool("no-ignore", false, "Accepted for compatibility; the raw tree is searched")
	return cmd
}

func newListCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "ls", Short: "List a filesystem directory", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		var skip []string
		if !getBoolFlag(cmd, "refs", false) {
			skip = nil
		} else {
			skip = search.DefaultSkipPathsNoRefs
		}
		res, err := search.List(search.ListOptions{Root: getStringFlag(cmd, "dir", false), Depth: getIntFlag(cmd, "depth", false), Max: getIntFlag(cmd, "limit", false), Stat: getBoolFlag(cmd, "stat", false), SkipPaths: skip})
		if err != nil {
			return err
		}
		usage.Hits(len(res.Entries))
		switch getFormat(cmd) {
		case fmtJSON:
			out, err := json.MarshalIndent(res, "", "  ")
			if err != nil {
				return err
			}
			outputBytes(cmd, append(out, '\n'))
		case fmtYAML:
			out, err := yaml.Marshal(res)
			if err != nil {
				return err
			}
			outputBytes(cmd, out)
		default:
			lines := make([]string, len(res.Entries))
			for i, row := range res.Entries {
				kind := "f"
				if row.Dir {
					kind = "d"
				}
				lines[i] = kind + "  " + row.Path
			}
			if len(lines) > 0 {
				outputString(cmd, strings.Join(lines, "\n")+"\n")
			}
		}
		return nil
	}}
	cmd.Flags().String("dir", "", "Directory to list")
	cmd.Flags().Int("depth", 1, "How many levels below --dir to list")
	cmd.Flags().Bool("stat", false, "Add size and modification time")
	cmd.Flags().Int("limit", 0, "Maximum entries reported")
	cmd.Flags().Bool("refs", false, "Include captured reference trees")
	return cmd
}
