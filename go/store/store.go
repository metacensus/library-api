package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Store is the seam between the shared API layer and whichever backend holds
// the data. It is the whole contract between them; nothing shaped by one
// storage engine crosses it.
//
// Three rules fix its shape, and every method's contract is read against them:
//
//   - One method is one atomic unit of work. The seam is drawn where a single
//     call is a single commit; nothing composes two methods into one atom.
//
//   - Every method is a pure function of (request, current state). Ids,
//     timestamps and the enrolling key are minted above and arrive already set
//     on the record; a backend that generated any of them would make two
//     replicas executing one call disagree. Writes therefore take a fully-minted
//     *v1.XSigned and return only an error — the server already holds the
//     record it echoes to the client. A minted id is "<kind>:<UUIDv7>" (see
//     IDKind); a write whose id is not of its record's kind is refused
//     (InvalidContent), so a backend may rely on the shape.
//
//   - Verification is inherited: a value checked at the write boundary is
//     trusted by later reads, which resolve state, so a read returns the
//     record exactly as it was written — every field, every timestamp to the
//     nanosecond — or a signature over it (whose time is inside the digest)
//     would no longer verify. Every read checks an anchored record's (FormOf)
//     content against its user signature's challenge
//     (clientDataJSON.challenge, base64url), which Digest recomputes, failing
//     rather than return content that no longer yields it. A backend that
//     keeps records where others can write them also re-verifies that
//     signature against the signer's enrolled key. A record whose content a
//     Remover removed reads back as RemoveContent says.
//
// A write's callerID is the session's authenticated user, resolved above this
// seam and never a body field; it must equal the owner the author signature's
// key_id resolves to, or the write is refused (Unauthenticated) whatever else
// is wrong with it. A key whose owner's content a Remover removed matches no
// callerID, nor does a revoked key (CreateKeyRevocation), so the write is
// refused the same way. A live key is one bound to its account and not
// revoked. That resolution is the store's — no record carries a verification
// key.
//
// A write's user_signature is held to its record's recorded once it verifies:
// SignatureStale if its time is more than SignatureWindow from recorded
// (Timely). Unauthenticated is checked first, and a signature that does not
// verify is SignatureInvalid, never SignatureStale. Checks on content may come
// before or after the signature's. A refused write records nothing.
//
// What this seam deliberately omits is in doc.go.
type Store interface {
	// CreateAccount persists a new user and, with it, the signing key every later
	// write of theirs is verified against — trust on first use: nobody vouches
	// for the key, the store binds whatever the record was enrolled with. The
	// record is fully minted (id, recorded); publicKey is the enrolling key
	// (base64url SPKI DER) carried on the SignUpRequest, kept out of the stored
	// record so no later signature verifies against a key it carries itself. The
	// store binds it under user_signature.key_id (which must thumbprint it) as
	// the owner's first key. credentialID is the passkey holding that key and
	// userHandle the account's user handle, both as the SignUpRequest carries
	// them; the store keeps them for ListCredentials.
	//
	// AlreadyExists if the email is taken (compared byte-exact: no case folding
	// or normalization), the minted id collides, or key_id is already bound, a
	// revoked key included — rebinding it would hand its owner's later writes
	// to the new user.
	// InvalidContent if publicKey is absent or key_id does not thumbprint it,
	// or if the id is not a user id.
	// SignatureInvalid if the enrolling assertion does not stand.
	CreateAccount(ctx context.Context, record *v1.UserSigned, publicKey, credentialID, userHandle string) error

	// Authenticate returns the owner of the first of keyIDs that is enrolled,
	// when assertion stands as a login under challenge: a webauthn.get whose
	// clientDataJSON.challenge is challenge, verified against that key under the
	// store's participant policy, its origin and user verification included. A
	// later id is not tried once one is enrolled. keyIDs are the candidates the
	// layer above recovered from the assertion (signing.CandidateKeys), and
	// challenge one it spent. It writes nothing. A key is refused once a
	// CreateKeyRevocation naming it has returned.
	//
	// UnknownKey if none of keyIDs is enrolled, or the enrolled key's owner's
	// content a Remover removed, whether or not the assertion stands.
	// Unauthenticated if keyIDs is empty, or the assertion does not stand, or
	// the enrolled key is revoked and its owner's content stands: the account
	// still holds a revoked key, so it is never UnknownKey, which tells a
	// client to drop it. A store that cannot yet tell an unenrolled key from a
	// read that lags a write answers Unauthenticated instead of UnknownKey.
	Authenticate(ctx context.Context, keyIDs []string, challenge []byte, assertion *v1.Signature_Assertion) (userID string, err error)

	// GetUser returns one user by id. GetSelf above resolves to
	// GetUser(callerID). NotFound if absent. Key resolution (key_id → the
	// owner's enrolled key) is the store's own, from the key history it binds at
	// CreateAccount; it is not read off this record, which carries no key.
	GetUser(ctx context.Context, id string) (*v1.UserSigned, error)

	// ListUsers returns every user; no pagination (see doc.go).
	ListUsers(ctx context.Context) ([]*v1.UserSigned, error)

	// EnrollKey binds a further key to callerID's account. The record is fully
	// minted (id `key:<UUIDv7>`, recorded). user_signature is by a key callerID
	// already holds, resolved from persistence. possession is by the key being
	// enrolled, over the same content and interpretation, and is verified
	// against content.public_key (signing.EnrolledKey). Like CreateAccount's
	// publicKey, it is kept out of the stored record. Once bound, the key
	// resolves to callerID on every later write and login. possession is verified
	// after user_signature, alongside the content checks, and is checked for
	// possession, not time: one a key request carried is as old as the request,
	// and a replayed one names a key already bound.
	//
	// AlreadyExists on id collision, or if the key is already bound to any
	// account. A revoked key is still bound. InvalidContent if public_key is
	// absent, if possession.key_id does not thumbprint it, if content.user_id
	// is not callerID, or if the id is not a key id. Unauthenticated if
	// callerID is not the author, or if the vouching key is revoked.
	// SignatureInvalid if either signature does not stand.
	EnrollKey(ctx context.Context, callerID string, record *v1.KeySigned, possession *v1.Signature) error

	// ListKeys returns the keys userID enrolled through EnrollKey, oldest first.
	// The sign-up key is not among them.
	ListKeys(ctx context.Context, userID string) ([]*v1.KeySigned, error)

	// ListCredentials returns the passkey credential of every key userID's
	// account holds and has not revoked, with the user handle CreateAccount
	// kept: the sign-up key's first, then each key EnrollKey bound, oldest
	// first. NotFound if no user has the id.
	ListCredentials(ctx context.Context, userID string) (*v1.CredentialList, error)

	// CreateKeyRevocation ends keys of callerID's account. The record is fully
	// minted (id `key-revocation:<UUIDv7>`, recorded). A live key of the
	// account signs it, a named key included. Once the revocation is stored,
	// each named key is revoked: it matches no callerID, so every write refuses it as signer
	// and EnrollKey as voucher (Unauthenticated), Authenticate logs it in to
	// nothing, and EnrollKey and CreateAccount refuse it as the key enrolled
	// (AlreadyExists), since it stays bound. A read still resolves it, so what
	// it signed verifies. A content removal of the revocation leaves its keys
	// revoked: the store holds which keys are revoked apart from the record.
	//
	// Unauthenticated if the signing key is not a live key of callerID's
	// account; that is checked first. InvalidContent if key_ids is empty or
	// names a key twice, if a named key is not bound to callerID's account, if
	// content.user_id is not callerID, if the id is not a key revocation id, if
	// recorded is the zero time, or if the revocation would leave the account
	// fewer than two live keys, a floor checked inside the write, so of two
	// concurrent revocations the one stored second is refused if together they
	// cross it. AlreadyExists on id collision, or if a named key is already
	// revoked. SignatureInvalid if the signature does not stand.
	CreateKeyRevocation(ctx context.Context, callerID string, record *v1.KeyRevocationSigned) error

	// ListKeyRevocations returns userID's revocations, oldest first; none for
	// a user with none.
	ListKeyRevocations(ctx context.Context, userID string) ([]*v1.KeyRevocationSigned, error)

	// CreateTopic persists a new topic; the record is fully minted.
	//
	// InvalidContent if the id is not a topic id. Unauthenticated if callerID
	// is not the author. A store may refuse, with InvalidContent, a topic whose
	// author_id is not callerID; storetest checks this for a store whose
	// Harness sets RefusesForeignTopicAuthor. AlreadyExists on id collision.
	// SignatureInvalid if the signature does not stand.
	CreateTopic(ctx context.Context, callerID string, record *v1.TopicSigned) error

	// GetTopic returns one topic by id. NotFound if absent.
	GetTopic(ctx context.Context, id string) (*v1.TopicSigned, error)

	// ListTopics returns every topic, as ListUsers does.
	ListTopics(ctx context.Context) ([]*v1.TopicSigned, error)

	// ListMemberTopics returns every topic userID is a member of, membership
	// derived as ListMembers derives it; none for a user who belongs to no
	// topic, and none for an empty userID.
	ListMemberTopics(ctx context.Context, userID string) ([]*v1.TopicSigned, error)

	// ListMembers returns a topic's members. A member is derived, never
	// written: the topic's author is its first member, joined when the topic
	// was recorded. Passed UserAdmit and UserExpulse props add and remove
	// members once https://github.com/metacensus/library-api/issues/132
	// decides when a prop passes. NotFound if the topic does not exist.
	ListMembers(ctx context.Context, topicID string) ([]*v1.Member, error)

	// GetMember returns one member of a topic, derived as ListMembers derives
	// it. NotFound if the topic does not exist or userID is not its member.
	GetMember(ctx context.Context, topicID, userID string) (*v1.Member, error)

	// CreateProp persists a new prop under its content.topic_id; the record is
	// fully minted.
	//
	// InvalidContent if topic_id is absent or names a topic that does not
	// exist, or if the id is not a prop id. Unauthenticated if callerID is not
	// the author; that is checked first. Checked after it, InvalidContent
	// also for:
	//   - an author_id that is not callerID;
	//   - a UserAdmit whose target is unset or has an empty user_id, names no
	//     enrolled user, or names a current member of content.topic_id;
	//   - a UserExpulse whose target is unset or has an empty user_id, or names
	//     no current member of the topic;
	//   - any other type with target set;
	//   - a PaperScreen, PaperEligible, PaperExtractionComplete or
	//     PaperIncludeMetaAnalysis whose subject is unset or has an empty
	//     paper_id, or names no paper of content.topic_id;
	//   - any other type with subject set.
	//
	// AlreadyExists on id collision. SignatureInvalid if the signature does not
	// stand.
	CreateProp(ctx context.Context, callerID string, record *v1.PropSigned) error

	// GetProp returns one prop, addressed by the (topic, prop) tuple rather
	// than an opaque composite key — how the two ids compose into a stored key
	// is each backend's business. NotFound if absent.
	GetProp(ctx context.Context, topicID, propID string) (*v1.PropSigned, error)

	// ListProps returns every prop in one topic.
	ListProps(ctx context.Context, topicID string) ([]*v1.PropSigned, error)

	// SetVote records the caller's position on one prop, keyed by
	// (prop, user): a second vote from the same user replaces the first rather
	// than adding to it. The record is fully minted; content.user_id must equal
	// callerID (and so the owner the author key_id resolves to), and
	// content.topic_id/prop_id must name an existing prop.
	//
	// A vote whose content is removed stays the user's vote on the prop: a
	// signed record is never overwritten, so SetVote refuses it.
	//
	// InvalidContent if any of the three ids is absent, if user_id disagrees
	// with the author, or if the prop does not exist. Unauthenticated if
	// callerID is not the author. SignatureInvalid if the signature does not
	// stand. AlreadyExists if the user's vote on the prop is removed.
	SetVote(ctx context.Context, callerID string, record *v1.VoteSigned) error

	// ListVotes returns every vote on one prop. With ListTopicVotes, the only
	// ways to read votes; there is no GetVote, because a vote is addressed only
	// as one member's position within a tally.
	ListVotes(ctx context.Context, topicID, propID string) ([]*v1.VoteSigned, error)

	// ListTopicVotes returns every vote in one topic across its props, or, when
	// userID is set, only that user's: one per prop they voted on.
	// NotFound if the topic does not exist.
	ListTopicVotes(ctx context.Context, topicID, userID string) ([]*v1.VoteSigned, error)

	// CreateProtocolRegistration persists a member's registration of a
	// protocol's draft under its content's (topic_id, protocol_id); the record
	// is fully minted. Drafts are store.Protocols', which may be another
	// backend, so whether the protocol exists and the digest is its draft's are
	// checked above this seam.
	//
	// Unauthenticated if callerID is not the author. InvalidContent if
	// topic_id names a topic that does not exist, if protocol_id is not a
	// protocol id, if protocol_sha256 is not "sha256:" and 64 lowercase hex
	// characters, if author_id is not callerID, or if the id is not a protocol
	// registration id. AlreadyExists on id collision, or if the topic holds a
	// registration whose user signature has the same challenge: the list's
	// order is its ids', which no signature covers, so a replay under a fresh
	// id would make an older draft stand again. SignatureInvalid if the
	// signature does not stand.
	CreateProtocolRegistration(ctx context.Context, callerID string, record *v1.ProtocolRegistrationSigned) error

	// ListProtocolRegistrations returns one protocol's registrations oldest
	// first, none for a protocol with none.
	ListProtocolRegistrations(ctx context.Context, topicID, protocolID string) ([]*v1.ProtocolRegistrationSigned, error)
}
