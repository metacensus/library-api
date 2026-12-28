package service

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// conversing is a member's client, a topic of theirs, the memstore holding
// everything, and the client of the one identity the service admits as the
// agent's worker.
type conversing struct {
	member, worker *client
	topicID        string
	m              *memstore.Store
	sessions       auth.Sessions
	runID          string // the run holdRun stored, which a spec selects
}

func conversationUp(t *testing.T) *conversing {
	t.Helper()
	m := memstore.New(nil)
	sessions := auth.NewMemorySessionsWith(auth.MemoryConfig{Now: func() time.Time { return testNow }})
	cfg := Config{Store: m, Analyses: m, Runs: m, Sessions: sessions, Now: func() time.Time { return testNow }}
	member := signedUpWith(t, cfg)
	worker := newClient(t, member.mux)
	user := &v1.User{Name: "Agent", Email: "agent@example.com", Country: "GB"}
	interp, sig := worker.sign(user)
	var session v1.Session
	decode(t, worker.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: interp, PublicKey: worker.publicKey(), CredentialId: worker.credentialID, UserHandle: worker.userHandle, UserSignature: sig,
	}), &session)
	worker.token = session.GetToken()

	// The service binds the worker at construction, so a second one serves the
	// sessions the first issued.
	cfg.Worker = worker.self()
	mux := mount(newInMemory(cfg))
	member.mux, worker.mux = mux, mux
	cv := &conversing{member: member, worker: worker, topicID: member.topic(), m: m, sessions: sessions}
	cv.runID = holdRun(t, m, cv.topicID).GetId()
	return cv
}

// content is specContent selecting the run holdRun stored.
func (cv *conversing) content() *v1.AnalysisSpecCreateRequest {
	content := specContent(cv.topicID)
	content.Selection.RunId = cv.runID
	return content
}

// specIn is a spec of the topic whose sandbox is sandbox.
func (cv *conversing) specIn(sandbox v1.AnalysisSandbox_Kind) *v1.AnalysisSpec {
	cv.member.t.Helper()
	content := cv.content()
	content.Sandbox = sandbox
	return cv.member.spec(content)
}

func (cv *conversing) path(spec *v1.AnalysisSpec, leaf string) string {
	return "/topic/" + cv.topicID + "/analysis-spec/" + spec.GetId() + "/" + leaf
}

func (cv *conversing) send(spec *v1.AnalysisSpec, text string, about *v1.AnalysisChatMessage_About) *httptest.ResponseRecorder {
	cv.member.t.Helper()
	return cv.member.do("POST", cv.path(spec, "message"), &v1.AnalysisChatMessageSendRequest{
		TopicId: cv.topicID, AnalysisSpecId: spec.GetId(), Text: text, About: about,
	})
}

// reply posts req as c, in reply to the spec's first message unless req names
// another.
func (cv *conversing) reply(c *client, spec *v1.AnalysisSpec, req *v1.AnalysisChatMessageReplyRequest) *httptest.ResponseRecorder {
	c.t.Helper()
	req.TopicId, req.AnalysisSpecId = cv.topicID, spec.GetId()
	if req.InReplyTo == 0 {
		req.InReplyTo = 1
	}
	return c.do("POST", cv.path(spec, "reply"), req)
}

func (cv *conversing) list(c *client, spec *v1.AnalysisSpec, after uint32) *v1.AnalysisChatMessageList {
	c.t.Helper()
	var list v1.AnalysisChatMessageList
	decode(c.t, c.do("GET", cv.path(spec, "message")+"?after="+strconv.Itoa(int(after)), nil), &list)
	return &list
}

// proposal is a proposal on revision base that the spec's content is
// changed in, in sandbox.
func (cv *conversing) proposal(base uint32, sandbox v1.AnalysisSandbox_Kind) *v1.AnalysisChatMessage_Proposal {
	content := cv.content()
	return &v1.AnalysisChatMessage_Proposal{
		BaseRevision: base, Question: "Does DPYD*2A raise the odds of any toxicity?",
		Selection: content.GetSelection(), Comparability: content.GetComparability(), Plan: content.GetPlan(), Sandbox: sandbox,
	}
}

