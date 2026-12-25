package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
)

func field(name, typ, vocabulary string) *v1.RunFrame_Field {
	return &v1.RunFrame_Field{Name: name, Type: typ, Vocabulary: vocabulary}
}

func armRow(key, parent string) *v1.ResultRow {
	return &v1.ResultRow{Entity: "arm", Key: key, ParentKey: parent}
}

func notIn(field string, values ...string) *v1.AnalysisFilter {
	return &v1.AnalysisFilter{Field: field, Operator: v1.AnalysisFilter_NotIn, Values: values}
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
	return holdRunAs(t, m, topicID, store.NewID(store.RunID))
}

// holdRunAs is holdRun under the id it is given.
func holdRunAs(t *testing.T, m *memstore.Store, topicID, id string) *v1.Run {
	t.Helper()
	run := &v1.Run{
		Id: id, TopicId: topicID,
		Papers: []*v1.RunPaper{{PaperId: "papr:a"}, {PaperId: "papr:b"}, {PaperId: "papr:d"}, {PaperId: "papr:e"}},
		Frames: []*v1.RunFrame{{Version: "1", Entities: []*v1.RunFrame_Entity{
			{Name: "batch"},
			{Name: "arm", Parent: "batch", Fields: []*v1.RunFrame_Field{
				field("outcome", "string", "arm.outcome"), field("genotype", "string", "arm.genotype"),
				field("comparator", "string", "arm.comparator"), field("design", "string", "arm.design"),
				field("arm", "string", "arm.arm"), field("n_events", "integer", ""), field("n_total", "quantity", ""),
				field("n_denominator", "integer", ""), field("note", "string", ""), field("retired", "string", "arm.retired"),
			}},
			{Name: "slip", Parent: "batch", Fields: []*v1.RunFrame_Field{field("n_events", "string", ""), field("n_total", "integer", "")}},
			{Name: "half", Parent: "batch", Fields: []*v1.RunFrame_Field{field("n_events", "integer", "")}},
			{Name: "bare", Parent: "batch", Fields: []*v1.RunFrame_Field{field("label", "string", "")}},
		}}},
	}
	// The rows of papr:a and papr:b hold the values specContent and countsContent
	// select. Under papr:a, batch-a holds the design its rows under it take;
	// arm-a3's own parent is held by no result.
	study := func(key, parent string, own ...*v1.ResultCell) *v1.ResultRow {
		return &v1.ResultRow{Entity: "arm", Key: key, ParentKey: parent, Cells: append([]*v1.ResultCell{
			termCell("outcome", "arm.outcome", "grade_3", ""), termCell("genotype", "arm.genotype", "DPYD*2A", ""),
			termCell("comparator", "arm.comparator", "non_carriers", ""),
		}, own...)}
	}
	design := termCell("design", "arm.design", "cohort", "")
	armOf := func(key, parent, arm string, own ...*v1.ResultCell) *v1.ResultRow {
		return &v1.ResultRow{Entity: "arm", Key: key, ParentKey: parent, Cells: append([]*v1.ResultCell{
			termCell("outcome", "arm.outcome", "grade_3", ""), termCell("arm", "arm.arm", arm, ""),
		}, own...)}
	}
	armA := study("row-1", "batch-a", &v1.ResultCell{Field: "n_events"})
	results := []*v1.Result{
		{PaperId: "papr:a", SchemaVersion: "1", Rows: []*v1.ResultRow{
			{Entity: "batch", Key: "batch-a", Cells: []*v1.ResultCell{design}}, {Entity: "batch", Key: "batch-other"},
			armA, armOf("arm-a1", "batch-a", "voc:exposed"), armOf("arm-a2", "batch-a", "voc:unexposed"), armOf("arm-a3", "batch-other", "voc:unexposed", design),
			{Entity: "slip", Key: "slip-1", ParentKey: "batch-a"}, {Entity: "slip", Key: "slip-2", ParentKey: "batch-a"},
			{Entity: "half", Key: "half-1", ParentKey: "batch-a"}, {Entity: "half", Key: "half-2", ParentKey: "batch-a"},
			{Entity: "bare", Key: "bare-1", ParentKey: "batch-a"}, {Entity: "bare", Key: "bare-2", ParentKey: "batch-a"},
		}},
		{PaperId: "papr:b", SchemaVersion: "1", Rows: []*v1.ResultRow{
			{Entity: "batch", Key: "batch-b"}, study("row-2", "batch-b", design), study("row-3", "batch-b", design),
			// A key held twice, and a row with no design under a parent held twice.
			study("row-dup", "batch-b", design), study("row-dup", "batch-b", design),
			{Entity: "batch", Key: "batch-dup", Cells: []*v1.ResultCell{design}}, {Entity: "batch", Key: "batch-dup", Cells: []*v1.ResultCell{design}},
			study("row-up", "batch-dup"), study("row-dangling", "batch-gone"),
			armOf("arm-b1", "batch-b", "voc:exposed", design), armOf("arm-b2", "batch-b", "voc:unexposed", design), armOf("arm-b3", "batch-b", "voc:exposed", design),
		}},
		// A result of another schema version.
		{PaperId: "papr:e", SchemaVersion: "2", Rows: []*v1.ResultRow{armRow("row-v2", "batch-e")}},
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
	retired := vocabularyOf(topicID, run.GetId(), "arm.retired", "new-id")
	retired.Retired = []*v1.Vocabulary_Retired{{OldId: "old-id", ReplacedBy: "new-id"}}
	for _, v := range []*v1.Vocabulary{
		retired,
		vocabularyOf(topicID, run.GetId(), "arm.outcome", "grade_3", "grade_1"),
		vocabularyOf(topicID, run.GetId(), "arm.genotype", "DPYD*2A", "other"),
		vocabularyOf(topicID, run.GetId(), "arm.comparator", "non_carriers", "other"),
		vocabularyOf(topicID, run.GetId(), "arm.design", "cohort", "inpatient"),
		vocabularyOf(topicID, run.GetId(), "arm.arm", "voc:exposed", "voc:unexposed", "voc:other"),
	} {
		if err := m.CreateVocabulary(ctx, v); err != nil {
			t.Fatal(err)
		}
	}
	return run
}

// saves posts content as a reply's proposal, a create and an update of a spec
// held at revision 1, and answers each route's response; the reply goes first,
// as a successful update is a revision past its base.
func saves(cv *conversing, held *v1.AnalysisSpec, content *v1.AnalysisSpecCreateRequest) map[string]*httptest.ResponseRecorder {
	cv.member.t.Helper()
	reply := cv.reply(cv.worker, held, &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: &v1.AnalysisChatMessage_Proposal{
		BaseRevision: 1, Question: content.GetQuestion(), Selection: content.GetSelection(), Comparability: content.GetComparability(),
		Plan: content.GetPlan(), Sandbox: content.GetSandbox(),
	}})
	return map[string]*httptest.ResponseRecorder{
		"reply":  reply,
		"create": cv.member.do("POST", "/topic/"+cv.topicID+"/analysis-spec", content),
		"update": cv.member.edit(held, 1, content),
	}
}

