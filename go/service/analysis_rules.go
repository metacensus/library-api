package service

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// checkSpec refuses content a spec cannot hold, as CreateAnalysisSpec's
// spec_invalid lists it. A clause or measure left unset is not refused: a
// draft holds it, and confirmedParts is what refuses it at confirmation.
func checkSpec(spec *v1.AnalysisSpec) error {
	sel := spec.GetSelection()
	clauses := []struct {
		name   string
		filter *v1.AnalysisFilter
	}{{"outcome", sel.GetOutcome()}, {"exposure", sel.GetExposure()}, {"comparator", sel.GetComparator()}}
	var filters []*v1.AnalysisFilter
	for _, c := range clauses {
		if c.filter != nil {
			filters = append(filters, c.filter)
		}
	}
	filters = append(filters, sel.GetFilters()...)
	if sb := spec.GetSandbox(); sb != v1.AnalysisSandbox_Unspecified && !known(sb) {
		return errors.New("the sandbox is not one the contract names")
	}
	if m := sel.GetMeasure(); m != v1.AnalysisMeasure_Unspecified && !known(m) {
		return errors.New("the measure is not one the contract names")
	}
	counts := sel.GetCounts()
	if counts != nil && (counts.GetEvents() == "" || counts.GetTotal() == "") {
		return errors.New("the counts need an events field and a total field")
	}
	fields := map[string]*v1.AnalysisFilter{}
	for _, f := range filters {
		switch {
		case !known(f.GetOperator()):
			return fmt.Errorf("the filter on %q has no operator", f.GetField())
		case len(f.GetValues()) == 0:
			return fmt.Errorf("the filter on %q has no values", f.GetField())
		}
		if held, ok := fields[f.GetField()]; ok {
			// Under counts the exposure and the comparator may read one field.
			if counts == nil || held != sel.GetExposure() || f != sel.GetComparator() {
				return fmt.Errorf("%q is in two clauses or filters", f.GetField())
			}
			if v := shared(held.GetValues(), f.GetValues()); v != "" {
				return fmt.Errorf("%q is in both the exposure and the comparator of %q", v, f.GetField())
			}
		}
		fields[f.GetField()] = f
	}
	for _, v := range spec.GetComparability().GetVariants() {
		if len(v.GetRaw()) == 0 {
			return fmt.Errorf("the variant %q has no spellings", v.GetName())
		}
	}
	papers := map[string]bool{}
	for _, s := range spec.GetComparability().GetStudies() {
		if papers[s.GetPaperId()] {
			return fmt.Errorf("two studies of %s", s.GetPaperId())
		}
		papers[s.GetPaperId()] = true
		exposed, comparator := s.GetExposedRowId(), s.GetComparatorRowId()
		switch {
		case counts == nil && (exposed != "" || comparator != ""):
			return fmt.Errorf("the study of %s names an arm, and the selection has no counts", s.GetPaperId())
		case counts != nil && s.GetRowId() != "":
			return fmt.Errorf("the study of %s names a row, and the selection has counts", s.GetPaperId())
		case counts != nil && (exposed == "" || comparator == ""):
			return fmt.Errorf("the study of %s does not name both arms", s.GetPaperId())
		case counts != nil && exposed == comparator:
			return fmt.Errorf("the study of %s names one row as both arms", s.GetPaperId())
		}
	}
	steps := map[string]bool{}
	for _, s := range spec.GetPlan() {
		switch {
		case s.GetCall() == "":
			return fmt.Errorf("the step %q has no call", s.GetStep())
		case steps[s.GetStep()]:
			return fmt.Errorf("two steps of key %q", s.GetStep())
		}
		steps[s.GetStep()] = true
	}
	return nil
}

// confirmedParts is why a revision cannot be confirmed, and "" when it holds
// its outcome, exposure, comparator and measure.
func confirmedParts(spec *v1.AnalysisSpec) string {
	sel := spec.GetSelection()
	switch {
	case sel.GetOutcome() == nil:
		return "the selection has no outcome"
	case sel.GetExposure() == nil:
		return "the selection has no exposure"
	case sel.GetComparator() == nil:
		return "the selection has no comparator"
	case sel.GetMeasure() == v1.AnalysisMeasure_Unspecified:
		return "the selection has no measure"
	}
	return ""
}

