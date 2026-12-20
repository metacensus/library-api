package storetest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// runScene is what a RunRuns case drafts and stores: a run of a topic of its
// own, and the records it holds. Each draft is what the call under test
// writes; each held record was written by an earlier step.
type runScene struct {
	topicID string

	run, heldRun, secondRun *v1.Run

	result, heldResult         *v1.Result
	vocabulary, heldVocabulary *v1.Vocabulary
	reviewSet, heldReviewSet   *v1.ReviewSet
	seal                       *v1.Seal // what CompleteRun is given; sealDrafted sets it
	judgment, heldJudgment     *v1.Judgment

	cell  *v1.AnalysisCell // the cell HoldsCell is asked of
	holds bool             // what it answered

	// The records a list case holds beside the held one, which its filter
	// keeps or drops.
	others []proto.Message
}

var createRunCases = []storeCase{
	{
		name:    "persists a run",
		promise: "CreateRun persists a run.",
		given:   []step{runDrafted},
		call:    createRun,
		then:    []step{runReadsBack},
	},
	{
		name:    "id collision",
		promise: "CreateRun persists a run. AlreadyExists on id collision.",
		given:   []step{runHeld, runDrafted, sameRunID},
		call:    createRun,
		want:    store.AlreadyExists,
		then:    []step{heldRunReadsBack},
	},
}

var getRunCases = []storeCase{
	{
		name:    "returns the run as written",
		promise: "GetRun returns one run of a topic.",
		given:   []step{runHeld},
		call:    getHeldRun,
		then:    []step{gotHeldRun},
	},
	{
		name:    "another topic's run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{runHeld, otherTopic},
		call:    getHeldRun,
		want:    store.NotFound,
	},
	{
		name:    "no such run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{runDrafted},
		call:    getRun,
		want:    store.NotFound,
	},
}

var listRunsCases = []storeCase{
	{
		name:    "every run of the topic, oldest first",
		promise: "ListRuns returns every run of a topic.",
		given:   []step{runHeld, secondRunHeld, runOfAnotherTopicHeld},
		call:    listRuns,
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldRun, rn.secondRun} })},
	},
	{
		name:    "a topic with none",
		promise: "ListRuns returns every run of a topic.",
		given:   []step{runDrafted},
		call:    listRuns,
		then:    []step{listedInOrder(func(*runScene) []proto.Message { return nil })},
	},
}

var createResultCases = []storeCase{
	{
		name:    "persists one paper's result",
		promise: "CreateResult persists one paper's result of a run.",
		given:   []step{runHeld, resultDrafted},
		call:    createResult,
		then:    []step{resultReadsBack},
	},
	{
		name:    "no such run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{runDrafted, resultDrafted},
		call:    createResult,
		want:    store.NotFound,
	},
	{
		name:    "another topic's run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{runHeld, resultDrafted, resultOfAnotherTopic},
		call:    createResult,
		want:    store.NotFound,
	},
	{
		name:    "the run holds the paper's result",
		promise: "AlreadyExists if the run holds a result of the paper",
		given:   []step{runHeld, resultHeld, resultDrafted, samePaper},
		call:    createResult,
		want:    store.AlreadyExists,
		then:    []step{onlyHeldResultListed},
	},
	{
		name:    "id collision",
		promise: "AlreadyExists if the run holds a result of the paper, or on id collision.",
		given:   []step{runHeld, resultHeld, resultDrafted, sameResultID},
		call:    createResult,
		want:    store.AlreadyExists,
		then:    []step{onlyHeldResultListed},
	},
	{
		name:    "the run is complete",
		promise: "CreateResult persists one paper's result of a run. NotFound if the topic holds no such run. Finished if the run is complete.",
		given:   []step{runHeld, resultHeld, runCompleted, resultDrafted, otherPaper},
		call:    createResult,
		want:    store.Finished,
		then:    []step{onlyHeldResultListed},
	},
}

var getResultCases = []storeCase{
	{
		name:    "returns the result as written",
		promise: "GetResult returns one result of a run.",
		given:   []step{runHeld, resultHeld},
		call:    getHeldResult,
		then:    []step{gotHeldResult},
	},
	{
		name:    "no such result",
		promise: "NotFound if the run holds no such result.",
		given:   []step{runHeld, resultDrafted},
		call:    getResult,
		want:    store.NotFound,
	},
	{
		name:    "another run's result",
		promise: "NotFound if the run holds no such result.",
		given:   []step{runHeld, resultHeld, secondRunHeld, onSecondRun},
		call:    getHeldResult,
		want:    store.NotFound,
	},
}

var listResultsCases = []storeCase{
	{
		name:    "every result of the run, in creation order",
		promise: "ListResults returns a run's results",
		given:   []step{runHeld, resultHeld, secondResultHeld},
		call:    listResults(""),
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return append([]proto.Message{rn.heldResult}, rn.others...) })},
	},
	{
		name:    "one paper's",
		promise: "paperID narrows them, and empty means no filter.",
		given:   []step{runHeld, resultHeld, secondResultHeld},
		call:    func(sc *scene) error { return listResults(sc.rn.heldResult.GetPaperId())(sc) },
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldResult} })},
	},
}

