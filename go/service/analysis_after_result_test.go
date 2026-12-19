package service

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// TestUpdateAnalysisSetsAfterResultSeen: a fit's after_result_seen is true
// when another analysis of the spec had completed, so its result was visible,
// strictly before the fit's revision was recorded; the runner's own value is
// ignored either way.
func TestUpdateAnalysisSetsAfterResultSeen(t *testing.T) {
	done := testNow.Add(time.Hour) // when the earlier analysis finished
	for _, tt := range []struct {
		name     string
		earlier  v1.Analysis_Status // 0 when the spec has no earlier analysis
		revision uint32             // the revision the posted analysis runs
		recorded time.Time          // when revision 2 was recorded
		posted   bool
		want     bool
	}{
		{"first run", v1.Analysis_Unspecified, 1, done, true, false},
		{"rerun of the same revision", v1.Analysis_Complete, 1, done, true, false},
		{"a revision recorded after a result", v1.Analysis_Complete, 2, done.Add(time.Minute), false, true},
		{"a revision recorded as a result completed", v1.Analysis_Complete, 2, done, true, false},
		{"a result completed after the revision was recorded", v1.Analysis_Complete, 2, done.Add(-time.Minute), true, false},
		{"a failed analysis", v1.Analysis_Failed, 2, done.Add(time.Minute), true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			c, topicID, m := analysesUp(t)
			spec := c.spec(specContent(topicID))
			runner := spec.GetUserId()
			first := running(t, c, m, spec, runner)
			if tt.earlier != v1.Analysis_Unspecified {
				finished := proto.Clone(first).(*v1.Analysis)
				finished.Recorded, finished.Status = timestamppb.New(done), tt.earlier
				if tt.earlier == v1.Analysis_Failed {
					finished.Error = "boom"
				}
				if err := m.UpdateAnalysis(ctx, runner, finished); err != nil {
					t.Fatal(err)
				}
				first = running(t, c, m, spec, runner)
			}
			if tt.revision == 2 {
				next := proto.Clone(spec).(*v1.AnalysisSpec)
				next.Revision, next.Recorded = 2, timestamppb.New(tt.recorded)
				if err := m.UpdateAnalysisSpec(ctx, next); err != nil {
					t.Fatal(err)
				}
				c.confirm(spec, 2)
				first = &v1.Analysis{
					Id: store.NewID(store.AnalysisID), TopicId: topicID, AnalysisSpecId: spec.GetId(), SpecRevision: 2,
					UserId: runner, Sandbox: v1.AnalysisSandbox_StatsPython, Status: v1.Analysis_Running,
				}
				if err := m.CreateAnalysis(ctx, first, runner); err != nil {
					t.Fatal(err)
				}
			}
			req := complete(first, 5)
			req.Receipt.Fits = []*v1.AnalysisReceipt_Fit{{SpecRevision: tt.revision, AfterResultSeen: tt.posted}}
			var got v1.Analysis
			decode(t, c.post(req), &got)
			if seen := got.GetReceipt().GetFits()[0].GetAfterResultSeen(); seen != tt.want {
				t.Errorf("after_result_seen = %v, want %v", seen, tt.want)
			}
		})
	}
}

// completedAt finishes a Running analysis as Complete at when, as its runner
// would have.
func completedAt(t *testing.T, m *memstore.Store, runner string, a *v1.Analysis, when time.Time) {
	t.Helper()
	done := proto.Clone(a).(*v1.Analysis)
	done.Recorded, done.Status = timestamppb.New(when), v1.Analysis_Complete
	if err := m.UpdateAnalysis(context.Background(), runner, done); err != nil {
		t.Fatal(err)
	}
}

// revise records spec's revision 2 at when, confirmed, with a Running analysis
// of it bound to runner.
func revise(t *testing.T, c *client, m *memstore.Store, spec *v1.AnalysisSpec, runner string, when time.Time) *v1.Analysis {
	t.Helper()
	next := proto.Clone(spec).(*v1.AnalysisSpec)
	next.Revision, next.Recorded = 2, timestamppb.New(when)
	if err := m.UpdateAnalysisSpec(context.Background(), next); err != nil {
		t.Fatal(err)
	}
	c.confirm(spec, 2)
	a := &v1.Analysis{
		Id: store.NewID(store.AnalysisID), TopicId: spec.GetTopicId(), AnalysisSpecId: spec.GetId(), SpecRevision: 2,
		UserId: runner, Sandbox: v1.AnalysisSandbox_StatsPython, Status: v1.Analysis_Running,
	}
	if err := m.CreateAnalysis(context.Background(), a, runner); err != nil {
		t.Fatal(err)
	}
	return a
}

