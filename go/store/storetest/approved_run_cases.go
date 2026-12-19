package storetest

import (
	"sync"
	"testing"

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
	runID    string            // the run a read is addressed to, when not the held one
	held2    []*v1.ApprovedRun // the second run's stored revisions, oldest first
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
	{
		name:    "a second run of the topic with none saved, beside a first with one",
		promise: getApprovedRunNone,
		given:   []step{runCompletedHeld, approvedSaved, secondRunCompleted, approvedOfSecondRun},
		call:    getApproved(0),
		then:    []step{gotNoApproved},
	},
	{
		name:    "each run's own revisions",
		promise: getApprovedRunPromise,
		given:   []step{runCompletedHeld, approvedSaved, approvedSaved, secondRunCompleted, approvedSavedOnSecondRun, approvedOfSecondRun},
		call:    getApproved(0),
		then:    []step{gotApprovedOfSecondRun},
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
		name:    "removals Produced then Confirmed, and Confirmed alone, in order",
		promise: updateApprovedRunPromise,
		given:   []step{runCompletedHeld, approvedDrafted, twoRemovals},
		call:    updateApproved(0),
		then:    []step{draftIsRevision(1), approvedReadsBack},
	},
	{
		name:    "the first save of a second run, beside a first with one",
		promise: updateApprovedRunPromise,
		given:   []step{runCompletedHeld, approvedSaved, secondRunCompleted, approvedDraftedOnSecondRun},
		call:    updateApproved(0),
		then:    []step{draftIsRevision(1), approvedReadsBack, firstRunKeepsItsRevision},
	},
	{
		name:    "a second run's revision expected on the first",
		promise: "StaleRevision if expectedRevision is not the run's latest approved revision, 0 when none is saved; a refusal stores nothing.",
		given:   []step{runCompletedHeld, approvedSaved, secondRunCompleted, approvedSavedOnSecondRun, approvedSavedOnSecondRun, approvedDrafted},
		call:    updateApproved(2),
		want:    store.StaleRevision,
		then:    []step{onlySavedApprovedRemain},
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
	sc.ar.runID = ""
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
		run, topicID, runID := approvedRun(sc), sc.ar.topicID, sc.ar.runID
		if topicID == "" {
			topicID = run.GetTopicId()
		}
		if runID == "" {
			runID = run.GetId()
		}
		sc.got, err = sc.runs.GetApprovedRun(sc.ctx, topicID, runID, revision)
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
	runID := run.GetId()
	if sc.ar.runID != "" {
		runID = sc.ar.runID
	}
	assertRecord(sc, sc.got, &v1.ApprovedRun{TopicId: run.GetTopicId(), RunId: runID})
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

// secondRunCompleted holds and completes a second run of the topic.
func secondRunCompleted(sc *scene) {
	secondRunHeld(sc)
	set := newReviewSet(sc.rn.secondRun, "")
	sc.must(sc.runs.CompleteRun(sc.ctx, proto.Clone(set).(*v1.ReviewSet), sealOf(sc, sc.rn.secondRun, set)), "complete the second run")
}

// approvedOfSecondRun addresses reads to the second run.
func approvedOfSecondRun(sc *scene) { sc.ar.runID = sc.rn.secondRun.GetId() }

// approvedDraftedOnSecondRun is approvedDrafted, of the second run.
func approvedDraftedOnSecondRun(sc *scene) {
	approvedDrafted(sc)
	sc.ar.draft.RunId = sc.rn.secondRun.GetId()
	sc.ar.draft.Removed[0].PaperId = sc.rn.secondRun.GetPapers()[0].GetPaperId()
	approvedOfSecondRun(sc)
}

// approvedSavedOnSecondRun stores the next revision of the second run, which
// has as many as earlier steps saved there.
func approvedSavedOnSecondRun(sc *scene) {
	approvedDraftedOnSecondRun(sc)
	latest, err := sc.runs.GetApprovedRun(sc.ctx, sc.ar.draft.GetTopicId(), sc.ar.draft.GetRunId(), 0)
	sc.must(err, "read the second run's latest approved version")
	sc.must(sc.runs.UpdateApprovedRun(sc.ctx, proto.Clone(sc.ar.draft).(*v1.ApprovedRun), latest.GetRevision()), "save on the second run")
	approvedOfSecondRun(sc)
	sc.ar.held2 = append(sc.ar.held2, sc.ar.draft)
}

func gotApprovedOfSecondRun(sc *scene) {
	sc.t.Helper()
	got := sc.got.(*v1.ApprovedRun)
	if got.GetRunId() != sc.rn.secondRun.GetId() || got.GetRevision() != uint32(len(sc.ar.held2)) { //nolint:gosec // a fixture's revisions are few
		sc.t.Fatalf("read %v, want the second run's revision %d\n  promise: %s", got, len(sc.ar.held2), sc.c.promise)
	}
}

// firstRunKeepsItsRevision reads the held run's latest as it was saved.
func firstRunKeepsItsRevision(sc *scene) {
	sc.t.Helper()
	saved := sc.ar.held[len(sc.ar.held)-1]
	got, err := sc.runs.GetApprovedRun(sc.ctx, saved.GetTopicId(), saved.GetRunId(), 0)
	sc.must(err, "read the first run's latest approved version")
	assertRecord(sc, got, saved)
}

// twoRemovals is the draft with a removal Produced by a model for the member
// and then Confirmed, and one Confirmed alone.
func twoRemovals(sc *scene) {
	run, userID := approvedRun(sc), sc.ar.draft.GetUserId()
	at := timestamppb.New(recordedAt)
	sc.ar.draft.Removed = []*v1.ApprovedRun_Removal{
		{PaperId: run.GetPapers()[0].GetPaperId(), Why: "A different population.", Acts: []*v1.Provenance{
			{Producer: &v1.Producer{UserId: userID, Model: &v1.Model{Provider: "anthropic", Name: "model"}}, Act: v1.Provenance_Produced, Time: at},
			{Producer: &v1.Producer{UserId: userID}, Act: v1.Provenance_Confirmed, Time: at},
		}},
		{PaperId: run.GetPapers()[1].GetPaperId(), Why: "No tables.", Acts: []*v1.Provenance{
			{Producer: &v1.Producer{UserId: userID}, Act: v1.Provenance_Confirmed, Time: at},
		}},
	}
}

// concurrentApprovedSaves has several members save at one expected revision:
// exactly one save succeeds, the rest are StaleRevision, and the latest is the
// winner's at the next revision.
func concurrentApprovedSaves(t *testing.T, h RunsHarness) {
	const savers = 8
	sc := &scene{t: t, ctx: t.Context(), runs: h.Open(t), c: &storeCase{promise: updateApprovedRunPromise}}
	runCompletedHeld(sc)
	approvedSaved(sc)
	expected := uint32(len(sc.ar.held))

	records := make([]*v1.ApprovedRun, savers)
	errs := make([]error, savers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range savers {
		approvedDrafted(sc)
		records[i] = sc.ar.draft
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = sc.runs.UpdateApprovedRun(sc.ctx, proto.Clone(records[i]).(*v1.ApprovedRun), expected)
		}()
	}
	close(start)
	wg.Wait()

	winner := -1
	for i, err := range errs {
		switch {
		case err == nil && winner < 0:
			winner = i
		case err == nil:
			t.Fatalf("saves %d and %d both succeeded\n  promise: %s", winner, i, updateApprovedRunPromise)
		case store.KindOf(err) != store.StaleRevision:
			t.Fatalf("save %d = %v, want StaleRevision\n  promise: %s", i, err, updateApprovedRunPromise)
		}
	}
	if winner < 0 {
		t.Fatalf("no save succeeded\n  promise: %s", updateApprovedRunPromise)
	}
	want := proto.Clone(records[winner]).(*v1.ApprovedRun)
	want.Revision = expected + 1
	sc.ar.draft = want
	approvedReadsBack(sc)
}