var listResultSummariesCases = []storeCase{
	{
		name:    "a summary of every result of the run, in creation order",
		promise: "ListResultSummaries returns what ListResults returns as summaries: each result's id, recorded, paper_id and schema_version, and rows the count of its rows, without reading them",
		given:   []step{runHeld, resultHeld, secondResultHeld},
		call:    listResultSummaries(""),
		then: []step{listedInOrder(func(rn *runScene) []proto.Message {
			return []proto.Message{summaryOf(rn.heldResult), summaryOf(rn.others[0].(*v1.Result))}
		})},
	},
	{
		name:    "one paper's",
		promise: "paperID narrows them, and empty means no filter.",
		given:   []step{runHeld, resultHeld, secondResultHeld},
		call:    func(sc *scene) error { return listResultSummaries(sc.rn.heldResult.GetPaperId())(sc) },
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return []proto.Message{summaryOf(rn.heldResult)} })},
	},
}

var createVocabularyCases = []storeCase{
	{
		name:    "persists one of the run's vocabularies",
		promise: "CreateVocabulary persists one of a run's vocabularies.",
		given:   []step{runHeld, vocabularyDrafted},
		call:    createVocabulary,
		then:    []step{vocabularyReadsBack},
	},
	{
		name:    "no such run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{runDrafted, vocabularyDrafted},
		call:    createVocabulary,
		want:    store.NotFound,
	},
	{
		name:    "the run holds a vocabulary of the name",
		promise: "AlreadyExists if the run holds a vocabulary of the name",
		given:   []step{runHeld, vocabularyHeld, vocabularyDrafted, sameName},
		call:    createVocabulary,
		want:    store.AlreadyExists,
		then:    []step{onlyHeldVocabularyListed},
	},
	{
		name:    "id collision",
		promise: "AlreadyExists if the run holds a vocabulary of the name, or on id collision.",
		given:   []step{runHeld, vocabularyHeld, vocabularyDrafted, sameVocabularyID},
		call:    createVocabulary,
		want:    store.AlreadyExists,
		then:    []step{onlyHeldVocabularyListed},
	},
	{
		name:    "the run is complete",
		promise: "NotFound if the topic holds no such run. Finished if the run is complete.",
		given:   []step{runHeld, vocabularyHeld, runCompleted, vocabularyDrafted, sameVocabularyID, freshID},
		call:    createVocabulary,
		want:    store.Finished,
		then:    []step{onlyHeldVocabularyListed},
	},
}

var listVocabulariesCases = []storeCase{
	{
		name:    "every vocabulary of the run, in creation order",
		promise: "ListVocabularies returns a run's vocabularies",
		given:   []step{runHeld, vocabularyHeld, secondVocabularyHeld},
		call:    listVocabularies(""),
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return append([]proto.Message{rn.heldVocabulary}, rn.others...) })},
	},
	{
		name:    "one name's",
		promise: "name narrows them, and empty means no filter.",
		given:   []step{runHeld, vocabularyHeld, secondVocabularyHeld},
		call:    func(sc *scene) error { return listVocabularies(sc.rn.heldVocabulary.GetName())(sc) },
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldVocabulary} })},
	},
}

var createReviewSetCases = []storeCase{
	{
		name:    "persists one paper's review set",
		promise: "CreateReviewSet persists one paper's review set of a run.",
		given:   []step{runHeld, reviewSetDrafted},
		call:    createReviewSet,
		then:    []step{reviewSetReadsBack},
	},
	{
		name:    "the run-wide review set",
		promise: "InvalidContent if paper_id is empty, the run-wide set being CompleteRun's.",
		given:   []step{runHeld, reviewSetHeld, runWide},
		call:    createReviewSet,
		want:    store.InvalidContent,
		then:    []step{listedSets(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldReviewSet} })},
	},
	{
		name:    "no such run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{runDrafted, reviewSetDrafted},
		call:    createReviewSet,
		want:    store.NotFound,
	},
	{
		name:    "the run holds the paper's review set",
		promise: "AlreadyExists if the run holds a review set of the same paper_id",
		given:   []step{runHeld, reviewSetHeld},
		call:    createReviewSet,
		want:    store.AlreadyExists,
		then:    []step{listedSets(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldReviewSet} })},
	},
	{
		name:    "id collision",
		promise: "AlreadyExists if the run holds a review set of the same paper_id, or on id collision.",
		given:   []step{runHeld, reviewSetHeld, secondRunHeld, onSecondRun, sameReviewSetID},
		call:    createReviewSet,
		want:    store.AlreadyExists,
		then:    []step{listedSets(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldReviewSet} })},
	},
	{
		name:    "the run is complete",
		promise: "Finished if the run is complete.",
		given:   []step{runHeld, runCompleted, reviewSetDrafted},
		call:    createReviewSet,
		want:    store.Finished,
		then:    []step{listedSets(func(rn *runScene) []proto.Message { return rn.others })},
	},
}

