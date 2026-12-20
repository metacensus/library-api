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
type Bytes interface {
	// PutBytes holds body under sha256. It is idempotent: a put at an address
	// already held succeeds and changes nothing, whatever its body.
	PutBytes(ctx context.Context, sha256 string, body []byte) error

	// GetBytes returns the bytes held under sha256. NotFound if absent.
	GetBytes(ctx context.Context, sha256 string) ([]byte, error)
}
