package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Reviews is the seam for methodologies, evidence questions and the holds,
// answers and grades of a topic's members, all Unsigned (FormOf): nothing
// beneath it verifies a signature, and a chain-backed Store does not implement
// it. Every record is fully minted above this seam, but for
// Grade.paper_filter, which SetGrade sets: ids, recorded, user_id as the
// caller, and Grade.submitted as the caller sets it to submit. Above it are
// also checked that the caller is a member of the question's topic, that each
// anchor lies in a version and file of one of the question's papers, as
// ListPapers' versions give them, and that a question's paper filter revision
// is the topic's, with the papers it keeps; the port checks each anchor's
// shape and acts. A backend keys a question by its id under the topic_id it
// is given. Each write's NotHolder and Submitted checks and its store happen
// as one step.
//
// Reads follow question.proto's read rule: a caller who holds an unsubmitted
// question of the topic reads only their own answers and grades on every
// question of it; any other caller reads every stored one.
type Reviews interface {
	// CreateMethodology persists a new methodology version; it is never
	// updated. Its criteria include the grade criterion.
	//
	// InvalidContent if the id is not a methodology id, if it has no grade
	// criterion, if a criterion names a scale it does not hold, if a Paper
	// group follows a Question group, if a group's scope or a criterion's
	// reason is Unspecified, if strength_scale_id is set and names no scale, if
	// a scale, group or criterion id is not of its kind or is held twice, if a
	// scale holds no option or more than one not applicable, or if a group
	// holds no criterion. AlreadyExists on id collision.
	CreateMethodology(ctx context.Context, record *v1.Methodology) error

	// GetMethodology returns one methodology by id. NotFound if absent.
	GetMethodology(ctx context.Context, id string) (*v1.Methodology, error)

	// ListMethodologies returns every methodology, in creation order.
	ListMethodologies(ctx context.Context) ([]*v1.Methodology, error)

	// CreateQuestion persists a question.
	//
	// InvalidContent if the id is not a question id or methodology_id names no
	// methodology. AlreadyExists on id collision.
	CreateQuestion(ctx context.Context, record *v1.Question) error

	// GetQuestion returns one question of a topic with its holders, derived on
	// read and never stored: the holds whose held is true, oldest first by each
	// member's first write with held true, each with submitted filled from that
	// member's grade. NotFound if the topic holds no such question.
	GetQuestion(ctx context.Context, topicID, questionID string) (*v1.Question, error)

	// ListQuestions returns every question of a topic in creation order, each
	// as GetQuestion returns it.
	ListQuestions(ctx context.Context, topicID string) ([]*v1.Question, error)

	// SetQuestionPaperFilter moves a question onto a paper filter's revision:
	// its paper_filter becomes revision and its paper_ids paperIDs, in their
	// order. Every answer stays stored. It returns the question as written,
	// as GetQuestion returns it, read in the same step as the move.
	//
	// NotFound if the topic holds no such question. Submitted if any member
	// has submitted their review of it; a refusal stores nothing.
	SetQuestionPaperFilter(ctx context.Context, topicID, questionID string, revision *v1.PaperFilterRevision, paperIDs []string) (*v1.Question, error)

	// SetHold replaces the live hold for (question_id, user_id), or sets the
	// first; Hold.submitted is ignored on write. A write with held false from
	// a member with no hold stores nothing. Leaving keeps the member's answers
	// and grade, which rejoining finds again.
	//
	// NotFound if the topic holds no such question. Submitted if the member
	// has submitted and sets held false.
	SetHold(ctx context.Context, record *v1.Hold) error

	// SetAnswer replaces the live answer for (question_id, paper_id,
	// criterion_id, user_id), or sets the first. A blank value is an answer.
	//
	// NotFound if the topic holds no such question, NotHolder if the user does
	// not hold it and Submitted if the user has submitted, each before any
	// refusal of the answer's content. InvalidContent if paper_id is none of
	// the question's paper_ids, if criterion_id is none of its methodology's
	// groups' criteria, if paper_id is set on a Question-scope criterion or
	// empty on a Paper-scope one, or if a value is set and is no value of the
	// criterion's scale. ReasonOmitted if reason is set where the criterion's
	// reason is Omitted. InvalidContent again for an anchor that sets none of
	// page, quads and exact, sets both page and quads, has quads with no
	// publication_file_id or the file with no quads, has a quad whose
	// centipoints are not eight, or carries no act; and for an act that is not
	// Produced, has no time, names a model without provider or name, has a
	// producer outside the four combinations of Producer, or has a producer
	// whose user_id is not the user. A refusal stores nothing and leaves the
	// live answer as it was.
	SetAnswer(ctx context.Context, record *v1.Answer) error

	// ListAnswers returns the answers callerID may read of a question, as the
	// read rule gives them, in the order each was first set; an answer on a
	// paper none of the question's paper_ids name is kept and not read. paperID
	// and userID narrow them; empty means no filter. NotFound if the topic
	// holds no such question.
	ListAnswers(ctx context.Context, topicID, questionID, callerID, paperID, userID string) ([]*v1.Answer, error)

	// SetGrade replaces the live grade for (question_id, user_id), or sets the
	// first. It sets paper_filter on record itself, which the caller answers,
	// to the question's paper_filter as the question reads in the same step as
	// the grade's write, whatever the caller set, so no move lands between the
	// two.
	//
	// NotFound if the topic holds no such question, NotHolder if the user does
	// not hold it and Submitted if the user has submitted, each before any
	// refusal of the grade's content. InvalidContent if a grade is set and is
	// no value of the grade criterion's scale. ReasonOmitted if reason is set
	// where the grade criterion's reason is Omitted.
	//
	// With submitted set, the grade is replaced and the review submitted only
	// if complete, else Incomplete, after any refusal of content, and nothing
	// is replaced. It is incomplete if the grade is empty, if its reason is
	// empty where the grade criterion's reason is Required, if a required
	// criterion has no value in the user's answer, for each paper on a
	// Paper-scope one and once on a Question-scope one, or if the user's answer
	// has an empty reason where its criterion's reason is Required and the
	// answer has a value or its criterion is required.
	SetGrade(ctx context.Context, record *v1.Grade) error

	// ListGrades returns the grades callerID may read of a question, as the
	// read rule gives them, in the order each was first set. userID narrows
	// them; empty means no filter. NotFound if the topic holds no such
	// question.
	ListGrades(ctx context.Context, topicID, questionID, callerID, userID string) ([]*v1.Grade, error)
}
