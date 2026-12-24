package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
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
)

// chatRig is runRig's topic of ada and bob with a finished run, served with
// run conversations: agent is the identity the service binds as RunWorker, and
// analyst the one it binds as Worker. Neither is the topic's member.
type chatRig struct {
	*runRig
	agent, analyst *client
	runID          string
}

// chattingWith is a chatRig over a service the tweak may change.
func chattingWith(t *testing.T, tweak func(*Config, *memstore.Store)) *chatRig {
	t.Helper()
	return chattingOver(t, false, tweak)
}

// chattingOver is chattingWith over a run that extracted both papers, when
// extractBoth.
func chattingOver(t *testing.T, extractBoth bool, tweak func(*Config, *memstore.Store)) *chatRig {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	m := memstore.New(nil)
	s := &crew{Store: m}
	works := []*v1.Publication{dpyd, ugt}
	cfg := Config{
		Store: s, Runs: m, Resolver: &fakeResolver{works: works}, InstitutionKey: key, InstitutionRPID: "example.test",
		Sessions: auth.NewMemorySessionsWith(auth.MemoryConfig{Now: func() time.Time { return testNow }}), Now: func() time.Time { return testNow },
	}
	r := &runRig{extractBoth: extractBoth}
	r.ada = signedUpWith(t, cfg)
	rig := &chatRig{runRig: r, agent: newClient(t, r.ada.mux), analyst: newClient(t, r.ada.mux)}
	r.bob, r.cat = newClient(t, r.ada.mux), newClient(t, r.ada.mux)
	signUpAs(t, r.bob, "Bob", "bob@example.com")
	signUpAs(t, r.cat, "Cat", "cat@example.com")
	signUpAs(t, rig.agent, "Run agent", "run-agent@example.com")
	signUpAs(t, rig.analyst, "Analysis agent", "analysis-agent@example.com")
	r.bobID = r.bob.self()
	s.members = []string{r.bobID}
	r.topicID = r.ada.topic()
	for i, w := range works {
		pub := r.ada.publication(doiID(doiOf(w)))
		r.papers[i] = r.ada.paper(r.topicID, pub.GetId()).GetId()
	}
	rig.runID = r.recorded(t, true).GetId()

	// The service binds its agents at construction, so a second one serves the
	// sessions the first issued.
	cfg.RunChats, cfg.RunWorker, cfg.Worker = m, rig.agent.self(), rig.analyst.self()
	if tweak != nil {
		tweak(&cfg, m)
	}
	mux := mount(newInMemory(cfg))
	for _, c := range []*client{r.ada, r.bob, r.cat, rig.agent, rig.analyst} {
		c.mux = mux
	}
	return rig
}

func chatting(t *testing.T) *chatRig { return chattingWith(t, nil) }

func (cr *chatRig) path(leaf string) string { return runPath(cr.topicID, cr.runID, "/"+leaf) }

// heldCell is a cell the run's one result holds.
var heldCell = &v1.AnalysisCell{RowId: "batch/1", Field: "label"}

func (cr *chatRig) send(c *client, text string, about *v1.AnalysisCell) *httptest.ResponseRecorder {
	c.t.Helper()
	return c.do("POST", cr.path("message"), &v1.RunChatMessageSendRequest{TopicId: cr.topicID, RunId: cr.runID, Text: text, About: about})
}

// reply posts req as c, in reply to the member's first message unless req
// names another.
func (cr *chatRig) reply(c *client, req *v1.RunChatMessageReplyRequest) *httptest.ResponseRecorder {
	c.t.Helper()
	req.TopicId, req.RunId = cr.topicID, cr.runID
	if req.InReplyTo == 0 {
		req.InReplyTo = 1
	}
	return c.do("POST", cr.path("reply"), req)
}

// list reads userID's conversation past after as c.
func (cr *chatRig) list(c *client, userID string, after uint32) *httptest.ResponseRecorder {
	c.t.Helper()
	return c.do("GET", cr.path("message")+"?userId="+userID+"&after="+strconv.Itoa(int(after)), nil)
}

func (cr *chatRig) seqs(c *client, userID string, after uint32) []uint32 {
	c.t.Helper()
	var list v1.RunChatMessageList
	decode(c.t, cr.list(c, userID, after), &list)
	var got []uint32
	for _, m := range list.GetItems() {
		got = append(got, m.GetSeq())
	}
	return got
}

