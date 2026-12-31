package storetest

import (
	"slices"
	"sync"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	sendAnalysisChatMessageRefusals  = "NotFound if the topic holds no such spec. SandboxRequired if it opens the session and that sandbox is Unspecified."
	replyAnalysisChatMessageRefusals = "NotFound if the topic holds no such spec. NotRunner if the spec has no session. Then InvalidContent if in_reply_to is the seq of no member message of the spec's, 0 among them, and AlreadyExists if that message already has the agent's reply, so a retried reply that landed reads AlreadyExists whatever became of its proposal's base and sandbox. Then, for a proposal, StaleRevision if its base_revision is not the spec's latest, and SandboxChanged if its sandbox is not the session's. These checks and the write are one step: of concurrent replies to one member message, one is stored and the rest are AlreadyExists."
	replyAnalysisChatMessageAnswers  = "InvalidContent if in_reply_to is the seq of no member message of the spec's, 0 among them, and AlreadyExists if that message already has the agent's reply"
)

var sendAnalysisChatMessageCases = []storeCase{
	{
		name:    "the first opens the session, at seq 1",
		promise: "SendAnalysisChatMessage persists a member's message as the spec's next, setting its seq, from 1. The first opens the spec's session in its latest revision's sandbox.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageDrafted},
		call:    sendMessage,
		then:    []step{messageSeq(1), messagesReadBack, sessionIs(v1.AnalysisSandbox_StatsPython)},
	},
	{
		name:    "the next, at the next seq",
		promise: "SendAnalysisChatMessage persists a member's message as the spec's next, setting its seq, from 1.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, messageDrafted},
		call:    sendMessage,
		then:    []step{messageSeq(2), messagesReadBack},
	},
	{
		name:    "the session opens in the latest revision's sandbox",
		promise: "The first opens the spec's session in its latest revision's sandbox.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsR), specUpdatedIn(v1.AnalysisSandbox_StatsPython), messageDrafted},
		call:    sendMessage,
		then:    []step{sessionIs(v1.AnalysisSandbox_StatsPython)},
	},
	{
		name:    "an unknown spec",
		promise: sendAnalysisChatMessageRefusals,
		given:   []step{specDrafted, messageDrafted},
		call:    sendMessage,
		want:    store.NotFound,
	},
	{
		name:    "another topic's spec",
		promise: sendAnalysisChatMessageRefusals,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageDrafted, func(sc *scene) { sc.an.message.TopicId = store.NewID(store.TopicID) }},
		call:    sendMessage,
		want:    store.NotFound,
	},
	{
		name:    "the session reads the message",
		promise: "In the same step it sets the session Reading since the message's recorded, unless the session is already Reading.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageDrafted},
		call:    sendMessage,
		then:    []step{stateIs(v1.AnalysisSession_Reading, sinceMessage)},
	},
	{
		name:    "a session already reading keeps its since",
		promise: "In the same step it sets the session Reading since the message's recorded, unless the session is already Reading.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, messageDrafted},
		call:    sendMessage,
		then:    []step{stateIs(v1.AnalysisSession_Reading, sinceSent(0))},
	},
	{
		name:    "a failed session reads the new message",
		promise: "In the same step it sets the session Reading since the message's recorded, unless the session is already Reading.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, sessionFailed, messageDrafted},
		call:    sendMessage,
		then:    []step{stateIs(v1.AnalysisSession_Reading, sinceMessage)},
	},
	{
		name:    "the latest revision names no sandbox",
		promise: sendAnalysisChatMessageRefusals,
		given:   []step{specHeld, messageDrafted},
		call:    sendMessage,
		want:    store.SandboxRequired,
		then:    []step{sessionIs(v1.AnalysisSandbox_Unspecified), noMessages},
	},
}

