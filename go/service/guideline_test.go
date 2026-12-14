package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// guidelineRig is a topic of ada's and its questions, each reviewed by ada
// alone: cpic and cpic2 submitted under a methodology grading High, Moderate or
// Weak with a Strong or Optional strength, each scale with a not applicable
// option NA; plain submitted under one grading
// no strength; held under the first, not submitted; unheld under the first,
// held by nobody. other is another topic's.
type guidelineRig struct {
	ada                                     *client
	topicID                                 string
	cpic, cpic2, plain, held, unheld, other string
}

func guidelining(t *testing.T) *guidelineRig {
	t.Helper()
	m := memstore.New(nil)
	r := &guidelineRig{ada: signedUpWith(t, Config{Store: m, Reviews: m})}
	r.topicID = r.ada.topic()
	otherTopic := r.ada.topic()

	methodology := func(strengths ...string) string {
		scale := store.NewID(store.MethodologyScaleID)
		rec := &v1.Methodology{
			Id: store.NewID(store.MethodologyID), Recorded: timestamppb.Now(), Name: "M", Version: "1",
			Scales: []*v1.MethodologyScale{{ScaleId: scale, Name: "grade", Options: options("High", "Moderate", "Weak")}},
			Grade:  &v1.MethodologyCriterion{CriterionId: store.NewID(store.MethodologyCriterionID), Name: "grade", Label: "Grade", Prompt: "How strong is the evidence?", ScaleId: scale, Required: true, Reason: v1.MethodologyCriterion_Omitted},
		}
		if len(strengths) > 0 {
			rec.StrengthScaleId = store.NewID(store.MethodologyScaleID)
			rec.Scales = append(rec.Scales, &v1.MethodologyScale{ScaleId: rec.StrengthScaleId, Name: "strength", Options: options(strengths...)})
		}
		if err := m.CreateMethodology(t.Context(), rec); err != nil {
			t.Fatalf("create a methodology: %v", err)
		}
		return rec.GetId()
	}
	create := func(topicID, methodologyID string) string {
		id := store.NewID(store.QuestionID)
		if err := m.CreateQuestion(t.Context(), &v1.Question{Id: id, Recorded: timestamppb.Now(), TopicId: topicID, MethodologyId: methodologyID, Text: "Carriers have a higher risk."}); err != nil {
			t.Fatalf("create a question: %v", err)
		}
		return id
	}
	question := func(topicID, methodologyID string, submit bool) string {
		id := create(topicID, methodologyID)
		path := "/topic/" + topicID + "/question/" + id
		for _, rec := range []*httptest.ResponseRecorder{
			r.ada.do("POST", path+"/hold", &v1.HoldSetRequest{TopicId: topicID, QuestionId: id, Held: true}),
			r.ada.do("POST", path+"/grade", &v1.GradeSetRequest{TopicId: topicID, QuestionId: id, Grade: "High", Submit: submit}),
		} {
			if rec.Code != http.StatusOK {
				t.Fatalf("review a question: status %d, body %s", rec.Code, rec.Body.String())
			}
		}
		return id
	}
	cpic, plain := methodology("Strong", "Optional"), methodology()
	r.cpic, r.cpic2 = question(r.topicID, cpic, true), question(r.topicID, cpic, true)
	r.plain = question(r.topicID, plain, true)
	r.held = question(r.topicID, cpic, false)
	r.unheld = create(r.topicID, cpic)
	r.other = question(otherTopic, cpic, true)
	return r
}

// options is a scale's options of values, then its not applicable option NA.
func options(values ...string) []*v1.MethodologyOption {
	opts := make([]*v1.MethodologyOption, 0, len(values)+1)
	for _, v := range values {
		opts = append(opts, &v1.MethodologyOption{Value: v, Label: v})
	}
	return append(opts, &v1.MethodologyOption{Value: "NA", Label: "Not applicable", NotApplicable: true})
}