// TestAnalysisConversationJourney: a member's message opens the session, the
// worker replies, and each reads the messages past a seq.
func TestAnalysisConversationJourney(t *testing.T) {
	cv := conversationUp(t)
	spec := cv.specIn(v1.AnalysisSandbox_StatsPython)

	var sent v1.AnalysisChatMessage
	decode(t, cv.send(spec, "Why a random-effects model?", &v1.AnalysisChatMessage_About{Quote: "random effects"}), &sent)
	if sent.GetSeq() != 1 || sent.GetRole() != v1.AnalysisChatMessage_Member || sent.GetUserId() != cv.member.self() ||
		sent.GetTopicId() != cv.topicID || sent.GetAnalysisSpecId() != spec.GetId() || sent.GetRecorded() == nil {
		t.Fatalf("sent = %v", &sent)
	}

	var replied v1.AnalysisChatMessage
	decode(t, cv.reply(cv.worker, spec, &v1.AnalysisChatMessageReplyRequest{
		Text: "The studies differ in design.", Proposal: cv.proposal(1, v1.AnalysisSandbox_StatsPython),
	}), &replied)
	if replied.GetSeq() != 2 || replied.GetRole() != v1.AnalysisChatMessage_Agent || replied.GetUserId() != "" || replied.GetProposal().GetBaseRevision() != 1 {
		t.Fatalf("replied = %v", &replied)
	}

	for _, tt := range []struct {
		name  string
		c     *client
		after uint32
		want  []uint32
	}{
		{"success - a member reads all", cv.member, 0, []uint32{1, 2}},
		{"success - a member reads past a seq", cv.member, 1, []uint32{2}},
		{"success - a member reads past the last", cv.member, 2, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var got []uint32
			for _, m := range cv.list(tt.c, spec, tt.after).GetItems() {
				got = append(got, m.GetSeq())
			}
			if len(got) != len(tt.want) {
				t.Fatalf("seqs = %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Fatalf("seqs = %v, want %v", got, tt.want)
				}
			}
		})
	}
}

