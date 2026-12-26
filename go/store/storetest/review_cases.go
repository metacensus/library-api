package storetest

import (
	"slices"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// who is one of the three members a review case has at hand.
type who int

const (
	ana who = iota
	ben
	cai
)

// crit is one of the fixture methodology's criteria.
type crit int

const (
	// critDesign is a Paper criterion, required, with a Required reason.
	critDesign crit = iota

	// critNotes is a Paper criterion, optional, with an Optional reason.
	critNotes

	// critOverall is a Question criterion, optional, with no reason asked.
	critOverall
)

// onTheQuestion addresses a Question criterion's answers.
const onTheQuestion = -1

var submittedAt = recordedAt.Add(time.Minute)

// reviewScene is what a RunReviews case drafts and what earlier steps stored.
type reviewScene struct {
	topic  string
	users  [3]string
	papers [2]string
	crits  [3]string
	scales struct{ judgement, grade string }

	methodology, heldMethodology *v1.Methodology
	question, heldQuestion       *v1.Question
	hold                         *v1.Hold
	answer                       *v1.Answer
	grade                        *v1.Grade

	// What the list calls under test read as, and narrow by.
	caller      who
	paperFilter string
	userFilter  string

	// Whether the steps address the second question.
	onSecond bool

	// The paper filter revision the last move set.
	revision *v1.PaperFilterRevision

	// The topic a list reads under, where not the question's own.
	readTopic string

	// The second record a case lists beside the held one.
	second proto.Message

	clock int
}

func (rv *reviewScene) readsUnder() string {
	if rv.readTopic != "" {
		return rv.readTopic
	}
	return rv.topic
}

// qid is the question the steps address: the held one, or the second once a
// case moves onto it.
func (rv *reviewScene) qid() string {
	if rv.onSecond {
		return rv.second.(*v1.Question).GetId()
	}
	return rv.heldQuestion.GetId()
}

// tick is a recorded later than every one before it, so a replacement reads
// back as itself.
func (rv *reviewScene) tick() *timestamppb.Timestamp {
	rv.clock++
	return timestamppb.New(recordedAt.Add(time.Duration(rv.clock) * time.Second))
}

func (rv *reviewScene) paper(i int) string {
	if i == onTheQuestion {
		return ""
	}
	return rv.papers[i]
}

var createMethodologyCases = []storeCase{
	{
		name:    "persists a new methodology version",
		promise: "CreateMethodology persists a new methodology version",
		given:   []step{reviewDrafted},
		call:    createMethodology,
		then:    []step{methodologyReadsBack},
	},
	{
		name:    "an id of another kind",
		promise: "InvalidContent if the id is not a methodology id",
		given:   []step{reviewDrafted, methodologyOfAnotherIDKind},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "no grade criterion",
		promise: "if it has no grade criterion",
		given:   []step{reviewDrafted, methodologyWithoutGrade},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a group's criterion names an unknown scale",
		promise: "if a criterion names a scale it does not hold",
		given:   []step{reviewDrafted, designOnUnknownScale},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "the grade criterion names an unknown scale",
		promise: "if a criterion names a scale it does not hold",
		given:   []step{reviewDrafted, gradeOnUnknownScale},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a Paper group follows a Question group",
		promise: "if a Paper group follows a Question group",
		given:   []step{reviewDrafted, paperGroupAfterQuestionGroup},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a group's scope is Unspecified",
		promise: "if a group's scope or a criterion's reason is Unspecified",
		given:   []step{reviewDrafted, groupWithoutScope},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a criterion's reason is Unspecified",
		promise: "if a group's scope or a criterion's reason is Unspecified",
		given:   []step{reviewDrafted, designWithoutReason},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "the grade criterion's reason is Unspecified",
		promise: "if a group's scope or a criterion's reason is Unspecified",
		given:   []step{reviewDrafted, gradeWithoutReason},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "strength_scale_id names no scale",
		promise: "if strength_scale_id is set and names no scale",
		given:   []step{reviewDrafted, strengthOnUnknownScale},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "strength_scale_id names a scale",
		promise: "if strength_scale_id is set and names no scale",
		given:   []step{reviewDrafted, strengthOnJudgement},
		call:    createMethodology,
		then:    []step{methodologyReadsBack},
	},
	{
		name:    "a scale id of another kind",
		promise: "if a scale, group or criterion id is not of its kind or is held twice",
		given:   []step{reviewDrafted, scaleOfAnotherIDKind},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a group id of another kind",
		promise: "if a scale, group or criterion id is not of its kind or is held twice",
		given:   []step{reviewDrafted, groupOfAnotherIDKind},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a criterion id of another kind",
		promise: "if a scale, group or criterion id is not of its kind or is held twice",
		given:   []step{reviewDrafted, criterionOfAnotherIDKind},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "the grade criterion's id of another kind",
		promise: "if a scale, group or criterion id is not of its kind or is held twice",
		given:   []step{reviewDrafted, gradeOfAnotherIDKind},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a scale id held twice",
		promise: "if a scale, group or criterion id is not of its kind or is held twice",
		given:   []step{reviewDrafted, scaleIDHeldTwice},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a group id held twice",
		promise: "if a scale, group or criterion id is not of its kind or is held twice",
		given:   []step{reviewDrafted, groupIDHeldTwice},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a criterion id held twice",
		promise: "if a scale, group or criterion id is not of its kind or is held twice",
		given:   []step{reviewDrafted, criterionIDHeldTwice},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "the grade criterion's id held by a group's criterion",
		promise: "if a scale, group or criterion id is not of its kind or is held twice",
		given:   []step{reviewDrafted, gradeIDHeldByDesign},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a scale with no option",
		promise: "if a scale holds no option or more than one not applicable",
		given:   []step{reviewDrafted, scaleWithoutOptions},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a scale with two not applicable options",
		promise: "if a scale holds no option or more than one not applicable",
		given:   []step{reviewDrafted, scaleWithTwoNotApplicable},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "a group with no criterion",
		promise: "or if a group holds no criterion.",
		given:   []step{reviewDrafted, groupWithoutCriteria},
		call:    createMethodology,
		want:    store.InvalidContent,
	},
	{
		name:    "id collision",
		promise: "AlreadyExists on id collision.",
		given:   []step{reviewDrafted, methodologyHeld, methodologyRenamed},
		call:    createMethodology,
		want:    store.AlreadyExists,
		then:    []step{heldMethodologyReadsBack},
	},
}

var getMethodologyCases = []storeCase{
	{
		name:    "returns the methodology as written",
		promise: "GetMethodology returns one methodology by id.",
		given:   []step{reviewDrafted, methodologyHeld},
		call:    getHeldMethodology,
		then:    []step{gotHeldMethodology},
	},
	{
		name:    "an unknown id",
		promise: "NotFound if absent.",
		given:   []step{reviewDrafted},
		call:    getMethodology,
		want:    store.NotFound,
	},
}

var listMethodologiesCases = []storeCase{
	{
		name:    "returns every methodology in creation order",
		promise: "ListMethodologies returns every methodology, in creation order.",
		given:   []step{reviewDrafted, methodologyHeld, secondMethodologyHeld},
		call:    listMethodologies,
		then:    []step{listedMethodologiesAreHeldInOrder},
	},
}

var createQuestionCases = []storeCase{
	{
		name:    "persists a question",
		promise: "CreateQuestion persists a question",
		given:   []step{reviewDrafted, methodologyHeld},
		call:    createQuestion,
		then:    []step{questionReadsBackUnclaimed},
	},
	{
		name:    "holders are never stored",
		promise: "derived on read and never stored",
		given:   []step{reviewDrafted, methodologyHeld, questionWithHolders},
		call:    createQuestion,
		then:    []step{questionReadsBackUnclaimed},
	},
	{
		name:    "an id of another kind",
		promise: "InvalidContent if the id is not a question id",
		given:   []step{reviewDrafted, methodologyHeld, questionOfAnotherIDKind},
		call:    createQuestion,
		want:    store.InvalidContent,
	},
	{
		name:    "an unknown methodology",
		promise: "or methodology_id names no methodology.",
		given:   []step{reviewDrafted, questionOfUnknownMethodology},
		call:    createQuestion,
		want:    store.InvalidContent,
	},
	{
		name:    "id collision",
		promise: "AlreadyExists on id collision.",
		given:   []step{questionHeld, questionOfAnotherTopic},
		call:    createQuestion,
		want:    store.AlreadyExists,
		then:    []step{heldQuestionReadsBackUnclaimed},
	},
}

var getQuestionCases = []storeCase{
	{
		name:    "returns the question as written, unclaimed",
		promise: "GetQuestion returns one question of a topic with its holders",
		given:   []step{questionHeld},
		call:    getHeldQuestion,
		then:    []step{gotHeldQuestionUnclaimed},
	},
	{
		name:    "an unknown question",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld},
		call:    getUnknownQuestion,
		want:    store.NotFound,
	},
	{
		name:    "a question of another topic",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld},
		call:    getQuestionOfAnotherTopic,
		want:    store.NotFound,
	},
	{
		name:    "one hold makes one holder",
		promise: "the holds whose held is true",
		given:   []step{questionHeld, holding(ana)},
		call:    getHeldQuestion,
		then:    []step{holdersAre(ana)},
	},
	{
		name:    "holders are oldest first by first hold, and rejoining keeps the place",
		promise: "oldest first by each member's first write with held true",
		given:   []step{questionHeld, holding(ana), holding(ben), leaving(ana), holding(ana), holding(cai)},
		call:    getHeldQuestion,
		then:    []step{holdersAre(ana, ben, cai)},
	},
	{
		name:    "a holder's submitted is the submission of their grade",
		promise: "each with submitted filled from that member's grade",
		given:   []step{questionHeld, holding(ana), holding(ben), submitting(ana)},
		call:    getHeldQuestion,
		then:    []step{holderSubmittedAsGraded(ana), holderNotSubmitted(ben)},
	},
	{
		name:    "a member who left is no holder",
		promise: "the holds whose held is true",
		given:   []step{questionHeld, holding(ana), holding(ben), leaving(ben)},
		call:    getHeldQuestion,
		then:    []step{holdersAre(ana)},
	},
	{
		name:    "with every hold gone there is no holder",
		promise: "the holds whose held is true",
		given:   []step{questionHeld, holding(ana), leaving(ana)},
		call:    getHeldQuestion,
		then:    []step{holdersAre()},
	},
}

