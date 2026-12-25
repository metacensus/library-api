package storetest

import (
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

const (
	setQuestionPaperFilterPromise  = "SetQuestionPaperFilter moves a question onto a paper filter's revision: its paper_filter becomes revision and its paper_ids paperIDs, in their order."
	setQuestionPaperFilterRefusals = "NotFound if the topic holds no such question. Submitted if any member has submitted their review of it; a refusal stores nothing."
	listAnswersOffThePapers        = "an answer on a paper none of the question's paper_ids name is kept and not read."
	setGradeStampsTheMove          = "It sets paper_filter on record itself, which the caller answers, to the question's paper_filter as the question reads in the same step as the grade's write, whatever the caller set"
)

var setQuestionPaperFilterCases = []storeCase{
	{
		name:    "its revision and papers, in the order given",
		promise: setQuestionPaperFilterPromise,
		given:   []step{questionHeld, holding(ana)},
		call:    movedTo(1, 0),
		then:    []step{questionIsMoved(1, 0), holdersAre(ana)},
	},
	{
		name:    "a second move replaces the first",
		promise: setQuestionPaperFilterPromise,
		given:   []step{questionHeld, moved(0)},
		call:    movedTo(1),
		then:    []step{questionIsMoved(1)},
	},
	{
		name:    "a holder who has graded without submitting",
		promise: setQuestionPaperFilterPromise,
		given:   []step{questionHeld, holding(ana), grading(ana, "A", "because")},
		call:    movedTo(0),
		then:    []step{questionIsMoved(0)},
	},
	{
		name:    "every answer stays stored, and reads again once its paper is kept",
		promise: "Every answer stays stored.",
		given:   []step{questionHeld, holding(ana), answering(ana, 0, critDesign, "high", "r"), answering(ana, 1, critDesign, "low", "r"), moved(0)},
		call:    movedTo(0, 1),
		then:    []step{listsAs(ana), listed, listedPapersAre(0, 1)},
	},
	{
		name:    "returns the question as written",
		promise: "It returns the question as written, as GetQuestion returns it, read in the same step as the move.",
		given:   []step{questionHeld, holding(ana)},
		call:    movedTo(1, 0),
		then:    []step{movedQuestionReadsAsReturned},
	},
	{
		name:    "an unknown question",
		promise: setQuestionPaperFilterRefusals,
		given:   []step{questionHeld, func(sc *scene) { sc.rv.heldQuestion.Id = store.NewID(store.QuestionID) }},
		call:    movedTo(0),
		want:    store.NotFound,
	},
	{
		name:    "a question of another topic",
		promise: setQuestionPaperFilterRefusals,
		given:   []step{questionHeld, func(sc *scene) { sc.rv.topic = store.NewID(store.TopicID) }},
		call:    movedTo(0),
		want:    store.NotFound,
	},
	{
		name:    "a holder who has submitted",
		promise: setQuestionPaperFilterRefusals,
		given:   []step{questionHeld, holding(ana), holding(ben), submitting(ana)},
		call:    movedTo(0),
		want:    store.Submitted,
		then:    []step{questionIsNotMoved},
	},
}

var setGradeMovedCases = []storeCase{
	{
		name:    "a grade written after a move carries the moved revision",
		promise: setGradeStampsTheMove,
		given:   []step{questionHeld, holding(ana), moved(0), gradeDrafted(ana, "A", "because", false), gradeOnTheLastMove, moved(0, 1)},
		call:    setGradeKeepingTheRecord,
		then:    []step{gradeOnTheLastMove, passedGradeIsStamped, gradeReadsBack},
	},
}

var listAnswersMovedCases = []storeCase{
	{
		name:    "an answer on a paper the question no longer rests on",
		promise: listAnswersOffThePapers,
		given:   []step{questionHeld, holding(ana), answering(ana, 0, critDesign, "high", "r"), answering(ana, 1, critDesign, "low", "r"), moved(1), listsAs(ana)},
		call:    listAnswers,
		then:    []step{listedPapersAre(1)},
	},
}

// movedTo moves the held question onto a fresh paper filter revision that
// keeps the papers at papers, in their order.
func movedTo(papers ...int) func(*scene) error {
	return func(sc *scene) error {
		rv := &sc.rv
		rv.revision = &v1.PaperFilterRevision{PaperFilterId: store.NewID(store.PaperFilterID), Revision: 1}
		var ids []string
		for _, i := range papers {
			ids = append(ids, rv.papers[i])
		}
		q, err := sc.rs.SetQuestionPaperFilter(sc.ctx, rv.topic, rv.heldQuestion.GetId(), rv.revision, ids)
		sc.got = q
		return err
	}
}

func moved(papers ...int) step {
	return func(sc *scene) { sc.must(movedTo(papers...)(sc), "move the question") }
}

func listed(sc *scene) { sc.must(listAnswers(sc), "list the answers") }

// questionIsMoved reads the question back on the last move's revision, resting
// on the papers at papers.
func questionIsMoved(papers ...int) step {
	return func(sc *scene) {
		sc.t.Helper()
		sc.must(getHeldQuestion(sc), "read the question back")
		q := sc.got.(*v1.Question)
		var ids []string
		for _, i := range papers {
			ids = append(ids, sc.rv.papers[i])
		}
		want := unclaimed(sc.rv.heldQuestion)
		want.PaperFilter, want.PaperIds = sc.rv.revision, ids
		q.Holders = nil
		assertRecord(sc, q, want)
	}
}

// movedQuestionReadsAsReturned reads the question back as the move returned
// it.
func movedQuestionReadsAsReturned(sc *scene) {
	sc.t.Helper()
	returned := sc.got
	sc.must(getHeldQuestion(sc), "read the question back")
	assertRecord(sc, returned, sc.got)
}

// setGradeKeepingTheRecord is setGrade, keeping the record it passes as got.
func setGradeKeepingTheRecord(sc *scene) error {
	record := proto.Clone(sc.rv.grade).(*v1.Grade)
	sc.got = record
	return sc.rs.SetGrade(sc.ctx, record)
}

// passedGradeIsStamped holds the record passed to SetGrade to the drafted
// grade's paper_filter.
func passedGradeIsStamped(sc *scene) {
	sc.t.Helper()
	if got := sc.got.(*v1.Grade).GetPaperFilter(); !proto.Equal(got, sc.rv.grade.GetPaperFilter()) {
		sc.t.Fatalf("the passed record's paper_filter is %v, want %v\n  promise: %s", got, sc.rv.grade.GetPaperFilter(), sc.c.promise)
	}
}

// gradeOnTheLastMove sets the drafted grade's paper_filter to the last move's
// revision.
func gradeOnTheLastMove(sc *scene) { sc.rv.grade.PaperFilter = sc.rv.revision }

func questionIsNotMoved(sc *scene) {
	sc.t.Helper()
	sc.must(getHeldQuestion(sc), "read the question back")
	q := sc.got.(*v1.Question)
	q.Holders = nil
	assertRecord(sc, q, unclaimed(sc.rv.heldQuestion))
}
