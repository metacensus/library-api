package storetest

import (
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// chatScene is what a case drafts and stores as a run's conversations.
type chatScene struct {
	message *v1.RunChatMessage   // the message the call under test writes
	member  string               // the member whose conversation the case is in
	sent    []*v1.RunChatMessage // the member's stored messages, oldest first

	// The member a case turned from, and their messages, which another
	// member's conversation leaves as they were.
	asideMember string
	asideSent   []*v1.RunChatMessage
}

const (
	sendRunChatMessagePromise  = "SendRunChatMessage persists a member's message as the next of their conversation on the run, setting its seq."
	replyRunChatMessagePromise = "ReplyRunChatMessage persists the agent's reply as the next message of the conversation of record's user_id, setting its seq."
	replyRunChatMessageRefusal = "NotFound if the topic holds no such run, or that member has sent no message on it. Then, for a proposal, StaleRevision if its base_revision is not the run's latest approved revision, 0 when none is saved."
	listRunChatMessagesPromise = "ListRunChatMessages returns the messages of userID's conversation on the run whose seq is greater than after, in seq order; none for a member who has sent none."
)

var sendRunChatMessageCases = []storeCase{
	{
		name:    "the first, at seq 1",
		promise: sendRunChatMessagePromise,
		given:   []step{chatRunHeld, chatDrafted},
		call:    sendChat,
		then:    []step{chatSeq(1), chatReadsBack},
	},
	{
		name:    "the next, at the next seq",
		promise: sendRunChatMessagePromise,
		given:   []step{chatRunHeld, chatSent, chatDrafted},
		call:    sendChat,
		then:    []step{chatSeq(2), chatReadsBack},
	},
	{
		name:    "a second member's first, at seq 1",
		promise: sendRunChatMessagePromise,
		given:   []step{chatRunHeld, chatSent, chatSent, chatOtherMember, chatDrafted},
		call:    sendChat,
		then:    []step{chatSeq(1), chatReadsBack, asideUntouched},
	},
	{
		name:    "no such run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{chatRunHeld, chatDrafted, chatOfNoRun},
		call:    sendChat,
		want:    store.NotFound,
	},
	{
		name:    "another topic's run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{chatRunHeld, chatDrafted, func(sc *scene) { sc.rc.message.TopicId = store.NewID(store.TopicID) }},
		call:    sendChat,
		want:    store.NotFound,
	},
}

var replyRunChatMessageCases = []storeCase{
	{
		name:    "the next message, at the next seq",
		promise: replyRunChatMessagePromise,
		given:   []step{chatRunHeld, chatSent, chatReplyDrafted},
		call:    replyChat,
		then:    []step{chatSeq(2), chatReadsBack},
	},
	{
		name:    "the member's conversation alone",
		promise: replyRunChatMessagePromise,
		given:   []step{chatRunHeld, chatSent, chatOtherMember, chatSent, chatSent, chatFirstMember, chatReplyDrafted},
		call:    replyChat,
		then:    []step{chatSeq(2), chatReadsBack, asideUntouched},
	},
	{
		name:    "a proposal on no approved version, base 0",
		promise: replyRunChatMessagePromise,
		given:   []step{chatRunHeld, chatSent, chatReplyDrafted, chatProposed(0)},
		call:    replyChat,
		then:    []step{chatSeq(2), chatReadsBack},
	},
	{
		name:    "a proposal on the latest approved revision",
		promise: replyRunChatMessagePromise,
		given:   []step{chatRunHeld, runCompleted, chatSent, approvedSaved, chatReplyDrafted, chatProposed(1)},
		call:    replyChat,
		then:    []step{chatSeq(2), chatReadsBack},
	},
	{
		name:    "no such run",
		promise: replyRunChatMessageRefusal,
		given:   []step{chatRunHeld, chatSent, chatReplyDrafted, chatOfNoRun},
		call:    replyChat,
		want:    store.NotFound,
		then:    []step{onlyTheChatSentRemain},
	},
	{
		name:    "another topic's run",
		promise: replyRunChatMessageRefusal,
		given:   []step{chatRunHeld, chatSent, chatReplyDrafted, func(sc *scene) { sc.rc.message.TopicId = store.NewID(store.TopicID) }},
		call:    replyChat,
		want:    store.NotFound,
		then:    []step{onlyTheChatSentRemain},
	},
	{
		name:    "a member who has sent no message",
		promise: replyRunChatMessageRefusal,
		given:   []step{chatRunHeld, chatReplyDrafted},
		call:    replyChat,
		want:    store.NotFound,
		then:    []step{noChat},
	},
	{
		name:    "a member who has sent none, beside one who has",
		promise: replyRunChatMessageRefusal,
		given:   []step{chatRunHeld, chatSent, chatOtherMember, chatReplyDrafted},
		call:    replyChat,
		want:    store.NotFound,
		then:    []step{noChat, asideUntouched},
	},
	{
		name:    "a proposal on base 0 once a version is saved",
		promise: "StaleRevision if its base_revision is not the run's latest approved revision, 0 when none is saved.",
		given:   []step{chatRunHeld, runCompleted, chatSent, approvedSaved, chatReplyDrafted, chatProposed(0)},
		call:    replyChat,
		want:    store.StaleRevision,
		then:    []step{onlyTheChatSentRemain},
	},
	{
		name:    "a proposal on a revision before the latest",
		promise: "StaleRevision if its base_revision is not the run's latest approved revision, 0 when none is saved.",
		given:   []step{chatRunHeld, runCompleted, chatSent, approvedSaved, approvedSaved, chatReplyDrafted, chatProposed(1)},
		call:    replyChat,
		want:    store.StaleRevision,
		then:    []step{onlyTheChatSentRemain},
	},
	{
		name:    "a proposal on a revision past the latest",
		promise: "StaleRevision if its base_revision is not the run's latest approved revision, 0 when none is saved.",
		given:   []step{chatRunHeld, chatSent, chatReplyDrafted, chatProposed(1)},
		call:    replyChat,
		want:    store.StaleRevision,
		then:    []step{onlyTheChatSentRemain},
	},
	{
		name:    "a stale proposal to a member who has sent none",
		promise: "NotFound if the topic holds no such run, or that member has sent no message on it. Then, for a proposal, StaleRevision",
		given:   []step{chatRunHeld, chatReplyDrafted, chatProposed(3)},
		call:    replyChat,
		want:    store.NotFound,
		then:    []step{noChat},
	},
}

var listRunChatMessagesCases = []storeCase{
	{
		name:    "every message in seq order",
		promise: listRunChatMessagesPromise,
		given:   []step{chatRunHeld, chatSent, chatAgentReplied, chatSent},
		call:    listChat(0, 3),
	},
	{
		name:    "past a seq",
		promise: listRunChatMessagesPromise,
		given:   []step{chatRunHeld, chatSent, chatAgentReplied, chatSent},
		call:    listChat(1, 2),
	},
	{
		name:    "past the last seq",
		promise: listRunChatMessagesPromise,
		given:   []step{chatRunHeld, chatSent, chatAgentReplied},
		call:    listChat(2, 0),
	},
	{
		name:    "the member's own alone",
		promise: listRunChatMessagesPromise,
		given:   []step{chatRunHeld, chatSent, chatOtherMember, chatSent, chatSent, chatFirstMember},
		call:    listChat(0, 1),
	},
	{
		name:    "a member who has sent none",
		promise: "none for a member who has sent none.",
		given:   []step{chatRunHeld, chatSent, chatOtherMember},
		call:    listChat(0, 0),
	},
	{
		name:    "no such run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{chatRunHeld, chatSent, runNotHeld},
		call:    listChat(0, 0),
		want:    store.NotFound,
	},
	{
		name:    "another topic's run",
		promise: "NotFound if the topic holds no such run.",
		given: []step{chatRunHeld, chatSent, func(sc *scene) {
			sc.rn.heldRun = &v1.Run{Id: sc.rn.heldRun.GetId(), TopicId: store.NewID(store.TopicID)}
		}},
		call: listChat(0, 0),
		want: store.NotFound,
	},
}

// chatRunHeld holds a run, and a member to converse about it.
func chatRunHeld(sc *scene) {
	runHeld(sc)
	sc.rc.member = store.NewID(store.UserID)
}

// chatOtherMember turns the case to a second member's conversation, setting
// the first's aside; chatFirstMember turns it back.
func chatOtherMember(sc *scene) {
	sc.rc.asideMember, sc.rc.asideSent = sc.rc.member, sc.rc.sent
	sc.rc.member, sc.rc.sent = store.NewID(store.UserID), nil
}

func chatFirstMember(sc *scene) {
	sc.rc.member, sc.rc.asideMember = sc.rc.asideMember, sc.rc.member
	sc.rc.sent, sc.rc.asideSent = sc.rc.asideSent, sc.rc.sent
}

// runNotHeld is a run of the topic the store does not hold.
func runNotHeld(sc *scene) {
	sc.rn.heldRun = &v1.Run{Id: store.NewID(store.RunID), TopicId: sc.rn.heldRun.GetTopicId()}
}

// chatOfNoRun addresses the drafted message to a run the topic does not hold.
func chatOfNoRun(sc *scene) { sc.rc.message.RunId = store.NewID(store.RunID) }

// chatDrafted is a member's message about the held run.
func chatDrafted(sc *scene) {
	run := sc.rn.heldRun
	sc.rc.message = &v1.RunChatMessage{
		Recorded: timestamppb.New(recordedAt.Add(time.Duration(len(sc.rc.sent)) * time.Second)),
		TopicId:  run.GetTopicId(),
		RunId:    run.GetId(),
		UserId:   sc.rc.member,
		Role:     v1.AnalysisChatMessage_Member,
		Text:     "Why was this paper removed?",
		About:    &v1.AnalysisCell{RowId: "batch/1", Field: "label"},
	}
}

// chatReplyDrafted is the agent's reply to the member.
func chatReplyDrafted(sc *scene) {
	chatDrafted(sc)
	sc.rc.message.Role = v1.AnalysisChatMessage_Agent
	sc.rc.message.Text = "Its population differs."
	sc.rc.message.About = nil
	sc.rc.message.Cites = []*v1.AnalysisCell{{RowId: "batch/1", Field: "label"}}
}

// chatProposed adds a proposal on baseRevision to the reply drafted.
func chatProposed(baseRevision uint32) step {
	return func(sc *scene) {
		sc.rc.message.Proposal = &v1.RunChatMessage_Proposal{
			BaseRevision: baseRevision,
			Removed: []*v1.ApprovedRun_Removal{{
				PaperId: sc.rn.heldRun.GetPapers()[0].GetPaperId(),
				Why:     "A different population.",
				Acts:    []*v1.Provenance{{Producer: &v1.Producer{UserId: sc.rc.message.GetUserId()}, Act: v1.Provenance_Produced, Time: timestamppb.New(recordedAt)}},
			}},
		}
	}
}

// chatSent stores a member's message and holds it as sent.
func chatSent(sc *scene) {
	chatDrafted(sc)
	sc.must(sendChat(sc), "send a message")
	sc.rc.sent = append(sc.rc.sent, proto.Clone(sc.rc.message).(*v1.RunChatMessage))
}

// chatAgentReplied stores the agent's reply and holds it as sent.
func chatAgentReplied(sc *scene) {
	chatReplyDrafted(sc)
	sc.must(replyChat(sc), "reply")
	sc.rc.sent = append(sc.rc.sent, proto.Clone(sc.rc.message).(*v1.RunChatMessage))
}

// sendChat and replyChat write a copy and read its seq back into the draft.
func sendChat(sc *scene) error {
	m := proto.Clone(sc.rc.message).(*v1.RunChatMessage)
	err := sc.chats.SendRunChatMessage(sc.ctx, m)
	sc.rc.message = m
	return err
}

func replyChat(sc *scene) error {
	m := proto.Clone(sc.rc.message).(*v1.RunChatMessage)
	err := sc.chats.ReplyRunChatMessage(sc.ctx, m)
	sc.rc.message = m
	return err
}

func chatSeq(seq uint32) step {
	return func(sc *scene) {
		sc.t.Helper()
		if got := sc.rc.message.GetSeq(); got != seq {
			sc.t.Fatalf("the message's seq = %d, want %d\n  promise: %s", got, seq, sc.c.promise)
		}
	}
}

// listedChat is the member's messages past after.
func listedChat(sc *scene, userID string, after uint32) []*v1.RunChatMessage {
	sc.t.Helper()
	run := sc.rn.heldRun
	list, err := sc.chats.ListRunChatMessages(sc.ctx, run.GetTopicId(), run.GetId(), userID, after)
	sc.must(err, "list the messages")
	return list
}

// chatReadsBack reads the member's messages as the sent ones and the call's.
func chatReadsBack(sc *scene) {
	sc.t.Helper()
	want := append(messages(sc.rc.sent), sc.rc.message)
	assertInOrder(sc, messages(listedChat(sc, sc.rc.member, 0)), want...)
}

// onlyTheChatSentRemain reads back the sent messages alone: a refusal stores
// nothing.
func onlyTheChatSentRemain(sc *scene) {
	sc.t.Helper()
	assertInOrder(sc, messages(listedChat(sc, sc.rc.member, 0)), messages(sc.rc.sent)...)
}

func noChat(sc *scene) {
	sc.t.Helper()
	assertInOrder(sc, messages(listedChat(sc, sc.rc.member, 0)))
}

// asideUntouched reads back the set-aside member's messages as they were
// sent: another member's conversation leaves them alone.
func asideUntouched(sc *scene) {
	sc.t.Helper()
	assertInOrder(sc, messages(listedChat(sc, sc.rc.asideMember, 0)), messages(sc.rc.asideSent)...)
}

// listChat reads the member's messages past after and holds them to the last n
// of the sent, as the case sent them.
func listChat(after uint32, n int) func(*scene) error {
	return func(sc *scene) error {
		run := sc.rn.heldRun
		list, err := sc.chats.ListRunChatMessages(sc.ctx, run.GetTopicId(), run.GetId(), sc.rc.member, after)
		if err != nil {
			return err
		}
		assertInOrder(sc, messages(list), messages(sc.rc.sent[len(sc.rc.sent)-n:])...)
		return nil
	}
}