// proposalFor is a proposal on base removing the run's first paper, for the
// member, as the agent drafts it.
func (cr *chatRig) proposalFor(userID string, base uint32) *v1.RunChatMessage_Proposal {
	return &v1.RunChatMessage_Proposal{BaseRevision: base, Removed: []*v1.ApprovedRun_Removal{
		removal(cr.papers[0], "A different population.", producedAct(userID)),
	}}
}

// TestRunChatJourney: bob's message, the agent's reply with a proposal, bob
// applying it, and each party's read of the conversation.
func TestRunChatJourney(t *testing.T) {
	cr := chatting(t)

	var sent v1.RunChatMessage
	decode(t, cr.send(cr.bob, "Why is this paper in?", heldCell), &sent)
	if sent.GetSeq() != 1 || sent.GetRole() != v1.AnalysisChatMessage_Member || sent.GetUserId() != cr.bobID ||
		sent.GetTopicId() != cr.topicID || sent.GetRunId() != cr.runID || sent.GetRecorded() == nil || !proto.Equal(sent.GetAbout(), heldCell) {
		t.Fatalf("sent = %v", &sent)
	}

	var replied v1.RunChatMessage
	decode(t, cr.reply(cr.agent, &v1.RunChatMessageReplyRequest{
		UserId: cr.bobID, Text: "Its population differs.", Cites: []*v1.AnalysisCell{heldCell}, Proposal: cr.proposalFor(cr.bobID, 0),
	}), &replied)
	if replied.GetSeq() != 2 || replied.GetRole() != v1.AnalysisChatMessage_Agent || replied.GetUserId() != cr.bobID || len(replied.GetCites()) != 1 || replied.GetProposal() == nil {
		t.Fatalf("replied = %v", &replied)
	}

	// Bob applies the proposal with its base as his expected revision.
	decode(t, cr.bob.do("POST", approvedPath(cr.runRig, cr.runID, ""), &v1.ApprovedRunUpdateRequest{
		TopicId: cr.topicID, RunId: cr.runID, ExpectedRevision: replied.GetProposal().GetBaseRevision(),
		Removed: []*v1.ApprovedRun_Removal{func() *v1.ApprovedRun_Removal {
			rm := proto.Clone(replied.GetProposal().GetRemoved()[0]).(*v1.ApprovedRun_Removal)
			rm.Acts = append(rm.Acts, confirmedAct(cr.bobID))
			return rm
		}()},
	}), &v1.ApprovedRun{})

	for _, tt := range []struct {
		name   string
		c      *client
		userID string
		after  uint32
		want   []uint32
	}{
		{"success - a member reads their own, naming none", cr.bob, "", 0, []uint32{1, 2}},
		{"success - a member reads their own, naming themselves", cr.bob, cr.bobID, 0, []uint32{1, 2}},
		{"success - past a seq", cr.bob, "", 1, []uint32{2}},
		{"success - past the last", cr.bob, "", 2, nil},
		{"success - the agent reads the member it names", cr.agent, cr.bobID, 0, []uint32{1, 2}},
		{"success - the agent past a seq", cr.agent, cr.bobID, 1, []uint32{2}},
		{"success - a member with no conversation", cr.ada, "", 0, nil},
		{"success - the agent reads a member with none", cr.agent, cr.ada.self(), 0, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := cr.seqs(tt.c, tt.userID, tt.after)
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

// Each member's seq counts their own conversation, and one member never reads
// the other's: not by naming them, nor in what the agent answers them.
func TestRunChatKeepsMembersApart(t *testing.T) {
	cr := chatting(t)
	decode(t, cr.send(cr.bob, "Bob's first", nil), &v1.RunChatMessage{})
	decode(t, cr.send(cr.bob, "Bob's second", nil), &v1.RunChatMessage{})
	var adas v1.RunChatMessage
	decode(t, cr.send(cr.ada, "Ada's first", nil), &adas)
	if adas.GetSeq() != 1 {
		t.Errorf("ada's first message has seq %d, want 1 beside bob's two", adas.GetSeq())
	}
	decode(t, cr.reply(cr.agent, &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "For bob."}), &v1.RunChatMessage{})

	if got := cr.seqs(cr.ada, "", 0); len(got) != 1 {
		t.Errorf("ada reads seqs %v, want her one message", got)
	}
	var own v1.RunChatMessageList
	decode(t, cr.list(cr.ada, "", 0), &own)
	if own.GetItems()[0].GetText() != "Ada's first" || own.GetItems()[0].GetUserId() != cr.ada.self() {
		t.Errorf("ada reads %v, want her own message alone", &own)
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"ada reading bob's": cr.list(cr.ada, cr.bobID, 0),
		"bob reading ada's": cr.list(cr.bob, cr.ada.self(), 0),
	} {
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "not_member" {
			t.Errorf("%s = %d %q, want 403 not_member", name, rec.Code, errorCode(t, rec))
		}
	}
	if got := cr.seqs(cr.agent, cr.bobID, 0); len(got) != 3 {
		t.Errorf("the agent reads bob's seqs %v, want his two messages and its reply", got)
	}
	if got := cr.seqs(cr.agent, cr.ada.self(), 0); len(got) != 1 {
		t.Errorf("the agent reads ada's seqs %v, want her one message", got)
	}
}

func TestSendRunChatMessage(t *testing.T) {
	for _, tt := range []struct {
		name  string
		by    func(cr *chatRig) *client
		text  string
		about *v1.AnalysisCell
		want  int
		code  string
	}{
		{name: "success - text alone", text: "Why?", want: http.StatusOK},
		{name: "success - about a cell the run holds", text: "Why?", about: heldCell, want: http.StatusOK},
		{name: "error - empty text", text: "", want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - blank text", text: " \n", want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - a cell the run does not hold", text: "Why?", about: &v1.AnalysisCell{RowId: "batch/9", Field: "label"}, want: http.StatusUnprocessableEntity, code: "invalid_content"},
		{name: "error - a field the row does not hold", text: "Why?", about: &v1.AnalysisCell{RowId: "batch/1", Field: "weight"}, want: http.StatusUnprocessableEntity, code: "invalid_content"},
		{name: "error - an empty cell", text: "Why?", about: &v1.AnalysisCell{}, want: http.StatusUnprocessableEntity, code: "invalid_content"},
		{name: "error - a non-member", by: func(cr *chatRig) *client { return cr.cat }, text: "Why?", want: http.StatusForbidden, code: "not_member"},
		{name: "error - the agent, who is no member", by: func(cr *chatRig) *client { return cr.agent }, text: "Why?", want: http.StatusForbidden, code: "not_member"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cr := chatting(t)
			by := cr.bob
			if tt.by != nil {
				by = tt.by(cr)
			}
			rec := cr.send(by, tt.text, tt.about)
			if rec.Code != tt.want || (tt.code != "" && errorCode(t, rec) != tt.code) {
				t.Fatalf("send = %d %s, want %d %q", rec.Code, rec.Body, tt.want, tt.code)
			}
			if stored := len(cr.seqs(cr.agent, cr.bobID, 0)); (tt.want == http.StatusOK) != (stored == 1) {
				t.Errorf("%d message(s) stored after a send answering %d", stored, rec.Code)
			}
		})
	}
}

func TestSendRunChatMessageToAnUnknownRun(t *testing.T) {
	cr := chatting(t)
	cr.runID = store.NewID(store.RunID)
	if rec := cr.send(cr.bob, "Why?", nil); rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Errorf("send to an unknown run = %d %q, want 404 not_found", rec.Code, errorCode(t, rec))
	}
	if rec := cr.send(cr.bob, "", nil); rec.Code != http.StatusBadRequest {
		t.Errorf("empty text to an unknown run = %d, want 400", rec.Code)
	}
}