var completeRunCases = []storeCase{
	{
		name:    "completes the run and seals it",
		promise: "CompleteRun persists the run's run-wide review set and its seal as one step, which completes the run: a later read of the run returns it with seal set to the seal as given.",
		given:   []step{runHeld, resultHeld, reviewSetHeld, runWide, sealDrafted},
		call:    completeRun,
		then:    []step{runIsSealed, listedSets(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldReviewSet, rn.reviewSet} })},
	},
	{
		name:    "no such run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{runDrafted, runWideOfDraftedRun, sealDrafted},
		call:    completeRun,
		want:    store.NotFound,
	},
	{
		name:    "the run is complete",
		promise: "Finished if the run is complete.",
		given:   []step{runHeld, runCompleted, runWide, sealDrafted},
		call:    completeRun,
		want:    store.Finished,
		then:    []step{listedSets(func(rn *runScene) []proto.Message { return rn.others })},
	},
	{
		name:    "a paper's review set",
		promise: "InvalidContent if paper_id is not empty",
		given:   []step{runHeld, reviewSetDrafted, sealDrafted},
		call:    completeRun,
		want:    store.InvalidContent,
		then:    []step{runIsUnsealed},
	},
	{
		name:    "no seal",
		promise: "or if the seal does not commit to exactly the run's records with this set, as CheckSeal says.",
		given:   []step{runHeld, runWide, noSeal},
		call:    completeRun,
		want:    store.InvalidContent,
		then:    []step{runIsUnsealed},
	},
	{
		name:    "a seal that leaves a record out",
		promise: "or if the seal does not commit to exactly the run's records with this set, as CheckSeal says.",
		given:   []step{runHeld, resultHeld, runWide, sealOmitsResult},
		call:    completeRun,
		want:    store.InvalidContent,
		then:    []step{runIsUnsealed},
	},
	{
		name:    "a seal that names a record the run lacks",
		promise: "or if the seal does not commit to exactly the run's records with this set, as CheckSeal says.",
		given:   []step{runHeld, runWide, sealNamesAResultTheRunLacks},
		call:    completeRun,
		want:    store.InvalidContent,
		then:    []step{runIsUnsealed},
	},
	{
		name:    "a seal over a record that changed",
		promise: "or if the seal does not commit to exactly the run's records with this set, as CheckSeal says.",
		given:   []step{runHeld, resultHeld, runWide, sealDrafted, sealOfChangedResult},
		call:    completeRun,
		want:    store.InvalidContent,
		then:    []step{runIsUnsealed},
	},
	{
		name:    "a seal under another spec",
		promise: "or if the seal does not commit to exactly the run's records with this set, as CheckSeal says.",
		given:   []step{runHeld, runWide, sealDrafted, sealUnderAnotherSpec},
		call:    completeRun,
		want:    store.InvalidContent,
		then:    []step{runIsUnsealed},
	},
	{
		name:    "a seal of another content type",
		promise: "or if the seal does not commit to exactly the run's records with this set, as CheckSeal says.",
		given:   []step{runHeld, runWide, sealDrafted, sealOfAnotherContentType},
		call:    completeRun,
		want:    store.InvalidContent,
		then:    []step{runIsUnsealed},
	},
	{
		name:    "id collision",
		promise: "AlreadyExists on id collision.",
		given:   []step{runHeld, reviewSetHeld, runWide, sameReviewSetID, sealDrafted},
		call:    completeRun,
		want:    store.AlreadyExists,
		then:    []step{runIsUnsealed},
	},
}

var listReviewSetsCases = []storeCase{
	{
		name:    "every review set of the run, in creation order",
		promise: "ListReviewSets returns a run's review sets",
		given:   []step{runHeld, reviewSetHeld, runCompleted},
		call:    listReviewSets(""),
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return append([]proto.Message{rn.heldReviewSet}, rn.others...) })},
	},
	{
		name:    "one paper's",
		promise: "paperID narrows them to one paper's, and empty means no filter.",
		given:   []step{runHeld, reviewSetHeld, runCompleted},
		call:    func(sc *scene) error { return listReviewSets(sc.rn.heldReviewSet.GetPaperId())(sc) },
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldReviewSet} })},
	},
	{
		name:    "a run with none",
		promise: "ListReviewSets returns a run's review sets",
		given:   []step{runHeld},
		call:    listReviewSets(""),
		then:    []step{listedInOrder(func(*runScene) []proto.Message { return nil })},
	},
}

var createJudgmentCases = []storeCase{
	{
		name:    "a judgment on a complete run",
		promise: "CreateJudgment persists a member's judgment on a run's review item.",
		given:   []step{runHeld, runCompleted, judgmentDrafted},
		call:    createJudgment,
		then:    []step{judgmentReadsBack},
	},
	{
		name:    "persists a member's judgment",
		promise: "CreateJudgment persists a member's judgment on a run's review item.",
		given:   []step{runHeld, judgmentDrafted},
		call:    createJudgment,
		then:    []step{judgmentReadsBack},
	},
	{
		name:    "a second thought is a second judgment",
		promise: "CreateJudgment persists a member's judgment on a run's review item.",
		given:   []step{runHeld, judgmentHeld, judgmentDrafted},
		call:    createJudgment,
		then:    []step{listedJudgments(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldJudgment, rn.judgment} })},
	},
	{
		name:    "no such run",
		promise: "NotFound if the topic holds no such run.",
		given:   []step{runDrafted, judgmentDrafted},
		call:    createJudgment,
		want:    store.NotFound,
	},
	{
		name:    "id collision",
		promise: "NotFound if the topic holds no such run. AlreadyExists on id collision.",
		given:   []step{runHeld, judgmentHeld, judgmentDrafted, sameJudgmentID},
		call:    createJudgment,
		want:    store.AlreadyExists,
		then:    []step{listedJudgments(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldJudgment} })},
	},
}

