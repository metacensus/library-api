package store

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
)

// Kind is the closed vocabulary a Store speaks, independent of any backend's
// own error strings. It exists so go/service maps a Kind to an HTTP status
// (mapErr) rather than string-matching a driver message.
//
// A Kind both names the failure and is itself an error, so a backend can return
// a bare Kind for the common case and callers can test with errors.Is:
//
//	if errors.Is(err, store.NotFound) { ... }
//
// Wrap a Kind with Errf when the failure carries context worth logging; the
// wrapped value still satisfies errors.Is(err, kind).
type Kind string

const (
	// NotFound: no record with the given id (or tuple) exists.
	NotFound Kind = "not_found"

	// AlreadyExists: a uniqueness rule the store owns is violated — an email
	// already enrolled, or a server-minted id that collides with a stored one.
	AlreadyExists Kind = "already_exists"

	// InvalidContent: the request is self-inconsistent or unsatisfiable against
	// state in a way no retry fixes — a required id absent from signed content,
	// a signed id disagreeing with its addressing tuple, or a parent (topic for
	// a prop, prop for a vote) that does not exist. Distinct from
	// SignatureInvalid: the bytes may be perfectly signed and still name a
	// parent that isn't there.
	InvalidContent Kind = "invalid_content"

	// SignatureInvalid: the user (or institutional) signature does not stand —
	// the digest fails, the key_id resolves to no enrolled key, or an inline
	// key's thumbprint mismatches its key_id. See README.md, "The signing
	// chain".
	SignatureInvalid Kind = "signature_invalid"

	// SignatureStale: the user signature verifies, but its time is more than
	// SignatureWindow from the record's recorded. See README.md, "The signing
	// chain".
	SignatureStale Kind = "signature_stale"

	// Unauthenticated: the caller could not be established, or the caller
	// established by the session is not the author named by the signature. A
	// login token says who is connected; only the signature says who authored
	// the record, and a write whose two disagree is refused here.
	Unauthenticated Kind = "unauthenticated"

	// UnknownKey: a login's signature recovers no key any account holds, a
	// removed user's key included, so the passkey that made it may be dropped.
	// Login answers Unauthenticated instead for a key a live device link or key
	// request holds (DeviceLinks.DeviceLinkHoldsKey,
	// KeyRequests.KeyRequestHoldsKey).
	UnknownKey Kind = "unknown_key"

	// Unavailable: the backend could not answer and the same request might
	// succeed later — a lost or timed-out connection, or a conflict detected at
	// commit. The one Kind that means retry may work.
	Unavailable Kind = "unavailable"

	// NotHolder: the user does not hold the question they write to.
	NotHolder Kind = "not_holder"

	// Submitted: the user has submitted their review of the question; their
	// answers and grade no longer change, and they cannot leave.
	Submitted Kind = "submitted"

	// Incomplete: a submission lacks the grade, a required answer or a
	// required reason.
	Incomplete Kind = "incomplete"

	// ReasonOmitted: a reason is set where its criterion's reason is Omitted.
	ReasonOmitted Kind = "reason_omitted"

	// StaleRevision: a write's revision is not the one the record's latest
	// admits.
	StaleRevision Kind = "stale_revision"

	// Unconfirmed: no member has confirmed the spec revision.
	Unconfirmed Kind = "unconfirmed"

	// NotRunner: the caller is not the worker bound to the write.
	NotRunner Kind = "not_runner"

	// Finished: the analysis is no longer running, or the run is complete and
	// takes no more writes.
	Finished Kind = "finished"

	// SandboxRequired: a spec's first message would open its session in the
	// latest revision's sandbox, and that is Unspecified.
	SandboxRequired Kind = "sandbox_required"

	// SandboxChanged: a revision or a proposal names a sandbox other than the
	// one the spec's session opened in.
	SandboxChanged Kind = "sandbox_changed"
)

func (k Kind) Error() string { return string(k) }

// Error carries a Kind together with the operation and cause, for logs. The
// Kind is what the server switches on; Op and Err are never shown to a client.
type Error struct {
	Kind Kind
	Op   string // the Store method, e.g. "CreateProp"
	Err  error  // the backend cause, for logs only; may be nil
}

func (e *Error) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Op, e.Kind, e.Err)
	}
	return fmt.Sprintf("%s: %s", e.Op, e.Kind)
}

// Unwrap exposes both the Kind and the cause, so errors.Is(err, store.NotFound)
// and errors.Is(err, someDriverErr) both hold.
func (e *Error) Unwrap() []error {
	if e.Err == nil {
		return []error{e.Kind}
	}
	return []error{e.Kind, e.Err}
}

// Errf wraps a cause with a Kind and the failing Store method (op); cause may
// be nil.
func Errf(kind Kind, op string, cause error) *Error {
	return &Error{Kind: kind, Op: op, Err: cause}
}

// KindOf reports the Kind an error carries, or "" if it carries none — the
// server's single point of translation to a status. A bare Kind, a wrapped
// one, and an *Error all satisfy this, since each holds a Kind errors.As
// reaches.
func KindOf(err error) Kind {
	var k Kind
	if errors.As(err, &k) {
		return k
	}
	return ""
}

// Wrap classifies a backend's error from the Store method op, the one rule
// every backend shares. An error that already carries a Kind (bare, wrapped,
// or inside an *Error) passes through as it is. Otherwise classify, the backend's own
// driver table, names its Kind, or "" for none; classify may be nil. Then a
// cancelled or expired context, a *net.OpError, a net.Error that timed out
// and an EOF are Unavailable.
// Anything left is wrapped with op and carries no Kind, which the server
// answers as an internal error. A nil err is nil.
func Wrap(op string, err error, classify func(error) Kind) error {
	if err == nil {
		return nil
	}
	if KindOf(err) != "" {
		return err
	}
	if classify != nil {
		if kind := classify(err); kind != "" {
			return Errf(kind, op, err)
		}
	}
	var opErr *net.OpError
	var netErr net.Error
	switch {
	case errors.Is(err, context.Canceled),
		errors.Is(err, context.DeadlineExceeded),
		errors.As(err, &opErr),
		errors.As(err, &netErr) && netErr.Timeout(),
		errors.Is(err, io.EOF),
		errors.Is(err, io.ErrUnexpectedEOF):
		return Errf(Unavailable, op, err)
	}
	return fmt.Errorf("%s: %w", op, err)
}
