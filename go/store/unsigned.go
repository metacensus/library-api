package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Unsigned is the seam for the records whose form is Unsigned (FormOf): no
// member authors one, so no Signature crosses it and nothing beneath it
// verifies one. Store's three rules hold for it, the digest check apart:
// nothing unsigned has a digest.
//
// A backend may implement it on its Store or apart from it, over its own
// tables; service.Config.Unsigned takes whichever.
type Unsigned interface {
	// CreatePublication persists a new publication; the record is fully
	// minted, its ids already normalized and resolved through the provider
	// above this seam. It is unsigned, so it takes no callerID: nobody authors
	// a publication. Its
	// identifiers are each entry of identifiers; identifiers are compared
	// byte-exact, by scheme and value, and one is held by at most one
	// publication or version.
	//
	// InvalidContent if the id is not a publication id, or if the record has
	// no identifier, or if an identifier has an Unspecified scheme or an empty
	// value. AlreadyExists on id collision, or if any publication or version
	// already holds one of its identifiers.
	CreatePublication(ctx context.Context, record *v1.Publication) error

	// GetPublication returns one publication by id. NotFound if absent.
	GetPublication(ctx context.Context, id string) (*v1.Publication, error)

	// FindPublicationByIdentifiers returns the publication holding any of ids: the holder
	// of the first of ids that any publication holds. An identifier with no
	// scheme or no value matches nothing. NotFound if none is held.
	FindPublicationByIdentifiers(ctx context.Context, ids []*v1.Identifier) (*v1.Publication, error)

	// CreatePublicationVersion persists a new version of a publication; the
	// record is fully minted, its identifiers already normalized above this
	// seam. Like a publication, it is unsigned and takes no callerID. Its
	// identifiers are compared and held as a publication's are.
	//
	// InvalidContent if the id is not a version id, if publication_id names no
	// publication, if the stage is Unspecified, or if an identifier has an
	// Unspecified scheme or an empty value. AlreadyExists on id collision, if
	// another version of the publication has the same stage and published, or
	// if any publication or version already holds one of its identifiers, its
	// own publication included.
	CreatePublicationVersion(ctx context.Context, record *v1.PublicationVersion) error

	// GetPublicationVersion returns one version by id. NotFound if absent.
	GetPublicationVersion(ctx context.Context, id string) (*v1.PublicationVersion, error)

	// ListPublicationVersions returns every version of one publication.
	// NotFound for an unknown publication.
	ListPublicationVersions(ctx context.Context, publicationID string) ([]*v1.PublicationVersion, error)

	// CreatePaper persists a new paper under its topic_id; the record is
	// fully minted, its author_id the member who took the publication up.
	//
	// InvalidContent if topic_id or publication_id is absent or names a record
	// that does not exist, or if the id is not a paper id. AlreadyExists on id
	// collision, or if the topic already includes the publication.
	CreatePaper(ctx context.Context, record *v1.Paper) error

	// GetPaper returns one paper, addressed by the (topic, paper) tuple rather
	// than an opaque composite key. NotFound if absent.
	GetPaper(ctx context.Context, topicID, paperID string) (*v1.Paper, error)

	// ListPapers returns every paper in one topic.
	ListPapers(ctx context.Context, topicID string) ([]*v1.Paper, error)

	// FindPaper returns the paper by which a topic includes a publication.
	// NotFound if the topic does not include it.
	FindPaper(ctx context.Context, topicID, publicationID string) (*v1.Paper, error)
}
