package service

import (
	"context"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
)

// previewSpec sets spec's preview as AnalysisPreview says, over the results of
// the selection's schema version. It runs after checkRun, so the run and the
// version exist. It reads the run and the results of each of its papers, in
// the run's order, and keys on nothing but the selection, the frame's field
// modes and the comparability.
func (h *Handlers) previewSpec(ctx context.Context, topicID string, spec *v1.AnalysisSpec) *server.Error {
	rs, rerr := h.runStore()
	if rerr != nil {
		return rerr
	}
	sel := spec.GetSelection()
	run, err := rs.GetRun(ctx, topicID, sel.GetRunId())
	if err != nil {
		return mapErr(err)
	}
	i := slices.IndexFunc(run.GetFrames(), func(f *v1.RunFrame) bool { return f.GetVersion() == sel.GetSchemaVersion() })
	if i < 0 {
		return invalidContent("the run holds no schema version of the selection's schema_version")
	}
	frame := run.GetFrames()[i]
	cmp := spec.GetComparability()
	excluded, overlapped := map[string]bool{}, map[string]bool{}
	for _, e := range cmp.GetExclusions() {
		excluded[e.GetPaperId()] = true
	}
	for _, o := range cmp.GetOverlaps() {
		overlapped[o.GetDroppedPaperId()] = true
	}
	inclusion := &v1.AnalysisInclusion{}
	for _, p := range run.GetPapers() {
		results, err := rs.ListResults(ctx, topicID, run.GetId(), p.GetPaperId())
		if err != nil {
			return mapErr(err)
		}
		byKey := rowsByKey(results, frame.GetVersion())
		if len(byKey) == 0 {
			continue
		}
		inclusion.Papers++
		var study *v1.AnalysisComparability_Study
		for _, s := range cmp.GetStudies() {
			if s.GetPaperId() == p.GetPaperId() {
				study = s
				break
			}
		}
		cands := candidatesOf(sel, results, byKey)
		inclusion.Candidates += uint32(len(cands))
		used := 0
		for _, c := range cands {
			reason := v1.AnalysisDrop_Unspecified
			switch {
			case excluded[p.GetPaperId()]:
				reason = v1.AnalysisDrop_Excluded
			case overlapped[p.GetPaperId()]:
				reason = v1.AnalysisDrop_OverlapsIncluded
			case sel.GetCounts() != nil:
				reason = countsDrop(sel, frame, c, cands)
			}
			if reason == v1.AnalysisDrop_Unspecified && notPicked(sel, study, c.row.GetKey()) {
				reason = v1.AnalysisDrop_NotPicked
			}
			if reason == v1.AnalysisDrop_Unspecified {
				used++
				continue
			}
			inclusion.Dropped = append(inclusion.Dropped, &v1.AnalysisDrop{PaperId: p.GetPaperId(), RowId: c.row.GetKey(), Reason: reason})
		}
		if used > 0 {
			inclusion.Studies++
		}
	}
	spec.Preview = &v1.AnalysisPreview{Inclusion: inclusion}
	if inclusion.Studies < 2 {
		spec.Preview.NotPoolable = []v1.AnalysisNotPoolable_Reason{v1.AnalysisNotPoolable_FewerThanTwoStudies}
	}
	return nil
}

// candidate is a row the selection keeps, and under counts the arms it keeps
// it as.
type candidate struct {
	row                 *v1.ResultRow
	exposed, comparator bool
}

// candidatesOf is a paper's candidate rows at the selection's schema version,
// in the results' row order: the rows selectionRefuses keeps, or under counts
// the arm rows it keeps as the exposed arm or the comparator.
func candidatesOf(sel *v1.AnalysisSelection, results []*v1.Result, byKey map[string][]*v1.ResultRow) []*candidate {
	var out []*candidate
	for _, r := range results {
		if r.GetSchemaVersion() != sel.GetSchemaVersion() {
			continue
		}
		for _, row := range r.GetRows() {
			key := row.GetKey()
			if sel.GetCounts() == nil {
				if selectionRefuses(sel, byKey, key, studyRow) == "" {
					out = append(out, &candidate{row: row})
				}
				continue
			}
			c := &candidate{
				row:        row,
				exposed:    selectionRefuses(sel, byKey, key, exposedRow) == "",
				comparator: selectionRefuses(sel, byKey, key, comparatorRow) == "",
			}
			if c.exposed || c.comparator {
				out = append(out, c)
			}
		}
	}
	return out
}

// countsDrop is the first reason under counts that c is not used, among those
// that precede NotPicked, and Unspecified when none applies: Derived, NoEffect,
// then Unpaired against the candidates of its paper no earlier reason drops.
func countsDrop(sel *v1.AnalysisSelection, frame *v1.RunFrame, c *candidate, cands []*candidate) v1.AnalysisDrop_Reason {
	if early := earlyCountsDrop(sel, frame, c); early != v1.AnalysisDrop_Unspecified {
		return early
	}
	parent := c.row.GetParentKey()
	paired := parent != "" && slices.ContainsFunc(cands, func(d *candidate) bool {
		return d != c && d.row.GetParentKey() == parent && earlyCountsDrop(sel, frame, d) == v1.AnalysisDrop_Unspecified &&
			(c.exposed && d.comparator || c.comparator && d.exposed)
	})
	if !paired {
		return v1.AnalysisDrop_Unpaired
	}
	return v1.AnalysisDrop_Unspecified
}

// earlyCountsDrop is Derived or NoEffect for an arm row, or Unspecified.
func earlyCountsDrop(sel *v1.AnalysisSelection, frame *v1.RunFrame, c *candidate) v1.AnalysisDrop_Reason {
	fields := []string{sel.GetCounts().GetEvents(), sel.GetCounts().GetTotal()}
	if !sel.GetIncludeDerived() && slices.ContainsFunc(fields, func(name string) bool { return derived(frame, c.row.GetEntity(), name) }) {
		return v1.AnalysisDrop_Derived
	}
	if !slices.ContainsFunc(fields, func(name string) bool { return !holdsNumber(c.row, name) }) {
		return v1.AnalysisDrop_Unspecified
	}
	return v1.AnalysisDrop_NoEffect
}

// derived reports whether the frame calls a field of an entity derived, as
// AnalysisSelection.include_derived defines it.
func derived(frame *v1.RunFrame, entity, name string) bool {
	for _, e := range frame.GetEntities() {
		if e.GetName() != entity {
			continue
		}
		for _, f := range e.GetFields() {
			if f.GetName() == name {
				return f.GetMode() == "computed" || f.GetMode() == "read" || f.GetComputed() != nil
			}
		}
	}
	return false
}

// holdsNumber reports whether a row's own cell for a field holds a number or
// a quantity with a value.
func holdsNumber(row *v1.ResultRow, field string) bool {
	for _, c := range row.GetCells() {
		if c.GetField() != field {
			continue
		}
		for _, v := range c.GetValues() {
			if v.GetKind() == v1.Value_Number && v.GetNumber() != "" || v.GetKind() == v1.Value_Quantity && v.GetQuantity().GetValue() != "" {
				return true
			}
		}
	}
	return false
}

// notPicked reports whether the paper's study names another row, or under
// counts another pair, than key. A paper with no study, or a study naming no
// row, picks none.
func notPicked(sel *v1.AnalysisSelection, s *v1.AnalysisComparability_Study, key string) bool {
	switch {
	case s == nil:
		return false
	case sel.GetCounts() != nil:
		return key != s.GetExposedRowId() && key != s.GetComparatorRowId()
	}
	return s.GetRowId() != "" && key != s.GetRowId()
}
