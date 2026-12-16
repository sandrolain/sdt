// Claim identity and digest: the stable id a claim carries beside its readable
// anchor, and the fingerprint of the text it was written with.
//
// The number in `{#claim-7}` is a position: inserting or deleting a claim moves
// it, so an artifact that cites it (a lesson item, a portal's evidence) would
// silently follow a different fact. The id written as `<!-- c-3f9a2b1d -->` on
// the same claim never moves. The digest exists for the other half — the text
// itself changing under an unchanged id — and is computed over the claim's
// normalized block, never over the citation, so re-pinning a source's sha does
// not read as a content change.
//
// The parsing lives here, in the shared builder, so the CLI lint, the lesson
// validator and any exporter read one implementation (ADR-0003).
package contextwiki

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
)

// ClaimIDLength is the number of hex characters a claim digest keeps. Twelve is
// short enough to paste into an item cell and long enough that a collision is
// not a practical concern inside one page.
const ClaimIDLength = 12

// ClaimIDRegexp matches the stable id comment a claim carries beside its anchor.
// The form is deliberately the checklist's HTML comment (`<!-- c43 -->`), with a
// dash so the two id spaces never collide, and it renders as nothing.
var ClaimIDRegexp = regexp.MustCompile(`<!--\s*(c-[a-z0-9]{8})\s*-->`)

// claimCitationRegexp matches a hash-anchored citation, with or without its
// surrounding parentheses, so removing it never leaves an empty pair behind.
var claimCitationRegexp = regexp.MustCompile(`\(\s*refs/[A-Za-z0-9_./-]+@[0-9a-f]{6,}(?::[0-9]+(?:-[0-9]+)?)?\s*\)|refs/[A-Za-z0-9_./-]+@[0-9a-f]{6,}(?::[0-9]+(?:-[0-9]+)?)?`)

// claimListMarkerRegexp matches a list marker at the start of a line. The marker
// is position, not fact: keeping it would turn a reordered claim into a digest
// change.
var claimListMarkerRegexp = regexp.MustCompile(`(?m)^[ \t]*(?:[0-9]+[.)]|[-*+])[ \t]+`)

// Claim is one claim of a page: its readable number, its stable id, the line its
// anchor sits on, the normalized text the digest is taken over, and the digest.
//
// A claim may carry two optional fields on the indented lines right under it: the
// mechanism that makes the statement true and the counter-case where it fails.
// They are read apart from the statement, so adding or rewording one never moves
// the claim's own digest; each has a digest of its own that a brief pins.
type Claim struct {
	Number int    `json:"number" yaml:"number"`
	ID     string `json:"id,omitempty" yaml:"id,omitempty"`
	Line   int    `json:"line" yaml:"line"`
	Text   string `json:"text" yaml:"text"`
	Digest string `json:"digest" yaml:"digest"`
	// Mechanism and CounterCase are the normalized texts of the two optional fields
	// ("" when absent); the digests are taken over those texts.
	Mechanism         string `json:"mechanism,omitempty" yaml:"mechanism,omitempty"`
	MechanismDigest   string `json:"mechanism_digest,omitempty" yaml:"mechanism_digest,omitempty"`
	CounterCase       string `json:"counter_case,omitempty" yaml:"counter_case,omitempty"`
	CounterCaseDigest string `json:"counter_case_digest,omitempty" yaml:"counter_case_digest,omitempty"`
	// MechanismCited and CounterCaseCited say whether the field's own lines carry a
	// hash-anchored citation; the lint reads them, nothing else does.
	MechanismCited   bool `json:"-" yaml:"-"`
	CounterCaseCited bool `json:"-" yaml:"-"`
}

// Claim field names, as written on the line and as a brief source kind.
const (
	FieldMechanism   = "mechanism"
	FieldCounterCase = "counter_case"
)

// claimFieldRegexp matches the first line of a claim field: an indented list item
// naming the field. `counter-case` is accepted beside `counter_case`.
var claimFieldRegexp = regexp.MustCompile(`^[ \t]+[-*+][ \t]+(mechanism|counter[-_]case)[ \t]*:[ \t]*(.*)$`)

// claimFieldContinuation matches a wrapped line of a field: indented, not a new
// list item and not a claim anchor.
var claimFieldContinuation = regexp.MustCompile(`^[ \t]{2,}[^ \t\-*+]`)

// IsClaimFieldLine reports whether a line is the first line of a claim field, an indented
// `- mechanism:` or `- counter_case:` item. Readers that walk a section's list items, such as
// the `## Terms` parser, skip these lines: a field belongs to the claim above it.
func IsClaimFieldLine(line string) bool { return claimFieldRegexp.MatchString(line) }

// FieldNotApplicable reports whether a field text is the explicit "not applicable"
// form, `n/a` followed by a reason, and returns the reason. A bare `n/a` is
// reported as not applicable with an empty reason, which a caller treats as a
// defect: the point of the form is the reason.
func FieldNotApplicable(text string) (bool, string) {
	t := strings.TrimSpace(text)
	if len(t) < 3 || !strings.EqualFold(t[:3], "n/a") {
		return false, ""
	}
	rest := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(t[3:]), "—–-:"))
	return true, rest
}

