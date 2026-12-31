package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
)

// analysesUp is a member's client, a topic of theirs and the memstore holding
// its analyses.
func analysesUp(t *testing.T) (*client, string, *memstore.Store) {
	t.Helper()
	m := memstore.New(nil)
	c := signedUpWith(t, Config{Store: m, Analyses: m, Runs: m})
	topicID := c.topic()
	holdRunAs(t, m, topicID, "run-1")
	return c, topicID, m
}

func filterOn(field string, values ...string) *v1.AnalysisFilter {
	return &v1.AnalysisFilter{Field: field, Operator: v1.AnalysisFilter_In, Values: values}
}

// specContent is a spec's content as a member posts it.
func specContent(topicID string) *v1.AnalysisSpecCreateRequest {
	return &v1.AnalysisSpecCreateRequest{
		TopicId:  topicID,
		Question: "Does DPYD*2A raise the odds of grade 3+ toxicity?",
		Selection: &v1.AnalysisSelection{
			RunId: "run-1", SchemaVersion: "1",
			Outcome:    filterOn("outcome", "grade_3"),
			Exposure:   filterOn("genotype", "DPYD*2A"),
			Comparator: filterOn("comparator", "non_carriers"),
			Measure:    v1.AnalysisMeasure_OddsRatio,
			Filters:    []*v1.AnalysisFilter{filterOn("design", "cohort")},
		},
		Comparability: &v1.AnalysisComparability{
			Variants: []*v1.AnalysisComparability_Variant{{Name: "DPYD*2A", Raw: []string{"IVS14+1G>A"}}},
			Studies:  []*v1.AnalysisComparability_Study{{PaperId: "papr:a", RowId: "row-1"}, {PaperId: "papr:b", RowId: "row-2"}},
		},
		Plan: []*v1.AnalysisStep{{Step: "s1", Call: "pool"}},
	}
}

func (c *client) spec(req *v1.AnalysisSpecCreateRequest) *v1.AnalysisSpec {
	c.t.Helper()
	var s v1.AnalysisSpec
	decode(c.t, c.do("POST", "/topic/"+req.GetTopicId()+"/analysis-spec", req), &s)
	return &s
}

// edit posts content over spec as the revision after expected.
func (c *client) edit(spec *v1.AnalysisSpec, expected uint32, content *v1.AnalysisSpecCreateRequest) *httptest.ResponseRecorder {
	c.t.Helper()
	return c.do("POST", "/topic/"+spec.GetTopicId()+"/analysis-spec/"+spec.GetId(), &v1.AnalysisSpecUpdateRequest{
		TopicId: spec.GetTopicId(), AnalysisSpecId: spec.GetId(), ExpectedRevision: expected,
		Question: content.GetQuestion(), Selection: content.GetSelection(), Comparability: content.GetComparability(), Plan: content.GetPlan(), Sandbox: content.GetSandbox(),
	})
}

func (c *client) confirm(spec *v1.AnalysisSpec, revision uint32) *httptest.ResponseRecorder {
	c.t.Helper()
	return c.do("POST", "/topic/"+spec.GetTopicId()+"/analysis-spec/"+spec.GetId()+"/confirmation", &v1.AnalysisConfirmationSetRequest{
		TopicId: spec.GetTopicId(), AnalysisSpecId: spec.GetId(), Revision: revision,
	})
}

