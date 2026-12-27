package service

import (
	"context"
	"fmt"
	"slices"

	"github.com/metacensus/library-api/go/analysis"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/store"
)

// checkRun refuses, as CreateAnalysisSpec's invalid_content lists it, content
// the selection's run does not hold: the run itself, a schema version, field,
// value, paper or row; a counts field or tally its rows' entity lacks or that
// is neither an integer nor a quantity; and an arm row of another paper than
// its study's.
// It runs after checkSpec, so the spec's own shape holds. A service with no
// run store answers 501.
//
// It reads the run, one vocabulary for each vocabulary a filtered field
// names, and the results of the papers whose studies name a row, never the
// run's other results.
//
// A row is held when any result of its study's paper holds it, and kept when
// analysis.Refusal keeps it.
func (h *Handlers) checkRun(ctx context.Context, topicID string, spec *v1.AnalysisSpec) *server.Error {
	rs, rerr := h.runStore()
	if rerr != nil {
		return rerr
	}
	sel := spec.GetSelection()
	run, err := rs.GetRun(ctx, topicID, sel.GetRunId())
	if store.KindOf(err) == store.NotFound {
		return invalidContent("the topic holds no run of the selection's run_id")
	}
	if err != nil {
		return mapErr(err)
	}
	frameIdx := slices.IndexFunc(run.GetFrames(), func(f *v1.RunFrame) bool { return f.GetVersion() == sel.GetSchemaVersion() })
	if frameIdx < 0 {
		return invalidContent("the run holds no schema version of the selection's schema_version")
	}
	frame := run.GetFrames()[frameIdx]
	if rerr := checkFilters(ctx, rs, topicID, run.GetId(), frame, sel); rerr != nil {
		return rerr
	}
	return checkStudies(ctx, rs, topicID, run, frame, spec)
}

// checkFilters refuses a clause, filter, counts field or tally the frame holds
// no field of, a counts field or tally that is an integer or a quantity in no
// entity, and a filter value its field's vocabulary holds no entry of.
func checkFilters(ctx context.Context, rs store.Runs, topicID, runID string, frame *v1.RunFrame, sel *v1.AnalysisSelection) *server.Error {
	type clause struct {
		name   string
		filter *v1.AnalysisFilter
	}
	var clauses []clause
	for _, c := range []clause{{"outcome", sel.GetOutcome()}, {"exposure", sel.GetExposure()}, {"comparator", sel.GetComparator()}} {
		if c.filter != nil {
			clauses = append(clauses, c)
		}
	}
	for _, f := range sel.GetFilters() {
		clauses = append(clauses, clause{"filter", f})
	}
	for _, t := range totaled(sel) {
		fields := fieldsNamed(frame, t.field)
		switch {
		case len(fields) == 0:
			return invalidContent(fmt.Sprintf("the %s %q is not a field of the schema version", t.as, t.field))
		case !slices.ContainsFunc(fields, countable):
			return invalidContent(fmt.Sprintf("the %s %q is an integer or a quantity in no entity", t.as, t.field))
		}
	}
	entries := map[string]map[string]bool{} // by vocabulary name, loaded once
	for _, c := range clauses {
		fields := fieldsNamed(frame, c.filter.GetField())
		if len(fields) == 0 {
			return invalidContent(fmt.Sprintf("the %s on %q is not a field of the schema version", c.name, c.filter.GetField()))
		}
		var vocabularies []string
		for _, f := range fields {
			if v := f.GetVocabulary(); v != "" && !slices.Contains(vocabularies, v) {
				vocabularies = append(vocabularies, v)
			}
		}
		if len(vocabularies) == 0 {
			// The contract names no values for a field with no vocabulary.
			continue
		}
		for _, v := range vocabularies {
			if _, ok := entries[v]; ok {
				continue
			}
			held, err := rs.ListVocabularies(ctx, topicID, runID, v)
			if err != nil {
				return mapErr(err)
			}
			entries[v] = map[string]bool{}
			for _, voc := range held {
				for _, e := range voc.GetEntries() {
					entries[v][e.GetId()] = true
				}
			}
		}
		for _, value := range c.filter.GetValues() {
			if !slices.ContainsFunc(vocabularies, func(v string) bool { return entries[v][value] }) {
				return invalidContent(fmt.Sprintf("the %s on %q holds a value its vocabulary does not", c.name, c.filter.GetField()))
			}
		}
	}
	return nil
}

