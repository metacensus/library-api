// Package memstore is an in-memory store.Store, store.Remover and
// store.Unsigned; it passes storetest's Run under both Soft and Hard, and its
// RunUnsigned.
//
// It is internal so that exporting a store from the published module is
// decided when a consumer asks, not by an import.
package memstore

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"fmt"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// Store is the in-memory store.Store, and its store.Unsigned. It is not safe
// for concurrent use.
type Store struct {
	verify    *signing.Policy
	usersByID map[string]*v1.UserSigned
	idByEmail map[string]string
	hashByID  map[string]string
	keys      map[string]enrolledKey // key_id -> owner and key
	topics    map[string]*v1.TopicSigned
	props     map[string]map[string]*v1.PropSigned            // topicID -> propID -> prop
	votes     map[string]map[string]map[string]*v1.VoteSigned // topicID -> propID -> userID -> vote

	publications map[string]*v1.Publication
	pubByDOI     map[string]string                     // doi -> publicationID
	pubByPMID    map[string]string                     // pmid -> publicationID
	papers       map[string]map[string]*v1.PaperSigned // topicID -> paperID -> paper
	paperByPub   map[string]map[string]string          // topicID -> publicationID -> paperID

	digests map[string][]byte // anchored record's key -> its store.Digest
}

type enrolledKey struct {
	owner string
	pub   *ecdsa.PublicKey
}

// New returns an empty Store. A nil verify verifies softly; a non-nil one
// checks every user signature against the enrolled key under that policy.
func New(verify *signing.Policy) *Store {
	return &Store{
		verify:    verify,
		usersByID: map[string]*v1.UserSigned{},
		idByEmail: map[string]string{},
		hashByID:  map[string]string{},
		keys:      map[string]enrolledKey{},
		topics:    map[string]*v1.TopicSigned{},
		props:     map[string]map[string]*v1.PropSigned{},
		votes:     map[string]map[string]map[string]*v1.VoteSigned{},

		publications: map[string]*v1.Publication{},
		pubByDOI:     map[string]string{},
		pubByPMID:    map[string]string{},
		papers:       map[string]map[string]*v1.PaperSigned{},
		paperByPub:   map[string]map[string]string{},

		digests: map[string][]byte{},
	}
}

var (
	_ store.Store   = (*Store)(nil)
	_ store.Remover = (*Store)(nil)
)

func (s *Store) authorize(callerID string, content proto.Message, interp *v1.Interpretation, sig *v1.Signature) error {
	k, ok := s.keys[sig.GetKeyId()]
	if !ok || k.owner != callerID {
		return store.Unauthenticated
	}
	if !s.stands(k.pub, content, interp, sig) {
		return store.SignatureInvalid
	}
	return nil
}

func (s *Store) stands(pub *ecdsa.PublicKey, content proto.Message, interp *v1.Interpretation, sig *v1.Signature) bool {
	if s.verify == nil {
		return true
	}
	return signing.VerifyUser(pub, content, interp, sig, *s.verify) == nil
}

// clone: a write after the call must not reach what was stored.
func clone[M proto.Message](m M) M { return proto.Clone(m).(M) }

// voteKey is a vote's key among the anchored records; every other one is keyed
// by its id, which its kind prefixes.
func voteKey(c *v1.Vote) string {
	return "vote:" + c.GetTopicId() + "/" + c.GetPropId() + "/" + c.GetUserId()
}

// read returns a copy of the anchored record stored under key, once its
// content, unless removed, still yields the digest it was written with.
func read[M proto.Message](s *Store, key string, m M) (M, error) {
	r := m.ProtoReflect()
	if !r.Has(r.Descriptor().Fields().ByName("removal")) {
		d, err := store.Digest(m)
		if err != nil || !bytes.Equal(d, s.digests[key]) {
			var zero M
			return zero, fmt.Errorf("memstore: %s no longer yields its digest", key)
		}
	}
	return clone(m), nil
}

