package storetest

import "google.golang.org/protobuf/proto"

const failsRatherThanReturn = "failing rather than return content that no longer yields it."

// Each case runs only against a store whose Harness sets Tamper: it alters an
// anchored record's stored content, and the read of it must fail.
var (
	failsOnTamperedUser = failsOnTampered("a user", []step{adaEnrolled},
		func(sc *scene) proto.Message { return sc.ada.user },
		func(sc *scene) error { _, err := sc.s.GetUser(sc.ctx, sc.ada.user.GetId()); return err })
	failsOnTamperedTopic = failsOnTampered("a topic", []step{adaEnrolled, adasTopicExists},
		func(sc *scene) proto.Message { return sc.storedTopic },
		func(sc *scene) error { _, err := sc.s.GetTopic(sc.ctx, sc.storedTopic.GetId()); return err })
	failsOnTamperedProp = failsOnTampered("a prop", []step{adaEnrolled, adasTopicAndPropExist},
		func(sc *scene) proto.Message { return sc.storedProp },
		func(sc *scene) error {
			_, err := sc.s.GetProp(sc.ctx, sc.storedTopic.GetId(), sc.storedProp.GetId())
			return err
		})
	failsOnTamperedVote = failsOnTampered("a vote", []step{adaEnrolled, adasTopicAndPropExist, adaVoted},
		func(sc *scene) proto.Message { return sc.standingVote },
		func(sc *scene) error {
			_, err := sc.s.ListVotes(sc.ctx, sc.storedTopic.GetId(), sc.storedProp.GetId())
			return err
		})
	failsOnTamperedPaper = failsOnTampered("a paper", []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists},
		func(sc *scene) proto.Message { return sc.storedPaper },
		func(sc *scene) error {
			_, err := sc.s.GetPaper(sc.ctx, sc.storedTopic.GetId(), sc.storedPaper.GetId())
			return err
		})
)

// failsOnTampered is the case for one anchored record: target names it as
// stored, and read reads it back.
func failsOnTampered(name string, given []step, target func(*scene) proto.Message, read func(*scene) error) storeCase {
	return storeCase{
		name:    "a read of " + name + " whose stored content was altered",
		promise: failsRatherThanReturn,
		tamper:  true,
		given:   given,
		call: func(sc *scene) error {
			sc.t.Cleanup(sc.tamper(sc.t, sc.s, target(sc)))
			return nil
		},
		then: []step{func(sc *scene) {
			sc.t.Helper()
			if err := read(sc); err == nil {
				sc.t.Fatalf("a read returned content that no longer yields its digest\n  promise: %s", sc.c.promise)
			}
		}},
	}
}
