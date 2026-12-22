package contextteaching

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// View is one concept's matter as its consumers read it: the package rows and
// seeds, the shared cases the rows point at, and the claims that have moved
// since extraction. It reports what is there; Check judges it.
type View struct {
	Concept     string   `json:"concept" yaml:"concept"`
	Status      string   `json:"status,omitempty" yaml:"status,omitempty"`
	Matter      string   `json:"presence" yaml:"presence"`
	Rows        []Row    `json:"rows,omitempty" yaml:"rows,omitempty"`
	Seeds       []Seed   `json:"seeds,omitempty" yaml:"seeds,omitempty"`
	Cases       []Case   `json:"cases,omitempty" yaml:"cases,omitempty"`
	StaleClaims []string `json:"stale_claims,omitempty" yaml:"stale_claims,omitempty"`
}

// Row is one row of the `## Matter` table. Stale marks a row resting on a claim
// that changed or disappeared.
type Row struct {
	ID    string `json:"id" yaml:"id"`
	Kind  string `json:"kind" yaml:"kind"`
	Claim string `json:"claim,omitempty" yaml:"claim,omitempty"`
	Span  string `json:"span" yaml:"span"`
	Datum string `json:"datum" yaml:"datum"`
	Stale bool   `json:"stale,omitempty" yaml:"stale,omitempty"`
}

// Seed is one row of the `## Item seeds` table.
type Seed struct {
	ID         string `json:"id" yaml:"id"`
	Claim      string `json:"claim" yaml:"claim"`
	Type       string `json:"type" yaml:"type"`
	Prompt     string `json:"prompt" yaml:"prompt"`
	Expected   string `json:"expected" yaml:"expected"`
	Rubric     string `json:"rubric,omitempty" yaml:"rubric,omitempty"`
	Distractor string `json:"distractor,omitempty" yaml:"distractor,omitempty"`
	RootedIn   string `json:"rooted_in,omitempty" yaml:"rooted_in,omitempty"`
	Stale      bool   `json:"stale,omitempty" yaml:"stale,omitempty"`
	// Unrecorded marks a seed whose claim the package's `claims` map does not record.
	Unrecorded bool `json:"unrecorded,omitempty" yaml:"unrecorded,omitempty"`
}

// Case is a shared case as one matter row uses it. Status is the status of the
// case document that holds it. Missing marks a row that points at a case no
// document holds.
type Case struct {
	Ref         string `json:"ref" yaml:"ref"`
	Shows       string `json:"shows" yaml:"shows"`
	Status      string `json:"status,omitempty" yaml:"status,omitempty"`
	Digest      string `json:"digest,omitempty" yaml:"digest,omitempty"`
	Mechanism   string `json:"mechanism,omitempty" yaml:"mechanism,omitempty"`
	Changed     string `json:"changed,omitempty" yaml:"changed,omitempty"`
	Span        string `json:"span,omitempty" yaml:"span,omitempty"`
	Decision    string `json:"decision,omitempty" yaml:"decision,omitempty"`
	Information string `json:"information,omitempty" yaml:"information,omitempty"`
	Stop        string `json:"stop,omitempty" yaml:"stop,omitempty"`
	Data        string `json:"data,omitempty" yaml:"data,omitempty"`
	Expected    string `json:"expected,omitempty" yaml:"expected,omitempty"`
	Epilogue    string `json:"epilogue,omitempty" yaml:"epilogue,omitempty"`
	Missing     bool   `json:"missing,omitempty" yaml:"missing,omitempty"`
}

// digest is the version a consumer pins: twelve hex characters over the case's
// fields, so a reworded field moves it and the case id does not.
func (c Case) digest() string {
	h := sha256.New()
	for _, part := range []string{c.Mechanism, c.Changed, c.Span, c.Decision, c.Information, c.Stop, c.Data, c.Expected, c.Epilogue} {
		h.Write([]byte(strings.Join(strings.Fields(part), " ")))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

// Resolve reads a concept package into its matter view.
func Resolve(content string, env Env) (*View, error) {
	d, err := Parse(content)
	if err != nil {
		return nil, err
	}
	if d.IsCases {
		return nil, fmt.Errorf("%s is a case document, not a concept package", d.ID)
	}
	v := &View{Concept: d.Concept, Status: d.Status, Matter: d.Matter, StaleClaims: movedClaims(d, env)}
	v.Rows = viewRows(d, v.StaleClaims)
	v.Seeds = viewSeeds(d, v.StaleClaims)
	v.Cases = viewCases(v.Rows, env)
	return v, nil
}

// LookupCase resolves a `cases/<unit>#<case-id>` reference.
func LookupCase(ref string, env Env) (Case, bool) {
	doc, id, ok := strings.Cut(ref, "#")
	if !ok {
		return Case{}, false
	}
	c := viewCase(doc, id, "", env)
	return c, !c.Missing
}

// movedClaims lists the recorded claims whose page digest differs or is gone.
func movedClaims(d *Doc, env Env) []string {
	live, ok := env.PageClaims(d.Concept)
	if !ok {
		return nil
	}
	var moved []string
	for id, recorded := range d.Claims {
		if live[id] != recorded {
			moved = append(moved, id)
		}
	}
	sort.Strings(moved)
	return moved
}

// tableRows returns the full-width rows of a section whose header is columns.
func tableRows(d *Doc, section string, columns []string) [][]string {
	header, rows := table(d.sections[section])
	if !sameColumns(header, columns) {
		return nil
	}
	return slices.DeleteFunc(rows, func(r []string) bool { return len(r) != len(columns) })
}

func viewRows(d *Doc, stale []string) []Row {
	var out []Row
	for _, r := range tableRows(d, "Matter", MatterColumns) {
		out = append(out, Row{ID: r[0], Kind: r[1], Claim: r[2], Span: r[3], Datum: r[4], Stale: slices.Contains(stale, r[2])})
	}
	return out
}

func viewSeeds(d *Doc, stale []string) []Seed {
	var out []Seed
	for _, r := range tableRows(d, "Item seeds", SeedColumns) {
		_, recorded := d.Claims[r[1]]
		out = append(out, Seed{ID: r[0], Claim: r[1], Type: r[2], Prompt: r[3], Expected: r[4], Rubric: r[5], Distractor: r[6], RootedIn: r[7], Stale: slices.Contains(stale, r[1]), Unrecorded: !recorded})
	}
	return out
}

func viewCases(rows []Row, env Env) []Case {
	var out []Case
	for _, row := range rows {
		m := caseRefRe.FindStringSubmatch(row.Datum)
		if row.Kind != kindCase || m == nil {
			continue
		}
		out = append(out, viewCase(m[1], m[2], m[3], env))
	}
	return out
}

func viewCase(doc, id, shows string, env Env) Case {
	c := Case{Ref: doc + "#" + id, Shows: shows, Missing: true}
	content, ok := env.CaseDoc(doc)
	if !ok {
		return c
	}
	parsed, err := Parse(content)
	if err != nil {
		return c
	}
	for _, entry := range splitCases(parsed.sections["Cases"]) {
		if entry.id != id {
			continue
		}
		f := entry.fields
		c = Case{
			Ref: c.Ref, Shows: shows, Status: parsed.Status,
			Mechanism: f["mechanism preserved"], Changed: f["changed"], Span: f["span"],
			Decision: f["decision"], Information: f["information"], Stop: f["stop"],
			Data: f["data"], Expected: f["expected"], Epilogue: f["epilogue"],
		}
		c.Digest = c.digest()
		break
	}
	return c
}
