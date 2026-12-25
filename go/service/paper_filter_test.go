package service

import (
	"net/http"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// filterRig is a topic of ada's whose sealed run holds a paper for each of a
// filter's outcomes, beside a paper it failed and one its members removed,
// and a question over two of them; cat is no member.
type filterRig struct {
	ada, cat *client
	m        *memstore.Store
	topicID  string
	runID    string

	// The run's papers in its order: kept by both filters, kept by no row both
	// filters keep, filtered by material, failed, removed, of no result, and
	// of two rows holding one key.
	kept, noRow, filtered, failed, removed, noResult, twice string

	// question rests on the seed's list of kept and noRow; criterion is its
	// methodology's one Paper criterion.
	question, criterion string
}

func filtering(t *testing.T) *filterRig {
	t.Helper()
	m := memstore.New(nil)
	r := &filterRig{m: m, ada: signedUpWith(t, Config{Store: m, Reviews: m, Runs: m})}
	r.cat = newClient(t, r.ada.mux)
	signUpAs(t, r.cat, "Cat", "cat@example.com")
	r.topicID = r.ada.topic()
	ids := []*string{&r.kept, &r.noRow, &r.filtered, &r.failed, &r.removed, &r.noResult, &r.twice}
	var papers []*v1.RunPaper
	for _, id := range ids {
		*id = store.NewID(store.PaperID)
		papers = append(papers, &v1.RunPaper{PaperId: *id, Outcome: v1.RunPaper_Extracted})
	}
	papers[3].Outcome = v1.RunPaper_Failed
	r.runID = r.sealedRun(t, papers)

	term := func(vocabulary, id string) *v1.ResultCell {
		return &v1.ResultCell{Field: vocabulary, Values: []*v1.Value{{Kind: v1.Value_Term, Term: &v1.ValueTerm{Vocabulary: "batch." + vocabulary, Id: id}}}}
	}
	row := func(key string, cells ...*v1.ResultCell) *v1.ResultRow {
		return &v1.ResultRow{Entity: "batch", Key: key, Cells: cells}
	}
	for paperID, rows := range map[string][]*v1.ResultRow{
		r.kept:     {row("batch/1", term("material", "foil"), term("family", "alloy"))},
		r.noRow:    {row("batch/2", term("material", "foil")), row("batch/3", term("family", "alloy"))},
		r.filtered: {row("batch/4", term("material", "film"), term("family", "alloy"))},
		r.removed:  {row("batch/5", term("material", "foil"), term("family", "alloy"))},
		r.twice:    {row("batch/6", term("material", "foil"), term("family", "alloy")), row("batch/6", term("material", "foil"), term("family", "alloy"))},
	} {
		if err := m.CreateResult(t.Context(), &v1.Result{Id: store.NewID(store.ResultID), TopicId: r.topicID, RunId: r.runID, PaperId: paperID, SchemaVersion: "s001", Rows: rows}); err != nil {
			t.Fatalf("create a result: %v", err)
		}
	}
	r.approve(t, r.runID, r.removed)

	r.question = store.NewID(store.QuestionID)
	methodology := &v1.Methodology{
		Id: store.NewID(store.MethodologyID), Name: "M", Version: "1",
		Scales: []*v1.MethodologyScale{{ScaleId: store.NewID(store.MethodologyScaleID), Name: "grade", Options: options("High", "Low")}},
		Groups: []*v1.MethodologyGroup{{GroupId: store.NewID(store.MethodologyGroupID), Title: "Each study", Scope: v1.MethodologyGroup_Paper, Criteria: []*v1.MethodologyCriterion{
			{CriterionId: store.NewID(store.MethodologyCriterionID), Name: "notes", Label: "Notes", Prompt: "Of note?", Reason: v1.MethodologyCriterion_Omitted},
		}}},
	}
	methodology.Groups[0].Criteria[0].ScaleId = methodology.GetScales()[0].GetScaleId()
	r.criterion = methodology.GetGroups()[0].GetCriteria()[0].GetCriterionId()
	methodology.Grade = &v1.MethodologyCriterion{CriterionId: store.NewID(store.MethodologyCriterionID), Name: "grade", Label: "Grade", Prompt: "How strong?", ScaleId: methodology.GetScales()[0].GetScaleId(), Reason: v1.MethodologyCriterion_Omitted}
	if err := m.CreateMethodology(t.Context(), methodology); err != nil {
		t.Fatalf("create a methodology: %v", err)
	}
	if err := m.CreateQuestion(t.Context(), &v1.Question{Id: r.question, TopicId: r.topicID, MethodologyId: methodology.GetId(), Text: "Carriers have a higher risk.", PaperIds: []string{r.kept, r.noRow}}); err != nil {
		t.Fatalf("create a question: %v", err)
	}
	return r
}

// sealedRun is a sealed run of the topic over papers, one frame whose
// material and family draw on vocabularies, and returns its id.
func (r *filterRig) sealedRun(t *testing.T, papers []*v1.RunPaper) string {
	t.Helper()
	id := store.NewID(store.RunID)
	run := &v1.Run{Id: id, TopicId: r.topicID, Papers: papers, Seal: &v1.Seal{}, Frames: []*v1.RunFrame{{Version: "s001", Entities: []*v1.RunFrame_Entity{{
		Name: "batch", Key: []string{"label"},
		Fields: []*v1.RunFrame_Field{{Name: "label", Type: "string"}, {Name: "material", Type: "string", Vocabulary: "batch.material"}, {Name: "family", Type: "string", Vocabulary: "batch.family"}},
	}}}}}
	if err := r.m.CreateRun(t.Context(), run); err != nil {
		t.Fatalf("create a run: %v", err)
	}
	for name, entries := range map[string][]string{"batch.material": {"foil", "film"}, "batch.family": {"alloy"}} {
		v := &v1.Vocabulary{Id: store.NewID(store.VocabularyID), TopicId: r.topicID, RunId: id, Name: name}
		for _, e := range entries {
			v.Entries = append(v.Entries, &v1.VocabularyEntry{Id: e, Status: v1.VocabularyEntry_Active})
		}
		if err := r.m.CreateVocabulary(t.Context(), v); err != nil {
			t.Fatalf("create a vocabulary: %v", err)
		}
	}
	return id
}

// approve saves the run's next approved revision, removing removed.
func (r *filterRig) approve(t *testing.T, runID string, removed ...string) {
	t.Helper()
	latest, err := r.m.GetApprovedRun(t.Context(), r.topicID, runID, 0)
	if err != nil {
		t.Fatal(err)
	}
	record := &v1.ApprovedRun{TopicId: r.topicID, RunId: runID}
	for _, id := range removed {
		record.Removed = append(record.Removed, &v1.ApprovedRun_Removal{PaperId: id, Why: "Another population."})
	}
	if err := r.m.UpdateApprovedRun(t.Context(), record, latest.GetRevision()); err != nil {
		t.Fatalf("approve the run: %v", err)
	}
}

func in(field string, values ...string) *v1.AnalysisFilter {
	return &v1.AnalysisFilter{Field: field, Operator: v1.AnalysisFilter_In, Values: values}
}

func (r *filterRig) filterPath(rest string) string {
	return "/topic/" + r.topicID + "/paper-filter" + rest
}

func (r *filterRig) create(filters ...*v1.AnalysisFilter) *v1.PaperFilterCreateRequest {
	return &v1.PaperFilterCreateRequest{TopicId: r.topicID, Name: "Foil alloys", RunId: r.runID, SchemaVersion: "s001", Filters: filters}
}

func paper(id string, outcome v1.PaperFilter_Paper_Outcome, ids ...string) *v1.PaperFilter_Paper {
	p := &v1.PaperFilter_Paper{PaperId: id, Outcome: outcome}
	switch outcome {
	case v1.PaperFilter_Paper_Kept:
		p.RowIds = ids
	case v1.PaperFilter_Paper_Filtered:
		p.DroppedBy = ids
	}
	return p
}

// TestPaperFilterJourney: ada saves a filter over the run's approved papers,
// previews and saves a second revision of it, and after a new approved
// revision a third; each reads back, and the list holds the latest.
func TestPaperFilterJourney(t *testing.T) {
	r := filtering(t)
	var first v1.PaperFilter
	decode(t, r.ada.do("POST", r.filterPath(""), r.create(in("material", "foil"), in("family", "alloy"))), &first)
	if _, err := store.ParseID(store.PaperFilterID, first.GetId()); err != nil {
		t.Fatalf("minted id: %v", err)
	}
	want := &v1.PaperFilter{
		Id: first.GetId(), Recorded: timestamppb.New(testNow), TopicId: r.topicID, Revision: 1, UserId: r.ada.self(), Name: "Foil alloys",
		RunId: r.runID, ApprovedRevision: 1, SchemaVersion: "s001", Filters: []*v1.AnalysisFilter{in("material", "foil"), in("family", "alloy")},
		Papers: []*v1.PaperFilter_Paper{
			paper(r.kept, v1.PaperFilter_Paper_Kept, "batch/1"),
			paper(r.noRow, v1.PaperFilter_Paper_NoRow),
			paper(r.filtered, v1.PaperFilter_Paper_Filtered, "material"),
			paper(r.noResult, v1.PaperFilter_Paper_NoResult),
			paper(r.twice, v1.PaperFilter_Paper_Filtered, "material", "family"),
		},
	}
	if !proto.Equal(&first, want) {
		t.Fatalf("CreatePaperFilter = %v, want %v", &first, want)
	}

	edit := &v1.PaperFilterUpdateRequest{TopicId: r.topicID, PaperFilterId: first.GetId(), ExpectedRevision: 1, Name: "Foil", SchemaVersion: "s001", Filters: []*v1.AnalysisFilter{in("material", "foil")}}
	var preview v1.PaperFilter
	decode(t, r.ada.do("POST", "/topic/"+r.topicID+"/paper-filter-preview", &v1.PaperFilterPreviewRequest{TopicId: r.topicID, RunId: r.runID, SchemaVersion: "s001", Filters: edit.GetFilters()}), &preview)
	var second v1.PaperFilter
	decode(t, r.ada.do("POST", r.filterPath("/"+first.GetId()), edit), &second)
	wantPapers := []*v1.PaperFilter_Paper{
		paper(r.kept, v1.PaperFilter_Paper_Kept, "batch/1"),
		paper(r.noRow, v1.PaperFilter_Paper_Kept, "batch/2"),
		paper(r.filtered, v1.PaperFilter_Paper_Filtered, "material"),
		paper(r.noResult, v1.PaperFilter_Paper_NoResult),
		paper(r.twice, v1.PaperFilter_Paper_Filtered, "material"),
	}
	if second.GetRevision() != 2 || second.GetId() != first.GetId() || second.GetName() != "Foil" || second.GetRunId() != r.runID ||
		!proto.Equal(&v1.PaperFilter{Papers: second.GetPapers()}, &v1.PaperFilter{Papers: wantPapers}) {
		t.Fatalf("UpdatePaperFilter = %v, want revision 2 of the same filter keeping %v", &second, wantPapers)
	}
	wantPreview := proto.Clone(&second).(*v1.PaperFilter)
	wantPreview.Id, wantPreview.Revision, wantPreview.Name = "", 0, ""
	if !proto.Equal(&preview, wantPreview) {
		t.Errorf("PreviewPaperFilter = %v, want what the save stored, with no id, revision or name: %v", &preview, wantPreview)
	}

	r.approve(t, r.runID, r.removed, r.kept)
	edit.ExpectedRevision = 2
	var third v1.PaperFilter
	decode(t, r.ada.do("POST", r.filterPath("/"+first.GetId()), edit), &third)
	if third.GetApprovedRevision() != 2 || len(third.GetPapers()) != 4 || third.GetPapers()[0].GetPaperId() != r.noRow {
		t.Errorf("a save after a new approved revision = %v, want approved revision 2 without the removed paper", &third)
	}

	for _, tt := range []struct {
		name  string
		query string
		want  *v1.PaperFilter
	}{
		{"success - the latest", "", &third},
		{"success - an earlier revision", "?revision=1", &first},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got v1.PaperFilter
			decode(t, r.ada.do("GET", r.filterPath("/"+first.GetId()+tt.query), nil), &got)
			if !proto.Equal(&got, tt.want) {
				t.Errorf("GetPaperFilter%s = %v, want %v", tt.query, &got, tt.want)
			}
		})
	}
	var list v1.PaperFilterList
	decode(t, r.ada.do("GET", r.filterPath(""), nil), &list)
	if len(list.GetItems()) != 1 || !proto.Equal(list.GetItems()[0], &third) {
		t.Errorf("ListPaperFilters = %v, want the one filter at its latest; a preview stores nothing", &list)
	}
}