var listQuestionsCases = []storeCase{
	{
		name:    "returns the topic's questions in creation order, as GetQuestion returns them",
		promise: "ListQuestions returns every question of a topic in creation order, each as GetQuestion returns it.",
		given:   []step{questionHeld, secondQuestionHeld, questionOfAnotherTopicHeld, holding(ana)},
		call:    listQuestions,
		then:    []step{listedQuestionsAreHeldInOrder},
	},
	{
		name:    "a topic with none",
		promise: "ListQuestions returns every question of a topic in creation order, each as GetQuestion returns it.",
		given:   []step{questionHeld},
		call:    listQuestionsOfAnotherTopic,
		then:    []step{listedNothing},
	},
}

var setHoldCases = []storeCase{
	{
		name:    "sets the first hold",
		promise: "SetHold replaces the live hold for (question_id, user_id), or sets the first",
		given:   []step{questionHeld, holdDrafted(ana, true)},
		call:    setHold,
		then:    []step{holdReadsBack},
	},
	{
		name:    "replaces the hold and never adds",
		promise: "SetHold replaces the live hold for (question_id, user_id), or sets the first",
		given:   []step{questionHeld, holding(ana), holdDrafted(ana, true)},
		call:    setHold,
		then:    []step{holdReadsBack, holdersAre(ana)},
	},
	{
		name:    "leaving keeps the member's answers and grade, and rejoining finds them",
		promise: "Leaving keeps the member's answers and grade, which rejoining finds again.",
		given:   []step{questionHeld, holding(ana), answering(ana, 0, critDesign, "high", "r"), grading(ana, "B", "r"), leaving(ana), holdDrafted(ana, true)},
		call:    setHold,
		then:    []step{ownAnswersAre(ana, 1), ownGradeIs(ana, "B")},
	},
	{
		name:    "a leave from a member with no hold stores nothing, so holders come in the order of their first hold",
		promise: "A write with held false from a member with no hold stores nothing.",
		given:   []step{questionHeld, leaving(ben), holding(ana), holding(ben)},
		call:    getHeldQuestion,
		then:    []step{holdersAre(ana, ben)},
	},
	{
		name:    "a hold carrying submitted reads as not submitted",
		promise: "Hold.submitted is ignored on write",
		given:   []step{questionHeld, holdDrafted(ana, true), holdCarriesSubmitted},
		call:    setHold,
		then:    []step{holderNotSubmitted(ana)},
	},
	{
		name:    "an unknown question",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld, holdDrafted(ana, true), holdOfUnknownQuestion},
		call:    setHold,
		want:    store.NotFound,
	},
	{
		name:    "under another topic",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld, holdDrafted(ana, true), holdOfAnotherTopic},
		call:    setHold,
		want:    store.NotFound,
	},
	{
		name:    "a member who has submitted leaves",
		promise: "Submitted if the member has submitted and sets held false.",
		given:   []step{questionHeld, holding(ana), submitting(ana), holdDrafted(ana, false)},
		call:    setHold,
		want:    store.Submitted,
		then:    []step{holdersAre(ana)},
	},
}

