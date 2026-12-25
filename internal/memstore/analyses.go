package memstore

import (
	"context"
	"slices"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// spec is one analysis spec's revisions, oldest first, their confirmations by
// revision, and its conversation: the sandbox its session opened in, which is
// Unspecified until the first message, the messages in seq order, and the
// session's state and since, Unspecified until the first message.
type spec struct {
	revisions     []*v1.AnalysisSpec
	confirmations map[uint32]*v1.AnalysisConfirmation
	session       v1.AnalysisSandbox_Kind
	messages      []*v1.AnalysisChatMessage
	state         v1.AnalysisSession_State
	since         time.Time
}

func (s *spec) latest() *v1.AnalysisSpec { return s.revisions[len(s.revisions)-1] }

// at is the spec at revision with its confirmation, or nil if it has none
// such.
func (s *spec) at(revision uint32) *v1.AnalysisSpec {
	if revision == 0 {
		revision = s.latest().GetRevision()
	}
	if revision > uint32(len(s.revisions)) {
		return nil
	}
	out := proto.Clone(s.revisions[revision-1]).(*v1.AnalysisSpec)
	if c := s.confirmations[revision]; c != nil {
		out.Confirmation = proto.Clone(c).(*v1.AnalysisConfirmation)
	}
	return out
}

// analysis is one analysis and the runner it is bound to.
type analysis struct {
	record *v1.Analysis
	runner string
}

func (s *Store) spec(topicID, specID string) *spec {
	return find(s.specs, func(sp *spec) bool {
		r := sp.revisions[0]
		return r.GetTopicId() == topicID && r.GetId() == specID
	})
}

func (s *Store) analysis(topicID, analysisID string) *analysis {
	return find(s.analyses, func(a *analysis) bool {
		return a.record.GetTopicId() == topicID && a.record.GetId() == analysisID
	})
}

func (s *Store) CreateAnalysisSpec(_ context.Context, record *v1.AnalysisSpec) error {
	if _, err := store.ParseID(store.AnalysisSpecID, record.GetId()); err != nil {
		return err
	}
	if record.GetRevision() != 1 {
		return store.InvalidContent
	}
	if slices.ContainsFunc(s.specs, func(sp *spec) bool { return sp.revisions[0].GetId() == record.GetId() }) {
		return store.AlreadyExists
	}
	s.specs = append(s.specs, &spec{
		revisions:     []*v1.AnalysisSpec{stripped(record)},
		confirmations: map[uint32]*v1.AnalysisConfirmation{},
	})
	return nil
}

func (s *Store) UpdateAnalysisSpec(_ context.Context, record *v1.AnalysisSpec) error {
	sp := s.spec(record.GetTopicId(), record.GetId())
	if sp == nil {
		return store.NotFound
	}
	if record.GetRevision() != sp.latest().GetRevision()+1 {
		return store.StaleRevision
	}
	if sp.session != v1.AnalysisSandbox_Unspecified && record.GetSandbox() != sp.session {
		return store.SandboxChanged
	}
	sp.revisions = append(sp.revisions, stripped(record))
	return nil
}

// stripped is a copy of record without its confirmation, which a spec reads
// from its confirmations.
func stripped(record *v1.AnalysisSpec) *v1.AnalysisSpec {
	out := proto.Clone(record).(*v1.AnalysisSpec)
	out.Confirmation = nil
	return out
}

func (s *Store) GetAnalysisSpec(_ context.Context, topicID, specID string, revision uint32) (*v1.AnalysisSpec, error) {
	sp := s.spec(topicID, specID)
	if sp == nil {
		return nil, store.NotFound
	}
	out := sp.at(revision)
	if out == nil {
		return nil, store.NotFound
	}
	return out, nil
}

func (s *Store) ListAnalysisSpecs(_ context.Context, topicID string) ([]*v1.AnalysisSpec, error) {
	var out []*v1.AnalysisSpec
	for _, sp := range s.specs {
		if sp.revisions[0].GetTopicId() == topicID {
			out = append(out, sp.at(0))
		}
	}
	return out, nil
}

func (s *Store) SetAnalysisConfirmation(_ context.Context, record *v1.AnalysisConfirmation) error {
	sp := s.spec(record.GetTopicId(), record.GetAnalysisSpecId())
	if sp == nil {
		return store.NotFound
	}
	if record.GetRevision() != sp.latest().GetRevision() {
		return store.StaleRevision
	}
	sp.confirmations[record.GetRevision()] = proto.Clone(record).(*v1.AnalysisConfirmation)
	return nil
}

func (s *Store) CreateAnalysis(_ context.Context, record *v1.Analysis, runnerID string) error {
	if _, err := store.ParseID(store.AnalysisID, record.GetId()); err != nil {
		return err
	}
	sp := s.spec(record.GetTopicId(), record.GetAnalysisSpecId())
	if sp == nil || record.GetSpecRevision() == 0 || sp.at(record.GetSpecRevision()) == nil {
		return store.NotFound
	}
	if sp.confirmations[record.GetSpecRevision()] == nil {
		return store.Unconfirmed
	}
	if slices.ContainsFunc(s.analyses, func(a *analysis) bool { return a.record.GetId() == record.GetId() }) {
		return store.AlreadyExists
	}
	s.analyses = append(s.analyses, &analysis{record: proto.Clone(record).(*v1.Analysis), runner: runnerID})
	return nil
}

func (s *Store) GetAnalysis(_ context.Context, topicID, analysisID string) (*v1.Analysis, error) {
	a := s.analysis(topicID, analysisID)
	if a == nil {
		return nil, store.NotFound
	}
	return proto.Clone(a.record).(*v1.Analysis), nil
}

func (s *Store) AnalysisRunner(_ context.Context, topicID, analysisID string) (string, error) {
	a := s.analysis(topicID, analysisID)
	if a == nil {
		return "", store.NotFound
	}
	return a.runner, nil
}

func (s *Store) ListAnalyses(_ context.Context, topicID string) ([]*v1.Analysis, error) {
	var out []*v1.Analysis
	for _, a := range s.analyses {
		if a.record.GetTopicId() == topicID {
			out = append(out, proto.Clone(a.record).(*v1.Analysis))
		}
	}
	return out, nil
}

func (s *Store) UpdateAnalysis(_ context.Context, callerID string, record *v1.Analysis) error {
	a := s.analysis(record.GetTopicId(), record.GetId())
	switch {
	case a == nil:
		return store.NotFound
	case callerID != a.runner:
		return store.NotRunner
	case a.record.GetStatus() != v1.Analysis_Running:
		return store.Finished
	}
	a.record = proto.Clone(record).(*v1.Analysis)
	return nil
}

func (s *Store) SendAnalysisChatMessage(_ context.Context, record *v1.AnalysisChatMessage) error {
	sp := s.spec(record.GetTopicId(), record.GetAnalysisSpecId())
	if sp == nil {
		return store.NotFound
	}
	if sp.session == v1.AnalysisSandbox_Unspecified {
		if sp.latest().GetSandbox() == v1.AnalysisSandbox_Unspecified {
			return store.SandboxRequired
		}
		sp.session = sp.latest().GetSandbox()
	}
	sp.appendMessage(record)
	if sp.state != v1.AnalysisSession_Reading {
		sp.state, sp.since = v1.AnalysisSession_Reading, record.GetRecorded().AsTime()
	}
	return nil
}

func (s *Store) ReplyAnalysisChatMessage(_ context.Context, record *v1.AnalysisChatMessage) error {
	sp := s.spec(record.GetTopicId(), record.GetAnalysisSpecId())
	switch {
	case sp == nil:
		return store.NotFound
	case sp.session == v1.AnalysisSandbox_Unspecified:
		return store.NotRunner
	}
	if err := answers(sp.messages, record.GetInReplyTo()); err != nil {
		return err
	}
	if p := record.GetProposal(); p != nil {
		switch {
		case p.GetBaseRevision() != sp.latest().GetRevision():
			return store.StaleRevision
		case p.GetSandbox() != sp.session:
			return store.SandboxChanged
		}
	}
	sp.appendMessage(record)
	if sp.answered() {
		sp.state, sp.since = v1.AnalysisSession_Idle, record.GetRecorded().AsTime()
	}
	return nil
}

// answered reports whether every member message has the agent's reply.
func (sp *spec) answered() bool {
	return !slices.ContainsFunc(sp.messages, func(m *v1.AnalysisChatMessage) bool {
		return m.GetRole() == v1.AnalysisChatMessage_Member && answers(sp.messages, m.GetSeq()) == nil
	})
}

// appendMessage stores a copy of record as the spec's next message, setting record's
// seq.
func (sp *spec) appendMessage(record *v1.AnalysisChatMessage) {
	record.Seq = uint32(len(sp.messages)) + 1
	sp.messages = append(sp.messages, proto.Clone(record).(*v1.AnalysisChatMessage))
}

func (s *Store) ListAnalysisChatMessages(_ context.Context, topicID, specID string, after uint32) ([]*v1.AnalysisChatMessage, error) {
	sp := s.spec(topicID, specID)
	if sp == nil {
		return nil, store.NotFound
	}
	return clones(sp.messages, func(m *v1.AnalysisChatMessage) bool { return m.GetSeq() > after }), nil
}

func (s *Store) AnalysisSessionSandbox(_ context.Context, topicID, specID string) (v1.AnalysisSandbox_Kind, error) {
	sp := s.spec(topicID, specID)
	if sp == nil {
		return v1.AnalysisSandbox_Unspecified, store.NotFound
	}
	return sp.session, nil
}

func (s *Store) GetAnalysisSession(_ context.Context, topicID, specID string) (*v1.AnalysisSession, error) {
	sp := s.spec(topicID, specID)
	if sp == nil {
		return nil, store.NotFound
	}
	if sp.state == v1.AnalysisSession_Unspecified {
		return &v1.AnalysisSession{TopicId: topicID, AnalysisSpecId: specID, State: v1.AnalysisSession_Idle}, nil
	}
	return &v1.AnalysisSession{TopicId: topicID, AnalysisSpecId: specID, State: sp.state, Since: timestamppb.New(sp.since)}, nil
}

func (s *Store) FailAnalysisSession(_ context.Context, topicID, specID string, at time.Time) error {
	sp := s.spec(topicID, specID)
	switch {
	case sp == nil:
		return store.NotFound
	case sp.answered() || sp.state == v1.AnalysisSession_Failed:
		return nil
	}
	sp.state, sp.since = v1.AnalysisSession_Failed, at
	return nil
}
