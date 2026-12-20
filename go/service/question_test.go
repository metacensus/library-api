package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/metacensus/library-api/go/contract"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// crew is a store whose topics each have more members than memstore derives,
// so a question has several holders.
type crew struct {
	*memstore.Store
	members []string
}

func (s *crew) GetMember(ctx context.Context, topicID, userID string) (*v1.Member, error) {
	if slices.Contains(s.members, userID) {
		if _, err := s.GetTopic(ctx, topicID); err != nil {
			return nil, err
		}
		return &v1.Member{Id: userID}, nil
	}
	return s.Store.GetMember(ctx, topicID, userID)
}

// rig is a topic of ada, bob and eve with two questions over its first two
// papers; cat belongs to no topic.
type rig struct {
	m                  *memstore.Store
	ada, bob, eve, cat *client
	adaID, bobID       string
	topicID            string
	questionID         string // the question the methods act on
	otherID            string // the topic's second question
	design             string
	notes              string
	overall            string
	papers             [3]string
	pubs               [3]string // each paper's publication
	versions           [3]string // one version of each paper's publication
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
	r := &rig{m: m}
	r.ada = signedUpWith(t, Config{Store: s, Reviews: m, Files: m, Bytes: m, Resolver: &fakeResolver{works: works}, InstitutionKey: institution, InstitutionRPID: "example.test"})
	r.bob, r.eve, r.cat = newClient(t, r.ada.mux), newClient(t, r.ada.mux), newClient(t, r.ada.mux)
	signUpAs(t, r.bob, "Bob", "bob@example.com")
	signUpAs(t, r.eve, "Eve", "eve@example.com")
	signUpAs(t, r.cat, "Cat", "cat@example.com")
	r.adaID, r.bobID = r.ada.self(), r.bob.self()
	s.members = []string{r.bobID, r.eve.self()}

	r.topicID = r.ada.topic()
	for i, w := range works {
		pub := r.ada.publication(doiID(doiOf(w)))
		r.pubs[i] = pub.GetId()
		r.papers[i] = r.ada.paper(r.topicID, pub.GetId()).GetId()
		v := &v1.PublicationVersion{Id: store.NewID(store.PublicationVersionID), PublicationId: pub.GetId(), Stage: v1.PublicationVersion_VersionOfRecord}
		if err := m.CreatePublicationVersion(t.Context(), v); err != nil {
			t.Fatalf("create a version: %v", err)
		}
		r.versions[i] = v.GetId()
	}

	judgement, grade := store.NewID(store.MethodologyScaleID), store.NewID(store.MethodologyScaleID)
	r.design, r.notes, r.overall = store.NewID(store.MethodologyCriterionID), store.NewID(store.MethodologyCriterionID), store.NewID(store.MethodologyCriterionID)
	methodology := &v1.Methodology{
		Id:       store.NewID(store.MethodologyID),
		Recorded: timestamppb.Now(),
		Name:     "CPIC",
		Version:  "2022",
		Scales: []*v1.MethodologyScale{
			{ScaleId: judgement, Name: "judgement", Options: []*v1.MethodologyOption{{Value: "high", Label: "High"}, {Value: "low", Label: "Low"}}},
			{ScaleId: grade, Name: "grade", Options: []*v1.MethodologyOption{{Value: "A", Label: "Strong"}, {Value: "B", Label: "Weak"}}},
		},
		Groups: []*v1.MethodologyGroup{
			{
				GroupId: store.NewID(store.MethodologyGroupID), Title: "Each study", Scope: v1.MethodologyGroup_Paper,
				Criteria: []*v1.MethodologyCriterion{
					{CriterionId: r.design, Name: "design", Label: "Design", Prompt: "Is the design sound?", ScaleId: judgement, Required: true, Reason: v1.MethodologyCriterion_Optional},
					{CriterionId: r.notes, Name: "notes", Label: "Notes", Prompt: "Anything else?", ScaleId: judgement, Reason: v1.MethodologyCriterion_Omitted},
				},
			},
			{
				GroupId: store.NewID(store.MethodologyGroupID), Title: "Across studies", Scope: v1.MethodologyGroup_Question,
				Criteria: []*v1.MethodologyCriterion{{CriterionId: r.overall, Name: "overall", Label: "Overall", Prompt: "Do they agree?", ScaleId: judgement, Reason: v1.MethodologyCriterion_Optional}},
			},
		},
		Grade: &v1.MethodologyCriterion{CriterionId: store.NewID(store.MethodologyCriterionID), Name: "grade", Label: "Grade", Prompt: "How strong is the evidence?", ScaleId: grade, Required: true, Reason: v1.MethodologyCriterion_Omitted},
	}
	if err := m.CreateMethodology(t.Context(), methodology); err != nil {
		t.Fatalf("create the methodology: %v", err)
	}
	for i, id := range []*string{&r.questionID, &r.otherID} {
		*id = store.NewID(store.QuestionID)
		question := &v1.Question{
			Id: *id, Recorded: timestamppb.Now(), TopicId: r.topicID, MethodologyId: methodology.GetId(),
			Text: []string{"Carriers have a higher risk.", "Carriers need a lower dose."}[i], PaperIds: r.papers[:2],
		}
		if err := m.CreateQuestion(t.Context(), question); err != nil {
			t.Fatalf("create question %d: %v", i, err)
		}
	}
	return r
}