// TestAnalysisSpecJourney creates a spec, edits it into a second revision
// with its changes, confirms it, and reads each revision back.
func TestAnalysisSpecJourney(t *testing.T) {
	c, topicID, _ := analysesUp(t)
	content := specContent(topicID)
	created := c.spec(content)
	if _, err := store.ParseID(store.AnalysisSpecID, created.GetId()); err != nil {
		t.Fatalf("minted spec id: %v", err)
	}
	if created.GetRevision() != 1 || created.GetUserId() == "" || len(created.GetChanges()) != 0 || created.GetConfirmation() != nil {
		t.Fatalf("created = %v", created)
	}

	edited := proto.Clone(content).(*v1.AnalysisSpecCreateRequest)
	edited.Question = "Does DPYD*2A raise the odds of any toxicity?"
	edited.Selection.Filters = nil
	edited.Comparability.Studies[1].RowId = "row-3"
	edited.Plan = append(edited.Plan, &v1.AnalysisStep{Step: "s2", Call: "heterogeneity"})
	edited.Sandbox = v1.AnalysisSandbox_StatsR
	var second v1.AnalysisSpec
	decode(t, c.edit(created, 1, edited), &second)
	want := []*v1.AnalysisSpec_Change{
		{Part: v1.AnalysisSpec_Question, Kind: v1.AnalysisSpec_Change_Changed},
		{Part: v1.AnalysisSpec_Filter, Key: "design", Kind: v1.AnalysisSpec_Change_Removed},
		{Part: v1.AnalysisSpec_Study, Key: "papr:b", Kind: v1.AnalysisSpec_Change_Changed},
		{Part: v1.AnalysisSpec_Step, Key: "s2", Kind: v1.AnalysisSpec_Change_Added},
		{Part: v1.AnalysisSpec_Sandbox, Kind: v1.AnalysisSpec_Change_Changed},
	}
	if second.GetRevision() != 2 || second.GetId() != created.GetId() ||
		!slices.EqualFunc(second.GetChanges(), want, func(a, b *v1.AnalysisSpec_Change) bool { return proto.Equal(a, b) }) {
		t.Fatalf("second revision = %v, want changes %v", &second, want)
	}

	if rec := c.edit(created, 1, edited); rec.Code != http.StatusConflict {
		t.Errorf("an edit of revision 1 after 2 = %d, want 409", rec.Code)
	}
	if rec := c.confirm(created, 1); rec.Code != http.StatusConflict {
		t.Errorf("confirming revision 1 after 2 = %d, want 409", rec.Code)
	}
	var confirmation v1.AnalysisConfirmation
	decode(t, c.confirm(created, 2), &confirmation)

	path := "/topic/" + topicID + "/analysis-spec/" + created.GetId()
	var got v1.AnalysisSpec
	decode(t, c.do("GET", path+"?revision=1", nil), &got)
	if !proto.Equal(&got, created) {
		t.Errorf("revision 1 = %v, want %v", &got, created)
	}
	second.Confirmation = &confirmation
	decode(t, c.do("GET", path, nil), &got)
	if !proto.Equal(&got, &second) {
		t.Errorf("latest = %v, want %v", &got, &second)
	}
	var list v1.AnalysisSpecList
	decode(t, c.do("GET", "/topic/"+topicID+"/analysis-spec", nil), &list)
	if len(list.GetItems()) != 1 || !proto.Equal(list.GetItems()[0], &second) {
		t.Errorf("list = %v, want the second revision alone", &list)
	}
}

// TestAnalysisSpecDraft saves a spec with no outcome, exposure, comparator or
// measure, and confirms it only once it holds them.
func TestAnalysisSpecDraft(t *testing.T) {
	c, topicID, _ := analysesUp(t)
	draft := specContent(topicID)
	draft.Selection.Outcome, draft.Selection.Exposure, draft.Selection.Comparator = nil, nil, nil
	draft.Selection.Measure = v1.AnalysisMeasure_Unspecified
	created := c.spec(draft)
	if created.GetRevision() != 1 || created.GetSelection().GetOutcome() != nil || created.GetSelection().GetMeasure() != v1.AnalysisMeasure_Unspecified {
		t.Fatalf("draft = %v", created)
	}
	for _, fault := range []func(*v1.AnalysisSpecCreateRequest){
		func(r *v1.AnalysisSpecCreateRequest) { r.Selection.RunId = "" },
		func(r *v1.AnalysisSpecCreateRequest) { r.Selection.SchemaVersion = "" },
	} {
		req := proto.Clone(draft).(*v1.AnalysisSpecCreateRequest)
		fault(req)
		if rec := c.do("POST", "/topic/"+topicID+"/analysis-spec", req); rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "invalid_content" {
			t.Errorf("a draft without its run or schema version = %d %q, want 422 invalid_content", rec.Code, errorCode(t, rec))
		}
	}
	// A filter with a field and no values is still refused in a draft.
	bad := proto.Clone(draft).(*v1.AnalysisSpecCreateRequest)
	bad.Selection.Filters[0].Values = nil
	if rec := c.do("POST", "/topic/"+topicID+"/analysis-spec", bad); rec.Code != http.StatusBadRequest {
		t.Errorf("a draft with a filter without values = %d, want 400", rec.Code)
	}

	if rec := c.confirm(created, 2); rec.Code != http.StatusConflict {
		t.Errorf("confirming a stale revision of a draft = %d, want 409", rec.Code)
	}
	if rec := c.confirm(created, 1); rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "incomplete" {
		t.Errorf("confirming a draft = %d %q, want 422 incomplete", rec.Code, errorCode(t, rec))
	}
	var second v1.AnalysisSpec
	decode(t, c.edit(created, 1, specContent(topicID)), &second)
	if rec := c.confirm(&second, 2); rec.Code != http.StatusOK {
		t.Errorf("confirming a complete revision = %d, want 200", rec.Code)
	}
}

