package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
)

func field(name, typ, vocabulary string) *v1.RunFrame_Field {
	return &v1.RunFrame_Field{Name: name, Type: typ, Vocabulary: vocabulary}
}

func armRow(key, parent string) *v1.ResultRow {
	return &v1.ResultRow{Entity: "arm", Key: key, ParentKey: parent}
}

func vocabularyOf(topicID, runID, name string, ids ...string) *v1.Vocabulary {
	v := &v1.Vocabulary{Id: store.NewID(store.VocabularyID), TopicId: topicID, RunId: runID, Name: name}
	for _, id := range ids {
		v.Entries = append(v.Entries, &v1.VocabularyEntry{Id: id})
	}
	return v
}

// holdRun stores a run of the topic that specContent and countsContent select
// from. Its schema version "1" has the entities batch, arm, slip (whose
// n_events is a string) and bare (with no counts field); papers papr:a and
// papr:b hold results, and papr:d is read with none.
func holdRun(t *testing.T, m *memstore.Store, topicID string) *v1.Run {
	t.Helper()
	run := &v1.Run{
		Id: store.NewID(store.RunID), TopicId: topicID,
		Papers: []*v1.RunPaper{{PaperId: "papr:a"}, {PaperId: "papr:b"}, {PaperId: "papr:d"}},
		Frames: []*v1.RunFrame{{Version: "1", Entities: []*v1.RunFrame_Entity{
			{Name: "batch"},
			{Name: "arm", Parent: "batch", Fields: []*v1.RunFrame_Field{
				field("outcome", "string", "arm.outcome"), field("genotype", "string", "arm.genotype"),
				field("comparator", "string", "arm.comparator"), field("design", "string", "arm.design"),
				field("arm", "string", "arm.arm"), field("n_events", "integer", ""), field("n_total", "quantity", ""),
			}},
			{Name: "slip", Parent: "batch", Fields: []*v1.RunFrame_Field{field("n_events", "string", ""), field("n_total", "integer", "")}},
			{Name: "bare", Parent: "batch", Fields: []*v1.RunFrame_Field{field("label", "string", "")}},
		}}},
	}
	armA := armRow("row-1", "batch-a")
	armA.Cells = []*v1.ResultCell{{Field: "n_events"}}
	results := []*v1.Result{
		{PaperId: "papr:a", SchemaVersion: "1", Rows: []*v1.ResultRow{
			armA, armRow("arm-a1", "batch-a"), armRow("arm-a2", "batch-a"), armRow("arm-a3", "batch-other"),
			{Entity: "slip", Key: "slip-1", ParentKey: "batch-a"}, {Entity: "slip", Key: "slip-2", ParentKey: "batch-a"},
			{Entity: "bare", Key: "bare-1", ParentKey: "batch-a"}, {Entity: "bare", Key: "bare-2", ParentKey: "batch-a"},
		}},
		{PaperId: "papr:b", SchemaVersion: "1", Rows: []*v1.ResultRow{armRow("row-2", "batch-b"), armRow("arm-b1", "batch-b"), armRow("arm-b2", "batch-b")}},
	}
	ctx := context.Background()
	if err := m.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		r.Id, r.TopicId, r.RunId = store.NewID(store.ResultID), topicID, run.GetId()
		if err := m.CreateResult(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range []*v1.Vocabulary{
		vocabularyOf(topicID, run.GetId(), "arm.outcome", "grade_3"),
		vocabularyOf(topicID, run.GetId(), "arm.genotype", "DPYD*2A"),
		vocabularyOf(topicID, run.GetId(), "arm.comparator", "non_carriers"),
		vocabularyOf(topicID, run.GetId(), "arm.design", "cohort"),
		vocabularyOf(topicID, run.GetId(), "arm.arm", "voc:exposed", "voc:unexposed", "voc:other"),
	} {
		if err := m.CreateVocabulary(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	return run
}

// TestSpecChecksItsRun: a create, an update and a chat proposal refuse the
// same content with 422 invalid_content, for what the selection's run does not
// hold.
func TestSpecChecksItsRun(t *testing.T) {
	arms := func(paper, exposed, comparator string) func(*v1.AnalysisSpecCreateRequest) {
		return func(r *v1.AnalysisSpecCreateRequest) {
			r.Comparability.Studies = []*v1.AnalysisComparability_Study{{PaperId: paper, ExposedRowId: exposed, ComparatorRowId: comparator}}
		}
	}
	for _, tt := range []struct {
		name   string
		counts bool
		fault  func(*v1.AnalysisSpecCreateRequest)
		want   int
	}{
		{name: "success - rows the run holds", want: http.StatusOK},
		{name: "success - arm rows of one parent", counts: true, want: http.StatusOK},
		{name: "success - arm rows of one paper under different parents", counts: true, want: http.StatusOK, fault: arms("papr:a", "arm-a1", "arm-a3")},
		{name: "error - a run the topic does not hold", want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.RunId = store.NewID(store.RunID) }},
		{name: "error - a schema version the run does not hold", want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.SchemaVersion = "9" }},
		{name: "error - an outcome on a field the schema lacks", want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Outcome = filterOn("nope", "grade_3") }},
		{name: "error - a filter on a field the schema lacks", want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{filterOn("nope", "cohort")}
			}},
		{name: "error - an outcome value its vocabulary lacks", want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Outcome = filterOn("outcome", "grade_9") }},
		{name: "error - a filter value its vocabulary lacks", want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{filterOn("design", "cohort", "rct")}
			}},
		{name: "error - a study of a paper the run does not hold", want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Comparability.Studies[0] = &v1.AnalysisComparability_Study{PaperId: "papr:c", RowId: "row-1"}
			}},
		{name: "error - a study row the run does not hold", want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Studies[0].RowId = "row-9" }},
		{name: "error - a study row of another paper", want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Studies[0].RowId = "row-2" }},
		{name: "error - a study of a paper with no result", want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Comparability.Studies[0] = &v1.AnalysisComparability_Study{PaperId: "papr:d", RowId: "row-1"}
			}},
		{name: "error - a counts field the schema lacks", counts: true, want: http.StatusUnprocessableEntity,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Counts.Events = "nope" }},
		{name: "error - an arm row the run does not hold", counts: true, want: http.StatusUnprocessableEntity, fault: arms("papr:a", "arm-a1", "arm-a9")},
		{name: "error - an arm row of another paper", counts: true, want: http.StatusUnprocessableEntity, fault: arms("papr:a", "arm-a1", "arm-b1")},
		{name: "error - a counts field that is not an integer or a quantity", counts: true, want: http.StatusUnprocessableEntity, fault: arms("papr:a", "slip-1", "slip-2")},
		{name: "error - a counts field the arm rows' entity lacks", counts: true, want: http.StatusUnprocessableEntity, fault: arms("papr:a", "bare-1", "bare-2")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cv := conversationUp(t)
			content := func() *v1.AnalysisSpecCreateRequest {
				c := cv.content()
				if tt.counts {
					c = countsContent(cv.topicID)
					c.Selection.RunId = cv.runID
				}
				c.Sandbox = v1.AnalysisSandbox_StatsPython
				return c
			}
			held := cv.member.spec(content())
			decode(t, cv.send(held, "Why?", nil), &v1.AnalysisChatMessage{})
			faulty := content()
			if tt.fault != nil {
				tt.fault(faulty)
			}

			// The reply goes first: a successful update is a revision past its base.
			reply := cv.reply(cv.worker, held, &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: &v1.AnalysisChatMessage_Proposal{
				BaseRevision: 1, Question: faulty.GetQuestion(), Selection: faulty.GetSelection(), Comparability: faulty.GetComparability(),
				Plan: faulty.GetPlan(), Sandbox: faulty.GetSandbox(),
			}})
			for route, rec := range map[string]*httptest.ResponseRecorder{
				"reply":  reply,
				"create": cv.member.do("POST", "/topic/"+cv.topicID+"/analysis-spec", faulty),
				"update": cv.member.edit(held, 1, faulty),
			} {
				if rec.Code != tt.want || (tt.want != http.StatusOK && errorCode(t, rec) != "invalid_content") {
					t.Errorf("%s = %d %s, want %d invalid_content", route, rec.Code, rec.Body.String(), tt.want)
				}
			}
		})
	}
}

// readingRuns records the papers whose results are read.
type readingRuns struct {
	*memstore.Store
	papers []string
}

func (r *readingRuns) ListResults(ctx context.Context, topicID, runID, paperID string) ([]*v1.Result, error) {
	r.papers = append(r.papers, paperID)
	return r.Store.ListResults(ctx, topicID, runID, paperID)
}

// A spec's check reads the results of the papers whose studies name a row, one
// paper at a time, and no others.
func TestSpecChecksReadOnlyItsStudiesResults(t *testing.T) {
	m := memstore.New(nil)
	runs := &readingRuns{Store: m}
	c := signedUpWith(t, Config{Store: m, Analyses: m, Runs: runs})
	topicID := c.topic()
	content := specContent(topicID)
	content.Selection.RunId = holdRun(t, m, topicID).GetId()
	content.Comparability.Studies = []*v1.AnalysisComparability_Study{{PaperId: "papr:a", RowId: "row-1"}, {PaperId: "papr:d"}}
	c.spec(content)
	if want := []string{"papr:a"}; !slices.Equal(runs.papers, want) {
		t.Errorf("results read of papers %v, want %v", runs.papers, want)
	}
}