func TestSendAnalysisChatMessage(t *testing.T) {
	for _, tt := range []struct {
		name  string
		text  string
		about func(cv *conversing, spec *v1.AnalysisSpec) *v1.AnalysisChatMessage_About
		spec  v1.AnalysisSandbox_Kind
		want  int
		code  string
	}{
		{name: "success - text alone", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusOK},
		{name: "success - about a quote", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusOK, about: func(*conversing, *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{Quote: "axis"}
		}},
		{name: "success - about a cell the run holds", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusOK, about: func(*conversing, *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{Cell: &v1.AnalysisCell{RowId: "row-1", Field: "n_events"}}
		}},
		{name: "success - about an analysis's ref", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusOK, about: func(cv *conversing, spec *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{AnalysisId: cv.finished(spec).GetId(), Step: "s1", Ref: "s1/estimate"}
		}},
		{name: "error - empty text", text: "", spec: v1.AnalysisSandbox_StatsR, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - blank text", text: " \n", spec: v1.AnalysisSandbox_StatsR, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - an empty about", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusBadRequest, code: "message_invalid", about: func(*conversing, *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{}
		}},
		{name: "error - a step without an analysis", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusBadRequest, code: "message_invalid", about: func(*conversing, *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{Quote: "q", Step: "s1"}
		}},
		{name: "error - a ref without an analysis", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusBadRequest, code: "message_invalid", about: func(*conversing, *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{Quote: "q", Ref: "s1/estimate"}
		}},
		{name: "error - a ref not under its step", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusBadRequest, code: "message_invalid", about: func(cv *conversing, spec *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{AnalysisId: cv.finished(spec).GetId(), Step: "s2", Ref: "s1/estimate"}
		}},
		{name: "error - a cell the run does not hold", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusUnprocessableEntity, code: "invalid_content", about: func(*conversing, *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{Cell: &v1.AnalysisCell{RowId: "row-1", Field: "n_total"}}
		}},
		{name: "error - an analysis no topic holds", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusNotFound, code: "not_found", about: func(*conversing, *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{AnalysisId: store.NewID(store.AnalysisID)}
		}},
		{name: "error - another spec's analysis", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusUnprocessableEntity, code: "invalid_content", about: func(cv *conversing, _ *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{AnalysisId: cv.finished(cv.specIn(v1.AnalysisSandbox_StatsR)).GetId()}
		}},
		{name: "error - a ref the receipt does not hold", text: "Why?", spec: v1.AnalysisSandbox_StatsR, want: http.StatusUnprocessableEntity, code: "invalid_content", about: func(cv *conversing, spec *v1.AnalysisSpec) *v1.AnalysisChatMessage_About {
			return &v1.AnalysisChatMessage_About{AnalysisId: cv.finished(spec).GetId(), Step: "s1", Ref: "s1/median"}
		}},
		{name: "error - no sandbox to open the session in", text: "Why?", spec: v1.AnalysisSandbox_Unspecified, want: http.StatusConflict, code: "sandbox_required"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cv := conversationUp(t)
			spec := cv.specIn(tt.spec)
			var about *v1.AnalysisChatMessage_About
			if tt.about != nil {
				about = tt.about(cv, spec)
			}
			rec := cv.send(spec, tt.text, about)
			if rec.Code != tt.want || (tt.code != "" && errorCode(t, rec) != tt.code) {
				t.Fatalf("send = %d %s, want %d %q", rec.Code, rec.Body.String(), tt.want, tt.code)
			}
			if stored := len(cv.list(cv.member, spec, 0).GetItems()); (tt.want == http.StatusOK) != (stored == 1) {
				t.Errorf("%d message(s) stored after a send answering %d", stored, rec.Code)
			}
		})
	}
}

// A refusal of the message answers before a spec it names is looked up, and a
// spec's lookup answers before the session opens.
func TestSendAnalysisChatMessageChecksInOrder(t *testing.T) {
	cv := conversationUp(t)
	unknown := &v1.AnalysisSpec{Id: store.NewID(store.AnalysisSpecID)}
	if rec := cv.send(unknown, "", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("empty text to an unknown spec = %d, want 400", rec.Code)
	}
	if rec := cv.send(unknown, "Why?", nil); rec.Code != http.StatusNotFound {
		t.Errorf("a message to an unknown spec = %d, want 404", rec.Code)
	}
}

