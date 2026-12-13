package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Unsigned is the seam for the records whose form is Unsigned (FormOf): no
// member authors one, so no Signature crosses it and nothing beneath it
// verifies one. For an unsigned record, one call is one atomic unit of work; a
// call is a pure function of the request and the current state, its id and
// recorded minted above the seam; and a read returns the record exactly as it
// was written.
//
// A backend may implement it on its Store or apart from it, over its own
// tables; service.Config.Unsigned takes whichever.
type Unsigned interface {
	// CreatePublication persists a new publication; the record is fully
	// minted, its ids already normalized and resolved through the provider
	// above this seam. It is unsigned, so it takes no callerID: nobody authors
	// a publication, and a member signs the Paper that takes one up. Ids are
	// compared byte-exact.
	//
	// InvalidContent if the id is not a publication id, or if the record has
	// neither a DOI nor a PMID. AlreadyExists on id collision, or if another
	// publication already holds its DOI or its PMID.
	CreatePublication(ctx context.Context, record *v1.Publication) error

	// GetPublication returns one publication by id. NotFound if absent.
	GetPublication(ctx context.Context, id string) (*v1.Publication, error)

	// FindPublication returns the publication holding doi or, failing that,
	// the one holding pmid; an empty argument matches nothing. NotFound if
	// neither is held.
	FindPublication(ctx context.Context, doi, pmid string) (*v1.Publication, error)
}