var replyAnalysisChatMessageCases = []storeCase{
	{
		name:    "the next message, at the next seq",
		promise: "ReplyAnalysisChatMessage persists the agent's reply as the spec's next message, setting its seq.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted},
		call:    replyMessage,
		then:    []step{messageSeq(2), messagesReadBack},
	},
	{
		name:    "a proposal of the latest revision in the session's sandbox",
		promise: "ReplyAnalysisChatMessage persists the agent's reply as the spec's next message, setting its seq.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted, proposed(1, v1.AnalysisSandbox_StatsPython)},
		call:    replyMessage,
		then:    []step{messageSeq(2), messagesReadBack},
	},
	{
		name:    "the last reply idles the session",
		promise: "In the same step, once every member message has its reply, it sets the session Idle since the reply's recorded",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted},
		call:    replyMessage,
		then:    []step{stateIs(v1.AnalysisSession_Idle, sinceMessage)},
	},
	{
		name:    "a reply with a message still unanswered",
		promise: "and otherwise leaves the session as it is.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, messageSent, replyDrafted},
		call:    replyMessage,
		then:    []step{stateIs(v1.AnalysisSession_Reading, sinceSent(0))},
	},
	{
		name:    "a reply with a message still unanswered leaves a failed session",
		promise: "and otherwise leaves the session as it is.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, messageSent, sessionFailed, replyDrafted},
		call:    replyMessage,
		then:    []step{stateIs(v1.AnalysisSession_Failed, sinceFailed)},
	},
	{
		name:    "the last reply idles a failed session",
		promise: "In the same step, once every member message has its reply, it sets the session Idle since the reply's recorded",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, sessionFailed, replyDrafted},
		call:    replyMessage,
		then:    []step{stateIs(v1.AnalysisSession_Idle, sinceMessage)},
	},
	{
		name:    "a refused reply leaves the session as it is",
		promise: replyAnalysisChatMessageAnswers,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted, inReplyTo(0)},
		call:    replyMessage,
		want:    store.InvalidContent,
		then:    []step{stateIs(v1.AnalysisSession_Reading, sinceSent(0))},
	},
	{
		name:    "an unknown spec",
		promise: replyAnalysisChatMessageRefusals,
		given:   []step{specDrafted, replyDrafted},
		call:    replyMessage,
		want:    store.NotFound,
	},
	{
		name:    "another topic's spec",
		promise: replyAnalysisChatMessageRefusals,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted, func(sc *scene) { sc.an.message.TopicId = store.NewID(store.TopicID) }},
		call:    replyMessage,
		want:    store.NotFound,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a spec with no session",
		promise: "NotRunner if the spec has no session.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), replyDrafted},
		call:    replyMessage,
		want:    store.NotRunner,
		then:    []step{noMessages},
	},
	{
		name:    "a spec with no session, a stale proposal",
		promise: replyAnalysisChatMessageRefusals,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), replyDrafted, proposed(2, v1.AnalysisSandbox_StatsPython)},
		call:    replyMessage,
		want:    store.NotRunner,
		then:    []step{noMessages},
	},
	{
		name:    "a reply to the earlier of two member messages",
		promise: "ReplyAnalysisChatMessage persists the agent's reply as the spec's next message, setting its seq. Its in_reply_to is stored as given.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, messageSent, replyDrafted, inReplyTo(1)},
		call:    replyMessage,
		then:    []step{messageSeq(3), messagesReadBack},
	},
	{
		name:    "a reply to a member message after an earlier one was answered",
		promise: "ReplyAnalysisChatMessage persists the agent's reply as the spec's next message, setting its seq. Its in_reply_to is stored as given.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, agentReplied, messageSent, replyDrafted},
		call:    replyMessage,
		then:    []step{messageSeq(4), messagesReadBack},
	},
	{
		name:    "a second reply to one member message",
		promise: replyAnalysisChatMessageAnswers,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, agentReplied, replyDrafted},
		call:    replyMessage,
		want:    store.AlreadyExists,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a reply to 0",
		promise: replyAnalysisChatMessageAnswers,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted, inReplyTo(0)},
		call:    replyMessage,
		want:    store.InvalidContent,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a reply to the agent's own message",
		promise: replyAnalysisChatMessageAnswers,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, agentReplied, replyDrafted, inReplyTo(2)},
		call:    replyMessage,
		want:    store.InvalidContent,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a reply to a seq past the last",
		promise: replyAnalysisChatMessageAnswers,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted, inReplyTo(2)},
		call:    replyMessage,
		want:    store.InvalidContent,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a second reply with a stale proposal",
		promise: replyAnalysisChatMessageRefusals,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, agentReplied, replyDrafted, proposed(2, v1.AnalysisSandbox_StatsPython)},
		call:    replyMessage,
		want:    store.AlreadyExists,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a stale proposal in reply to 0",
		promise: replyAnalysisChatMessageRefusals,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted, proposed(2, v1.AnalysisSandbox_StatsPython), inReplyTo(0)},
		call:    replyMessage,
		want:    store.InvalidContent,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a proposal on a revision before the latest",
		promise: "StaleRevision if its base_revision is not the spec's latest",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, specUpdated, replyDrafted, proposed(1, v1.AnalysisSandbox_StatsPython)},
		call:    replyMessage,
		want:    store.StaleRevision,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a proposal on a revision past the latest",
		promise: "StaleRevision if its base_revision is not the spec's latest",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted, proposed(2, v1.AnalysisSandbox_StatsPython)},
		call:    replyMessage,
		want:    store.StaleRevision,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a proposal in another sandbox",
		promise: "SandboxChanged if its sandbox is not the session's.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted, proposed(1, v1.AnalysisSandbox_StatsR)},
		call:    replyMessage,
		want:    store.SandboxChanged,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a proposal in no sandbox",
		promise: "SandboxChanged if its sandbox is not the session's.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted, proposed(1, v1.AnalysisSandbox_Unspecified)},
		call:    replyMessage,
		want:    store.SandboxChanged,
		then:    []step{onlyTheSentRemain},
	},
	{
		name:    "a stale proposal in another sandbox",
		promise: "StaleRevision if its base_revision is not the spec's latest, and SandboxChanged",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, replyDrafted, proposed(2, v1.AnalysisSandbox_StatsR)},
		call:    replyMessage,
		want:    store.StaleRevision,
		then:    []step{onlyTheSentRemain},
	},
}

