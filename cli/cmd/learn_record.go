package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/learn"
)

// ── sdt learn record (the only writer) ────────────────────────────────────────
//
// Everything else in the lane is a report. This verb writes the learner state and
// only when it is called explicitly: a checked answer, a taught lesson or a
// review never writes as a side effect. It also owns the ceiling that keeps the
// state honest — a first assessment cannot claim the top level, so one good answer
// never becomes mastery.

// learnRecordResult is what one explicit call wrote.
type learnRecordResult struct {
	Concept        string   `json:"concept,omitempty" yaml:"concept,omitempty"`
	Understanding  string   `json:"understanding,omitempty" yaml:"understanding,omitempty"`
	Basis          string   `json:"basis,omitempty" yaml:"basis,omitempty"`
	Item           string   `json:"item,omitempty" yaml:"item,omitempty"`
	Grade          string   `json:"grade,omitempty" yaml:"grade,omitempty"`
	Hint           int      `json:"hint,omitempty" yaml:"hint,omitempty"`
	Kind           string   `json:"misconception_kind,omitempty" yaml:"misconception_kind,omitempty"`
	ConfusedWith   []string `json:"confused_with,omitempty" yaml:"confused_with,omitempty"`
	NextReview     string   `json:"next_review,omitempty" yaml:"next_review,omitempty"`
	ScheduleReason string   `json:"schedule_reason,omitempty" yaml:"schedule_reason,omitempty"`
	Created        bool     `json:"created,omitempty" yaml:"created,omitempty"`
	Profile        bool     `json:"profile,omitempty" yaml:"profile,omitempty"`
	Goals          int      `json:"goals,omitempty" yaml:"goals,omitempty"`
	GoalStatus     string   `json:"goal_status,omitempty" yaml:"goal_status,omitempty"`
	Session        string   `json:"session,omitempty" yaml:"session,omitempty"`
	Path           string   `json:"path" yaml:"path"`
}

// learnRecordGrade is the graded-answer input of one record call.
type learnRecordGrade struct {
	Grade    string
	Item     string
	Hint     int
	Response string
}

