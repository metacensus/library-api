package service

import (
	"net/http"
	"slices"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/proto"
)

// countsContent is specContent pooling from counts: the exposure and the
// comparator read one field, and each study names its two arm rows.
func countsContent(topicID string) *v1.AnalysisSpecCreateRequest {
	req := specContent(topicID)
	req.Selection.Exposure = filterOn("arm", "voc:exposed")
	req.Selection.Comparator = filterOn("arm", "voc:unexposed")
	req.Selection.Counts = &v1.AnalysisCounts{Events: "n_events", Total: "n_total"}
	req.Comparability.Studies = []*v1.AnalysisComparability_Study{
		{PaperId: "papr:a", ExposedRowId: "arm-a1", ComparatorRowId: "arm-a2"},
		{PaperId: "papr:b", ExposedRowId: "arm-b1", ComparatorRowId: "arm-b2"},
	}
	return req
}

func TestCountsSpecRefuses(t *testing.T) {
	for _, tt := range []struct {
		name  string
		fault func(*v1.AnalysisSpecCreateRequest)
	}{
		{"counts without events", func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Counts.Events = "" }},
		{"counts without a total", func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Counts.Total = "" }},
		{"counts with a study naming a row", func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Studies[0].RowId = "row-1" }},
		{"counts with a study naming only the exposed arm", func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Studies[0].ComparatorRowId = "" }},
		{"counts with a study naming only the comparator arm", func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Studies[0].ExposedRowId = "" }},
		{"counts with a study naming one row as both arms", func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Studies[0].ComparatorRowId = "arm-a1" }},
		{"no counts with a study naming an arm", func(r *v1.AnalysisSpecCreateRequest) {
			r.Selection.Counts = nil
			r.Selection.Comparator = filterOn("comparator", "voc:unexposed")
			r.Comparability.Studies[0].RowId = "row-1"
		}},
		{"the exposure and the comparator on one field without counts", func(r *v1.AnalysisSpecCreateRequest) {
			r.Selection.Counts = nil
			r.Comparability.Studies = nil
		}},
		{"the exposure and the comparator sharing a value", func(r *v1.AnalysisSpecCreateRequest) {
			r.Selection.Comparator.Values = []string{"voc:unexposed", "voc:exposed"}
		}},
		{"the exposure and a filter on one field under counts", func(r *v1.AnalysisSpecCreateRequest) {
			r.Selection.Filters = append(r.Selection.Filters, filterOn("arm", "voc:other"))
		}},
	} {
		t.Run("error - "+tt.name, func(t *testing.T) {
			c, topicID, _ := analysesUp(t)
			held := c.spec(countsContent(topicID))
			req := countsContent(topicID)
			tt.fault(req)
			rec := c.do("POST", "/topic/"+topicID+"/analysis-spec", req)
			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "spec_invalid" {
				t.Errorf("create = %d %q, want 400 spec_invalid", rec.Code, errorCode(t, rec))
			}
			rec = c.edit(held, 1, req)
			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "spec_invalid" {
				t.Errorf("update = %d %q, want 400 spec_invalid", rec.Code, errorCode(t, rec))
			}
		})
	}
}

func TestCountsSpecChanges(t *testing.T) {
	c, topicID, _ := analysesUp(t)
	content := countsContent(topicID)
	created := c.spec(content)
	if created.GetSelection().GetCounts().GetEvents() != "n_events" || created.GetComparability().GetStudies()[0].GetExposedRowId() != "arm-a1" {
		t.Fatalf("created = %v", created)
	}

	edited := proto.Clone(content).(*v1.AnalysisSpecCreateRequest)
	edited.Comparability.Studies[1].ExposedRowId = "arm-b3"
	edited.Selection.Counts.Total = "n_denominator"
	edited.Selection.Tally = "n_total"
	edited.Sandbox = v1.AnalysisSandbox_StatsR
	var second v1.AnalysisSpec
	decode(t, c.edit(created, 1, edited), &second)
	want := []*v1.AnalysisSpec_Change{
		{Part: v1.AnalysisSpec_Study, Key: "papr:b", Kind: v1.AnalysisSpec_Change_Changed},
		{Part: v1.AnalysisSpec_Sandbox, Kind: v1.AnalysisSpec_Change_Changed},
		{Part: v1.AnalysisSpec_Counts, Kind: v1.AnalysisSpec_Change_Changed},
		{Part: v1.AnalysisSpec_Tally, Kind: v1.AnalysisSpec_Change_Changed},
	}
	if !slices.EqualFunc(second.GetChanges(), want, func(a, b *v1.AnalysisSpec_Change) bool { return proto.Equal(a, b) }) {
		t.Errorf("changes = %v, want %v", second.GetChanges(), want)
	}
}

func TestUpdateAnalysisCounts(t *testing.T) {
	// armed is a result of a pool of two studies, each naming its arm pair.
	armed := func(a *v1.Analysis) *v1.AnalysisUpdateRequest {
		req := complete(a, 2)
		for i, row := range req.Findings[0].PooledEstimate.Rows {
			row.RowId = ""
			row.PaperId = []string{"papr:a", "papr:b"}[i]
			row.ExposedRowId = []string{"arm-a1", "arm-b1"}[i]
			row.ComparatorRowId = []string{"arm-a2", "arm-b2"}[i]
		}
		return req
	}
	for _, tt := range []struct {
		name   string
		counts bool
		fault  func(*v1.AnalysisUpdateRequest)
		want   int
	}{
		{"success - arm pairs under counts", true, func(*v1.AnalysisUpdateRequest) {}, http.StatusOK},
		{"error - a row under counts", true, func(r *v1.AnalysisUpdateRequest) { r.Findings[0].PooledEstimate.Rows[0].RowId = "row-0" }, http.StatusBadRequest},
		{"error - an arm pair that is not its study's", true, func(r *v1.AnalysisUpdateRequest) {
			r.Findings[0].PooledEstimate.Rows[0].ComparatorRowId = "arm-b2"
		}, http.StatusBadRequest},
		{"error - no arms under counts", true, func(r *v1.AnalysisUpdateRequest) {
			r.Findings[0].PooledEstimate.Rows[0].ExposedRowId = ""
			r.Findings[0].PooledEstimate.Rows[0].ComparatorRowId = ""
		}, http.StatusBadRequest},
		{"error - an arm pair of a paper with no study", true, func(r *v1.AnalysisUpdateRequest) { r.Findings[0].PooledEstimate.Rows[0].PaperId = "papr:z" }, http.StatusBadRequest},
		{"error - an arm pair under no counts", false, func(r *v1.AnalysisUpdateRequest) {
			r.Findings[0].PooledEstimate.Rows[0].RowId = "row-0"
		}, http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, topicID, m := analysesUp(t)
			content := countsContent(topicID)
			if !tt.counts {
				content = specContent(topicID)
			}
			spec := c.spec(content)
			a := running(t, c, m, spec, spec.GetUserId())
			req := armed(a)
			tt.fault(req)
			rec := c.post(req)
			code := ""
			if rec.Code != http.StatusOK {
				code = errorCode(t, rec)
			}
			if rec.Code != tt.want || (tt.want == http.StatusBadRequest && code != "analysis_invalid") {
				t.Errorf("status = %d %q, want %d", rec.Code, code, tt.want)
			}
		})
	}
}
