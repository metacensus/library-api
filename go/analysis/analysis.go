// Package analysis holds the rules by which an AnalysisSelection reads a run's
// results: which fields it calls derived, and which rows its clauses and
// filters keep. go/service confirms and previews a spec by them, and a
// consumer that applies a spec calls them rather than its own copy.
//
// ts/src/analysis.ts is the TypeScript twin, and testdata/rules.json holds
// both to the same answers; neither may be edited alone.
package analysis

import (
	"fmt"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Derived reports whether the frame calls a field of an entity derived, as
// AnalysisSelection.include_derived defines it. A field the frame does not
// hold is not derived.
func Derived(frame *v1.RunFrame, entity, field string) bool {
	for _, e := range frame.GetEntities() {
		if e.GetName() != entity {
			continue
		}
		for _, f := range e.GetFields() {
			if f.GetName() == field {
				return f.GetMode() == "computed" || f.GetMode() == "read" || f.GetComputed() != nil
			}
		}
	}
	return false
}

// Rows is one paper's result rows at one schema version, by key; a key held
// more than once has more than one row.
type Rows map[string][]*v1.ResultRow

// RowsAt is the rows of a paper's results at a schema version.
func RowsAt(results []*v1.Result, version string) Rows {
	rows := Rows{}
	for _, r := range results {
		if r.GetSchemaVersion() != version {
			continue
		}
		for _, row := range r.GetRows() {
			rows[row.GetKey()] = append(rows[row.GetKey()], row)
		}
	}
	return rows
}

// Role is what a study names a row as: the study's own row, or its exposed or
// comparator arm.
type Role int

const (
	Study Role = iota
	Exposed
	Comparator
)

// Refusal is why the selection does not keep the row of key as role, and ""
// when it keeps it. rows is RowsAt of the key's paper at the selection's
// schema version. The outcome and every filter read each role; the exposure
// reads all but the comparator, the comparator all but the exposed arm; a
// clause left unset keeps every row. The reason names a clause and its field,
// never a value.
func Refusal(sel *v1.AnalysisSelection, rows Rows, key string, role Role) string {
	if len(rows[key]) != 1 {
		return "the results of the selection's schema version do not hold its key once"
	}
	row := rows[key][0]
	type clause struct {
		name   string
		filter *v1.AnalysisFilter
	}
	clauses := []clause{{"outcome", sel.GetOutcome()}}
	if role != Comparator {
		clauses = append(clauses, clause{"exposure", sel.GetExposure()})
	}
	if role != Exposed {
		clauses = append(clauses, clause{"comparator", sel.GetComparator()})
	}
	clauses = slices.DeleteFunc(clauses, func(c clause) bool { return c.filter == nil })
	for _, f := range sel.GetFilters() {
		clauses = append(clauses, clause{"filter", f})
	}
	for _, c := range clauses {
		kept, ok := Keeps(rows, row, c.filter)
		if !ok {
			return fmt.Sprintf("the %s on %q reads a parent key the results of the selection's schema version hold more than once", c.name, c.filter.GetField())
		}
		if !kept {
			return fmt.Sprintf("the %s on %q does not keep it", c.name, c.filter.GetField())
		}
	}
	return ""
}

// Keeps reports whether a filter keeps a row of rows, as AnalysisFilter
// defines it. It is false and not ok when a parent key on the way up is held
// more than once, which no filter keeps. An operator other than In, Unspecified
// among them, keeps as NotIn does.
func Keeps(rows Rows, row *v1.ResultRow, f *v1.AnalysisFilter) (kept, ok bool) {
	held, ok := values(rows, row, f.GetField())
	if !ok {
		return false, false
	}
	in := slices.ContainsFunc(held, func(id string) bool { return slices.Contains(f.GetValues(), id) })
	return in == (f.GetOperator() == v1.AnalysisFilter_In), true
}

// values is the term ids a row's cells name for a field, or else those of its
// nearest ancestor that names one. A Missing value, a pending term and a value
// that is not a term name none; a term names its id whether or not its
// vocabulary lists it. A parent key no row holds ends the climb with no value;
// it is not ok when a parent key on the way up is held more than once.
func values(rows Rows, row *v1.ResultRow, field string) ([]string, bool) {
	// The row and its ancestors are no more than the paper's rows and itself.
	for range len(rows) + 1 {
		var ids []string
		for _, c := range row.GetCells() {
			if c.GetField() != field {
				continue
			}
			for _, v := range c.GetValues() {
				if id := v.GetTerm().GetId(); id != "" {
					ids = append(ids, id)
				}
			}
		}
		if len(ids) > 0 || row.GetParentKey() == "" {
			return ids, true
		}
		parent := rows[row.GetParentKey()]
		if len(parent) > 1 {
			return nil, false
		}
		if len(parent) == 0 {
			return nil, true
		}
		row = parent[0]
	}
	return nil, true
}