var setAnswerCases = []storeCase{
	{
		name:    "sets the first answer",
		promise: "SetAnswer replaces the live answer for (question_id, paper_id, criterion_id, user_id), or sets the first.",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because")},
		call:    setAnswer,
		then:    []step{answerReadsBack},
	},
	{
		name:    "replaces the answer and never adds",
		promise: "SetAnswer replaces the live answer for (question_id, paper_id, criterion_id, user_id), or sets the first.",
		given:   []step{questionHeld, holding(ana), answering(ana, 0, critDesign, "high", "because"), answerDrafted(ana, 0, critDesign, "low", "on reflection")},
		call:    setAnswer,
		then:    []step{answerReadsBack, ownAnswersAre(ana, 1)},
	},
	{
		name:    "another paper's answer to the same criterion is its own",
		promise: "SetAnswer replaces the live answer for (question_id, paper_id, criterion_id, user_id), or sets the first.",
		given:   []step{questionHeld, holding(ana), answering(ana, 0, critDesign, "high", "because"), answerDrafted(ana, 1, critDesign, "low", "because")},
		call:    setAnswer,
		then:    []step{answerReadsBack, ownAnswersAre(ana, 2)},
	},
	{
		name:    "another member's answer to the same criterion is its own",
		promise: "SetAnswer replaces the live answer for (question_id, paper_id, criterion_id, user_id), or sets the first.",
		given:   []step{questionHeld, holding(ana), holding(ben), answering(ana, 0, critDesign, "high", "because"), answerDrafted(ben, 0, critDesign, "low", "because")},
		call:    setAnswer,
		then:    []step{ownAnswersAre(ana, 1), ownAnswersAre(ben, 1)},
	},
	{
		name:    "a blank answer",
		promise: "A blank value is an answer.",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "", "")},
		call:    setAnswer,
		then:    []step{answerReadsBack},
	},
	{
		name:    "a blank answer replaces a value",
		promise: "A blank value is an answer.",
		given:   []step{questionHeld, holding(ana), answering(ana, 0, critDesign, "high", "because"), answerDrafted(ana, 0, critDesign, "", "")},
		call:    setAnswer,
		then:    []step{answerReadsBack, ownAnswersAre(ana, 1)},
	},
	{
		name:    "an answer to a Question criterion",
		promise: "SetAnswer replaces the live answer for (question_id, paper_id, criterion_id, user_id), or sets the first.",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, onTheQuestion, critOverall, "low", "")},
		call:    setAnswer,
		then:    []step{answerReadsBack},
	},
	{
		name:    "an anchor whose act names the user",
		promise: "has a producer whose user_id is not the user.",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana)},
		call:    setAnswer,
		then:    []step{answerReadsBack},
	},
	{
		name:    "a criterion that is the methodology's grade criterion",
		promise: "if criterion_id is none of its methodology's groups' criteria",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, onTheQuestion, critOverall, "A", ""), answerOfGradeCriterion},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an invalid answer leaves the live answer as it was",
		promise: "A refusal stores nothing and leaves the live answer as it was.",
		given:   []step{questionHeld, holding(ana), answering(ana, 0, critDesign, "high", "r"), answerDrafted(ana, 0, critDesign, "unheard-of", "r")},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswerIs(ana, 0, critDesign, "high")},
	},
	{
		name:    "an answer with an omitted reason leaves the live answer as it was",
		promise: "A refusal stores nothing and leaves the live answer as it was.",
		given:   []step{questionHeld, holding(ana), answering(ana, onTheQuestion, critOverall, "low", ""), answerDrafted(ana, onTheQuestion, critOverall, "high", "because")},
		call:    setAnswer,
		want:    store.ReasonOmitted,
		then:    []step{ownAnswerIs(ana, onTheQuestion, critOverall, "low")},
	},
	{
		name:    "an unknown question",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), answerOfUnknownQuestion},
		call:    setAnswer,
		want:    store.NotFound,
	},
	{
		name:    "under another topic",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), answerOfAnotherTopic},
		call:    setAnswer,
		want:    store.NotFound,
	},
	{
		name:    "the user never held the question",
		promise: "NotHolder if the user does not hold it",
		given:   []step{questionHeld, answerDrafted(ana, 0, critDesign, "high", "because")},
		call:    setAnswer,
		want:    store.NotHolder,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "the user left the question",
		promise: "NotHolder if the user does not hold it",
		given:   []step{questionHeld, holding(ana), leaving(ana), answerDrafted(ana, 0, critDesign, "high", "because")},
		call:    setAnswer,
		want:    store.NotHolder,
		then:    []step{holding(ana), ownAnswersAre(ana, 0)},
	},
	{
		name:    "the user has submitted",
		promise: "Submitted if the user has submitted",
		given:   []step{questionHeld, holding(ana), submitting(ana), answerDrafted(ana, 0, critDesign, "low", "because")},
		call:    setAnswer,
		want:    store.Submitted,
		then:    []step{ownAnswerIs(ana, 0, critDesign, "high")},
	},
	{
		name:    "not holding is refused before an invalid answer",
		promise: "each before any refusal of the answer's content",
		given:   []step{questionHeld, answerDrafted(ana, 0, critDesign, "unheard-of", "because")},
		call:    setAnswer,
		want:    store.NotHolder,
		then:    []step{holding(ana), ownAnswersAre(ana, 0)},
	},
	{
		name:    "having submitted is refused before an invalid answer",
		promise: "each before any refusal of the answer's content",
		given:   []step{questionHeld, holding(ana), submitting(ana), answerDrafted(ana, 0, critDesign, "unheard-of", "because")},
		call:    setAnswer,
		want:    store.Submitted,
	},
	{
		name:    "a paper the question does not rest on",
		promise: "InvalidContent if paper_id is none of the question's paper_ids",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), answerOfUnknownPaper},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "a criterion the methodology does not hold",
		promise: "if criterion_id is none of its methodology's groups' criteria",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), answerOfUnknownCriterion},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "a paper set on a Question criterion",
		promise: "if paper_id is set on a Question-scope criterion or empty on a Paper-scope one",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critOverall, "low", "")},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "no paper on a Paper criterion",
		promise: "if paper_id is set on a Question-scope criterion or empty on a Paper-scope one",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, onTheQuestion, critDesign, "high", "because")},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "a value not on the criterion's scale",
		promise: "if a value is set and is no value of the criterion's scale",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "A", "because")},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "a reason where the criterion asks none",
		promise: "ReasonOmitted if reason is set where the criterion's reason is Omitted.",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, onTheQuestion, critOverall, "low", "because")},
		call:    setAnswer,
		want:    store.ReasonOmitted,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an anchor locating nothing",
		promise: "sets none of page, quads and exact",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Page, a.Exact = 0, "" })},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an anchor with both a page and quads",
		promise: "sets both page and quads",
		given: []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) {
			a.Quads = []*v1.Anchor_Quad{{Page: 1, Centipoints: make([]int32, 8)}}
			a.PublicationFileId = store.NewID(store.PublicationFileID)
		})},
		call: setAnswer,
		want: store.InvalidContent,
		then: []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an anchor with quads and no file",
		promise: "has quads with no publication_file_id or the file with no quads",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Page, a.Quads = 0, []*v1.Anchor_Quad{{Page: 1, Centipoints: make([]int32, 8)}} })},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an anchor with a file and no quads",
		promise: "has quads with no publication_file_id or the file with no quads",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.PublicationFileId = store.NewID(store.PublicationFileID) })},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an anchor with no act",
		promise: "carries no act",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts = nil })},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an anchor whose act is not Produced",
		promise: "for an act that is not Produced",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts[0].Act = v1.Provenance_Confirmed })},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an anchor with quads on a file, and no page",
		promise: "has quads with no publication_file_id or the file with no quads",
		given: []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) {
			a.Page, a.Exact = 0, ""
			a.Quads = []*v1.Anchor_Quad{{Page: 1, Centipoints: make([]int32, 8)}}
			a.PublicationFileId = store.NewID(store.PublicationFileID)
		})},
		call: setAnswer,
		then: []step{answerReadsBack},
	},
	{
		name:    "an anchor with a quad of two centipoints",
		promise: "has a quad whose centipoints are not eight",
		given: []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) {
			a.Page, a.Quads = 0, []*v1.Anchor_Quad{{Page: 1, Centipoints: []int32{1, 2}}}
			a.PublicationFileId = store.NewID(store.PublicationFileID)
		})},
		call: setAnswer,
		want: store.InvalidContent,
		then: []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an anchor with a quad of nine centipoints",
		promise: "has a quad whose centipoints are not eight",
		given: []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) {
			a.Page, a.Quads = 0, []*v1.Anchor_Quad{{Page: 1, Centipoints: make([]int32, 9)}}
			a.PublicationFileId = store.NewID(store.PublicationFileID)
		})},
		call: setAnswer,
		want: store.InvalidContent,
		then: []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an act with no time",
		promise: "has no time",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts[0].Time = nil })},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an act whose model has no provider",
		promise: "names a model without provider or name",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts[0].Producer.Model = &v1.Model{Name: "m"} })},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an act whose model has no name",
		promise: "names a model without provider or name",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts[0].Producer.Model = &v1.Model{Provider: "p"} })},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an act whose producer has a model and a tool",
		promise: "has a producer outside the four combinations of Producer",
		given: []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) {
			a.Acts[0].Producer.Model, a.Acts[0].Producer.Tool = &v1.Model{Provider: "p", Name: "m"}, "t"
		})},
		call: setAnswer,
		want: store.InvalidContent,
		then: []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an act whose producer has a user and a run",
		promise: "has a producer outside the four combinations of Producer",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts[0].Producer.RunId = "run" })},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "an act whose producer is the user with a model",
		promise: "has a producer outside the four combinations of Producer",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts[0].Producer.Model = &v1.Model{Provider: "p", Name: "m"} })},
		call:    setAnswer,
		then:    []step{answerReadsBack},
	},
	{
		name:    "an act whose producer is the user with a tool",
		promise: "has a producer outside the four combinations of Producer",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts[0].Producer.Tool = "t 1.0" })},
		call:    setAnswer,
		then:    []step{answerReadsBack},
	},
	{
		name:    "an act whose producer has a user and a role",
		promise: "has a producer outside the four combinations of Producer",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts[0].Producer.Role = "extractor" })},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
	{
		name:    "a non-holder with a malformed anchor",
		promise: "each before any refusal of the answer's content",
		given:   []step{questionHeld, answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts = nil })},
		call:    setAnswer,
		want:    store.NotHolder,
	},
	{
		name:    "an unknown question with a malformed anchor",
		promise: "each before any refusal of the answer's content",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), anchorShaped(func(a *v1.Anchor) { a.Acts = nil }), answerOfUnknownQuestion},
		call:    setAnswer,
		want:    store.NotFound,
	},
	{
		name:    "a submitted member with an act naming another user",
		promise: "each before any refusal of the answer's content",
		given:   []step{questionHeld, holding(ana), submitting(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ben)},
		call:    setAnswer,
		want:    store.Submitted,
	},
	{
		name:    "a non-holder with an unknown criterion",
		promise: "each before any refusal of the answer's content",
		given:   []step{questionHeld, answerDrafted(ana, 0, critDesign, "high", "because"), answerOfUnknownCriterion},
		call:    setAnswer,
		want:    store.NotHolder,
	},
	{
		name:    "a submitted member with an unknown criterion",
		promise: "each before any refusal of the answer's content",
		given:   []step{questionHeld, holding(ana), submitting(ana), answerDrafted(ana, 0, critDesign, "high", "because"), answerOfUnknownCriterion},
		call:    setAnswer,
		want:    store.Submitted,
	},
	{
		name:    "a submitted member with a reason where the criterion asks none",
		promise: "each before any refusal of the answer's content",
		given:   []step{questionHeld, holding(ana), submitting(ana), answerDrafted(ana, onTheQuestion, critOverall, "low", "because")},
		call:    setAnswer,
		want:    store.Submitted,
	},
	{
		name:    "a non-holder with a reason where the criterion asks none",
		promise: "each before any refusal of the answer's content",
		given:   []step{questionHeld, answerDrafted(ana, onTheQuestion, critOverall, "low", "because")},
		call:    setAnswer,
		want:    store.NotHolder,
	},
	{
		name:    "an anchor whose act names another user",
		promise: "has a producer whose user_id is not the user.",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ben)},
		call:    setAnswer,
		want:    store.InvalidContent,
		then:    []step{ownAnswersAre(ana, 0)},
	},
}

