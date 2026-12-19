package storetest

import (
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// approvedScene is what a case drafts and stores as a run's approved versions.
type approvedScene struct {
	draft    *v1.ApprovedRun   // the version the call under test writes
	held     []*v1.ApprovedRun // the stored revisions, oldest first
	expected uint32            // the revision the call under test expects to be the latest
	revision uint32            // the revision GetApprovedRun reads
	topicID  string            // the topic a read is addressed to, when not the run's
}

const (
	getApprovedRunPromise  = "GetApprovedRun returns a run's approved version at revision, or at its latest when revision is 0"
	getApprovedRunNone     = "a run with none saved returns an ApprovedRun of the topic and run at revision 0, with no removals."
	getApprovedRunRefusals = "NotFound if the topic holds no such run, or the run no such revision."

	updateApprovedRunPromise  = "UpdateApprovedRun persists record as the run's next approved revision, keeping every earlier one, and sets record's revision to expectedRevision plus one."
	updateApprovedRunRefusals = "NotFound if the topic holds no such run. Incomplete if the run is not complete. StaleRevision if expectedRevision is not the run's latest approved revision, 0 when none is saved; a refusal stores nothing."
)

var getApprovedRunCases = []storeCase{
	{
		name:    "the latest revision when revision is 0",
		promise: getApprovedRunPromise,
		given:   []step{runCompletedHeld, approvedSaved, approvedSaved},
		call:    getApproved(0),
		then:    []step{gotApproved(1)},
	},
	{
		name:    "an earlier revision",
		promise: getApprovedRunPromise,
		given:   []step{runCompletedHeld, approvedSaved, approvedSaved},
		call:    getApproved(1),
		then:    []step{gotApproved(0)},
	},
	{
		name:    "an unfinished run with none saved",
		promise: getApprovedRunNone,
		given:   []step{runHeld},
		call:    getApproved(0),
		then:    []step{gotNoApproved},
	},
	{
		name:    "a finished run with none saved",
		promise: getApprovedRunNone,
		given:   []step{runCompletedHeld},
		call:    getApproved(0),
		then:    []step{gotNoApproved},
	},
	{
		name:    "a revision past the latest",
		promise: getApprovedRunRefusals,
		given:   []step{runCompletedHeld, approvedSaved},
		call:    getApproved(2),
		want:    store.NotFound,
	},
	{
		name:    "revision 1 with none saved",
		promise: getApprovedRunRefusals,
		given:   []step{runCompletedHeld},
		call:    getApproved(1),
		want:    store.NotFound,
	},
	{
		name:    "another topic's run",
		promise: getApprovedRunRefusals,
		given:   []step{runCompletedHeld, approvedSaved, func(sc *scene) { sc.ar.topicID = store.NewID(store.TopicID) }},
		call:    getApproved(0),
		want:    store.NotFound,
	},
	{
		name:    "no such run",
		promise: getApprovedRunRefusals,
		given:   []step{runDrafted},
		call:    getApproved(0),
		want:    store.NotFound,
	},
}

var updateApprovedRunCases = []storeCase{
	{
		name:    "the first revision, 1",
		promise: updateApprovedRunPromise,
		given:   []step{runCompletedHeld, approvedDrafted},
		call:    updateApproved(0),
		then:    []step{draftIsRevision(1), approvedReadsBack},
	},
	{
		name:    "the next revision, keeping the earlier",
		promise: updateApprovedRunPromise,
		given:   []step{runCompletedHeld, approvedSaved, approvedDrafted},
		call:    updateApproved(1),
		then:    []step{draftIsRevision(2), approvedReadsBack, heldApprovedRead},
	},
	{
		name:    "a revision that clears every removal",
		promise: updateApprovedRunPromise,
		given:   []step{runCompletedHeld, approvedSaved, approvedDrafted, func(sc *scene) { sc.ar.draft.Removed = nil }},
		call:    updateApproved(1),
		then:    []step{draftIsRevision(2), approvedReadsBack},
	},
	{
		name:    "a revision the record's own number does not name",
		promise: "and sets record's revision to expectedRevision plus one.",
		given:   []step{runCompletedHeld, approvedSaved, approvedDrafted, func(sc *scene) { sc.ar.draft.Revision = 9 }},
		call:    updateApproved(1),
		then:    []step{draftIsRevision(2), approvedReadsBack},
	},
	{
		name:    "no such run",
		promise: updateApprovedRunRefusals,
		given:   []step{runDrafted, approvedDrafted},
		call:    updateApproved(0),
		want:    store.NotFound,
	},
	{
		name:    "another topic's run",
		promise: updateApprovedRunRefusals,
		given:   []step{runCompletedHeld, approvedDrafted, func(sc *scene) { sc.ar.draft.TopicId = store.NewID(store.TopicID) }},
		call:    updateApproved(0),
		want:    store.NotFound,
	},
	{
		name:    "an unfinished run",
		promise: "Incomplete if the run is not complete.",
		given:   []step{runHeld, approvedDrafted},
		call:    updateApproved(0),
		want:    store.Incomplete,
		then:    []step{noApprovedHeld},
	},
	{
		name:    "a revision before the latest",
		promise: "StaleRevision if expectedRevision is not the run's latest approved revision, 0 when none is saved; a refusal stores nothing.",
		given:   []step{runCompletedHeld, approvedSaved, approvedDrafted},
		call:    updateApproved(0),
		want:    store.StaleRevision,
		then:    []step{onlySavedApprovedRemain},
	},
	{
		name:    "a revision past the latest",
		promise: "StaleRevision if expectedRevision is not the run's latest approved revision, 0 when none is saved; a refusal stores nothing.",
		given:   []step{runCompletedHeld, approvedSaved, approvedDrafted},
		call:    updateApproved(2),
		want:    store.StaleRevision,
		then:    []step{onlySavedApprovedRemain},
	},
	{
		name:    "revision 1 expected with none saved",
		promise: "StaleRevision if expectedRevision is not the run's latest approved revision, 0 when none is saved; a refusal stores nothing.",
		given:   []step{runCompletedHeld, approvedDrafted},
		call:    updateApproved(1),
		want:    store.StaleRevision,
		then:    []step{noApprovedHeld},
	},
}

// runCompletedHeld holds a run and completes it, so approved versions of it
// can be saved.
func runCompletedHeld(sc *scene) {
	runHeld(sc)
	runCompleted(sc)
}

// approvedRun is the run a case's approved versions belong to: the held one,
// or the drafted one when none is held.
func approvedRun(sc *scene) *v1.Run {
	if sc.rn.heldRun != nil {
		return sc.rn.heldRun
	}
	return sc.rn.run
}

// approvedDrafted is a member's version of the run removing its extracted
// paper.
func approvedDrafted(sc *scene) {
	run := approvedRun(sc)
	userID := store.NewID(store.UserID)
	sc.ar.draft = &v1.ApprovedRun{
		Recorded: timestamppb.New(recordedAt),
		TopicId:  run.GetTopicId(),
		RunId:    run.GetId(),
		UserId:   userID,
		Removed: []*v1.ApprovedRun_Removal{{
			PaperId: run.GetPapers()[0].GetPaperId(),
			Why:     "A different population.",
			Acts:    []*v1.Provenance{{Producer: &v1.Producer{UserId: userID}, Act: v1.Provenance_Confirmed, Time: timestamppb.New(recordedAt)}},
		}},
	}
}

// approvedSaved stores a version of the run as the next revision and holds it.
func approvedSaved(sc *scene) {
	approvedDrafted(sc)
	sc.must(updateApproved(uint32(len(sc.ar.held)))(sc), "save an approved version") //nolint:gosec // a fixture's revisions are few
	sc.ar.held = append(sc.ar.held, proto.Clone(sc.ar.draft).(*v1.ApprovedRun))
}

// updateApproved writes a copy of the draft, expecting expected to be the
// latest, and reads the revision the store set back into the draft.
func updateApproved(expected uint32) func(*scene) error {
	return func(sc *scene) error {
		record := proto.Clone(sc.ar.draft).(*v1.ApprovedRun)
		err := sc.runs.UpdateApprovedRun(sc.ctx, record, expected)
		sc.ar.draft = record
		return err
	}
}

func getApproved(revision uint32) func(*scene) error {
	return func(sc *scene) (err error) {
		run, topicID := approvedRun(sc), sc.ar.topicID
		if topicID == "" {
			topicID = run.GetTopicId()
		}
		sc.got, err = sc.runs.GetApprovedRun(sc.ctx, topicID, run.GetId(), revision)
		return err
	}
}

// gotApproved holds what GetApprovedRun returned to the held revision at
// index.
func gotApproved(index int) step {
	return func(sc *scene) {
		sc.t.Helper()
		assertRecord(sc, sc.got, sc.ar.held[index])
	}
}

func gotNoApproved(sc *scene) {
	sc.t.Helper()
	run := approvedRun(sc)
	assertRecord(sc, sc.got, &v1.ApprovedRun{TopicId: run.GetTopicId(), RunId: run.GetId()})
}

func draftIsRevision(want uint32) step {
	return func(sc *scene) {
		sc.t.Helper()
		if got := sc.ar.draft.GetRevision(); got != want {
			sc.t.Fatalf("the record's revision = %d, want %d\n  promise: %s", got, want, sc.c.promise)
		}
	}
}

// approvedReadsBack reads the latest revision as the call wrote it.
func approvedReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getApproved(0)(sc), "read the latest approved version")
	assertRecord(sc, sc.got, sc.ar.draft)
}

// heldApprovedRead reads each earlier revision back as it was saved.
func heldApprovedRead(sc *scene) {
	sc.t.Helper()
	for i, want := range sc.ar.held {
		sc.must(getApproved(uint32(i)+1)(sc), "read an earlier approved version") //nolint:gosec // a fixture's revisions are few
		assertRecord(sc, sc.got, want)
	}
}

// onlySavedApprovedRemain reads the latest as the last saved: a refusal stores
// nothing.
func onlySavedApprovedRemain(sc *scene) {
	sc.t.Helper()
	sc.must(getApproved(0)(sc), "read the latest approved version")
	assertRecord(sc, sc.got, sc.ar.held[len(sc.ar.held)-1])
	if err := getApproved(uint32(len(sc.ar.held)) + 1)(sc); store.KindOf(err) != store.NotFound { //nolint:gosec // a fixture's revisions are few
		sc.t.Fatalf("a revision past the last saved reads %v, want Kind %q\n  promise: %s", err, store.NotFound, sc.c.promise)
	}
}

func noApprovedHeld(sc *scene) {
	sc.t.Helper()
	sc.must(getApproved(0)(sc), "read the latest approved version")
	gotNoApproved(sc)
}
