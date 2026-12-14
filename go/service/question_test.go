package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// crew is a store whose topics each have one more member than memstore
// derives, so a question has two holders.
type crew struct {
	*memstore.Store
	member string
}

func (s *crew) GetMember(ctx context.Context, topicID, userID string) (*v1.Member, error) {
	if userID == s.member {
		if _, err := s.GetTopic(ctx, topicID); err != nil {
			return nil, err
		}
		return &v1.Member{Id: userID}, nil
	}
	return s.Store.GetMember(ctx, topicID, userID)
}

// rig is a topic of ada's and bob's, three papers of it, and a question over
// the first two under a methodology of one Paper criterion, design, and a
// grade, with min_reviewers 2. cat belongs to no topic.
type rig struct {
	ada, bob, cat *client
	adaID, bobID  string
	topicID       string
	questionID    string
	design        string
	papers        [3]string
	versions      [3]string // one version of each paper's publication
}

func (c *client) self() string {
	c.t.Helper()
	var u v1.UserSigned
	decode(c.t, c.do("GET", "/self", nil), &u)
	return u.GetId()
}

func reviewing(t *testing.T) *rig {
	t.Helper()
	m := memstore.New(nil)
	s := &crew{Store: m}
	works := []*v1.Publication{
		dpyd, ugt, work("10.1000/third", "33333333", "A third work"),
	}
	r := &rig{}
	r.ada = signedUpWith(t, Config{Store: s, Reviews: m, Resolver: &fakeResolver{works: works}})
	r.bob, r.cat = newClient(t, r.ada.mux), newClient(t, r.ada.mux)
	signUpAs(t, r.bob, "Bob", "bob@example.com")
	signUpAs(t, r.cat, "Cat", "cat@example.com")
	r.adaID, r.bobID = r.ada.self(), r.bob.self()
	s.member = r.bobID

	r.topicID = r.ada.topic()
	for i, w := range works {
		pub := r.ada.publication(doiID(doiOf(w)))
		r.papers[i] = r.ada.paper(r.topicID, pub.GetId()).GetId()
		v := &v1.PublicationVersion{Id: store.NewID(store.PublicationVersionID), PublicationId: pub.GetId(), Stage: v1.PublicationVersion_VersionOfRecord}
		if err := m.CreatePublicationVersion(t.Context(), v); err != nil {
			t.Fatalf("create a version: %v", err)
		}
		r.versions[i] = v.GetId()
	}

	judgement, grade := store.NewID(store.MethodologyScaleID), store.NewID(store.MethodologyScaleID)
	r.design = store.NewID(store.MethodologyCriterionID)
	methodology := &v1.Methodology{
		Id:       store.NewID(store.MethodologyID),
		Recorded: timestamppb.Now(),
		Name:     "CPIC",
		Version:  "2022",
		Scales: []*v1.MethodologyScale{
			{ScaleId: judgement, Name: "judgement", Options: []*v1.MethodologyOption{{Value: "high", Label: "High"}, {Value: "low", Label: "Low"}}},
			{ScaleId: grade, Name: "grade", Options: []*v1.MethodologyOption{{Value: "A", Label: "Strong"}, {Value: "B", Label: "Weak"}}},
		},
		Groups: []*v1.MethodologyGroup{{
			GroupId: store.NewID(store.MethodologyGroupID), Title: "Each study", Scope: v1.MethodologyGroup_Paper,
			Criteria: []*v1.MethodologyCriterion{{CriterionId: r.design, Name: "design", Label: "Design", Prompt: "Is the design sound?", ScaleId: judgement, Required: true, Reason: v1.MethodologyCriterion_Optional}},
		}},
		Grade:        &v1.MethodologyCriterion{CriterionId: store.NewID(store.MethodologyCriterionID), Name: "grade", Label: "Grade", Prompt: "How strong is the evidence?", ScaleId: grade, Required: true, Reason: v1.MethodologyCriterion_Omitted},
		MinReviewers: 2,
	}
	if err := m.CreateMethodology(t.Context(), methodology); err != nil {
		t.Fatalf("create the methodology: %v", err)
	}
	r.questionID = store.NewID(store.QuestionID)
	question := &v1.Question{
		Id: r.questionID, Recorded: timestamppb.Now(), TopicId: r.topicID, MethodologyId: methodology.GetId(),
		Text: "Carriers have a higher risk.", PaperIds: r.papers[:2],
	}
	if err := m.CreateQuestion(t.Context(), question); err != nil {
		t.Fatalf("create the question: %v", err)
	}
	return r
}

func (r *rig) path(suffix string) string {
	return "/topic/" + r.topicID + "/question/" + r.questionID + suffix
}

func (r *rig) hold(c *client, held bool) *httptest.ResponseRecorder {
	return c.do("POST", r.path("/hold"), &v1.HoldSetRequest{TopicId: r.topicID, QuestionId: r.questionID, Held: held})
}