// afterResultSeen posts req and reads each fit's after_result_seen.
func afterResultSeen(t *testing.T, c *client, req *v1.AnalysisUpdateRequest) []bool {
	t.Helper()
	var got v1.Analysis
	decode(t, c.post(req), &got)
	var seen []bool
	for _, f := range got.GetReceipt().GetFits() {
		seen = append(seen, f.GetAfterResultSeen())
	}
	return seen
}

// TestUpdateAnalysisAfterResultOfAnotherSpec: a result of another spec is not
// one of this spec's.
func TestUpdateAnalysisAfterResultOfAnotherSpec(t *testing.T) {
	ctx := context.Background()
	c, topicID, m := analysesUp(t)
	specA := c.spec(specContent(topicID))
	runner := specA.GetUserId()
	completedAt(t, m, runner, running(t, c, m, specA, runner), testNow.Add(time.Hour))

	specB := proto.Clone(specA).(*v1.AnalysisSpec)
	specB.Id, specB.Recorded = store.NewID(store.AnalysisSpecID), timestamppb.New(testNow.Add(2*time.Hour))
	if err := m.CreateAnalysisSpec(ctx, specB); err != nil {
		t.Fatal(err)
	}
	c.confirm(specB, 1)
	b := &v1.Analysis{
		Id: store.NewID(store.AnalysisID), TopicId: topicID, AnalysisSpecId: specB.GetId(), SpecRevision: 1,
		UserId: runner, Sandbox: v1.AnalysisSandbox_StatsPython, Status: v1.Analysis_Running,
	}
	if err := m.CreateAnalysis(ctx, b, runner); err != nil {
		t.Fatal(err)
	}
	req := complete(b, 5)
	req.Receipt.Fits[0].AfterResultSeen = true
	if seen := afterResultSeen(t, c, req); !slices.Equal(seen, []bool{false}) {
		t.Errorf("after_result_seen = %v, want [false]", seen)
	}
}

// TestUpdateAnalysisAfterResultPerFit: each fit is judged by its own revision.
func TestUpdateAnalysisAfterResultPerFit(t *testing.T) {
	done := testNow.Add(time.Hour)
	c, topicID, m := analysesUp(t)
	spec := c.spec(specContent(topicID))
	runner := spec.GetUserId()
	completedAt(t, m, runner, running(t, c, m, spec, runner), done)
	a := revise(t, c, m, spec, runner, done.Add(time.Minute))
	req := complete(a, 5)
	req.Receipt.Fits = []*v1.AnalysisReceipt_Fit{{SpecRevision: 1, AfterResultSeen: true}, {SpecRevision: 2}}
	if seen := afterResultSeen(t, c, req); !slices.Equal(seen, []bool{false, true}) {
		t.Errorf("after_result_seen = %v, want [false true]", seen)
	}
}

// listFails is a store whose analyses cannot be listed.
type listFails struct{ *memstore.Store }

func (listFails) ListAnalyses(context.Context, string) ([]*v1.Analysis, error) {
	return nil, errors.New("listing fails")
}

// TestUpdateAnalysisFailedNeedsNoList: a Failed post holds no fit, so it never
// reads the topic's analyses.
func TestUpdateAnalysisFailedNeedsNoList(t *testing.T) {
	m := memstore.New(nil)
	c := signedUpWith(t, Config{Store: m, Analyses: listFails{m}, Runs: m})
	topicID := c.topic()
	holdRunAs(t, m, topicID, "run-1")
	spec := c.spec(specContent(topicID))
	a := running(t, c, m, spec, spec.GetUserId())
	rec := c.post(&v1.AnalysisUpdateRequest{TopicId: a.GetTopicId(), AnalysisId: a.GetId(), Status: v1.Analysis_Failed, Error: "boom"})
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}
