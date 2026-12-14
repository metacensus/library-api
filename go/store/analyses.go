package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Analyses is the seam for analysis specs, their confirmations and analyses,
// all Unsigned (FormOf): nothing beneath it verifies a signature, and a
// chain-backed Store does not implement it. Every record is fully minted above
// this seam: ids, recorded, user_id as the caller, a spec's revision, preview
// and changes, and an analysis's cautions. Above it are also checked that the
// caller is a member of the topic and that the content is what analysis.proto
// lets a spec or an analysis hold. A backend keys each record by its id under
// the topic_id it is given, and holds it for any topic_id. Each write's checks
// against stored state and its store happen as one step.
type Analyses interface {
	// CreateAnalysisSpec persists a spec's first revision.
	//
	// InvalidContent if the id is not an analysis spec id or the revision is
	// not 1. AlreadyExists on id collision.
	CreateAnalysisSpec(ctx context.Context, record *v1.AnalysisSpec) error

	// UpdateAnalysisSpec persists record as the spec's next revision, keeping
	// every earlier one.
	//
	// NotFound if the topic holds no such spec. StaleRevision if record's
	// revision is not one more than the spec's latest.
	UpdateAnalysisSpec(ctx context.Context, record *v1.AnalysisSpec) error

	// GetAnalysisSpec returns a spec at revision, or at its latest when
	// revision is 0, with confirmation set to that revision's, or unset when no
	// member has confirmed it. NotFound if the topic holds no such spec or the
	// spec no such revision.
	GetAnalysisSpec(ctx context.Context, topicID, specID string, revision uint32) (*v1.AnalysisSpec, error)

	// ListAnalysisSpecs returns each of a topic's specs at its latest
	// revision, as GetAnalysisSpec returns it, in creation order.
	ListAnalysisSpecs(ctx context.Context, topicID string) ([]*v1.AnalysisSpec, error)

	// SetAnalysisConfirmation replaces the confirmation of (analysis_spec_id,
	// revision), or sets the first.
	//
	// NotFound if the topic holds no such spec. StaleRevision if revision is
	// not the spec's latest.
	SetAnalysisConfirmation(ctx context.Context, record *v1.AnalysisConfirmation) error

	// CreateAnalysis persists an analysis bound to runnerID, the one caller
	// UpdateAnalysis accepts.
	//
	// InvalidContent if the id is not an analysis id. NotFound if the topic
	// holds no such spec or the spec no such revision. Unconfirmed if no
	// member has confirmed the revision. AlreadyExists on id collision.
	CreateAnalysis(ctx context.Context, record *v1.Analysis, runnerID string) error

	// GetAnalysis returns one analysis of a topic. NotFound if the topic holds
	// no such analysis.
	GetAnalysis(ctx context.Context, topicID, analysisID string) (*v1.Analysis, error)

	// AnalysisRunner returns the runner an analysis was created with. NotFound
	// if the topic holds no such analysis.
	AnalysisRunner(ctx context.Context, topicID, analysisID string) (string, error)

	// ListAnalyses returns every analysis of a topic, in creation order.
	ListAnalyses(ctx context.Context, topicID string) ([]*v1.Analysis, error)

	// UpdateAnalysis replaces an analysis whole with record, posted by
	// callerID.
	//
	// NotFound if the topic holds no such analysis. NotRunner if callerID is
	// not the runner it was created with, then Finished if it is no longer
	// Running; a refusal stores nothing.
	UpdateAnalysis(ctx context.Context, callerID string, record *v1.Analysis) error
}