func TestPaperFilterRefuses(t *testing.T) {
	r := filtering(t)
	var held v1.PaperFilter
	decode(t, r.ada.do("POST", r.filterPath(""), r.create(in("material", "foil"))), &held)
	unapproved := r.sealedRun(t, []*v1.RunPaper{{PaperId: r.kept, Outcome: v1.RunPaper_Extracted}})

	create := func(edit func(*v1.PaperFilterCreateRequest)) (string, string, proto.Message) {
		req := r.create(in("material", "foil"))
		edit(req)
		return "POST", r.filterPath(""), req
	}
	update := func(edit func(*v1.PaperFilterUpdateRequest)) (string, string, proto.Message) {
		req := &v1.PaperFilterUpdateRequest{TopicId: r.topicID, PaperFilterId: held.GetId(), ExpectedRevision: 1, Name: "Foil", SchemaVersion: "s001", Filters: []*v1.AnalysisFilter{in("material", "foil")}}
		edit(req)
		return "POST", r.filterPath("/" + req.GetPaperFilterId()), req
	}
	preview := func(edit func(*v1.PaperFilterPreviewRequest)) (string, string, proto.Message) {
		req := &v1.PaperFilterPreviewRequest{TopicId: r.topicID, RunId: r.runID, SchemaVersion: "s001", Filters: []*v1.AnalysisFilter{in("material", "foil")}}
		edit(req)
		return "POST", "/topic/" + r.topicID + "/paper-filter-preview", req
	}
	get := func(path string) func() (string, string, proto.Message) {
		return func() (string, string, proto.Message) { return "GET", path, nil }
	}
	for _, tt := range []struct {
		name    string
		c       *client
		request func() (string, string, proto.Message)
		want    int
		code    string
	}{
		{"error - an Unspecified operator", r.ada, func() (string, string, proto.Message) {
			return create(func(q *v1.PaperFilterCreateRequest) { q.Filters[0].Operator = v1.AnalysisFilter_Unspecified })
		}, http.StatusBadRequest, "paper_filter_invalid"},
		{"error - a filter without values", r.ada, func() (string, string, proto.Message) {
			return create(func(q *v1.PaperFilterCreateRequest) { q.Filters[0].Values = nil })
		}, http.StatusBadRequest, "paper_filter_invalid"},
		{"error - a field in two filters", r.ada, func() (string, string, proto.Message) {
			return create(func(q *v1.PaperFilterCreateRequest) { q.Filters = append(q.Filters, in("material", "film")) })
		}, http.StatusBadRequest, "paper_filter_invalid"},
		{"error - no name", r.ada, func() (string, string, proto.Message) {
			return create(func(q *v1.PaperFilterCreateRequest) { q.Name = "" })
		}, http.StatusBadRequest, "paper_filter_invalid"},
		{"error - a non-member", r.cat, func() (string, string, proto.Message) { return create(func(*v1.PaperFilterCreateRequest) {}) }, http.StatusForbidden, "not_member"},
		{"error - an unknown topic", r.ada, func() (string, string, proto.Message) {
			req := r.create()
			req.TopicId = store.NewID(store.TopicID)
			return "POST", "/topic/" + req.GetTopicId() + "/paper-filter", req
		}, http.StatusNotFound, "not_found"},
		{"error - a run the topic does not hold", r.ada, func() (string, string, proto.Message) {
			return create(func(q *v1.PaperFilterCreateRequest) { q.RunId = store.NewID(store.RunID) })
		}, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a schema version the run does not hold", r.ada, func() (string, string, proto.Message) {
			return create(func(q *v1.PaperFilterCreateRequest) { q.SchemaVersion = "s002" })
		}, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a field the run does not hold", r.ada, func() (string, string, proto.Message) {
			return create(func(q *v1.PaperFilterCreateRequest) { q.Filters[0].Field = "colour" })
		}, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a value the run does not hold", r.ada, func() (string, string, proto.Message) {
			return create(func(q *v1.PaperFilterCreateRequest) { q.Filters[0].Values = []string{"glass"} })
		}, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a run with no approved revision", r.ada, func() (string, string, proto.Message) {
			return create(func(q *v1.PaperFilterCreateRequest) { q.RunId = unapproved })
		}, http.StatusUnprocessableEntity, "not_approved"},
		{"error - a stale revision", r.ada, func() (string, string, proto.Message) {
			return update(func(q *v1.PaperFilterUpdateRequest) { q.ExpectedRevision = 2 })
		}, http.StatusConflict, "stale_revision"},
		{"error - an update without a name", r.ada, func() (string, string, proto.Message) {
			return update(func(q *v1.PaperFilterUpdateRequest) { q.Name = "" })
		}, http.StatusBadRequest, "paper_filter_invalid"},
		{"error - an update to a schema version the run does not hold", r.ada, func() (string, string, proto.Message) {
			return update(func(q *v1.PaperFilterUpdateRequest) { q.SchemaVersion = "s002" })
		}, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - an update of an unknown filter", r.ada, func() (string, string, proto.Message) {
			return update(func(q *v1.PaperFilterUpdateRequest) { q.PaperFilterId = store.NewID(store.PaperFilterID) })
		}, http.StatusNotFound, "not_found"},
		{"error - a preview with a field in two filters", r.ada, func() (string, string, proto.Message) {
			return preview(func(q *v1.PaperFilterPreviewRequest) { q.Filters = append(q.Filters, in("material", "film")) })
		}, http.StatusBadRequest, "paper_filter_invalid"},
		{"error - a preview of a run with no approved revision", r.ada, func() (string, string, proto.Message) {
			return preview(func(q *v1.PaperFilterPreviewRequest) { q.RunId = unapproved })
		}, http.StatusUnprocessableEntity, "not_approved"},
		{"error - a preview by a non-member", r.cat, func() (string, string, proto.Message) { return preview(func(*v1.PaperFilterPreviewRequest) {}) }, http.StatusForbidden, "not_member"},
		{"error - a revision the filter does not hold", r.ada, get(r.filterPath("/" + held.GetId() + "?revision=2")), http.StatusNotFound, "not_found"},
		{"error - an unknown filter", r.ada, get(r.filterPath("/" + store.NewID(store.PaperFilterID))), http.StatusNotFound, "not_found"},
		{"error - a read by a non-member", r.cat, get(r.filterPath("")), http.StatusForbidden, "not_member"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			method, path, body := tt.request()
			rec := tt.c.do(method, path, body)
			if rec.Code != tt.want || errorCode(t, rec) != tt.code {
				t.Errorf("%s %s = %d %s, want %d %q", method, path, rec.Code, rec.Body.String(), tt.want, tt.code)
			}
		})
	}
	var got v1.PaperFilter
	decode(t, r.ada.do("GET", r.filterPath("/"+held.GetId()), nil), &got)
	if !proto.Equal(&got, &held) {
		t.Errorf("after the refusals, the filter = %v, want it as held", &got)
	}
}