var learnRecordCmd = &cobra.Command{
	Use:   "record",
	Short: "Record an assessment, a goal or a session in the learner state (the only writer)",
	Long: `Append or update the learner state — on an explicit call, never as a side effect.

WHEN — the learner demonstrated, applied or recalled a concept; a goal was declared;
a session ended.
WHEN NOT — you are about to check an answer: the check is read-only, and only what
you decide afterwards is recorded here.

RETURNS — what was written to context/learning/learner.yaml. A response that gets a
certain deterministic verdict must match ` + "`--grade`" + ` or the call fails with the verdict
and rule. Matching responses are evaluated as deterministic; a free-text answer the
item's rule cannot decide is ungradable and needs a rubric judgement. A blank response or
ungradable verdict records a manual judgement with inferred basis. ` + "`--basis observed`" + `
is allowed only for a matching deterministic verdict; a judged grade is inferred.
Empty basis means inferred; any other value fails. An unknown concept fails.

A graded call (` + "`--grade --item`" + `) is the only way an assessment is written,
because it is the only one that carries the attempt and the date: the grade sets the
standing (` + "`incorrect`" + ` → weak, ` + "`partially_correct`" + ` → partial,
` + "`correct`" + ` → partial, or solid only after an earlier demonstration), ` + "`--hint`" + `
caps it at partial when above 0, and the review date is computed with its reason
(` + "`failure`" + ` 1d, ` + "`correct_but_hesitant`" + ` 3d, ` + "`independent_success`" + ` 7d,
` + "`transfer_success`" + ` 14d, ` + "`durable_success`" + ` 30d) unless ` + "`--next-review`" + `
names one. ` + "`ungradable`" + ` writes nothing and exits 4, and so does a bank whose
` + "`key_hash`" + ` or ` + "`hash`" + ` no longer agrees with its row: one condition, one code. A call with no grade
records exposure — the record, its evidence, its misconception — and leaves the
standing untouched.

EXAMPLE — sdt learn record --concept architecture/four-key-metrics --item fkm-3 --grade correct --hint 0
          sdt learn record --concept backend/auth --evidence refs/auth.md@abcd1234:9-10 --basis observed
          sdt learn record --profile "a learner" --since 2026-10-13
          sdt learn record --concept backend/auth --session --covered backend-auth`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, _ []string) {
		wikiID := strings.TrimSpace(getStringFlag(cmd, "concept", false))
		gradeValue := strings.TrimSpace(getStringFlag(cmd, "grade", false))
		itemID := strings.TrimSpace(getStringFlag(cmd, "item", false))
		response := getStringFlag(cmd, "response", false)
		hint := getIntFlag(cmd, "hint", false)
		goalArgs := getStringArrayFlag(cmd, "goal", false)
		goalStatus := strings.TrimSpace(getStringFlag(cmd, "goal-status", false))
		goalAudience := strings.TrimSpace(getStringFlag(cmd, "goal-audience", false))
		kindValue := strings.TrimSpace(getStringFlag(cmd, "misconception-kind", false))
		confusedWith := getStringArrayFlag(cmd, "confused-with", false)
		profile := strings.TrimSpace(getStringFlag(cmd, "profile", false))
		session := getBoolFlag(cmd, "session", false)

		if wikiID == "" && len(goalArgs) == 0 && profile == "" && !session {
			exitWithError(cmd, fmt.Errorf("nothing to record: pass --concept, --goal, --profile or --session"))
			return
		}
		if err := learnRecordCheckGrade(gradeValue, itemID, hint, wikiID, response); err != nil {
			exitWithError(cmd, err)
			return
		}
		if err := learnRecordCheckTyped(wikiID, kindValue, confusedWith); err != nil {
			exitWithError(cmd, err)
			return
		}
		if err := learnRecordCheckGoal(goalStatus, goalAudience, goalArgs); err != nil {
			exitWithError(cmd, err)
			return
		}
		if gradeValue == learn.GradeUngradable {
			learnExitWith(fmt.Errorf("grade %q writes nothing: the item has no deterministic key", gradeValue), 4)
			return
		}

		st := loadLearnState(cmd)
		bld := loadLearnWiki(cmd)
		now := contextNow().UTC()
		result := learnRecordResult{Path: learn.Path(".")}

		if profile != "" {
			st.Profile.Name = profile
			if since := strings.TrimSpace(getStringFlag(cmd, "since", false)); since != "" {
				st.Profile.Since = since
			}
			if st.Profile.Since == "" {
				st.Profile.Since = now.Format(learn.DateLayout)
			}
			result.Profile = true
		}

		for _, g := range goalArgs {
			if err := learnRecordAddGoal(st, g, goalStatus, goalAudience, now); err != nil {
				exitWithError(cmd, err)
				return
			}
			result.Goals++
		}
		result.GoalStatus = goalStatus

		if wikiID != "" {
			page := bld.Resolve(wikiID)
			if page == nil {
				exitWithError(cmd, fmt.Errorf("no wiki page matches the concept %q: "+
					"a learner record anchors to a page, never to recall", wikiID))
				return
			}
			grade := learnRecordGrade{Grade: gradeValue, Item: itemID, Hint: hint, Response: response}
			rec, created, err := learnRecordAssess(st, bld, page, grade, cmd, now)
			if err != nil {
				if errors.Is(err, errLearnBankNotCurrent) {
					learnExitWith(err, 4)
					return
				}
				exitWithError(cmd, err)
				return
			}
			result.Concept, result.Created = rec.ID, created
			if rec.LastAssessed != nil {
				result.Understanding, result.Basis = rec.LastAssessed.Understanding, rec.LastAssessed.Basis
			}
			result.Item, result.Grade, result.Hint = itemID, gradeValue, hint
			result.Kind, result.ConfusedWith = rec.MisconceptionKind, rec.ConfusedWith
			result.NextReview, result.ScheduleReason = rec.NextReview, rec.ScheduleReason
		}

		if session {
			entry, err := learnRecordSession(st, cmd, now)
			if err != nil {
				exitWithError(cmd, err)
				return
			}
			result.Session = entry.At
		}

		if st.Version == 0 {
			st.Version = learn.Version
		}
		if err := learn.Save(".", st); err != nil {
			exitWithError(cmd, err)
			return
		}
		learnEmit(cmd, result, func() {
			if result.Profile {
				outputString(cmd, fmt.Sprintf("profile: %s (since %s)\n", st.Profile.Name, st.Profile.Since))
			}
			for range result.Goals {
				line := "goal: recorded"
				if result.GoalStatus != "" {
					line += " (" + result.GoalStatus + ")"
				}
				outputString(cmd, line+"\n")
			}
			if result.Concept != "" {
				verb := "updated"
				if result.Created {
					verb = statusCreated
				}
				if result.Understanding == "" {
					outputString(cmd, fmt.Sprintf("concept: %s (%s, no assessment)\n",
						result.Concept, verb))
				} else {
					outputString(cmd, fmt.Sprintf("concept: %s (%s, %s, basis %s)\n",
						result.Concept, verb, result.Understanding, result.Basis))
				}
				if result.Grade != "" {
					outputString(cmd, fmt.Sprintf("  grade: %s on %s, hint %d\n",
						result.Grade, result.Item, result.Hint))
				}
				if result.Kind != "" {
					outputString(cmd, "  misconception: "+result.Kind+"\n")
				}
				if len(result.ConfusedWith) > 0 {
					outputString(cmd, "  confused with: "+strings.Join(result.ConfusedWith, ", ")+"\n")
				}
				if result.NextReview != "" {
					line := "  next review: " + result.NextReview
					if result.ScheduleReason != "" {
						line += " (" + result.ScheduleReason + ")"
					}
					outputString(cmd, line+"\n")
				}
			}
			if result.Session != "" {
				outputString(cmd, "session: appended at "+result.Session+"\n")
			}
			outputString(cmd, "written: "+result.Path+"\n")
		})
	},
}