func TestCreateAnalysisSpecRefuses(t *testing.T) {
	for _, tt := range []struct {
		name  string
		fault func(*v1.AnalysisSpecCreateRequest)
	}{
		{"a sandbox the contract does not name", func(r *v1.AnalysisSpecCreateRequest) { r.Sandbox = v1.AnalysisSandbox_Kind(9) }},
		{"a measure the contract does not name", func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Measure = v1.AnalysisMeasure_Kind(99) }},
		{"an Unspecified operator", func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Filters[0].Operator = v1.AnalysisFilter_Unspecified }},
		{"an unknown operator", func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Filters[0].Operator = v1.AnalysisFilter_Operator(7) }},
		{"a filter without values", func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Outcome.Values = nil }},
		{"a field in two clauses or filters", func(r *v1.AnalysisSpecCreateRequest) { r.Selection.Filters[0].Field = "genotype" }},
		{"a variant without spellings", func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Variants[0].Raw = nil }},
		{"two studies of one paper", func(r *v1.AnalysisSpecCreateRequest) { r.Comparability.Studies[1].PaperId = "papr:a" }},
		{"a step without a call", func(r *v1.AnalysisSpecCreateRequest) { r.Plan[0].Call = "" }},
		{"two steps of one key", func(r *v1.AnalysisSpecCreateRequest) {
			r.Plan = append(r.Plan, &v1.AnalysisStep{Step: "s1", Call: "funnel"})
		}},
	} {
		t.Run("error - "+tt.name, func(t *testing.T) {
			c, topicID, _ := analysesUp(t)
			held := c.spec(specContent(topicID))
			req := specContent(topicID)
			tt.fault(req)
			if rec := c.do("POST", "/topic/"+topicID+"/analysis-spec", req); rec.Code != http.StatusBadRequest {
				t.Errorf("create = %d, want 400", rec.Code)
			}
			if rec := c.edit(held, 1, req); rec.Code != http.StatusBadRequest {
				t.Errorf("update = %d, want 400", rec.Code)
			}
			var list v1.AnalysisSpecList
			decode(t, c.do("GET", "/topic/"+topicID+"/analysis-spec", nil), &list)
			if len(list.GetItems()) != 1 || list.GetItems()[0].GetRevision() != 1 {
				t.Errorf("a refused write stored a spec: %v", &list)
			}
		})
	}
}

