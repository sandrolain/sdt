// Package materialbrief validates immutable composition briefs for learning materials.
package materialbrief

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/goccy/go-yaml"
)

const SchemaVersion = "2"

var revisionPattern = regexp.MustCompile(`^[1-9][0-9]*$`)
var idSegmentPattern = regexp.MustCompile(`^[a-z0-9]+(?:[.-][a-z0-9]+)*$`)

type Brief struct {
	SchemaVersion string         `yaml:"schema_version" json:"schema_version"`
	ID            string         `yaml:"id" json:"id"`
	Revision      string         `yaml:"revision" json:"revision"`
	Title         string         `yaml:"title" json:"title"`
	Profile       *ProfileRef    `yaml:"profile,omitempty" json:"profile,omitempty"`
	Reader        *Reader        `yaml:"reader,omitempty" json:"reader,omitempty"`
	Outcome       string         `yaml:"outcome" json:"outcome"`
	ContentScope  []string       `yaml:"content_scope" json:"content_scope"`
	Forms         []string       `yaml:"forms" json:"forms"`
	Length        Length         `yaml:"length" json:"length"`
	Sources       []Source       `yaml:"sources" json:"sources"`
	Overrides     []Override     `yaml:"overrides" json:"overrides"`
	Examples      []TeachingCase `yaml:"teaching_examples" json:"teaching_examples"`
	// A claim is taught with its reason, and an exercise carries the data it uses
	// (instructions/material.md, Brief).
	Explanations []Explanation  `yaml:"explanations" json:"explanations"`
	ExerciseData []ExerciseData `yaml:"exercise_data" json:"exercise_data"`
	Quotations   []Quotation    `yaml:"quotations,omitempty" json:"quotations,omitempty"`
}

// Source kinds a brief may cite. `mechanism` and `counter_case` point at the two optional
// fields of a wiki claim: the ref is the claim's (`page#c-id`) and the version is the field's
// own digest, so a reworded field makes the brief stale without moving the claim itself.
const (
	SourceClaim       = "claim"
	SourceObjective   = "objective"
	SourceCase        = "case"
	SourceLesson      = "lesson"
	SourceMechanism   = "mechanism"
	SourceCounterCase = "counter_case"
)

// Explanation gives the reason and mechanism behind one claim of the content scope.
type Explanation struct {
	Claim  string `yaml:"claim" json:"claim"`
	Reason string `yaml:"reason" json:"reason"`
}

// Quotation is a passage the material may quote from its source: the claim it supports, the
// text without its quotation marks, and who wrote it and where (the span of the source lines).
type Quotation struct {
	Claim  string `yaml:"claim" json:"claim"`
	Quote  string `yaml:"quote" json:"quote"`
	Author string `yaml:"author" json:"author"`
	Span   string `yaml:"span" json:"span"`
}

// ExerciseData carries every value an exercise uses and the answer it expects.
type ExerciseData struct {
	Exercise string   `yaml:"exercise" json:"exercise"`
	Data     []string `yaml:"data" json:"data"`
	Expected string   `yaml:"expected" json:"expected"`
	// Source names the teaching case (a `case` source of the brief) the data and the
	// expected answer come from. It is empty only in a brief that cites no case: an
	// invented exercise, for a concept whose source gave none.
	Source string `yaml:"source,omitempty" json:"source,omitempty"`
}

type ProfileRef struct {
	ID       string `yaml:"id" json:"id"`
	Revision string `yaml:"revision" json:"revision"`
}

// Reader is a brief-local description of its intended reader, with the same fields as a
// reusable recipient profile.
type Reader struct {
	PriorKnowledge         []string `yaml:"prior_knowledge" json:"prior_knowledge"`
	TerminologyFamiliarity []string `yaml:"terminology_familiarity" json:"terminology_familiarity"`
	Register               string   `yaml:"register" json:"register"`
	ExampleContexts        []string `yaml:"example_contexts" json:"example_contexts"`
	AccessibilityNeeds     []string `yaml:"accessibility_needs" json:"accessibility_needs"`
}