func TestReplyAnalysisChatMessage(t *testing.T) {
	for _, tt := range []struct {
		name    string
		by      func(cv *conversing) *client
		opened  bool
		req     *v1.AnalysisChatMessageReplyRequest
		want    int
		code    string
		revised bool // the spec is on revision 2
	}{
		{name: "success - text alone", opened: true, req: &v1.AnalysisChatMessageReplyRequest{Text: "Because."}, want: http.StatusOK},
		{name: "success - a proposal on the latest revision in the session's sandbox", opened: true, want: http.StatusOK,
			req: &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: &v1.AnalysisChatMessage_Proposal{BaseRevision: 1, Sandbox: v1.AnalysisSandbox_StatsPython}}},
		{name: "error - a member", by: func(cv *conversing) *client { return cv.member }, opened: true, req: &v1.AnalysisChatMessageReplyRequest{Text: "Because."}, want: http.StatusForbidden, code: "not_runner"},
		{name: "error - a member's empty text", by: func(cv *conversing) *client { return cv.member }, opened: true, req: &v1.AnalysisChatMessageReplyRequest{}, want: http.StatusForbidden, code: "not_runner"},
		{name: "error - no session", req: &v1.AnalysisChatMessageReplyRequest{Text: "Because."}, want: http.StatusForbidden, code: "not_runner"},
		{name: "error - empty text", opened: true, req: &v1.AnalysisChatMessageReplyRequest{}, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - an empty about", opened: true, want: http.StatusBadRequest, code: "message_invalid",
			req: &v1.AnalysisChatMessageReplyRequest{Text: "Because.", About: &v1.AnalysisChatMessage_About{}}},
		{name: "error - a proposal the spec cannot hold", opened: true, want: http.StatusBadRequest, code: "message_invalid",
			req: &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: &v1.AnalysisChatMessage_Proposal{BaseRevision: 1, Sandbox: v1.AnalysisSandbox_StatsPython,
				Selection: &v1.AnalysisSelection{Filters: []*v1.AnalysisFilter{{Field: "design", Operator: v1.AnalysisFilter_In}}}}}},
		{name: "error - a cell the run does not hold", opened: true, want: http.StatusUnprocessableEntity, code: "invalid_content",
			req: &v1.AnalysisChatMessageReplyRequest{Text: "Because.", About: &v1.AnalysisChatMessage_About{Cell: &v1.AnalysisCell{RowId: "row-9", Field: "n_events"}}}},
		{name: "error - a proposal on an earlier revision", opened: true, revised: true, want: http.StatusConflict, code: "stale_revision",
			req: &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: &v1.AnalysisChatMessage_Proposal{BaseRevision: 1, Sandbox: v1.AnalysisSandbox_StatsPython}}},
		{name: "error - a proposal in another sandbox", opened: true, want: http.StatusConflict, code: "sandbox_changed",
			req: &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: &v1.AnalysisChatMessage_Proposal{BaseRevision: 1, Sandbox: v1.AnalysisSandbox_StatsR}}},
		{name: "error - a proposal in no sandbox", opened: true, want: http.StatusConflict, code: "sandbox_changed",
			req: &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: &v1.AnalysisChatMessage_Proposal{BaseRevision: 1}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cv := conversationUp(t)
			spec := cv.specIn(v1.AnalysisSandbox_StatsPython)
			if tt.opened {
				decode(t, cv.send(spec, "Why?", nil), &v1.AnalysisChatMessage{})
			}
			if tt.revised {
				content := cv.content()
				content.Sandbox = v1.AnalysisSandbox_StatsPython
				decode(t, cv.member.edit(spec, 1, content), &v1.AnalysisSpec{})
			}
			req := tt.req
			if p := req.GetProposal(); p != nil && tt.code != "message_invalid" {
				req.Proposal = cv.proposal(p.GetBaseRevision(), p.GetSandbox())
			}
			by := cv.worker
			if tt.by != nil {
				by = tt.by(cv)
			}
			rec := cv.reply(by, spec, req)
			if rec.Code != tt.want || (tt.code != "" && errorCode(t, rec) != tt.code) {
				t.Fatalf("reply = %d %s, want %d %q", rec.Code, rec.Body.String(), tt.want, tt.code)
			}
			stored := len(cv.list(cv.member, spec, 0).GetItems())
			if want := map[bool]int{true: 2, false: 1}[tt.want == http.StatusOK]; tt.opened && stored != want {
				t.Errorf("%d message(s) stored after a reply answering %d, want %d", stored, rec.Code, want)
			}
		})
	}
}