// With no agent bound, a message stores nothing, answers 503, and a member
// still reads what they hold.
func TestSendRunChatMessageWithoutAnAgent(t *testing.T) {
	cr := chattingWith(t, func(cfg *Config, _ *memstore.Store) { cfg.RunWorker = "" })
	rec := cr.send(cr.bob, "Why?", nil)
	if rec.Code != http.StatusServiceUnavailable || errorCode(t, rec) != "unavailable" {
		t.Fatalf("send with no agent = %d %q, want 503 unavailable", rec.Code, errorCode(t, rec))
	}
	if got := cr.seqs(cr.bob, "", 0); len(got) != 0 {
		t.Errorf("seqs = %v after a refused send, want none", got)
	}
}

// A message is counted against its member's budget only once it passes every
// other check, and each member has a budget of their own.
func TestSendRunChatMessageIsRateLimited(t *testing.T) {
	cr := chattingWith(t, func(cfg *Config, _ *memstore.Store) { cfg.RateLimits.RunChatPerUser = Rate{Max: 2, Window: time.Hour} })
	for _, refused := range []func() *httptest.ResponseRecorder{
		func() *httptest.ResponseRecorder { return cr.send(cr.bob, "", nil) },
		func() *httptest.ResponseRecorder {
			return cr.send(cr.bob, "Why?", &v1.AnalysisCell{RowId: "batch/9", Field: "label"})
		},
		func() *httptest.ResponseRecorder { return cr.send(cr.cat, "Why?", nil) },
	} {
		for range 3 {
			if rec := refused(); rec.Code == http.StatusOK || rec.Code == http.StatusTooManyRequests {
				t.Fatalf("a refused send answered %d", rec.Code)
			}
		}
	}
	for i := range 2 {
		if rec := cr.send(cr.bob, "Why?", nil); rec.Code != http.StatusOK {
			t.Fatalf("send %d = %d %s, want 200: refused messages are not counted", i+1, rec.Code, rec.Body)
		}
	}
	rec := cr.send(cr.bob, "Why?", nil)
	if rec.Code != http.StatusTooManyRequests || errorCode(t, rec) != "rate_limited" || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("a third send = %d %q Retry-After %q, want 429 rate_limited with a retry", rec.Code, errorCode(t, rec), rec.Header().Get("Retry-After"))
	}
	if got := cr.seqs(cr.bob, "", 0); len(got) != 2 {
		t.Errorf("seqs = %v, want the two sent", got)
	}
	if rec := cr.send(cr.ada, "Why?", nil); rec.Code != http.StatusOK {
		t.Errorf("another member's send = %d, want 200: each member has a budget", rec.Code)
	}
}