var listAnswersCases = []storeCase{
	{
		name:    "a caller holding an unsubmitted question of another topic reads every member's",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, holding(ana), holding(ben), answering(ana, 0, critDesign, "high", "r"), answering(ben, 0, critDesign, "low", "r"), questionOfAnotherTopicHeld, holdingTheOtherTopicsQuestion(cai), listsAs(cai)},
		call:    listAnswers,
		then:    []step{listedUsersAre(ana, ben)},
	},
	{
		name:    "pending on another question of the topic, the caller reads only their own, even once submitted here",
		promise: "a caller who holds an unsubmitted question of the topic reads only their own answers and grades on every question of it",
		given:   []step{questionHeld, secondQuestionHeld, onSecondQuestion, holding(ben), answering(ben, 0, critDesign, "low", "r"), holding(ana), submitting(ana), onFirstQuestion, holding(ana), onSecondQuestion, listsAs(ana)},
		call:    listAnswers,
		then:    []step{listedUsersAre(ana, ana)},
	},
	{
		name:    "once the pending review is submitted, the caller reads every member's on both questions",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, secondQuestionHeld, onSecondQuestion, holding(ben), answering(ben, 0, critDesign, "low", "r"), holding(ana), submitting(ana), onFirstQuestion, holding(ana), submitting(ana), onSecondQuestion, listsAs(ana)},
		call:    listAnswers,
		then:    []step{listedUsersAre(ben, ana, ana)},
	},
	{
		name:    "a holder who has not submitted reads only their own",
		promise: "a caller who holds an unsubmitted question of the topic reads only their own answers and grades on every question of it",
		given:   []step{questionHeld, holding(ana), holding(ben), answering(ana, 0, critDesign, "high", "r"), answering(ben, 0, critDesign, "low", "r"), listsAs(ana)},
		call:    listAnswers,
		then:    []step{listedUsersAre(ana)},
	},
	{
		name:    "a holder who has submitted reads every member's",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, holding(ana), holding(ben), answering(ben, 0, critDesign, "low", "r"), submitting(ana), listsAs(ana)},
		call:    listAnswers,
		then:    []step{listedUsersAre(ben, ana, ana)},
	},
	{
		name:    "a member who never held it reads every member's",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, holding(ana), holding(ben), answering(ana, 0, critDesign, "high", "r"), answering(ben, 0, critDesign, "low", "r"), listsAs(cai)},
		call:    listAnswers,
		then:    []step{listedUsersAre(ana, ben)},
	},
	{
		name:    "a leaver with answers and no submission reads every member's",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, holding(ana), holding(ben), answering(ana, 0, critDesign, "high", "r"), answering(ben, 0, critDesign, "low", "r"), leaving(ana), listsAs(ana)},
		call:    listAnswers,
		then:    []step{listedUsersAre(ana, ben)},
	},
	{
		name:    "a leaver holding another question of the topic reads only their own",
		promise: "a caller who holds an unsubmitted question of the topic reads only their own answers and grades on every question of it",
		given:   []step{questionHeld, secondQuestionHeld, holding(ana), holding(ben), answering(ana, 0, critDesign, "high", "r"), answering(ben, 0, critDesign, "low", "r"), leaving(ana), onSecondQuestion, holding(ana), onFirstQuestion, listsAs(ana)},
		call:    listAnswers,
		then:    []step{listedUsersAre(ana)},
	},
	{
		name:    "a leaver's answers are read by a member who does not hold it",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, holding(cai), answering(cai, 0, critDesign, "low", "r"), leaving(cai), listsAs(ben)},
		call:    listAnswers,
		then:    []step{listedUsersAre(cai)},
	},
	{
		name:    "narrowed by paper",
		promise: "paperID and userID narrow them; empty means no filter.",
		given:   []step{questionHeld, holding(ana), answering(ana, 0, critDesign, "high", "r"), answering(ana, 1, critDesign, "low", "r"), listsAs(ana), filteredByPaper(1)},
		call:    listAnswers,
		then:    []step{listedPapersAre(1)},
	},
	{
		name:    "narrowed by user",
		promise: "paperID and userID narrow them; empty means no filter.",
		given:   []step{questionHeld, holding(ana), holding(ben), answering(ana, 0, critDesign, "high", "r"), answering(ben, 0, critDesign, "low", "r"), listsAs(cai), filteredByUser(ben)},
		call:    listAnswers,
		then:    []step{listedUsersAre(ben)},
	},
	{
		name:    "in the order each was first set, a replacement keeping its place",
		promise: "in the order each was first set.",
		given:   []step{questionHeld, holding(ana), answering(ana, 0, critDesign, "high", "r"), answering(ana, 1, critDesign, "high", "r"), answering(ana, 0, critDesign, "low", "r"), listsAs(ana)},
		call:    listAnswers,
		then:    []step{listedPapersAre(0, 1)},
	},
	{
		name:    "returns the answers exactly as written",
		promise: "ListAnswers returns the answers callerID may read of a question",
		given:   []step{questionHeld, holding(ana), answerDrafted(ana, 0, critDesign, "high", "because"), anchoredBy(ana), answerSet, listsAs(ana)},
		call:    listAnswers,
		then:    []step{listedAnswerIsWritten},
	},
	{
		name:    "an unknown question",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld, listsAs(ana)},
		call:    listAnswersOfUnknownQuestion,
		want:    store.NotFound,
	},
	{
		name:    "under another topic",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld, listsAs(ana), underAnotherTopic},
		call:    listAnswers,
		want:    store.NotFound,
	},
}

