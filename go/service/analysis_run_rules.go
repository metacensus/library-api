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
// A row is held when any result of its study's paper holds it; whether the
// selection keeps it is not checked.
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
// paper's results do not hold, and a counts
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
		rows := map[string]*v1.ResultRow{}
		for _, r := range results {
			for _, row := range r.GetRows() {
				rows[row.GetKey()] = row
			}
		}
		for _, id := range ids {
			if rows[id] == nil {
				return invalidContent(fmt.Sprintf("the run holds no row %q of paper %s", id, paper))
			}
		}
		if counts == nil {
			continue
		}
		exposed, comparator := rows[s.GetExposedRowId()], rows[s.GetComparatorRowId()]
		for _, arm := range []*v1.ResultRow{exposed, comparator} {
			if rerr := checkCountsFields(frame, arm.GetEntity(), counts); rerr != nil {
				return rerr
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
