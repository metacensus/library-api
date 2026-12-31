package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// KeyRequests holds key requests: unsigned, kept until `expires`, never on a
// ledger. Optional: without it the key-request routes answer 503. A request
// whose `expires` has passed, read against the store's clock, reads as absent
// (NotFound) everywhere, and its id may be posted again. The request is minted
// above this seam, its id by the client; beside it the store keeps its session
// verifier and whether its session was taken, which no read serves.
// CreateKeyRequest and
// SpendKeyRequest each take what they are asked in one struct, so it can grow
// by a field.
type KeyRequests interface {
	// CreateKeyRequest stores a minted Pending request, and may first delete
	// expired ones. AlreadyExists while a request under the id lives, spent or
	// not. Past that, it stores the request only once its possession verifies
	// (signing.VerifyUser) against the request's key, over Key{public_key,
	// credential_id, user_id}, with key_id the key's thumbprint: otherwise
	// anyone holding the id could wedge it with garbage. SignatureInvalid if it
	// does not verify, and SignatureStale if it verifies but its time is more
	// than SignatureWindow from the request's recorded.
	CreateKeyRequest(ctx context.Context, create KeyRequestCreate) error

	// GetKeyRequest returns the live request with the id, spent or not.
	// NotFound if there is none.
	GetKeyRequest(ctx context.Context, id string) (*v1.KeyRequest, error)

	// SpendKeyRequest marks the live request's session taken, atomically, so
	// it is taken once. NotFound if there is no live request with the id;
	// Unauthenticated if the session verifier is not the one the request was
	// created with, which leaves it unspent; AlreadyExists if it is already
	// spent.
	SpendKeyRequest(ctx context.Context, spend KeyRequestSpend) error

	// KeyRequestHoldsKey reports whether a live request, spent or not, holds a
	// key whose key_id, its public key's thumbprint, is among keyIDs. A request
	// holds its key until it expires, whatever becomes of the account. Login
	// asks it before answering UnknownKey: the passkey a new device made for a
	// request joins an account once the request is approved.
	KeyRequestHoldsKey(ctx context.Context, keyIDs []string) (bool, error)
}

// KeyRequestCreate is what CreateKeyRequest stores.
type KeyRequestCreate struct {
	// The request as every read answers it.
	Request *v1.KeyRequest

	// As `KeyRequestCreateRequest.session_verifier`. Kept beside the request,
	// and never read back.
	SessionVerifier string
}

// KeyRequestSpend is what SpendKeyRequest spends.
type KeyRequestSpend struct {
	// As `KeyRequest.id`.
	ID string

	// The verifier the session secret hashes to, compared with the one the
	// request was created with.
	SessionVerifier string
}
