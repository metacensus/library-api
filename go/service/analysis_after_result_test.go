package service

import (
	"context"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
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