func TestCreateAnalysis(t *testing.T) {
	c, topicID, _ := analysesUp(t)
	spec := c.spec(specContent(topicID))
	named := specContent(topicID)
	named.Sandbox = v1.AnalysisSandbox_StatsPython
	withSandbox := c.spec(named)
	post := func(spec *v1.AnalysisSpec, revision uint32, sandbox v1.AnalysisSandbox_Kind) (int, string) {
		rec := c.do("POST", "/topic/"+topicID+"/analysis", &v1.AnalysisCreateRequest{
			TopicId: topicID, AnalysisSpecId: spec.GetId(), SpecRevision: revision, Sandbox: sandbox,
		})
		var body struct{ Code string }
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		return rec.Code, body.Code
	}
	check := func(name string, spec *v1.AnalysisSpec, revision uint32, sandbox v1.AnalysisSandbox_Kind, status int, code string) {
		t.Helper()
		if gotStatus, gotCode := post(spec, revision, sandbox); gotStatus != status || gotCode != code {
			t.Errorf("%s: %d %q, want %d %q", name, gotStatus, gotCode, status, code)
		}
	}
	check("error - a revision of 0", spec, 0, v1.AnalysisSandbox_StatsR, http.StatusBadRequest, "analysis_invalid")
	check("error - a revision the spec does not hold", spec, 2, v1.AnalysisSandbox_StatsR, http.StatusNotFound, "not_found")
	check("error - an unknown sandbox", spec, 1, v1.AnalysisSandbox_Kind(9), http.StatusBadRequest, "analysis_invalid")
	check("error - an unconfirmed revision", spec, 1, v1.AnalysisSandbox_StatsR, http.StatusConflict, "unconfirmed")

	c.confirm(spec, 1)
	c.confirm(withSandbox, 1)
	emptied := specContent(topicID)
	emptied.Plan = nil
	noPlan := c.spec(emptied)
	c.confirm(noPlan, 1)
	check("error - a revision whose plan has no steps", noPlan, 1, v1.AnalysisSandbox_StatsR, http.StatusBadRequest, "analysis_invalid")
	studyless := func(name, message string, fault func(*v1.AnalysisComparability)) {
		t.Helper()
		content := specContent(topicID)
		fault(content.Comparability)
		held := c.spec(content)
		c.confirm(held, 1)
		rec := c.do("POST", "/topic/"+topicID+"/analysis", &v1.AnalysisCreateRequest{
			TopicId: topicID, AnalysisSpecId: held.GetId(), SpecRevision: 1, Sandbox: v1.AnalysisSandbox_StatsR,
		})
		var body struct{ Code, Error string }
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if message == "" {
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s: %d, want 503", name, rec.Code)
			}
			return
		}
		if rec.Code != http.StatusBadRequest || body.Code != "analysis_invalid" || body.Error != message {
			t.Errorf("%s: %d %q %q, want 400 analysis_invalid %q", name, rec.Code, body.Code, body.Error, message)
		}
	}
	studyless("error - a revision naming no study", "the revision names no study", func(c *v1.AnalysisComparability) { c.Studies = nil })
	studyless("error - every study excluded", "every study the revision names is excluded or dropped for an overlap", func(c *v1.AnalysisComparability) {
		c.Exclusions = []*v1.AnalysisComparability_Exclusion{{PaperId: "papr:a", Why: "Retracted"}, {PaperId: "papr:b", Why: "Retracted"}}
	})
	studyless("error - every study dropped for an overlap", "every study the revision names is excluded or dropped for an overlap", func(c *v1.AnalysisComparability) {
		c.Overlaps = []*v1.AnalysisComparability_Overlap{
			{KeptPaperId: "papr:c", DroppedPaperId: "papr:a", Why: "Same patients"},
			{KeptPaperId: "papr:c", DroppedPaperId: "papr:b", Why: "Same patients"},
		}
	})
	studyless("a revision with one study remaining", "", func(c *v1.AnalysisComparability) {
		c.Exclusions = []*v1.AnalysisComparability_Exclusion{{PaperId: "papr:a", Why: "Retracted"}}
	})
	check("a confirmed revision with no runner", spec, 1, v1.AnalysisSandbox_StatsPython, http.StatusServiceUnavailable, "unavailable")
	check("error - no sandbox in the request or the revision", spec, 1, v1.AnalysisSandbox_Unspecified, http.StatusConflict, "sandbox_required")
	check("a request reading the revision's sandbox", withSandbox, 1, v1.AnalysisSandbox_Unspecified, http.StatusServiceUnavailable, "unavailable")
	check("a request matching the revision's sandbox", withSandbox, 1, v1.AnalysisSandbox_StatsPython, http.StatusServiceUnavailable, "unavailable")
	check("error - a request differing from the revision's sandbox", withSandbox, 1, v1.AnalysisSandbox_StatsR, http.StatusUnprocessableEntity, "invalid_content")

	var list v1.AnalysisList
	decode(t, c.do("GET", "/topic/"+topicID+"/analysis", nil), &list)
	if len(list.GetItems()) != 0 {
		t.Errorf("CreateAnalysis stored %v with no runner", &list)
	}
}

