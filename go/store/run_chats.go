package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// RunChats is the seam for each member's conversation with an agent about a
// run, Unsigned (FormOf): nothing beneath it verifies a signature. It sits
// beside Runs and reads the approved version Runs holds, so one backend holds
// both. Every message is fully minted above this seam but its seq, which the
// store sets, from 1 for each (run, member): topic_id, run_id, user_id as the
// member whose conversation it is, recorded and role. Above it are also
// checked that the caller is a member of the topic or the agent bound to
// replies, and that the content is what run_chat.proto lets a message hold.
// Each write's checks against stored state and its store happen as one step.
type RunChats interface {
	// SendRunChatMessage persists a member's message as the next of their
	// conversation on the run, setting its seq.
	//
	// NotFound if the topic holds no such run.
	SendRunChatMessage(ctx context.Context, record *v1.RunChatMessage) error

	// ReplyRunChatMessage persists the agent's reply as the next message of
	// the conversation of record's user_id, setting its seq. Its in_reply_to
	// is stored as given.
	//
	// NotFound if the topic holds no such run, or that member has sent no
	// message on it. Then InvalidContent if in_reply_to is the seq of no
	// member message of that conversation, 0 among them, and AlreadyExists if
	// that message already has the agent's reply, so a retried reply that
	// landed reads AlreadyExists whatever became of its proposal's base. Then,
	// for a proposal, StaleRevision if its base_revision is not the run's
	// latest approved revision, 0 when none is saved. These checks and the
	// write are one step: of concurrent replies to one member message, one is
	// stored and the rest are AlreadyExists.
	ReplyRunChatMessage(ctx context.Context, record *v1.RunChatMessage) error

	// ListRunChatMessages returns the messages of userID's conversation on the
	// run whose seq is greater than after, in seq order; none for a member who
	// has sent none. NotFound if the topic holds no such run.
	ListRunChatMessages(ctx context.Context, topicID, runID, userID string, after uint32) ([]*v1.RunChatMessage, error)
}
