package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Protocols is the seam for topics' protocols, which are Unsigned (FormOf): a
// topic's member writes one, and nothing beneath it verifies a signature. A
// topic holds one protocol at most. The record is fully minted above this
// seam, its own id and every section's and element's id among them, and it
// is checked there against the topic and the protocol it replaces, so two
// overlapping edits are last write wins. A backend keys it by topic_id and
// holds it for any topic_id it is given.
//
// A backend may implement it on its Store, its Unsigned or apart from both;
// service.Config.Protocols takes whichever.
type Protocols interface {
	// CreateProtocol persists a topic's first protocol. AlreadyExists if the
	// topic already has one, or on id collision.
	CreateProtocol(ctx context.Context, record *v1.Protocol) error

	// GetProtocol returns the topic's protocol. NotFound if it has none.
	GetProtocol(ctx context.Context, topicID string) (*v1.Protocol, error)

	// UpdateProtocol replaces the topic's protocol whole with record. NotFound
	// if the topic has no protocol whose id is record's.
	UpdateProtocol(ctx context.Context, record *v1.Protocol) error
}