// fittingSpec is the content of a spec held at revision 1 of a session, and
// the spec; counts is the content that pools from counts.
func fittingSpec(cv *conversing, counts bool) (*v1.AnalysisSpecCreateRequest, *v1.AnalysisSpec) {
	cv.member.t.Helper()
	content := cv.content()
	if counts {
		content = countsContent(cv.topicID)
		content.Selection.RunId = cv.runID
	}
	content.Sandbox = v1.AnalysisSandbox_StatsPython
	held := cv.member.spec(content)
	decode(cv.member.t, cv.send(held, "Why?", nil), &v1.AnalysisChatMessage{})
	return content, held
}

// TestSpecChecksItsRun: a create, an update and a chat proposal answer the same
// for what the selection's run does or does not hold: 422 invalid_content, and
// a message naming the check that refused it.
func TestSpecChecksItsRun(t *testing.T) {
	arms := func(paper, exposed, comparator string) func(*v1.AnalysisSpecCreateRequest) {
		return func(r *v1.AnalysisSpecCreateRequest) {
			r.Comparability.Studies = []*v1.AnalysisComparability_Study{{PaperId: paper, ExposedRowId: exposed, ComparatorRowId: comparator}}
		}
	}
	unrefused := http.StatusOK
	for _, tt := range []struct {
		name   string
		counts bool
		fault  func(*v1.AnalysisSpecCreateRequest)
		want   int
		msg    string // in the refusal's message
	}{
		{name: "success - rows the run holds", want: unrefused},
		{name: "success - arm rows of one parent", counts: true, want: unrefused},
		{name: "success - arm rows of one paper under different parents", counts: true, want: unrefused, fault: arms("papr:a", "arm-a1", "arm-a3")},
		{name: "success - a value only the row's ancestor holds, under In", want: unrefused,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Studies = r.Comparability.Studies[:1] }},
		{name: "success - a NotIn filter on a field with no vocabulary", want: unrefused,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{notIn("note", "anything")}
			}},
		{name: "success - a NotIn filter on a field the rows have no value for", want: unrefused,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{notIn("retired", "new-id")}
			}},
		{name: "success - a NotIn filter on a value the rows do not hold", want: unrefused,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{notIn("design", "inpatient")}
			}},
		{name: "error - a filter value on a field with no vocabulary, the rows holding none", want: http.StatusUnprocessableEntity, msg: `row "row-1" of paper papr:a is not kept: the filter on "note"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{filterOn("note", "anything")}
			}},
		{name: "error - an outcome value the row does not hold", want: http.StatusUnprocessableEntity, msg: `row "row-1" of paper papr:a is not kept: the outcome on "outcome"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Outcome = filterOn("outcome", "grade_1") }},
		{name: "error - an exposure value the row does not hold", want: http.StatusUnprocessableEntity, msg: `is not kept: the exposure on "genotype"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Exposure = filterOn("genotype", "other") }},
		{name: "error - a comparator value the row does not hold", want: http.StatusUnprocessableEntity, msg: `is not kept: the comparator on "comparator"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Comparator = filterOn("comparator", "other") }},
		{name: "error - an In filter on a field the row has no value for", want: http.StatusUnprocessableEntity, msg: `is not kept: the filter on "retired"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{filterOn("retired", "new-id")}
			}},
		{name: "error - a NotIn filter on a value the row holds", want: http.StatusUnprocessableEntity, msg: `row "row-2" of paper papr:b is not kept: the filter on "design"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{notIn("design", "cohort")}
				r.Comparability.Studies = r.Comparability.Studies[1:]
			}},
		{name: "error - a NotIn filter on a value the row's ancestor holds", want: http.StatusUnprocessableEntity, msg: `row "row-1" of paper papr:a is not kept: the filter on "design"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{notIn("design", "cohort")}
			}},
		{name: "error - a study row only a result of another schema version holds", want: http.StatusUnprocessableEntity, msg: `row "row-v2" of paper papr:e is not kept`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Comparability.Studies[0] = &v1.AnalysisComparability_Study{PaperId: "papr:e", RowId: "row-v2"}
			}},
		{name: "error - a study row key the results hold twice", want: http.StatusUnprocessableEntity, msg: `row "row-dup" of paper papr:b is not kept: the results of the selection's schema version do not hold its key once`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Comparability.Studies = []*v1.AnalysisComparability_Study{{PaperId: "papr:b", RowId: "row-dup"}}
			}},
		{name: "success - a NotIn filter on a row whose parent key no row holds", want: unrefused,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{notIn("design", "inpatient")}
				r.Comparability.Studies = []*v1.AnalysisComparability_Study{{PaperId: "papr:b", RowId: "row-dangling"}}
			}},
		{name: "error - an In filter on a row whose parent key no row holds", want: http.StatusUnprocessableEntity, msg: `row "row-dangling" of paper papr:b is not kept: the filter on "design"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Comparability.Studies = []*v1.AnalysisComparability_Study{{PaperId: "papr:b", RowId: "row-dangling"}}
			}},
		{name: "error - a study row whose parent key the results hold twice", want: http.StatusUnprocessableEntity, msg: `row "row-up" of paper papr:b is not kept: the filter on "design" reads a parent key the results of the selection's schema version hold more than once`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Comparability.Studies = []*v1.AnalysisComparability_Study{{PaperId: "papr:b", RowId: "row-up"}}
			}},
		{name: "error - an exposed arm row the exposure does not keep", counts: true, want: http.StatusUnprocessableEntity, msg: `row "arm-a2" of paper papr:a is not kept: the exposure on "arm"`, fault: arms("papr:a", "arm-a2", "arm-a3")},
		{name: "error - a comparator arm row the comparator does not keep", counts: true, want: http.StatusUnprocessableEntity, msg: `row "arm-b3" of paper papr:b is not kept: the comparator on "arm"`, fault: arms("papr:b", "arm-b1", "arm-b3")},
		{name: "error - an arm row an outcome does not keep", counts: true, want: http.StatusUnprocessableEntity, msg: `is not kept: the outcome on "outcome"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Outcome = filterOn("outcome", "grade_1") }},
		{name: "error - an arm row a filter does not keep", counts: true, want: http.StatusUnprocessableEntity, msg: `is not kept: the filter on "retired"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{filterOn("retired", "new-id")}
			}},
		{name: "error - a run the topic does not hold", want: http.StatusUnprocessableEntity, msg: "holds no run",
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.RunId = store.NewID(store.RunID) }},
		{name: "error - a schema version the run does not hold", want: http.StatusUnprocessableEntity, msg: "holds no schema version",
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.SchemaVersion = "9" }},
		{name: "error - an outcome on a field the schema lacks", want: http.StatusUnprocessableEntity, msg: `the outcome on "nope" is not a field`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Outcome = filterOn("nope", "grade_3") }},
		{name: "error - an exposure on a field the schema lacks", want: http.StatusUnprocessableEntity, msg: `the exposure on "nope" is not a field`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Exposure = filterOn("nope", "DPYD*2A") }},
		{name: "error - a comparator on a field the schema lacks", want: http.StatusUnprocessableEntity, msg: `the comparator on "nope" is not a field`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Comparator = filterOn("nope", "non_carriers") }},
		{name: "error - a filter on a field the schema lacks", want: http.StatusUnprocessableEntity, msg: `the filter on "nope" is not a field`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{filterOn("nope", "cohort")}
			}},
		{name: "error - an outcome value its vocabulary lacks", want: http.StatusUnprocessableEntity, msg: `the outcome on "outcome" holds a value`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Outcome = filterOn("outcome", "grade_9") }},
		{name: "error - an exposure value its vocabulary lacks", want: http.StatusUnprocessableEntity, msg: `the exposure on "genotype" holds a value`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Exposure = filterOn("genotype", "DPYD*9") }},
		{name: "error - a comparator value its vocabulary lacks", want: http.StatusUnprocessableEntity, msg: `the comparator on "comparator" holds a value`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Comparator = filterOn("comparator", "carriers") }},
		{name: "error - a filter value its vocabulary lacks", want: http.StatusUnprocessableEntity, msg: `the filter on "design" holds a value`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{filterOn("design", "cohort", "rct")}
			}},
		{name: "error - a retired id of the vocabulary", want: http.StatusUnprocessableEntity, msg: `the filter on "retired" holds a value`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Filters = []*v1.AnalysisFilter{filterOn("retired", "old-id")}
			}},
		{name: "error - a study of a paper the run does not hold, naming a row", want: http.StatusUnprocessableEntity, msg: "does not hold paper papr:c",
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Comparability.Studies[0] = &v1.AnalysisComparability_Study{PaperId: "papr:c", RowId: "row-1"}
			}},
		{name: "error - a study of a paper the run does not hold, naming no row", want: http.StatusUnprocessableEntity, msg: "does not hold paper papr:c",
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Comparability.Studies[0] = &v1.AnalysisComparability_Study{PaperId: "papr:c"}
			}},
		{name: "error - a study row the run does not hold", want: http.StatusUnprocessableEntity, msg: `no row "row-9" of paper papr:a`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Studies[0].RowId = "row-9" }},
		{name: "error - a study row of another paper", want: http.StatusUnprocessableEntity, msg: `no row "row-2" of paper papr:a`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Studies[0].RowId = "row-2" }},
		{name: "error - a study of a paper with no result", want: http.StatusUnprocessableEntity, msg: `no row "row-1" of paper papr:d`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Comparability.Studies[0] = &v1.AnalysisComparability_Study{PaperId: "papr:d", RowId: "row-1"}
			}},
		{name: "error - a counts events field the schema lacks", counts: true, want: http.StatusUnprocessableEntity, msg: `the counts field "nope" is not a field of the schema`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Counts.Events = "nope" }},
		{name: "error - a counts total field the schema lacks", counts: true, want: http.StatusUnprocessableEntity, msg: `the counts field "nope" is not a field of the schema`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Counts.Total = "nope" }},
		{name: "error - a counts field the schema lacks, with no studies", counts: true, want: http.StatusUnprocessableEntity, msg: `the counts field "nope" is not a field of the schema`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Counts.Events = "nope"
				r.Comparability.Studies = nil
			}},
		{name: "error - a counts field that is no entity's integer or quantity, with no studies", counts: true, want: http.StatusUnprocessableEntity, msg: "an integer or a quantity in no entity",
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Counts.Events = "note"
				r.Comparability.Studies = nil
			}},
		{name: "error - an exposed arm row the run does not hold", counts: true, want: http.StatusUnprocessableEntity, msg: `no row "arm-a9" of paper papr:a`, fault: arms("papr:a", "arm-a9", "arm-a2")},
		{name: "error - a comparator arm row the run does not hold", counts: true, want: http.StatusUnprocessableEntity, msg: `no row "arm-a8" of paper papr:a`, fault: arms("papr:a", "arm-a1", "arm-a8")},
		{name: "error - an arm row of another paper", counts: true, want: http.StatusUnprocessableEntity, msg: `no row "arm-b1" of paper papr:a`, fault: arms("papr:a", "arm-a1", "arm-b1")},
		{name: "error - a counts field that is not an integer or a quantity in the arm rows' entity", counts: true, want: http.StatusUnprocessableEntity, msg: `of entity "slip" is neither an integer nor a quantity`,
			fault: arms("papr:a", "slip-1", "slip-2")},
		{name: "error - a counts events field the arm rows' entity lacks", counts: true, want: http.StatusUnprocessableEntity, msg: `the counts field "n_events" is not a field of the rows' entity "bare"`,
			fault: arms("papr:a", "bare-1", "bare-2")},
		{name: "error - a counts total field the arm rows' entity lacks", counts: true, want: http.StatusUnprocessableEntity, msg: `the counts field "n_total" is not a field of the rows' entity "half"`,
			fault: arms("papr:a", "half-1", "half-2")},
		{name: "error - a comparator arm entity lacking the count fields the exposed arm's has", counts: true, want: http.StatusUnprocessableEntity, msg: `of the rows' entity "bare"`,
			fault: arms("papr:a", "arm-a1", "bare-1")},
		{name: "error - an exposed arm entity lacking the count fields the comparator arm's has", counts: true, want: http.StatusUnprocessableEntity, msg: `of the rows' entity "bare"`,
			fault: arms("papr:a", "bare-1", "arm-a1")},
		{name: "success - a tally the study rows' entity holds as a quantity", want: unrefused,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Tally = "n_total" }},
		{name: "success - a tally the arm rows' entity holds as an integer", counts: true, want: unrefused,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Tally = "n_denominator" }},
		{name: "error - a tally the schema lacks", want: http.StatusUnprocessableEntity, msg: `the tally "nope" is not a field of the schema`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Tally = "nope" }},
		{name: "error - a tally that is no entity's integer or quantity", want: http.StatusUnprocessableEntity, msg: `the tally "note" is an integer or a quantity in no entity`,
			fault: func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Tally = "note" }},
		{name: "error - a tally the study row's entity lacks", want: http.StatusUnprocessableEntity, msg: `the tally "n_total" is not a field of the rows' entity "half"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Tally = "n_total"
				r.Comparability.Studies = []*v1.AnalysisComparability_Study{{PaperId: "papr:a", RowId: "half-1"}}
			}},
		{name: "error - a tally that is not an integer or a quantity in the study row's entity", want: http.StatusUnprocessableEntity, msg: `the tally "n_events" of entity "slip" is neither an integer nor a quantity`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Tally = "n_events"
				r.Comparability.Studies = []*v1.AnalysisComparability_Study{{PaperId: "papr:a", RowId: "slip-1"}}
			}},
		{name: "error - a tally the arm rows' entity lacks", counts: true, want: http.StatusUnprocessableEntity, msg: `the tally "n_denominator" is not a field of the rows' entity "slip"`,
			fault: func(r *v1.AnalysisSpecCreateRequest) {
				r.Selection.Counts.Events = "n_total"
				r.Selection.Tally = "n_denominator"
				arms("papr:a", "slip-1", "slip-2")(r)
			}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cv := conversationUp(t)
			content, held := fittingSpec(cv, tt.counts)
			if tt.fault != nil {
				tt.fault(content)
			}
			for route, rec := range saves(cv, held, content) {
				if rec.Code != tt.want || (tt.want != http.StatusOK && errorCode(t, rec) != "invalid_content") ||
					!strings.Contains(errorText(rec), tt.msg) {
					t.Errorf("%s = %d %s, want %d invalid_content naming %q", route, rec.Code, rec.Body.String(), tt.want, tt.msg)
				}
			}
		})
	}
}

