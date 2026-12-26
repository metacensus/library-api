package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/metacensus/library-api/go/analysis"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (h *Handlers) ListPaperFilters(ctx context.Context, req *v1.PaperFilterListRequest) (*v1.PaperFilterList, error) {
	rs, _, rerr := h.runner(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	filters, err := rs.ListPaperFilters(ctx, req.GetTopicId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.PaperFilterList{Items: filters}, nil
}

func (h *Handlers) GetPaperFilter(ctx context.Context, req *v1.PaperFilterGetRequest) (*v1.PaperFilter, error) {
	rs, _, rerr := h.runner(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	f, err := rs.GetPaperFilter(ctx, req.GetTopicId(), req.GetPaperFilterId(), req.GetRevision())
	if err != nil {
		return nil, mapErr(err)
	}
	return f, nil
}

func (h *Handlers) CreatePaperFilter(ctx context.Context, req *v1.PaperFilterCreateRequest) (*v1.PaperFilter, error) {
	rs, caller, rerr := h.runner(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	if err := checkPaperFilter(req.GetFilters()); err != nil {
		return nil, paperFilterInvalid(err)
	}
	if req.GetName() == "" {
		return nil, paperFilterInvalid(errors.New("a paper filter needs a name"))
	}
	record := &v1.PaperFilter{
		Id:            store.NewID(store.PaperFilterID),
		Recorded:      timestamppb.New(h.now()),
		TopicId:       req.GetTopicId(),
		Revision:      1,
		UserId:        caller,
		Name:          req.GetName(),
		RunId:         req.GetRunId(),
		SchemaVersion: req.GetSchemaVersion(),
		Filters:       req.GetFilters(),
	}
	if rerr := filterPapers(ctx, rs, record); rerr != nil {
		return nil, rerr
	}
	if err := rs.CreatePaperFilter(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) UpdatePaperFilter(ctx context.Context, req *v1.PaperFilterUpdateRequest) (*v1.PaperFilter, error) {
	rs, caller, rerr := h.runner(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	held, err := rs.GetPaperFilter(ctx, req.GetTopicId(), req.GetPaperFilterId(), 0)
	if err != nil {
		return nil, mapErr(err)
	}
	if req.GetExpectedRevision() != held.GetRevision() {
		return nil, mapErr(store.StaleRevision)
	}
	if err := checkPaperFilter(req.GetFilters()); err != nil {
		return nil, paperFilterInvalid(err)
	}
	if req.GetName() == "" {
		return nil, paperFilterInvalid(errors.New("a paper filter needs a name"))
	}
	record := &v1.PaperFilter{
		Id:            held.GetId(),
		Recorded:      timestamppb.New(h.now()),
		TopicId:       held.GetTopicId(),
		Revision:      held.GetRevision() + 1,
		UserId:        caller,
		Name:          req.GetName(),
		RunId:         held.GetRunId(),
		SchemaVersion: req.GetSchemaVersion(),
		Filters:       req.GetFilters(),
	}
	if rerr := filterPapers(ctx, rs, record); rerr != nil {
		return nil, rerr
	}
	if err := rs.UpdatePaperFilter(ctx, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

func (h *Handlers) PreviewPaperFilter(ctx context.Context, req *v1.PaperFilterPreviewRequest) (*v1.PaperFilter, error) {
	rs, caller, rerr := h.runner(ctx, req.GetTopicId())
	if rerr != nil {
		return nil, rerr
	}
	if err := checkPaperFilter(req.GetFilters()); err != nil {
		return nil, paperFilterInvalid(err)
	}
	record := &v1.PaperFilter{
		Recorded:      timestamppb.New(h.now()),
		TopicId:       req.GetTopicId(),
		UserId:        caller,
		RunId:         req.GetRunId(),
		SchemaVersion: req.GetSchemaVersion(),
		Filters:       req.GetFilters(),
	}
	if rerr := filterPapers(ctx, rs, record); rerr != nil {
		return nil, rerr
	}
	return record, nil
}

// checkPaperFilter refuses filters a paper filter cannot hold, as
// CreatePaperFilter's paper_filter_invalid lists them, its name aside.
func checkPaperFilter(filters []*v1.AnalysisFilter) error {
	fields := map[string]bool{}
	for _, f := range filters {
		switch {
		case !known(f.GetOperator()):
			return fmt.Errorf("the filter on %q has no operator", f.GetField())
		case len(f.GetValues()) == 0:
			return fmt.Errorf("the filter on %q has no values", f.GetField())
		case fields[f.GetField()]:
			return fmt.Errorf("%q is in two filters", f.GetField())
		}
		fields[f.GetField()] = true
	}
	return nil
}

func paperFilterInvalid(err error) *server.Error {
	return badRequest(routes.CodePaperFilterInvalid, err.Error())
}

// filterPapers sets f's approved_revision to its run's latest and fills its
// papers, refusing as CreatePaperFilter's invalid_content and not_approved
// list it. It reads the run, one vocabulary for each a filtered field names,
// the approved version, and the results of each paper considered.
func filterPapers(ctx context.Context, rs store.Runs, f *v1.PaperFilter) *server.Error {
	run, err := rs.GetRun(ctx, f.GetTopicId(), f.GetRunId())
	if store.KindOf(err) == store.NotFound {
		return invalidContent("the topic holds no run of the filter's run_id")
	}
	if err != nil {
		return mapErr(err)
	}
	i := slices.IndexFunc(run.GetFrames(), func(fr *v1.RunFrame) bool { return fr.GetVersion() == f.GetSchemaVersion() })
	if i < 0 {
		return invalidContent("the run holds no schema version of the filter's schema_version")
	}
	sel := &v1.AnalysisSelection{SchemaVersion: f.GetSchemaVersion(), Filters: f.GetFilters()}
	if rerr := checkFilters(ctx, rs, f.GetTopicId(), run.GetId(), run.GetFrames()[i], sel); rerr != nil {
		return rerr
	}
	approved, err := rs.GetApprovedRun(ctx, f.GetTopicId(), run.GetId(), 0)
	if err != nil {
		return mapErr(err)
	}
	if approved.GetRevision() == 0 {
		return &server.Error{Status: http.StatusUnprocessableEntity, Code: routes.CodeNotApproved, Message: "no member has saved an approved version of the run"}
	}
	f.ApprovedRevision = approved.GetRevision()
	removed := map[string]bool{}
	for _, r := range approved.GetRemoved() {
		removed[r.GetPaperId()] = true
	}
	f.Papers = nil
	for _, p := range run.GetPapers() {
		if p.GetOutcome() != v1.RunPaper_Extracted || removed[p.GetPaperId()] {
			continue
		}
		results, err := rs.ListResults(ctx, f.GetTopicId(), run.GetId(), p.GetPaperId())
		if err != nil {
			return mapErr(err)
		}
		f.Papers = append(f.Papers, filteredPaper(p.GetPaperId(), results, f))
	}
	return nil
}

// filteredPaper is what f's filters make of one paper's results at f's schema
// version, as PaperFilter.Paper's outcomes say, each filter keeping a row as
// analysis.Keeps does and none keeping a row whose key the results hold more
// than once, as an analysis's selection keeps its rows.
func filteredPaper(paperID string, results []*v1.Result, f *v1.PaperFilter) *v1.PaperFilter_Paper {
	out := &v1.PaperFilter_Paper{PaperId: paperID}
	byKey := analysis.RowsAt(results, f.GetSchemaVersion())
	if len(byKey) == 0 {
		out.Outcome = v1.PaperFilter_Paper_NoResult
		return out
	}
	keepsSome := make([]bool, len(f.GetFilters()))
	for _, r := range results {
		if r.GetSchemaVersion() != f.GetSchemaVersion() {
			continue
		}
		for _, row := range r.GetRows() {
			once := len(byKey[row.GetKey()]) == 1
			passes := once
			for i, filter := range f.GetFilters() {
				kept, _ := analysis.Keeps(byKey, row, filter)
				kept = kept && once
				keepsSome[i] = keepsSome[i] || kept
				passes = passes && kept
			}
			if passes {
				out.RowIds = append(out.RowIds, row.GetKey())
			}
		}
	}
	for i, filter := range f.GetFilters() {
		if !keepsSome[i] {
			out.DroppedBy = append(out.DroppedBy, filter.GetField())
		}
	}
	switch {
	case len(out.GetRowIds()) > 0:
		out.Outcome = v1.PaperFilter_Paper_Kept
	case len(out.GetDroppedBy()) > 0:
		out.Outcome = v1.PaperFilter_Paper_Filtered
	default:
		out.Outcome = v1.PaperFilter_Paper_NoRow
	}
	return out
}