// readAll reads every record of byKey, each stored under key(its map key).
func readAll[M proto.Message](s *Store, byKey map[string]M, key func(string) string) ([]M, error) {
	out := make([]M, 0, len(byKey))
	for k, m := range byKey {
		r, err := read(s, key(k), m)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func byID(id string) string { return id }

func (s *Store) EnrollUser(_ context.Context, record *v1.UserSigned, publicKey, passwordHash string) error {
	if _, err := store.ParseID(store.UserID, record.GetId()); err != nil {
		return err
	}
	sig := record.GetUserSignature()
	pub, err := signing.EnrolledKey(publicKey, sig.GetKeyId())
	if err != nil {
		return store.InvalidContent
	}
	if !s.stands(pub, record.GetContent(), record.GetInterpretation(), sig) {
		return store.SignatureInvalid
	}
	if _, taken := s.idByEmail[record.GetContent().GetEmail()]; taken {
		return store.AlreadyExists
	}
	if _, taken := s.usersByID[record.GetId()]; taken {
		return store.AlreadyExists
	}
	if _, taken := s.keys[sig.GetKeyId()]; taken {
		return store.AlreadyExists
	}
	digest, err := store.Digest(record)
	if err != nil {
		return err
	}
	s.digests[record.GetId()] = digest
	s.usersByID[record.GetId()] = clone(record)
	s.idByEmail[record.GetContent().GetEmail()] = record.GetId()
	s.hashByID[record.GetId()] = passwordHash
	s.keys[sig.GetKeyId()] = enrolledKey{owner: record.GetId(), pub: pub}
	return nil
}

func (s *Store) Credential(_ context.Context, email string) (string, string, error) {
	id, ok := s.idByEmail[email]
	if !ok {
		return "", "", store.Unauthenticated
	}
	return id, s.hashByID[id], nil
}

func (s *Store) GetUser(_ context.Context, id string) (*v1.UserSigned, error) {
	u, ok := s.usersByID[id]
	if !ok {
		return nil, store.NotFound
	}
	return read(s, id, u)
}

func (s *Store) ListUsers(_ context.Context) ([]*v1.UserSigned, error) {
	return readAll(s, s.usersByID, byID)
}

func (s *Store) CreateTopic(_ context.Context, callerID string, record *v1.TopicSigned) error {
	if err := s.authorize(callerID, record.GetContent(), record.GetInterpretation(), record.GetUserSignature()); err != nil {
		return err
	}
	if _, err := store.ParseID(store.TopicID, record.GetId()); err != nil {
		return err
	}
	if _, taken := s.topics[record.GetId()]; taken {
		return store.AlreadyExists
	}
	digest, err := store.Digest(record)
	if err != nil {
		return err
	}
	s.digests[record.GetId()] = digest
	s.topics[record.GetId()] = clone(record)
	return nil
}

func (s *Store) GetTopic(_ context.Context, id string) (*v1.TopicSigned, error) {
	t, ok := s.topics[id]
	if !ok {
		return nil, store.NotFound
	}
	return read(s, id, t)
}

func (s *Store) ListTopics(_ context.Context) ([]*v1.TopicSigned, error) {
	return readAll(s, s.topics, byID)
}

func (s *Store) CreateProp(_ context.Context, callerID string, record *v1.PropSigned) error {
	if err := s.authorize(callerID, record.GetContent(), record.GetInterpretation(), record.GetUserSignature()); err != nil {
		return err
	}
	if _, err := store.ParseID(store.PropID, record.GetId()); err != nil {
		return err
	}
	topicID := record.GetContent().GetTopicId()
	if _, ok := s.topics[topicID]; !ok {
		return store.InvalidContent
	}
	if s.props[topicID] == nil {
		s.props[topicID] = map[string]*v1.PropSigned{}
	}
	if _, taken := s.props[topicID][record.GetId()]; taken {
		return store.AlreadyExists
	}
	digest, err := store.Digest(record)
	if err != nil {
		return err
	}
	s.digests[record.GetId()] = digest
	s.props[topicID][record.GetId()] = clone(record)
	return nil
}

func (s *Store) GetProp(_ context.Context, topicID, propID string) (*v1.PropSigned, error) {
	p, ok := s.props[topicID][propID]
	if !ok {
		return nil, store.NotFound
	}
	return read(s, propID, p)
}

func (s *Store) ListProps(_ context.Context, topicID string) ([]*v1.PropSigned, error) {
	return readAll(s, s.props[topicID], byID)
}

func (s *Store) SetVote(_ context.Context, callerID string, record *v1.VoteSigned) error {
	c := record.GetContent()
	if err := s.authorize(callerID, c, record.GetInterpretation(), record.GetUserSignature()); err != nil {
		return err
	}
	// The author is the caller from here, so a user_id that disagrees with one
	// disagrees with the other.
	if c.GetTopicId() == "" || c.GetPropId() == "" || c.GetUserId() == "" || c.GetUserId() != callerID {
		return store.InvalidContent
	}
	if _, ok := s.props[c.GetTopicId()][c.GetPropId()]; !ok {
		return store.InvalidContent
	}
	digest, err := store.Digest(record)
	if err != nil {
		return err
	}
	if s.votes[c.GetTopicId()] == nil {
		s.votes[c.GetTopicId()] = map[string]map[string]*v1.VoteSigned{}
	}
	if s.votes[c.GetTopicId()][c.GetPropId()] == nil {
		s.votes[c.GetTopicId()][c.GetPropId()] = map[string]*v1.VoteSigned{}
	}
	s.digests[voteKey(c)] = digest
	s.votes[c.GetTopicId()][c.GetPropId()][c.GetUserId()] = clone(record)
	return nil
}

func (s *Store) ListVotes(_ context.Context, topicID, propID string) ([]*v1.VoteSigned, error) {
	return readAll(s, s.votes[topicID][propID], func(userID string) string {
		return voteKey(&v1.Vote{TopicId: topicID, PropId: propID, UserId: userID})
	})
}

func (s *Store) CreatePublication(_ context.Context, record *v1.Publication) error {
	if _, err := store.ParseID(store.PublicationID, record.GetId()); err != nil {
		return err
	}
	doi, pmid := record.GetDoi(), record.GetPmid()
	if doi == "" && pmid == "" {
		return store.InvalidContent
	}
	if _, taken := s.publications[record.GetId()]; taken {
		return store.AlreadyExists
	}
	if _, taken := s.pubByDOI[doi]; doi != "" && taken {
		return store.AlreadyExists
	}
	if _, taken := s.pubByPMID[pmid]; pmid != "" && taken {
		return store.AlreadyExists
	}
	s.publications[record.GetId()] = clone(record)
	if doi != "" {
		s.pubByDOI[doi] = record.GetId()
	}
	if pmid != "" {
		s.pubByPMID[pmid] = record.GetId()
	}
	return nil
}

func (s *Store) GetPublication(_ context.Context, id string) (*v1.Publication, error) {
	p, ok := s.publications[id]
	if !ok {
		return nil, store.NotFound
	}
	return clone(p), nil
}

func (s *Store) FindPublication(ctx context.Context, doi, pmid string) (*v1.Publication, error) {
	if id, ok := s.pubByDOI[doi]; doi != "" && ok {
		return s.GetPublication(ctx, id)
	}
	if id, ok := s.pubByPMID[pmid]; pmid != "" && ok {
		return s.GetPublication(ctx, id)
	}
	return nil, store.NotFound
}

func (s *Store) CreatePaper(_ context.Context, callerID string, record *v1.PaperSigned) error {
	if err := s.authorize(callerID, record.GetContent(), record.GetInterpretation(), record.GetUserSignature()); err != nil {
		return err
	}
	if _, err := store.ParseID(store.PaperID, record.GetId()); err != nil {
		return err
	}
	topicID, pubID := record.GetContent().GetTopicId(), record.GetContent().GetPublicationId()
	if _, ok := s.topics[topicID]; !ok {
		return store.InvalidContent
	}
	if _, ok := s.publications[pubID]; !ok {
		return store.InvalidContent
	}
	if s.papers[topicID] == nil {
		s.papers[topicID] = map[string]*v1.PaperSigned{}
		s.paperByPub[topicID] = map[string]string{}
	}
	if _, taken := s.papers[topicID][record.GetId()]; taken {
		return store.AlreadyExists
	}
	if _, taken := s.paperByPub[topicID][pubID]; taken {
		return store.AlreadyExists
	}
	digest, err := store.Digest(record)
	if err != nil {
		return err
	}
	s.digests[record.GetId()] = digest
	s.papers[topicID][record.GetId()] = clone(record)
	s.paperByPub[topicID][pubID] = record.GetId()
	return nil
}

func (s *Store) GetPaper(_ context.Context, topicID, paperID string) (*v1.PaperSigned, error) {
	p, ok := s.papers[topicID][paperID]
	if !ok {
		return nil, store.NotFound
	}
	return read(s, paperID, p)
}

func (s *Store) ListPapers(_ context.Context, topicID string) ([]*v1.PaperSigned, error) {
	return readAll(s, s.papers[topicID], byID)
}

func (s *Store) FindPaper(ctx context.Context, topicID, publicationID string) (*v1.PaperSigned, error) {
	id, ok := s.paperByPub[topicID][publicationID]
	if !ok {
		return nil, store.NotFound
	}
	return s.GetPaper(ctx, topicID, id)
}

func (s *Store) RemoveContent(_ context.Context, record proto.Message, removal *v1.Removal) error {
	if store.FormOf(record) != v1.Form_Anchored {
		return store.InvalidContent
	}
	stored := s.held(record)
	if stored == nil || !proto.Equal(stored, record) {
		return store.NotFound
	}
	if u, ok := stored.(*v1.UserSigned); ok {
		delete(s.idByEmail, u.GetContent().GetEmail())
	}
	if p, ok := stored.(*v1.PaperSigned); ok {
		delete(s.paperByPub[p.GetContent().GetTopicId()], p.GetContent().GetPublicationId())
	}
	m := stored.ProtoReflect()
	fields := m.Descriptor().Fields()
	m.Clear(fields.ByName("content"))
	m.Set(fields.ByName("removal"), protoreflect.ValueOfMessage(clone(removal).ProtoReflect()))
	return nil
}

// Tamper clears the stored content of record, an anchored record the store
// holds, so that it no longer yields the digest it was written with, and
// returns the function that puts it back. It is storetest.Harness.Tamper's
// hook for this store.
func (s *Store) Tamper(record proto.Message) (restore func()) {
	stored := s.held(record)
	if stored == nil {
		return func() {}
	}
	m := stored.ProtoReflect()
	content := m.Descriptor().Fields().ByName("content")
	was := m.Get(content)
	m.Clear(content)
	return func() { m.Set(content, was) }
}

// held is the stored anchored record that record names, or nil.
func (s *Store) held(record proto.Message) proto.Message {
	var held proto.Message
	var ok bool
	switch r := record.(type) {
	case *v1.UserSigned:
		held, ok = s.usersByID[r.GetId()]
	case *v1.TopicSigned:
		held, ok = s.topics[r.GetId()]
	case *v1.PropSigned:
		held, ok = s.props[r.GetContent().GetTopicId()][r.GetId()]
	case *v1.PaperSigned:
		held, ok = s.papers[r.GetContent().GetTopicId()][r.GetId()]
	case *v1.VoteSigned:
		c := r.GetContent()
		held, ok = s.votes[c.GetTopicId()][c.GetPropId()][c.GetUserId()]
	}
	if !ok {
		return nil
	}
	return held
}
