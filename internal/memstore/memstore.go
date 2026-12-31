// Package memstore is an in-memory store.Store, store.Remover,
// store.Unsigned, store.Files, store.Bytes, store.Protocols, store.Reviews,
// store.Analyses, store.Runs, store.RunChats, store.DeviceLinks and
// store.KeyRequests; it passes storetest's Run under both Soft and Hard, its
// RunUnsigned, its RunFiles, its RunBytes, its RunProtocols, its RunReviews,
// its RunAnalyses, its RunRuns, its RunRunChats, and its RunDeviceLinks and
// RunKeyRequests under both.
//
// It is internal so that exporting a store from the published module is
// decided when a consumer asks, not by an import.
package memstore

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Store is the in-memory store.Store, and its store.Unsigned, store.Files, store.Bytes,
// store.Protocols, store.Reviews, store.Analyses, store.Runs, store.RunChats,
// store.DeviceLinks and store.KeyRequests. It is not safe for concurrent use.
type Store struct {
	verify    *signing.Policy
	usersByID map[string]*v1.UserSigned
	idByEmail map[string]string
	keys      map[string]enrolledKey        // key_id -> owner and key
	enrolled  map[string][]*v1.KeySigned    // userID -> keys enrolled through EnrollKey, oldest first
	creds     map[string]*v1.CredentialList // userID -> the account's credentials, sign-up key's first
	topics    map[string]*v1.TopicSigned
	props     map[string]map[string]*v1.PropSigned            // topicID -> propID -> prop
	votes     map[string]map[string]map[string]*v1.VoteSigned // topicID -> propID -> userID -> vote

	publications map[string]*v1.Publication
	papers       map[string]map[string]*v1.Paper // topicID -> paperID -> paper
	paperByPub   map[string]map[string]string    // topicID -> publicationID -> paperID

	versions map[string]*v1.PublicationVersion
	files    map[string]*v1.PublicationFile
	bytes    map[string][]byte // sha256 -> body

	protocols     map[string]*v1.Protocol // topicID -> protocol
	registrations []registration          // every topic's, in the order written

	methodologies []*v1.Methodology
	questions     []*v1.Question
	reviews       map[string]*review // questionID -> its holds, answers and grades

	specs    []*spec
	analyses []*analysis

	runs     map[string]*run // runID -> the run and what it holds
	runOrder []string        // runIDs, oldest first

	paperFilters [][]*v1.PaperFilter // each filter's revisions, oldest first; filters in creation order

	revoked map[string]bool                      // key_id -> revoked, apart from the record a removal clears
	revokes map[string][]*v1.KeyRevocationSigned // userID -> revocations, oldest first

	links       map[string]*v1.DeviceLink // linkID -> the link, expired or not until a create sweeps it
	keyRequests map[string]*keyRequest    // request id -> the request, expired or not until a create sweeps it
	now         func() time.Time          // the clock a link's or a request's expiry reads
}

// registration is a stored protocol registration with the keys its content
// held when written: removal clears the content, and listing still finds it by them.
type registration struct {
	topicID, protocolID string
	challenge           []byte
	record              *v1.ProtocolRegistrationSigned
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
		keys:      map[string]enrolledKey{},
		enrolled:  map[string][]*v1.KeySigned{},
		creds:     map[string]*v1.CredentialList{},
		revoked:   map[string]bool{},
		revokes:   map[string][]*v1.KeyRevocationSigned{},
		topics:    map[string]*v1.TopicSigned{},
		props:     map[string]map[string]*v1.PropSigned{},
		votes:     map[string]map[string]map[string]*v1.VoteSigned{},

		publications: map[string]*v1.Publication{},
		papers:       map[string]map[string]*v1.Paper{},
		paperByPub:   map[string]map[string]string{},

		versions: map[string]*v1.PublicationVersion{},
		files:    map[string]*v1.PublicationFile{},
		bytes:    map[string][]byte{},

		protocols: map[string]*v1.Protocol{},

		reviews: map[string]*review{},

		runs: map[string]*run{},

		links:       map[string]*v1.DeviceLink{},
		keyRequests: map[string]*keyRequest{},
		now:         time.Now,
	}
}