func (r *rig) answer(c *client, paperIdx int, value string, anchors ...*v1.Anchor) *httptest.ResponseRecorder {
	return c.do("POST", r.path("/answer"), &v1.AnswerSetRequest{
		TopicId: r.topicID, QuestionId: r.questionID, PaperId: r.papers[paperIdx], CriterionId: r.design, Value: value, Anchors: anchors,
	})
}

func (r *rig) grade(c *client, grade string, submit bool) *httptest.ResponseRecorder {
	return c.do("POST", r.path("/grade"), &v1.GradeSetRequest{TopicId: r.topicID, QuestionId: r.questionID, Grade: grade, Submit: submit})
}

// review claims the question as c, answers it for both papers and submits.
func (r *rig) review(c *client) {
	r.ada.t.Helper()
	for _, rec := range []*httptest.ResponseRecorder{r.hold(c, true), r.answer(c, 0, "high"), r.answer(c, 1, "low"), r.grade(c, "A", true)} {
		if rec.Code != http.StatusOK {
			r.ada.t.Fatalf("review: status %d, body %s", rec.Code, rec.Body.String())
		}
	}
}

func (r *rig) question() *v1.Question {
	r.ada.t.Helper()
	var q v1.Question
	decode(r.ada.t, r.ada.do("GET", r.path(""), nil), &q)
	return &q
}

func (r *rig) answers(c *client, query string) *v1.AnswerList {
	r.ada.t.Helper()
	var list v1.AnswerList
	decode(r.ada.t, c.do("GET", r.path("/answer"+query), nil), &list)
	return &list
}

func (r *rig) grades(c *client) *v1.GradeList {
	r.ada.t.Helper()
	var list v1.GradeList
	decode(r.ada.t, c.do("GET", r.path("/grade"), nil), &list)
	return &list
}

// bodyFor is the empty request a write to suffix takes, nil for a read.
func bodyFor(method, suffix string) proto.Message {
	switch {
	case method != "POST":
		return nil
	case strings.HasSuffix(suffix, "/answer"):
		return &v1.AnswerSetRequest{}
	case strings.HasSuffix(suffix, "/grade"):
		return &v1.GradeSetRequest{}
	}
	return &v1.HoldSetRequest{}
}

// With no reviews store, every methodology and question route answers 503.
func TestReviewRoutesWithoutAStoreAnswer503(t *testing.T) {
	c := signedUpWith(t, Config{})
	topicID := c.topic()
	q := "/topic/" + topicID + "/question/" + store.NewID(store.QuestionID)
	for _, tt := range []struct{ method, path string }{
		{"GET", "/methodology"},
		{"GET", "/methodology/" + store.NewID(store.MethodologyID)},
		{"GET", "/topic/" + topicID + "/question"},
		{"GET", q},
		{"POST", q + "/hold"},
		{"GET", q + "/answer"},
		{"POST", q + "/answer"},
		{"GET", q + "/grade"},
		{"POST", q + "/grade"},
	} {
		if rec := c.do(tt.method, tt.path, bodyFor(tt.method, tt.path)); rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s = %d, want 503", tt.method, tt.path, rec.Code)
		}
	}
}

// A signed-in user who is not the topic's member is refused every question
// route.
func TestQuestionRoutesNeedAMember(t *testing.T) {
	r := reviewing(t)
	for _, tt := range []struct{ method, suffix string }{
		{"GET", ""}, {"POST", "/hold"}, {"GET", "/answer"}, {"POST", "/answer"}, {"GET", "/grade"}, {"POST", "/grade"},
	} {
		rec := r.cat.do(tt.method, r.path(tt.suffix), bodyFor(tt.method, tt.suffix))
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" {
			t.Errorf("%s %s = %d %s, want 403 forbidden", tt.method, tt.suffix, rec.Code, rec.Body.String())
		}
	}
	rec := r.cat.do("GET", "/topic/"+r.topicID+"/question", nil)
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "forbidden" {
		t.Errorf("list questions = %d %s, want 403 forbidden", rec.Code, rec.Body.String())
	}
}

