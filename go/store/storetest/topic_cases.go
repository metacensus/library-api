package storetest

import (
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var createTopicCases = []storeCase{
	{
		name:    "caller is not the author",
		promise: "Unauthenticated if callerID is not the author",
		given:   []step{adaEnrolled, bobEnrolled, adaDraftsTopic},
		call:    bobSubmitsTopic,
		want:    store.Unauthenticated,
		then:    []step{topicUnknown},
	},
	{
		name:    "author's content removed",
		promise: "A key whose owner's content a Remover removed matches no callerID",
		remover: true,
		given:   []step{adaEnrolled, adaDraftsTopic, targets(func(sc *scene) proto.Message { return sc.ada.user }), removeFirst},
		call:    adaSubmitsTopic,
		want:    store.Unauthenticated,
		then:    []step{topicUnknown},
	},
	{
		name:    "author_id is not the caller",
		promise: "A store may refuse, with InvalidContent, a topic whose author_id is not callerID",
		author:  true,
		given:   []step{adaEnrolled, bobEnrolled, adaDraftsTopic, topicAuthoredByBob},
		call:    adaSubmitsTopic,
		want:    store.InvalidContent,
		then:    []step{topicUnknown},
	},
	// Omitted: a key_id that resolves to no enrolled key — store.go says
	// Unauthenticated, errors.go says SignatureInvalid.
	{
		name:    "content altered after signing",
		promise: "SignatureInvalid if the signature does not stand",
		hard:    true,
		given:   []step{adaEnrolled, adaDraftsTopic, topicAltered},
		call:    adaSubmitsTopic,
		want:    store.SignatureInvalid,
		then:    []step{topicUnknown},
	},
	{
		name:    "signature time altered after signing",
		promise: "SignatureInvalid if the signature does not stand",
		hard:    true,
		given:   []step{adaEnrolled, adaDraftsTopic, topicSignatureTimeAltered},
		call:    adaSubmitsTopic,
		want:    store.SignatureInvalid,
		then:    []step{topicUnknown},
	},
	{
		name:    "interpretation altered after signing",
		promise: "SignatureInvalid if the signature does not stand",
		hard:    true,
		given:   []step{adaEnrolled, adaDraftsTopic, topicInterpretationAltered},
		call:    adaSubmitsTopic,
		want:    store.SignatureInvalid,
		then:    []step{topicUnknown},
	},
	{
		name:    "asserted by a key other than the one key_id names",
		promise: "SignatureInvalid if the signature does not stand",
		hard:    true,
		given:   []step{adaEnrolled, bobDrafted, adaDraftsTopic, topicAssertedByBobsKey},
		call:    adaSubmitsTopic,
		want:    store.SignatureInvalid,
		then:    []step{topicUnknown},
	},

	{
		name:    "id is not a topic id",
		promise: "InvalidContent if the id is not a topic id",
		given:   []step{adaEnrolled, adaDraftsTopic, topicIDIsAPropID},
		call:    adaSubmitsTopic,
		want:    store.InvalidContent,
		then:    []step{topicUnknown},
	},

	{
		name:    "persists the topic",
		promise: "CreateTopic persists a new topic; the record is fully minted.",
		given:   []step{adaEnrolled, adaDraftsTopic},
		call:    adaSubmitsTopic,
		then:    []step{topicReadsBack},
	},
	{
		name:    "persists an institutional signature as given",
		promise: "The store persists the field as given",
		given:   []step{adaEnrolled, adaDraftsTopic, topicCountersigned},
		call:    adaSubmitsTopic,
		then:    []step{topicReadsBack},
	},

	{
		name:    "id collides",
		promise: "AlreadyExists on id collision",
		given:   []step{adaEnrolled, adasTopicExists, adaRedraftsTopicUnderSameID},
		call:    adaSubmitsTopic,
		want:    store.AlreadyExists,
		then:    []step{storedTopicUnchanged},
	},
}

var getTopicCases = []storeCase{
	{
		name:    "returns the topic as written",
		promise: readsAsWritten,
		given:   []step{adaEnrolled, adasTopicExists},
		call:    getTopic,
		then:    []step{gotTopic},
	},
	{
		name:    "no such id",
		promise: "GetTopic returns one topic by id. NotFound if absent.",
		given:   []step{adaEnrolled, adaDraftsTopic},
		call:    getTopic,
		want:    store.NotFound,
	},
}

var listTopicsCases = []storeCase{
	{
		name:    "lists each topic once",
		promise: "ListTopics returns every topic, as ListUsers does.",
		given:   []step{adaEnrolled, adasTopicExists, adasOtherTopicExists},
		call:    listTopics,
		then:    []step{listsTopicOnce, listsOtherTopicOnce},
	},
}

func adaDraftsTopic(sc *scene) { sc.topic = sc.topicBy(sc.ada, aTopic()) }

func topicAuthoredByBob(sc *scene) { sc.topic.AuthorId = sc.bob.user.GetId() }

func adasTopicExists(sc *scene) {
	adaDraftsTopic(sc)
	sc.must(adaSubmitsTopic(sc), "create Ada's topic")
	sc.storedTopic = sc.topic
}

func adasOtherTopicExists(sc *scene) {
	sc.otherTopic = sc.topicBy(sc.ada, aTopic())
	sc.must(sc.s.CreateTopic(sc.ctx, sc.ada.user.GetId(), sc.otherTopic), "create Ada's other topic")
}

func topicIDIsAPropID(sc *scene) { sc.topic.Id = store.NewID(store.PropID) }

func adaRedraftsTopicUnderSameID(sc *scene) {
	content := aTopic()
	content.Name = "Another topic, same id"
	sc.topic = sc.topicBy(sc.ada, content)
	sc.topic.Id = sc.storedTopic.GetId()
}

func topicCountersigned(sc *scene) {
	sc.topic.InstitutionalSignature = sc.countersign(sc.topic.GetUserSignature(), sc.topic.GetInterpretation())
}

func topicAltered(sc *scene) { sc.topic.Content.Name += " (altered)" }

func topicSignatureTimeAltered(sc *scene) {
	sc.topic.UserSignature.Time = timestamppb.New(sc.topic.GetUserSignature().GetTime().AsTime().Add(time.Nanosecond))
}

// topicInterpretationAltered presents the topic's signature as one over a prop.
func topicInterpretationAltered(sc *scene) {
	sc.topic.Interpretation.ContentType = "metacensus.v1.Prop"
}

// topicAssertedByBobsKey re-signs the topic with Bob's key while still naming
// Ada's key_id: the key_id resolves to Ada, the assertion is not hers.
func topicAssertedByBobsKey(sc *scene) {
	sc.topic.Interpretation, sc.topic.UserSignature = sc.sign(sc.bob.key, sc.ada.keyID, sc.topic.GetContent())
}

func adaSubmitsTopic(sc *scene) error {
	return sc.s.CreateTopic(sc.ctx, sc.ada.user.GetId(), sc.topic)
}

func bobSubmitsTopic(sc *scene) error {
	return sc.s.CreateTopic(sc.ctx, sc.bob.user.GetId(), sc.topic)
}

func getTopic(sc *scene) (err error) {
	sc.got, err = sc.s.GetTopic(sc.ctx, sc.topic.GetId())
	return err
}

func listTopics(sc *scene) error {
	list, err := sc.s.ListTopics(sc.ctx)
	sc.gotList = messages(list)
	return err
}

func gotTopic(sc *scene)            { assertRecord(sc, sc.got, sc.topic) }
func listsTopicOnce(sc *scene)      { assertOnceIn(sc, sc.gotList, sc.storedTopic) }
func listsOtherTopicOnce(sc *scene) { assertOnceIn(sc, sc.gotList, sc.otherTopic) }

func topicReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getTopic(sc), "read the topic back")
	gotTopic(sc)
}