// learnRecordCheckTyped refuses a typed misconception on a call that has no
// concept, and a kind the vocabulary does not name: the kind and the relation
// describe one concept record and must be countable.
func learnRecordCheckTyped(concept, kind string, confused []string) error {
	if concept == "" {
		if kind != "" {
			return fmt.Errorf("--misconception-kind belongs to a concept: pass --concept <wiki-id>")
		}
		if len(confused) > 0 {
			return fmt.Errorf("--confused-with belongs to a concept: pass --concept <wiki-id>")
		}
		return nil
	}
	if kind != "" && !learn.KnownMisconceptionKind(kind) {
		return fmt.Errorf("--misconception-kind %q is not a known kind (%s)",
			kind, strings.Join(learn.MisconceptionKinds(), ", "))
	}
	return nil
}

// learnRecordCheckGoal refuses a goal attribute on a call that declares no goal,
// and a status the lifecycle does not name.
func learnRecordCheckGoal(status, audience string, goals []string) error {
	if status != "" && !learn.KnownGoalStatus(status) {
		return fmt.Errorf("--goal-status %q is not a known status (%s)",
			status, strings.Join(learn.GoalStatuses(), ", "))
	}
	if len(goals) > 0 {
		return nil
	}
	if status != "" {
		return fmt.Errorf("--goal-status belongs to a goal: pass --goal \"<wiki-id>=<outcome>\"")
	}
	if audience != "" {
		return fmt.Errorf("--goal-audience belongs to a goal: pass --goal \"<wiki-id>=<outcome>\"")
	}
	return nil
}

// learnRecordCheckGrade refuses a graded call that cannot be applied: an item
// belongs to a graded answer, and a hint rung without a grade has nothing to cap.
func learnRecordCheckGrade(grade, item string, hint int, concept, response string) error {
	if item != "" && grade == "" {
		return fmt.Errorf("--item belongs to a graded answer: pass --grade %s",
			strings.Join(learn.Grades(), "|"))
	}
	if hint < 0 {
		return fmt.Errorf("--hint cannot be negative")
	}
	if hint > 0 && grade == "" {
		return fmt.Errorf("--hint belongs to a graded answer: pass --grade")
	}
	if grade == "" {
		if response != "" {
			return fmt.Errorf("--response belongs to a graded attempt: pass --grade and --item")
		}
		return nil
	}
	if !learn.KnownGrade(grade) {
		return fmt.Errorf("--grade %q is not a known grade (%s)", grade, strings.Join(learn.Grades(), ", "))
	}
	if concept == "" {
		return fmt.Errorf("--grade belongs to a concept: pass --concept <wiki-id>")
	}
	if item == "" {
		return fmt.Errorf("--grade belongs to an item: pass --item <id> from the concept's assessment (`## Items`)")
	}
	return nil
}

// learnUnderstandingFor maps a grade to the standing it may claim. The ceiling is
// the point: a correct answer that needed a hint is at most partial, and a first
// answer is never solid, so one answer never implies mastery.
func learnUnderstandingFor(grade string, hint int, durableEvidence bool) string {
	switch grade {
	case learn.GradeIncorrect:
		return learn.UnderstandingWeak
	case learn.GradePartiallyCorrect:
		return learn.UnderstandingPartial
	case learn.GradeCorrect:
		if hint > 0 || !durableEvidence {
			return learn.UnderstandingPartial
		}
		return learn.UnderstandingSolid
	default:
		return ""
	}
}