// A preview needs no name.
func TestPreviewPaperFilterWithoutAName(t *testing.T) {
	r := filtering(t)
	var got v1.PaperFilter
	decode(t, r.ada.do("POST", "/topic/"+r.topicID+"/paper-filter-preview", &v1.PaperFilterPreviewRequest{TopicId: r.topicID, RunId: r.runID, SchemaVersion: "s001"}), &got)
	if got.GetId() != "" || got.GetRevision() != 0 || len(got.GetPapers()) != 5 {
		t.Errorf("PreviewPaperFilter with no filters = %v, want every paper considered, unstored", &got)
	}
}

func (r *filterRig) questionPath(rest string) string {
	return "/topic/" + r.topicID + "/question/" + r.question + rest
}

func (r *filterRig) moveTo(c *client, revision *v1.PaperFilterRevision) (int, string, *v1.Question) {
	rec := c.do("POST", r.questionPath("/paper-filter"), &v1.QuestionPaperFilterSetRequest{TopicId: r.topicID, QuestionId: r.question, PaperFilter: revision})
	if rec.Code != http.StatusOK {
		return rec.Code, errorCode(c.t, rec), nil
	}
	var q v1.Question
	decode(c.t, rec, &q)
	return rec.Code, "", &q
}

// TestQuestionPaperFilterJourney: ada answers on both of the seed's papers and
// moves the question onto a revision keeping one, which hides the other's
// answer, and grades there; a move onto a revision keeping both brings the
// answer back and leaves the grade on the earlier revision until it is set
// again; once she submits, the question moves no more.
func TestQuestionPaperFilterJourney(t *testing.T) {
	r := filtering(t)
	var f v1.PaperFilter
	decode(t, r.ada.do("POST", r.filterPath(""), r.create(in("material", "foil"), in("family", "alloy"))), &f)
	decode(t, r.ada.do("POST", r.filterPath("/"+f.GetId()), &v1.PaperFilterUpdateRequest{
		TopicId: r.topicID, PaperFilterId: f.GetId(), ExpectedRevision: 1, Name: "Foil", SchemaVersion: "s001", Filters: []*v1.AnalysisFilter{in("material", "foil")},
	}), &v1.PaperFilter{})
	one := &v1.PaperFilterRevision{PaperFilterId: f.GetId(), Revision: 1}
	two := &v1.PaperFilterRevision{PaperFilterId: f.GetId(), Revision: 2}

	decode(t, r.ada.do("POST", r.questionPath("/hold"), &v1.HoldSetRequest{TopicId: r.topicID, QuestionId: r.question, Held: true}), &v1.Hold{})
	grade := func(submit bool) *v1.Grade {
		var g v1.Grade
		decode(t, r.ada.do("POST", r.questionPath("/grade"), &v1.GradeSetRequest{TopicId: r.topicID, QuestionId: r.question, Grade: "High", Submit: submit}), &g)
		return &g
	}
	if g := grade(false); g.GetPaperFilter() != nil {
		t.Errorf("a grade on the seed's list = %v, want no paper filter", g)
	}
	for _, p := range []string{r.kept, r.noRow} {
		decode(t, r.ada.do("POST", r.questionPath("/answer"), &v1.AnswerSetRequest{TopicId: r.topicID, QuestionId: r.question, PaperId: p, CriterionId: r.criterion, Value: "High"}), &v1.Answer{})
	}
	answered := func() []string {
		var list v1.AnswerList
		decode(t, r.ada.do("GET", r.questionPath("/answer"), nil), &list)
		var papers []string
		for _, a := range list.GetItems() {
			papers = append(papers, a.GetPaperId())
		}
		return papers
	}

	_, _, moved := r.moveTo(r.ada, one)
	if !proto.Equal(moved.GetPaperFilter(), one) || len(moved.GetPaperIds()) != 1 || moved.GetPaperIds()[0] != r.kept || len(moved.GetHolders()) != 1 {
		t.Fatalf("a move onto revision 1 = %v, want its one kept paper, still held", moved)
	}
	if got := answered(); len(got) != 1 || got[0] != r.kept {
		t.Errorf("answers after the move = %v, want only the kept paper's", got)
	}
	if g := grade(false); !proto.Equal(g.GetPaperFilter(), one) {
		t.Errorf("a grade after the move = %v, want it on revision 1", g)
	}

	_, _, moved = r.moveTo(r.ada, two)
	if want := []string{r.kept, r.noRow}; !proto.Equal(moved.GetPaperFilter(), two) || len(moved.GetPaperIds()) != 2 || moved.GetPaperIds()[1] != want[1] {
		t.Fatalf("a move onto revision 2 = %v, want papers %v", moved, want)
	}
	if got := answered(); len(got) != 2 {
		t.Errorf("answers after the second move = %v, want both papers' again", got)
	}
	var grades v1.GradeList
	decode(t, r.ada.do("GET", r.questionPath("/grade"), nil), &grades)
	if len(grades.GetItems()) != 1 || !proto.Equal(grades.GetItems()[0].GetPaperFilter(), one) {
		t.Errorf("the grade after the second move = %v, want it on revision 1 until set again", &grades)
	}
	if g := grade(true); !proto.Equal(g.GetPaperFilter(), two) {
		t.Errorf("the submitted grade = %v, want it on revision 2", g)
	}
	if code, reason, _ := r.moveTo(r.ada, one); code != http.StatusConflict || reason != "submitted" {
		t.Errorf("a move once a holder has submitted = %d %q, want 409 submitted", code, reason)
	}
}