var listAnalysisChatMessagesCases = []storeCase{
	{
		name:    "every message in seq order",
		promise: "ListAnalysisChatMessages returns the spec's messages whose seq is greater than after, in seq order.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, agentReplied, messageSent},
		call:    listMessages(0, 3),
	},
	{
		name:    "past a seq",
		promise: "ListAnalysisChatMessages returns the spec's messages whose seq is greater than after, in seq order.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, agentReplied, messageSent},
		call:    listMessages(1, 2),
	},
	{
		name:    "past the last seq",
		promise: "ListAnalysisChatMessages returns the spec's messages whose seq is greater than after, in seq order.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, agentReplied},
		call:    listMessages(2, 0),
	},
	{
		name:    "its own spec's alone",
		promise: "ListAnalysisChatMessages returns the spec's messages whose seq is greater than after, in seq order.",
		given: []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, func(sc *scene) {
			sent, held, topicID := sc.an.sent, sc.an.held, sc.an.topicID
			specHeldIn(v1.AnalysisSandbox_StatsR)(sc)
			messageDrafted(sc)
			sc.must(sendMessage(sc), "send to another spec")
			sc.an.sent, sc.an.held, sc.an.topicID = sent, held, topicID
		}},
		call: listMessages(0, 1),
	},
	{
		name:    "a spec with no session",
		promise: "ListAnalysisChatMessages returns the spec's messages whose seq is greater than after, in seq order.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython)},
		call:    listMessages(0, 0),
	},
	{
		name:    "an unknown spec",
		promise: "NotFound if the topic holds no such spec.",
		given:   []step{specDrafted},
		call: func(sc *scene) error {
			_, err := sc.as.ListAnalysisChatMessages(sc.ctx, sc.an.spec.GetTopicId(), sc.an.spec.GetId(), 0)
			return err
		},
		want: store.NotFound,
	},
	{
		name:    "another topic's spec",
		promise: "NotFound if the topic holds no such spec.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent},
		call: func(sc *scene) error {
			_, err := sc.as.ListAnalysisChatMessages(sc.ctx, store.NewID(store.TopicID), sc.an.held[0].GetId(), 0)
			return err
		},
		want: store.NotFound,
	},
}

