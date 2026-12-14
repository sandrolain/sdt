package cmd

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// contextCloseCmd closes a document in one step: it sets the terminal
// `completed` status, refuses when the derived state disagrees (unfinished
// children or an unfinished task) unless --allow-unfinished records an explicit
// override, cascades the completion to the parents, and records the crystallized
// closeout of a plan (or of one stream of a split plan) in the worklog. It is the
// close verb; `status set` stays the generic setter for every other value.

var contextCloseCmd = &cobra.Command{
	Use:   "close <doc-ref>",
	Short: "Close a document in one step (task → plan → analysis)",
	Long: `Set a document to its terminal ` + "`completed`" + ` status in one step and cascade the
completion to its parents. It refuses when the derived state disagrees
(unfinished children, or an unfinished task checklist) unless
` + "`--allow-unfinished`" + ` is given together with ` + "`--reason`" + `, which records the
override in the document body.

Closing a plan also writes its crystallized closeout in the worklog directory: the
checklist states, the ` + "`## Review`" + ` verdicts (findings included) and the gate result
are generated from the ledger, while the fields only the author knows can be
recorded in the same invocation with ` + "`--files`" + `, ` + "`--decisions`" + `, ` + "`--lessons`" + `,
` + "`--signal`" + `, ` + "`--deviations`" + ` and ` + "`--acceptance`" + `, so the worklog needs no hand edit. Remaining scope is derived from the analysis objectives. A field left
out keeps its marker; a rerun regenerates the derived part and keeps what the
author wrote.
Pass --expected-revision with the full SHA-256 from
` + "`sdtx sha256 --file <path> --hex`" + ` to refuse a stale close.

Supported kinds: tasks, plan, analysis.

Exit: 0 closed, 1 failed, 4 unfinished — a refusal is a decision for the caller,
so it prints the open items and the two commands that resolve them instead of
reporting a failure (see 'sdt --help' for the exit vocabulary).

Examples:
  sdt context close context/tasks/<task-file>.md
  sdt context close plan/<plan-file>
  sdt context close plan/<plan-file> --allow-unfinished --reason "shipping the remainder separately"`,
	Args: cobra.MaximumNArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		doc, err := resolveContextDoc(cmd, args)
		exitWithContextMutationError(cmd, err)
		allow := getBoolFlag(cmd, "allow-unfinished", false)
		reason := strings.TrimSpace(getStringFlag(cmd, "reason", false))
		entry, err := closeDocument(cmd, doc, allow, reason, closeoutFieldFlags(cmd))
		var refusal *closeRefusal
		if errors.As(err, &refusal) {
			exitWithDecision(cmd, "unfinished", closeRefusalOptions(doc, refusal.why))
			return
		}
		exitWithError(cmd, err)
		outputString(cmd, "ok\n")
		if entry != "" {
			outputString(cmd, "closeout: "+entry+"\n")
			if slots := closeoutRemainingSlots(entry, closeoutSlug(doc.Path)); len(slots) > 0 {
				outputString(cmd, "closeout slots to fill: "+strings.Join(slots, ", ")+"\n")
			} else {
				outputString(cmd, "closeout slots to fill: none\n")
			}
		}
		if doc.Type.kind == ctxTypePlan {
			lesson, readErr := closeoutLessonValue(entry, closeoutSlug(doc.Path))
			exitWithError(cmd, readErr)
			if closeoutHasReusableLesson(lesson) {
				//#nosec G304 -- the document was resolved by the caller
				data, readErr := os.ReadFile(doc.Path)
				exitWithError(cmd, readErr)
				outputString(cmd, "self-assessment: "+planSelfAssessmentInvocation(doc.Path, string(data))+"\n")
			}
		}
		// The workflow ends here for the register too: the ids this document and the
		// chain it completed carry are marked done, and the ids that changed are named
		// so a reader sees the obligation settle.
		paths := []string{doc.Path}
		for _, change := range cascadeAfterWrite(cmd, doc.Path) {
			paths = append(paths, change.Path)
		}
		if closed := closeTodosFor(cmd, paths); len(closed) > 0 {
			outputString(cmd, "todos closed: "+strings.Join(closed, ", ")+"\n")
		}
	},
}

// planSelfAssessmentInvocation renders the `sdt context new` command for a
// self-assessment note when the closeout records a reusable lesson. It is printed
// and never run: the note's judgement is authored, and the close only knows the
// plan's title, slug, objective and agent.
func planSelfAssessmentInvocation(path, content string) string {
	slug := planSlugFromPath(path)
	title := frontmatterScalar(content, "title")
	if title == "" {
		title = slug
	}
	args := []string{
		"sdt context new",
		"--type notes",
		"--title " + strconv.Quote(title+" — workflow self-assessment"),
		"--slug " + slug + "-workflow-self-assessment",
		"--note-type self-assessment",
	}
	if agent := frontmatterScalar(content, "agent"); agent != "" {
		args = append(args, "--agent "+agent)
	}
	if objective := frontmatterScalar(content, "objective"); objective != "" {
		args = append(args, "--objective "+objective)
	}
	args = append(args, "--source plan/"+strings.TrimSuffix(filepath.Base(path), ".md"), "--summary "+strconv.Quote("<one line>"))
	return strings.Join(args, " ")
}

