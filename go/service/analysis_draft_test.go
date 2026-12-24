package service

import (
	"net/http"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestConfirmedParts(t *testing.T) {
	complete := func() *v1.AnalysisSpec {
		return &v1.AnalysisSpec{Selection: &v1.AnalysisSelection{
			Outcome: filterOn("o", "x"), Exposure: filterOn("e", "x"), Comparator: filterOn("c", "x"), Measure: v1.AnalysisMeasure_OddsRatio,
		}}
	}
	if why := confirmedParts(complete()); why != "" {
		t.Errorf("a complete selection is refused: %q", why)
	}
	for _, tt := range []struct {
		name  string
		unset func(*v1.AnalysisSelection)
		want  string
	}{
		{"outcome", func(s *v1.AnalysisSelection) { s.Outcome = nil }, "the selection has no outcome"},
		{"exposure", func(s *v1.AnalysisSelection) { s.Exposure = nil }, "the selection has no exposure"},
		{"comparator", func(s *v1.AnalysisSelection) { s.Comparator = nil }, "the selection has no comparator"},
		{"measure", func(s *v1.AnalysisSelection) { s.Measure = v1.AnalysisMeasure_Unspecified }, "the selection has no measure"},
	} {
		t.Run("error - no "+tt.name, func(t *testing.T) {
			spec := complete()
			tt.unset(spec.Selection)
			if why := confirmedParts(spec); why != tt.want {
				t.Errorf("confirmedParts = %q, want %q", why, tt.want)
			}
		})
	}
	if why := confirmedParts(&v1.AnalysisSpec{}); why == "" {
		t.Error("a spec with no selection is not refused")
	}
}

// A draft is saved by an update too, and the run's checks keep every row an
// unset clause would filter.
func TestUpdateAnalysisSpecSavesADraft(t *testing.T) {
	c, topicID, _ := analysesUp(t)
	for _, tt := range []struct {
		name  string
		unset func(*v1.AnalysisSelection)
	}{
		{"no outcome", func(s *v1.AnalysisSelection) { s.Outcome = nil }},
		{"no exposure", func(s *v1.AnalysisSelection) { s.Exposure = nil }},
		{"no comparator", func(s *v1.AnalysisSelection) { s.Comparator = nil }},
		{"no measure", func(s *v1.AnalysisSelection) { s.Measure = v1.AnalysisMeasure_Unspecified }},
		{"no clause and no measure", func(s *v1.AnalysisSelection) {
			s.Outcome, s.Exposure, s.Comparator, s.Measure = nil, nil, nil, v1.AnalysisMeasure_Unspecified
		}},
	} {
		t.Run("success - "+tt.name, func(t *testing.T) {
			latest := c.spec(specContent(topicID))
			draft := specContent(topicID)
			tt.unset(draft.Selection)
			var got v1.AnalysisSpec
			decode(t, c.edit(latest, 1, draft), &got)
			if got.GetRevision() != 2 {
				t.Errorf("revision = %d, want 2", got.GetRevision())
			}
			if rec := c.confirm(&got, 2); rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "incomplete" {
				t.Errorf("confirming it = %d %q, want 422 incomplete", rec.Code, errorCode(t, rec))
			}
		})
	}
}

// CreateAnalysis answers 422 incomplete for a confirmed revision that lacks a
// part, however it came to be confirmed.
func TestCreateAnalysisRefusesAnIncompleteRevision(t *testing.T) {
	c, topicID, m := analysesUp(t)
	content := specContent(topicID)
	content.Selection.Measure = v1.AnalysisMeasure_Unspecified
	spec := c.spec(content)
	if err := m.SetAnalysisConfirmation(t.Context(), &v1.AnalysisConfirmation{
		Recorded: timestamppb.New(time.Now()), TopicId: topicID, AnalysisSpecId: spec.GetId(), Revision: 1, UserId: spec.GetUserId(),
	}); err != nil {
		t.Fatal(err)
	}
	rec := c.do("POST", "/topic/"+topicID+"/analysis", &v1.AnalysisCreateRequest{
		TopicId: topicID, AnalysisSpecId: spec.GetId(), SpecRevision: 1, Sandbox: v1.AnalysisSandbox_StatsR,
	})
	if rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "incomplete" {
		t.Errorf("create = %d %q, want 422 incomplete", rec.Code, errorCode(t, rec))
	}
}