func TestReplyRunChatMessage(t *testing.T) {
	cell := func(row, field string) *v1.AnalysisCell { return &v1.AnalysisCell{RowId: row, Field: field} }
	for _, tt := range []struct {
		name  string
		by    func(cr *chatRig) *client
		saved bool // ada has saved an approved version of the run
		req   func(cr *chatRig) *v1.RunChatMessageReplyRequest
		want  int
		code  string
	}{
		{name: "success - text alone", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Because."}
		}, want: http.StatusOK},
		{name: "success - cited cells", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Because.", Cites: []*v1.AnalysisCell{cell("batch/1", "label"), cell("batch/1", "material")}}
		}, want: http.StatusOK},
		{name: "success - a proposal on no approved version", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: cr.proposalFor(cr.bobID, 0)}
		}, want: http.StatusOK},
		{name: "success - a proposal on the latest approved version", saved: true, req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: cr.proposalFor(cr.bobID, 1)}
		}, want: http.StatusOK},
		{name: "success - a proposal removing none", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Keep them all.", Proposal: &v1.RunChatMessage_Proposal{}}
		}, want: http.StatusOK},

		{name: "error - a member", by: func(cr *chatRig) *client { return cr.bob }, req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Because."}
		}, want: http.StatusForbidden, code: "not_runner"},
		{name: "error - the analysis agent", by: func(cr *chatRig) *client { return cr.analyst }, req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Because."}
		}, want: http.StatusForbidden, code: "not_runner"},
		{name: "error - a non-member's empty reply", by: func(cr *chatRig) *client { return cr.cat }, req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID}
		}, want: http.StatusForbidden, code: "not_runner"},
		{name: "error - empty text", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: " "}
		}, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - no member named", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{Text: "Because."}
		}, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - a cell cited twice", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Because.", Cites: []*v1.AnalysisCell{heldCell, proto.Clone(heldCell).(*v1.AnalysisCell)}}
		}, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - a paper twice in a proposal", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			p := cr.proposalFor(cr.bobID, 0)
			p.Removed = append(p.Removed, proto.Clone(p.Removed[0]).(*v1.ApprovedRun_Removal))
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: p}
		}, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - a removal without a reason", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			p := cr.proposalFor(cr.bobID, 0)
			p.Removed[0].Why = ""
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: p}
		}, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - a removal with no act", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			p := cr.proposalFor(cr.bobID, 0)
			p.Removed[0].Acts = nil
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: p}
		}, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - a removal with two acts", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			p := cr.proposalFor(cr.bobID, 0)
			p.Removed[0].Acts = append(p.Removed[0].Acts, producedAct(cr.bobID))
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: p}
		}, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - a removal already Confirmed", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			p := cr.proposalFor(cr.bobID, 0)
			p.Removed[0].Acts = []*v1.Provenance{confirmedAct(cr.bobID)}
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: p}
		}, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - a removal Produced for another member", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: cr.proposalFor(cr.ada.self(), 0)}
		}, want: http.StatusBadRequest, code: "message_invalid"},
		{name: "error - a cell the run does not hold", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Because.", Cites: []*v1.AnalysisCell{cell("batch/9", "label")}}
		}, want: http.StatusUnprocessableEntity, code: "invalid_content"},
		{name: "error - a proposal's paper the run failed", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			p := cr.proposalFor(cr.bobID, 0)
			p.Removed[0].PaperId = cr.papers[1]
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: p}
		}, want: http.StatusUnprocessableEntity, code: "invalid_content"},
		{name: "error - a proposal's paper the run does not name", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			p := cr.proposalFor(cr.bobID, 0)
			p.Removed[0].PaperId = store.NewID(store.PaperID)
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: p}
		}, want: http.StatusUnprocessableEntity, code: "invalid_content"},
		{name: "error - a proposal on base 0 once a version is saved", saved: true, req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: cr.proposalFor(cr.bobID, 0)}
		}, want: http.StatusConflict, code: "stale_revision"},
		{name: "error - a proposal on a revision past the latest", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", Proposal: cr.proposalFor(cr.bobID, 1)}
		}, want: http.StatusConflict, code: "stale_revision"},
		{name: "error - a member who has sent no message", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: cr.ada.self(), Text: "Because."}
		}, want: http.StatusNotFound, code: "not_found"},
		{name: "error - a user no topic holds", req: func(cr *chatRig) *v1.RunChatMessageReplyRequest {
			return &v1.RunChatMessageReplyRequest{UserId: store.NewID(store.UserID), Text: "Because."}
		}, want: http.StatusNotFound, code: "not_found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cr := chatting(t)
			decode(t, cr.send(cr.bob, "Why?", nil), &v1.RunChatMessage{})
			if tt.saved {
				decode(t, cr.ada.do("POST", approvedPath(cr.runRig, cr.runID, ""), cr.approve(cr.ada, cr.runID, 0,
					removal(cr.papers[0], "A different population.", confirmedAct(cr.ada.self())))), &v1.ApprovedRun{})
			}
			by := cr.agent
			if tt.by != nil {
				by = tt.by(cr)
			}
			rec := cr.reply(by, tt.req(cr))
			if rec.Code != tt.want || (tt.code != "" && errorCode(t, rec) != tt.code) {
				t.Fatalf("reply = %d %s, want %d %q", rec.Code, rec.Body, tt.want, tt.code)
			}
			want := 1
			if tt.want == http.StatusOK {
				want = 2
			}
			if stored := len(cr.seqs(cr.bob, "", 0)); stored != want {
				t.Errorf("%d message(s) stored after a reply answering %d, want %d", stored, rec.Code, want)
			}
		})
	}
}