func TestCreatePropChecksAGuideline(t *testing.T) {
	r := guidelining(t)
	ok := func() *v1.PropGuideline {
		return &v1.PropGuideline{Level: "Moderate", Strength: "Strong", QuestionIds: []string{r.cpic, r.cpic2}, Reason: "Two studies may share patients.", PublishedLevel: "High"}
	}
	tests := []struct {
		name   string
		typ    v1.Prop_Type
		edit   func(g *v1.PropGuideline) *v1.PropGuideline
		status int
	}{
		{"a guideline passing every rule", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { return g }, http.StatusOK},
		{"a level agreeing with the published one, without a reason", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.Level, g.Reason = "High", ""; return g }, http.StatusOK},
		{"no published level, without a reason", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.PublishedLevel, g.Reason = "", ""; return g }, http.StatusOK},
		{"no strength where the methodology grades none", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline {
			g.QuestionIds, g.Strength = []string{r.plain}, ""
			return g
		}, http.StatusOK},
		{"a GuidelineStatement without a guideline", v1.Prop_GuidelineStatement, func(*v1.PropGuideline) *v1.PropGuideline { return nil }, http.StatusBadRequest},
		{"a Statement with a guideline", v1.Prop_Statement, func(g *v1.PropGuideline) *v1.PropGuideline { return g }, http.StatusBadRequest},
		{"no level", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.Level = ""; return g }, http.StatusBadRequest},
		{"no question", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.QuestionIds = nil; return g }, http.StatusBadRequest},
		{"a question named twice", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.QuestionIds = []string{r.cpic, r.cpic}; return g }, http.StatusBadRequest},
		{"a differing level without a reason", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.Reason = ""; return g }, http.StatusBadRequest},
		{"an agreeing level with a reason", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.Level = "High"; return g }, http.StatusBadRequest},
		{"a reason without a published level", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.PublishedLevel = ""; return g }, http.StatusBadRequest},
		{"another topic's question", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.QuestionIds = []string{r.other}; return g }, http.StatusUnprocessableEntity},
		{"a question with a holder who has not submitted", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.QuestionIds = []string{r.cpic, r.held}; return g }, http.StatusUnprocessableEntity},
		{"a question with no holder", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.QuestionIds = []string{r.unheld}; return g }, http.StatusUnprocessableEntity},
		{"questions under different methodologies", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.QuestionIds = []string{r.cpic, r.plain}; return g }, http.StatusUnprocessableEntity},
		{"a level off the grade scale", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.Level = "Low"; return g }, http.StatusUnprocessableEntity},
		{"a published level off the grade scale", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.PublishedLevel = "A"; return g }, http.StatusUnprocessableEntity},
		{"a level that is the not applicable option", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.Level = "NA"; return g }, http.StatusUnprocessableEntity},
		{"a strength that is the not applicable option", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.Strength = "NA"; return g }, http.StatusUnprocessableEntity},
		{"a strength off the strength scale", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.Strength = "Moderate"; return g }, http.StatusUnprocessableEntity},
		{"no strength where the methodology grades one", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.Strength = ""; return g }, http.StatusUnprocessableEntity},
		{"a strength where the methodology grades none", v1.Prop_GuidelineStatement, func(g *v1.PropGuideline) *v1.PropGuideline { g.QuestionIds = []string{r.plain}; return g }, http.StatusUnprocessableEntity},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := &v1.Prop{TopicId: r.topicID, Type: tt.typ, Description: "DPYD poor metabolizers: avoid fluoropyrimidines.", Guideline: tt.edit(ok())}
			interp, sig := r.ada.sign(content)
			rec := r.ada.do("POST", "/topic/"+r.topicID+"/prop", &v1.PropCreateRequest{TopicId: r.topicID, Content: content, Interpretation: interp, UserSignature: sig})
			if rec.Code != tt.status {
				t.Fatalf("status = %d, want %d; body %s", rec.Code, tt.status, rec.Body.String())
			}
			if want := map[int]string{http.StatusBadRequest: "guideline_invalid", http.StatusUnprocessableEntity: "invalid_content"}[tt.status]; want != "" && errorCode(t, rec) != want {
				t.Fatalf("code = %q, want %q", errorCode(t, rec), want)
			}
		})
	}
}