// errorText is the message of a refusal's body.
func errorText(rec *httptest.ResponseRecorder) string {
	var body struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return body.Error
}

// versionedRuns serves every result of a paper twice, once as stored and once
// as a result of schema version "2" holding the same keys with other cells,
// parents and entities, as a store holding several versions of a paper's
// results would.
type versionedRuns struct{ *memstore.Store }

func (r *versionedRuns) ListResults(ctx context.Context, topicID, runID, paperID string) ([]*v1.Result, error) {
	results, err := r.Store.ListResults(ctx, topicID, runID, paperID)
	for _, res := range results {
		other := &v1.Result{Id: res.GetId() + "-2", TopicId: topicID, RunId: runID, PaperId: paperID, SchemaVersion: "2"}
		for _, row := range res.GetRows() {
			other.Rows = append(other.Rows, &v1.ResultRow{Entity: "bare", Key: row.GetKey(), ParentKey: "elsewhere"})
		}
		results = append(results, other)
	}
	return results, err
}

// A row is read from the results at the selection's schema version, never
// from another version's result that holds the same key.
func TestSpecReadsRowsOfItsSchemaVersion(t *testing.T) {
	for _, counts := range []bool{false, true} {
		t.Run(map[bool]string{false: "study rows", true: "arm rows"}[counts], func(t *testing.T) {
			cv := conversationUp(t)
			content, held := fittingSpec(cv, counts)
			mux := mount(newInMemory(Config{Store: cv.m, Analyses: cv.m, Runs: &versionedRuns{cv.m}, Sessions: cv.sessions, Worker: cv.worker.self(), Now: func() time.Time { return testNow }}))
			cv.member.mux, cv.worker.mux = mux, mux
			kept := content.Selection.Outcome
			content.Selection.Outcome = filterOn("outcome", "grade_1") // no row of version 1 holds it
			for route, rec := range saves(cv, held, content) {
				if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(errorText(rec), "is not kept: the outcome on") {
					t.Errorf("%s = %d %s, want 422 naming the outcome", route, rec.Code, rec.Body.String())
				}
			}
			content.Selection.Outcome = kept
			for route, rec := range saves(cv, held, content) {
				if rec.Code != http.StatusOK {
					t.Errorf("%s = %d %s, want 200", route, rec.Code, rec.Body.String())
				}
			}
		})
	}
}

