package storetest

import (
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

var removedAt = time.Unix(1_700_000_100, 123_456_789).UTC()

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
	{
		name:    "a removed paper is still found by its publication",
		promise: "FindPaper still returns a removed paper, with removal set.",
		remover: true,
		given:   []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists, adasPaperRemoved},
		call:    findStoredPaper,
		then:    []step{func(sc *scene) { assertRecord(sc, sc.got, removed(sc.storedPaper, sc.removal)) }},
	},
	{
		name:    "a removed paper's publication cannot be taken up again",
		promise: "CreatePaper still refuses the (topic, publication) pair of a removed paper.",
		remover: true,
		given:   []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists, adasPaperRemoved, adaDraftsPaper},
		call:    adaSubmitsPaper,
		want:    store.AlreadyExists,
		then:    []step{paperUnknown},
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
	removesContentOf("a paper", []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists},
		func(sc *scene) proto.Message { return sc.storedPaper },
		func(sc *scene) (proto.Message, error) {
			return sc.s.GetPaper(sc.ctx, sc.storedTopic.GetId(), sc.storedPaper.GetId())
		}),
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

func adasPaperRemoved(sc *scene) {
	sc.target = sc.storedPaper
	sc.must(removeTarget(sc), "remove Ada's paper's content")
}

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
