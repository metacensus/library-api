package store

import "context"

// Bytes is the seam for a file's bytes, which no record carries: a
// PublicationFile names its bytes by sha256, and Bytes holds them under it. It
// is content-addressed, by the lowercase hex SHA-256 of the bytes, so one body
// held for many files is held once. The layer above computes the digest and
// writes it into the record; a backend trusts the address it is given.
//
// A backend holds bytes wherever it can, apart from its Store;
// service.Config.Bytes takes it.
//
// Bytes no file names are the backend's to reclaim, by a sweep.
// CreatePublicationFile puts bytes before it records the file, so a refused
// seal or record write leaves bytes no file names, and the handler never
// deletes them: another upload of the same bytes may have named them since,
// and a content-addressed delete cannot tell. A sweep deletes only bytes no file names that are older
// than a grace period longer than any put-then-record window, and the backend
// keeps a put and the sweep's delete of one address from interleaving, so
// bytes a file is about to name are never deleted. A removed file names no
// bytes, so the sweep reclaims them once no other file names the digest.
type Bytes interface {
	// PutBytes holds body under sha256. It is idempotent: a put at an address
	// already held succeeds and changes nothing, whatever its body.
	PutBytes(ctx context.Context, sha256 string, body []byte) error

	// GetBytes returns the bytes held under sha256. NotFound if absent.
	GetBytes(ctx context.Context, sha256 string) ([]byte, error)

	// DeleteBytes deletes the bytes held under sha256. It is idempotent:
	// deleting an address not held succeeds and changes nothing. A later
	// GetBytes answers NotFound, and a later PutBytes holds the body again.
	DeleteBytes(ctx context.Context, sha256 string) error
}
