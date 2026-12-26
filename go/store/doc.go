// Package store is the persistence seam of the MetaCensus API: the Go
// interfaces the shared server layer calls and every persistence backend
// implements — Store for signed and anchored records, Unsigned for unsigned
// ones, Files for the sealed files. Every implementation runs
// go/store/storetest to prove it honours this contract.
//
// The seam lives here, in metacensus/library-api, beside go/server and go/signing,
// because it is defined entirely in terms of the contract types and shares
// their compatibility story; a separate repo would split the interfaces from the
// messages they are written in. See Store for the rules that fix its shape.
//
// # What this seam deliberately leaves out
//
// Key storage and resolution. How a key_id resolves to a public key and its
// owner, and how a key history lets an old signature resolve against the key in
// force when it was made, is handled below this seam — each backend stores keys
// its own way. The enrolling key is bound at CreateAccount and never carried on a
// later record. Which stored timestamp selects the key from the rotation
// history — recorded, or the signature's own time — is a backend-internal
// choice this interface does not force. How a backend holds which keys are
// revoked, apart from the revocation record a Remover may clear, is its own
// too; CreateKeyRevocation says what a revoked key still does.
//
// Pagination and sort. No method takes page/limit/cursor or an order, and
// TestPaginationShape guards the contract against it. Lists return
// everything; when a route genuinely needs to page, that is a deliberate
// per-route decision, not a default this interface bakes in. A filter a route
// declares as a query field reaches the store as an argument (ListTopicVotes's
// userID) or a method of its own (ListMemberTopics).
//
// MVCC. This pass does not model versioning, so a conflict a backend detects at
// commit is absorbed into Unavailable rather than given a Kind of its own.
//
// The institutional signature's runtime. common.proto carries the
// institutional_signature (a second Signature, in the same format as the user's;
// the reserved slot is spent), so no later wire break is needed to populate it;
// but computing and verifying it — its digest over the user signature it nests
// over, its acceptance policy — is not defined here. The store persists the
// field as given and, this pass, defines no check on it.
package store