// failingRuns fails the reads a spec's check makes of the run store.
type failingRuns struct {
	*memstore.Store
	fails string // the method that fails
}

var errRunStore = errors.New("run store down")

func (r *failingRuns) GetRun(ctx context.Context, topicID, runID string) (*v1.Run, error) {
	if r.fails == "GetRun" {
		return nil, errRunStore
	}
	return r.Store.GetRun(ctx, topicID, runID)
}

func (r *failingRuns) ListVocabularies(ctx context.Context, topicID, runID, name string) ([]*v1.Vocabulary, error) {
	if r.fails == "ListVocabularies" {
		return nil, errRunStore
	}
	return r.Store.ListVocabularies(ctx, topicID, runID, name)
}

func (r *failingRuns) ListResults(ctx context.Context, topicID, runID, paperID string) ([]*v1.Result, error) {
	if r.fails == "ListResults" {
		return nil, errRunStore
	}
	return r.Store.ListResults(ctx, topicID, runID, paperID)
}

// A failed read of the run store fails the save and stores nothing.
func TestSpecSaveFailsWithTheRunStore(t *testing.T) {
	for _, fails := range []string{"GetRun", "ListVocabularies", "ListResults"} {
		t.Run("error - "+fails, func(t *testing.T) {
			cv := conversationUp(t)
			content, held := fittingSpec(cv, false)
			// Serve the same store and sessions over a failing run store.
			runs := &failingRuns{Store: cv.m, fails: fails}
			mux := mount(newInMemory(Config{Store: cv.m, Analyses: cv.m, Runs: runs, Sessions: cv.sessions, Worker: cv.worker.self(), Now: func() time.Time { return testNow }}))
			cv.member.mux, cv.worker.mux = mux, mux
			for route, rec := range saves(cv, held, content) {
				if rec.Code != http.StatusInternalServerError {
					t.Errorf("%s = %d %s, want 500", route, rec.Code, rec.Body.String())
				}
			}
			var specs v1.AnalysisSpecList
			decode(t, cv.member.do("GET", "/topic/"+cv.topicID+"/analysis-spec", nil), &specs)
			if len(specs.GetItems()) != 1 || specs.GetItems()[0].GetRevision() != 1 {
				t.Errorf("specs = %v, want the held one at revision 1", &specs)
			}
			if got := cv.list(cv.member, held, 0).GetItems(); len(got) != 1 {
				t.Errorf("%d messages stored, want the member's alone", len(got))
			}
		})
	}
}