// TestReplyAnalysisChatMessageReasons: a proposal's reasons are checked
// against its own content, and a proposal may leave them out.
func TestReplyAnalysisChatMessageReasons(t *testing.T) {
	why := "Only the cohort designs report the exposure the same way."
	for _, tt := range []struct {
		name    string
		reasons []*v1.AnalysisChatMessage_Proposal_Reason
		want    int
		error   string
	}{
		{name: "success - no reasons", want: http.StatusOK},
		{name: "success - a reason for a clause, a filter and a step parameter", want: http.StatusOK, reasons: []*v1.AnalysisChatMessage_Proposal_Reason{
			{Part: v1.AnalysisSpec_Outcome, Why: why},
			{Part: v1.AnalysisSpec_Filter, Key: "design", Why: why},
			{Part: v1.AnalysisSpec_Step, Key: "s1", Param: "method", Why: why},
		}},
		{name: "error - an empty why", want: http.StatusBadRequest, error: "reason 1 says no why",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Part: v1.AnalysisSpec_Outcome, Why: " "}}},
		{name: "error - an unspecified part", want: http.StatusBadRequest, error: "reason 1 names part Unspecified, which a reason may not name",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Why: why}}},
		{name: "error - a part with a why of its own", want: http.StatusBadRequest, error: "reason 1 names part Study, which a reason may not name",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Part: v1.AnalysisSpec_Study, Key: "papr:a", Why: why}}},
		{name: "error - an unknown part", want: http.StatusBadRequest, error: "reason 1 names part 99, which a reason may not name",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Part: 99, Why: why}}},
		{name: "error - a parameter on a filter", want: http.StatusBadRequest, error: "reason 1 names parameter method on part Filter, which holds none",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Part: v1.AnalysisSpec_Filter, Key: "design", Param: "method", Why: why}}},
		{name: "error - a step with no parameter", want: http.StatusBadRequest, error: "reason 1 names no parameter of step s1",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Part: v1.AnalysisSpec_Step, Key: "s1", Why: why}}},
		{name: "error - a filter the selection does not hold", want: http.StatusBadRequest, error: "reason 1 names filter setting, which the selection does not hold",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Part: v1.AnalysisSpec_Filter, Key: "setting", Why: why}}},
		{name: "error - a step the plan does not hold", want: http.StatusBadRequest, error: "reason 2 names step s9, which the plan does not hold",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Part: v1.AnalysisSpec_Outcome, Why: why}, {Part: v1.AnalysisSpec_Step, Key: "s9", Param: "method", Why: why}}},
		{name: "error - a parameter the step does not hold", want: http.StatusBadRequest, error: "reason 1 names parameter tau_squared of step s1, which the step does not hold",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Part: v1.AnalysisSpec_Step, Key: "s1", Param: "tau_squared", Why: why}}},
		{name: "error - a key on a part held once", want: http.StatusBadRequest, error: "reason 1 names key grade_3 on part Outcome, which the spec holds once",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Part: v1.AnalysisSpec_Outcome, Key: "grade_3", Why: why}}},
		{name: "error - two reasons for one part, key and parameter", want: http.StatusBadRequest, error: "reason 2 names the part, key and parameter reason 1 names",
			reasons: []*v1.AnalysisChatMessage_Proposal_Reason{{Part: v1.AnalysisSpec_Filter, Key: "design", Why: why}, {Part: v1.AnalysisSpec_Filter, Key: "design", Why: why}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cv := conversationUp(t)
			spec := cv.specIn(v1.AnalysisSandbox_StatsPython)
			decode(t, cv.send(spec, "Why?", nil), &v1.AnalysisChatMessage{})
			proposal := cv.proposal(1, v1.AnalysisSandbox_StatsPython)
			proposal.Plan[0].Params = []*v1.AnalysisStep_Param{{Name: "method", Value: "random_effects"}}
			proposal.Reasons = tt.reasons
			rec := cv.reply(cv.worker, spec, &v1.AnalysisChatMessageReplyRequest{Text: "Try this.", Proposal: proposal})
			if rec.Code != tt.want {
				t.Fatalf("reply = %d %s, want %d", rec.Code, rec.Body.String(), tt.want)
			}
			if tt.want == http.StatusOK {
				var stored v1.AnalysisChatMessage
				decode(t, rec, &stored)
				if got := stored.GetProposal().GetReasons(); !reasonsEqual(got, tt.reasons) {
					t.Errorf("stored reasons = %v, want %v", got, tt.reasons)
				}
				return
			}
			var failure struct{ Error, Code string }
			if err := json.Unmarshal(rec.Body.Bytes(), &failure); err != nil {
				t.Fatalf("error body is not the envelope: %v: %s", err, rec.Body.String())
			}
			if failure.Code != "message_invalid" || failure.Error != tt.error {
				t.Errorf("refusal = %q %q, want message_invalid %q", failure.Code, failure.Error, tt.error)
			}
		})
	}
}