// Once a spec has a session, an analysis runs in the session's sandbox,
// whatever an older revision names.
func TestCreateAnalysisInTheSessionsSandbox(t *testing.T) {
	c, topicID, _ := analysesUp(t)
	// held posts revision 1 in first, revision 2 in StatsR, confirms both and
	// sends a message, so the session opens in StatsR.
	held := func(first v1.AnalysisSandbox_Kind) *v1.AnalysisSpec {
		t.Helper()
		content := specContent(topicID)
		content.Sandbox = first
		spec := c.spec(content)
		c.confirm(spec, 1)
		content.Sandbox = v1.AnalysisSandbox_StatsR
		if rec := c.edit(spec, 1, content); rec.Code != http.StatusOK {
			t.Fatalf("edit = %d %s", rec.Code, rec.Body.String())
		}
		c.confirm(spec, 2)
		rec := c.do("POST", "/topic/"+topicID+"/analysis-spec/"+spec.GetId()+"/message", &v1.AnalysisChatMessageSendRequest{
			TopicId: topicID, AnalysisSpecId: spec.GetId(), Text: "Why?",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("send = %d %s", rec.Code, rec.Body.String())
		}
		return spec
	}
	unnamed, other := held(v1.AnalysisSandbox_Unspecified), held(v1.AnalysisSandbox_StatsPython)
	for _, tt := range []struct {
		name     string
		spec     *v1.AnalysisSpec
		revision uint32
		sandbox  v1.AnalysisSandbox_Kind
		status   int
		code     string
	}{
		{"a revision older than the session naming none, the request naming none", unnamed, 1, v1.AnalysisSandbox_Unspecified, http.StatusServiceUnavailable, "unavailable"},
		{"a revision older than the session naming none, the request naming the session's", unnamed, 1, v1.AnalysisSandbox_StatsR, http.StatusServiceUnavailable, "unavailable"},
		{"error - a revision older than the session naming none, the request naming another kind", unnamed, 1, v1.AnalysisSandbox_StatsPython, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a revision older than the session naming another kind", other, 1, v1.AnalysisSandbox_Unspecified, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a revision older than the session naming another kind, the request naming the session's", other, 1, v1.AnalysisSandbox_StatsR, http.StatusUnprocessableEntity, "invalid_content"},
		{"the latest revision, the request naming none", other, 2, v1.AnalysisSandbox_Unspecified, http.StatusServiceUnavailable, "unavailable"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := c.do("POST", "/topic/"+topicID+"/analysis", &v1.AnalysisCreateRequest{
				TopicId: topicID, AnalysisSpecId: tt.spec.GetId(), SpecRevision: tt.revision, Sandbox: tt.sandbox,
			})
			var body struct{ Code string }
			_ = json.Unmarshal(rec.Body.Bytes(), &body)
			if rec.Code != tt.status || body.Code != tt.code {
				t.Errorf("%d %q, want %d %q", rec.Code, body.Code, tt.status, tt.code)
			}
		})
	}
}

// running is a Running analysis of spec's revision 1, confirmed and stored
// directly, bound to runner.
func running(t *testing.T, c *client, m *memstore.Store, spec *v1.AnalysisSpec, runner string) *v1.Analysis {
	t.Helper()
	c.confirm(spec, 1)
	a := &v1.Analysis{
		Id: store.NewID(store.AnalysisID), TopicId: spec.GetTopicId(), AnalysisSpecId: spec.GetId(), SpecRevision: 1,
		UserId: runner, Sandbox: v1.AnalysisSandbox_StatsPython, Status: v1.Analysis_Running,
	}
	if err := m.CreateAnalysis(context.Background(), a, runner); err != nil {
		t.Fatal(err)
	}
	return a
}