// With no agent bound, no caller replies.
func TestReplyRunChatMessageWithoutAnAgent(t *testing.T) {
	cr := chattingWith(t, func(cfg *Config, _ *memstore.Store) { cfg.RunWorker = "" })
	for _, c := range []*client{cr.agent, cr.analyst, cr.bob} {
		rec := cr.reply(c, &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Because."})
		if rec.Code != http.StatusForbidden || errorCode(t, rec) != "not_runner" {
			t.Errorf("a reply with no agent bound = %d %q, want 403 not_runner", rec.Code, errorCode(t, rec))
		}
	}
}

// An unknown run, or a topic the caller is no part of, answers before the
// reply's content is read against the run.
func TestReplyRunChatMessageToAnUnknownRun(t *testing.T) {
	cr := chatting(t)
	cr.runID = store.NewID(store.RunID)
	rec := cr.reply(cr.agent, &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Because."})
	if rec.Code != http.StatusNotFound || errorCode(t, rec) != "not_found" {
		t.Errorf("a reply on an unknown run = %d %q, want 404 not_found", rec.Code, errorCode(t, rec))
	}
}

func TestListRunChatMessagesRefuses(t *testing.T) {
	for _, tt := range []struct {
		name   string
		by     func(cr *chatRig) *client
		userID func(cr *chatRig) string
		want   int
		code   string
	}{
		{name: "error - a non-member", by: func(cr *chatRig) *client { return cr.cat }, want: http.StatusForbidden, code: "not_member"},
		{name: "error - a non-member naming a member", by: func(cr *chatRig) *client { return cr.cat }, userID: func(cr *chatRig) string { return cr.bobID }, want: http.StatusForbidden, code: "not_member"},
		{name: "error - a member naming another", by: func(cr *chatRig) *client { return cr.ada }, userID: func(cr *chatRig) string { return cr.bobID }, want: http.StatusForbidden, code: "not_member"},
		{name: "error - the analysis agent, who is no member", by: func(cr *chatRig) *client { return cr.analyst }, userID: func(cr *chatRig) string { return cr.bobID }, want: http.StatusForbidden, code: "not_member"},
		{name: "error - the agent naming no one", by: func(cr *chatRig) *client { return cr.agent }, want: http.StatusBadRequest, code: "message_invalid"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cr := chatting(t)
			decode(t, cr.send(cr.bob, "Why?", nil), &v1.RunChatMessage{})
			userID := ""
			if tt.userID != nil {
				userID = tt.userID(cr)
			}
			rec := cr.list(tt.by(cr), userID, 0)
			if rec.Code != tt.want || errorCode(t, rec) != tt.code {
				t.Errorf("list = %d %s, want %d %q", rec.Code, rec.Body, tt.want, tt.code)
			}
		})
	}
}

func TestListRunChatMessagesOfAnUnknownRun(t *testing.T) {
	cr := chatting(t)
	cr.runID = store.NewID(store.RunID)
	for name, c := range map[string]*client{"a member": cr.bob, "the agent": cr.agent} {
		if rec := cr.list(c, cr.bobID, 0); rec.Code != http.StatusNotFound {
			t.Errorf("%s listing an unknown run = %d, want 404", name, rec.Code)
		}
	}
}

// With no run conversations store, every route answers 501.
func TestRunChatRoutesWithoutAStore(t *testing.T) {
	cr := chattingWith(t, func(cfg *Config, _ *memstore.Store) { cfg.RunChats = nil })
	for _, tt := range []struct {
		name string
		rec  *httptest.ResponseRecorder
	}{
		{"send", cr.send(cr.bob, "Why?", nil)},
		{"reply", cr.reply(cr.agent, &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Because."})},
		{"list", cr.list(cr.bob, "", 0)},
	} {
		if tt.rec.Code != http.StatusNotImplemented {
			t.Errorf("%s with no store = %d, want 501: %s", tt.name, tt.rec.Code, tt.rec.Body)
		}
	}
}

// Each reply route admits one agent, so the two must differ.
func TestNew_TheAgentsDiffer(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("New accepted one identity as both agents")
		}
	}()
	newInMemory(Config{Store: memstore.New(nil), Worker: "user:agent", RunWorker: "user:agent"})
}

// A proposal is the whole list: it restates a removal the latest version
// holds as it stands, with its member's acts, beside one the agent produced for
// the member it answers; a restated removal with its acts changed is judged as
// a new one.
func TestReplyRunChatMessageRestatesHeldRemovals(t *testing.T) {
	cr := chattingOver(t, true, nil)
	// ask is bob's next message, which a reply answers.
	ask := func() uint32 {
		var sent v1.RunChatMessage
		decode(t, cr.send(cr.bob, "Why?", nil), &sent)
		return sent.GetSeq()
	}
	held := removal(cr.papers[0], "A different population.", confirmedAct(cr.ada.self()))
	decode(t, cr.ada.do("POST", approvedPath(cr.runRig, cr.runID, ""), cr.approve(cr.ada, cr.runID, 0, held)), &v1.ApprovedRun{})
	fresh := removal(cr.papers[1], "No tables.", producedAct(cr.bobID))

	for _, tt := range []struct {
		name    string
		removed []*v1.ApprovedRun_Removal
		want    int
	}{
		{"success - the held removal as it stands, and a new one", []*v1.ApprovedRun_Removal{proto.Clone(held).(*v1.ApprovedRun_Removal), fresh}, http.StatusOK},
		{"success - the held removal alone", []*v1.ApprovedRun_Removal{proto.Clone(held).(*v1.ApprovedRun_Removal)}, http.StatusOK},
		{"error - the held removal with another act", []*v1.ApprovedRun_Removal{removal(cr.papers[0], "A different population.", confirmedAct(cr.bobID)), fresh}, http.StatusBadRequest},
		{"error - the held removal reworded", []*v1.ApprovedRun_Removal{removal(cr.papers[0], "Another reason.", confirmedAct(cr.ada.self())), fresh}, http.StatusBadRequest},
		{"error - a new removal already Confirmed", []*v1.ApprovedRun_Removal{proto.Clone(held).(*v1.ApprovedRun_Removal), removal(cr.papers[1], "No tables.", confirmedAct(cr.bobID))}, http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := cr.reply(cr.agent, &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", InReplyTo: ask(), Proposal: &v1.RunChatMessage_Proposal{BaseRevision: 1, Removed: tt.removed}})
			if rec.Code != tt.want {
				t.Fatalf("reply = %d %s, want %d", rec.Code, rec.Body, tt.want)
			}
		})
	}

	// Judged against the latest: a proposal on a stale base answers 409 whatever
	// its removals hold, and a member who has sent nothing 404 ahead of it.
	if rec := cr.reply(cr.agent, &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Try this.", InReplyTo: ask(), Proposal: &v1.RunChatMessage_Proposal{
		BaseRevision: 0, Removed: []*v1.ApprovedRun_Removal{removal(cr.papers[1], "No tables.", confirmedAct(cr.bobID))},
	}}); rec.Code != http.StatusConflict {
		t.Errorf("a stale proposal = %d %s, want 409", rec.Code, rec.Body)
	}
	if rec := cr.reply(cr.agent, &v1.RunChatMessageReplyRequest{UserId: cr.ada.self(), Text: "Try this.", Proposal: &v1.RunChatMessage_Proposal{BaseRevision: 0}}); rec.Code != http.StatusNotFound {
		t.Errorf("a stale proposal to a member with no conversation = %d %s, want 404", rec.Code, rec.Body)
	}
}

