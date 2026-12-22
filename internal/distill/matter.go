package distill

import (
	"fmt"
	"slices"
	"strings"
)

// Matter is what a unit declares it holds for teaching: the kinds its packages
// must carry, and the kinds left out with a reason. The zero value is an
// undeclared unit, which is different from a unit that declares it holds none.
type Matter struct {
	Declared bool            `json:"declared" yaml:"declared"`
	Kinds    []string        `json:"kinds,omitempty" yaml:"kinds,omitempty"`
	Dropped  []DroppedMatter `json:"dropped,omitempty" yaml:"dropped,omitempty"`
}

// DroppedMatter is a kind the unit holds and the run chose not to extract.
type DroppedMatter struct {
	Kind   string `json:"kind" yaml:"kind"`
	Reason string `json:"reason" yaml:"reason"`
}

// MatterRow is one row of matter that exists: its kind and the artifact lines it
// was drawn from.
type MatterRow struct {
	Kind  string
	Range Range
}

const (
	matterUndeclared = "—"
	matterNone       = "none"
	matterDropped    = "dropped "
)

// Validate checks a declaration against the closed vocabulary of kinds. A reason
// cannot carry the separators of the cell it is written into.
func (m Matter) Validate(vocabulary []string) error {
	seen := map[string]bool{}
	check := func(kind string) error {
		if !slices.Contains(vocabulary, kind) {
			return fmt.Errorf("matter kind %q is not one of %s", kind, strings.Join(vocabulary, ", "))
		}
		if seen[kind] {
			return fmt.Errorf("matter kind %q is named twice", kind)
		}
		seen[kind] = true
		return nil
	}
	for _, k := range m.Kinds {
		if err := check(k); err != nil {
			return err
		}
	}
	for _, d := range m.Dropped {
		if err := check(d.Kind); err != nil {
			return err
		}
		if strings.TrimSpace(d.Reason) == "" || strings.ContainsAny(d.Reason, ";\n·") {
			return fmt.Errorf("dropped %s needs a reason without ';', '·' or a newline", d.Kind)
		}
	}
	return nil
}

// String renders the `## Structure` cell: `—`, `none`, or the held kinds,
// followed by one `dropped <kind>: <reason>` segment per dropped kind.
func (m Matter) String() string {
	if !m.Declared {
		return matterUndeclared
	}
	head := matterNone
	if len(m.Kinds) > 0 {
		head = strings.Join(m.Kinds, ", ")
	}
	segments := []string{head}
	for _, d := range m.Dropped {
		segments = append(segments, matterDropped+d.Kind+": "+d.Reason)
	}
	return strings.Join(segments, "; ")
}

// ParseMatter reads a `## Structure` cell written by String. It does not check
// the vocabulary; Validate does.
func ParseMatter(cell string) Matter {
	cell = strings.TrimSpace(cell)
	if cell == "" || cell == matterUndeclared {
		return Matter{}
	}
	m := Matter{Declared: true}
	for i, segment := range strings.Split(cell, ";") {
		segment = strings.TrimSpace(segment)
		if rest, ok := strings.CutPrefix(segment, matterDropped); ok {
			kind, reason, _ := strings.Cut(rest, ":")
			m.Dropped = append(m.Dropped, DroppedMatter{Kind: strings.TrimSpace(kind), Reason: strings.TrimSpace(reason)})
			continue
		}
		if i == 0 && segment == matterNone {
			continue
		}
		for _, k := range strings.Split(segment, ",") {
			if k = strings.TrimSpace(k); k != "" {
				m.Kinds = append(m.Kinds, k)
			}
		}
	}
	return m
}

// OwesMatter reports whether a unit has to declare its matter: a container only
// groups units, and navigation holds none. Case studies and sections outside any
// chapter do declare, whatever their coverage kind.
func OwesMatter(u Unit) bool {
	return u.Kind != UnitContainer && !u.Navigation
}

// MissingMatter is the declared kinds no row inside the unit covers.
func MissingMatter(u Unit, rows []MatterRow) []string {
	var missing []string
	for _, kind := range u.Matter.Kinds {
		covered := slices.ContainsFunc(rows, func(r MatterRow) bool {
			return r.Kind == kind && r.Range.Start <= u.End && r.Range.End >= u.Line
		})
		if !covered {
			missing = append(missing, kind)
		}
	}
	return missing
}

// ApplyMatter lowers to PART every unit whose declared matter is not all there:
// it is never OK and never closed. A gap that is still owed stays a gap. Run it
// after Classify and after the dispositions are settled.
func ApplyMatter(units []Unit, rows []MatterRow) []Unit {
	for i := range units {
		u := &units[i]
		if !OwesMatter(*u) || len(MissingMatter(*u, rows)) == 0 {
			continue
		}
		if u.State == StateGap && !closedDisposition(u.Disposition) {
			continue
		}
		u.State = StatePart
	}
	return units
}

// closedDisposition reports whether a unit is settled without its text: no-op
// or not-conceptual.
func closedDisposition(d string) bool {
	return d == DispositionNoOp || d == DispositionNotConceptual
}

// OpenUnit is a unit the run still owes: text not yet cited, or declared matter
// no row covers. Missing names those kinds.
type OpenUnit struct {
	Unit    Unit     `json:"unit" yaml:"unit"`
	Missing []string `json:"missing,omitempty" yaml:"missing,omitempty"`
}

// OpenUnits lists the units still owed work. A unit is open when it is PART or
// GAP and not closed, or when it owes matter that no row covers, whatever its
// state or disposition. Containers are never open.
func OpenUnits(units []Unit, rows []MatterRow) []OpenUnit {
	var out []OpenUnit
	for _, u := range units {
		if u.Kind == UnitContainer {
			continue
		}
		var missing []string
		if OwesMatter(u) {
			missing = MissingMatter(u, rows)
		}
		owedText := (u.State == StateGap || u.State == StatePart) && !closedDisposition(u.Disposition)
		if owedText || len(missing) > 0 {
			out = append(out, OpenUnit{Unit: u, Missing: missing})
		}
	}
	return out
}

// MatterCounts is the countable matter record of one source.
type MatterCounts struct {
	// Kinds counts the rows that exist, by kind.
	Kinds      map[string]int `json:"kinds" yaml:"kinds"`
	Dropped    int            `json:"dropped" yaml:"dropped"`
	Undeclared int            `json:"undeclared" yaml:"undeclared"`
}

// CountMatter counts the rows and the declarations of a source.
func CountMatter(units []Unit, rows []MatterRow) MatterCounts {
	c := MatterCounts{Kinds: map[string]int{}}
	for _, r := range rows {
		c.Kinds[r.Kind]++
	}
	for _, u := range units {
		if !OwesMatter(u) {
			continue
		}
		if !u.Matter.Declared {
			c.Undeclared++
		}
		c.Dropped += len(u.Matter.Dropped)
	}
	return c
}