var (
	_ store.Store    = (*Store)(nil)
	_ store.Remover  = (*Store)(nil)
	_ store.Unsigned = (*Store)(nil)
	_ store.Files    = (*Store)(nil)
	_ store.Bytes    = (*Store)(nil)

	_ store.Protocols = (*Store)(nil)
	_ store.Reviews   = (*Store)(nil)
	_ store.Analyses  = (*Store)(nil)
	_ store.Runs      = (*Store)(nil)
	_ store.RunChats  = (*Store)(nil)

	_ store.DeviceLinks = (*Store)(nil)
	_ store.KeyRequests = (*Store)(nil)
)

// authorize holds a write's user signature to callerID, then to its key, then
// to the window around recorded, in the order store.Store states.
func (s *Store) authorize(callerID string, content proto.Message, interp *v1.Interpretation, sig *v1.Signature, recorded *timestamppb.Timestamp) error {
	k, ok := s.keys[sig.GetKeyId()]
	if !ok || k.owner != callerID || s.usersByID[k.owner].GetRemoval() != nil || s.revoked[sig.GetKeyId()] {
		return store.Unauthenticated
	}
	if !s.stands(k.pub, content, interp, sig) {
		return store.SignatureInvalid
	}
	return store.Timely(sig, recorded)
}

func (s *Store) stands(pub *ecdsa.PublicKey, content proto.Message, interp *v1.Interpretation, sig *v1.Signature) bool {
	if s.verify == nil {
		return true
	}
	return signing.VerifyUser(pub, content, interp, sig, *s.verify) == nil
}

// clone: a write after the call must not reach what was stored.
func clone[M proto.Message](m M) M { return proto.Clone(m).(M) }

// read returns a copy of the anchored record m, once its content, unless
// removed, still yields the challenge its user signature carries.
func read[M proto.Message](m M) (M, error) {
	r := m.ProtoReflect()
	if !r.Has(r.Descriptor().Fields().ByName("removal")) {
		if err := yieldsChallenge(m); err != nil {
			var zero M
			return zero, err
		}
	}
	return clone(m), nil
}

// yieldsChallenge checks that m's content recomputes the challenge in its user
// signature's clientDataJSON.
func yieldsChallenge(m proto.Message) error {
	r := m.ProtoReflect()
	name := r.Descriptor().FullName()
	d, err := store.Digest(m)
	if err != nil {
		return fmt.Errorf("memstore: %s no longer yields its signature's challenge", name)
	}
	sig := r.Get(r.Descriptor().Fields().ByName("user_signature")).Message().Interface().(*v1.Signature)
	if err := signing.CarriesChallenge(sig.GetAssertion(), d); err != nil {
		return fmt.Errorf("memstore: %s no longer yields its signature's challenge: %w", name, err)
	}
	return nil
}

// admit refuses a record to write whose content is missing or whose user
// signature does not carry the challenge its content yields.
func admit(record proto.Message) error {
	if _, err := store.Digest(record); err != nil {
		return err
	}
	if err := yieldsChallenge(record); err != nil {
		return fmt.Errorf("%w: %v", store.SignatureInvalid, err)
	}
	return nil
}

