package storetest

import (
	"slices"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var removedAt = time.Unix(1_700_000_100, 123_456_789).UTC()

const removedOnce = "Removing a record already removed succeeds and changes nothing: its first removal is kept."

const removedReadsBack = "a later read returns it with removal set and no content, its signatures as written."

// Each case runs only against a store.Remover.
var removeContentCases = []storeCase{
	{
		name:    "a publication, which is unsigned",
		promise: "InvalidContent if the record's form is not Anchored.",
		remover: true,
		given:   []step{adaEnrolled, publicationExists, targets(func(sc *scene) proto.Message { return sc.storedPublication })},
		call:    removeTarget,
		want:    store.InvalidContent,
		then:    []step{storedPublicationUnchanged},
	},
	{
		name:    "a topic never stored",
		promise: "NotFound if the store does not hold the record as given.",
		remover: true,
		given:   []step{adaEnrolled, adaDraftsTopic, targets(func(sc *scene) proto.Message { return sc.topic })},
		call:    removeTarget,
		want:    store.NotFound,
		then:    []step{topicUnknown},
	},
	{
		name:    "a topic other than as stored",
		promise: "NotFound if the store does not hold the record as given.",
		remover: true,
		given: []step{adaEnrolled, adasTopicExists, targets(func(sc *scene) proto.Message {
			altered := proto.Clone(sc.storedTopic).(*v1.TopicSigned)
			altered.Content.Name += " (altered)"
			return altered
		})},
		call: removeTarget,
		want: store.NotFound,
		then: []step{storedTopicUnchanged},
	},
	removesContentOf("a user", []step{adaEnrolled},
		func(sc *scene) proto.Message { return sc.ada.user },
		func(sc *scene) (proto.Message, error) { return sc.s.GetUser(sc.ctx, sc.ada.user.GetId()) }),
	removesContentOf("a topic", []step{adaEnrolled, adasTopicExists},
		func(sc *scene) proto.Message { return sc.storedTopic },
		func(sc *scene) (proto.Message, error) { return sc.s.GetTopic(sc.ctx, sc.storedTopic.GetId()) }),
	removesContentOf("a prop", []step{adaEnrolled, adasTopicAndPropExist},
		func(sc *scene) proto.Message { return sc.storedProp },
		func(sc *scene) (proto.Message, error) {
			return sc.s.GetProp(sc.ctx, sc.storedTopic.GetId(), sc.storedProp.GetId())
		}),
	removesContentOf("a vote", []step{adaEnrolled, adasTopicAndPropExist, adaVoted},
		func(sc *scene) proto.Message { return sc.standingVote },
		func(sc *scene) (proto.Message, error) {
			votes, err := sc.s.ListVotes(sc.ctx, sc.storedTopic.GetId(), sc.storedProp.GetId())
			if err != nil || len(votes) != 1 {
				return nil, err
			}
			return votes[0], nil
		}),
	removesContentOf("a protocol registration", []step{adaEnrolled, adasTopicExists, adasRegistrationExists},
		func(sc *scene) proto.Message { return sc.storedRegistration },
		readStoredRegistration),
	removesContentOf("a key revocation", []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked},
		func(sc *scene) proto.Message { return sc.storedRevocation },
		readStoredRevocation),
	{
		name:    "a key revocation's content removed leaves its keys revoked",
		promise: "A content removal of the revocation leaves its keys revoked",
		remover: true,
		given:   []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked, targets(func(sc *scene) proto.Message { return sc.storedRevocation })},
		call:    removeTarget,
		then:    []step{deviceSignsNothing, deviceLogsInToNothing, deviceVouchesForNoKey},
	},
}

// removesContentOf is the success case for one anchored record: target names
// it as stored, and read reads it back.
func removesContentOf(name string, given []step, target func(*scene) proto.Message, read func(*scene) (proto.Message, error)) storeCase {
	return storeCase{
		name:    "removes the content of " + name,
		promise: removedReadsBack,
		remover: true,
		given:   append(given, targets(target)),
		call:    removeTarget,
		then: []step{func(sc *scene) {
			sc.t.Helper()
			got, err := read(sc)
			sc.must(err, "read the record back")
			assertRecord(sc, got, removed(sc.target, sc.removal))
		}},
	}
}