// other is r acting on the topic's second question.
func (r *rig) other() *rig {
	o := *r
	o.questionID = r.otherID
	return &o
}

func (r *rig) path(suffix string) string {
	return "/topic/" + r.topicID + "/question/" + r.questionID + suffix
}

func (r *rig) hold(c *client, held bool) *httptest.ResponseRecorder {
	return c.do("POST", r.path("/hold"), &v1.HoldSetRequest{TopicId: r.topicID, QuestionId: r.questionID, Held: held})
}

func (r *rig) answer(c *client, paperIdx int, value string, anchors ...*v1.Anchor) *httptest.ResponseRecorder {
	return r.answerTo(c, r.papers[paperIdx], r.design, value, "", anchors...)
}

// answerTo answers criterion for paper (empty for a Question criterion).
func (r *rig) answerTo(c *client, paper, criterion, value, reason string, anchors ...*v1.Anchor) *httptest.ResponseRecorder {
	return c.do("POST", r.path("/answer"), &v1.AnswerSetRequest{
		TopicId: r.topicID, QuestionId: r.questionID, PaperId: paper, CriterionId: criterion, Value: value, Reason: reason, Anchors: anchors,
	})
}

// anchor is a passage on a page of version, placed by userID.
func anchor(version, userID string) *v1.Anchor {
	return &v1.Anchor{
		PublicationVersionId: version,
		Page:                 1,
		Acts:                 []*v1.Provenance{{Producer: &v1.Producer{UserId: userID}, Act: v1.Provenance_Produced, Time: timestamppb.Now()}},
	}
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

// questionRoutes is every question route with the empty request it takes.
var questionRoutes = []struct {
	method, suffix string
	body           proto.Message
}{
	{"GET", "", nil},
	{"POST", "/hold", &v1.HoldSetRequest{}},
	{"GET", "/answer", nil},
	{"POST", "/answer", &v1.AnswerSetRequest{}},
	{"GET", "/grade", nil},
	{"POST", "/grade", &v1.GradeSetRequest{}},
}

// With no reviews store, every methodology and question route answers 503.
func TestReviewRoutesWithoutAStoreAnswer503(t *testing.T) {
	c := signedUpWith(t, Config{})
	topicID := c.topic()
	wantRefusal(t, "list methodologies", c.do("GET", "/methodology", nil), http.StatusServiceUnavailable, "unavailable")
	wantRefusal(t, "get a methodology", c.do("GET", "/methodology/"+store.NewID(store.MethodologyID), nil), http.StatusServiceUnavailable, "unavailable")
	wantRefusal(t, "list questions", c.do("GET", "/topic/"+topicID+"/question", nil), http.StatusServiceUnavailable, "unavailable")
	for _, tt := range questionRoutes {
		path := "/topic/" + topicID + "/question/" + store.NewID(store.QuestionID) + tt.suffix
		wantRefusal(t, tt.method+" "+tt.suffix, c.do(tt.method, path, tt.body), http.StatusServiceUnavailable, "unavailable")
	}
}

func failure(t *testing.T, rec *httptest.ResponseRecorder) *v1.Failure {
	t.Helper()
	var f v1.Failure
	if err := contract.Unmarshal(rec.Body.Bytes(), &f); err != nil {
		t.Fatalf("body is not a Failure: %v: %s", err, rec.Body.String())
	}
	return &f
}

// wantRefusal fails unless rec is a refusal of status whose Failure has code.
func wantRefusal(t *testing.T, name string, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status {
		t.Errorf("%s = %d %s, want %d %s", name, rec.Code, rec.Body.String(), status, code)
		return
	}
	if got := failure(t, rec).GetCode(); got != code {
		t.Errorf("%s code = %q, want %q", name, got, code)
	}
}

// A signed-in user who is not the topic's member is refused every question
// route.
func TestQuestionRoutesNeedAMember(t *testing.T) {
	r := reviewing(t)
	wantRefusal(t, "list questions", r.cat.do("GET", "/topic/"+r.topicID+"/question", nil), http.StatusForbidden, "not_member")
	for _, tt := range questionRoutes {
		wantRefusal(t, tt.method+" "+tt.suffix, r.cat.do(tt.method, r.path(tt.suffix), tt.body), http.StatusForbidden, "not_member")
	}
}

// A topic or question that is not there is a 404, and a question is found
// only under its own topic.
func TestQuestionRoutesFindOnlyTheTopicsQuestions(t *testing.T) {
	r := reviewing(t)
	wantRefusal(t, "an unknown topic", r.ada.do("GET", "/topic/"+store.NewID(store.TopicID)+"/question", nil), http.StatusNotFound, "not_found")
	wantRefusal(t, "a question of another topic", r.ada.do("GET", "/topic/"+r.ada.topic()+"/question/"+r.questionID, nil), http.StatusNotFound, "not_found")
}

// TestReviewJourney claims a question, answers it, grades it without
// submitting, and submits; rejoining after the submission answers it.
func TestReviewJourney(t *testing.T) {
	r := reviewing(t)
	var list v1.QuestionList
	decode(t, r.ada.do("GET", "/topic/"+r.topicID+"/question", nil), &list)
	if len(list.GetItems()) != 2 || len(list.GetItems()[0].GetHolders()) != 0 {
		t.Fatalf("questions = %v, want the topic's two, held by none", list.GetItems())
	}

	var hold v1.Hold
	decode(t, r.hold(r.ada, true), &hold)
	if hold.GetUserId() != r.adaID || !hold.GetHeld() || hold.GetRecorded() == nil || hold.GetSubmitted() != nil {
		t.Fatalf("hold = %v", &hold)
	}
	if q := r.question(); len(q.GetHolders()) != 1 || q.GetHolders()[0].GetUserId() != r.adaID {
		t.Fatalf("question after the claim = %v, want held by ada", q)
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
	if q := r.question(); q.GetHolders()[0].GetSubmitted() == nil {
		t.Fatalf("question after the submission = %v, want its holder submitted", q)
	}

	var rejoined v1.Hold
	decode(t, r.hold(r.ada, true), &rejoined)
	if !rejoined.GetSubmitted().AsTime().Equal(final.GetSubmitted().AsTime()) {
		t.Errorf("hold after the submission = %v, want submitted as the grade's", &rejoined)
	}
}

func TestReviewRefusals(t *testing.T) {
	r := reviewing(t)
	type refusal struct {
		name   string
		do     func() *httptest.ResponseRecorder
		status int
		code   string
	}
	check := func(refusals ...refusal) {
		t.Helper()
		for _, tt := range refusals {
			wantRefusal(t, tt.name, tt.do(), tt.status, tt.code)
		}
	}
	check(
		refusal{"error - an answer from a member who does not hold the question", func() *httptest.ResponseRecorder { return r.answer(r.bob, 0, "high") }, http.StatusForbidden, "not_holder"},
		refusal{"error - a grade from a member who does not hold the question", func() *httptest.ResponseRecorder { return r.grade(r.bob, "A", false) }, http.StatusForbidden, "not_holder"},
		refusal{"error - an unknown question", func() *httptest.ResponseRecorder {
			return r.ada.do("GET", "/topic/"+r.topicID+"/question/"+store.NewID(store.QuestionID), nil)
		}, http.StatusNotFound, "not_found"},
	)

	r.hold(r.ada, true)
	check(
		refusal{"error - a foreign anchor from a member who does not hold the question", func() *httptest.ResponseRecorder {
			return r.answer(r.bob, 0, "high", anchor(r.versions[2], r.bobID))
		}, http.StatusForbidden, "not_holder"},
		refusal{"error - a value off the scale", func() *httptest.ResponseRecorder { return r.answer(r.ada, 0, "middling") }, http.StatusUnprocessableEntity, "invalid_content"},
		refusal{"error - a grade off the scale", func() *httptest.ResponseRecorder { return r.grade(r.ada, "Z", false) }, http.StatusUnprocessableEntity, "invalid_content"},
		refusal{"error - a reason where the criterion omits one", func() *httptest.ResponseRecorder {
			return r.answerTo(r.ada, r.papers[0], r.notes, "high", "because")
		}, http.StatusBadRequest, "reason_omitted"},
		refusal{"error - a reason where the grade omits one", func() *httptest.ResponseRecorder {
			return r.ada.do("POST", r.path("/grade"), &v1.GradeSetRequest{TopicId: r.topicID, QuestionId: r.questionID, Grade: "A", Reason: "because"})
		}, http.StatusBadRequest, "reason_omitted"},
		refusal{"error - an anchor with no act", func() *httptest.ResponseRecorder {
			a := anchor(r.versions[0], r.adaID)
			a.Acts = nil
			return r.answer(r.ada, 0, "high", a)
		}, http.StatusUnprocessableEntity, "invalid_content"},
		refusal{"error - an anchor whose act names another user", func() *httptest.ResponseRecorder {
			return r.answer(r.ada, 0, "high", anchor(r.versions[0], r.bobID))
		}, http.StatusUnprocessableEntity, "invalid_content"},
		refusal{"error - a submission with no grade", func() *httptest.ResponseRecorder { return r.grade(r.ada, "", true) }, http.StatusBadRequest, "incomplete"},
	)

	r.review(r.ada)
	check(
		refusal{"error - a foreign anchor after submitting", func() *httptest.ResponseRecorder {
			return r.answer(r.ada, 0, "high", anchor(r.versions[2], r.adaID))
		}, http.StatusConflict, "submitted"},
		refusal{"error - an answer after submitting", func() *httptest.ResponseRecorder { return r.answer(r.ada, 0, "low") }, http.StatusConflict, "submitted"},
		refusal{"error - a grade after submitting", func() *httptest.ResponseRecorder { return r.grade(r.ada, "B", false) }, http.StatusConflict, "submitted"},
		refusal{"error - leaving after submitting", func() *httptest.ResponseRecorder { return r.hold(r.ada, false) }, http.StatusConflict, "submitted"},
	)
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
		wantRefusal(t, "POST "+suffix+" with a userId", post(suffix, body), http.StatusBadRequest, "body_invalid")
	}
	if got := r.answers(r.ada, ""); len(got.GetItems()) != 0 {
		t.Errorf("a refused answer left %d answers", len(got.GetItems()))
	}
	if q := r.question(); len(q.GetHolders()) != 1 || q.GetHolders()[0].GetUserId() != r.adaID {
		t.Errorf("holders = %v, want ada alone", q.GetHolders())
	}
}

// A member who holds a question of the topic and has not submitted their
// review of it reads only their own answers and grades, on that question and
// on every other of the topic; submitting lifts it.
func TestAHolderWithAReviewPendingReadsOnlyTheirOwn(t *testing.T) {
	r := reviewing(t)
	r.other().review(r.ada)
	r.review(r.ada)

	r.hold(r.bob, true)
	r.answer(r.bob, 0, "low")
	r.answer(r.bob, 1, "low")
	r.grade(r.bob, "B", false)
	wantOwn := map[string]int{"the question held": 2, "the topic's other question": 0}
	for name, q := range map[string]*rig{"the question held": r, "the topic's other question": r.other()} {
		if got := q.answers(r.bob, ""); len(got.GetItems()) != wantOwn[name] {
			t.Errorf("bob read %d answers on %s while his review is pending, want only his own", len(got.GetItems()), name)
		}
		for _, a := range q.answers(r.bob, "").GetItems() {
			if a.GetUserId() != r.bobID {
				t.Errorf("bob read %s's answer on %s while his review is pending", a.GetUserId(), name)
			}
		}
		for _, g := range q.grades(r.bob).GetItems() {
			if g.GetUserId() != r.bobID {
				t.Errorf("bob read %s's grade on %s while his review is pending", g.GetUserId(), name)
			}
		}
	}
	if got := r.answers(r.bob, "?userId="+r.adaID); len(got.GetItems()) != 0 {
		t.Errorf("bob, filtering for ada, read %d answers while his review is pending, want none", len(got.GetItems()))
	}

	r.grade(r.bob, "B", true)
	if got := r.other().answers(r.bob, ""); len(got.GetItems()) != 2 {
		t.Errorf("bob read %d answers on the other question after submitting, want ada's 2", len(got.GetItems()))
	}
}

// A member who holds no question of the topic, and one who has submitted every
// review they hold, read every member's answers and grades.
func TestAMemberWithNoReviewPendingReadsEveryones(t *testing.T) {
	r := reviewing(t)
	r.review(r.ada)
	r.hold(r.bob, true)
	r.answer(r.bob, 0, "low")
	r.grade(r.bob, "B", false)

	if got := r.answers(r.eve, ""); len(got.GetItems()) != 3 {
		t.Errorf("eve, who holds nothing, read %d answers, want ada's 2 and bob's 1", len(got.GetItems()))
	}
	if got := r.grades(r.eve); len(got.GetItems()) != 2 {
		t.Errorf("eve read %d grades, want ada's and bob's", len(got.GetItems()))
	}
	if got := r.answers(r.ada, "?userId="+r.bobID); len(got.GetItems()) != 1 {
		t.Errorf("ada, whose review is submitted, read %d of bob's answers, want 1", len(got.GetItems()))
	}
	if got := r.answers(r.eve, "?userId="+r.bobID+"&paperId="+r.papers[0]); len(got.GetItems()) != 1 {
		t.Errorf("filtered read = %d answers, want bob's one for the paper", len(got.GetItems()))
	}
}

// An anchor lies in a version of the publication of the answer's paper, or of
// any of the question's papers where the answer names none; a version of any
// other publication, one of a paper of the topic the question does not rest
// on included, or none at all, is refused.
func TestAnswerAnchorsLieInTheAnswersPaper(t *testing.T) {
	r := reviewing(t)
	r.hold(r.ada, true)
	for _, tt := range []struct {
		name      string
		paper     string
		criterion string
		versions  []string
		status    int
	}{
		{"the paper's own version", r.papers[0], r.design, []string{r.versions[0]}, http.StatusOK},
		{"the other paper's version, for the other paper", r.papers[1], r.design, []string{r.versions[1]}, http.StatusOK},
		{"error - the other paper's version, for this paper", r.papers[0], r.design, []string{r.versions[1]}, http.StatusUnprocessableEntity},
		{"either paper's version, for a Question criterion", "", r.overall, []string{r.versions[0], r.versions[1]}, http.StatusOK},
		{"error - a version of a paper outside the question", r.papers[0], r.design, []string{r.versions[2]}, http.StatusUnprocessableEntity},
		{"error - a version of a paper outside the question, for a Question criterion", "", r.overall, []string{r.versions[2]}, http.StatusUnprocessableEntity},
		{"error - an answer's paper the topic does not hold", store.NewID(store.PaperID), r.design, []string{r.versions[0]}, http.StatusUnprocessableEntity},
		{"error - a version that does not exist", r.papers[0], r.design, []string{store.NewID(store.PublicationVersionID)}, http.StatusUnprocessableEntity},
		{"error - one valid anchor and one foreign", r.papers[0], r.design, []string{r.versions[0], r.versions[2]}, http.StatusUnprocessableEntity},
	} {
		var anchors []*v1.Anchor
		for _, v := range tt.versions {
			anchors = append(anchors, anchor(v, r.adaID))
		}
		rec := r.answerTo(r.ada, tt.paper, tt.criterion, "high", "", anchors...)
		if tt.status == http.StatusOK {
			if rec.Code != tt.status {
				t.Errorf("%s = %d %s, want 200", tt.name, rec.Code, rec.Body.String())
			}
			continue
		}
		wantRefusal(t, tt.name, rec, tt.status, "invalid_content")
	}
	// The refused answers stored nothing: of the table's, only the three valid
	// ones.
	if got := r.answers(r.ada, ""); len(got.GetItems()) != 3 {
		t.Errorf("ada holds %d answers, want the 3 keys the valid cases set", len(got.GetItems()))
	}
}

// An anchor's file is a file of the anchor's version, set with its quads.
func TestAnswerAnchorFilesLieInTheAnchorsVersion(t *testing.T) {
	r := reviewing(t)
	r.hold(r.ada, true)
	file0 := r.ada.file(r.versions[0], aPDF)
	file1 := r.ada.file(r.versions[1], append([]byte("%PDF-1.7\n"), "second\n%%EOF\n"...))
	sibling := &v1.PublicationVersion{Id: store.NewID(store.PublicationVersionID), PublicationId: r.pubs[0], Stage: v1.PublicationVersion_AcceptedManuscript}
	if err := r.m.CreatePublicationVersion(t.Context(), sibling); err != nil {
		t.Fatalf("create a second version: %v", err)
	}
	fileOfSibling := r.ada.file(sibling.GetId(), []byte("%PDF-1.7\nthird\n%%EOF\n"))
	quads := []*v1.Anchor_Quad{{Page: 1, Centipoints: []int32{0, 0, 100, 0, 100, 100, 0, 100}}}
	located := func(version, file string, withQuads bool) *v1.Anchor {
		a := anchor(version, r.adaID)
		a.PublicationFileId = file
		if withQuads {
			a.Page, a.Quads = 0, quads
		}
		return a
	}
	for _, tt := range []struct {
		name   string
		anchor *v1.Anchor
		status int
	}{
		{"quads on a file of the version", located(r.versions[0], file0.GetId(), true), http.StatusOK},
		{"error - quads on a file of another version", located(r.versions[0], file1.GetId(), true), http.StatusUnprocessableEntity},
		{"error - quads on a file of another version of the same publication", located(r.versions[0], fileOfSibling.GetId(), true), http.StatusUnprocessableEntity},
		{"error - quads on a file that does not exist", located(r.versions[0], store.NewID(store.PublicationFileID), true), http.StatusUnprocessableEntity},
		{"error - quads with no file", located(r.versions[0], "", true), http.StatusUnprocessableEntity},
		{"error - a file with no quads", located(r.versions[0], file0.GetId(), false), http.StatusUnprocessableEntity},
	} {
		rec := r.answer(r.ada, 0, "high", tt.anchor)
		if tt.status == http.StatusOK {
			if rec.Code != tt.status {
				t.Errorf("%s = %d %s, want 200", tt.name, rec.Code, rec.Body.String())
			}
			continue
		}
		wantRefusal(t, tt.name, rec, tt.status, "invalid_content")
	}
}