// learnRecordBasis resolves --basis. Only the two values of learn.Basis are
// accepted: an unknown value is an error, not a silent downgrade to inferred.
func learnRecordBasis(value string) (string, error) {
	switch strings.TrimSpace(value) {
	case "", learn.BasisInferred:
		return learn.BasisInferred, nil
	case learn.BasisObserved:
		return learn.BasisObserved, nil
	}
	return "", fmt.Errorf("--basis must be %s or %s, got %q", learn.BasisObserved, learn.BasisInferred, value)
}

// learnRecordAssess upserts the concept record and stamps the assessment. An
// assessment comes from a graded answer alone: the grade sets the standing —
// capped at partial on a first or hinted answer, so one answer never implies
// mastery — and additionally stores the attempt, the hint rung and the
// reason-coded review date. A call with no grade records the concept and its
// evidence and leaves the standing untouched.
func learnRecordAssess(st *learn.State, bld *contextwiki.Builder, p *contextwiki.Page,
	grade learnRecordGrade, cmd *cobra.Command, now time.Time) (*learn.Concept, bool, error) {

	rec := learnRecord(st, p.ID)
	created := rec == nil
	if created {
		rec = &learn.Concept{ID: learn.ConceptID(p.ID), Wiki: p.ID}
	}
	basis, err := learnRecordBasis(getStringFlag(cmd, "basis", false))
	if err != nil {
		return nil, false, err
	}
	if grade.Grade != "" {
		if err := learnRecordGradeAttempt(rec, bld, p, grade, cmd, now, basis); err != nil {
			return nil, false, err
		}
	}
	if prereq := getStringArrayFlag(cmd, "prerequisite", false); len(prereq) > 0 {
		rec.Prerequisites = append([]string(nil), prereq...)
	} else if len(rec.Prerequisites) == 0 {
		rec.Prerequisites = learnPrerequisiteIDs(bld, p)
	}
	for _, loc := range getStringArrayFlag(cmd, "evidence", false) {
		rec.Evidence = learnEvidenceAdd(rec.Evidence, loc)
	}
	// The page's own sources are the record's anchor; explicit locators extend them.
	for _, src := range p.Sources {
		rec.Evidence = learnEvidenceAdd(rec.Evidence, src)
	}
	if m := strings.TrimSpace(getStringFlag(cmd, "misconception", false)); m != "" {
		rec.Misconception = m
	}
	if kind := strings.TrimSpace(getStringFlag(cmd, "misconception-kind", false)); kind != "" {
		rec.MisconceptionKind = kind
	}
	if confused := getStringArrayFlag(cmd, "confused-with", false); len(confused) > 0 {
		ids, err := learnConfusedWithIDs(bld, p.ID, confused)
		if err != nil {
			return nil, false, err
		}
		rec.ConfusedWith = learnEvidenceAdd(rec.ConfusedWith, ids...)
		sort.Strings(rec.ConfusedWith)
	}
	if nr := strings.TrimSpace(getStringFlag(cmd, "next-review", false)); nr != "" {
		rec.NextReview = nr
	}
	// Keep the slice element in sync with the upserted record.
	for i := range st.Concepts {
		if st.Concepts[i].ID == rec.ID {
			st.Concepts[i] = *rec
			return rec, created, nil
		}
	}
	st.Concepts = append(st.Concepts, *rec)
	return rec, created, nil
}