var listJudgmentsCases = []storeCase{
	{
		name:    "every judgment of the run, in creation order",
		promise: "ListJudgments returns a run's judgments",
		given:   []step{runHeld, judgmentHeld, othersJudged},
		call:    listJudgments("", ""),
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return append([]proto.Message{rn.heldJudgment}, rn.others...) })},
	},
	{
		name:    "one member's",
		promise: "userID and itemKey narrow them, and empty means no filter.",
		given:   []step{runHeld, judgmentHeld, othersJudged},
		call:    func(sc *scene) error { return listJudgments(sc.rn.heldJudgment.GetUserId(), "")(sc) },
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldJudgment, rn.others[0]} })},
	},
	{
		name:    "one item's",
		promise: "userID and itemKey narrow them, and empty means no filter.",
		given:   []step{runHeld, judgmentHeld, othersJudged},
		call:    func(sc *scene) error { return listJudgments("", sc.rn.heldJudgment.GetItemKey())(sc) },
		then:    []step{listedInOrder(func(rn *runScene) []proto.Message { return []proto.Message{rn.heldJudgment, rn.others[1]} })},
	},
}

// runDrafted is a run of a topic of its own: one role, one extracted paper,
// one pin and one frame.
func runDrafted(sc *scene) {
	if sc.rn.topicID == "" {
		sc.rn.topicID = store.NewID(store.TopicID)
	}
	sc.rn.run = newRun(sc.rn.topicID)
}

func newRun(topicID string) *v1.Run {
	return &v1.Run{
		Id:       store.NewID(store.RunID),
		Recorded: timestamppb.New(recordedAt),
		TopicId:  topicID,
		UserId:   store.NewID(store.UserID),
		Name:     "pi-v3-r1",
		Engine:   &v1.RunEngine{Name: "engine", Version: "1.0.0", SourceSha256: digest("a"), Modified: true},
		Roles:    []*v1.RunRole{{Name: "extractor", Model: &v1.Model{Provider: "anthropic", Name: "model", Effort: "medium"}, PromptSha256: digest("b")}},
		Papers: []*v1.RunPaper{
			{PaperId: store.NewID(store.PaperID), InputSha256: digest("c"), Outcome: v1.RunPaper_Extracted},
			{PaperId: store.NewID(store.PaperID), InputSha256: digest("d"), Outcome: v1.RunPaper_Failed, Reason: "no tables"},
		},
		Pins: []*v1.RunPin{{Role: "ir", Name: "ir.json", Sha256: digest("e")}},
		Frames: []*v1.RunFrame{{Version: "s001", Sha256: digest("f"), Entities: []*v1.RunFrame_Entity{{
			Name: "batch",
			Key:  []string{"label"},
			Fields: []*v1.RunFrame_Field{
				{Name: "label", Type: "string", Mode: "free", Required: true},
				{Name: "material", Type: "string", Vocabulary: "batch.material", PrintedField: "printed_material", MissingReasons: []string{"not_reported"}},
			},
		}}}},
	}
}

// digest is a "sha256:" digest of 64 copies of hex.
func digest(hex string) string {
	out := "sha256:"
	for range 64 {
		out += hex
	}
	return out
}

func runHeld(sc *scene) {
	runDrafted(sc)
	sc.must(createRun(sc), "create the run")
	sc.rn.heldRun = proto.Clone(sc.rn.run).(*v1.Run)
}

func secondRunHeld(sc *scene) {
	sc.rn.secondRun = newRun(sc.rn.topicID)
	sc.must(sc.runs.CreateRun(sc.ctx, proto.Clone(sc.rn.secondRun).(*v1.Run)), "create a second run")
}

func runOfAnotherTopicHeld(sc *scene) {
	sc.must(sc.runs.CreateRun(sc.ctx, newRun(store.NewID(store.TopicID))), "create a run of another topic")
}

func sameRunID(sc *scene)  { sc.rn.run.Id = sc.rn.heldRun.GetId() }
func otherTopic(sc *scene) { sc.rn.heldRun.TopicId = store.NewID(store.TopicID) }

// onSecondRun moves the held result and the review set drafted to the second
// run.
func onSecondRun(sc *scene) {
	if sc.rn.heldResult != nil {
		sc.rn.heldResult.RunId = sc.rn.secondRun.GetId()
	}
	if sc.rn.reviewSet != nil {
		sc.rn.reviewSet.RunId = sc.rn.secondRun.GetId()
	}
}

func createRun(sc *scene) error {
	return sc.runs.CreateRun(sc.ctx, proto.Clone(sc.rn.run).(*v1.Run))
}

