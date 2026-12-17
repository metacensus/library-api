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
//   - Verification is inherited. A value checked at the write boundary is
//     trusted by every later read; reads resolve state. A backend that keeps
//     records where others can write them also re-verifies on read: an
//     anchored record's user signature against the signer's enrolled key.
//     So a read returns the record exactly as it was written — every field,
//     every timestamp to the nanosecond — or a signature over it (whose time
//     is inside the digest) would no longer verify. The one check the seam
//     itself names is an anchored record's (FormOf): its content against the
//     stored user signature's challenge (clientDataJSON.challenge, base64url),
//     which Digest recomputes, failing rather than return content that no
//     longer yields it. A record whose content a Remover removed reads back as
//     RemoveContent says.
//
// A write's callerID is the session's authenticated user, resolved above this
// seam and never a body field; it must equal the owner the author signature's
// key_id resolves to, or the write is refused (Unauthenticated) whatever else
// is wrong with it. A key whose owner's content a Remover removed matches no
// callerID, so the write is refused the same way. That resolution is the
// store's — no record carries a verification key.
//
// What this seam deliberately omits is in doc.go.
type Store interface {
	// EnrollUser persists a new user and, with it, the signing key every later
	// write of theirs is verified against — trust on first use: nobody vouches
	// for the key, the store binds whatever the record was enrolled with. The
	// record is fully minted (id, recorded); publicKey is the enrolling key
	// (base64url SPKI DER) carried on the SignUpRequest, kept out of the stored
	// record so no later signature verifies against a key it carries itself. The
	// store binds it under user_signature.key_id (which must thumbprint it) as
	// the owner's first key. passwordHash is stored as given; the layer above
	// passes "", and nothing reads it.
	//
	// AlreadyExists if the email is taken (compared byte-exact: no case folding
	// or normalization), the minted id collides, or key_id is already bound —
	// rebinding it would hand its owner's later writes to the new user.
	// InvalidContent if publicKey is absent or key_id does not thumbprint it,
	// or if the id is not a user id.
	// SignatureInvalid if the enrolling assertion does not stand.
	EnrollUser(ctx context.Context, record *v1.UserSigned, publicKey, passwordHash string) error

	// Authenticate returns the owner of the first of keyIDs that is enrolled,
	// when assertion stands as a login under challenge: a webauthn.get whose
	// clientDataJSON.challenge is challenge, verified against that key under the
	// store's participant policy, its origin and user verification included. A
	// later id is not tried once one is enrolled. keyIDs are the candidates the
	// layer above recovered from the assertion (signing.CandidateKeys), and
	// challenge one it spent. It writes nothing.
	//
	// Unauthenticated if keyIDs is empty, none of them is enrolled, the
	// enrolled key's owner's content a Remover removed, or the assertion does
	// not stand: the same Kind for each, so a failure reveals
	// nothing about which keys are enrolled.
	Authenticate(ctx context.Context, keyIDs []string, challenge []byte, assertion *v1.Signature_Assertion) (userID string, err error)

	// GetUser returns one user by id. GetSelf above resolves to
	// GetUser(callerID). NotFound if absent. Key resolution (key_id → the
	// owner's enrolled key) is the store's own, from the key history it binds at
	// EnrollUser; it is not read off this record, which carries no key.
	GetUser(ctx context.Context, id string) (*v1.UserSigned, error)

	// ListUsers returns every user; no pagination (see doc.go).
	ListUsers(ctx context.Context) ([]*v1.UserSigned, error)

	// EnrollKey binds a further key to callerID's account. The record is fully
	// minted (id `key:<UUIDv7>`, recorded). user_signature is by a key callerID
	// already holds, resolved from persistence. possession is by the key being
	// enrolled, over the same content and interpretation, and is verified
	// against content.public_key (signing.EnrolledKey). Like EnrollUser's
	// publicKey, it is kept out of the stored record. Once bound, the key
	// resolves to callerID on every later write and login.
	//
	// AlreadyExists on id collision, or if the key is already bound to any
	// account. InvalidContent if public_key is absent, if possession.key_id does
	// not thumbprint it, if content.user_id is not callerID, or if the id is not
	// a key id. Unauthenticated if callerID is not the author. SignatureInvalid if either
	// signature does not stand.
	EnrollKey(ctx context.Context, callerID string, record *v1.KeySigned, possession *v1.Signature) error

	// ListKeys returns the keys userID enrolled through EnrollKey, oldest first.
	// The sign-up key is not among them.
	ListKeys(ctx context.Context, userID string) ([]*v1.KeySigned, error)

	// CreateTopic persists a new topic; the record is fully minted.
	//
	// InvalidContent if the id is not a topic id. Unauthenticated if callerID
	// is not the author. AlreadyExists on id collision. SignatureInvalid if the
	// signature does not stand.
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
	// members once library-api#132 decides when a prop passes.
	// NotFound if the topic does not exist.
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
	//     paper_id, or names no paper of content.topic_id (a paper whose
	//     content is removed is still one);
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

	// CreatePaper persists a new paper under its content.topic_id; the record
	// is fully minted.
	//
	// InvalidContent if topic_id or publication_id is absent or names a record
	// that does not exist, or if the id is not a paper id. Unauthenticated if
	// callerID is not the author. AlreadyExists on id collision, or if the
	// topic already includes the publication. SignatureInvalid if the
	// signature does not stand.
	CreatePaper(ctx context.Context, callerID string, record *v1.PaperSigned) error

	// GetPaper returns one paper, addressed by the (topic, paper) tuple as
	// GetProp is. NotFound if absent.
	GetPaper(ctx context.Context, topicID, paperID string) (*v1.PaperSigned, error)

	// ListPapers returns every paper in one topic.
	ListPapers(ctx context.Context, topicID string) ([]*v1.PaperSigned, error)

	// FindPaper returns the paper by which a topic includes a publication.
	// NotFound if the topic does not include it.
	FindPaper(ctx context.Context, topicID, publicationID string) (*v1.PaperSigned, error)

	// CreatePublicationFile persists a new file of the version its
	// content.publication_version_id names; the record is fully minted. Its
	// bytes are not the store's: they go through Bytes, by content.sha256.
	//
	// InvalidContent if the id is not a file id, if publication_version_id
	// names no version, or if sha256 is not 64 lowercase hex characters.
	// Unauthenticated if callerID is not the author. AlreadyExists on id
	// collision, or if the version already holds a file of that sha256.
	// SignatureInvalid if the signature does not stand.
	CreatePublicationFile(ctx context.Context, callerID string, record *v1.PublicationFileSigned) error

	// GetPublicationFile returns one file, addressed by the publication its
	// version belongs to and its own id. NotFound if absent, or if it is a
	// file of none of that publication's versions.
	GetPublicationFile(ctx context.Context, publicationID, fileID string) (*v1.PublicationFileSigned, error)

	// ListPublicationFiles returns every file of every version of one
	// publication. NotFound for an unknown publication.
	ListPublicationFiles(ctx context.Context, publicationID string) ([]*v1.PublicationFileSigned, error)
}