func reasonsEqual(a, b []*v1.AnalysisChatMessage_Proposal_Reason) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !proto.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

// withoutRuns serves c's spec routes over the same store and sessions with no
// run store.
func withoutRuns(c *client, m *memstore.Store, sessions auth.Sessions) {
	c.mux = mount(newInMemory(Config{Store: m, Analyses: m, Sessions: sessions, Now: func() time.Time { return testNow }}))
}

// A message about a cell needs the runs store that holds the cell.
func TestSendAnalysisChatMessageAboutACellWithoutRuns(t *testing.T) {
	m := memstore.New(nil)
	sessions := auth.NewMemorySessionsWith(auth.MemoryConfig{Now: func() time.Time { return testNow }})
	c := signedUpWith(t, Config{Store: m, Analyses: m, Runs: m, Sessions: sessions})
	topicID := c.topic()
	content := specContent(topicID)
	content.Selection.RunId = holdRun(t, m, topicID).GetId()
	content.Sandbox = v1.AnalysisSandbox_StatsPython
	spec := c.spec(content)
	withoutRuns(c, m, sessions)
	rec := c.do("POST", "/topic/"+topicID+"/analysis-spec/"+spec.GetId()+"/message", &v1.AnalysisChatMessageSendRequest{
		TopicId: topicID, AnalysisSpecId: spec.GetId(), Text: "Why?",
		About: &v1.AnalysisChatMessage_About{Cell: &v1.AnalysisCell{RowId: "row-1", Field: "n_events"}},
	})
	if rec.Code != http.StatusNotImplemented {
		t.Errorf("a message about a cell with no runs store = %d, want 501", rec.Code)
	}
}

// With no Worker configured, no caller replies.
func TestReplyAnalysisChatMessageWithoutAWorker(t *testing.T) {
	c, topicID, _ := analysesUp(t)
	content := specContent(topicID)
	content.Sandbox = v1.AnalysisSandbox_StatsPython
	spec := c.spec(content)
	rec := c.do("POST", "/topic/"+topicID+"/analysis-spec/"+spec.GetId()+"/reply", &v1.AnalysisChatMessageReplyRequest{
		TopicId: topicID, AnalysisSpecId: spec.GetId(), Text: "Because.",
	})
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "not_runner" {
		t.Errorf("a reply with no worker = %d %q, want 403 not_runner", rec.Code, errorCode(t, rec))
	}
}

// Once the session opens, a revision keeps its sandbox; a stale revision is
// refused first.
func TestUpdateAnalysisSpecKeepsTheSessionsSandbox(t *testing.T) {
	cv := conversationUp(t)
	spec := cv.specIn(v1.AnalysisSandbox_StatsPython)
	opened := cv.content()
	opened.Sandbox = v1.AnalysisSandbox_StatsR
	elsewhere := cv.content()
	elsewhere.Sandbox = v1.AnalysisSandbox_StatsPython

	if rec := cv.member.edit(spec, 1, opened); rec.Code != http.StatusOK {
		t.Fatalf("a revision in another sandbox before the session opens = %d, want 200", rec.Code)
	}
	decode(t, cv.send(spec, "Why?", nil), &v1.AnalysisChatMessage{})
	for _, tt := range []struct {
		name     string
		expected uint32
		content  *v1.AnalysisSpecCreateRequest
		want     int
		code     string
	}{
		{"error - another sandbox", 2, elsewhere, http.StatusConflict, "sandbox_changed"},
		{"error - no sandbox", 2, cv.content(), http.StatusConflict, "sandbox_changed"},
		{"error - a stale revision in another sandbox", 1, elsewhere, http.StatusConflict, "stale_revision"},
		{"success - the session's sandbox", 2, opened, http.StatusOK, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := cv.member.edit(spec, tt.expected, tt.content)
			if rec.Code != tt.want || (tt.code != "" && errorCode(t, rec) != tt.code) {
				t.Errorf("edit = %d %s, want %d %q", rec.Code, rec.Body.String(), tt.want, tt.code)
			}
		})
	}
}

