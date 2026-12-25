package service

import (
	"context"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
)

func numberCell(field, n string) *v1.ResultCell {
	return &v1.ResultCell{Field: field, Values: []*v1.Value{{Kind: v1.Value_Number, Number: n}}}
}

func missingCell(field string) *v1.ResultCell {
	return &v1.ResultCell{Field: field, Values: []*v1.Value{{Kind: v1.Value_Missing, Missing: "not_reported"}}}
}

// holdOrdered stores a run whose papers are in the order given, each with its
// rows at schema version "1" unless the paper's name is in other, whose rows
// are of version "2".
func holdOrdered(t *testing.T, m *memstore.Store, topicID string, frame *v1.RunFrame, papers []string, rows map[string][]*v1.ResultRow, other map[string]bool, vocabs map[string][]string) string {
	t.Helper()
	ctx := context.Background()
	run := &v1.Run{Id: store.NewID(store.RunID), TopicId: topicID, Frames: []*v1.RunFrame{frame}}
	for _, p := range papers {
		run.Papers = append(run.Papers, &v1.RunPaper{PaperId: p})
	}
	if err := m.CreateRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	for _, p := range papers {
		version := "1"
		if other[p] {
			version = "2"
		}
		r := &v1.Result{Id: store.NewID(store.ResultID), TopicId: topicID, RunId: run.GetId(), PaperId: p, SchemaVersion: version, Rows: rows[p]}
		if err := m.CreateResult(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	for name, ids := range vocabs {
		if err := m.CreateVocabulary(ctx, vocabularyOf(topicID, run.GetId(), name, ids...)); err != nil {
			t.Fatal(err)
		}
	}
	return run.GetId()
}

func drop(paper, row string, reason v1.AnalysisDrop_Reason) *v1.AnalysisDrop {
	return &v1.AnalysisDrop{PaperId: paper, RowId: row, Reason: reason}
}

func samePreview(got, want *v1.AnalysisPreview) bool { return proto.Equal(got, want) }

// A spec's preview counts the run's papers with rows at the selection's schema
// version, the rows its clauses keep, and the studies left once each reason
// drops its rows, the first reason that applies naming a row.
func TestSpecPreview(t *testing.T) {
	frame := &v1.RunFrame{Version: "1", Entities: []*v1.RunFrame_Entity{
		{Name: "item", Fields: []*v1.RunFrame_Field{field("topic", "string", "item.topic")}},
	}}
	item := func(key, topic string) *v1.ResultRow {
		return &v1.ResultRow{Entity: "item", Key: key, Cells: []*v1.ResultCell{termCell("topic", "item.topic", topic, "")}}
	}
	papers := []string{"papr:a", "papr:b", "papr:c", "papr:d", "papr:e", "papr:f", "papr:g"}
	rows := map[string][]*v1.ResultRow{
		"papr:a": {item("a1", "t1"), item("a2", "t1"), item("ax", "t2")},
		"papr:b": {item("b1", "t1")},
		"papr:c": {item("c1", "t1")},
		"papr:d": {item("d1", "t1")},
		"papr:e": {item("e1", "t1")},
		"papr:f": {item("f1", "t2")},
		"papr:g": {item("g1", "t1")}, // a result of another schema version
	}
	vocabs := map[string][]string{"item.topic": {"t1", "t2"}}
	for _, tt := range []struct {
		name  string
		shape func(*v1.AnalysisComparability)
		want  *v1.AnalysisPreview
	}{
		{"success - a study picks one row, a paper is excluded, one overlaps, and the first reason names a row", func(c *v1.AnalysisComparability) {
			c.Studies = []*v1.AnalysisComparability_Study{{PaperId: "papr:a", RowId: "a1"}}
			c.Exclusions = []*v1.AnalysisComparability_Exclusion{{PaperId: "papr:b", Why: "x"}}
			c.Overlaps = []*v1.AnalysisComparability_Overlap{
				{KeptPaperId: "papr:a", DroppedPaperId: "papr:b", Why: "x"},
				{KeptPaperId: "papr:a", DroppedPaperId: "papr:c", Why: "x"},
			}
		}, &v1.AnalysisPreview{
			Inclusion: &v1.AnalysisInclusion{
				Papers: 6, Candidates: 6, Studies: 3, // papr:f holds no row the clause keeps, papr:g none at version 1
				Dropped: []*v1.AnalysisDrop{
					drop("papr:a", "a2", v1.AnalysisDrop_NotPicked),
					drop("papr:b", "b1", v1.AnalysisDrop_Excluded),
					drop("papr:c", "c1", v1.AnalysisDrop_OverlapsIncluded),
				},
			},
		}},
		{"success - a study naming no row picks none", func(c *v1.AnalysisComparability) {
			c.Studies = []*v1.AnalysisComparability_Study{{PaperId: "papr:a"}}
		}, &v1.AnalysisPreview{Inclusion: &v1.AnalysisInclusion{Papers: 6, Candidates: 6, Studies: 5}}},
		{"success - a lone study cannot pool", func(c *v1.AnalysisComparability) {
			for _, p := range []string{"papr:a", "papr:b", "papr:d", "papr:e"} {
				c.Exclusions = append(c.Exclusions, &v1.AnalysisComparability_Exclusion{PaperId: p, Why: "x"})
			}
			c.Studies = nil
		}, &v1.AnalysisPreview{
			Inclusion: &v1.AnalysisInclusion{
				Papers: 6, Candidates: 6, Studies: 1,
				Dropped: []*v1.AnalysisDrop{
					drop("papr:a", "a1", v1.AnalysisDrop_Excluded), drop("papr:a", "a2", v1.AnalysisDrop_Excluded), drop("papr:b", "b1", v1.AnalysisDrop_Excluded),
					drop("papr:d", "d1", v1.AnalysisDrop_Excluded), drop("papr:e", "e1", v1.AnalysisDrop_Excluded),
				},
			},
			NotPoolable: []v1.AnalysisNotPoolable_Reason{v1.AnalysisNotPoolable_FewerThanTwoStudies},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := memstore.New(nil)
			c := signedUpWith(t, Config{Store: m, Analyses: m, Runs: m})
			topicID := c.topic()
			runID := holdOrdered(t, m, topicID, frame, papers, rows, map[string]bool{"papr:g": true}, vocabs)
			req := &v1.AnalysisSpecCreateRequest{
				TopicId: topicID, Question: "q",
				Selection:     &v1.AnalysisSelection{RunId: runID, SchemaVersion: "1", Outcome: filterOn("topic", "t1")},
				Comparability: &v1.AnalysisComparability{},
				Plan:          []*v1.AnalysisStep{{Step: "s1", Call: "pool"}},
			}
			tt.shape(req.Comparability)
			created := c.spec(req)
			if !samePreview(created.GetPreview(), tt.want) {
				t.Errorf("preview = %v, want %v", created.GetPreview(), tt.want)
			}
			var read v1.AnalysisSpec
			decode(t, c.do("GET", "/topic/"+topicID+"/analysis-spec/"+created.GetId(), nil), &read)
			if !samePreview(read.GetPreview(), tt.want) {
				t.Errorf("read back = %v, want %v", read.GetPreview(), tt.want)
			}
		})
	}
}

// Under counts a candidate is an arm row, and a reason names one in this
// order: the paper's exclusion, the derived counts, no number, no arm on the
// other side, then another pair standing for the study.
func TestSpecPreviewCounts(t *testing.T) {
	frame := &v1.RunFrame{Version: "1", Entities: []*v1.RunFrame_Entity{
		{Name: "group", Fields: []*v1.RunFrame_Field{
			field("outcome", "string", "group.outcome"), field("arm", "string", "group.arm"),
			{Name: "events", Type: "integer", Mode: "stated"}, {Name: "total", Type: "integer", Mode: "stated"},
		}},
		{Name: "calc", Fields: []*v1.RunFrame_Field{
			field("outcome", "string", "group.outcome"), field("arm", "string", "group.arm"),
			{Name: "events", Type: "integer", Mode: "computed"}, {Name: "total", Type: "integer", Mode: "stated"},
		}},
	}}
	arm := func(entity, key, parent, which string, own ...*v1.ResultCell) *v1.ResultRow {
		return &v1.ResultRow{Entity: entity, Key: key, ParentKey: parent, Cells: append([]*v1.ResultCell{
			termCell("outcome", "group.outcome", "o1", ""), termCell("arm", "group.arm", which, ""),
		}, own...)}
	}
	counted := []*v1.ResultCell{numberCell("events", "1"), numberCell("total", "10")}
	papers := []string{"papr:a", "papr:b", "papr:c", "papr:d", "papr:e", "papr:f", "papr:g", "papr:h"}
	rows := map[string][]*v1.ResultRow{
		// Two pairs under one study: the pair the study names stands.
		"papr:a": {
			arm("group", "a-x1", "p1", "exp", counted...), arm("group", "a-c1", "p1", "cmp", counted...),
			arm("group", "a-x2", "p2", "exp", counted...), arm("group", "a-c2", "p2", "cmp", counted...),
		},
		// An arm with no number, and the arm left without its pair.
		"papr:b": {arm("group", "b-x", "p1", "exp", counted...), arm("group", "b-c", "p1", "cmp", numberCell("total", "10"), missingCell("events"))},
		// Counts a rule computes.
		"papr:c": {arm("calc", "c-x", "p1", "exp", counted...), arm("calc", "c-c", "p1", "cmp", counted...)},
		// Counts a rule computes, one arm without a number.
		"papr:f": {arm("calc", "f-x", "p1", "exp", counted...), arm("calc", "f-c", "p1", "cmp", numberCell("total", "10"))},
		// One arm alone.
		"papr:d": {arm("group", "d-x", "p1", "exp", counted...)},
		// An arm pair under no parent.
		"papr:g": {arm("group", "g-x", "", "exp", counted...), arm("group", "g-c", "", "cmp", counted...)},
		// A pair of a paper that overlaps an included one.
		"papr:h": {arm("group", "h-x", "p1", "exp", counted...), arm("group", "h-c", "p1", "cmp", counted...)},
		// An excluded paper whose arm holds no number.
		"papr:e": {arm("group", "e-x", "p1", "exp"), arm("group", "e-c", "p1", "cmp", counted...)},
	}
	vocabs := map[string][]string{"group.outcome": {"o1"}, "group.arm": {"exp", "cmp"}}
	for _, tt := range []struct {
		name    string
		derived bool
		want    *v1.AnalysisPreview
	}{
		{"success - derived counts are left out", false, &v1.AnalysisPreview{
			Inclusion: &v1.AnalysisInclusion{
				Papers: 8, Candidates: 17, Studies: 1,
				Dropped: []*v1.AnalysisDrop{
					drop("papr:a", "a-x2", v1.AnalysisDrop_NotPicked), drop("papr:a", "a-c2", v1.AnalysisDrop_NotPicked),
					drop("papr:b", "b-x", v1.AnalysisDrop_Unpaired), drop("papr:b", "b-c", v1.AnalysisDrop_NoEffect),
					drop("papr:c", "c-x", v1.AnalysisDrop_Derived), drop("papr:c", "c-c", v1.AnalysisDrop_Derived),
					drop("papr:d", "d-x", v1.AnalysisDrop_Unpaired),
					drop("papr:e", "e-x", v1.AnalysisDrop_Excluded), drop("papr:e", "e-c", v1.AnalysisDrop_Excluded),
					drop("papr:f", "f-x", v1.AnalysisDrop_Derived), drop("papr:f", "f-c", v1.AnalysisDrop_Derived),
					drop("papr:g", "g-x", v1.AnalysisDrop_Unpaired), drop("papr:g", "g-c", v1.AnalysisDrop_Unpaired),
					drop("papr:h", "h-x", v1.AnalysisDrop_OverlapsIncluded), drop("papr:h", "h-c", v1.AnalysisDrop_OverlapsIncluded),
				},
			},
			NotPoolable: []v1.AnalysisNotPoolable_Reason{v1.AnalysisNotPoolable_FewerThanTwoStudies},
		}},
		{"success - derived counts are kept, a second study can pool", true, &v1.AnalysisPreview{
			Inclusion: &v1.AnalysisInclusion{
				Papers: 8, Candidates: 17, Studies: 2,
				Dropped: []*v1.AnalysisDrop{
					drop("papr:a", "a-x2", v1.AnalysisDrop_NotPicked), drop("papr:a", "a-c2", v1.AnalysisDrop_NotPicked),
					drop("papr:b", "b-x", v1.AnalysisDrop_Unpaired), drop("papr:b", "b-c", v1.AnalysisDrop_NoEffect),
					drop("papr:d", "d-x", v1.AnalysisDrop_Unpaired),
					drop("papr:e", "e-x", v1.AnalysisDrop_Excluded), drop("papr:e", "e-c", v1.AnalysisDrop_Excluded),
					drop("papr:f", "f-x", v1.AnalysisDrop_Unpaired), drop("papr:f", "f-c", v1.AnalysisDrop_NoEffect),
					drop("papr:g", "g-x", v1.AnalysisDrop_Unpaired), drop("papr:g", "g-c", v1.AnalysisDrop_Unpaired),
					drop("papr:h", "h-x", v1.AnalysisDrop_OverlapsIncluded), drop("papr:h", "h-c", v1.AnalysisDrop_OverlapsIncluded),
				},
			},
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := memstore.New(nil)
			c := signedUpWith(t, Config{Store: m, Analyses: m, Runs: m})
			topicID := c.topic()
			runID := holdOrdered(t, m, topicID, frame, papers, rows, nil, vocabs)
			req := &v1.AnalysisSpecCreateRequest{
				TopicId: topicID, Question: "q",
				Selection: &v1.AnalysisSelection{
					RunId: runID, SchemaVersion: "1", Outcome: filterOn("outcome", "o1"),
					Exposure: filterOn("arm", "exp"), Comparator: filterOn("arm", "cmp"),
					Counts: &v1.AnalysisCounts{Events: "events", Total: "total"}, IncludeDerived: tt.derived,
				},
				Comparability: &v1.AnalysisComparability{
					Studies:    []*v1.AnalysisComparability_Study{{PaperId: "papr:a", ExposedRowId: "a-x1", ComparatorRowId: "a-c1"}},
					Exclusions: []*v1.AnalysisComparability_Exclusion{{PaperId: "papr:e", Why: "x"}},
					Overlaps:   []*v1.AnalysisComparability_Overlap{{KeptPaperId: "papr:a", DroppedPaperId: "papr:h", Why: "x"}},
				},
				Plan: []*v1.AnalysisStep{{Step: "s1", Call: "pool"}},
			}
			created := c.spec(req)
			if !samePreview(created.GetPreview(), tt.want) {
				t.Errorf("preview = %v, want %v", created.GetPreview(), tt.want)
			}
		})
	}
}

// An update fills the preview of its own revision.
func TestUpdateSpecPreview(t *testing.T) {
	c, topicID, _ := analysesUp(t)
	content := specContent(topicID)
	created := c.spec(content)
	if created.GetPreview().GetInclusion().GetStudies() != 2 {
		t.Fatalf("created preview = %v, want two studies", created.GetPreview())
	}
	content.Comparability.Exclusions = []*v1.AnalysisComparability_Exclusion{{PaperId: "papr:b", Why: "x"}}
	var second v1.AnalysisSpec
	decode(t, c.edit(created, 1, content), &second)
	want := &v1.AnalysisPreview{
		Inclusion:   &v1.AnalysisInclusion{Papers: 2, Candidates: 3, Studies: 1, Dropped: []*v1.AnalysisDrop{drop("papr:b", "row-2", v1.AnalysisDrop_Excluded), drop("papr:b", "row-3", v1.AnalysisDrop_Excluded)}},
		NotPoolable: []v1.AnalysisNotPoolable_Reason{v1.AnalysisNotPoolable_FewerThanTwoStudies},
	}
	if !samePreview(second.GetPreview(), want) {
		t.Errorf("updated preview = %v, want %v", second.GetPreview(), want)
	}
	var read v1.AnalysisSpec
	decode(t, c.do("GET", "/topic/"+topicID+"/analysis-spec/"+created.GetId()+"?revision=1", nil), &read)
	if read.GetPreview().GetInclusion().GetStudies() != 2 {
		t.Errorf("revision 1 preview = %v, want it as written", read.GetPreview())
	}
	var list v1.AnalysisSpecList
	decode(t, c.do("GET", "/topic/"+topicID+"/analysis-spec", nil), &list)
	if len(list.GetItems()) != 1 || !samePreview(list.GetItems()[0].GetPreview(), want) {
		t.Errorf("listed = %v, want the latest revision's preview %v", list.GetItems(), want)
	}
}