func getRun(sc *scene) (err error) {
	sc.got, err = sc.runs.GetRun(sc.ctx, sc.rn.run.GetTopicId(), sc.rn.run.GetId())
	return err
}

func getHeldRun(sc *scene) (err error) {
	sc.got, err = sc.runs.GetRun(sc.ctx, sc.rn.heldRun.GetTopicId(), sc.rn.heldRun.GetId())
	return err
}

func gotHeldRun(sc *scene) {
	sc.t.Helper()
	assertRecord(sc, sc.got, sc.rn.heldRun)
}

func runReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getRun(sc), "read the run back")
	assertRecord(sc, sc.got, sc.rn.run)
}

func heldRunReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getHeldRun(sc), "read the held run back")
	gotHeldRun(sc)
}

func listRuns(sc *scene) error {
	list, err := sc.runs.ListRuns(sc.ctx, sc.rn.topicID)
	sc.gotList = messages(list)
	return err
}

// listedInOrder holds the list the call returned to exactly what want names,
// in that order.
func listedInOrder(want func(*runScene) []proto.Message) step {
	return func(sc *scene) {
		sc.t.Helper()
		assertInOrder(sc, sc.gotList, want(&sc.rn)...)
	}
}

// resultDrafted is a result of the held or drafted run's extracted paper: one
// quote, and one row citing it.
func resultDrafted(sc *scene) {
	sc.rn.result = newResult(sc.rn.run, sc.rn.run.GetPapers()[0].GetPaperId())
}

func newResult(r *v1.Run, paperID string) *v1.Result {
	return &v1.Result{
		Id:            store.NewID(store.ResultID),
		Recorded:      timestamppb.New(recordedAt),
		TopicId:       r.GetTopicId(),
		RunId:         r.GetId(),
		PaperId:       paperID,
		SchemaVersion: "s001",
		Evidence:      []*v1.ResultEvidence{{Key: "counts", Kind: v1.ResultEvidence_Quote, At: "Results", Text: "1 of 3; yield 33.3%"}},
		Rows: []*v1.ResultRow{{Entity: "batch", Key: "batch/1", Cells: []*v1.ResultCell{
			{Field: "label", Values: []*v1.Value{{Kind: v1.Value_Text, Text: "A"}}, EvidenceKeys: []string{"counts"}},
			{Field: "material", Values: []*v1.Value{{Kind: v1.Value_Term, Term: &v1.ValueTerm{Vocabulary: "batch.material", Id: "foil", Printed: "AL-10"}}}, EvidenceKeys: []string{"counts"}},
			{Field: "yield", Values: []*v1.Value{{Kind: v1.Value_Quantity, Quantity: &v1.ValueQuantity{AsPrinted: "33.3%", Scale: "percent", Value: "33.3"}}}, Derivations: []*v1.ResultCell_Derivation{ // neither alphabetical nor by version
				{Rule: "percent_scale", Version: "3", EvidenceKeys: []string{"counts"}},
				{Rule: "alias_fold", Version: "1"},
				{Rule: "count_difference", Version: "2", EvidenceKeys: []string{"counts"}, Fields: []string{"label", "material"}},
			}, Migration: &v1.ResultCell_Migration{Version: "s001"}},
		}}},
	}
}

func resultHeld(sc *scene) {
	resultDrafted(sc)
	sc.must(createResult(sc), "create the result")
	sc.rn.heldResult = proto.Clone(sc.rn.result).(*v1.Result)
}

func secondResultHeld(sc *scene) {
	second := newResult(sc.rn.heldRun, sc.rn.heldRun.GetPapers()[1].GetPaperId())
	second.Rows = append(second.Rows, &v1.ResultRow{Entity: "batch", Key: "batch/2"}) // two rows, so counts differ
	sc.must(sc.runs.CreateResult(sc.ctx, proto.Clone(second).(*v1.Result)), "create a second result")
	sc.rn.others = append(sc.rn.others, second)
}

func resultOfAnotherTopic(sc *scene) { sc.rn.result.TopicId = store.NewID(store.TopicID) }
func otherPaper(sc *scene)           { sc.rn.result.PaperId = sc.rn.run.GetPapers()[1].GetPaperId() }
func freshID(sc *scene)              { sc.rn.vocabulary.Id = store.NewID(store.VocabularyID) }
func samePaper(sc *scene)            { sc.rn.result.PaperId = sc.rn.heldResult.GetPaperId() }
func sameResultID(sc *scene) {
	sc.rn.result.Id, sc.rn.result.PaperId = sc.rn.heldResult.GetId(), sc.rn.run.GetPapers()[1].GetPaperId()
}

func createResult(sc *scene) error {
	return sc.runs.CreateResult(sc.ctx, proto.Clone(sc.rn.result).(*v1.Result))
}

func getResult(sc *scene) (err error) {
	r := sc.rn.result
	sc.got, err = sc.runs.GetResult(sc.ctx, r.GetTopicId(), r.GetRunId(), r.GetId())
	return err
}

