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

type guidelineRig struct {
	ada, cat                                          *client
	topicID                                           string
	cpic, cpic2, plain, held, unheld, other, filtered string

	// revision is the paper filter revision filtered rests on.
	revision *v1.PaperFilterRevision
}

func guidelining(t *testing.T) *guidelineRig {
	t.Helper()
	m := memstore.New(nil)
	r := &guidelineRig{ada: signedUpWith(t, Config{Store: m, Reviews: m})}
	r.cat = newClient(t, r.ada.mux)
	signUpAs(t, r.cat, "Cat", "cat@example.com")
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
	r.revision = &v1.PaperFilterRevision{PaperFilterId: store.NewID(store.PaperFilterID), Revision: 2}
	question := func(topicID, methodologyID string, submit bool, revision ...*v1.PaperFilterRevision) string {
		id := create(topicID, methodologyID)
		for _, rev := range revision {
			if _, err := m.SetQuestionPaperFilter(t.Context(), topicID, id, rev, nil); err != nil {
				t.Fatalf("move a question onto a paper filter: %v", err)
			}
		}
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
	r.filtered = question(r.topicID, cpic, true, r.revision)
	return r
}

// evidence is each question with the seed's list.
func evidence(questionIDs ...string) []*v1.PropGuideline_Evidence {
	out := make([]*v1.PropGuideline_Evidence, len(questionIDs))
	for i, id := range questionIDs {
		out[i] = &v1.PropGuideline_Evidence{QuestionId: id}
	}
	return out
}

func options(values ...string) []*v1.MethodologyOption {
	opts := make([]*v1.MethodologyOption, 0, len(values)+1)
	for _, v := range values {
		opts = append(opts, &v1.MethodologyOption{Value: v, Label: v})
	}
	return append(opts, &v1.MethodologyOption{Value: "NA", Label: "Not applicable", NotApplicable: true})
}

func TestCreatePropChecksAGuideline(t *testing.T) {
	r := guidelining(t)
	tests := []struct {
		name   string
		edit   func(c *v1.Prop)
		status int
		code   string
	}{
		{"a guideline passing every rule", func(*v1.Prop) {}, http.StatusOK, ""},
		{"a level agreeing with the published one, without a reason", func(c *v1.Prop) { c.Guideline.Level, c.Guideline.Reason = "High", "" }, http.StatusOK, ""},
		{"no published level, without a reason", func(c *v1.Prop) { c.Guideline.PublishedLevel, c.Guideline.Reason = "", "" }, http.StatusOK, ""},
		{"no strength where the methodology grades none", func(c *v1.Prop) { c.Guideline.Evidence, c.Guideline.Strength = evidence(r.plain), "" }, http.StatusOK, ""},
		{"a GuidelineStatement without a guideline", func(c *v1.Prop) { c.Guideline = nil }, http.StatusBadRequest, "guideline_invalid"},
		{"a Statement with a guideline", func(c *v1.Prop) { c.Type = v1.Prop_Statement }, http.StatusBadRequest, "guideline_invalid"},
		{"no level", func(c *v1.Prop) { c.Guideline.Level = "" }, http.StatusBadRequest, "guideline_invalid"},
		{"no question", func(c *v1.Prop) { c.Guideline.Evidence = nil }, http.StatusBadRequest, "guideline_invalid"},
		{"a question named twice", func(c *v1.Prop) { c.Guideline.Evidence = evidence(r.cpic, r.cpic) }, http.StatusBadRequest, "guideline_invalid"},
		{"a differing level without a reason", func(c *v1.Prop) { c.Guideline.Reason = "" }, http.StatusBadRequest, "guideline_invalid"},
		{"an agreeing level with a reason", func(c *v1.Prop) { c.Guideline.Level = "High" }, http.StatusBadRequest, "guideline_invalid"},
		{"a reason without a published level", func(c *v1.Prop) { c.Guideline.PublishedLevel = "" }, http.StatusBadRequest, "guideline_invalid"},
		{"another topic's question", func(c *v1.Prop) { c.Guideline.Evidence = evidence(r.other) }, http.StatusUnprocessableEntity, "invalid_content"},
		{"a question with a holder who has not submitted", func(c *v1.Prop) { c.Guideline.Evidence = evidence(r.cpic, r.held) }, http.StatusUnprocessableEntity, "invalid_content"},
		{"a question with no holder", func(c *v1.Prop) { c.Guideline.Evidence = evidence(r.unheld) }, http.StatusUnprocessableEntity, "invalid_content"},
		{"questions under different methodologies", func(c *v1.Prop) { c.Guideline.Evidence = evidence(r.plain, r.cpic) }, http.StatusUnprocessableEntity, "invalid_content"},
		{"a question on a paper filter revision, named with it", func(c *v1.Prop) {
			c.Guideline.Evidence = append(evidence(r.cpic), &v1.PropGuideline_Evidence{QuestionId: r.filtered, PaperFilter: r.revision})
		}, http.StatusOK, ""},
		{"a question on a paper filter revision, named without one", func(c *v1.Prop) { c.Guideline.Evidence = evidence(r.cpic, r.filtered) }, http.StatusUnprocessableEntity, "invalid_content"},
		{"a question on a paper filter revision, named with another", func(c *v1.Prop) {
			c.Guideline.Evidence = []*v1.PropGuideline_Evidence{{QuestionId: r.filtered, PaperFilter: &v1.PaperFilterRevision{PaperFilterId: r.revision.GetPaperFilterId(), Revision: 1}}}
		}, http.StatusUnprocessableEntity, "invalid_content"},
		{"a question with the seed's list, named with a revision", func(c *v1.Prop) {
			c.Guideline.Evidence = []*v1.PropGuideline_Evidence{{QuestionId: r.cpic, PaperFilter: r.revision}}
		}, http.StatusUnprocessableEntity, "invalid_content"},
		{"a level off the grade scale", func(c *v1.Prop) { c.Guideline.Level = "Low" }, http.StatusUnprocessableEntity, "invalid_content"},
		{"a level that is the not applicable option", func(c *v1.Prop) { c.Guideline.Level = "NA" }, http.StatusUnprocessableEntity, "invalid_content"},
		{"a published level off the grade scale", func(c *v1.Prop) { c.Guideline.PublishedLevel = "A" }, http.StatusUnprocessableEntity, "invalid_content"},
		{"a published level that is the not applicable option", func(c *v1.Prop) { c.Guideline.PublishedLevel = "NA" }, http.StatusUnprocessableEntity, "invalid_content"},
		{"a strength off the strength scale", func(c *v1.Prop) { c.Guideline.Strength = "Moderate" }, http.StatusUnprocessableEntity, "invalid_content"},
		{"a strength that is the not applicable option", func(c *v1.Prop) { c.Guideline.Strength = "NA" }, http.StatusUnprocessableEntity, "invalid_content"},
		{"no strength where the methodology grades one", func(c *v1.Prop) { c.Guideline.Strength = "" }, http.StatusUnprocessableEntity, "invalid_content"},
		{"a strength where the methodology grades none", func(c *v1.Prop) { c.Guideline.Evidence = evidence(r.plain) }, http.StatusUnprocessableEntity, "invalid_content"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content := &v1.Prop{
				TopicId: r.topicID, Type: v1.Prop_GuidelineStatement, Description: "DPYD poor metabolizers: avoid fluoropyrimidines.",
				Guideline: &v1.PropGuideline{Level: "Moderate", Strength: "Strong", Evidence: evidence(r.cpic, r.cpic2), Reason: "Two studies may share patients.", PublishedLevel: "High"},
			}
			tt.edit(content)
			if rec := r.propose(r.ada, content); rec.Code != tt.status || (tt.code != "" && errorCode(t, rec) != tt.code) {
				t.Fatalf("status %d, body %s; want %d %s", rec.Code, rec.Body.String(), tt.status, tt.code)
			}
		})
	}
}

// A caller who is not the topic's member reads none of its questions.
func TestCreatePropRefusesAGuidelineFromANonMember(t *testing.T) {
	r := guidelining(t)
	content := &v1.Prop{
		TopicId: r.topicID, Type: v1.Prop_GuidelineStatement, Description: "DPYD poor metabolizers: avoid fluoropyrimidines.",
		Guideline: &v1.PropGuideline{Level: "High", Strength: "Strong", Evidence: evidence(r.cpic)},
	}
	if rec := r.propose(r.cat, content); rec.Code != http.StatusForbidden || errorCode(t, rec) != "not_member" {
		t.Fatalf("status %d, body %s; want 403 not_member", rec.Code, rec.Body.String())
	}
}

func (r *guidelineRig) propose(c *client, content *v1.Prop) *httptest.ResponseRecorder {
	interp, sig := c.sign(content)
	return c.do("POST", "/topic/"+r.topicID+"/prop", &v1.PropCreateRequest{TopicId: r.topicID, Content: content, Interpretation: interp, UserSignature: sig})
}