type Length struct {
	MinWords int `yaml:"min_words" json:"min_words"`
	MaxWords int `yaml:"max_words" json:"max_words"`
}

type Source struct {
	Kind    string `yaml:"kind" json:"kind"`
	Ref     string `yaml:"ref" json:"ref"`
	Version string `yaml:"version" json:"version"`
}

type Override struct {
	Field  string `yaml:"field" json:"field"`
	Value  string `yaml:"value" json:"value"`
	Reason string `yaml:"reason" json:"reason"`
}

type TeachingCase struct {
	Description string `yaml:"description" json:"description"`
	FaithfulTo  string `yaml:"faithful_to" json:"faithful_to"`
}

var supportedForms = map[string]bool{
	"conceptual-explanation": true,
	"procedural-guide":       true,
	"decision-case":          true,
	"operational-reference":  true,
}

func Decode(data []byte, expectedID, expectedRevision string) (Brief, error) {
	var brief Brief
	decoder := yaml.NewDecoder(bytes.NewReader(data), yaml.Strict())
	if err := decoder.Decode(&brief); err != nil {
		return Brief{}, fmt.Errorf("decode material brief: %w", err)
	}
	if err := brief.Validate(expectedID, expectedRevision); err != nil {
		return Brief{}, err
	}
	return brief, nil
}

func Encode(brief Brief) ([]byte, error) {
	if err := brief.Validate("", ""); err != nil {
		return nil, err
	}
	data, err := yaml.Marshal(brief)
	if err != nil {
		return nil, fmt.Errorf("encode material brief: %w", err)
	}
	return data, nil
}

func (b Brief) Validate(expectedID, expectedRevision string) error {
	if b.SchemaVersion != SchemaVersion {
		return fmt.Errorf("schema_version %q is unsupported (want %q)", b.SchemaVersion, SchemaVersion)
	}
	if !validMaterialID(b.ID) {
		return fmt.Errorf("material id %q is invalid", b.ID)
	}
	if !revisionPattern.MatchString(b.Revision) {
		return fmt.Errorf("brief revision %q must be a positive integer", b.Revision)
	}
	if expectedID != "" && b.ID != expectedID {
		return fmt.Errorf("brief id %q does not match requested id %q", b.ID, expectedID)
	}
	if expectedRevision != "" && b.Revision != expectedRevision {
		return fmt.Errorf("brief revision %q does not match requested revision %q", b.Revision, expectedRevision)
	}
	if strings.TrimSpace(b.Title) == "" || strings.TrimSpace(b.Outcome) == "" {
		return fmt.Errorf("brief title and outcome are required")
	}
	if len(b.ContentScope) == 0 || len(b.Forms) == 0 || len(b.Sources) == 0 {
		return fmt.Errorf("brief requires content_scope, forms, and versioned sources")
	}
	if err := validateScope(b.ContentScope); err != nil {
		return err
	}
	if err := validateForms(b.Forms); err != nil {
		return err
	}
	if err := validateLength(b.Length); err != nil {
		return err
	}
	if err := validateSources(b.Sources); err != nil {
		return err
	}
	if err := validateProfileRef(b.Profile); err != nil {
		return err
	}
	if b.Profile != nil && b.Reader != nil {
		return fmt.Errorf("brief cannot declare both profile and reader")
	}
	if err := validateReader(b.Reader); err != nil {
		return err
	}
	if err := validateOverrides(b.Overrides); err != nil {
		return err
	}
	if err := validateTeachingExamples(b.Examples); err != nil {
		return err
	}
	if err := validateTeachingBasis(b); err != nil {
		return err
	}
	if err := validateMechanismBasis(b); err != nil {
		return err
	}
	return validateQuotations(b)
}