func getHeldResult(sc *scene) (err error) {
	r := sc.rn.heldResult
	sc.got, err = sc.runs.GetResult(sc.ctx, r.GetTopicId(), r.GetRunId(), r.GetId())
	return err
}

func gotHeldResult(sc *scene) {
	sc.t.Helper()
	assertRecord(sc, sc.got, sc.rn.heldResult)
}

func resultReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getResult(sc), "read the result back")
	assertRecord(sc, sc.got, sc.rn.result)
}

func listResults(paperID string) func(*scene) error {
	return func(sc *scene) error {
		list, err := sc.runs.ListResults(sc.ctx, sc.rn.topicID, sc.rn.heldRun.GetId(), paperID)
		sc.gotList = messages(list)
		return err
	}
}

func listResultSummaries(paperID string) func(*scene) error {
	return func(sc *scene) error {
		list, err := sc.runs.ListResultSummaries(sc.ctx, sc.rn.topicID, sc.rn.heldRun.GetId(), paperID)
		sc.gotList = messages(list)
		return err
	}
}

func summaryOf(r *v1.Result) *v1.ResultSummary {
	return &v1.ResultSummary{
		Id:            r.GetId(),
		Recorded:      r.GetRecorded(),
		PaperId:       r.GetPaperId(),
		SchemaVersion: r.GetSchemaVersion(),
		Rows:          uint32(len(r.GetRows())), //nolint:gosec // a fixture's rows are few
	}
}

func onlyHeldResultListed(sc *scene) {
	sc.t.Helper()
	sc.must(listResults("")(sc), "list the results")
	assertInOrder(sc, sc.gotList, sc.rn.heldResult)
}

func vocabularyDrafted(sc *scene) {
	sc.rn.vocabulary = newVocabulary(sc.rn.run, "batch.material")
}

func newVocabulary(r *v1.Run, name string) *v1.Vocabulary {
	return &v1.Vocabulary{
		Id:        store.NewID(store.VocabularyID),
		Recorded:  timestamppb.New(recordedAt),
		TopicId:   r.GetTopicId(),
		RunId:     r.GetId(),
		Name:      name,
		Version:   "v001",
		Sha256:    digest("7"),
		Authority: "Workshop labels",
		Entries: []*v1.VocabularyEntry{
			{Id: "foil", Label: "Metal foil", Status: v1.VocabularyEntry_Active, Scope: "sheet", Excludes: "liquid", Authority: &v1.VocabularyEntry_Authority{Source: "WS", Attributes: []*v1.VocabularyEntry_Attribute{{Name: "id", Value: "AL-10"}}}, Aliases: []string{"AL-10"}, Attributes: []*v1.VocabularyEntry_Attribute{{Name: "family", Value: "metal"}}},
			{Id: "rack", Label: "Rack", Status: v1.VocabularyEntry_Provisional},
		},
		Retired: []*v1.Vocabulary_Retired{{OldId: "tin", Reason: "duplicate", Version: "v002", ReplacedBy: "foil"}},
	}
}

func vocabularyHeld(sc *scene) {
	vocabularyDrafted(sc)
	sc.must(createVocabulary(sc), "create the vocabulary")
	sc.rn.heldVocabulary = proto.Clone(sc.rn.vocabulary).(*v1.Vocabulary)
}

func secondVocabularyHeld(sc *scene) {
	second := newVocabulary(sc.rn.heldRun, "batch.colour")
	sc.must(sc.runs.CreateVocabulary(sc.ctx, proto.Clone(second).(*v1.Vocabulary)), "create a second vocabulary")
	sc.rn.others = append(sc.rn.others, second)
}

func sameName(sc *scene) { sc.rn.vocabulary.Name = sc.rn.heldVocabulary.GetName() }
func sameVocabularyID(sc *scene) {
	sc.rn.vocabulary.Id, sc.rn.vocabulary.Name = sc.rn.heldVocabulary.GetId(), "batch.colour"
}

func createVocabulary(sc *scene) error {
	return sc.runs.CreateVocabulary(sc.ctx, proto.Clone(sc.rn.vocabulary).(*v1.Vocabulary))
}

func listVocabularies(name string) func(*scene) error {
	return func(sc *scene) error {
		list, err := sc.runs.ListVocabularies(sc.ctx, sc.rn.topicID, sc.rn.heldRun.GetId(), name)
		sc.gotList = messages(list)
		return err
	}
}

func vocabularyReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(listVocabularies("")(sc), "list the vocabularies")
	assertInOrder(sc, sc.gotList, sc.rn.vocabulary)
}

func onlyHeldVocabularyListed(sc *scene) {
	sc.t.Helper()
	sc.must(listVocabularies("")(sc), "list the vocabularies")
	assertInOrder(sc, sc.gotList, sc.rn.heldVocabulary)
}

// reviewSetDrafted is the review set of the run's extracted paper.
func reviewSetDrafted(sc *scene) {
	sc.rn.reviewSet = newReviewSet(sc.rn.run, sc.rn.run.GetPapers()[0].GetPaperId())
}