var analysisSessionSandboxCases = []storeCase{
	{
		name:    "the sandbox the session opened in",
		promise: "AnalysisSessionSandbox returns the sandbox the spec's session opened in",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsR), messageSent},
		call:    readSession,
		then:    []step{gotSandbox(v1.AnalysisSandbox_StatsR)},
	},
	{
		name:    "a session opened from a later revision that names a sandbox",
		promise: "AnalysisSessionSandbox returns the sandbox the spec's session opened in",
		given:   []step{specHeldIn(v1.AnalysisSandbox_Unspecified), specUpdatedIn(v1.AnalysisSandbox_StatsR), messageSent},
		call:    readSession,
		then:    []step{gotSandbox(v1.AnalysisSandbox_StatsR)},
	},
	{
		name:    "a session opened from a later revision that names another kind",
		promise: "AnalysisSessionSandbox returns the sandbox the spec's session opened in",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), specUpdatedIn(v1.AnalysisSandbox_StatsR), messageSent},
		call:    readSession,
		then:    []step{gotSandbox(v1.AnalysisSandbox_StatsR)},
	},
	{
		name:    "no session",
		promise: "or Unspecified when it has none.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsR)},
		call:    readSession,
		then:    []step{gotSandbox(v1.AnalysisSandbox_Unspecified)},
	},
	{
		name:    "an unknown spec",
		promise: "NotFound if the topic holds no such spec.",
		given:   []step{specDrafted},
		call:    readSession,
		want:    store.NotFound,
	},
	{
		name:    "another topic's spec",
		promise: "NotFound if the topic holds no such spec.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsR), messageSent, func(sc *scene) { sc.an.topicID = store.NewID(store.TopicID) }},
		call:    readSession,
		want:    store.NotFound,
	},
}

var getAnalysisSessionCases = []storeCase{
	{
		name:    "a spec with no message",
		promise: "a spec with no message is Idle, with since unset.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython)},
		call:    readState,
		then:    []step{gotState(v1.AnalysisSession_Idle, nil)},
	},
	{
		name:    "a spec's session state and since",
		promise: "GetAnalysisSession returns the spec's session state and since",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent},
		call:    readState,
		then:    []step{gotState(v1.AnalysisSession_Reading, sinceSent(0))},
	},
	{
		name:    "an unknown spec",
		promise: "NotFound if the topic holds no such spec.",
		given:   []step{specDrafted},
		call:    readState,
		want:    store.NotFound,
	},
	{
		name:    "another topic's spec",
		promise: "NotFound if the topic holds no such spec.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, func(sc *scene) { sc.an.topicID = store.NewID(store.TopicID) }},
		call:    readState,
		want:    store.NotFound,
	},
}

const failAnalysisSessionStoresNothing = "unless every member message has its reply, when it stores nothing."