// complete is a Complete result of a pool of n studies under step s1, its
// heterogeneity under s2 and a narrative, every reference in its receipt.
func complete(a *v1.Analysis, n int) *v1.AnalysisUpdateRequest {
	values := []*v1.AnalysisReceipt_Value{{Ref: "s1/estimate", Value: "3.2"}, {Ref: "s1/lower", Value: "1.1"}, {Ref: "s1/upper", Value: "9.0"}}
	var rows []*v1.AnalysisStudyEstimate
	for i := range n {
		ref := "s1/estimate/row-" + strconv.Itoa(i)
		values = append(values, &v1.AnalysisReceipt_Value{Ref: ref, Value: "2"})
		rows = append(rows, &v1.AnalysisStudyEstimate{PaperId: "papr:" + strconv.Itoa(i), RowId: "row-" + strconv.Itoa(i), Estimate: ref})
	}
	return &v1.AnalysisUpdateRequest{
		TopicId: a.GetTopicId(), AnalysisId: a.GetId(), Status: v1.Analysis_Complete,
		Receipt: &v1.AnalysisReceipt{Manifest: "sha256:00", Library: "stats-0.1.0", Fits: []*v1.AnalysisReceipt_Fit{{SpecRevision: 1}}, Values: values},
		Findings: []*v1.AnalysisFinding{
			{Kind: v1.AnalysisFinding_PooledEstimate, Cautions: []v1.AnalysisCaution_Kind{v1.AnalysisCaution_ZeroCellsRepaired}, PooledEstimate: &v1.AnalysisPooledEstimate{
				Step: "s1", Measure: v1.AnalysisMeasure_OddsRatio, Estimate: "s1/estimate", Ci95Lower: "s1/lower", Ci95Upper: "s1/upper", Rows: rows,
			}},
			{Kind: v1.AnalysisFinding_Heterogeneity, Heterogeneity: &v1.AnalysisHeterogeneity{Step: "s2"}},
			{Kind: v1.AnalysisFinding_Narrative, Narrative: &v1.AnalysisNarrative{Text: "The pooled odds ratio is {s1/estimate}."}},
		},
	}
}

func (c *client) post(req *v1.AnalysisUpdateRequest) *httptest.ResponseRecorder {
	c.t.Helper()
	return c.do("POST", "/topic/"+req.GetTopicId()+"/analysis/"+req.GetAnalysisId(), req)
}

func TestUpdateAnalysis(t *testing.T) {
	for _, tt := range []struct {
		name         string
		studies      int
		wantCautions [][]v1.AnalysisCaution_Kind
	}{
		{"success - a pool of four studies is cautioned", 4, [][]v1.AnalysisCaution_Kind{
			{v1.AnalysisCaution_FewerThanFiveStudies}, {v1.AnalysisCaution_HeterogeneityUnreliable}, nil,
		}},
		{"success - a pool of five studies is not", 5, [][]v1.AnalysisCaution_Kind{nil, nil, nil}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, topicID, m := analysesUp(t)
			spec := c.spec(specContent(topicID))
			a := running(t, c, m, spec, spec.GetUserId())
			var got v1.Analysis
			req := complete(a, tt.studies)
			req.Error = "ignored unless Failed"
			decode(t, c.post(req), &got)
			if got.GetStatus() != v1.Analysis_Complete || got.GetSpecRevision() != 1 || got.GetSandbox() != v1.AnalysisSandbox_StatsPython || got.GetError() != "" {
				t.Fatalf("posted = %v", &got)
			}
			for i, f := range got.GetFindings() {
				if !slices.Equal(f.GetCautions(), tt.wantCautions[i]) {
					t.Errorf("finding %d cautions = %v, want %v", i, f.GetCautions(), tt.wantCautions[i])
				}
			}
			var read v1.Analysis
			decode(t, c.do("GET", "/topic/"+topicID+"/analysis/"+a.GetId(), nil), &read)
			if !proto.Equal(&read, &got) {
				t.Errorf("GET = %v, want %v", &read, &got)
			}
			if rec := c.post(complete(a, tt.studies)); rec.Code != http.StatusConflict {
				t.Errorf("a second post = %d, want 409", rec.Code)
			}
			invalid := complete(a, tt.studies)
			invalid.Status = v1.Analysis_Running
			if rec := c.post(invalid); rec.Code != http.StatusConflict {
				t.Errorf("an invalid second post = %d, want 409", rec.Code)
			}
		})
	}
}