func newReviewSet(r *v1.Run, paperID string) *v1.ReviewSet {
	set := &v1.ReviewSet{
		Id:       store.NewID(store.ReviewSetID),
		Recorded: timestamppb.New(recordedAt),
		TopicId:  r.GetTopicId(),
		RunId:    r.GetId(),
		PaperId:  paperID,
		ReviewItems: []*v1.ReviewItem{
			{Key: `["reading","disjoint"]`, Kind: "reading", Selected: true, Mandatory: true, Seconds: 30, Summary: "The lots are disjoint", EvidenceKeys: []string{"counts"}, Covers: []*v1.ReviewItem_Claim{{RowKey: "batch/1", Field: "label"}}},
		},
	}
	if paperID == "" {
		set.ReviewItems = []*v1.ReviewItem{{Key: `["rule","net"]`, Kind: "rule", Tier: "hard", Seconds: 10, Summary: "net = tested - successes"}}
	}
	return set
}

// reviewSetHeld holds the paper's review set, and drafts it again.
func reviewSetHeld(sc *scene) {
	reviewSetDrafted(sc)
	sc.must(createReviewSet(sc), "create the review set")
	sc.rn.heldReviewSet = proto.Clone(sc.rn.reviewSet).(*v1.ReviewSet)
	reviewSetDrafted(sc)
}

// runWide drafts the run-wide review set.
func runWide(sc *scene) { sc.rn.reviewSet = newReviewSet(sc.rn.heldRun, "") }

// runCompleted holds the run-wide review set and the run's seal, which
// complete the run.
func runCompleted(sc *scene) {
	set := newReviewSet(sc.rn.heldRun, "")
	sc.must(sc.runs.CompleteRun(sc.ctx, proto.Clone(set).(*v1.ReviewSet), sealOf(sc, sc.rn.heldRun, set)), "complete the run")
	sc.rn.others = append(sc.rn.others, set)
}

// runWideOfDraftedRun drafts the run-wide review set of the drafted run.
func runWideOfDraftedRun(sc *scene) { sc.rn.reviewSet = newReviewSet(sc.rn.run, "") }

// sealOf is the institution's seal over the run as the store holds it, and
// set, signed with a key made for it.
func sealOf(sc *scene, run *v1.Run, set *v1.ReviewSet) *v1.Seal {
	sc.t.Helper()
	topic, id := run.GetTopicId(), run.GetId()
	// A run the store does not hold lists as empty, whichever list is asked.
	results, err := sc.runs.ListResults(sc.ctx, topic, id, "")
	sc.must(err, "list the results to seal")
	vocabularies, err := sc.runs.ListVocabularies(sc.ctx, topic, id, "")
	sc.must(err, "list the vocabularies to seal")
	sets, err := sc.runs.ListReviewSets(sc.ctx, topic, id, "")
	sc.must(err, "list the review sets to seal")
	content, err := store.RunSealSet(run, results, vocabularies, append(sets, set))
	sc.must(err, "name what the seal commits to")
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sc.must(err, "generate the institution key")
	seal, err := signing.Seal(key, RPID, content, recordedAt)
	sc.must(err, "seal the run")
	return seal
}

// sealDrafted seals the held, or else the drafted, run as the store holds it
// now with the review set drafted.
func sealDrafted(sc *scene) {
	run := sc.rn.heldRun
	if run == nil {
		run = sc.rn.run
	}
	sc.rn.seal = sealOf(sc, run, sc.rn.reviewSet)
}

func noSeal(sc *scene) { sc.rn.seal = &v1.Seal{} }

// sealOmitsResult is a seal over the run without the result it holds.
func sealOmitsResult(sc *scene) {
	content, err := store.RunSealSet(sc.rn.heldRun, nil, nil, []*v1.ReviewSet{sc.rn.reviewSet})
	sc.must(err, "name what the seal commits to")
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sc.must(err, "generate the institution key")
	sc.rn.seal, err = signing.Seal(key, RPID, content, recordedAt)
	sc.must(err, "seal the run")
}

// sealNamesAResultTheRunLacks is a seal over the run and a result it does not
// hold.
func sealNamesAResultTheRunLacks(sc *scene) {
	result := newResult(sc.rn.heldRun, sc.rn.heldRun.GetPapers()[0].GetPaperId())
	content, err := store.RunSealSet(sc.rn.heldRun, []*v1.Result{result}, nil, []*v1.ReviewSet{sc.rn.reviewSet})
	sc.must(err, "name what the seal commits to")
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	sc.must(err, "generate the institution key")
	sc.rn.seal, err = signing.Seal(key, RPID, content, recordedAt)
	sc.must(err, "seal the run")
}

func sealUnderAnotherSpec(sc *scene) { sc.rn.seal.Interpretation.Spec = "metacensus.sig/0" }

func sealOfAnotherContentType(sc *scene) { sc.rn.seal.Interpretation.ContentType = "metacensus.v1.Run" }

// sealOfChangedResult changes the result the held seal was taken over, in the
// seal's entry for it.
func sealOfChangedResult(sc *scene) {
	entries := sc.rn.seal.GetContent().GetEntries()
	for _, e := range entries {
		if e.GetId() == sc.rn.heldResult.GetId() {
			e.Sha256 = digest("0")
		}
	}
}

