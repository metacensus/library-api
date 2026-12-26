package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Runs is the seam for a topic's runs and what each holds: its results,
// vocabularies, review sets and members' judgments, each written once, never
// updated or removed, and its approved version, each save a new revision kept
// beside the last; and for the topic's paper filters over its runs, each write
// a new revision kept beside the last. A run and its results, vocabularies and
// review sets are Sealed (FormOf) and a judgment, an approved version and a
// paper filter are Unsigned. Every record is fully minted and checked above
// this seam, against its topic, its run and the caller, a paper filter's
// revision and papers among them; a backend keys a run by its id under the
// topic_id it is given, holds one for any topic_id, keys a paper filter by
// its id under the topic_id it is given, and keys each of the rest under its
// run. A run is complete
// once it holds its run-wide review set, the one whose paper_id is empty,
// which only CompleteRun writes, and each write of a result, vocabulary or
// review set checks that and stores as one step: a backend serializes the
// writes of one run, as by locking its row. The run-wide set's paper_id is
// stored as the empty string, so one key of (run, paper_id) holds each set
// once. Every list is in creation order.
//
// The seal is signed above this seam and checked here against the records
// (RunSealSet, CheckSeal): the key never reaches a backend.
type Runs interface {
	// CreateRun persists a run. AlreadyExists on id collision.
	CreateRun(ctx context.Context, record *v1.Run) error

	// GetRun returns one run of a topic. NotFound if the topic holds no such
	// run.
	GetRun(ctx context.Context, topicID, runID string) (*v1.Run, error)

	// ListRuns returns every run of a topic.
	ListRuns(ctx context.Context, topicID string) ([]*v1.Run, error)

	// HoldsCell reports whether a result of the topic's run holds a row keyed
	// cell's row_id with a cell of its field; false for a run the topic does
	// not hold.
	HoldsCell(ctx context.Context, topicID, runID string, cell *v1.AnalysisCell) (bool, error)

	// CreateResult persists one paper's result of a run. NotFound if the topic
	// holds no such run. Finished if the run is complete. AlreadyExists if the
	// run holds a result of the paper, or on id collision.
	CreateResult(ctx context.Context, record *v1.Result) error

	// GetResult returns one result of a run. NotFound if the run holds no such
	// result.
	GetResult(ctx context.Context, topicID, runID, resultID string) (*v1.Result, error)

	// ListResults returns a run's results; paperID narrows them, and empty
	// means no filter.
	ListResults(ctx context.Context, topicID, runID, paperID string) ([]*v1.Result, error)

	// ListResultSummaries returns what ListResults returns as summaries: each
	// result's id, recorded, paper_id and schema_version, and rows the count of
	// its rows, without reading them; paperID narrows them, and empty means no
	// filter.
	ListResultSummaries(ctx context.Context, topicID, runID, paperID string) ([]*v1.ResultSummary, error)

	// CreateVocabulary persists one of a run's vocabularies. NotFound if the
	// topic holds no such run. Finished if the run is complete. AlreadyExists
	// if the run holds a vocabulary of the name, or on id collision.
	CreateVocabulary(ctx context.Context, record *v1.Vocabulary) error

	// ListVocabularies returns a run's vocabularies; name narrows them, and
	// empty means no filter.
	ListVocabularies(ctx context.Context, topicID, runID, name string) ([]*v1.Vocabulary, error)

	// CreateReviewSet persists one paper's review set of a run. NotFound if
	// the topic holds no such run. Finished if the run is complete.
	// InvalidContent if paper_id is empty, the run-wide set being
	// CompleteRun's. AlreadyExists if the run holds a review set of the same
	// paper_id, or on id collision.
	CreateReviewSet(ctx context.Context, record *v1.ReviewSet) error

	// CompleteRun persists the run's run-wide review set and its seal as one
	// step, which completes the run: a later read of the run returns it with
	// seal set to the seal as given. NotFound if the topic holds no such run.
	// Finished if the run is complete. InvalidContent if paper_id is not
	// empty, or if the seal does not commit to exactly the run's records with
	// this set, as CheckSeal says. AlreadyExists on id collision.
	CompleteRun(ctx context.Context, record *v1.ReviewSet, seal *v1.Seal) error

	// ListReviewSets returns a run's review sets; paperID narrows them to one
	// paper's, and empty means no filter.
	ListReviewSets(ctx context.Context, topicID, runID, paperID string) ([]*v1.ReviewSet, error)

	// CreateJudgment persists a member's judgment on a run's review item.
	// NotFound if the topic holds no such run. AlreadyExists on id collision.
	CreateJudgment(ctx context.Context, record *v1.Judgment) error

	// ListJudgments returns a run's judgments; userID and itemKey narrow them,
	// and empty means no filter.
	ListJudgments(ctx context.Context, topicID, runID, userID, itemKey string) ([]*v1.Judgment, error)

	// GetApprovedRun returns a run's approved version at revision, or at its
	// latest when revision is 0; a run with none saved returns an ApprovedRun
	// of the topic and run at revision 0, with no removals. NotFound if the
	// topic holds no such run, or the run no such revision.
	GetApprovedRun(ctx context.Context, topicID, runID string, revision uint32) (*v1.ApprovedRun, error)

	// UpdateApprovedRun persists record as the run's next approved revision,
	// keeping every earlier one, and sets record's revision to
	// expectedRevision plus one.
	//
	// NotFound if the topic holds no such run. Incomplete if the run is not
	// complete. StaleRevision if expectedRevision is not the run's latest
	// approved revision, 0 when none is saved; a refusal stores nothing.
	UpdateApprovedRun(ctx context.Context, record *v1.ApprovedRun, expectedRevision uint32) error

	// CreatePaperFilter persists a paper filter's first revision.
	//
	// InvalidContent if the id is not a paper filter id or the revision is not
	// 1. AlreadyExists on id collision.
	CreatePaperFilter(ctx context.Context, record *v1.PaperFilter) error

	// UpdatePaperFilter persists record as the filter's next revision, keeping
	// every earlier one.
	//
	// NotFound if the topic holds no such filter. StaleRevision if record's
	// revision is not one more than the filter's latest; a refusal stores
	// nothing.
	UpdatePaperFilter(ctx context.Context, record *v1.PaperFilter) error

	// GetPaperFilter returns a paper filter at revision, or at its latest when
	// revision is 0. NotFound if the topic holds no such filter or the filter
	// no such revision.
	GetPaperFilter(ctx context.Context, topicID, paperFilterID string, revision uint32) (*v1.PaperFilter, error)

	// ListPaperFilters returns each of a topic's paper filters at its latest
	// revision, in creation order.
	ListPaperFilters(ctx context.Context, topicID string) ([]*v1.PaperFilter, error)
}