// With analyses configured and no run store, a spec's save answers 501.
func TestSpecSaveWithoutRuns(t *testing.T) {
	cv := conversationUp(t)
	content, held := fittingSpec(cv, false)
	mux := mount(newInMemory(Config{Store: cv.m, Analyses: cv.m, Sessions: cv.sessions, Worker: cv.worker.self(), Now: func() time.Time { return testNow }}))
	cv.member.mux, cv.worker.mux = mux, mux
	for route, rec := range saves(cv, held, content) {
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("%s = %d %s, want 501", route, rec.Code, rec.Body.String())
		}
	}
}

// A proposal answers 404 for an unknown spec and 403 for a spec with no
// session before any 422 of its content, and 409 for a stale revision or
// another sandbox after it, which the store reads with in_reply_to.
func TestReplyProposalContentAnswersBeforeItsRevision(t *testing.T) {
	cv := conversationUp(t)
	fits, held := fittingSpec(cv, false)
	content := proto.Clone(fits).(*v1.AnalysisSpecCreateRequest)
	content.Selection.RunId = store.NewID(store.RunID) // a run no topic holds
	over := func(content *v1.AnalysisSpecCreateRequest, base uint32, sandbox v1.AnalysisSandbox_Kind) *v1.AnalysisChatMessageReplyRequest {
		return &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: &v1.AnalysisChatMessage_Proposal{
			BaseRevision: base, Question: content.GetQuestion(), Selection: content.GetSelection(), Comparability: content.GetComparability(),
			Plan: content.GetPlan(), Sandbox: sandbox,
		}}
	}
	proposal := func(base uint32, sandbox v1.AnalysisSandbox_Kind) *v1.AnalysisChatMessageReplyRequest {
		return over(content, base, sandbox)
	}
	unknown := &v1.AnalysisSpec{Id: store.NewID(store.AnalysisSpecID)}
	unopened := cv.specIn(v1.AnalysisSandbox_StatsPython) // nobody has messaged it
	for _, tt := range []struct {
		name string
		spec *v1.AnalysisSpec
		req  *v1.AnalysisChatMessageReplyRequest
		want int
		code string
	}{
		{"error - an unknown spec", unknown, proposal(1, v1.AnalysisSandbox_StatsPython), http.StatusNotFound, "not_found"},
		{"error - a spec with no session", unopened, proposal(1, v1.AnalysisSandbox_StatsPython), http.StatusForbidden, "not_runner"},
		{"error - a run the topic does not hold", held, proposal(1, v1.AnalysisSandbox_StatsPython), http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a run the topic does not hold, on a stale revision", held, proposal(2, v1.AnalysisSandbox_StatsPython), http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a run the topic does not hold, in another sandbox", held, proposal(1, v1.AnalysisSandbox_StatsR), http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a stale revision", held, over(fits, 2, v1.AnalysisSandbox_StatsPython), http.StatusConflict, "stale_revision"},
		{"error - another sandbox", held, over(fits, 1, v1.AnalysisSandbox_StatsR), http.StatusConflict, "sandbox_changed"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := cv.reply(cv.worker, tt.spec, tt.req)
			if rec.Code != tt.want || errorCode(t, rec) != tt.code {
				t.Errorf("reply = %d %s, want %d %s", rec.Code, rec.Body.String(), tt.want, tt.code)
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

// A spec write's check reads the results of the papers whose studies name a
// row, one paper at a time, and no others; its preview then reads each paper
// of the run once.
func TestSpecWriteReadsStudyPapersThenEachPaperOnce(t *testing.T) {
	m := memstore.New(nil)
	runs := &readingRuns{Store: m}
	c := signedUpWith(t, Config{Store: m, Analyses: m, Runs: runs})
	topicID := c.topic()
	content := specContent(topicID)
	content.Selection.RunId = holdRun(t, m, topicID).GetId()
	content.Comparability.Studies = []*v1.AnalysisComparability_Study{{PaperId: "papr:a", RowId: "row-1"}, {PaperId: "papr:d"}}
	c.spec(content)
	if want := []string{"papr:a", "papr:a", "papr:b", "papr:d", "papr:e"}; !slices.Equal(runs.papers, want) {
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
// a proposal when its arm rows hold the values the selection keeps, and refused
// when they hold none.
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
		msg    string // in the refusal's message; none when it is saved
	}{
		{"success - both arm rows under one outcome row", shared, "papr:a", [2]string{"r1", "r2"}, ""},
		{"success - each arm row under its own group", separate, "papr:c", [2]string{"r5", "r6"}, ""},
		{"error - arm rows with no value in the outcome field", separate, "papr:a", [2]string{"r1", "r2"}, "the outcome on"},
		{"error - an outcome term with printed text and no id", separate, "papr:b", [2]string{"r3", "r4"}, "the outcome on"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cv := conversationUp(t)
			content := specContent(cv.topicID)
			content.Selection = tt.layout.selection()
			content.Selection.RunId, content.Selection.SchemaVersion = holdLayout(t, cv.m, cv.topicID, tt.layout), "1"
			content.Selection.Measure = v1.AnalysisMeasure_OddsRatio
			content.Selection.Counts = &v1.AnalysisCounts{Events: "events", Total: "total"}
			content.Sandbox = v1.AnalysisSandbox_StatsPython
			studies := func(paper string, arms [2]string) *v1.AnalysisComparability {
				return &v1.AnalysisComparability{Studies: []*v1.AnalysisComparability_Study{{PaperId: paper, ExposedRowId: arms[0], ComparatorRowId: arms[1]}}}
			}
			// A refused comparison is posted over a spec holding a fitting one.
			content.Comparability = studies(tt.paper, tt.arms)
			if tt.msg != "" {
				content.Comparability = studies("papr:c", [2]string{"r5", "r6"})
			}
			held := cv.member.spec(content)
			content.Comparability = studies(tt.paper, tt.arms)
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
				if tt.msg == "" && rec.Code != http.StatusOK || tt.msg != "" && (rec.Code != http.StatusUnprocessableEntity || !strings.Contains(errorText(rec), tt.msg)) {
					t.Errorf("%s = %d %s, want %s", route, rec.Code, rec.Body.String(), cmp.Or(tt.msg, "200"))
				}
			}
		})
	}
}
