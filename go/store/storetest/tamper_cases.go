package storetest

import (
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

// Each case runs only against a store whose Harness sets Tamper, or Alter: it
// clears, or changes, an anchored record's stored content, and the read of it
// must fail; after Alter, with no Kind.
var (
	failsOnTamperedUser = failsOnTampered("a user", []step{adaEnrolled},
		func(sc *scene) proto.Message { return sc.ada.user },
		func(sc *scene) error { _, err := sc.s.GetUser(sc.ctx, sc.ada.user.GetId()); return err })
	failsOnTamperedKey = failsOnTampered("a key", []step{adaEnrolled, deviceKeyEnrolled},
		func(sc *scene) proto.Message { return sc.storedKey },
		func(sc *scene) error { _, err := sc.s.ListKeys(sc.ctx, sc.ada.user.GetId()); return err })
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
	failsOnTamperedTopicVote = failsOnTampered("a vote read by topic", []step{adaEnrolled, adasTopicAndPropExist, adaVoted},
		func(sc *scene) proto.Message { return sc.standingVote },
		func(sc *scene) error { _, err := sc.s.ListTopicVotes(sc.ctx, sc.storedTopic.GetId(), ""); return err })
	failsOnTamperedMemberTopic = failsOnTampered("a topic read by member", []step{adaEnrolled, adasTopicExists},
		func(sc *scene) proto.Message { return sc.storedTopic },
		func(sc *scene) error { _, err := sc.s.ListMemberTopics(sc.ctx, sc.ada.user.GetId()); return err })
	failsOnTamperedPaper = failsOnTampered("a paper", []step{adaEnrolled, adasTopicExists, publicationExists, adasPaperExists},
		func(sc *scene) proto.Message { return sc.storedPaper },
		func(sc *scene) error {
			_, err := sc.s.GetPaper(sc.ctx, sc.storedTopic.GetId(), sc.storedPaper.GetId())
			return err
		})
	failsOnTamperedFile = failsOnTampered("a file", []step{adaEnrolled, publicationExists, versionExists, adasFileExists},
		func(sc *scene) proto.Message { return sc.storedFile },
		func(sc *scene) error {
			_, err := sc.s.GetPublicationFile(sc.ctx, sc.storedPublication.GetId(), sc.storedFile.GetId())
			return err
		})
	failsOnTamperedListedFile = failsOnTampered("a listed file", []step{adaEnrolled, publicationExists, versionExists, adasFileExists},
		func(sc *scene) proto.Message { return sc.storedFile },
		func(sc *scene) error {
			_, err := sc.s.ListPublicationFiles(sc.ctx, sc.storedPublication.GetId())
			return err
		})
)

// failsOnTampered is the cases for one anchored record: target names it as
// stored, and read reads it back.
func failsOnTampered(name string, given []step, target func(*scene) proto.Message, read func(*scene) error) []storeCase {
	fails := func(how string, c storeCase) storeCase {
		c.name = how + " " + name + "'s stored content makes its read fail"
		c.promise = "failing rather than return content that no longer yields it."
		c.given = given
		c.call = func(sc *scene) error {
			sc.t.Cleanup(sc.tamper(sc.t, sc.s, target(sc)))
			return nil
		}
		c.then = []step{func(sc *scene) {
			sc.t.Helper()
			err := read(sc)
			if err == nil {
				sc.t.Fatalf("a read returned content that no longer yields its signature's challenge\n  promise: %s", sc.c.promise)
			}
			if kind := store.KindOf(err); sc.c.alter && kind != "" {
				sc.t.Fatalf("a read of altered content failed with Kind %q, want none: %v", kind, err)
			}
		}}
		return c
	}
	return []storeCase{
		fails("clearing", storeCase{tamper: true}),
		fails("altering", storeCase{alter: true}),
	}
}