// TestReviewJourney claims a question, answers it, grades it without
// submitting, and submits: the question's holders and state follow.
func TestReviewJourney(t *testing.T) {
	r := reviewing(t)
	var list v1.QuestionList
	decode(t, r.ada.do("GET", "/topic/"+r.topicID+"/question", nil), &list)
	if len(list.GetItems()) != 1 || list.GetItems()[0].GetState() != v1.Question_Unclaimed {
		t.Fatalf("questions = %v, want the one, Unclaimed", list.GetItems())
	}

	var hold v1.Hold
	decode(t, r.hold(r.ada, true), &hold)
	if hold.GetUserId() != r.adaID || !hold.GetHeld() || hold.GetRecorded() == nil {
		t.Fatalf("hold = %v", &hold)
	}
	if q := r.question(); q.GetState() != v1.Question_Held || len(q.GetHolders()) != 1 {
		t.Fatalf("question after the claim = %v, want Held by one", q)
	}

	var answer v1.Answer
	decode(t, r.answer(r.ada, 0, "high"), &answer)
	if answer.GetUserId() != r.adaID || answer.GetPaperId() != r.papers[0] || answer.GetValue() != "high" {
		t.Fatalf("answer = %v", &answer)
	}
	if rec := r.answer(r.ada, 1, "low"); rec.Code != http.StatusOK {
		t.Fatalf("second answer: %d %s", rec.Code, rec.Body.String())
	}

	var draft v1.Grade
	decode(t, r.grade(r.ada, "A", false), &draft)
	if draft.GetUserId() != r.adaID || draft.GetGrade() != "A" || draft.GetSubmitted() != nil {
		t.Fatalf("grade without submit = %v, want unsubmitted", &draft)
	}
	var final v1.Grade
	decode(t, r.grade(r.ada, "A", true), &final)
	if final.GetSubmitted() == nil || !final.GetSubmitted().AsTime().Equal(final.GetRecorded().AsTime()) {
		t.Fatalf("grade with submit = %v, want submitted at recorded", &final)
	}
	q := r.question()
	if q.GetState() != v1.Question_Held || q.GetHolders()[0].GetSubmitted() == nil {
		t.Fatalf("question after one of two submit = %v, want Held, the holder submitted", q)
	}
}