func validateReader(reader *Reader) error {
	if reader == nil {
		return nil
	}
	fields := map[string][]string{
		"prior_knowledge":         reader.PriorKnowledge,
		"terminology_familiarity": reader.TerminologyFamiliarity,
		"example_contexts":        reader.ExampleContexts,
		"accessibility_needs":     reader.AccessibilityNeeds,
	}
	nonBlank := strings.TrimSpace(reader.Register) != ""
	for field, values := range fields {
		if len(values) > 0 {
			nonBlank = true
		}
		for i, value := range values {
			if strings.TrimSpace(value) == "" {
				return fmt.Errorf("reader.%s[%d] must not be blank", field, i)
			}
		}
	}
	if !nonBlank {
		return fmt.Errorf("reader must state at least one non-blank field")
	}
	return nil
}

// validateQuotations requires every quotation to name a claim source of the brief and to state
// its quote, author and span.
func validateQuotations(b Brief) error {
	claims := map[string]bool{}
	for _, s := range b.Sources {
		if s.Kind == SourceClaim {
			claims[s.Ref] = true
		}
	}
	for i, q := range b.Quotations {
		if strings.TrimSpace(q.Claim) == "" || strings.TrimSpace(q.Quote) == "" || strings.TrimSpace(q.Author) == "" || strings.TrimSpace(q.Span) == "" {
			return fmt.Errorf("quotations[%d] must state claim, quote, author and span", i)
		}
		if !claims[q.Claim] {
			return fmt.Errorf("quotations[%d] claim %q is not a claim source of the brief", i, q.Claim)
		}
	}
	return nil
}

var scopeClaimRegexp = regexp.MustCompile(`^claim (c-[a-z0-9]{8})\b`)

// ScopeClaimIDs returns the claim ids the content scope names, in order. A scope line that is
// not a `claim c-xxxxxxxx: ...` line names none.
func (b Brief) ScopeClaimIDs() []string {
	var ids []string
	for _, line := range b.ContentScope {
		if m := scopeClaimRegexp.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			ids = append(ids, m[1])
		}
	}
	return ids
}

// validateMechanismBasis requires that every claim of the content scope has a mechanism or a
// counter-case source (a field that is explicitly `n/a — reason` still counts: the brief pins it,
// and the wiki lint refuses an `n/a` without a reason), and that every exercise of a brief that
// cites cases names the one it draws on.
func validateMechanismBasis(b Brief) error {
	reached := map[string]bool{}
	cases := map[string]bool{}
	for _, s := range b.Sources {
		switch s.Kind {
		case SourceMechanism, SourceCounterCase:
			if _, id, ok := strings.Cut(s.Ref, "#"); ok {
				reached[id] = true
			}
		case SourceCase:
			cases[s.Ref] = true
		}
	}
	for _, id := range b.ScopeClaimIDs() {
		if !reached[id] {
			return fmt.Errorf("claim %s has no mechanism or counter_case source", id)
		}
	}
	for i, d := range b.ExerciseData {
		if strings.TrimSpace(d.Source) == "" {
			if len(cases) > 0 {
				return fmt.Errorf("exercise_data[%d] must name the case it draws on in source", i)
			}
			continue
		}
		if !cases[d.Source] {
			return fmt.Errorf("exercise_data[%d] source %q is not a case source of the brief", i, d.Source)
		}
	}
	return nil
}

// validateTeachingBasis requires an explanation for every declared reason and validates any
// exercise data the brief includes.
func validateTeachingBasis(b Brief) error {
	if len(b.Explanations) == 0 {
		return fmt.Errorf("brief requires explanations: one reason per claim")
	}
	for i, e := range b.Explanations {
		if strings.TrimSpace(e.Claim) == "" || strings.TrimSpace(e.Reason) == "" {
			return fmt.Errorf("explanations[%d] must state claim and reason", i)
		}
	}
	for i, d := range b.ExerciseData {
		if strings.TrimSpace(d.Exercise) == "" || strings.TrimSpace(d.Expected) == "" || len(d.Data) == 0 {
			return fmt.Errorf("exercise_data[%d] must state exercise, data and expected", i)
		}
	}
	return nil
}

func validateScope(scopeItems []string) error {
	for i, scope := range scopeItems {
		if strings.TrimSpace(scope) == "" {
			return fmt.Errorf("content_scope[%d] must not be blank", i)
		}
	}
	return nil
}

