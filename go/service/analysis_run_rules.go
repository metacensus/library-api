package service

import (
	"context"
	"fmt"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/store"
)

// checkRun refuses, as CreateAnalysisSpec's invalid_content lists it, content
// the selection's run does not hold: the run itself, a schema version, field,
// value, paper or row; a counts field its arm rows' entity lacks or that is
// neither an integer nor a quantity; and an arm row of another paper than its study's.
// It runs after checkSpec, so the spec's own shape holds. A service with no
// run store answers 501.
//
// It reads the run, one vocabulary for each vocabulary a filtered field
// names, and the results of the papers whose studies name a row, never the
// run's other results.
//
// A row is held when any result of its study's paper holds it, and kept when
// the paper's results at the selection's schema version hold it once and the
// selection's clauses and filters keep it, as selectionRefuses says.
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

// checkFilters refuses a clause, filter or counts field the frame holds no
// field of, and a filter value its field's vocabulary holds no entry of.
func checkFilters(ctx context.Context, rs store.Runs, topicID, runID string, frame *v1.RunFrame, sel *v1.AnalysisSelection) *server.Error {
	type clause struct {
		name   string
		filter *v1.AnalysisFilter
	}
	clauses := []clause{{"outcome", sel.GetOutcome()}, {"exposure", sel.GetExposure()}, {"comparator", sel.GetComparator()}}
	for _, f := range sel.GetFilters() {
		clauses = append(clauses, clause{"filter", f})
	}
	if c := sel.GetCounts(); c != nil {
		for _, field := range []string{c.GetEvents(), c.GetTotal()} {
			fields := fieldsNamed(frame, field)
			switch {
			case len(fields) == 0:
				return invalidContent(fmt.Sprintf("the counts field %q is not a field of the schema version", field))
			case !slices.ContainsFunc(fields, countable):
				return invalidContent(fmt.Sprintf("the counts field %q is an integer or a quantity in no entity", field))
			}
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
// field the arm rows' entity lacks or that is neither an integer nor a
// quantity.
func checkStudies(ctx context.Context, rs store.Runs, topicID string, run *v1.Run, frame *v1.RunFrame, spec *v1.AnalysisSpec) *server.Error {
	counts := spec.GetSelection().GetCounts()
	for _, s := range spec.GetComparability().GetStudies() {
		paper := s.GetPaperId()
		if !slices.ContainsFunc(run.GetPapers(), func(p *v1.RunPaper) bool { return p.GetPaperId() == paper }) {
			return invalidContent(fmt.Sprintf("the run does not hold paper %s", paper))
		}
		ids := slices.DeleteFunc([]string{s.GetRowId(), s.GetExposedRowId(), s.GetComparatorRowId()}, func(id string) bool { return id == "" })
		if len(ids) == 0 {
			continue
		}
		results, err := rs.ListResults(ctx, topicID, run.GetId(), paper)
		if err != nil {
			return mapErr(err)
		}
		held := map[string]bool{} // keys of every schema version's results
		for _, r := range results {
			for _, row := range r.GetRows() {
				held[row.GetKey()] = true
			}
		}
		for _, id := range ids {
			if !held[id] {
				return invalidContent(fmt.Sprintf("the run holds no row %q of paper %s", id, paper))
			}
		}
		// The rows are the selection's schema version's, never another version's.
		byKey := rowsByKey(results, frame.GetVersion())
		named := map[string]*v1.ResultRow{}
		for _, id := range ids {
			if len(byKey[id]) != 1 {
				return invalidContent(fmt.Sprintf("row %q of paper %s is not kept: %s", id, paper, keyNotOnce))
			}
			named[id] = byKey[id][0]
		}
		if counts != nil {
			for _, arm := range []*v1.ResultRow{named[s.GetExposedRowId()], named[s.GetComparatorRowId()]} {
				if rerr := checkCountsFields(frame, arm.GetEntity(), counts); rerr != nil {
					return rerr
				}
			}
		}
		for _, role := range []struct {
			id   string
			role rowRole
		}{{s.GetRowId(), studyRow}, {s.GetExposedRowId(), exposedRow}, {s.GetComparatorRowId(), comparatorRow}} {
			if role.id == "" {
				continue
			}
			if why := selectionRefuses(spec.GetSelection(), byKey, named[role.id], role.role); why != "" {
				return invalidContent(fmt.Sprintf("row %q of paper %s is not kept: %s", role.id, paper, why))
			}
		}
	}
	return nil
}

// checkCountsFields refuses a counts field the entity lacks or that is
// neither an integer nor a quantity.
func checkCountsFields(frame *v1.RunFrame, entity string, counts *v1.AnalysisCounts) *server.Error {
	i := slices.IndexFunc(frame.GetEntities(), func(e *v1.RunFrame_Entity) bool { return e.GetName() == entity })
	var fields []*v1.RunFrame_Field
	if i >= 0 {
		fields = frame.GetEntities()[i].GetFields()
	}
	for _, name := range []string{counts.GetEvents(), counts.GetTotal()} {
		j := slices.IndexFunc(fields, func(f *v1.RunFrame_Field) bool { return f.GetName() == name })
		switch {
		case j < 0:
			return invalidContent(fmt.Sprintf("the counts field %q is not a field of the arm rows' entity %q", name, entity))
		case !countable(fields[j]):
			return invalidContent(fmt.Sprintf("the counts field %q of entity %q is neither an integer nor a quantity", name, entity))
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

// keyNotOnce is why a row is not kept when the paper's results at the
// selection's schema version do not hold its key once.
const keyNotOnce = "the results of the selection's schema version do not hold its key once"

// rowRole is what a study names a row as: the study's own row, or its exposed
// or comparator arm.
type rowRole int

const (
	studyRow rowRole = iota
	exposedRow
	comparatorRow
)

// rowsByKey is the rows of a paper's results at a schema version, by key; a
// key held more than once has more than one row.
func rowsByKey(results []*v1.Result, version string) map[string][]*v1.ResultRow {
	byKey := map[string][]*v1.ResultRow{}
	for _, r := range results {
		if r.GetSchemaVersion() != version {
			continue
		}
		for _, row := range r.GetRows() {
			byKey[row.GetKey()] = append(byKey[row.GetKey()], row)
		}
	}
	return byKey
}

// selectionRefuses is why the selection does not keep a row of one paper's
// results, byKey being rowsByKey of them at the selection's schema version, and
// "" when it keeps it. A row is kept when its key is held once, and the outcome,
// the clauses its role takes (a study's row both the exposure and the
// comparator) and every filter keep it. A row's value for a field is the
// vocabulary entries its cells of that field name, or else its nearest
// ancestor's, by parent key, that names one; In keeps a row whose value holds
// one of its values, NotIn one whose value holds none, a row with no value
// included. The reason names a clause and its field, never a value.
func selectionRefuses(sel *v1.AnalysisSelection, byKey map[string][]*v1.ResultRow, row *v1.ResultRow, role rowRole) string {
	if len(byKey[row.GetKey()]) != 1 {
		return keyNotOnce
	}
	type clause struct {
		name   string
		filter *v1.AnalysisFilter
	}
	clauses := []clause{{"outcome", sel.GetOutcome()}}
	if role != comparatorRow {
		clauses = append(clauses, clause{"exposure", sel.GetExposure()})
	}
	if role != exposedRow {
		clauses = append(clauses, clause{"comparator", sel.GetComparator()})
	}
	for _, f := range sel.GetFilters() {
		clauses = append(clauses, clause{"filter", f})
	}
	for _, c := range clauses {
		held, ok := entriesOf(byKey, row, c.filter.GetField())
		if !ok {
			return fmt.Sprintf("the %s on %q reads a parent key the results of the selection's schema version hold more than once", c.name, c.filter.GetField())
		}
		in := slices.ContainsFunc(held, func(id string) bool { return slices.Contains(c.filter.GetValues(), id) })
		if in != (c.filter.GetOperator() == v1.AnalysisFilter_In) {
			return fmt.Sprintf("the %s on %q does not keep it", c.name, c.filter.GetField())
		}
	}
	return ""
}

// entriesOf is the vocabulary entry ids a row names for a field, or else
// those of its nearest ancestor that names one. A Missing value, a pending term
// and a value of no vocabulary name none. A parent key no row holds ends the
// climb with no value; it is false when a parent key on the way up is held more
// than once.
func entriesOf(byKey map[string][]*v1.ResultRow, row *v1.ResultRow, field string) ([]string, bool) {
	// No chain of ancestors is longer than the paper's rows.
	for range byKey {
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
		parent := byKey[row.GetParentKey()]
		if len(parent) > 1 {
			return nil, false
		}
		if len(parent) == 0 { // a parent no row holds ends the climb
			return nil, true
		}
		row = parent[0]
	}
	return nil, true
}