// checkStudies refuses a study of a paper the run does not hold, a row its
// paper's results do not hold, a row the selection does not keep, and a counts
// field or tally a named row's entity lacks or that is neither an integer nor
// a quantity.
func checkStudies(ctx context.Context, rs store.Runs, topicID string, run *v1.Run, frame *v1.RunFrame, spec *v1.AnalysisSpec) *server.Error {
	totals := totaled(spec.GetSelection())
	for _, s := range spec.GetComparability().GetStudies() {
		paper := s.GetPaperId()
		if !slices.ContainsFunc(run.GetPapers(), func(p *v1.RunPaper) bool { return p.GetPaperId() == paper }) {
			return invalidContent(fmt.Sprintf("the run does not hold paper %s", paper))
		}
		var named []namedRow
		for _, n := range []namedRow{{id: s.GetRowId(), role: analysis.Study}, {id: s.GetExposedRowId(), role: analysis.Exposed}, {id: s.GetComparatorRowId(), role: analysis.Comparator}} {
			if n.id != "" {
				named = append(named, n)
			}
		}
		if len(named) == 0 {
			continue
		}
		results, err := rs.ListResults(ctx, topicID, run.GetId(), paper)
		if err != nil {
			return mapErr(err)
		}
		heldInAnyVersion := map[string]bool{}
		for _, r := range results {
			for _, row := range r.GetRows() {
				heldInAnyVersion[row.GetKey()] = true
			}
		}
		byKey := analysis.RowsAt(results, frame.GetVersion())
		for _, n := range named {
			if !heldInAnyVersion[n.id] {
				return invalidContent(fmt.Sprintf("the run holds no row %q of paper %s", n.id, paper))
			}
		}
		for _, n := range named {
			if len(byKey[n.id]) != 1 {
				continue
			}
			if rerr := checkTotaled(frame, byKey[n.id][0].GetEntity(), totals); rerr != nil {
				return rerr
			}
		}
		for _, n := range named {
			if why := analysis.Refusal(spec.GetSelection(), byKey, n.id, n.role); why != "" {
				return invalidContent(fmt.Sprintf("row %q of paper %s is not kept: %s", n.id, paper, why))
			}
		}
	}
	return nil
}

// total is a field the selection reads a number from, and what the selection
// names it as.
type total struct {
	as, field string
}

// totaled is the selection's counts fields and its tally, each when set.
func totaled(sel *v1.AnalysisSelection) []total {
	var out []total
	if c := sel.GetCounts(); c != nil {
		out = append(out, total{"counts field", c.GetEvents()}, total{"counts field", c.GetTotal()})
	}
	if t := sel.GetTally(); t != "" {
		out = append(out, total{"tally", t})
	}
	return out
}

// checkTotaled refuses a total the entity lacks or that is neither an integer
// nor a quantity.
func checkTotaled(frame *v1.RunFrame, entity string, totals []total) *server.Error {
	i := slices.IndexFunc(frame.GetEntities(), func(e *v1.RunFrame_Entity) bool { return e.GetName() == entity })
	var fields []*v1.RunFrame_Field
	if i >= 0 {
		fields = frame.GetEntities()[i].GetFields()
	}
	for _, t := range totals {
		j := slices.IndexFunc(fields, func(f *v1.RunFrame_Field) bool { return f.GetName() == t.field })
		switch {
		case j < 0:
			return invalidContent(fmt.Sprintf("the %s %q is not a field of the rows' entity %q", t.as, t.field, entity))
		case !countable(fields[j]):
			return invalidContent(fmt.Sprintf("the %s %q of entity %q is neither an integer nor a quantity", t.as, t.field, entity))
		}
	}
	return nil
}

// fieldsNamed is every field of the frame called name, one per entity that
// holds it.
func fieldsNamed(frame *v1.RunFrame, name string) []*v1.RunFrame_Field {
	var out []*v1.RunFrame_Field
	for _, e := range frame.GetEntities() {
		for _, f := range e.GetFields() {
			if f.GetName() == name {
				out = append(out, f)
			}
		}
	}
	return out
}

// countable reports whether a field holds a count: an integer or a quantity.
func countable(f *v1.RunFrame_Field) bool {
	return f.GetType() == "integer" || f.GetType() == "quantity"
}

// namedRow is a row key a study names, and the role it names it as.
type namedRow struct {
	id   string
	role analysis.Role
}
