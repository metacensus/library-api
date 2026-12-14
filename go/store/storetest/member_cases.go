package storetest

import (
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
)

var listMembersCases = []storeCase{
	{
		name:    "the author is the only member",
		promise: "the topic's author is its first member, joined when the topic was recorded",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists, bobsTopicExists},
		call:    listMembers,
		then:    []step{membersAreAdaAlone},
	},
	{
		name:    "no such topic",
		promise: "NotFound if the topic does not exist.",
		given:   []step{adaEnrolled, adaDraftsTopic},
		call:    listMembers,
		want:    store.NotFound,
	},
}

var getMemberCases = []storeCase{
	{
		name:    "the author",
		promise: "GetMember returns one member of a topic, derived as ListMembers derives it.",
		given:   []step{adaEnrolled, adasTopicExists},
		call:    getAdaMember,
		then:    []step{memberIsAda},
	},
	{
		name:    "a user who is not a member",
		promise: "userID is not its member",
		given:   []step{adaEnrolled, bobEnrolled, adasTopicExists},
		call:    getBobMember,
		want:    store.NotFound,
	},
	{
		name:    "no such topic",
		promise: "NotFound if the topic does not exist",
		given:   []step{adaEnrolled, adaDraftsTopic},
		call:    getAdaMember,
		want:    store.NotFound,
	},
}

func (sc *scene) adaAsMember() *v1.Member {
	return &v1.Member{Id: sc.ada.user.GetId(), Joined: sc.storedTopic.GetRecorded()}
}

func listMembers(sc *scene) error {
	list, err := sc.s.ListMembers(sc.ctx, sc.topic.GetId())
	sc.gotList = messages(list)
	return err
}

func getAdaMember(sc *scene) (err error) {
	sc.got, err = sc.s.GetMember(sc.ctx, sc.topic.GetId(), sc.ada.user.GetId())
	return err
}

func getBobMember(sc *scene) (err error) {
	sc.got, err = sc.s.GetMember(sc.ctx, sc.topic.GetId(), sc.bob.user.GetId())
	return err
}

func membersAreAdaAlone(sc *scene) { assertExactly(sc, sc.gotList, sc.adaAsMember()) }

func memberIsAda(sc *scene) { assertRecord(sc, sc.got, sc.adaAsMember()) }
