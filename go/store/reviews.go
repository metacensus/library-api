package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Reviews is the seam for methodologies, evidence questions and the holds,
// answers and grades of a topic's members, all Unsigned (FormOf): nothing
// beneath it verifies a signature, and a chain-backed Store does not implement
// it. Every record is fully minted above this seam: ids, recorded, user_id as
// the caller, and Grade.submitted as the caller sets it to submit. That the
// caller is a member of the question's topic is checked there too, and that
// each anchor lies in a version of one of the question's papers, as ListPapers'
// versions give them; the port checks only each act's producer. A backend
// keys a question by its id under the topic_id it is given.
//
// A question's holders and state are derived on every read and never stored:
// holders are the holds whose held is true, oldest first by each member's
// first hold, each with submitted filled from that member's grade; state is
// Unclaimed with no holder, Submitted once at least its methodology's
// min_reviewers hold it and every holder has submitted, and Held otherwise.
//
// Answers and grades unlock by that state. Until it is Submitted a caller
// reads only their own; once it is, every holder's and their own, and a member
// who left is no holder, so theirs are read by nobody else.
type Reviews interface {
	// CreateMethodology persists a new methodology version; it is never
	// updated.
	//
	// InvalidContent if the id is not a methodology id, if it has no grade
	// criterion, if a criterion, the grade criterion's included, names a scale
	// it does not hold, if a Paper group follows a Question group, if a
	// group's scope or a criterion's reason is Unspecified, if min_reviewers
	// is 0, if strength_scale_id is set and names no scale, if a scale, group or
	// criterion id, the grade criterion's included, is not of its kind or is
	// held twice, if a scale holds no option or more than one not applicable,
	// or if a group holds no criterion. AlreadyExists on id collision.
	CreateMethodology(ctx context.Context, record *v1.Methodology) error

	// GetMethodology returns one methodology by id. NotFound if absent.
	GetMethodology(ctx context.Context, id string) (*v1.Methodology, error)

	// ListMethodologies returns every methodology, in creation order.
	ListMethodologies(ctx context.Context) ([]*v1.Methodology, error)

	// CreateQuestion persists a question, as the seed does; holders and state
	// are never stored.
	//
	// InvalidContent if the id is not a question id or methodology_id names no
	// methodology. AlreadyExists on id collision.
	CreateQuestion(ctx context.Context, record *v1.Question) error

	// GetQuestion returns one question of a topic, with its holders and state
	// filled. NotFound if the topic holds no such question.
	GetQuestion(ctx context.Context, topicID, questionID string) (*v1.Question, error)

	// ListQuestions returns every question of a topic in creation order, each
	// as GetQuestion returns it.
	ListQuestions(ctx context.Context, topicID string) ([]*v1.Question, error)

	// SetHold replaces the live hold for (question_id, user_id), or sets the
	// first. Leaving keeps the member's answers and grade, which rejoining
	// finds again.
	//
	// NotFound if the topic holds no such question. Submitted if the member
	// has submitted and sets held false.
	SetHold(ctx context.Context, record *v1.Hold) error

	// SetAnswer replaces the live answer for (question_id, paper_id,
	// criterion_id, user_id), or sets the first. A blank value is an answer.
	// It checks, in this order:
	//
	// NotFound if the topic holds no such question. NotHolder if the user does
	// not hold the question. Submitted if the user has submitted.
	// InvalidContent if paper_id is none of the question's paper_ids, if
	// criterion_id is none of its methodology's, if paper_id is set on a
	// Question-scope criterion or empty on a Paper-scope one, if a value is set
	// and is no value of the criterion's scale, if reason is set where the
	// criterion's reason is Omitted, or if an anchor carries an act whose
	// producer.user_id is not the user.
	SetAnswer(ctx context.Context, record *v1.Answer) error

	// ListAnswers returns the answers callerID may read of a question, as the
	// unlock rule gives them, in the order each was first set. paperID and
	// userID narrow them; empty means no filter. NotFound if the topic holds no
	// such question.
	ListAnswers(ctx context.Context, topicID, questionID, callerID, paperID, userID string) ([]*v1.Answer, error)

	// SetGrade replaces the live grade for (question_id, user_id), or sets the
	// first. It checks, in this order:
	//
	// NotFound if the topic holds no such question. NotHolder if the user does
	// not hold the question. Submitted if the user has submitted. InvalidContent
	// if a grade is set and is no value of the grade criterion's scale, or if
	// reason is set where the grade criterion's reason is Omitted.
	//
	// With submitted set, the grade is replaced and the review submitted
	// atomically, only if complete, else Incomplete and nothing is replaced. It
	// is incomplete if the grade is empty, if its reason is empty where the
	// grade criterion's reason is Required, if a required criterion has no
	// value, for each paper on a Paper-scope one and once on a Question-scope
	// one, or if an answer has an empty reason where its criterion's reason is
	// Required and the answer has a value or its criterion is required.
	SetGrade(ctx context.Context, record *v1.Grade) error

	// ListGrades returns the grades callerID may read of a question, as the
	// unlock rule gives them, in the order each was first set. userID narrows
	// them; empty means no filter. NotFound if the topic holds no such
	// question.
	ListGrades(ctx context.Context, topicID, questionID, callerID, userID string) ([]*v1.Grade, error)
}