func closeoutHasReusableLesson(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	return value != "" && !strings.HasPrefix(value, "none") && !strings.HasPrefix(value, "no reusable lesson")
}

// frontmatterScalar is frontmatterField without the YAML quoting: the frontmatter
// reader returns the raw token, so a quoted title would otherwise be quoted
// twice in the printed command.
func frontmatterScalar(content, key string) string {
	v := frontmatterField(content, key)
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		if unq, err := strconv.Unquote(v); err == nil {
			return unq
		}
	}
	return v
}

// planSlugFromPath drops the dated prefix (`YYYYMMDD-HHMMSS-`) and the `.md`
// suffix, which is the slug a plan's note is named after.
func planSlugFromPath(path string) string {
	base := strings.TrimSuffix(filepath.Base(path), ".md")
	if len(base) > 16 && base[8] == '-' && base[15] == '-' {
		return base[16:]
	}
	return base
}

// closeDocument writes a document's terminal status, recording an explicit
// override note when the derived state disagrees, then records the closeout when
// the document is a plan or a stream of one. It is the one implementation behind
// `context close` and `status set` with a terminal value and a `--reason`, so the
// two cannot drift.
func closeDocument(cmd *cobra.Command, doc ctxResolvedDoc, allow bool, reason string, closeout map[string]string) (string, error) {
	terminal := closeTerminalStatus(doc.Type)
	if terminal == "" {
		return "", fmt.Errorf("type %s cannot be closed", ctxKindLabel(doc.Type))
	}
	if !allow {
		if _, why := derivedCompletionBlock(doc.Path); why != "" {
			return "", &closeRefusal{why: why}
		}
	} else if reason == "" {
		return "", errors.New("--reason is required when the derived state disagrees")
	}
	//#nosec G304 -- user work file
	data, err := os.ReadFile(doc.Path)
	if err != nil {
		return "", err
	}
	expectedRevision, err := contextExpectedRevision(cmd)
	if err != nil {
		return "", err
	}
	content := string(data)
	if allow {
		content = appendCloseNote(content, reason)
	}
	content, _ = setFrontmatterFields(content, ctxStatusSetPatches(doc.Type, terminal))
	if ctxUIDEligibleKind(doc.Type.kind) {
		if stamped, ok := stampUIDMissing(content); ok {
			content = stamped
		}
	}
	content = stampProvenance(content, cmd)
	if err := guardedContextDocWrite(doc.Path, data, content, expectedRevision); err != nil {
		return "", err
	}
	entry, err := closeoutWrite(doc, closeout)
	if err != nil {
		// The status is already written: say the record failed rather than
		// pretending the close produced one.
		return "", fmt.Errorf("%s is closed, but the closeout could not be recorded: %w", ctxKindLabel(doc.Type), err)
	}
	return entry, nil
}

// closeRefusal is the close's "not yet" answer: the derived state says work is
// left, which is a decision for the caller (exit 4), not a failure of the
// command (exit 1). The decision carries the two ways forward.
type closeRefusal struct {
	why string
}

// Error says what the refusal is, for the paths that report it as an error.
func (e *closeRefusal) Error() string {
	return "cannot close the document: " + e.why
}

// closeRefusalOptions renders the exit-4 options: what is unfinished, then the
// two commands that resolve it. A caller that only reads the exit code knows to
// ask; a caller that reads stderr knows what to run.
func closeRefusalOptions(doc ctxResolvedDoc, why string) []string {
	ref := strings.TrimPrefix(doc.Path, "context/")
	opts := []string{"unfinished: " + why}
	for _, item := range closeUnfinishedItems(doc.Path) {
		opts = append(opts, "open: "+item)
	}
	return append(opts,
		"finish it: sdt context resume "+ref,
		"or close anyway: sdt context close "+ref+" --allow-unfinished --reason \"<why>\"",
	)
}

// closeUnfinishedItems lists the open checklist items of a document, so a
// refusal names the work instead of only its derived status. It reads the work
// part only: a `## Review` or `## Deviations` item is a record, not work.
func closeUnfinishedItems(path string) []string {
	data, err := os.ReadFile(path) //#nosec G304 -- a document resolved by the caller
	if err != nil {
		return nil
	}
	var items []string
	for _, line := range strings.Split(taskWorkContent(string(data)), "\n") {
		m := ctxTaskLineRegexp.FindStringSubmatch(line)
		if m == nil || m[1] == "x" || m[1] == "!" {
			continue
		}
		items = append(items, strings.TrimSpace(line))
		if len(items) == 6 {
			return append(items, "…")
		}
	}
	return items
}

// closeTerminalStatus returns the terminal status `close` writes for a kind, or
// "" when the kind has no one-step close.

func closeTerminalStatus(t ctxDocType) string {
	switch t.kind {
	case ctxTypeTasks, ctxTypePlan, ctxTypeAnalysis:
		return taskFileStatusCompleted
	}
	return ""
}

// appendCloseNote records a `--allow-unfinished` override in the body so an
// early close is never silent.

func appendCloseNote(content, reason string) string {
	note := "> Closed with `--allow-unfinished` (" + contextNow().UTC().Format("2006-01-02") + "): " + reason
	return strings.TrimRight(content, "\n") + "\n\n" + note + "\n"
}