var failAnalysisSessionCases = []storeCase{
	{
		name:    "a message with no reply",
		promise: "it sets the session Failed since at",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent},
		call:    failSession,
		then:    []step{stateIs(v1.AnalysisSession_Failed, sinceFailed)},
	},
	{
		name:    "after the reply landed",
		promise: failAnalysisSessionStoresNothing,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, agentReplied},
		call:    failSession,
		then:    []step{stateIs(v1.AnalysisSession_Idle, sinceSent(1))},
	},
	{
		name:    "a spec with no message",
		promise: failAnalysisSessionStoresNothing,
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython)},
		call:    failSession,
		then:    []step{stateIs(v1.AnalysisSession_Idle, nil)},
	},
	{
		name:    "a second failure",
		promise: "An already Failed session keeps its since.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, sessionFailed},
		call: func(sc *scene) error {
			return sc.as.FailAnalysisSession(sc.ctx, sc.an.topicID, sc.an.held[0].GetId(), failedAt.Add(time.Minute))
		},
		then: []step{stateIs(v1.AnalysisSession_Failed, sinceFailed)},
	},
	{
		name:    "an unknown spec",
		promise: "NotFound if the topic holds no such spec.",
		given:   []step{specDrafted},
		call:    failSession,
		want:    store.NotFound,
	},
	{
		name:    "another topic's spec",
		promise: "NotFound if the topic holds no such spec.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, func(sc *scene) { sc.an.topicID = store.NewID(store.TopicID) }},
		call:    failSession,
		want:    store.NotFound,
		then:    []step{func(sc *scene) { sc.an.topicID = sc.an.held[0].GetTopicId() }, stateIs(v1.AnalysisSession_Reading, sinceSent(0))},
	},
}

// The session's refusals of a revision, held where the spec's own cases are.
var updateAnalysisSpecSessionCases = []storeCase{
	{
		name:    "a revision in the session's sandbox",
		promise: "UpdateAnalysisSpec persists record as the spec's next revision, keeping every earlier one.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, specEditedIn(v1.AnalysisSandbox_StatsPython)},
		call:    updateSpec,
		then:    []step{specReadsBack, heldSpecReadsBack},
	},
	{
		name:    "a revision in another sandbox before the session opens",
		promise: "UpdateAnalysisSpec persists record as the spec's next revision, keeping every earlier one.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), specEditedIn(v1.AnalysisSandbox_StatsR)},
		call:    updateSpec,
		then:    []step{specReadsBack},
	},
	{
		name:    "a revision in another sandbox once the session opened",
		promise: "SandboxChanged if the spec has a session and record's sandbox is not the session's",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, specEditedIn(v1.AnalysisSandbox_StatsR)},
		call:    updateSpec,
		want:    store.SandboxChanged,
		then:    []step{latestIsHeld},
	},
	{
		name:    "a revision in no sandbox once the session opened",
		promise: "SandboxChanged if the spec has a session and record's sandbox is not the session's",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, specEditedIn(v1.AnalysisSandbox_Unspecified)},
		call:    updateSpec,
		want:    store.SandboxChanged,
		then:    []step{latestIsHeld},
	},
	{
		name:    "a stale revision in another sandbox",
		promise: "a stale revision is refused first.",
		given:   []step{specHeldIn(v1.AnalysisSandbox_StatsPython), messageSent, specEditedIn(v1.AnalysisSandbox_StatsR), func(sc *scene) { sc.an.spec.Revision = 3 }},
		call:    updateSpec,
		want:    store.StaleRevision,
		then:    []step{latestIsHeld},
	},
}

// specHeldIn is specHeld, its first revision in sandbox.
func specHeldIn(sandbox v1.AnalysisSandbox_Kind) step {
	return func(sc *scene) {
		specDrafted(sc)
		sc.an.spec.Sandbox = sandbox
		sc.must(createSpec(sc), "create the spec")
		sc.an.held = []*v1.AnalysisSpec{proto.Clone(sc.an.spec).(*v1.AnalysisSpec)}
	}
}

// specUpdatedIn stores specEditedIn's revision.
func specUpdatedIn(sandbox v1.AnalysisSandbox_Kind) step {
	return func(sc *scene) {
		specEditedIn(sandbox)(sc)
		sc.must(updateSpec(sc), "update the spec")
		sc.an.held = append(sc.an.held, proto.Clone(sc.an.spec).(*v1.AnalysisSpec))
	}
}