func learnRecordGradeAttempt(rec *learn.Concept, bld *contextwiki.Builder, p *contextwiki.Page,
	grade learnRecordGrade, cmd *cobra.Command, now time.Time, basis string) error {
	item, ok := learnLessonItemByID(p.ID, grade.Item)
	if !ok {
		return fmt.Errorf("concept %q has no item %q in its assessment: an attempt cites an item, never a guess", p.ID, grade.Item)
	}
	if learnItemKeyStale(item) {
		return learnRefuseBank(fmt.Errorf("%s: item %q carries a key_hash that disagrees with its row (stored %s, row %s); re-freeze it before recording an attempt",
			learnAssessmentPath(p.ID), item.ID, item.KeyHash, item.KeyDigest))
	}
	if outcome, live := learnItemClaimVerdict(bld, p.ID, item); outcome == learnClaimStale || outcome == learnClaimBroken {
		return learnRefuseBank(learnClaimRefused(p.ID, item, outcome, live, "recording an attempt"))
	}
	verdict := learn.Answer{Grade: learn.GradeUngradable}
	if strings.TrimSpace(grade.Response) != "" {
		verdict = learnGradeItem(item, grade.Response)
		if verdict.Grade != learn.GradeUngradable && verdict.Grade != grade.Grade {
			return fmt.Errorf("recorded grade %q contradicts grader verdict %q (rule %s)", grade.Grade, verdict.Grade, verdict.Rule)
		}
	}
	if verdict.Grade == learn.GradeUngradable && basis == learn.BasisObserved {
		return fmt.Errorf("a judged grade is inferred; --basis observed requires a certain matching grader verdict")
	}
	if verdict.Grade == learn.GradeUngradable {
		basis = learn.BasisInferred
	}
	attempt := learn.Attempt{
		At: now.Format(learn.TimeLayout), Item: grade.Item, Type: item.Type,
		Grade: grade.Grade, Hint: grade.Hint, Basis: basis, Response: grade.Response,
		KeyHash: item.KeyDigest, ClaimHash: item.Hash,
		ObjectiveHash: learnObjectiveHash(learningMetadataForConcept(p.ID).Objectives, item.Objective),
	}
	if verdict.Grade == learn.GradeUngradable {
		attempt.Evaluator, attempt.Rule, attempt.Basis = "manual", learn.RuleManual, learn.BasisInferred
	} else {
		attempt.Evaluator, attempt.Rule = "deterministic", verdict.Rule
	}
	learnAppendAttempt(rec, attempt)
	durable := learnHasDistinctRetrievalAndTransfer(p.ID, rec.Attempts, attempt)
	rec.HintLevel = grade.Hint
	if nr := strings.TrimSpace(getStringFlag(cmd, "next-review", false)); nr != "" {
		rec.NextReview, rec.ScheduleReason = nr, ""
	} else {
		days, reason := learn.ScheduleWithEvidence(grade.Grade, grade.Hint, item.Type, rec.ScheduleReason, durable)
		rec.NextReview, rec.ScheduleReason = learn.ScheduleDate(now, days), reason
	}
	rec.LastAssessed = &learn.Assessment{
		At: now.Format(learn.TimeLayout), Basis: basis,
		Understanding: learnUnderstandingFor(grade.Grade, grade.Hint, durable),
	}
	return nil
}

// learnHasDistinctRetrievalAndTransfer requires two current, unhinted answers on
// distinct items bound to the same objective: one recall/diagnose/apply and one
// transfer. Historical attempts from a changed key, claim or objective do not
// count toward current standing.
func learnHasDistinctRetrievalAndTransfer(concept string, attempts []learn.Attempt, current learn.Attempt) bool {
	if current.Grade != learn.GradeCorrect || current.Hint != 0 || current.Item == "" || current.ObjectiveHash == "" {
		return false
	}
	currentTransfer := current.Type == learn.ItemTypeTransfer
	currentRetrieval := current.Type == learn.ItemTypeRecall || current.Type == learn.ItemTypeDiagnose || current.Type == learn.ItemTypeApply
	if !currentTransfer && !currentRetrieval {
		return false
	}
	for _, prior := range attempts {
		if prior.Item == current.Item || prior.Grade != learn.GradeCorrect || prior.Hint != 0 ||
			prior.ObjectiveHash != current.ObjectiveHash || prior.KeyHash == "" {
			continue
		}
		item, ok := learnLessonItemByID(concept, prior.Item)
		if !ok || learnItemKeyStale(item) || prior.KeyHash != item.KeyDigest || prior.ClaimHash != item.Hash ||
			prior.ObjectiveHash != learnObjectiveHash(learningMetadataForConcept(concept).Objectives, item.Objective) {
			continue
		}
		priorTransfer := prior.Type == learn.ItemTypeTransfer
		priorRetrieval := prior.Type == learn.ItemTypeRecall || prior.Type == learn.ItemTypeDiagnose || prior.Type == learn.ItemTypeApply
		if (currentTransfer && priorRetrieval) || (currentRetrieval && priorTransfer) {
			return true
		}
	}
	return false
}