// The run agent reads and replies on a run's conversation alone: the analysis
// reply route refuses it.
func TestRunAgentCannotReplyOnTheWorkbench(t *testing.T) {
	cr := chattingWith(t, func(cfg *Config, m *memstore.Store) { cfg.Analyses = m })
	specID := store.NewID(store.AnalysisSpecID)
	rec := cr.agent.do("POST", "/topic/"+cr.topicID+"/analysis-spec/"+specID+"/reply", &v1.AnalysisChatMessageReplyRequest{TopicId: cr.topicID, AnalysisSpecId: specID, Text: "Because."})
	if rec.Code != http.StatusForbidden || errorCode(t, rec) != "not_runner" {
		t.Errorf("the run agent's workbench reply = %d %s, want 403 not_runner", rec.Code, rec.Body)
	}
}

// An agent's reply names the member's message it answers, once: a second
// reply to it answers 409, and a seq that is no member message 422, 0 among
// them. A member's message names none.
func TestReplyRunChatMessageAnswersOneMessage(t *testing.T) {
	cr := chatting(t)
	var asked v1.RunChatMessage
	decode(t, cr.send(cr.bob, "Why?", nil), &asked)
	if asked.GetInReplyTo() != 0 {
		t.Errorf("a member's message names in_reply_to %d, want 0", asked.GetInReplyTo())
	}
	var replied v1.RunChatMessage
	decode(t, cr.reply(cr.agent, &v1.RunChatMessageReplyRequest{UserId: cr.bobID, Text: "Because.", InReplyTo: asked.GetSeq()}), &replied)
	var list v1.RunChatMessageList
	decode(t, cr.list(cr.bob, "", 0), &list)
	if replied.GetInReplyTo() != asked.GetSeq() || list.GetItems()[1].GetInReplyTo() != asked.GetSeq() {
		t.Fatalf("replied = %v, read back as %v, want each to answer seq %d", &replied, list.GetItems()[1], asked.GetSeq())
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
			rec := cr.agent.do("POST", cr.path("reply"), &v1.RunChatMessageReplyRequest{
				TopicId: cr.topicID, RunId: cr.runID, UserId: cr.bobID, Text: "Again.", InReplyTo: tt.inReplyTo,
			})
			if rec.Code != tt.want || errorCode(t, rec) != tt.code {
				t.Fatalf("reply = %d %s, want %d %q", rec.Code, rec.Body, tt.want, tt.code)
			}
			if stored := len(cr.seqs(cr.bob, "", 0)); stored != 2 {
				t.Errorf("%d messages stored after a refusal, want 2", stored)
			}
		})
	}
}