// specEditedIn is specEdited, in sandbox.
func specEditedIn(sandbox v1.AnalysisSandbox_Kind) step {
	return func(sc *scene) {
		specEdited(sc)
		sc.an.spec.Sandbox = sandbox
	}
}

// messageDrafted is a member's message to the held spec.
func messageDrafted(sc *scene) {
	s := sc.an.spec
	if len(sc.an.held) > 0 {
		s = sc.an.held[0]
	}
	sc.an.message = &v1.AnalysisChatMessage{
		Recorded:       timestamppb.New(recordedAt.Add(time.Duration(len(sc.an.sent)) * time.Second)),
		TopicId:        s.GetTopicId(),
		AnalysisSpecId: s.GetId(),
		Role:           v1.AnalysisChatMessage_Member,
		UserId:         store.NewID(store.UserID),
		Text:           "Why a random-effects model?",
	}
}

// replyDrafted is the agent's reply to the held spec's latest member message,
// or to 0 when there is none.
func replyDrafted(sc *scene) {
	messageDrafted(sc)
	sc.an.message.Role = v1.AnalysisChatMessage_Agent
	sc.an.message.UserId = ""
	sc.an.message.Text = "The studies differ in design."
	for _, m := range sc.an.sent {
		if m.GetRole() == v1.AnalysisChatMessage_Member {
			sc.an.message.InReplyTo = m.GetSeq()
		}
	}
}

// inReplyTo points the reply drafted at seq.
func inReplyTo(seq uint32) step {
	return func(sc *scene) { sc.an.message.InReplyTo = seq }
}

// proposed adds a proposal on baseRevision in sandbox to the reply drafted.
func proposed(baseRevision uint32, sandbox v1.AnalysisSandbox_Kind) step {
	return func(sc *scene) {
		sc.an.message.Proposal = &v1.AnalysisChatMessage_Proposal{
			BaseRevision: baseRevision,
			Question:     "Does DPYD*2A raise the odds of any toxicity?",
			Sandbox:      sandbox,
		}
	}
}

// messageSent stores a member's message and holds it as sent.
func messageSent(sc *scene) {
	messageDrafted(sc)
	sc.must(sendMessage(sc), "send a message")
	sc.an.sent = append(sc.an.sent, proto.Clone(sc.an.message).(*v1.AnalysisChatMessage))
}

// agentReplied stores the agent's reply and holds it as sent.
func agentReplied(sc *scene) {
	replyDrafted(sc)
	sc.must(replyMessage(sc), "reply")
	sc.an.sent = append(sc.an.sent, proto.Clone(sc.an.message).(*v1.AnalysisChatMessage))
}

// sendMessage and replyMessage write a copy and read its seq back into the
// draft.
func sendMessage(sc *scene) error {
	m := proto.Clone(sc.an.message).(*v1.AnalysisChatMessage)
	err := sc.as.SendAnalysisChatMessage(sc.ctx, m)
	sc.an.message = m
	return err
}

func replyMessage(sc *scene) error {
	m := proto.Clone(sc.an.message).(*v1.AnalysisChatMessage)
	err := sc.as.ReplyAnalysisChatMessage(sc.ctx, m)
	sc.an.message = m
	return err
}

func messageSeq(seq uint32) step {
	return func(sc *scene) {
		sc.t.Helper()
		if got := sc.an.message.GetSeq(); got != seq {
			sc.t.Fatalf("the message's seq = %d, want %d\n  promise: %s", got, seq, sc.c.promise)
		}
	}
}

// listedMessages is the spec's messages past after.
func listedMessages(sc *scene, after uint32) []*v1.AnalysisChatMessage {
	sc.t.Helper()
	list, err := sc.as.ListAnalysisChatMessages(sc.ctx, sc.an.held[0].GetTopicId(), sc.an.held[0].GetId(), after)
	sc.must(err, "list the messages")
	return list
}

// messagesReadBack reads the spec's messages as the sent ones and the call's.
func messagesReadBack(sc *scene) {
	sc.t.Helper()
	want := append(messages(sc.an.sent), sc.an.message)
	assertInOrder(sc, messages(listedMessages(sc, 0)), want...)
}

