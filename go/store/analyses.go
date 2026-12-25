package store

import (
	"context"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Analyses is the seam for analysis specs, their confirmations, analyses and
// each spec's conversation, all Unsigned (FormOf): nothing beneath it verifies
// a signature, and a chain-backed Store does not implement it. Every record is
// fully minted above this seam: ids, recorded, user_id as the caller, a spec's
// revision, preview and changes, an analysis's cautions, and a message's role,
// but its seq, which the store sets. Above it are also checked that the caller
// is a member of the topic and that the content is what analysis.proto lets a
// spec, an analysis or a message hold. A backend keys each record by its id
// under the topic_id it is given, and holds it for any topic_id. Each write's
// checks against stored state and its store happen as one step.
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
	// revision is not one more than the spec's latest. SandboxChanged if the
	// spec has a session and record's sandbox is not the session's; a stale
	// revision is refused first.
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

	// SendAnalysisChatMessage persists a member's message as the spec's next,
	// setting its seq, from 1. The first opens the spec's session in its
	// latest revision's sandbox. In the same step it sets the session Reading
	// since the message's recorded, unless the session is already Reading.
	//
	// NotFound if the topic holds no such spec. SandboxRequired if it opens
	// the session and that sandbox is Unspecified.
	SendAnalysisChatMessage(ctx context.Context, record *v1.AnalysisChatMessage) error

	// ReplyAnalysisChatMessage persists the agent's reply as the spec's next
	// message, setting its seq. Its in_reply_to is stored as given. In the same
	// step, once every member message has its reply, it sets the session Idle
	// since the reply's recorded, and otherwise leaves the session as it is.
	//
	// NotFound if the topic holds no such spec. NotRunner if the spec has no
	// session. Then InvalidContent if in_reply_to is the seq of no member
	// message of the spec's, 0 among them, and AlreadyExists if that message
	// already has the agent's reply, so a retried reply that landed reads
	// AlreadyExists whatever became of its proposal's base and sandbox. Then,
	// for a proposal, StaleRevision if its base_revision is not the spec's
	// latest, and SandboxChanged if its sandbox is not the session's. These
	// checks and the write are one step: of concurrent replies to one member
	// message, one is stored and the rest are AlreadyExists.
	ReplyAnalysisChatMessage(ctx context.Context, record *v1.AnalysisChatMessage) error

	// ListAnalysisChatMessages returns the spec's messages whose seq is greater
	// than after, in seq order. NotFound if the topic holds no such spec.
	ListAnalysisChatMessages(ctx context.Context, topicID, specID string, after uint32) ([]*v1.AnalysisChatMessage, error)

	// AnalysisSessionSandbox returns the sandbox the spec's session opened in,
	// or Unspecified when it has none. NotFound if the topic holds no such
	// spec.
	AnalysisSessionSandbox(ctx context.Context, topicID, specID string) (v1.AnalysisSandbox_Kind, error)

	// GetAnalysisSession returns the spec's session state and since; a spec
	// with no message is Idle, with since unset. NotFound if the topic holds
	// no such spec.
	GetAnalysisSession(ctx context.Context, topicID, specID string) (*v1.AnalysisSession, error)

	// FailAnalysisSession records the backend's report that a member message
	// reached no agent, or that the agent stopped without replying: it sets
	// the session Failed since at, unless every member message has its reply,
	// when it stores nothing. An already Failed session keeps its since.
	// NotFound if the topic holds no such spec.
	FailAnalysisSession(ctx context.Context, topicID, specID string, at time.Time) error
}