// A signed-in user who is not the topic's member sends and reads nothing, and
// the worker reads nothing either.
func TestAnalysisConversationNeedsAMember(t *testing.T) {
	cv := conversationUp(t)
	spec := cv.specIn(v1.AnalysisSandbox_StatsPython)
	decode(t, cv.send(spec, "Why?", nil), &v1.AnalysisChatMessage{})
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"send":    cv.worker.do("POST", cv.path(spec, "message"), &v1.AnalysisChatMessageSendRequest{TopicId: cv.topicID, AnalysisSpecId: spec.GetId(), Text: "Why?"}),
		"list":    cv.worker.do("GET", cv.path(spec, "message"), nil),
		"session": cv.worker.do("GET", cv.path(spec, "session"), nil),
	} {
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "not_member" {
			t.Errorf("a non-member's %s = %d %q, want 403 not_member", name, rec.Code, errorCode(t, rec))
		}
	}
	unknown := &v1.AnalysisSpec{Id: store.NewID(store.AnalysisSpecID)}
	for _, leaf := range []string{"message", "session"} {
		if rec := cv.member.do("GET", cv.path(unknown, leaf), nil); rec.Code != http.StatusNotFound {
			t.Errorf("a read of an unknown spec's %s = %d, want 404", leaf, rec.Code)
		}
	}
}

func TestGetAnalysisSession(t *testing.T) {
	cv := conversationUp(t)
	spec := cv.specIn(v1.AnalysisSandbox_StatsPython)
	session := func(state v1.AnalysisSession_State, since *timestamppb.Timestamp) {
		t.Helper()
		var got v1.AnalysisSession
		decode(t, cv.member.do("GET", cv.path(spec, "session"), nil), &got)
		want := &v1.AnalysisSession{TopicId: cv.topicID, AnalysisSpecId: spec.GetId(), State: state, Since: since}
		if !proto.Equal(&got, want) {
			t.Errorf("session = %v, want %v", &got, want)
		}
	}
	session(v1.AnalysisSession_Idle, nil)
	decode(t, cv.send(spec, "Why?", nil), &v1.AnalysisChatMessage{})
	session(v1.AnalysisSession_Reading, timestamppb.New(testNow))
	failed := testNow.Add(time.Minute)
	if err := cv.m.FailAnalysisSession(context.Background(), cv.topicID, spec.GetId(), failed); err != nil {
		t.Fatal(err)
	}
	session(v1.AnalysisSession_Failed, timestamppb.New(failed))
	decode(t, cv.reply(cv.worker, spec, &v1.AnalysisChatMessageReplyRequest{Text: "Because."}), &v1.AnalysisChatMessage{})
	session(v1.AnalysisSession_Idle, timestamppb.New(testNow))
}

// finished is a Complete analysis of spec, its receipt holding s1/estimate.
func (cv *conversing) finished(spec *v1.AnalysisSpec) *v1.Analysis {
	cv.member.t.Helper()
	a := running(cv.member.t, cv.member, cv.m, spec, cv.member.self())
	decode(cv.member.t, cv.member.post(complete(a, 5)), &v1.Analysis{})
	return a
}

