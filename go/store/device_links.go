package store

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// DeviceLinks holds device links: unsigned, short-lived, never on a ledger.
// Optional: without it the device-link routes answer 503. A link whose
// `expires` has passed, read against the store's clock, reads as absent
// (NotFound) everywhere. The link, its
// claim and its possession are minted above this seam; its state is what
// the transitions below move it through.
type DeviceLinks interface {
	// CreateDeviceLink stores a minted Pending link, and may first delete
	// expired ones. AlreadyExists if the id, or the code among live links, is
	// taken.
	CreateDeviceLink(ctx context.Context, link *v1.DeviceLink) error

	// GetDeviceLink returns the live link with the id. NotFound if there is
	// none.
	GetDeviceLink(ctx context.Context, id string) (*v1.DeviceLink, error)

	// LookupDeviceLink finds the live link holding a normalised code. NotFound
	// if there is none.
	LookupDeviceLink(ctx context.Context, code string) (*v1.DeviceLink, error)

	// ClaimDeviceLink moves a Pending link to Claimed, atomically. NotFound if
	// there is no live link with the id. AlreadyExists if it is not Pending.
	ClaimDeviceLink(ctx context.Context, id string, claim *v1.DeviceLinkClaim) error

	// ProveDeviceLink moves a Claimed link to Proven, once the possession
	// verifies (signing.VerifyUser) against the link's key, over
	// Key{public_key, credential_id, claim.user_id}, with key_id the key's
	// thumbprint. It is the one Unsigned-form method that checks a proof:
	// otherwise anyone holding the id could wedge the link with garbage.
	// NotFound if there is no live link with the id; InvalidContent while
	// Pending; AlreadyExists once Proven. Past those, SignatureInvalid if it does
	// not verify, and SignatureStale if it verifies but its time is more than
	// SignatureWindow from its recorded.
	ProveDeviceLink(ctx context.Context, id string, possession *v1.DeviceLinkPossession) error

	// DeviceLinkHoldsKey reports whether a live link, in any state, holds a key
	// whose key_id, its public key's thumbprint, is among keyIDs. A link holds
	// its key until it expires, whatever becomes of the account. Login asks it
	// before answering UnknownKey: the passkey a new device made when it opened
	// a link joins an account once the link is approved.
	DeviceLinkHoldsKey(ctx context.Context, keyIDs []string) (bool, error)
}
