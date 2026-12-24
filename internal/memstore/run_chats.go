package memstore

import (
	"context"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
)

func (s *Store) SendRunChatMessage(_ context.Context, record *v1.RunChatMessage) error {
	r, err := s.heldRun(record.GetTopicId(), record.GetRunId())
	if err != nil {
		return err
	}
	r.appendChat(record)
	return nil
}

func (s *Store) ReplyRunChatMessage(_ context.Context, record *v1.RunChatMessage) error {
	r, err := s.heldRun(record.GetTopicId(), record.GetRunId())
	switch {
	case err != nil:
		return err
	case len(r.chats[record.GetUserId()]) == 0:
		return store.NotFound
	}
	if err := answers(r.chats[record.GetUserId()], record.GetInReplyTo()); err != nil {
		return err
	}
	if p := record.GetProposal(); p != nil && p.GetBaseRevision() != r.latestApproved() {
		return store.StaleRevision
	}
	r.appendChat(record)
	return nil
}

// appendChat stores a copy of record as the next message of its member's
// conversation, setting record's seq.
func (r *run) appendChat(record *v1.RunChatMessage) {
	chat := r.chats[record.GetUserId()]
	record.Seq = uint32(len(chat)) + 1 //nolint:gosec // a conversation's messages fit far under 2^32
	r.chats[record.GetUserId()] = append(chat, proto.Clone(record).(*v1.RunChatMessage))
}

func (s *Store) ListRunChatMessages(_ context.Context, topicID, runID, userID string, after uint32) ([]*v1.RunChatMessage, error) {
	r, err := s.heldRun(topicID, runID)
	if err != nil {
		return nil, err
	}
	return clones(r.chats[userID], func(m *v1.RunChatMessage) bool { return m.GetSeq() > after }), nil
}

// chatMessage is a message of either conversation, a run's or a spec's.
type chatMessage interface {
	GetSeq() uint32
	GetRole() v1.AnalysisChatMessage_Role
	GetInReplyTo() uint32
}

// answers is InvalidContent unless seq is a member message of the
// conversation, and AlreadyExists once the agent has replied to it.
func answers[M chatMessage](conversation []M, seq uint32) error {
	if !slices.ContainsFunc(conversation, func(m M) bool {
		return m.GetSeq() == seq && m.GetRole() == v1.AnalysisChatMessage_Member
	}) {
		return store.InvalidContent
	}
	if slices.ContainsFunc(conversation, func(m M) bool {
		return m.GetRole() == v1.AnalysisChatMessage_Agent && m.GetInReplyTo() == seq
	}) {
		return store.AlreadyExists
	}
	return nil
}