func topicUnknown(sc *scene) {
	sc.t.Helper()
	_, err := sc.s.GetTopic(sc.ctx, sc.topic.GetId())
	if store.KindOf(err) != store.NotFound {
		sc.t.Fatalf("the refused topic is readable: got %v\n  promise: %s", err, atomicity)
	}
}

func storedTopicUnchanged(sc *scene) {
	sc.t.Helper()
	got, err := sc.s.GetTopic(sc.ctx, sc.storedTopic.GetId())
	sc.must(err, "read the stored topic back")
	if !proto.Equal(got, sc.storedTopic) {
		sc.t.Fatalf("a refused topic overwrote the stored one\n  got:  %v\n  want: %v\n  promise: %s", got, sc.storedTopic, atomicity)
	}
}

var listMemberTopicsCases = []storeCase{
	{
		name:    "lists the topics the user is a member of",
		promise: "ListMemberTopics returns every topic userID is a member of",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, adasOtherTopicExists, bobsTopicExists},
		call:    listAdasTopics,
		then:    []step{listsTopicOnce, listsOtherTopicOnce, listsNotBobsTopic},
	},
	{
		name:    "a user who belongs to no topic",
		promise: "none for a user who belongs to no topic",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists},
		call:    listBobsTopics,
		then:    []step{listsNoTopics},
	},
	{
		name:    "an empty userID",
		promise: "none for an empty userID",
		given:   []step{adaEnrolled, adasTopicExists},
		call:    listNoOnesTopics,
		then:    []step{listsNoTopics},
	},
}

func listNoOnesTopics(sc *scene) (err error) {
	list, err := sc.s.ListMemberTopics(sc.ctx, "")
	sc.gotList = messages(list)
	return err
}

func bobsTopicExists(sc *scene) {
	sc.secondTopic = sc.topicBy(sc.bob, aTopic())
	sc.must(sc.s.CreateTopic(sc.ctx, sc.bob.user.GetId(), sc.secondTopic), "create Bob's topic")
}

func listAdasTopics(sc *scene) error { return listMemberTopics(sc, sc.ada) }

func listBobsTopics(sc *scene) error { return listMemberTopics(sc, sc.bob) }

func listMemberTopics(sc *scene, member *participant) error {
	list, err := sc.s.ListMemberTopics(sc.ctx, member.user.GetId())
	sc.gotList = messages(list)
	return err
}

func listsNotBobsTopic(sc *scene) {
	sc.t.Helper()
	for _, m := range sc.gotList {
		if m.(*v1.TopicSigned).GetId() == sc.secondTopic.GetId() {
			sc.t.Fatalf("Ada's topics hold Bob's topic\n  promise: %s", sc.c.promise)
		}
	}
}

func listsNoTopics(sc *scene) {
	sc.t.Helper()
	if len(sc.gotList) != 0 {
		sc.t.Fatalf("want no topics, got %v\n  promise: %s", sc.gotList, sc.c.promise)
	}
}