// Claims reads a page body's claims in document order. A claim's block runs from
// the line after the previous claim's block (or the nearest blank line above) to
// the anchor's own line, so a claim written over several lines — including the
// ones that keep their anchor on a citation-only line — yields the whole text.
func Claims(body string) []Claim {
	lines := strings.Split(body, "\n")
	anchors := ClaimRegexp.FindAllStringIndex(body, -1)
	if len(anchors) == 0 {
		return nil
	}
	claims := make([]Claim, 0, len(anchors))
	previousEnd := -1
	for _, loc := range anchors {
		line := strings.Count(body[:loc[0]], "\n")
		start := claimBlockStart(lines, line, previousEnd)
		block := strings.Join(lines[start:line+1], "\n")
		number, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(body[loc[0]:loc[1]], "{#claim-"), "}"))
		if err != nil {
			number = 0
		}
		text := NormalizeClaimBlock(block)
		claim := Claim{
			Number: number,
			ID:     claimIDOf(block),
			Line:   line + 1,
			Text:   text,
			Digest: ClaimDigest(text),
		}
		end := readClaimFields(lines, line, &claim)
		claims = append(claims, claim)
		previousEnd = end
	}
	return claims
}

// readClaimFields reads the mechanism and counter-case lines that follow the claim's
// anchor line, fills the claim and returns the index of the last line they used (the
// anchor line itself when there are none), so the next claim's block starts after them.
func readClaimFields(lines []string, anchorLine int, claim *Claim) int {
	end := anchorLine
	i := anchorLine + 1
	for i < len(lines) {
		m := claimFieldRegexp.FindStringSubmatch(lines[i])
		if m == nil {
			break
		}
		name := FieldMechanism
		if strings.HasPrefix(m[1], "counter") {
			name = FieldCounterCase
		}
		value := m[2]
		i++
		for i < len(lines) && claimFieldContinuation.MatchString(lines[i]) && !ClaimRegexp.MatchString(lines[i]) {
			value += " " + strings.TrimSpace(lines[i])
			i++
		}
		text := NormalizeClaimBlock(value)
		cited := claimCitationRegexp.MatchString(value)
		switch name {
		case FieldMechanism:
			claim.Mechanism, claim.MechanismDigest, claim.MechanismCited = text, ClaimDigest(text), cited
		default:
			claim.CounterCase, claim.CounterCaseDigest, claim.CounterCaseCited = text, ClaimDigest(text), cited
		}
		end = i - 1
	}
	return end
}

// Claims returns the page's claims.
func (p *Page) Claims() []Claim { return Claims(p.Body) }

// claimBlockStart walks up from the anchor line while the line above is part of
// the same block: non-empty, and not the end of the previous claim.
func claimBlockStart(lines []string, anchorLine, previousEnd int) int {
	start := anchorLine
	for start-1 > previousEnd && strings.TrimSpace(lines[start-1]) != "" {
		start--
	}
	return start
}

// claimIDOf returns the stable id carried inside one claim block, or "".
func claimIDOf(block string) string {
	if m := ClaimIDRegexp.FindStringSubmatch(block); m != nil {
		return m[1]
	}
	return ""
}

// NormalizeClaimBlock turns a claim block into the digest's input: the anchor,
// the id comment, the citations and the list marker removed, whitespace
// collapsed. What remains is the statement, which is what must not change.
func NormalizeClaimBlock(block string) string {
	s := ClaimIDRegexp.ReplaceAllString(block, " ")
	s = ClaimRegexp.ReplaceAllString(s, " ")
	s = claimCitationRegexp.ReplaceAllString(s, " ")
	s = claimListMarkerRegexp.ReplaceAllString(s, " ")
	return strings.Join(strings.Fields(s), " ")
}

// MintClaimIDs stamps a stable id after every claim anchor that lacks one,
// leaving an existing id untouched. gen supplies the id, so the caller owns the
// alphabet and a test can pin it; an empty id is skipped rather than written.
//
// The rule mirrors the checklist anchors `sdt context check` stamps on write: a
// written claim never arrives without an identity, and an id already present is
// never regenerated — a rewritten claim keeps its id and its digest changes,
// which is what `learn lesson --validate` reports as stale.
func MintClaimIDs(body string, gen func() string) string {
	if gen == nil {
		return body
	}
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		loc := ClaimRegexp.FindStringIndex(line)
		if loc == nil {
			continue
		}
		if ClaimIDRegexp.MatchString(line[loc[1]:]) {
			continue
		}
		id := gen()
		if id == "" {
			continue
		}
		lines[i] = line[:loc[1]] + " <!-- " + id + " -->" + line[loc[1]:]
	}
	return strings.Join(lines, "\n")
}

// ClaimDigest is the first ClaimIDLength hex characters of the sha256 of a
// normalized claim block.
func ClaimDigest(normalized string) string {
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])[:ClaimIDLength]
}