// An agent's reply names the member's message it answers, once: a second
// reply to it answers 409, and a seq that is no member message 422, 0 among
// them. A member's message names none.
func TestReplyAnalysisChatMessageAnswersOneMessage(t *testing.T) {
	cv := conversationUp(t)
	spec := cv.specIn(v1.AnalysisSandbox_StatsPython)
	var asked v1.AnalysisChatMessage
	decode(t, cv.send(spec, "Why?", nil), &asked)
	if asked.GetInReplyTo() != 0 {
		t.Errorf("a member's message names in_reply_to %d, want 0", asked.GetInReplyTo())
	}
	var replied v1.AnalysisChatMessage
	decode(t, cv.reply(cv.worker, spec, &v1.AnalysisChatMessageReplyRequest{Text: "Because.", InReplyTo: asked.GetSeq()}), &replied)
	held := cv.list(cv.member, spec, 0).GetItems()
	if replied.GetInReplyTo() != asked.GetSeq() || held[1].GetInReplyTo() != asked.GetSeq() {
		t.Fatalf("replied = %v, read back as %v, want each to answer seq %d", &replied, held[1], asked.GetSeq())
	}

	for _, tt := range []struct {
		name      string
		inReplyTo uint32
		want      int
		code      string
	}{
		{"error - a second reply to the message", 1, http.StatusConflict, "already_exists"},
		{"error - the agent's own message", 2, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a seq past the last", 3, http.StatusUnprocessableEntity, "invalid_content"},
		{"error - 0", 0, http.StatusUnprocessableEntity, "invalid_content"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Posted bare: reply fills a 0 in_reply_to.
			rec := cv.worker.do("POST", cv.path(spec, "reply"), &v1.AnalysisChatMessageReplyRequest{
				TopicId: cv.topicID, AnalysisSpecId: spec.GetId(), Text: "Again.", InReplyTo: tt.inReplyTo,
			})
			if rec.Code != tt.want || errorCode(t, rec) != tt.code {
				t.Fatalf("reply = %d %s, want %d %q", rec.Code, rec.Body, tt.want, tt.code)
			}
			if stored := len(cv.list(cv.member, spec, 0).GetItems()); stored != 2 {
				t.Errorf("%d messages stored after a refusal, want 2", stored)
			}
		})
	}
}

// A reply is read for the message it answers before its proposal's revision:
// a retried reply that landed answers 409 `already_exists` after the spec
// gains a revision, and one answering 0 with a stale proposal 422.
func TestReplyAnalysisChatMessageAnswersBeforeItsProposal(t *testing.T) {
	cv := conversationUp(t)
	spec := cv.specIn(v1.AnalysisSandbox_StatsPython)
	decode(t, cv.send(spec, "Why?", nil), &v1.AnalysisChatMessage{})
	reply := func(inReplyTo uint32) *v1.AnalysisChatMessageReplyRequest {
		return &v1.AnalysisChatMessageReplyRequest{
			TopicId: cv.topicID, AnalysisSpecId: spec.GetId(), Text: "Try this.", InReplyTo: inReplyTo,
			Proposal: cv.proposal(1, v1.AnalysisSandbox_StatsPython),
		}
	}
	decode(t, cv.worker.do("POST", cv.path(spec, "reply"), reply(1)), &v1.AnalysisChatMessage{})
	content := cv.content()
	content.Sandbox = v1.AnalysisSandbox_StatsPython
	decode(t, cv.member.edit(spec, 1, content), &v1.AnalysisSpec{})

	for _, tt := range []struct {
		name      string
		inReplyTo uint32
		want      int
		code      string
	}{
		{"error - the reply retried once the spec has a later revision", 1, http.StatusConflict, "already_exists"},
		{"error - a stale proposal answering 0", 0, http.StatusUnprocessableEntity, "invalid_content"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := cv.worker.do("POST", cv.path(spec, "reply"), reply(tt.inReplyTo))
			if rec.Code != tt.want || errorCode(t, rec) != tt.code {
				t.Fatalf("reply = %d %s, want %d %q", rec.Code, rec.Body, tt.want, tt.code)
			}
			if stored := len(cv.list(cv.member, spec, 0).GetItems()); stored != 2 {
				t.Errorf("%d messages stored after a refusal, want 2", stored)
			}
		})
	}
}