// TestReviewRefusals checks each refusal the store gives by its status and
// code.
func TestReviewRefusals(t *testing.T) {
	r := reviewing(t)
	for _, tt := range []struct {
		name   string
		do     func() *httptest.ResponseRecorder
		status int
		code   string
	}{
		{"error - an answer from a member who does not hold the question", func() *httptest.ResponseRecorder { return r.answer(r.bob, 0, "high") }, http.StatusForbidden, "not_holder"},
		{"error - a grade from a member who does not hold the question", func() *httptest.ResponseRecorder { return r.grade(r.bob, "A", false) }, http.StatusForbidden, "not_holder"},
		{"error - an unknown question", func() *httptest.ResponseRecorder {
			return r.ada.do("GET", "/topic/"+r.topicID+"/question/"+store.NewID(store.QuestionID), nil)
		}, http.StatusNotFound, "not_found"},
	} {
		if rec := tt.do(); rec.Code != tt.status || errorCode(t, rec) != tt.code {
			t.Errorf("%s = %d %s, want %d %s", tt.name, rec.Code, rec.Body.String(), tt.status, tt.code)
		}
	}

	r.hold(r.ada, true)
	for _, tt := range []struct {
		name   string
		do     func() *httptest.ResponseRecorder
		status int
		code   string
	}{
		{"error - a value off the scale", func() *httptest.ResponseRecorder { return r.answer(r.ada, 0, "middling") }, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a grade off the scale", func() *httptest.ResponseRecorder { return r.grade(r.ada, "Z", false) }, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - an anchor whose act names another user", func() *httptest.ResponseRecorder {
			act := &v1.Provenance{Producer: &v1.Producer{UserId: r.bobID}, Act: v1.Provenance_Produced}
			return r.answer(r.ada, 0, "high", &v1.Anchor{PublicationVersionId: r.versions[0], Acts: []*v1.Provenance{act}})
		}, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a submission with no grade", func() *httptest.ResponseRecorder { return r.grade(r.ada, "", true) }, http.StatusBadRequest, "incomplete"},
	} {
		if rec := tt.do(); rec.Code != tt.status || errorCode(t, rec) != tt.code {
			t.Errorf("%s = %d %s, want %d %s", tt.name, rec.Code, rec.Body.String(), tt.status, tt.code)
		}
	}

	r.review(r.ada)
	for _, tt := range []struct {
		name string
		do   func() *httptest.ResponseRecorder
	}{
		{"error - an answer after submitting", func() *httptest.ResponseRecorder { return r.answer(r.ada, 0, "low") }},
		{"error - a grade after submitting", func() *httptest.ResponseRecorder { return r.grade(r.ada, "B", false) }},
		{"error - leaving after submitting", func() *httptest.ResponseRecorder { return r.hold(r.ada, false) }},
	} {
		if rec := tt.do(); rec.Code != http.StatusConflict || errorCode(t, rec) != "submitted" {
			t.Errorf("%s = %d %s, want 409 submitted", tt.name, rec.Code, rec.Body.String())
		}
	}
}

// The posted body is never the author: a userId in it is refused, and nothing
// is written under the member it names.
func TestPostedUserIDIsRefused(t *testing.T) {
	r := reviewing(t)
	r.hold(r.ada, true)
	post := func(suffix, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", routes.Prefix+r.path(suffix), strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+r.ada.token)
		rec := httptest.NewRecorder()
		r.ada.mux.ServeHTTP(rec, req)
		return rec
	}
	bob := `"userId":"` + r.bobID + `"`
	for suffix, body := range map[string]string{
		"/answer": `{` + bob + `,"paperId":"` + r.papers[0] + `","criterionId":"` + r.design + `","value":"high"}`,
		"/grade":  `{` + bob + `,"grade":"A"}`,
		"/hold":   `{` + bob + `,"held":true}`,
	} {
		if rec := post(suffix, body); rec.Code != http.StatusBadRequest || errorCode(t, rec) != "body_invalid" {
			t.Errorf("POST %s with a userId = %d %s, want 400 body_invalid", suffix, rec.Code, rec.Body.String())
		}
	}
	if got := r.answers(r.ada, ""); len(got.GetItems()) != 0 {
		t.Errorf("a refused answer left %d answers", len(got.GetItems()))
	}
	if q := r.question(); len(q.GetHolders()) != 1 || q.GetHolders()[0].GetUserId() != r.adaID {
		t.Errorf("holders = %v, want ada alone", q.GetHolders())
	}
}

// TestAnswersAndGradesUnlockWhenEveryHolderHasSubmitted: with two holders and
// min_reviewers 2, each reads only their own until both have submitted, then
// every holder's.
func TestAnswersAndGradesUnlockWhenEveryHolderHasSubmitted(t *testing.T) {
	r := reviewing(t)
	r.review(r.ada)
	if got := r.answers(r.bob, ""); len(got.GetItems()) != 0 {
		t.Errorf("bob read %d answers while ada alone held and submitted, want none", len(got.GetItems()))
	}
	if got := r.answers(r.ada, ""); len(got.GetItems()) != 2 {
		t.Errorf("ada read %d of her own answers, want 2", len(got.GetItems()))
	}

	r.hold(r.bob, true)
	r.answer(r.bob, 0, "low")
	if got := r.answers(r.ada, ""); len(got.GetItems()) != 2 {
		t.Errorf("ada read %d answers while bob has not submitted, want only her 2", len(got.GetItems()))
	}
	if got := r.grades(r.ada); len(got.GetItems()) != 1 {
		t.Errorf("ada read %d grades while bob has not submitted, want only hers", len(got.GetItems()))
	}
	if got := r.answers(r.bob, "?userId="+r.adaID); len(got.GetItems()) != 0 {
		t.Errorf("bob, filtering for ada, read %d answers before unlock, want none", len(got.GetItems()))
	}

	r.answer(r.bob, 1, "high")
	r.grade(r.bob, "B", true)
	if q := r.question(); q.GetState() != v1.Question_Submitted {
		t.Fatalf("state = %v, want Submitted", q.GetState())
	}
	for name, c := range map[string]*client{"ada": r.ada, "bob": r.bob} {
		if got := r.answers(c, ""); len(got.GetItems()) != 4 {
			t.Errorf("%s read %d answers after unlock, want 4", name, len(got.GetItems()))
		}
		if got := r.grades(c); len(got.GetItems()) != 2 {
			t.Errorf("%s read %d grades after unlock, want 2", name, len(got.GetItems()))
		}
	}
	if got := r.answers(r.ada, "?userId="+r.bobID+"&paperId="+r.papers[0]); len(got.GetItems()) != 1 {
		t.Errorf("filtered read = %d answers, want bob's one for the paper", len(got.GetItems()))
	}
}

// An anchor lies in a version of the publication of one of the question's
// papers; a version of any other publication, a paper of the topic the
// question does not rest on included, or none at all, is refused.
func TestAnswerAnchorsLieInTheQuestionsPapers(t *testing.T) {
	r := reviewing(t)
	r.hold(r.ada, true)
	for _, tt := range []struct {
		name    string
		version string
		status  int
	}{
		{"the first paper's version", r.versions[0], http.StatusOK},
		{"the second paper's version", r.versions[1], http.StatusOK},
		{"error - a version of a paper outside the question", r.versions[2], http.StatusUnprocessableEntity},
		{"error - a version that does not exist", store.NewID(store.PublicationVersionID), http.StatusUnprocessableEntity},
	} {
		rec := r.answer(r.ada, 0, "high", &v1.Anchor{PublicationVersionId: tt.version})
		if rec.Code != tt.status {
			t.Errorf("%s = %d %s, want %d", tt.name, rec.Code, rec.Body.String(), tt.status)
		}
		if tt.status != http.StatusOK && errorCode(t, rec) != "invalid_content" {
			t.Errorf("%s code = %s, want invalid_content", tt.name, errorCode(t, rec))
		}
	}
}