func validateForms(forms []string) error {
	seenForms := map[string]bool{}
	for _, form := range forms {
		if !supportedForms[form] {
			return fmt.Errorf("unsupported instructional form %q", form)
		}
		if seenForms[form] {
			return fmt.Errorf("duplicate instructional form %q", form)
		}
		seenForms[form] = true
	}
	return nil
}

func validateLength(length Length) error {
	if length.MinWords <= 0 || length.MaxWords <= 0 || length.MaxWords < length.MinWords {
		return fmt.Errorf("brief length requires positive min_words and max_words, with max_words >= min_words")
	}
	return nil
}

var supportedSourceKinds = map[string]bool{
	SourceClaim: true, SourceObjective: true, SourceCase: true, SourceLesson: true,
	SourceMechanism: true, SourceCounterCase: true,
}

func validateSources(sources []Source) error {
	seenSources := map[string]string{}
	for i, source := range sources {
		if !supportedSourceKinds[source.Kind] {
			return fmt.Errorf("sources[%d] has unsupported kind %q", i, source.Kind)
		}
		if strings.TrimSpace(source.Ref) == "" || strings.TrimSpace(source.Version) == "" {
			return fmt.Errorf("sources[%d] requires ref and version", i)
		}
		key := source.Kind + "\x00" + source.Ref
		if previous, exists := seenSources[key]; exists && previous != source.Version {
			return fmt.Errorf("source %s %q has conflicting versions %q and %q", source.Kind, source.Ref, previous, source.Version)
		}
		seenSources[key] = source.Version
	}
	return nil
}

func validateProfileRef(profile *ProfileRef) error {
	if profile != nil {
		if !profileIDPattern.MatchString(profile.ID) || !revisionPattern.MatchString(profile.Revision) {
			return fmt.Errorf("brief profile reference must name a valid profile id and positive revision")
		}
	}
	return nil
}

func validateOverrides(overrides []Override) error {
	for i, override := range overrides {
		if strings.TrimSpace(override.Field) == "" || strings.TrimSpace(override.Value) == "" || strings.TrimSpace(override.Reason) == "" {
			return fmt.Errorf("overrides[%d] requires field, value, and reason", i)
		}
	}
	return nil
}

func validateTeachingExamples(examples []TeachingCase) error {
	for i, example := range examples {
		if strings.TrimSpace(example.Description) == "" || strings.TrimSpace(example.FaithfulTo) == "" {
			return fmt.Errorf("teaching_examples[%d] must state description and faithful_to", i)
		}
	}
	return nil
}

func Read(projectRoot, materialID, revision string) (Brief, error) {
	if !validMaterialID(materialID) || !revisionPattern.MatchString(revision) {
		return Brief{}, fmt.Errorf("invalid material brief path identity %q revision %q", materialID, revision)
	}
	project, err := os.OpenRoot(projectRoot)
	if err != nil {
		return Brief{}, err
	}
	defer project.Close() //nolint:errcheck // read-only handle cleanup
	root, err := project.OpenRoot(filepath.Join("context", "learning", "briefs"))
	if err != nil {
		if os.IsNotExist(err) {
			return Brief{}, fmt.Errorf("material brief %s@%s not found", materialID, revision)
		}
		return Brief{}, err
	}
	defer root.Close() //nolint:errcheck // read-only handle cleanup
	data, err := root.ReadFile(filepath.Join(filepath.FromSlash(materialID), revision+".yaml"))
	if err != nil {
		if os.IsNotExist(err) {
			return Brief{}, fmt.Errorf("material brief %s@%s not found", materialID, revision)
		}
		return Brief{}, fmt.Errorf("read material brief %s@%s: %w", materialID, revision, err)
	}
	return Decode(data, materialID, revision)
}

func validMaterialID(value string) bool {
	if value == "" || strings.Contains(value, "\\") || strings.HasPrefix(value, "/") {
		return false
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == "" || segment == "." || segment == ".." || !idSegmentPattern.MatchString(segment) {
			return false
		}
	}
	return true
}

func ValidMaterialID(value string) bool { return validMaterialID(value) }

var profileIDPattern = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