// readAll reads every record of byKey.
func readAll[M proto.Message](byKey map[string]M) ([]M, error) {
	out := make([]M, 0, len(byKey))
	for _, m := range byKey {
		r, err := read(m)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) CreateAccount(_ context.Context, record *v1.UserSigned, publicKey, credentialID, userHandle string) error {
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
	if err := store.Timely(sig, record.GetRecorded()); err != nil {
		return err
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
	if err := admit(record); err != nil {
		return err
	}
	s.usersByID[record.GetId()] = clone(record)
	s.idByEmail[record.GetContent().GetEmail()] = record.GetId()
	s.keys[sig.GetKeyId()] = enrolledKey{owner: record.GetId(), pub: pub}
	s.creds[record.GetId()] = &v1.CredentialList{
		Items:      []*v1.Credential{{CredentialId: credentialID, KeyId: sig.GetKeyId()}},
		UserHandle: userHandle,
	}
	return nil
}

func (s *Store) Authenticate(_ context.Context, keyIDs []string, challenge []byte, assertion *v1.Signature_Assertion) (string, error) {
	if len(keyIDs) == 0 {
		return "", store.Unauthenticated
	}
	for _, keyID := range keyIDs {
		k, ok := s.keys[keyID]
		if !ok {
			continue
		}
		if s.usersByID[k.owner].GetRemoval() != nil {
			return "", store.UnknownKey
		}
		if s.revoked[keyID] || assertion == nil || s.verify != nil && signing.VerifyAssertion(k.pub, assertion, challenge, *s.verify) != nil {
			return "", store.Unauthenticated
		}
		return k.owner, nil
	}
	return "", store.UnknownKey
}

func (s *Store) GetUser(_ context.Context, id string) (*v1.UserSigned, error) {
	u, ok := s.usersByID[id]
	if !ok {
		return nil, store.NotFound
	}
	return read(u)
}

func (s *Store) ListUsers(_ context.Context) ([]*v1.UserSigned, error) {
	return readAll(s.usersByID)
}

func (s *Store) EnrollKey(_ context.Context, callerID string, record *v1.KeySigned, possession *v1.Signature) error {
	if err := s.authorize(callerID, record.GetContent(), record.GetInterpretation(), record.GetUserSignature(), record.GetRecorded()); err != nil {
		return err
	}
	if _, err := store.ParseID(store.KeyID, record.GetId()); err != nil {
		return err
	}
	c := record.GetContent()
	pub, err := signing.EnrolledKey(c.GetPublicKey(), possession.GetKeyId())
	if err != nil || c.GetUserId() != callerID {
		return store.InvalidContent
	}
	// Possession commits to the account, so its challenge is held to this
	// content under either policy, as admit holds user_signature's.
	challenge, err := signing.UserChallenge(c, record.GetInterpretation(), possession.GetKeyId(), possession.GetTime())
	if err != nil || signing.CarriesChallenge(possession.GetAssertion(), challenge) != nil || !s.stands(pub, c, record.GetInterpretation(), possession) {
		return store.SignatureInvalid
	}
	if _, taken := s.keys[possession.GetKeyId()]; taken {
		return store.AlreadyExists
	}
	for _, held := range s.enrolled {
		for _, k := range held {
			if k.GetId() == record.GetId() {
				return store.AlreadyExists
			}
		}
	}
	if err := admit(record); err != nil {
		return err
	}
	s.keys[possession.GetKeyId()] = enrolledKey{owner: callerID, pub: pub}
	s.enrolled[callerID] = append(s.enrolled[callerID], clone(record))
	creds := s.creds[callerID]
	creds.Items = append(creds.Items, &v1.Credential{CredentialId: c.GetCredentialId(), KeyId: possession.GetKeyId()})
	return nil
}

func (s *Store) ListKeys(_ context.Context, userID string) ([]*v1.KeySigned, error) {
	out := make([]*v1.KeySigned, 0, len(s.enrolled[userID]))
	for _, k := range s.enrolled[userID] {
		r, err := read(k)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) ListCredentials(_ context.Context, userID string) (*v1.CredentialList, error) {
	creds, ok := s.creds[userID]
	if !ok {
		return nil, store.NotFound
	}
	out := clone(creds)
	out.Items = slices.DeleteFunc(out.Items, func(c *v1.Credential) bool { return s.revoked[c.GetKeyId()] })
	return out, nil
}

func (s *Store) CreateKeyRevocation(_ context.Context, callerID string, record *v1.KeyRevocationSigned) error {
	if err := s.authorize(callerID, record.GetContent(), record.GetInterpretation(), record.GetUserSignature(), record.GetRecorded()); err != nil {
		return err
	}
	if _, err := store.ParseID(store.KeyRevocationID, record.GetId()); err != nil {
		return err
	}
	if record.GetRecorded().AsTime().IsZero() {
		return store.InvalidContent
	}
	named := record.GetContent().GetKeyIds()
	if len(named) == 0 || record.GetContent().GetUserId() != callerID {
		return store.InvalidContent
	}
	for i, keyID := range named {
		if slices.Contains(named[:i], keyID) || s.keys[keyID].owner != callerID {
			return store.InvalidContent
		}
	}
	if s.liveKeysLeft(callerID, named) < 2 {
		return store.InvalidContent
	}
	for _, keyID := range named {
		if s.revoked[keyID] {
			return store.AlreadyExists
		}
	}
	for _, held := range s.revokes {
		for _, r := range held {
			if r.GetId() == record.GetId() {
				return store.AlreadyExists
			}
		}
	}
	if err := admit(record); err != nil {
		return err
	}
	for _, keyID := range named {
		s.revoked[keyID] = true
	}
	s.revokes[callerID] = append(s.revokes[callerID], clone(record))
	return nil
}

// liveKeysLeft counts the live keys of userID's account beyond those named.
func (s *Store) liveKeysLeft(userID string, named []string) int {
	n := 0
	for keyID, k := range s.keys {
		if k.owner == userID && !s.revoked[keyID] && !slices.Contains(named, keyID) {
			n++
		}
	}
	return n
}

func (s *Store) ListKeyRevocations(_ context.Context, userID string) ([]*v1.KeyRevocationSigned, error) {
	out := make([]*v1.KeyRevocationSigned, 0, len(s.revokes[userID]))
	for _, r := range s.revokes[userID] {
		got, err := read(r)
		if err != nil {
			return nil, err
		}
		out = append(out, got)
	}
	return out, nil
}

func (s *Store) CreateTopic(_ context.Context, callerID string, record *v1.TopicSigned) error {
	if err := s.authorize(callerID, record.GetContent(), record.GetInterpretation(), record.GetUserSignature(), record.GetRecorded()); err != nil {
		return err
	}
	if record.GetAuthorId() != callerID {
		return store.InvalidContent
	}
	if _, err := store.ParseID(store.TopicID, record.GetId()); err != nil {
		return err
	}
	if _, taken := s.topics[record.GetId()]; taken {
		return store.AlreadyExists
	}
	if err := admit(record); err != nil {
		return err
	}
	s.topics[record.GetId()] = clone(record)
	return nil
}

func (s *Store) GetTopic(_ context.Context, id string) (*v1.TopicSigned, error) {
	t, ok := s.topics[id]
	if !ok {
		return nil, store.NotFound
	}
	return read(t)
}

func (s *Store) ListTopics(_ context.Context) ([]*v1.TopicSigned, error) {
	return readAll(s.topics)
}

// memberOf reports whether userID is a member of the topic: its author, until
// passed admission props add and remove others.
func (s *Store) memberOf(topic *v1.TopicSigned, userID string) bool {
	return s.keys[topic.GetUserSignature().GetKeyId()].owner == userID
}

func (s *Store) ListMemberTopics(ctx context.Context, userID string) ([]*v1.TopicSigned, error) {
	var out []*v1.TopicSigned
	if userID == "" {
		return out, nil
	}
	for _, t := range s.topics {
		if !s.memberOf(t, userID) {
			continue
		}
		r, err := read(t)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

func (s *Store) ListMembers(_ context.Context, topicID string) ([]*v1.Member, error) {
	t, ok := s.topics[topicID]
	if !ok {
		return nil, store.NotFound
	}
	return []*v1.Member{{Id: s.keys[t.GetUserSignature().GetKeyId()].owner, Joined: clone(t.GetRecorded())}}, nil
}

func (s *Store) GetMember(ctx context.Context, topicID, userID string) (*v1.Member, error) {
	members, err := s.ListMembers(ctx, topicID)
	if err != nil {
		return nil, err
	}
	for _, m := range members {
		if m.GetId() == userID {
			return m, nil
		}
	}
	return nil, store.NotFound
}

func (s *Store) CreateProp(_ context.Context, callerID string, record *v1.PropSigned) error {
	if err := s.authorize(callerID, record.GetContent(), record.GetInterpretation(), record.GetUserSignature(), record.GetRecorded()); err != nil {
		return err
	}
	if record.GetAuthorId() != callerID {
		return store.InvalidContent
	}
	if _, err := store.ParseID(store.PropID, record.GetId()); err != nil {
		return err
	}
	topicID := record.GetContent().GetTopicId()
	topic, ok := s.topics[topicID]
	if !ok {
		return store.InvalidContent
	}
	if !s.targetStands(topic, record.GetContent()) || !s.subjectStands(record.GetContent()) {
		return store.InvalidContent
	}
	if s.props[topicID] == nil {
		s.props[topicID] = map[string]*v1.PropSigned{}
	}
	if _, taken := s.props[topicID][record.GetId()]; taken {
		return store.AlreadyExists
	}
	if err := admit(record); err != nil {
		return err
	}
	s.props[topicID][record.GetId()] = clone(record)
	return nil
}

// targetStands reports whether the prop's target is what its type calls for: a
// UserAdmit names an enrolled user who is not yet a member of the topic, a
// UserExpulse names a current member, and no other type names anyone.
func (s *Store) targetStands(topic *v1.TopicSigned, prop *v1.Prop) bool {
	target := prop.GetTarget()
	userID := target.GetUserId()
	switch prop.GetType() {
	case v1.Prop_UserAdmit:
		_, enrolled := s.usersByID[userID]
		return enrolled && !s.memberOf(topic, userID)
	case v1.Prop_UserExpulse:
		return userID != "" && s.memberOf(topic, userID)
	}
	return target == nil
}

// subjectStands reports whether the prop's subject is what its type calls for:
// a paper type names a paper of the prop's topic, and no other type names any.
func (s *Store) subjectStands(prop *v1.Prop) bool {
	subject := prop.GetSubject()
	switch prop.GetType() {
	case v1.Prop_PaperScreen, v1.Prop_PaperEligible, v1.Prop_PaperExtractionComplete, v1.Prop_PaperIncludeMetaAnalysis:
		_, held := s.papers[prop.GetTopicId()][subject.GetPaperId()]
		return held
	}
	return subject == nil
}

func (s *Store) GetProp(_ context.Context, topicID, propID string) (*v1.PropSigned, error) {
	p, ok := s.props[topicID][propID]
	if !ok {
		return nil, store.NotFound
	}
	return read(p)
}

func (s *Store) ListProps(_ context.Context, topicID string) ([]*v1.PropSigned, error) {
	return readAll(s.props[topicID])
}

func (s *Store) SetVote(_ context.Context, callerID string, record *v1.VoteSigned) error {
	c := record.GetContent()
	if err := s.authorize(callerID, c, record.GetInterpretation(), record.GetUserSignature(), record.GetRecorded()); err != nil {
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
	if err := admit(record); err != nil {
		return err
	}
	if standing := s.votes[c.GetTopicId()][c.GetPropId()][c.GetUserId()]; standing.GetRemoval() != nil {
		return store.AlreadyExists
	}
	if s.votes[c.GetTopicId()] == nil {
		s.votes[c.GetTopicId()] = map[string]map[string]*v1.VoteSigned{}
	}
	if s.votes[c.GetTopicId()][c.GetPropId()] == nil {
		s.votes[c.GetTopicId()][c.GetPropId()] = map[string]*v1.VoteSigned{}
	}
	s.votes[c.GetTopicId()][c.GetPropId()][c.GetUserId()] = clone(record)
	return nil
}

func (s *Store) ListVotes(_ context.Context, topicID, propID string) ([]*v1.VoteSigned, error) {
	return readAll(s.votes[topicID][propID])
}

func (s *Store) ListTopicVotes(_ context.Context, topicID, userID string) ([]*v1.VoteSigned, error) {
	if _, ok := s.topics[topicID]; !ok {
		return nil, store.NotFound
	}
	var out []*v1.VoteSigned
	for _, byUser := range s.votes[topicID] {
		for uid, v := range byUser {
			if userID != "" && uid != userID {
				continue
			}
			r, err := read(v)
			if err != nil {
				return nil, err
			}
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *Store) CreateProtocolRegistration(_ context.Context, callerID string, record *v1.ProtocolRegistrationSigned) error {
	c := record.GetContent()
	sig := record.GetUserSignature()
	if err := s.authorize(callerID, c, record.GetInterpretation(), sig, record.GetRecorded()); err != nil {
		return err
	}
	digest, prefixed := strings.CutPrefix(c.GetProtocolSha256(), "sha256:")
	if _, ok := s.topics[c.GetTopicId()]; !ok || !prefixed || !sha256Shape.MatchString(digest) || record.GetAuthorId() != callerID {
		return store.InvalidContent
	}
	if _, err := store.ParseID(store.ProtocolID, c.GetProtocolId()); err != nil {
		return err
	}
	if _, err := store.ParseID(store.ProtocolRegistrationID, record.GetId()); err != nil {
		return err
	}
	challenge, err := signing.UserChallenge(c, record.GetInterpretation(), sig.GetKeyId(), sig.GetTime())
	if err != nil {
		return err
	}
	for _, held := range s.registrations {
		if held.record.GetId() == record.GetId() || held.topicID == c.GetTopicId() && bytes.Equal(held.challenge, challenge) {
			return store.AlreadyExists
		}
	}
	if err := admit(record); err != nil {
		return err
	}
	s.registrations = append(s.registrations, registration{c.GetTopicId(), c.GetProtocolId(), challenge, clone(record)})
	return nil
}

func (s *Store) ListProtocolRegistrations(_ context.Context, topicID, protocolID string) ([]*v1.ProtocolRegistrationSigned, error) {
	out := []*v1.ProtocolRegistrationSigned{}
	for _, r := range s.registrations {
		if r.topicID != topicID || r.protocolID != protocolID {
			continue
		}
		got, err := read(r.record)
		if err != nil {
			return nil, err
		}
		out = append(out, got)
	}
	return out, nil
}

func (s *Store) CreatePublication(_ context.Context, record *v1.Publication) error {
	if _, err := store.ParseID(store.PublicationID, record.GetId()); err != nil {
		return err
	}
	if len(record.GetIdentifiers()) == 0 {
		return store.InvalidContent
	}
	for _, id := range record.GetIdentifiers() {
		if id.GetScheme() == v1.Identifier_Unspecified || id.GetValue() == "" {
			return store.InvalidContent
		}
	}
	if _, taken := s.publications[record.GetId()]; taken {
		return store.AlreadyExists
	}
	if s.holdsAny(record.GetIdentifiers()) {
		return store.AlreadyExists
	}
	s.publications[record.GetId()] = clone(record)
	return nil
}

func (s *Store) GetPublication(_ context.Context, id string) (*v1.Publication, error) {
	p, ok := s.publications[id]
	if !ok {
		return nil, store.NotFound
	}
	return clone(p), nil
}

func (s *Store) FindPublicationByIdentifiers(ctx context.Context, ids []*v1.Identifier) (*v1.Publication, error) {
	for _, id := range ids {
		for _, p := range s.publications {
			if sharesIdentifier(p.GetIdentifiers(), []*v1.Identifier{id}) {
				return clone(p), nil
			}
		}
	}
	return nil, store.NotFound
}

func (s *Store) CreatePaper(_ context.Context, record *v1.Paper) error {
	if _, err := store.ParseID(store.PaperID, record.GetId()); err != nil {
		return err
	}
	topicID, pubID := record.GetTopicId(), record.GetPublicationId()
	if _, ok := s.topics[topicID]; !ok {
		return store.InvalidContent
	}
	if _, ok := s.publications[pubID]; !ok {
		return store.InvalidContent
	}
	if s.papers[topicID] == nil {
		s.papers[topicID] = map[string]*v1.Paper{}
		s.paperByPub[topicID] = map[string]string{}
	}
	if _, taken := s.papers[topicID][record.GetId()]; taken {
		return store.AlreadyExists
	}
	if _, taken := s.paperByPub[topicID][pubID]; taken {
		return store.AlreadyExists
	}
	s.papers[topicID][record.GetId()] = clone(record)
	s.paperByPub[topicID][pubID] = record.GetId()
	return nil
}

func (s *Store) GetPaper(_ context.Context, topicID, paperID string) (*v1.Paper, error) {
	p, ok := s.papers[topicID][paperID]
	if !ok {
		return nil, store.NotFound
	}
	return clone(p), nil
}

func (s *Store) ListPapers(_ context.Context, topicID string) ([]*v1.Paper, error) {
	out := make([]*v1.Paper, 0, len(s.papers[topicID]))
	for _, p := range s.papers[topicID] {
		out = append(out, clone(p))
	}
	return out, nil
}

func (s *Store) FindPaper(ctx context.Context, topicID, publicationID string) (*v1.Paper, error) {
	id, ok := s.paperByPub[topicID][publicationID]
	if !ok {
		return nil, store.NotFound
	}
	return s.GetPaper(ctx, topicID, id)
}

func (s *Store) CreatePublicationVersion(_ context.Context, record *v1.PublicationVersion) error {
	if _, err := store.ParseID(store.PublicationVersionID, record.GetId()); err != nil {
		return err
	}
	if _, ok := s.publications[record.GetPublicationId()]; !ok {
		return store.InvalidContent
	}
	if record.GetStage() == v1.PublicationVersion_Unspecified {
		return store.InvalidContent
	}
	for _, id := range record.GetIdentifiers() {
		if id.GetScheme() == v1.Identifier_Unspecified || id.GetValue() == "" {
			return store.InvalidContent
		}
	}
	if _, taken := s.versions[record.GetId()]; taken {
		return store.AlreadyExists
	}
	for _, v := range s.versions {
		if v.GetPublicationId() == record.GetPublicationId() && v.GetStage() == record.GetStage() && v.GetPublished() == record.GetPublished() {
			return store.AlreadyExists
		}
	}
	if s.holdsAny(record.GetIdentifiers()) {
		return store.AlreadyExists
	}
	s.versions[record.GetId()] = clone(record)
	return nil
}

// sharesIdentifier reports whether a and b hold an identifier in common, one
// with no scheme or no value matching nothing.
func sharesIdentifier(a, b []*v1.Identifier) bool {
	for _, x := range a {
		if x.GetScheme() == v1.Identifier_Unspecified || x.GetValue() == "" {
			continue
		}
		for _, y := range b {
			if x.GetScheme() == y.GetScheme() && x.GetValue() == y.GetValue() {
				return true
			}
		}
	}
	return false
}

// holdsAny reports whether any publication or version holds one of ids.
func (s *Store) holdsAny(ids []*v1.Identifier) bool {
	for _, p := range s.publications {
		if sharesIdentifier(p.GetIdentifiers(), ids) {
			return true
		}
	}
	for _, v := range s.versions {
		if sharesIdentifier(v.GetIdentifiers(), ids) {
			return true
		}
	}
	return false
}

func (s *Store) GetPublicationVersion(_ context.Context, id string) (*v1.PublicationVersion, error) {
	v, ok := s.versions[id]
	if !ok {
		return nil, store.NotFound
	}
	return clone(v), nil
}

func (s *Store) ListPublicationVersions(_ context.Context, publicationID string) ([]*v1.PublicationVersion, error) {
	if _, ok := s.publications[publicationID]; !ok {
		return nil, store.NotFound
	}
	out := []*v1.PublicationVersion{}
	for _, v := range s.versions {
		if v.GetPublicationId() == publicationID {
			out = append(out, clone(v))
		}
	}
	return out, nil
}

var sha256Shape = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *Store) CreatePublicationFile(_ context.Context, record *v1.PublicationFile) error {
	if _, err := store.ParseID(store.PublicationFileID, record.GetId()); err != nil {
		return err
	}
	if _, ok := s.versions[record.GetPublicationVersionId()]; !ok {
		return store.InvalidContent
	}
	if !sha256Shape.MatchString(record.GetSha256()) {
		return store.InvalidContent
	}
	if err := store.CheckFileSeal(record); err != nil {
		return err
	}
	if _, taken := s.files[record.GetId()]; taken {
		return store.AlreadyExists
	}
	for _, f := range s.files {
		if f.GetPublicationVersionId() == record.GetPublicationVersionId() && f.GetSha256() == record.GetSha256() {
			return store.AlreadyExists
		}
	}
	s.files[record.GetId()] = clone(record)
	return nil
}

func (s *Store) GetPublicationFile(_ context.Context, publicationID, fileID string) (*v1.PublicationFile, error) {
	f, ok := s.files[fileID]
	if !ok || s.versions[f.GetPublicationVersionId()].GetPublicationId() != publicationID {
		return nil, store.NotFound
	}
	return clone(f), nil
}

func (s *Store) ListPublicationFiles(_ context.Context, publicationID string) ([]*v1.PublicationFile, error) {
	if _, ok := s.publications[publicationID]; !ok {
		return nil, store.NotFound
	}
	out := []*v1.PublicationFile{}
	for _, f := range s.files {
		if s.versions[f.GetPublicationVersionId()].GetPublicationId() == publicationID {
			out = append(out, clone(f))
		}
	}
	return out, nil
}

func (s *Store) PutBytes(_ context.Context, sha256 string, body []byte) error {
	if _, held := s.bytes[sha256]; !held {
		s.bytes[sha256] = slices.Clone(body)
	}
	return nil
}

func (s *Store) GetBytes(_ context.Context, sha256 string) ([]byte, error) {
	b, ok := s.bytes[sha256]
	if !ok {
		return nil, store.NotFound
	}
	return slices.Clone(b), nil
}

func (s *Store) DeleteBytes(_ context.Context, sha256 string) error {
	delete(s.bytes, sha256)
	return nil
}

func (s *Store) RemoveContent(_ context.Context, record proto.Message, removal *v1.Removal) error {
	if store.FormOf(record) != v1.Form_Anchored {
		return store.InvalidContent
	}
	stored := s.held(record)
	if stored == nil {
		return store.NotFound
	}
	m := stored.ProtoReflect()
	fields := m.Descriptor().Fields()
	if m.Has(fields.ByName("removal")) {
		if !sameRemoved(stored, record) {
			return store.NotFound
		}
		return nil
	}
	if !proto.Equal(stored, record) {
		return store.NotFound
	}
	if u, ok := stored.(*v1.UserSigned); ok {
		delete(s.idByEmail, u.GetContent().GetEmail())
	}
	m.Clear(fields.ByName("content"))
	m.Set(fields.ByName("removal"), protoreflect.ValueOfMessage(clone(removal).ProtoReflect()))
	return nil
}

// sameRemoved reports whether record is the removed record stored, as a read
// returned it or as originally written: they differ in content and removal alone.
func sameRemoved(stored, record proto.Message) bool {
	bare := func(m proto.Message) proto.Message {
		out := clone(m)
		r := out.ProtoReflect()
		r.Clear(r.Descriptor().Fields().ByName("content"))
		r.Clear(r.Descriptor().Fields().ByName("removal"))
		return out
	}
	return proto.Equal(bare(stored), bare(record))
}

// Tamper clears the stored content of record, an anchored record the store
// holds, so that it no longer yields its signature's challenge, and
// returns the function that puts it back. It is storetest.Harness.Tamper's
// hook for this store.
func (s *Store) Tamper(record proto.Message) (restore func()) {
	return s.change(record, func(proto.Message) protoreflect.Value { return protoreflect.Value{} })
}

// Alter changes the stored content of record, an anchored record the store
// holds, without clearing it, and returns the function that puts it back. It
// is storetest.Harness.Alter's hook for this store.
func (s *Store) Alter(record proto.Message) (restore func()) {
	return s.change(record, func(content proto.Message) protoreflect.Value {
		altered := clone(content)
		m := altered.ProtoReflect()
		fields := m.Descriptor().Fields()
		for i := range fields.Len() {
			if f := fields.Get(i); f.Kind() == protoreflect.StringKind && !f.IsList() {
				m.Set(f, protoreflect.ValueOfString(m.Get(f).String()+" (altered)"))
				break
			}
		}
		return protoreflect.ValueOfMessage(m)
	})
}

// change replaces the stored content of record with what to makes of it, the
// zero Value clearing it.
func (s *Store) change(record proto.Message, to func(content proto.Message) protoreflect.Value) (restore func()) {
	stored := s.held(record)
	if stored == nil {
		return func() {}
	}
	m := stored.ProtoReflect()
	content := m.Descriptor().Fields().ByName("content")
	was := m.Get(content)
	if v := to(was.Message().Interface()); v.IsValid() {
		m.Set(content, v)
	} else {
		m.Clear(content)
	}
	return func() { m.Set(content, was) }
}

// held is the stored anchored record that record names, or nil. A record
// holding its content is found by the key its content holds; a removed one by
// its id, or for a vote, which has none, by its user signature.
func (s *Store) held(record proto.Message) proto.Message {
	switch r := record.(type) {
	case *v1.UserSigned:
		if held, ok := s.usersByID[r.GetId()]; ok {
			return held
		}
	case *v1.TopicSigned:
		if held, ok := s.topics[r.GetId()]; ok {
			return held
		}
	case *v1.KeySigned:
		for _, keys := range s.enrolled {
			for _, held := range keys {
				if held.GetId() == r.GetId() {
					return held
				}
			}
		}
	case *v1.KeyRevocationSigned:
		for _, revocations := range s.revokes {
			for _, held := range revocations {
				if held.GetId() == r.GetId() {
					return held
				}
			}
		}
	case *v1.PropSigned:
		for _, props := range s.props {
			if held, ok := props[r.GetId()]; ok {
				return held
			}
		}
	case *v1.ProtocolRegistrationSigned:
		for _, held := range s.registrations {
			if held.record.GetId() == r.GetId() {
				return held.record
			}
		}
	case *v1.VoteSigned:
		for _, props := range s.votes {
			for _, voters := range props {
				for _, held := range voters {
					if proto.Equal(held.GetUserSignature(), r.GetUserSignature()) {
						return held
					}
				}
			}
		}
	}
	return nil
}

func (s *Store) CreateProtocol(_ context.Context, record *v1.Protocol) error {
	if _, held := s.protocols[record.GetTopicId()]; held {
		return store.AlreadyExists
	}
	for _, p := range s.protocols {
		if p.GetId() == record.GetId() {
			return store.AlreadyExists
		}
	}
	s.protocols[record.GetTopicId()] = proto.Clone(record).(*v1.Protocol)
	return nil
}

func (s *Store) GetProtocol(_ context.Context, topicID string) (*v1.Protocol, error) {
	p, ok := s.protocols[topicID]
	if !ok {
		return nil, store.NotFound
	}
	return proto.Clone(p).(*v1.Protocol), nil
}

func (s *Store) UpdateProtocol(_ context.Context, record *v1.Protocol) error {
	p, ok := s.protocols[record.GetTopicId()]
	if !ok || p.GetId() != record.GetId() {
		return store.NotFound
	}
	s.protocols[record.GetTopicId()] = proto.Clone(record).(*v1.Protocol)
	return nil
}
