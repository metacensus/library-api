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

// layout is a run whose rows nest one way, with the spec content that
// compares two of its arm rows.
type layout struct {
	frame     *v1.RunFrame
	vocabs    map[string][]string // entry ids by vocabulary name
	results   map[string][]*v1.ResultRow
	selection func() *v1.AnalysisSelection
}

func entity(name, parent string, fields ...*v1.RunFrame_Field) *v1.RunFrame_Entity {
	return &v1.RunFrame_Entity{Name: name, Parent: parent, Fields: fields}
}

func row(entity, key, parent string, cells ...*v1.ResultCell) *v1.ResultRow {
	return &v1.ResultRow{Entity: entity, Key: key, ParentKey: parent, Cells: cells}
}

func termCell(field, vocabulary, id, printed string) *v1.ResultCell {
	return &v1.ResultCell{Field: field, Values: []*v1.Value{{Kind: v1.Value_Term, Term: &v1.ValueTerm{Vocabulary: vocabulary, Id: id, Printed: printed}}}}
}

// holdLayout stores the layout's run, its papers and its vocabularies.
func holdLayout(t *testing.T, m *memstore.Store, topicID string, l layout) string {
	t.Helper()
	run := &v1.Run{Id: store.NewID(store.RunID), TopicId: topicID, Frames: []*v1.RunFrame{l.frame}}
	for paper := range l.results {
		run.Papers = append(run.Papers, &v1.RunPaper{PaperId: paper})
	}
	ctx := context.Background()
	if err := m.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	for paper, rows := range l.results {
		r := &v1.Result{Id: store.NewID(store.ResultID), TopicId: topicID, RunId: run.GetId(), PaperId: paper, SchemaVersion: l.frame.GetVersion(), Rows: rows}
		if err := m.CreateResult(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	for name, ids := range l.vocabs {
		if err := m.CreateVocabulary(ctx, vocabularyOf(topicID, run.GetId(), name, ids...)); err != nil {
			t.Fatal(err)
		}
	}
	return run.GetId()
}

// A comparison the run lays out either way is saved through create, update and
// a proposal.
func TestSpecSavesGenuineComparisons(t *testing.T) {
	// Both arm rows sit under one outcome row, which holds the outcome field;
	// the arm rows hold the group's label, events and total.
	shared := layout{
		frame: &v1.RunFrame{Version: "1", Entities: []*v1.RunFrame_Entity{
			entity("study", ""),
			entity("outcome", "study", field("outcome", "string", "outcome.outcome")),
			entity("result", "outcome", field("label", "string", "result.label"), field("events", "integer", ""), field("total", "integer", "")),
		}},
		vocabs: map[string][]string{"outcome.outcome": {"o-1"}, "result.label": {"lbl-x", "lbl-y"}},
		results: map[string][]*v1.ResultRow{"papr:a": {
			row("study", "s1", ""),
			row("outcome", "o1", "s1", termCell("outcome", "outcome.outcome", "o-1", "")),
			row("result", "r1", "o1", termCell("label", "result.label", "lbl-x", "")),
			row("result", "r2", "o1", termCell("label", "result.label", "lbl-y", "")),
		}},
		selection: func() *v1.AnalysisSelection {
			return &v1.AnalysisSelection{
				Outcome: filterOn("outcome", "o-1"), Exposure: filterOn("label", "lbl-x"), Comparator: filterOn("label", "lbl-y"),
			}
		},
	}
	// Each arm row sits under its own group, both groups in one cohort; the arm
	// rows hold the outcome field, events and total, the group its label, and
	// the cohort a field a filter reads.
	separate := layout{
		frame: &v1.RunFrame{Version: "1", Entities: []*v1.RunFrame_Entity{
			entity("study", ""),
			entity("cohort", "study", field("setting", "string", "cohort.setting")),
			entity("group", "cohort", field("label", "string", "group.label")),
			entity("result", "group", field("outcome", "string", "result.outcome"), field("events", "integer", ""), field("total", "integer", "")),
		}},
		vocabs: map[string][]string{"cohort.setting": {"set-1"}, "group.label": {"lbl-x", "lbl-y"}, "result.outcome": {"o-1"}},
		results: map[string][]*v1.ResultRow{
			"papr:a": { // arm rows with no value in the outcome field
				row("study", "s1", ""), row("cohort", "c1", "s1", termCell("setting", "cohort.setting", "set-1", "")),
				row("group", "g1", "c1", termCell("label", "group.label", "lbl-x", "")), row("group", "g2", "c1", termCell("label", "group.label", "lbl-y", "")),
				row("result", "r1", "g1"), row("result", "r2", "g2", &v1.ResultCell{Field: "outcome"}),
			},
			"papr:b": { // an outcome that is a term with printed text and no id
				row("study", "s2", ""), row("cohort", "c2", "s2", termCell("setting", "cohort.setting", "set-1", "")),
				row("group", "g3", "c2", termCell("label", "group.label", "lbl-x", "")), row("group", "g4", "c2", termCell("label", "group.label", "lbl-y", "")),
				row("result", "r3", "g3", termCell("outcome", "result.outcome", "", "printed words")),
				row("result", "r4", "g4", termCell("outcome", "result.outcome", "", "printed words")),
			},
			"papr:c": { // an outcome with an id
				row("study", "s3", ""), row("cohort", "c3", "s3", termCell("setting", "cohort.setting", "set-1", "")),
				row("group", "g5", "c3", termCell("label", "group.label", "lbl-x", "")), row("group", "g6", "c3", termCell("label", "group.label", "lbl-y", "")),
				row("result", "r5", "g5", termCell("outcome", "result.outcome", "o-1", "")),
				row("result", "r6", "g6", termCell("outcome", "result.outcome", "o-1", "")),
			},
		},
		selection: func() *v1.AnalysisSelection {
			return &v1.AnalysisSelection{
				Outcome: filterOn("outcome", "o-1"), Exposure: filterOn("label", "lbl-x"), Comparator: filterOn("label", "lbl-y"),
				Filters: []*v1.AnalysisFilter{filterOn("setting", "set-1")},
			}
		},
	}
	for _, tt := range []struct {
		name   string
		layout layout
		paper  string
		arms   [2]string
	}{
		{"success - both arm rows under one outcome row", shared, "papr:a", [2]string{"r1", "r2"}},
		{"success - each arm row under its own group", separate, "papr:c", [2]string{"r5", "r6"}},
		{"success - arm rows with no value in the outcome field", separate, "papr:a", [2]string{"r1", "r2"}},
		{"success - an outcome term with printed text and no id", separate, "papr:b", [2]string{"r3", "r4"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cv := conversationUp(t)
			content := specContent(cv.topicID)
			content.Selection = tt.layout.selection()
			content.Selection.RunId, content.Selection.SchemaVersion = holdLayout(t, cv.m, cv.topicID, tt.layout), "1"
			content.Selection.Measure = v1.AnalysisMeasure_OddsRatio
			content.Selection.Counts = &v1.AnalysisCounts{Events: "events", Total: "total"}
			content.Comparability = &v1.AnalysisComparability{Studies: []*v1.AnalysisComparability_Study{
				{PaperId: tt.paper, ExposedRowId: tt.arms[0], ComparatorRowId: tt.arms[1]},
			}}
			content.Sandbox = v1.AnalysisSandbox_StatsPython

			held := cv.member.spec(content)
			decode(t, cv.send(held, "Why?", nil), &v1.AnalysisChatMessage{})
			reply := cv.reply(cv.worker, held, &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: &v1.AnalysisChatMessage_Proposal{
				BaseRevision: 1, Question: content.GetQuestion(), Selection: content.GetSelection(), Comparability: content.GetComparability(),
				Plan: content.GetPlan(), Sandbox: content.GetSandbox(),
			}})
			for route, rec := range map[string]*httptest.ResponseRecorder{
				"reply":  reply,
				"create": cv.member.do("POST", "/topic/"+cv.topicID+"/analysis-spec", content),
				"update": cv.member.edit(held, 1, content),
			} {
				if rec.Code != http.StatusOK {
					t.Errorf("%s = %d %s, want 200", route, rec.Code, rec.Body.String())
				}
			}
		})
	}
}