// shared is a value both lists hold, or "" when none.
func shared(a, b []string) string {
	for _, v := range a {
		if slices.Contains(b, v) {
			return v
		}
	}
	return ""
}

// known reports whether e is a value of its enum other than Unspecified.
func known(e protoreflect.Enum) bool {
	n := e.Number()
	return n != 0 && e.Descriptor().Values().ByNumber(n) != nil
}

// changes is what now changed from was, part by part in the order Part lists
// them; within a keyed part, now's parts in their order, then was's removed
// ones in theirs.
func changes(was, now *v1.AnalysisSpec) []*v1.AnalysisSpec_Change {
	var out []*v1.AnalysisSpec_Change
	single := func(part v1.AnalysisSpec_Part, same bool) {
		if !same {
			out = append(out, &v1.AnalysisSpec_Change{Part: part, Kind: v1.AnalysisSpec_Change_Changed})
		}
	}
	ws, ns := was.GetSelection(), now.GetSelection()
	wc, nc := was.GetComparability(), now.GetComparability()
	single(v1.AnalysisSpec_Question, was.GetQuestion() == now.GetQuestion())
	single(v1.AnalysisSpec_Run, ws.GetRunId() == ns.GetRunId() && ws.GetSchemaVersion() == ns.GetSchemaVersion())
	single(v1.AnalysisSpec_Outcome, proto.Equal(ws.GetOutcome(), ns.GetOutcome()))
	single(v1.AnalysisSpec_Exposure, proto.Equal(ws.GetExposure(), ns.GetExposure()))
	single(v1.AnalysisSpec_Comparator, proto.Equal(ws.GetComparator(), ns.GetComparator()))
	single(v1.AnalysisSpec_Measure, ws.GetMeasure() == ns.GetMeasure())
	single(v1.AnalysisSpec_Derived, ws.GetIncludeDerived() == ns.GetIncludeDerived())
	out = append(out, keyed(v1.AnalysisSpec_Filter, ws.GetFilters(), ns.GetFilters(), (*v1.AnalysisFilter).GetField)...)
	out = append(out, keyed(v1.AnalysisSpec_Variant, wc.GetVariants(), nc.GetVariants(), (*v1.AnalysisComparability_Variant).GetName)...)
	out = append(out, keyed(v1.AnalysisSpec_Study, wc.GetStudies(), nc.GetStudies(), (*v1.AnalysisComparability_Study).GetPaperId)...)
	out = append(out, keyed(v1.AnalysisSpec_Overlap, wc.GetOverlaps(), nc.GetOverlaps(), (*v1.AnalysisComparability_Overlap).GetDroppedPaperId)...)
	out = append(out, keyed(v1.AnalysisSpec_Exclusion, wc.GetExclusions(), nc.GetExclusions(), (*v1.AnalysisComparability_Exclusion).GetPaperId)...)
	out = append(out, keyed(v1.AnalysisSpec_Step, was.GetPlan(), now.GetPlan(), (*v1.AnalysisStep).GetStep)...)
	single(v1.AnalysisSpec_Sandbox, was.GetSandbox() == now.GetSandbox())
	single(v1.AnalysisSpec_Counts, proto.Equal(ws.GetCounts(), ns.GetCounts()))
	single(v1.AnalysisSpec_Tally, ws.GetTally() == ns.GetTally())
	return out
}

// keyed is what now changed from was among one part's keyed entries, once per
// key: a key held twice is compared by its last entry in was and its first in
// now.
func keyed[M proto.Message](part v1.AnalysisSpec_Part, was, now []M, key func(M) string) []*v1.AnalysisSpec_Change {
	held := map[string]M{}
	for _, m := range was {
		held[key(m)] = m
	}
	kept := map[string]bool{}
	var out []*v1.AnalysisSpec_Change
	change := func(k string, kind v1.AnalysisSpec_Change_Kind) {
		out = append(out, &v1.AnalysisSpec_Change{Part: part, Key: k, Kind: kind})
	}
	for _, m := range now {
		k := key(m)
		if kept[k] {
			continue
		}
		kept[k] = true
		switch w, ok := held[k]; {
		case !ok:
			change(k, v1.AnalysisSpec_Change_Added)
		case !proto.Equal(w, m):
			change(k, v1.AnalysisSpec_Change_Changed)
		}
	}
	for _, m := range was {
		if k := key(m); !kept[k] {
			kept[k] = true
			change(k, v1.AnalysisSpec_Change_Removed)
		}
	}
	return out
}