func runIsSealed(sc *scene) {
	sc.t.Helper()
	sc.must(getHeldRun(sc), "read the run back")
	want := proto.Clone(sc.rn.heldRun).(*v1.Run)
	want.Seal = sc.rn.seal
	assertRecord(sc, sc.got, want)
}

func runIsUnsealed(sc *scene) {
	sc.t.Helper()
	sc.must(getHeldRun(sc), "read the run back")
	gotHeldRun(sc)
	if sc.got.(*v1.Run).GetSeal() != nil {
		sc.t.Error("the run is sealed after a refused CompleteRun")
	}
}

func sameReviewSetID(sc *scene) { sc.rn.reviewSet.Id = sc.rn.heldReviewSet.GetId() }

func completeRun(sc *scene) error {
	return sc.runs.CompleteRun(sc.ctx, proto.Clone(sc.rn.reviewSet).(*v1.ReviewSet), sc.rn.seal)
}

func createReviewSet(sc *scene) error {
	return sc.runs.CreateReviewSet(sc.ctx, proto.Clone(sc.rn.reviewSet).(*v1.ReviewSet))
}

func listReviewSets(paperID string) func(*scene) error {
	return func(sc *scene) error {
		list, err := sc.runs.ListReviewSets(sc.ctx, sc.rn.topicID, sc.rn.heldRun.GetId(), paperID)
		sc.gotList = messages(list)
		return err
	}
}

func reviewSetReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(listReviewSets("")(sc), "list the review sets")
	assertInOrder(sc, sc.gotList, sc.rn.reviewSet)
}

// listedSets holds the run's review sets to exactly what want names, in
// creation order.
func listedSets(want func(*runScene) []proto.Message) step {
	return func(sc *scene) {
		sc.t.Helper()
		sc.must(listReviewSets("")(sc), "list the review sets")
		assertInOrder(sc, sc.gotList, want(&sc.rn)...)
	}
}

// judgmentDrafted is a member's correction of an item of the run; a second
// draft is the same member's second thought on the same item.
func judgmentDrafted(sc *scene) {
	userID, itemKey := store.NewID(store.UserID), `["reading","disjoint"]`
	if held := sc.rn.heldJudgment; held != nil {
		userID, itemKey = held.GetUserId(), held.GetItemKey()
	}
	sc.rn.judgment = newJudgment(sc.rn.run, userID, itemKey, v1.Provenance_Corrected)
}

func newJudgment(r *v1.Run, userID, itemKey string, act v1.Provenance_Act) *v1.Judgment {
	j := &v1.Judgment{
		Id:            store.NewID(store.JudgmentID),
		Recorded:      timestamppb.New(recordedAt),
		TopicId:       r.GetTopicId(),
		RunId:         r.GetId(),
		UserId:        userID,
		ItemKey:       itemKey,
		ContentSha256: digest("9"),
		Acts:          []*v1.Provenance{{Producer: &v1.Producer{UserId: userID}, Act: act, Method: "read", Time: timestamppb.New(recordedAt), Note: "the paper says so"}},
	}
	if act == v1.Provenance_Corrected {
		j.Corrected = []*v1.Value{{Kind: v1.Value_Missing, Missing: "not_reported"}}
	}
	return j
}

func judgmentHeld(sc *scene) {
	judgmentDrafted(sc)
	sc.must(createJudgment(sc), "create the judgment")
	sc.rn.heldJudgment = proto.Clone(sc.rn.judgment).(*v1.Judgment)
}

// othersJudged holds the held member's judgment of another item, then another
// member's of the held item.
func othersJudged(sc *scene) {
	held := sc.rn.heldJudgment
	for _, j := range []*v1.Judgment{
		newJudgment(sc.rn.heldRun, held.GetUserId(), `["rule","net"]`, v1.Provenance_Confirmed),
		newJudgment(sc.rn.heldRun, store.NewID(store.UserID), held.GetItemKey(), v1.Provenance_Rejected),
	} {
		sc.must(sc.runs.CreateJudgment(sc.ctx, proto.Clone(j).(*v1.Judgment)), "create another judgment")
		sc.rn.others = append(sc.rn.others, j)
	}
}

func sameJudgmentID(sc *scene) { sc.rn.judgment.Id = sc.rn.heldJudgment.GetId() }

func createJudgment(sc *scene) error {
	return sc.runs.CreateJudgment(sc.ctx, proto.Clone(sc.rn.judgment).(*v1.Judgment))
}

func listJudgments(userID, itemKey string) func(*scene) error {
	return func(sc *scene) error {
		list, err := sc.runs.ListJudgments(sc.ctx, sc.rn.topicID, sc.rn.run.GetId(), userID, itemKey)
		sc.gotList = messages(list)
		return err
	}
}

func judgmentReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(listJudgments("", "")(sc), "list the judgments")
	assertInOrder(sc, sc.gotList, sc.rn.judgment)
}

func listedJudgments(want func(*runScene) []proto.Message) step {
	return func(sc *scene) {
		sc.t.Helper()
		sc.must(listJudgments("", "")(sc), "list the judgments")
		assertInOrder(sc, sc.gotList, want(&sc.rn)...)
	}
}