// onlyTheSentRemain reads back the sent messages alone: a refusal stores
// nothing.
func onlyTheSentRemain(sc *scene) {
	sc.t.Helper()
	assertInOrder(sc, messages(listedMessages(sc, 0)), messages(sc.an.sent)...)
}

func noMessages(sc *scene) {
	sc.t.Helper()
	assertInOrder(sc, messages(listedMessages(sc, 0)))
}

// listMessages reads the messages past after and holds them to the last n of
// the sent, as the case sent them.
func listMessages(after uint32, n int) func(*scene) error {
	return func(sc *scene) error {
		list := listedMessages(sc, after)
		assertInOrder(sc, messages(list), messages(sc.an.sent[len(sc.an.sent)-n:])...)
		return nil
	}
}

func readSession(sc *scene) (err error) {
	id := sc.an.spec.GetId()
	if len(sc.an.held) > 0 {
		id = sc.an.held[0].GetId()
	}
	sc.an.sandbox, err = sc.as.AnalysisSessionSandbox(sc.ctx, sc.an.topicID, id)
	return err
}

func gotSandbox(want v1.AnalysisSandbox_Kind) step {
	return func(sc *scene) {
		sc.t.Helper()
		if sc.an.sandbox != want {
			sc.t.Fatalf("the session's sandbox = %v, want %v\n  promise: %s", sc.an.sandbox, want, sc.c.promise)
		}
	}
}

// sessionIs reads the spec's session sandbox back.
func sessionIs(want v1.AnalysisSandbox_Kind) step {
	return func(sc *scene) {
		sc.t.Helper()
		sc.an.topicID = sc.an.held[0].GetTopicId()
		sc.must(readSession(sc), "read the session's sandbox")
		gotSandbox(want)(sc)
	}
}

// failedAt is when sessionFailed and failSession report the session failed.
var failedAt = recordedAt.Add(time.Hour)

func failSession(sc *scene) error {
	return sc.as.FailAnalysisSession(sc.ctx, sc.an.topicID, specOf(sc).GetId(), failedAt)
}

// sessionFailed reports the held spec's session failed at failedAt.
func sessionFailed(sc *scene) {
	sc.an.topicID = sc.an.held[0].GetTopicId()
	sc.must(failSession(sc), "fail the session")
}

// specOf is the held spec, or the drafted one when none is held.
func specOf(sc *scene) *v1.AnalysisSpec {
	if len(sc.an.held) > 0 {
		return sc.an.held[0]
	}
	return sc.an.spec
}

func readState(sc *scene) (err error) {
	sc.an.session, err = sc.as.GetAnalysisSession(sc.ctx, sc.an.topicID, specOf(sc).GetId())
	return err
}

// since is the expected Since; nil for unset.
type since func(*scene) *timestamppb.Timestamp

func sinceMessage(sc *scene) *timestamppb.Timestamp { return sc.an.message.GetRecorded() }

func sinceFailed(*scene) *timestamppb.Timestamp { return timestamppb.New(failedAt) }

func sinceSent(i int) since {
	return func(sc *scene) *timestamppb.Timestamp { return sc.an.sent[i].GetRecorded() }
}

func gotState(state v1.AnalysisSession_State, at since) step {
	return func(sc *scene) {
		sc.t.Helper()
		want := &v1.AnalysisSession{TopicId: sc.an.topicID, AnalysisSpecId: specOf(sc).GetId(), State: state}
		if at != nil {
			want.Since = at(sc)
		}
		assertRecord(sc, sc.an.session, want)
	}
}

func stateIs(state v1.AnalysisSession_State, at since) step {
	return func(sc *scene) {
		sc.t.Helper()
		sc.an.topicID = sc.an.held[0].GetTopicId()
		sc.must(readState(sc), "read the session")
		gotState(state, at)(sc)
	}
}