var setGradeCases = []storeCase{
	{
		name:    "sets the first grade",
		promise: "SetGrade replaces the live grade for (question_id, user_id), or sets the first.",
		given:   []step{questionHeld, holding(ana), gradeDrafted(ana, "A", "because", false)},
		call:    setGrade,
		then:    []step{gradeReadsBack},
	},
	{
		name:    "replaces the grade and never adds",
		promise: "SetGrade replaces the live grade for (question_id, user_id), or sets the first.",
		given:   []step{questionHeld, holding(ana), grading(ana, "A", "because"), gradeDrafted(ana, "B", "on reflection", false)},
		call:    setGrade,
		then:    []step{gradeReadsBack, ownGradesAre(ana, 1)},
	},
	{
		name:    "an empty grade, unsubmitted, needs no answers",
		promise: "SetGrade replaces the live grade for (question_id, user_id), or sets the first.",
		given:   []step{questionHeld, holding(ana), gradeDrafted(ana, "", "", false)},
		call:    setGrade,
		then:    []step{gradeReadsBack},
	},
	{
		name:    "submits a complete review",
		promise: "With submitted set, the grade is replaced and the review submitted only if complete",
		given:   []step{questionHeld, holding(ana), answeredRequired(ana), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		then:    []step{gradeReadsBack, holderSubmittedAsGraded(ana)},
	},
	{
		name:    "submits with optional answers left blank",
		promise: "With submitted set, the grade is replaced and the review submitted only if complete",
		given:   []step{questionHeld, holding(ana), answeredRequired(ana), answering(ana, 0, critNotes, "", ""), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		then:    []step{gradeReadsBack},
	},
	{
		name:    "an unknown question",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld, holding(ana), gradeDrafted(ana, "A", "because", false), gradeOfUnknownQuestion},
		call:    setGrade,
		want:    store.NotFound,
	},
	{
		name:    "an unknown question with an off-scale grade",
		promise: "each before any refusal of the grade's content",
		given:   []step{questionHeld, holding(ana), gradeDrafted(ana, "Z", "because", false), gradeOfUnknownQuestion},
		call:    setGrade,
		want:    store.NotFound,
	},
	{
		name:    "under another topic",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld, holding(ana), gradeDrafted(ana, "A", "because", false), gradeOfAnotherTopic},
		call:    setGrade,
		want:    store.NotFound,
	},
	{
		name:    "the user never held the question",
		promise: "NotHolder if the user does not hold it",
		given:   []step{questionHeld, gradeDrafted(ana, "A", "because", false)},
		call:    setGrade,
		want:    store.NotHolder,
		then:    []step{ownGradesAre(ana, 0)},
	},
	{
		name:    "the user left the question",
		promise: "NotHolder if the user does not hold it",
		given:   []step{questionHeld, holding(ana), leaving(ana), gradeDrafted(ana, "A", "because", false)},
		call:    setGrade,
		want:    store.NotHolder,
	},
	{
		name:    "the user has submitted",
		promise: "Submitted if the user has submitted",
		given:   []step{questionHeld, holding(ana), submitting(ana), gradeDrafted(ana, "B", "because", false)},
		call:    setGrade,
		want:    store.Submitted,
		then:    []step{ownGradeIs(ana, "A")},
	},
	{
		name:    "the user has submitted, and submits again",
		promise: "Submitted if the user has submitted",
		given:   []step{questionHeld, holding(ana), submitting(ana), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		want:    store.Submitted,
	},
	{
		name:    "not holding is refused before an invalid grade",
		promise: "each before any refusal of the grade's content",
		given:   []step{questionHeld, gradeDrafted(ana, "Z", "because", false)},
		call:    setGrade,
		want:    store.NotHolder,
	},
	{
		name:    "having submitted is refused before an invalid grade",
		promise: "each before any refusal of the grade's content",
		given:   []step{questionHeld, holding(ana), submitting(ana), gradeDrafted(ana, "Z", "because", false)},
		call:    setGrade,
		want:    store.Submitted,
	},
	{
		name:    "a grade not on the grade criterion's scale",
		promise: "if a grade is set and is no value of the grade criterion's scale",
		given:   []step{questionHeld, holding(ana), gradeDrafted(ana, "high", "because", false)},
		call:    setGrade,
		want:    store.InvalidContent,
		then:    []step{ownGradesAre(ana, 0)},
	},
	{
		name:    "an off-scale grade submitted with incomplete answers",
		promise: "if a grade is set and is no value of the grade criterion's scale",
		given:   []step{questionHeld, holding(ana), gradeDrafted(ana, "high", "because", true)},
		call:    setGrade,
		want:    store.InvalidContent,
		then:    []step{ownGradesAre(ana, 0)},
	},
	{
		name:    "a non-holder with a reason where the grade criterion asks none",
		promise: "each before any refusal of the grade's content",
		given:   []step{reviewDrafted, gradeReasonOmitted, questionCreated, gradeDrafted(ana, "A", "because", false)},
		call:    setGrade,
		want:    store.NotHolder,
	},
	{
		name:    "a submitted member with a reason where the grade criterion asks none",
		promise: "each before any refusal of the grade's content",
		given:   []step{reviewDrafted, gradeReasonOmitted, questionCreated, holding(ana), submittingWithoutReason(ana), gradeDrafted(ana, "A", "because", false)},
		call:    setGrade,
		want:    store.Submitted,
	},
	{
		name:    "a reason where the grade criterion asks none",
		promise: "ReasonOmitted if reason is set where the grade criterion's reason is Omitted.",
		given:   []step{reviewDrafted, gradeReasonOmitted, questionCreated, holding(ana), gradeDrafted(ana, "A", "because", false)},
		call:    setGrade,
		want:    store.ReasonOmitted,
		then:    []step{ownGradesAre(ana, 0)},
	},
	{
		name:    "a submission with no reason where the grade criterion asks none",
		promise: "ReasonOmitted if reason is set where the grade criterion's reason is Omitted.",
		given:   []step{reviewDrafted, gradeReasonOmitted, questionCreated, holding(ana), answeredRequired(ana), gradeDrafted(ana, "A", "", true)},
		call:    setGrade,
		then:    []step{holderSubmittedAsGraded(ana)},
	},
	{
		name:    "a submission with no grade",
		promise: "if the grade is empty",
		given:   []step{questionHeld, holding(ana), answeredRequired(ana), gradeDrafted(ana, "", "because", true)},
		call:    setGrade,
		want:    store.Incomplete,
		then:    []step{holderNotSubmitted(ana)},
	},
	{
		name:    "a submission with no reason where the grade asks one",
		promise: "if its reason is empty where the grade criterion's reason is Required",
		given:   []step{questionHeld, holding(ana), answeredRequired(ana), gradeDrafted(ana, "A", "", true)},
		call:    setGrade,
		want:    store.Incomplete,
		then:    []step{holderNotSubmitted(ana)},
	},
	{
		name:    "a submission with no reason where the grade asks none",
		promise: "if its reason is empty where the grade criterion's reason is Required",
		given:   []step{reviewDrafted, gradeReasonOptional, questionCreated, holding(ana), answeredRequired(ana), gradeDrafted(ana, "A", "", true)},
		call:    setGrade,
		then:    []step{holderSubmittedAsGraded(ana)},
	},
	{
		name:    "a submission with a required criterion unanswered on every paper",
		promise: "if a required criterion has no value in the user's answer, for each paper on a Paper-scope one",
		given:   []step{questionHeld, holding(ana), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		want:    store.Incomplete,
		then:    []step{holderNotSubmitted(ana)},
	},
	{
		name:    "a submission when only another member answered the required criteria",
		promise: "if a required criterion has no value in the user's answer, for each paper on a Paper-scope one",
		given:   []step{questionHeld, holding(ana), holding(ben), answeredRequired(ben), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		want:    store.Incomplete,
		then:    []step{holderNotSubmitted(ana)},
	},
	{
		name:    "a submission when the required criteria were answered on another question",
		promise: "if a required criterion has no value in the user's answer, for each paper on a Paper-scope one",
		given:   []step{questionHeld, secondQuestionHeld, onSecondQuestion, holding(ana), answeredRequired(ana), onFirstQuestion, holding(ana), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		want:    store.Incomplete,
		then:    []step{holderNotSubmitted(ana)},
	},
	{
		name:    "a submission with a required criterion unanswered on one paper",
		promise: "if a required criterion has no value in the user's answer, for each paper on a Paper-scope one",
		given:   []step{questionHeld, holding(ana), answering(ana, 0, critDesign, "high", "r"), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		want:    store.Incomplete,
		then:    []step{holderNotSubmitted(ana)},
	},
	{
		name:    "a submission with a required criterion answered blank",
		promise: "if a required criterion has no value in the user's answer, for each paper on a Paper-scope one",
		given:   []step{questionHeld, holding(ana), answeredRequired(ana), answering(ana, 1, critDesign, "", ""), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		want:    store.Incomplete,
	},
	{
		name:    "a submission with a required Question criterion unanswered",
		promise: "and once on a Question-scope one",
		given:   []step{reviewDrafted, overallRequired, questionCreated, holding(ana), answeredRequired(ana), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		want:    store.Incomplete,
	},
	{
		name:    "a submission with a required Question criterion answered",
		promise: "and once on a Question-scope one",
		given:   []step{reviewDrafted, overallRequired, questionCreated, holding(ana), answeredRequired(ana), answering(ana, onTheQuestion, critOverall, "low", ""), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		then:    []step{holderSubmittedAsGraded(ana)},
	},
	{
		name:    "a submission whose answer has no reason where its criterion asks one",
		promise: "or if the user's answer has an empty reason where its criterion's reason is Required and the answer has a value or its criterion is required.",
		given:   []step{questionHeld, holding(ana), answeredRequired(ana), answering(ana, 1, critDesign, "high", ""), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		want:    store.Incomplete,
	},
	{
		name:    "a submission whose optional answer has no reason where its criterion asks one",
		promise: "or if the user's answer has an empty reason where its criterion's reason is Required and the answer has a value or its criterion is required.",
		given:   []step{reviewDrafted, notesReasonRequired, questionCreated, holding(ana), answeredRequired(ana), answering(ana, 0, critNotes, "low", ""), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		want:    store.Incomplete,
	},
	{
		name:    "a submission whose blank optional answer needs no reason",
		promise: "or if the user's answer has an empty reason where its criterion's reason is Required and the answer has a value or its criterion is required.",
		given:   []step{reviewDrafted, notesReasonRequired, questionCreated, holding(ana), answeredRequired(ana), answering(ana, 0, critNotes, "", ""), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		then:    []step{holderSubmittedAsGraded(ana)},
	},
	{
		name:    "an incomplete submission replaces nothing, and the review can still be completed",
		promise: "else Incomplete, after any refusal of content, and nothing is replaced.",
		given:   []step{questionHeld, holding(ana), grading(ana, "B", "draft"), gradeDrafted(ana, "A", "because", true)},
		call:    setGrade,
		want:    store.Incomplete,
		then:    []step{ownGradeIs(ana, "B"), holderNotSubmitted(ana), completesAndSubmits(ana)},
	},
}

var listGradesCases = []storeCase{
	{
		name:    "a caller holding an unsubmitted question of another topic reads every member's",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, holding(ana), holding(ben), grading(ana, "A", "r"), grading(ben, "B", "r"), questionOfAnotherTopicHeld, holdingTheOtherTopicsQuestion(cai), listsAs(cai)},
		call:    listGrades,
		then:    []step{listedUsersAre(ana, ben)},
	},
	{
		name:    "pending on another question of the topic, the caller reads only their own, even once submitted here",
		promise: "a caller who holds an unsubmitted question of the topic reads only their own answers and grades on every question of it",
		given:   []step{questionHeld, secondQuestionHeld, onSecondQuestion, holding(ben), grading(ben, "B", "r"), holding(ana), submitting(ana), onFirstQuestion, holding(ana), onSecondQuestion, listsAs(ana)},
		call:    listGrades,
		then:    []step{listedUsersAre(ana)},
	},
	{
		name:    "once the pending review is submitted, the caller reads every member's on both questions",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, secondQuestionHeld, onSecondQuestion, holding(ben), grading(ben, "B", "r"), holding(ana), submitting(ana), onFirstQuestion, holding(ana), submitting(ana), onSecondQuestion, listsAs(ana)},
		call:    listGrades,
		then:    []step{listedUsersAre(ben, ana)},
	},
	{
		name:    "a holder who has not submitted reads only their own",
		promise: "a caller who holds an unsubmitted question of the topic reads only their own answers and grades on every question of it",
		given:   []step{questionHeld, holding(ana), holding(ben), grading(ana, "A", "r"), grading(ben, "B", "r"), listsAs(ana)},
		call:    listGrades,
		then:    []step{listedUsersAre(ana)},
	},
	{
		name:    "a holder who has submitted reads every member's",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, holding(ana), holding(ben), grading(ben, "B", "r"), submitting(ana), listsAs(ana)},
		call:    listGrades,
		then:    []step{listedUsersAre(ben, ana)},
	},
	{
		name:    "a member who does not hold it reads every member's",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, holding(ana), holding(ben), grading(ana, "A", "r"), grading(ben, "B", "r"), listsAs(cai)},
		call:    listGrades,
		then:    []step{listedUsersAre(ana, ben)},
	},
	{
		name:    "a leaver with a grade and no submission reads every member's",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, holding(ana), holding(ben), grading(ana, "A", "r"), grading(ben, "B", "r"), leaving(ana), listsAs(ana)},
		call:    listGrades,
		then:    []step{listedUsersAre(ana, ben)},
	},
	{
		name:    "a leaver holding another question of the topic reads only their own",
		promise: "a caller who holds an unsubmitted question of the topic reads only their own answers and grades on every question of it",
		given:   []step{questionHeld, secondQuestionHeld, holding(ana), holding(ben), grading(ana, "A", "r"), grading(ben, "B", "r"), leaving(ana), onSecondQuestion, holding(ana), onFirstQuestion, listsAs(ana)},
		call:    listGrades,
		then:    []step{listedUsersAre(ana)},
	},
	{
		name:    "a leaver's grade is read by a member who does not hold it",
		promise: "any other caller reads every stored one.",
		given:   []step{questionHeld, holding(cai), grading(cai, "C", "r"), leaving(cai), listsAs(ben)},
		call:    listGrades,
		then:    []step{listedUsersAre(cai)},
	},
	{
		name:    "narrowed by user",
		promise: "userID narrows them; empty means no filter.",
		given:   []step{questionHeld, holding(ana), holding(ben), grading(ana, "A", "r"), grading(ben, "B", "r"), listsAs(cai), filteredByUser(ben)},
		call:    listGrades,
		then:    []step{listedUsersAre(ben)},
	},
	{
		name:    "returns the grades exactly as written",
		promise: "ListGrades returns the grades callerID may read of a question",
		given:   []step{questionHeld, holding(ana), grading(ana, "A", "because"), listsAs(ana)},
		call:    listGrades,
		then:    []step{listedGradeIsWritten},
	},
	{
		name:    "an unknown question",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld, listsAs(ana)},
		call:    listGradesOfUnknownQuestion,
		want:    store.NotFound,
	},
	{
		name:    "under another topic",
		promise: "NotFound if the topic holds no such question.",
		given:   []step{questionHeld, listsAs(ana), underAnotherTopic},
		call:    listGrades,
		want:    store.NotFound,
	},
}

// reviewDrafted drafts a CPIC-shaped methodology and a question under it: a
// Paper group of two criteria, design required and notes not, a Question group
// of one criterion, overall, a grade criterion whose reason is Required, and
// the question rests on two papers of a topic of its own.
func reviewDrafted(sc *scene) {
	rv := &sc.rv
	*rv = reviewScene{topic: store.NewID(store.TopicID)}
	for i := range rv.users {
		rv.users[i] = store.NewID(store.UserID)
	}
	for i := range rv.papers {
		rv.papers[i] = store.NewID(store.PaperID)
	}
	for i := range rv.crits {
		rv.crits[i] = store.NewID(store.MethodologyCriterionID)
	}
	rv.scales.judgement, rv.scales.grade = store.NewID(store.MethodologyScaleID), store.NewID(store.MethodologyScaleID)
	rv.methodology = &v1.Methodology{
		Id:        store.NewID(store.MethodologyID),
		Recorded:  timestamppb.New(recordedAt),
		Name:      "CPIC",
		Version:   "2022",
		SourceUrl: "https://cpicpgx.org",
		Unit:      "outcome",
		Scales: []*v1.MethodologyScale{
			{ScaleId: rv.scales.judgement, Name: "judgement", Options: []*v1.MethodologyOption{
				{Value: "high", Label: "High", Definition: "Reliable."},
				{Value: "low", Label: "Low"},
				{Value: "na", Label: "Not applicable", NotApplicable: true},
			}},
			{ScaleId: rv.scales.grade, Name: "grade", Options: []*v1.MethodologyOption{
				{Value: "A", Label: "Strong"},
				{Value: "B", Label: "Moderate"},
				{Value: "C", Label: "Weak"},
			}},
		},
		Groups: []*v1.MethodologyGroup{
			{GroupId: store.NewID(store.MethodologyGroupID), Title: "Each study", Scope: v1.MethodologyGroup_Paper, Criteria: []*v1.MethodologyCriterion{
				{CriterionId: rv.crits[critDesign], Name: "design", Label: "Design", Prompt: "Is the design sound?", ScaleId: rv.scales.judgement, Required: true, Reason: v1.MethodologyCriterion_Required},
				{CriterionId: rv.crits[critNotes], Name: "notes", Label: "Notes", Prompt: "Is anything else of note?", ScaleId: rv.scales.judgement, Reason: v1.MethodologyCriterion_Optional},
			}},
			{GroupId: store.NewID(store.MethodologyGroupID), Title: "Across studies", Scope: v1.MethodologyGroup_Question, Criteria: []*v1.MethodologyCriterion{
				{CriterionId: rv.crits[critOverall], Name: "overall", Label: "Overall", Prompt: "Do the studies agree?", ScaleId: rv.scales.judgement, Reason: v1.MethodologyCriterion_Omitted},
			}},
		},
		Grade: &v1.MethodologyCriterion{CriterionId: store.NewID(store.MethodologyCriterionID), Name: "grade", Label: "Grade", Prompt: "How strong is the evidence?", ScaleId: rv.scales.grade, Required: true, Reason: v1.MethodologyCriterion_Required},
	}
	rv.question = &v1.Question{
		Id:            store.NewID(store.QuestionID),
		Recorded:      timestamppb.New(recordedAt),
		TopicId:       rv.topic,
		MethodologyId: rv.methodology.GetId(),
		Text:          "Carriers of the variant have a higher risk.",
		Category:      "Outcome",
		PaperIds:      slices.Clone(rv.papers[:]),
	}
}

func methodologyHeld(sc *scene) {
	sc.must(createMethodology(sc), "create the methodology")
	sc.rv.heldMethodology = proto.Clone(sc.rv.methodology).(*v1.Methodology)
}

func secondMethodologyHeld(sc *scene) {
	sc.rv.methodology.Id = store.NewID(store.MethodologyID)
	sc.must(createMethodology(sc), "create a second methodology")
	sc.rv.second = proto.Clone(sc.rv.methodology).(*v1.Methodology)
}

// questionCreated creates the drafted methodology and question.
func questionCreated(sc *scene) {
	methodologyHeld(sc)
	sc.must(createQuestion(sc), "create the question")
	sc.rv.heldQuestion = proto.Clone(sc.rv.question).(*v1.Question)
}

// questionHeld drafts the fixture and creates it.
func questionHeld(sc *scene) {
	reviewDrafted(sc)
	questionCreated(sc)
}

func secondQuestionHeld(sc *scene) {
	sc.rv.question.Id = store.NewID(store.QuestionID)
	sc.must(createQuestion(sc), "create a second question")
	sc.rv.second = proto.Clone(sc.rv.question).(*v1.Question)
}

func questionOfAnotherTopicHeld(sc *scene) {
	sc.rv.question.Id = store.NewID(store.QuestionID)
	sc.rv.question.TopicId = store.NewID(store.TopicID)
	sc.must(createQuestion(sc), "create a question of another topic")
}

// The drafted methodology's faults.

func methodologyOfAnotherIDKind(sc *scene) { sc.rv.methodology.Id = store.NewID(store.TopicID) }
func methodologyWithoutGrade(sc *scene)    { sc.rv.methodology.Grade = nil }
func methodologyRenamed(sc *scene)         { sc.rv.methodology.Name = "Another" }
func strengthOnUnknownScale(sc *scene) {
	sc.rv.methodology.StrengthScaleId = store.NewID(store.MethodologyScaleID)
}
func strengthOnJudgement(sc *scene) { sc.rv.methodology.StrengthScaleId = sc.rv.scales.judgement }

func designOnUnknownScale(sc *scene) {
	sc.rv.methodology.Groups[0].Criteria[critDesign].ScaleId = store.NewID(store.MethodologyScaleID)
}

func gradeOnUnknownScale(sc *scene) {
	sc.rv.methodology.Grade.ScaleId = store.NewID(store.MethodologyScaleID)
}

func paperGroupAfterQuestionGroup(sc *scene) {
	g := sc.rv.methodology.Groups
	g[0], g[1] = g[1], g[0]
}

func groupWithoutScope(sc *scene) {
	sc.rv.methodology.Groups[1].Scope = v1.MethodologyGroup_Unspecified
}

func designWithoutReason(sc *scene) {
	sc.rv.methodology.Groups[0].Criteria[critDesign].Reason = v1.MethodologyCriterion_Unspecified
}

func scaleOfAnotherIDKind(sc *scene) {
	sc.rv.methodology.Scales[1].ScaleId = store.NewID(store.TopicID)
	sc.rv.methodology.Grade.ScaleId = sc.rv.methodology.Scales[1].ScaleId
}

func groupOfAnotherIDKind(sc *scene) {
	sc.rv.methodology.Groups[0].GroupId = store.NewID(store.TopicID)
}

func criterionOfAnotherIDKind(sc *scene) {
	sc.rv.methodology.Groups[0].Criteria[critNotes].CriterionId = store.NewID(store.TopicID)
}

func gradeOfAnotherIDKind(sc *scene) {
	sc.rv.methodology.Grade.CriterionId = store.NewID(store.TopicID)
}

func scaleIDHeldTwice(sc *scene) {
	sc.rv.methodology.Scales[1].ScaleId = sc.rv.methodology.Scales[0].ScaleId
}

func groupIDHeldTwice(sc *scene) {
	sc.rv.methodology.Groups[1].GroupId = sc.rv.methodology.Groups[0].GroupId
}

func criterionIDHeldTwice(sc *scene) {
	sc.rv.methodology.Groups[0].Criteria[critNotes].CriterionId = sc.rv.crits[critDesign]
}

func gradeIDHeldByDesign(sc *scene) { sc.rv.methodology.Grade.CriterionId = sc.rv.crits[critDesign] }

func scaleWithoutOptions(sc *scene) { sc.rv.methodology.Scales[0].Options = nil }

func scaleWithTwoNotApplicable(sc *scene) {
	sc.rv.methodology.Scales[0].Options = append(sc.rv.methodology.Scales[0].Options, &v1.MethodologyOption{Value: "unknown", Label: "Unknown", NotApplicable: true})
}

func groupWithoutCriteria(sc *scene) { sc.rv.methodology.Groups[1].Criteria = nil }

func gradeWithoutReason(sc *scene) {
	sc.rv.methodology.Grade.Reason = v1.MethodologyCriterion_Unspecified
}

// The methodology variants the Incomplete cases need.

func gradeReasonOptional(sc *scene) {
	sc.rv.methodology.Grade.Reason = v1.MethodologyCriterion_Optional
}

func gradeReasonOmitted(sc *scene) {
	sc.rv.methodology.Grade.Reason = v1.MethodologyCriterion_Omitted
}

func overallRequired(sc *scene) {
	sc.rv.methodology.Groups[1].Criteria[0].Required = true
}

func notesReasonRequired(sc *scene) {
	sc.rv.methodology.Groups[0].Criteria[critNotes].Reason = v1.MethodologyCriterion_Required
}

// The drafted question's faults.

func questionWithHolders(sc *scene) {
	sc.rv.question.Holders = []*v1.Hold{{Recorded: timestamppb.New(recordedAt), TopicId: sc.rv.topic, QuestionId: sc.rv.question.GetId(), UserId: sc.rv.users[ana], Held: true}}
}

func questionOfAnotherIDKind(sc *scene) { sc.rv.question.Id = store.NewID(store.TopicID) }

func questionOfUnknownMethodology(sc *scene) {
	sc.rv.question.MethodologyId = store.NewID(store.MethodologyID)
}

func questionOfAnotherTopic(sc *scene) { sc.rv.question.TopicId = store.NewID(store.TopicID) }

// The calls.

func createMethodology(sc *scene) error {
	return sc.rs.CreateMethodology(sc.ctx, proto.Clone(sc.rv.methodology).(*v1.Methodology))
}

func getMethodology(sc *scene) (err error) {
	sc.got, err = sc.rs.GetMethodology(sc.ctx, sc.rv.methodology.GetId())
	return err
}

func getHeldMethodology(sc *scene) (err error) {
	sc.got, err = sc.rs.GetMethodology(sc.ctx, sc.rv.heldMethodology.GetId())
	return err
}

func listMethodologies(sc *scene) error {
	list, err := sc.rs.ListMethodologies(sc.ctx)
	sc.gotList = messages(list)
	return err
}

func createQuestion(sc *scene) error {
	return sc.rs.CreateQuestion(sc.ctx, proto.Clone(sc.rv.question).(*v1.Question))
}

func getQuestionAt(sc *scene, topicID, questionID string) (err error) {
	sc.got, err = sc.rs.GetQuestion(sc.ctx, topicID, questionID)
	return err
}

func getHeldQuestion(sc *scene) error {
	return getQuestionAt(sc, sc.rv.topic, sc.rv.heldQuestion.GetId())
}

func getUnknownQuestion(sc *scene) error {
	return getQuestionAt(sc, sc.rv.topic, store.NewID(store.QuestionID))
}

func getQuestionOfAnotherTopic(sc *scene) error {
	return getQuestionAt(sc, store.NewID(store.TopicID), sc.rv.heldQuestion.GetId())
}

func listQuestions(sc *scene) error {
	list, err := sc.rs.ListQuestions(sc.ctx, sc.rv.topic)
	sc.gotList = messages(list)
	return err
}

func listQuestionsOfAnotherTopic(sc *scene) error {
	list, err := sc.rs.ListQuestions(sc.ctx, store.NewID(store.TopicID))
	sc.gotList = messages(list)
	return err
}

func setHold(sc *scene) error { return sc.rs.SetHold(sc.ctx, proto.Clone(sc.rv.hold).(*v1.Hold)) }

func setAnswer(sc *scene) error {
	return sc.rs.SetAnswer(sc.ctx, proto.Clone(sc.rv.answer).(*v1.Answer))
}

func setGrade(sc *scene) error {
	return sc.rs.SetGrade(sc.ctx, proto.Clone(sc.rv.grade).(*v1.Grade))
}

func listAnswers(sc *scene) error {
	return listAnswersOf(sc, sc.rv.qid())
}

func listAnswersOfUnknownQuestion(sc *scene) error {
	return listAnswersOf(sc, store.NewID(store.QuestionID))
}

func listAnswersOf(sc *scene, questionID string) error {
	rv := &sc.rv
	list, err := sc.rs.ListAnswers(sc.ctx, rv.readsUnder(), questionID, rv.users[rv.caller], rv.paperFilter, rv.userFilter)
	sc.gotList = messages(list)
	return err
}

func listGrades(sc *scene) error {
	return listGradesOf(sc, sc.rv.qid())
}

func listGradesOfUnknownQuestion(sc *scene) error {
	return listGradesOf(sc, store.NewID(store.QuestionID))
}

func listGradesOf(sc *scene, questionID string) error {
	rv := &sc.rv
	list, err := sc.rs.ListGrades(sc.ctx, rv.readsUnder(), questionID, rv.users[rv.caller], rv.userFilter)
	sc.gotList = messages(list)
	return err
}

// Drafting a record and storing one: a step that drafts leaves the call to the
// case, one that stores is a given.

func holdDrafted(w who, held bool) step {
	return func(sc *scene) {
		rv := &sc.rv
		rv.hold = &v1.Hold{Recorded: rv.tick(), TopicId: rv.topic, QuestionId: rv.qid(), UserId: rv.users[w], Held: held}
	}
}

func holding(w who) step {
	return func(sc *scene) {
		holdDrafted(w, true)(sc)
		sc.must(setHold(sc), "hold the question")
	}
}

func leaving(w who) step {
	return func(sc *scene) {
		holdDrafted(w, false)(sc)
		sc.must(setHold(sc), "leave the question")
	}
}

func holdOfUnknownQuestion(sc *scene) { sc.rv.hold.QuestionId = store.NewID(store.QuestionID) }

func answerDrafted(w who, paper int, c crit, value, reason string) step {
	return func(sc *scene) {
		rv := &sc.rv
		rv.answer = &v1.Answer{
			Recorded: rv.tick(), TopicId: rv.topic, QuestionId: rv.qid(),
			PaperId: rv.paper(paper), CriterionId: rv.crits[c], UserId: rv.users[w], Value: value, Reason: reason,
		}
	}
}

func answerSet(sc *scene) { sc.must(setAnswer(sc), "answer") }

func answering(w who, paper int, c crit, value, reason string) step {
	return func(sc *scene) {
		answerDrafted(w, paper, c, value, reason)(sc)
		answerSet(sc)
	}
}

// anchorShaped changes the drafted answer's one anchor.
func anchorShaped(change func(*v1.Anchor)) step {
	return func(sc *scene) { change(sc.rv.answer.Anchors[0]) }
}

// anchoredBy anchors the drafted answer with an act of w's.
func anchoredBy(w who) step {
	return func(sc *scene) {
		rv := &sc.rv
		rv.answer.Anchors = []*v1.Anchor{{
			PublicationVersionId: store.NewID(store.PublicationVersionID),
			Page:                 1,
			Exact:                "a quoted passage",
			Acts: []*v1.Provenance{{
				Producer: &v1.Producer{UserId: rv.users[w]},
				Act:      v1.Provenance_Produced,
				Method:   "quote",
				Time:     timestamppb.New(recordedAt),
			}},
		}}
	}
}

func holdCarriesSubmitted(sc *scene) { sc.rv.hold.Submitted = timestamppb.New(submittedAt) }

func answerOfGradeCriterion(sc *scene) {
	sc.rv.answer.CriterionId = sc.rv.methodology.GetGrade().GetCriterionId()
}

// holdingTheOtherTopicsQuestion holds the question questionOfAnotherTopicHeld
// created.
func holdingTheOtherTopicsQuestion(w who) step {
	return func(sc *scene) {
		rv := &sc.rv
		sc.must(sc.rs.SetHold(sc.ctx, &v1.Hold{Recorded: rv.tick(), TopicId: rv.question.GetTopicId(), QuestionId: rv.question.GetId(), UserId: rv.users[w], Held: true}), "hold the other topic's question")
	}
}

func answerOfAnotherTopic(sc *scene) { sc.rv.answer.TopicId = store.NewID(store.TopicID) }
func holdOfAnotherTopic(sc *scene)   { sc.rv.hold.TopicId = store.NewID(store.TopicID) }
func gradeOfAnotherTopic(sc *scene)  { sc.rv.grade.TopicId = store.NewID(store.TopicID) }

// underAnotherTopic reads the held question's id under a topic that does not
// hold it.
func underAnotherTopic(sc *scene) { sc.rv.readTopic = store.NewID(store.TopicID) }

func answerOfUnknownQuestion(sc *scene) { sc.rv.answer.QuestionId = store.NewID(store.QuestionID) }
func answerOfUnknownPaper(sc *scene)    { sc.rv.answer.PaperId = store.NewID(store.PaperID) }
func answerOfUnknownCriterion(sc *scene) {
	sc.rv.answer.CriterionId = store.NewID(store.MethodologyCriterionID)
}

// answeredRequired answers design for both papers, with a reason.
func answeredRequired(w who) step {
	return func(sc *scene) {
		answering(w, 0, critDesign, "high", "r")(sc)
		answering(w, 1, critDesign, "low", "r")(sc)
	}
}

func gradeDrafted(w who, grade, reason string, submit bool) step {
	return func(sc *scene) {
		rv := &sc.rv
		rv.grade = &v1.Grade{Recorded: rv.tick(), TopicId: rv.topic, QuestionId: rv.qid(), UserId: rv.users[w], Grade: grade, Reason: reason}
		if submit {
			rv.grade.Submitted = timestamppb.New(submittedAt)
		}
	}
}

func grading(w who, grade, reason string) step {
	return func(sc *scene) {
		gradeDrafted(w, grade, reason, false)(sc)
		sc.must(setGrade(sc), "grade")
	}
}

// submitting completes w's review and submits it with grade A.
func submitting(w who) step {
	return func(sc *scene) {
		answeredRequired(w)(sc)
		gradeDrafted(w, "A", "because", true)(sc)
		sc.must(setGrade(sc), "submit")
	}
}

// submittingWithoutReason completes w's review and submits it with grade A and
// no reason.
func submittingWithoutReason(w who) step {
	return func(sc *scene) {
		answeredRequired(w)(sc)
		gradeDrafted(w, "A", "", true)(sc)
		sc.must(setGrade(sc), "submit")
	}
}

// completesAndSubmits is submitting, then the holder reads as submitted.
func completesAndSubmits(w who) step {
	return func(sc *scene) {
		submitting(w)(sc)
		holderSubmittedAsGraded(w)(sc)
	}
}

func gradeOfUnknownQuestion(sc *scene) { sc.rv.grade.QuestionId = store.NewID(store.QuestionID) }

func onSecondQuestion(sc *scene) { sc.rv.onSecond = true }
func onFirstQuestion(sc *scene)  { sc.rv.onSecond = false }

func listsAs(w who) step         { return func(sc *scene) { sc.rv.caller = w } }
func filteredByUser(w who) step  { return func(sc *scene) { sc.rv.userFilter = sc.rv.users[w] } }
func filteredByPaper(i int) step { return func(sc *scene) { sc.rv.paperFilter = sc.rv.papers[i] } }

// The observations.

func methodologyReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getMethodology(sc), "read the methodology back")
	assertRecord(sc, sc.got, sc.rv.methodology)
}

func gotHeldMethodology(sc *scene) {
	sc.t.Helper()
	assertRecord(sc, sc.got, sc.rv.heldMethodology)
}

func heldMethodologyReadsBack(sc *scene) {
	sc.t.Helper()
	sc.must(getHeldMethodology(sc), "read the held methodology back")
	gotHeldMethodology(sc)
}

func listedMethodologiesAreHeldInOrder(sc *scene) {
	sc.t.Helper()
	var ours []proto.Message
	for _, m := range sc.gotList {
		if id := m.(*v1.Methodology).GetId(); id == sc.rv.heldMethodology.GetId() || id == sc.rv.second.(*v1.Methodology).GetId() {
			ours = append(ours, m)
		}
	}
	assertInOrder(sc, ours, sc.rv.heldMethodology, sc.rv.second)
}

// unclaimed is q as a read answers it before anyone holds it.
func unclaimed(q *v1.Question) *v1.Question {
	q = proto.Clone(q).(*v1.Question)
	q.Holders = nil
	return q
}

func questionReadsBackUnclaimed(sc *scene) {
	sc.t.Helper()
	sc.must(getQuestionAt(sc, sc.rv.topic, sc.rv.question.GetId()), "read the question back")
	assertRecord(sc, sc.got, unclaimed(sc.rv.question))
}

func gotHeldQuestionUnclaimed(sc *scene) {
	sc.t.Helper()
	assertRecord(sc, sc.got, unclaimed(sc.rv.heldQuestion))
}

func heldQuestionReadsBackUnclaimed(sc *scene) {
	sc.t.Helper()
	sc.must(getHeldQuestion(sc), "read the held question back")
	gotHeldQuestionUnclaimed(sc)
}

func listedQuestionsAreHeldInOrder(sc *scene) {
	sc.t.Helper()
	first := proto.Clone(sc.rv.heldQuestion).(*v1.Question)
	first.Holders = []*v1.Hold{sc.rv.hold}
	assertInOrder(sc, sc.gotList, first, unclaimed(sc.rv.second.(*v1.Question)))
}

func listedNothing(sc *scene) {
	sc.t.Helper()
	assertInOrder(sc, sc.gotList)
}

func holdersAre(want ...who) step {
	return func(sc *scene) {
		sc.t.Helper()
		sc.must(getHeldQuestion(sc), "read the question")
		var got []string
		for _, h := range sc.got.(*v1.Question).GetHolders() {
			got = append(got, h.GetUserId())
		}
		var users []string
		for _, w := range want {
			users = append(users, sc.rv.users[w])
		}
		if !slices.Equal(got, users) {
			sc.t.Fatalf("holders are %v, want %v\n  promise: %s", got, users, sc.c.promise)
		}
	}
}

// holder is w's entry in the held question's holders, read now.
func holder(sc *scene, w who) *v1.Hold {
	sc.t.Helper()
	sc.must(getHeldQuestion(sc), "read the question")
	for _, h := range sc.got.(*v1.Question).GetHolders() {
		if h.GetUserId() == sc.rv.users[w] {
			return h
		}
	}
	sc.t.Fatalf("%s is no holder\n  promise: %s", sc.rv.users[w], sc.c.promise)
	return nil
}

func holdReadsBack(sc *scene) {
	sc.t.Helper()
	assertRecord(sc, holder(sc, whoIs(sc, sc.rv.hold.GetUserId())), sc.rv.hold)
}

func holderSubmittedAsGraded(w who) step {
	return func(sc *scene) {
		sc.t.Helper()
		if got := holder(sc, w).GetSubmitted(); !proto.Equal(got, sc.rv.grade.GetSubmitted()) || got == nil {
			sc.t.Fatalf("holder submitted %v, want the grade's %v\n  promise: %s", got, sc.rv.grade.GetSubmitted(), sc.c.promise)
		}
	}
}

func holderNotSubmitted(w who) step {
	return func(sc *scene) {
		sc.t.Helper()
		if got := holder(sc, w).GetSubmitted(); got != nil {
			sc.t.Fatalf("holder submitted %v, want unset\n  promise: %s", got, sc.c.promise)
		}
	}
}

// whoIs is the member whose user id is id.
func whoIs(sc *scene, id string) who {
	sc.t.Helper()
	i := slices.Index(sc.rv.users[:], id)
	if i < 0 {
		sc.t.Fatalf("setup: %s is none of the case's members", id)
	}
	return who(i)
}

// ownAnswers reads w's answers of the held question as w.
func ownAnswers(sc *scene, w who) []*v1.Answer {
	sc.t.Helper()
	list, err := sc.rs.ListAnswers(sc.ctx, sc.rv.topic, sc.rv.heldQuestion.GetId(), sc.rv.users[w], "", sc.rv.users[w])
	sc.must(err, "list the member's own answers")
	return list
}

func ownAnswersAre(w who, n int) step {
	return func(sc *scene) {
		sc.t.Helper()
		if got := len(ownAnswers(sc, w)); got != n {
			sc.t.Fatalf("%d answers, want %d\n  promise: %s", got, n, sc.c.promise)
		}
	}
}

func ownAnswerIs(w who, paper int, c crit, value string) step {
	return func(sc *scene) {
		sc.t.Helper()
		for _, a := range ownAnswers(sc, w) {
			if a.GetPaperId() == sc.rv.paper(paper) && a.GetCriterionId() == sc.rv.crits[c] {
				if a.GetValue() != value {
					sc.t.Fatalf("answer is %q, want %q\n  promise: %s", a.GetValue(), value, sc.c.promise)
				}
				return
			}
		}
		sc.t.Fatalf("no such answer\n  promise: %s", sc.c.promise)
	}
}

func answerReadsBack(sc *scene) {
	sc.t.Helper()
	for _, a := range ownAnswers(sc, whoIs(sc, sc.rv.answer.GetUserId())) {
		if a.GetPaperId() == sc.rv.answer.GetPaperId() && a.GetCriterionId() == sc.rv.answer.GetCriterionId() {
			assertRecord(sc, a, sc.rv.answer)
			return
		}
	}
	sc.t.Fatalf("the answer is not read back\n  promise: %s", sc.c.promise)
}

// ownGrades reads w's grade of the held question as w.
func ownGrades(sc *scene, w who) []*v1.Grade {
	sc.t.Helper()
	list, err := sc.rs.ListGrades(sc.ctx, sc.rv.topic, sc.rv.heldQuestion.GetId(), sc.rv.users[w], sc.rv.users[w])
	sc.must(err, "list the member's own grades")
	return list
}

func ownGradesAre(w who, n int) step {
	return func(sc *scene) {
		sc.t.Helper()
		if got := len(ownGrades(sc, w)); got != n {
			sc.t.Fatalf("%d grades, want %d\n  promise: %s", got, n, sc.c.promise)
		}
	}
}

func ownGradeIs(w who, grade string) step {
	return func(sc *scene) {
		sc.t.Helper()
		grades := ownGrades(sc, w)
		if len(grades) != 1 || grades[0].GetGrade() != grade {
			sc.t.Fatalf("grades are %v, want one of %q\n  promise: %s", grades, grade, sc.c.promise)
		}
	}
}

func gradeReadsBack(sc *scene) {
	sc.t.Helper()
	grades := ownGrades(sc, whoIs(sc, sc.rv.grade.GetUserId()))
	if len(grades) != 1 {
		sc.t.Fatalf("%d grades, want 1\n  promise: %s", len(grades), sc.c.promise)
	}
	assertRecord(sc, grades[0], sc.rv.grade)
}

// listedUsersAre holds the listed records' users to want, in order.
func listedUsersAre(want ...who) step {
	return func(sc *scene) {
		sc.t.Helper()
		var got, users []string
		for _, m := range sc.gotList {
			got = append(got, m.(interface{ GetUserId() string }).GetUserId())
		}
		for _, w := range want {
			users = append(users, sc.rv.users[w])
		}
		if !slices.Equal(got, users) {
			sc.t.Fatalf("listed users %v, want %v\n  promise: %s", got, users, sc.c.promise)
		}
	}
}

func listedPapersAre(want ...int) step {
	return func(sc *scene) {
		sc.t.Helper()
		var got, papers []string
		for _, m := range sc.gotList {
			got = append(got, m.(*v1.Answer).GetPaperId())
		}
		for _, i := range want {
			papers = append(papers, sc.rv.papers[i])
		}
		if !slices.Equal(got, papers) {
			sc.t.Fatalf("listed papers %v, want %v\n  promise: %s", got, papers, sc.c.promise)
		}
	}
}

func listedAnswerIsWritten(sc *scene) {
	sc.t.Helper()
	assertInOrder(sc, sc.gotList, sc.rv.answer)
}

func listedGradeIsWritten(sc *scene) {
	sc.t.Helper()
	assertInOrder(sc, sc.gotList, sc.rv.grade)
}