// checkResult refuses a posted result as UpdateAnalysis's analysis_invalid
// lists it, reading the spec revisions its fits name.
func checkResult(ctx context.Context, as store.Analyses, a *v1.Analysis) *server.Error {
	invalid := func(format string, args ...any) *server.Error {
		return badRequest(routes.CodeAnalysisInvalid, fmt.Sprintf(format, args...))
	}
	switch a.GetStatus() {
	case v1.Analysis_Complete:
		if a.GetReceipt() == nil || len(a.GetFindings()) == 0 {
			return invalid("a Complete analysis needs a receipt and findings")
		}
	case v1.Analysis_Failed:
		if len(a.GetFindings()) > 0 || a.GetError() == "" {
			return invalid("a Failed analysis has an error and no findings")
		}
	default:
		return invalid("an analysis is posted Complete or Failed")
	}

	spec, err := as.GetAnalysisSpec(ctx, a.GetTopicId(), a.GetAnalysisSpecId(), a.GetSpecRevision())
	if err != nil {
		return mapErr(err)
	}
	studies := map[string]*v1.AnalysisComparability_Study{}
	for _, s := range spec.GetComparability().GetStudies() {
		studies[s.GetPaperId()] = s
	}
	counts := spec.GetSelection().GetCounts() != nil
	values := map[string]bool{}
	for _, v := range a.GetReceipt().GetValues() {
		values[v.GetRef()] = true
	}
	for i, f := range a.GetFindings() {
		if !holdsItsKind(f) {
			return invalid("finding %d holds a message other than its kind's alone", i)
		}
		if p := f.GetPooledEstimate(); p != nil && p.GetMeasure() != spec.GetSelection().GetMeasure() {
			return invalid("finding %d pools %s, not the selection's %s", i, p.GetMeasure(), spec.GetSelection().GetMeasure())
		}
		for _, e := range estimates(f) {
			exposed, comparator := e.GetExposedRowId(), e.GetComparatorRowId()
			switch {
			case !counts && (exposed != "" || comparator != ""):
				return invalid("finding %d names an arm, and the selection has no counts", i)
			case counts && e.GetRowId() != "":
				return invalid("finding %d names a row, and the selection has counts", i)
			case counts && (studies[e.GetPaperId()] == nil || exposed != studies[e.GetPaperId()].GetExposedRowId() || comparator != studies[e.GetPaperId()].GetComparatorRowId()):
				return invalid("finding %d names an arm pair that is not the study of %s's", i, e.GetPaperId())
			}
		}
		for _, ref := range references(f) {
			if ref != "" && !values[ref] {
				return invalid("finding %d references %q, which the receipt does not hold", i, ref)
			}
		}
	}

	fits := a.GetReceipt().GetFits()
	if a.GetStatus() == v1.Analysis_Complete && len(fits) == 0 {
		return invalid("a Complete analysis's receipt holds no fit")
	}
	for i, fit := range fits {
		rev := fit.GetSpecRevision()
		if rev == 0 || rev > a.GetSpecRevision() {
			return invalid("fit %d is of revision %d, not one up to the analysis's %d", i, rev, a.GetSpecRevision())
		}
		s, err := as.GetAnalysisSpec(ctx, a.GetTopicId(), a.GetAnalysisSpecId(), rev)
		if err != nil {
			return mapErr(err)
		}
		if s.GetConfirmation() == nil {
			return invalid("fit %d is of revision %d, which no member confirmed", i, rev)
		}
	}
	if n := len(fits); n > 0 && fits[n-1].GetSpecRevision() != a.GetSpecRevision() {
		return invalid("the last fit is not of the analysis's revision %d", a.GetSpecRevision())
	}
	return nil
}