func TestUpdateAnalysisRefuses(t *testing.T) {
	for _, tt := range []struct {
		name  string
		fault func(*v1.AnalysisUpdateRequest)
		want  int
	}{
		{"error - Running", func(r *v1.AnalysisUpdateRequest) { r.Status = v1.Analysis_Running }, http.StatusBadRequest},
		{"error - Complete without a receipt", func(r *v1.AnalysisUpdateRequest) { r.Receipt = nil }, http.StatusBadRequest},
		{"error - Complete without findings", func(r *v1.AnalysisUpdateRequest) { r.Findings = nil }, http.StatusBadRequest},
		{"error - Failed with findings", func(r *v1.AnalysisUpdateRequest) {
			r.Status, r.Error = v1.Analysis_Failed, "boom"
		}, http.StatusBadRequest},
		{"error - Failed without an error", func(r *v1.AnalysisUpdateRequest) {
			r.Status, r.Findings = v1.Analysis_Failed, nil
		}, http.StatusBadRequest},
		{"error - a finding without its kind's message", func(r *v1.AnalysisUpdateRequest) { r.Findings[2].Kind = v1.AnalysisFinding_Table }, http.StatusBadRequest},
		{"error - a finding with another kind's message", func(r *v1.AnalysisUpdateRequest) {
			r.Findings[2].Inclusion = &v1.AnalysisInclusion{}
		}, http.StatusBadRequest},
		{"error - a pooled measure not the selection's", func(r *v1.AnalysisUpdateRequest) {
			r.Findings[0].PooledEstimate.Measure = v1.AnalysisMeasure_RiskRatio
		}, http.StatusBadRequest},
		{"error - a reference the receipt does not hold", func(r *v1.AnalysisUpdateRequest) {
			r.Findings[2].Narrative.Text = "{s9/estimate}"
		}, http.StatusBadRequest},
		{"error - no fit", func(r *v1.AnalysisUpdateRequest) { r.Receipt.Fits = nil }, http.StatusBadRequest},
		{"error - a fit of a later revision", func(r *v1.AnalysisUpdateRequest) { r.Receipt.Fits[0].SpecRevision = 2 }, http.StatusBadRequest},
		{"error - a fit of no revision", func(r *v1.AnalysisUpdateRequest) { r.Receipt.Fits[0].SpecRevision = 0 }, http.StatusBadRequest},
		{"error - an unknown analysis", func(r *v1.AnalysisUpdateRequest) { r.AnalysisId = store.NewID(store.AnalysisID) }, http.StatusNotFound},
		{"error - an unknown topic", func(r *v1.AnalysisUpdateRequest) { r.TopicId = store.NewID(store.TopicID) }, http.StatusNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, topicID, m := analysesUp(t)
			spec := c.spec(specContent(topicID))
			a := running(t, c, m, spec, spec.GetUserId())
			req := complete(a, 5)
			tt.fault(req)
			if rec := c.post(req); rec.Code != tt.want {
				t.Errorf("status = %d, want %d", rec.Code, tt.want)
			}
			var got v1.Analysis
			decode(t, c.do("GET", "/topic/"+topicID+"/analysis/"+a.GetId(), nil), &got)
			if got.GetStatus() != v1.Analysis_Running {
				t.Errorf("a refused post changed the analysis: %v", &got)
			}
		})
	}
}

// TestUpdateAnalysisNeedsTheRunner: the member who started an analysis is not
// its runner.
func TestUpdateAnalysisNeedsTheRunner(t *testing.T) {
	c, topicID, m := analysesUp(t)
	spec := c.spec(specContent(topicID))
	a := running(t, c, m, spec, store.NewID(store.UserID))
	if rec := c.post(complete(a, 5)); rec.Code != http.StatusForbidden {
		t.Errorf("a post by the member = %d, want 403", rec.Code)
	}
	invalid := complete(a, 5)
	invalid.Findings[0].PooledEstimate.Measure = v1.AnalysisMeasure_RiskRatio
	if rec := c.post(invalid); rec.Code != http.StatusForbidden {
		t.Errorf("an invalid post by the member = %d, want 403", rec.Code)
	}
}