// Each case runs only against a store.Remover.
var removeAgainCases = slices.Concat(
	removesAgain("a user", []step{adaEnrolled},
		func(sc *scene) proto.Message { return sc.ada.user },
		func(sc *scene) (proto.Message, error) { return sc.s.GetUser(sc.ctx, sc.ada.user.GetId()) }),
	removesAgain("a topic", []step{adaEnrolled, adasTopicExists},
		func(sc *scene) proto.Message { return sc.storedTopic },
		func(sc *scene) (proto.Message, error) { return sc.s.GetTopic(sc.ctx, sc.storedTopic.GetId()) }),
	removesAgain("a prop", []step{adaEnrolled, adasTopicAndPropExist},
		func(sc *scene) proto.Message { return sc.storedProp },
		func(sc *scene) (proto.Message, error) {
			return sc.s.GetProp(sc.ctx, sc.storedTopic.GetId(), sc.storedProp.GetId())
		}),
	removesAgain("a vote", []step{adaEnrolled, adasTopicAndPropExist, adaVoted},
		func(sc *scene) proto.Message { return sc.standingVote },
		func(sc *scene) (proto.Message, error) {
			votes, err := sc.s.ListVotes(sc.ctx, sc.storedTopic.GetId(), sc.storedProp.GetId())
			if err != nil || len(votes) != 1 {
				return nil, err
			}
			return votes[0], nil
		}),
	removesAgain("a protocol registration", []step{adaEnrolled, adasTopicExists, adasRegistrationExists},
		func(sc *scene) proto.Message { return sc.storedRegistration },
		readStoredRegistration),
	removesAgain("a key revocation", []step{adaEnrolled, adaHoldsTwoDevices, deviceRevoked},
		func(sc *scene) proto.Message { return sc.storedRevocation },
		readStoredRevocation),
)

// removesAgain expands to two success cases for one anchored record already
// removed: the second call passes the record as originally written, or as read
// after removal. Either leaves the first removal in place.
func removesAgain(name string, given []step, target func(*scene) proto.Message, read func(*scene) (proto.Message, error)) []storeCase {
	again := func(shape string, pass step) storeCase {
		return storeCase{
			name:    "removes " + name + " again, as " + shape + ", keeping its first removal",
			promise: removedOnce,
			remover: true,
			given:   append(slices.Clone(given), targets(target), removeFirst, pass),
			call: func(sc *scene) error {
				second := &v1.Removal{UserId: sc.ada.user.GetId(), Recorded: timestamppb.New(removedAt.Add(time.Hour))}
				return sc.s.(store.Remover).RemoveContent(sc.ctx, sc.target, second)
			},
			then: []step{func(sc *scene) {
				sc.t.Helper()
				got, err := read(sc)
				sc.must(err, "read the record back")
				assertRecord(sc, got, removed(sc.target, sc.removal))
			}},
		}
	}
	return []storeCase{
		again("originally written", func(*scene) {}),
		again("read after removal", func(sc *scene) {
			got, err := read(sc)
			sc.must(err, "read the removed record")
			sc.target = got
		}),
	}
}

// readStoredRegistration reads back the one registration under the stored
// registration's topic and protocol, whose content a removal has cleared.
func readStoredRegistration(sc *scene) (proto.Message, error) {
	c := sc.storedRegistration.GetContent()
	list, err := sc.s.ListProtocolRegistrations(sc.ctx, c.GetTopicId(), c.GetProtocolId())
	if err != nil || len(list) != 1 {
		return nil, err
	}
	return list[0], nil
}

func removeFirst(sc *scene) { sc.must(removeTarget(sc), "remove the record's content") }

func targets(target func(*scene) proto.Message) step {
	return func(sc *scene) { sc.target = target(sc) }
}

func removeTarget(sc *scene) error {
	sc.removal = &v1.Removal{UserId: sc.ada.user.GetId(), Recorded: timestamppb.New(removedAt)}
	return sc.s.(store.Remover).RemoveContent(sc.ctx, sc.target, sc.removal)
}

// removed is record as RemoveContent leaves it.
func removed(record proto.Message, removal *v1.Removal) proto.Message {
	out := proto.Clone(record)
	m := out.ProtoReflect()
	fields := m.Descriptor().Fields()
	m.Clear(fields.ByName("content"))
	m.Set(fields.ByName("removal"), protoreflect.ValueOfMessage(proto.Clone(removal).ProtoReflect()))
	return out
}