// concurrentAnalysisReplies has the agent reply at once to one member message:
// exactly one reply is stored, and every other is AlreadyExists.
func concurrentAnalysisReplies(t *testing.T, h AnalysesHarness) {
	const repliers = 8
	const promise = "These checks and the write are one step: of concurrent replies to one member message, one is stored and the rest are AlreadyExists."
	sc := &scene{t: t, ctx: t.Context(), as: h.Open(t), c: &storeCase{promise: promise}}
	specHeldIn(v1.AnalysisSandbox_StatsPython)(sc)
	messageSent(sc)

	replies := make([]*v1.AnalysisChatMessage, repliers)
	errs := make([]error, repliers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range repliers {
		replyDrafted(sc)
		replies[i] = sc.an.message
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = sc.as.ReplyAnalysisChatMessage(sc.ctx, proto.Clone(replies[i]).(*v1.AnalysisChatMessage))
		}()
	}
	close(start)
	wg.Wait()

	stored := 0
	for i, err := range errs {
		switch {
		case err == nil:
			stored++
		case store.KindOf(err) != store.AlreadyExists:
			t.Fatalf("reply %d = %v, want success or AlreadyExists\n  promise: %s", i, err, promise)
		}
	}
	if stored != 1 {
		t.Fatalf("%d replies succeeded, want 1\n  promise: %s", stored, promise)
	}
	if list := listedMessages(sc, 0); len(list) != 2 {
		t.Fatalf("the spec holds %d messages, want the member's and one reply\n  promise: %s", len(list), promise)
	}
}

// concurrentAnalysisReplyAndSend has the agent reply to the one member message
// as a member sends another: in either order a member message is left
// unanswered, so the session ends Reading. Its rounds alternate which call's
// goroutine starts last, so that both orders run.
func concurrentAnalysisReplyAndSend(t *testing.T, h AnalysesHarness) {
	const rounds = 20
	const promise = "In the same step, once every member message has its reply, it sets the session Idle since the reply's recorded, and otherwise leaves the session as it is."
	as := h.Open(t)
	for round := range rounds {
		sc := &scene{t: t, ctx: t.Context(), as: as, c: &storeCase{promise: promise}}
		specHeldIn(v1.AnalysisSandbox_StatsPython)(sc)
		messageSent(sc)
		replyDrafted(sc)
		reply := sc.an.message
		messageDrafted(sc)
		send := sc.an.message

		var replyErr, sendErr error
		calls := []func(){
			func() {
				replyErr = sc.as.ReplyAnalysisChatMessage(sc.ctx, proto.Clone(reply).(*v1.AnalysisChatMessage))
			},
			func() {
				sendErr = sc.as.SendAnalysisChatMessage(sc.ctx, proto.Clone(send).(*v1.AnalysisChatMessage))
			},
		}
		if round%2 == 1 {
			slices.Reverse(calls)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for _, call := range calls {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				call()
			}()
		}
		close(start)
		wg.Wait()

		if replyErr != nil || sendErr != nil {
			t.Fatalf("round %d: reply = %v, send = %v, want both to succeed\n  promise: %s", round, replyErr, sendErr, promise)
		}
		list := listedMessages(sc, 0)
		if len(list) != 3 {
			t.Fatalf("round %d: the spec holds %d messages, want 3\n  promise: %s", round, len(list), promise)
		}
		for i, m := range list {
			if want := uint32(i) + 1; m.GetSeq() != want { //nolint:gosec // a round's messages are three
				t.Fatalf("round %d: message %d has seq %d, want %d\n  promise: %s", round, i, m.GetSeq(), want, promise)
			}
		}
		sc.an.topicID = sc.an.held[0].GetTopicId()
		sc.must(readState(sc), "read the session")
		if got := sc.an.session.GetState(); got != v1.AnalysisSession_Reading {
			t.Fatalf("round %d: the session is %v, want Reading\n  promise: %s", round, got, promise)
		}
	}
}