func learnAppendAttempt(concept *learn.Concept, attempt learn.Attempt) {
	if len(concept.Attempts) == 0 && concept.LastAttempt != nil {
		concept.Attempts = append(concept.Attempts, *concept.LastAttempt)
	}
	concept.Attempts = append(concept.Attempts, attempt)
	concept.LastAttempt = &concept.Attempts[len(concept.Attempts)-1]
}

func learnObjectiveHash(objectives []string, index int) string {
	if index < 1 || index > len(objectives) {
		return ""
	}
	digest := sha256.Sum256([]byte(strings.TrimSpace(objectives[index-1])))
	return hex.EncodeToString(digest[:])
}

// learnEvidenceAdd appends locators, skipping blanks and repeats, so a repeated
// record extends the evidence instead of growing a duplicate list.
func learnEvidenceAdd(dst []string, add ...string) []string {
	for _, raw := range add {
		e := strings.TrimSpace(raw)
		if e == "" || slices.Contains(dst, e) {
			continue
		}
		dst = append(dst, e)
	}
	return dst
}

// learnPrerequisiteIDs returns the resolved depends_on/part_of targets of a page as
// stable record ids, sorted.
func learnPrerequisiteIDs(bld *contextwiki.Builder, p *contextwiki.Page) []string {
	ids := learnPrerequisites(bld, p)
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, learn.ConceptID(id))
	}
	sort.Strings(out)
	return out
}

// learnConfusedWithIDs resolves the pages a concept was mistaken for into concept
// record ids. A confusion names another concept, so the page must exist and it
// cannot be the concept itself.
func learnConfusedWithIDs(bld *contextwiki.Builder, id string, targets []string) ([]string, error) {
	out := make([]string, 0, len(targets))
	for _, raw := range targets {
		target := strings.TrimSpace(raw)
		if target == "" {
			continue
		}
		page := bld.Resolve(target)
		if page == nil {
			return nil, fmt.Errorf("--confused-with %q matches no wiki page: a confusion names another concept, never a guess", target)
		}
		if page.ID == id {
			return nil, fmt.Errorf("--confused-with %q is the concept itself", target)
		}
		out = append(out, learn.ConceptID(page.ID))
	}
	return out, nil
}

// learnRecordAddGoal upserts one goal from a "<wiki-id>=<outcome>" argument, and
// applies the lifecycle the same call declares: a new goal starts today and is
// open, a status of closed stamps the date it closed.
func learnRecordAddGoal(st *learn.State, arg, status, audience string, now time.Time) error {
	wikiID, outcome, ok := strings.Cut(strings.TrimSpace(arg), "=")
	if !ok || strings.TrimSpace(wikiID) == "" || strings.TrimSpace(outcome) == "" {
		return fmt.Errorf("--goal %q must be \"<wiki-id>=<outcome>\"", arg)
	}
	id := "g" + learn.ConceptID(wikiID)
	created := now.Format(learn.DateLayout)
	for i := range st.Goals {
		if st.Goals[i].ID != id && st.Goals[i].Concept != wikiID {
			continue
		}
		g := &st.Goals[i]
		g.Outcome = strings.TrimSpace(outcome)
		if audience != "" {
			g.Audience = audience
		}
		learnGoalSetStatus(g, status, created)
		return nil
	}
	goal := learn.Goal{
		ID: id, Concept: strings.TrimSpace(wikiID),
		Outcome: strings.TrimSpace(outcome), Created: created,
		Started: created, Audience: audience,
	}
	learnGoalSetStatus(&goal, status, created)
	st.Goals = append(st.Goals, goal)
	return nil
}

// learnGoalSetStatus applies a lifecycle move, leaving an empty status alone so the
// goal keeps whatever it had (a new one is open, which Save writes explicitly).
func learnGoalSetStatus(g *learn.Goal, status, today string) {
	if status == "" {
		return
	}
	g.Status = status
	if status == learn.GoalClosed {
		g.Closed = today
	}
}