// markAfterResult sets each fit's after_result_seen, whatever the runner
// posted: true when another analysis of the spec had completed, so
// its result was visible, strictly before the fit's revision was recorded. One
// completed at the same instant, or after the revision was recorded, however
// soon the revision was confirmed, was not visible when the plan was set; a
// Failed one has no result.
func markAfterResult(ctx context.Context, as store.Analyses, a *v1.Analysis) *server.Error {
	if len(a.GetReceipt().GetFits()) == 0 {
		return nil
	}
	all, err := as.ListAnalyses(ctx, a.GetTopicId())
	if err != nil {
		return mapErr(err)
	}
	var completed []time.Time
	for _, o := range all {
		if o.GetAnalysisSpecId() == a.GetAnalysisSpecId() && o.GetId() != a.GetId() && o.GetStatus() == v1.Analysis_Complete {
			completed = append(completed, o.GetRecorded().AsTime())
		}
	}
	for _, fit := range a.GetReceipt().GetFits() {
		s, err := as.GetAnalysisSpec(ctx, a.GetTopicId(), a.GetAnalysisSpecId(), fit.GetSpecRevision())
		if err != nil {
			return mapErr(err)
		}
		set := s.GetRecorded().AsTime()
		fit.AfterResultSeen = slices.ContainsFunc(completed, func(t time.Time) bool { return t.Before(set) })
	}
	return nil
}

func holdsItsKind(f *v1.AnalysisFinding) bool {
	set := map[v1.AnalysisFinding_Kind]bool{
		v1.AnalysisFinding_PooledEstimate: f.GetPooledEstimate() != nil,
		v1.AnalysisFinding_Heterogeneity:  f.GetHeterogeneity() != nil,
		v1.AnalysisFinding_Table:          f.GetTable() != nil,
		v1.AnalysisFinding_Narrative:      f.GetNarrative() != nil,
		v1.AnalysisFinding_Inclusion:      f.GetInclusion() != nil,
		v1.AnalysisFinding_NotPoolable:    f.GetNotPoolable() != nil,
	}
	n := 0
	for _, on := range set {
		if on {
			n++
		}
	}
	return set[f.GetKind()] && n == 1
}

// estimates is every study estimate a finding holds.
func estimates(f *v1.AnalysisFinding) []*v1.AnalysisStudyEstimate {
	return append(slices.Clone(f.GetPooledEstimate().GetRows()), f.GetNotPoolable().GetStudies()...)
}

// narrativeRef is a reference a narrative writes in braces.
var narrativeRef = regexp.MustCompile(`\{([^{}]+)\}`)

// references is every reference into the receipt's values a finding makes;
// an empty one is a reference not made.
func references(f *v1.AnalysisFinding) []string {
	var refs []string
	rows := func(rs []*v1.AnalysisStudyEstimate) {
		for _, r := range rs {
			refs = append(refs, r.GetEstimate(), r.GetCi95Lower(), r.GetCi95Upper(), r.GetWeight())
		}
	}
	if p := f.GetPooledEstimate(); p != nil {
		refs = append(refs, p.GetEstimate(), p.GetCi95Lower(), p.GetCi95Upper())
		rows(p.GetRows())
	}
	if h := f.GetHeterogeneity(); h != nil {
		refs = append(refs, h.GetISquared(), h.GetTauSquared(), h.GetPValue())
	}
	for _, row := range f.GetTable().GetRows() {
		for _, c := range row.GetCells() {
			refs = append(refs, c.GetValue())
		}
	}
	for _, m := range narrativeRef.FindAllStringSubmatch(f.GetNarrative().GetText(), -1) {
		refs = append(refs, m[1])
	}
	rows(f.GetNotPoolable().GetStudies())
	return refs
}

// fewStudies is the pool size below which a pooled estimate, and every
// heterogeneity of its analysis, carries a caution.
const fewStudies = 5

// caution replaces each finding's cautions with the server's.
func caution(findings []*v1.AnalysisFinding) {
	few := func(f *v1.AnalysisFinding) bool {
		p := f.GetPooledEstimate()
		return p != nil && len(p.GetRows()) < fewStudies
	}
	anyFew := slices.ContainsFunc(findings, few)
	for _, f := range findings {
		f.Cautions = nil
		if few(f) {
			f.Cautions = append(f.Cautions, v1.AnalysisCaution_FewerThanFiveStudies)
		}
		if f.GetHeterogeneity() != nil && anyFew {
			f.Cautions = append(f.Cautions, v1.AnalysisCaution_HeterogeneityUnreliable)
		}
	}
}