func TestSetQuestionPaperFilterRefuses(t *testing.T) {
	r := filtering(t)
	var f v1.PaperFilter
	decode(t, r.ada.do("POST", r.filterPath(""), r.create(in("material", "foil"))), &f)
	other := filtering(t)
	var elsewhere v1.PaperFilter
	decode(t, other.ada.do("POST", other.filterPath(""), other.create(in("material", "foil"))), &elsewhere)
	for _, tt := range []struct {
		name     string
		c        *client
		question string
		revision *v1.PaperFilterRevision
		want     int
		code     string
	}{
		{"error - a revision the filter does not hold", r.ada, r.question, &v1.PaperFilterRevision{PaperFilterId: f.GetId(), Revision: 2}, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - revision 0", r.ada, r.question, &v1.PaperFilterRevision{PaperFilterId: f.GetId()}, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - no revision", r.ada, r.question, nil, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - another topic's filter", r.ada, r.question, &v1.PaperFilterRevision{PaperFilterId: elsewhere.GetId(), Revision: 1}, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - an unknown question", r.ada, store.NewID(store.QuestionID), &v1.PaperFilterRevision{PaperFilterId: f.GetId(), Revision: 1}, http.StatusNotFound, "not_found"},
		{"error - a non-member", r.cat, r.question, &v1.PaperFilterRevision{PaperFilterId: f.GetId(), Revision: 1}, http.StatusForbidden, "not_member"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := "/topic/" + r.topicID + "/question/" + tt.question + "/paper-filter"
			rec := tt.c.do("POST", path, &v1.QuestionPaperFilterSetRequest{TopicId: r.topicID, QuestionId: tt.question, PaperFilter: tt.revision})
			if rec.Code != tt.want || errorCode(t, rec) != tt.code {
				t.Errorf("SetQuestionPaperFilter = %d %s, want %d %q", rec.Code, rec.Body.String(), tt.want, tt.code)
			}
		})
	}
	q, err := r.m.GetQuestion(t.Context(), r.topicID, r.question)
	if err != nil || q.GetPaperFilter() != nil {
		t.Errorf("after the refusals, the question = %v, %v; want it unmoved", q, err)
	}
}