// learnRecordSession appends one session-log entry. The entry's id is derived from
// its own stamp, and the entry links itself to every goal it covered: the goal's
// concept resolves to the same record id the session lists, so the relation needs
// no extra flag. Re-running the same stamp updates that entry instead of appending
// a twin.
func learnRecordSession(st *learn.State, cmd *cobra.Command, now time.Time) (learn.Session, error) {
	entry := learn.Session{At: now.Format(learn.TimeLayout), ID: learn.SessionID(now)}
	entry.Covered = getStringArrayFlag(cmd, "covered", false)
	entry.Weak = getStringArrayFlag(cmd, "weak", false)
	entry.Due = getStringArrayFlag(cmd, "due", false)
	if len(entry.Covered) == 0 {
		for i := range st.Concepts {
			if a := st.Concepts[i].LastAssessed; a != nil && a.At == entry.At {
				entry.Covered = append(entry.Covered, st.Concepts[i].ID)
			}
		}
	}
	if len(entry.Weak) == 0 {
		for i := range st.Concepts {
			c := &st.Concepts[i]
			switch {
			case strings.TrimSpace(c.Misconception) != "":
				entry.Weak = append(entry.Weak, c.ID)
			case c.LastAssessed != nil && (c.LastAssessed.Understanding == learn.UnderstandingWeak ||
				c.LastAssessed.Understanding == learn.UnderstandingPartial):
				entry.Weak = append(entry.Weak, c.ID)
			}
		}
	}
	st.Sessions, entry = learnAppendOrMergeSession(st.Sessions, entry)
	learnLinkGoalsToSession(st, entry)
	return entry, nil
}

// learnAppendOrMergeSession keeps one entry per stamp: the same second is the same
// session, so a repeated call extends its lists instead of adding a twin.
func learnAppendOrMergeSession(sessions []learn.Session, entry learn.Session) ([]learn.Session, learn.Session) {
	for i := range sessions {
		if sessions[i].At != entry.At {
			continue
		}
		existing := &sessions[i]
		existing.ID = entry.ID
		existing.Covered = learnEvidenceAdd(existing.Covered, entry.Covered...)
		existing.Weak = learnEvidenceAdd(existing.Weak, entry.Weak...)
		existing.Due = learnEvidenceAdd(existing.Due, entry.Due...)
		return sessions, *existing
	}
	return append(sessions, entry), entry
}

// learnLinkGoalsToSession records the session on every goal it covered. Re-running
// is a no-op: a goal holds each session id once.
func learnLinkGoalsToSession(st *learn.State, entry learn.Session) {
	covered := make(map[string]bool, len(entry.Covered))
	for _, id := range entry.Covered {
		covered[id] = true
	}
	for i := range st.Goals {
		g := &st.Goals[i]
		if !covered[learn.ConceptID(g.Concept)] {
			continue
		}
		g.Sessions = learnEvidenceAdd(g.Sessions, entry.ID)
	}
}

func init() {
	f := learnRecordCmd.Flags()
	f.String("concept", "", "Wiki page id of the concept being assessed")
	f.String("grade", "", "Graded answer: "+strings.Join(learn.Grades(), ", ")+" (the standing is derived from it)")
	f.String("item", "", "Item id the answer was given on (required with --grade)")
	f.String("response", "", "Complete learner response to retain with the attempt (local learner state)")
	f.Int("hint", 0, "Hint rung the answer needed, 0 for none (caps the standing)")
	f.String("basis", "", "Provenance: observed only for a certain matching grader verdict; judged grades are inferred")
	f.String("misconception", "", "Open misconception to record, as the learner stated it")
	f.String("misconception-kind", "", "Typed half of the misconception: "+strings.Join(learn.MisconceptionKinds(), ", "))
	f.StringArray("confused-with", nil, "Wiki id of the concept it was mistaken for (repeatable)")
	f.StringArray("evidence", nil, "Evidence locator backing the record (repeatable)")
	f.StringArray("prerequisite", nil, "Prerequisite record id (repeatable; defaults to the page's relations)")
	f.String("next-review", "", "Next review date (YYYY-MM-DD)")
	f.String("profile", "", "Learner name to record")
	f.String("since", "", "Learning start date (YYYY-MM-DD)")
	f.StringArray("goal", nil, "Goal as \"<wiki-id>=<outcome>\" (repeatable)")
	f.String("goal-status", "", "Goal lifecycle: "+strings.Join(learn.GoalStatuses(), ", ")+" (closed stamps the date)")
	f.String("goal-audience", "", "Who the goal's outcome is declared for")
	f.Bool("session", false, "Append a session-log entry")
	f.StringArray("covered", nil, "Concept record id covered in the session (repeatable)")
	f.StringArray("weak", nil, "Concept record id that stayed weak (repeatable)")
	f.StringArray("due", nil, "Concept record id that became due (repeatable)")
	learnCmd.AddCommand(learnRecordCmd)
}
