package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Files is the seam for a publication's files, each Sealed (FormOf): the
// institution seals a file's record as it stores the file's bytes, and the
// seal commits to that record alone (FileSealSet, CheckFileSeal). A file is
// written once and never updated or removed. Its bytes are not the store's:
// they go through Bytes, by sha256. The record is fully minted and sealed above
// this seam, against its version, its caller and its bytes; the seal is signed
// there and checked here, so the key never reaches a backend. It is optional,
// as Runs is: a backend holds the files apart from Store, over its own tables,
// and service.Config.Files takes it.
type Files interface {
	// CreatePublicationFile persists a new file of the version its
	// publication_version_id names; the record carries its seal as given.
	//
	// InvalidContent if the id is not a file id, if publication_version_id
	// names no version, if sha256 is not 64 lowercase hex characters, or if the
	// seal does not commit to exactly this record, as CheckFileSeal says.
	// AlreadyExists on id collision, or if the version already holds a file of
	// that sha256.
	CreatePublicationFile(ctx context.Context, record *v1.PublicationFile) error

	// GetPublicationFile returns one file, addressed by the publication its
	// version belongs to and its own id. NotFound if absent, or if it is a
	// file of none of that publication's versions.
	GetPublicationFile(ctx context.Context, publicationID, fileID string) (*v1.PublicationFile, error)

	// ListPublicationFiles returns every file of every version of one
	// publication. NotFound for an unknown publication.
	ListPublicationFiles(ctx context.Context, publicationID string) ([]*v1.PublicationFile, error)
}