// TestAnalysisRoutesNeedAMember: a signed-in user who is not the topic's
// member reads and writes none of its specs or analyses.
func TestAnalysisRoutesNeedAMember(t *testing.T) {
	c, topicID, _ := analysesUp(t)
	spec := c.spec(specContent(topicID))

	other := newClient(t, c.mux)
	user := &v1.User{Name: "Bob", Email: "bob@example.com", Country: "GB"}
	interp, sig := other.sign(user)
	var session v1.Session
	decode(t, other.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: interp, PublicKey: other.publicKey(), CredentialId: other.credentialID, UserHandle: other.userHandle, UserSignature: sig,
	}), &session)
	other.token = session.GetToken()

	specPath := "/topic/" + topicID + "/analysis-spec/" + spec.GetId()
	for _, rec := range []*httptest.ResponseRecorder{
		other.do("GET", "/topic/"+topicID+"/analysis-spec", nil),
		other.do("GET", specPath, nil),
		other.do("POST", "/topic/"+topicID+"/analysis-spec", specContent(topicID)),
		other.edit(spec, 1, specContent(topicID)),
		other.confirm(spec, 1),
		other.do("GET", "/topic/"+topicID+"/analysis", nil),
		other.do("GET", "/topic/"+topicID+"/analysis/"+store.NewID(store.AnalysisID), nil),
		other.do("POST", "/topic/"+topicID+"/analysis", &v1.AnalysisCreateRequest{TopicId: topicID, AnalysisSpecId: spec.GetId(), SpecRevision: 1, Sandbox: v1.AnalysisSandbox_StatsR}),
	} {
		if rec.Code != http.StatusForbidden {
			t.Errorf("a non-member's call = %d, want 403", rec.Code)
		}
	}
}

// With no analyses store, every analysis route answers 501.
func TestAnalysisRoutesWithoutAStore(t *testing.T) {
	c := signedUp(t, nil)
	topicID := c.topic()
	specID, analysisID := store.NewID(store.AnalysisSpecID), store.NewID(store.AnalysisID)
	for _, rec := range []*httptest.ResponseRecorder{
		c.do("GET", "/topic/"+topicID+"/analysis-spec", nil),
		c.do("GET", "/topic/"+topicID+"/analysis-spec/"+specID, nil),
		c.do("POST", "/topic/"+topicID+"/analysis-spec", &v1.AnalysisSpecCreateRequest{TopicId: topicID}),
		c.do("POST", "/topic/"+topicID+"/analysis-spec/"+specID, &v1.AnalysisSpecUpdateRequest{TopicId: topicID, AnalysisSpecId: specID}),
		c.do("POST", "/topic/"+topicID+"/analysis-spec/"+specID+"/confirmation", &v1.AnalysisConfirmationSetRequest{TopicId: topicID, AnalysisSpecId: specID}),
		c.do("GET", "/topic/"+topicID+"/analysis", nil),
		c.do("GET", "/topic/"+topicID+"/analysis/"+analysisID, nil),
		c.do("POST", "/topic/"+topicID+"/analysis", &v1.AnalysisCreateRequest{TopicId: topicID}),
		c.do("POST", "/topic/"+topicID+"/analysis/"+analysisID, &v1.AnalysisUpdateRequest{TopicId: topicID, AnalysisId: analysisID}),
		c.do("POST", "/topic/"+topicID+"/analysis-spec/"+specID+"/message", &v1.AnalysisChatMessageSendRequest{TopicId: topicID, AnalysisSpecId: specID, Text: "Why?"}),
		c.do("POST", "/topic/"+topicID+"/analysis-spec/"+specID+"/reply", &v1.AnalysisChatMessageReplyRequest{TopicId: topicID, AnalysisSpecId: specID, Text: "Because."}),
		c.do("GET", "/topic/"+topicID+"/analysis-spec/"+specID+"/message", nil),
		c.do("GET", "/topic/"+topicID+"/analysis-spec/"+specID+"/session", nil),
	} {
		if rec.Code != http.StatusNotImplemented {
			t.Errorf("with no analyses store = %d, want 501", rec.Code)
		}
	}
}

// A key a spec holds twice changes once.
func TestChangesOncePerKey(t *testing.T) {
	was := &v1.AnalysisSpec{}
	now := &v1.AnalysisSpec{Comparability: &v1.AnalysisComparability{Variants: []*v1.AnalysisComparability_Variant{
		{Name: "X", Raw: []string{"a"}}, {Name: "X", Raw: []string{"b"}},
	}}}
	got := changes(was, now)
	want := &v1.AnalysisSpec_Change{Part: v1.AnalysisSpec_Variant, Key: "X", Kind: v1.AnalysisSpec_Change_Added}
	if len(got) != 1 || !proto.Equal(got[0], want) {
		t.Errorf("changes = %v, want %v alone", got, want)
	}
}
