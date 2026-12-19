// Package auth is the caller-resolution seam: how a login becomes a session,
// and a request's access token the callerID the service layer signs its work
// with. It is the second outbound port beside store — a backend plugs in a
// Sessions, a Challenges and a Verifications, and the service depends only on
// these interfaces.
//
// # The token model
//
// Two tokens, the browser-auth standard. An access token is short-lived and
// opaque, sent as `Authorization: Bearer <token>`; Resolve turns it back into a
// caller on every authenticated request, and it expires on its own. A refresh
// token is long-lived, single-use and rotated: Refresh consumes one and mints a
// fresh pair, Revoke ends the whole lineage at logout. Both are opaque and
// server-stored — the point of storing them is that logout can drop them now,
// which a self-describing token could not promise before its own expiry.
//
// The CookieAdapter (see cookie.go) is what keeps the refresh token out of a
// browser's JavaScript: it moves the token between the JSON contract and an
// HttpOnly cookie, and it is the one piece designed to relocate to a reverse
// proxy without the handlers or this port changing.
//
// # MemorySessions, MemoryChallenges and MemoryVerifications are still placeholders
//
// The model is designed; the storage is not. All three hold it in memory: a
// restart forgets every session, challenge and open verification, and none is
// safe across processes. Swap them for persistent ones before this is
// anything but a demo.
// The signature over each record, verified inside the store boundary, remains
// the real proof of authorship — a session token only says who is connected.
// See go/contract and go/store.
package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/metacensus/library-api/go/server"
)

// Tokens is one freshly minted access+refresh pair and the access token's
// expiry. The service maps AccessExpiry to the wire's expires_in; the refresh
// token's lifetime is the Sessions implementation's own, held in its store.
type Tokens struct {
	Access       string
	AccessExpiry time.Time
	Refresh      string
}

// Sessions is the session port; go/auth/sessiontest checks an implementation
// against these promises. A refused token is a non-nil error.
//
// Issue opens a new session lineage for a freshly authenticated caller (login,
// sign-up) and mints its first pair; it refuses an empty callerID.
//
// Resolve returns the caller a live access token belongs to. An access token
// resolves until its AccessExpiry and is refused from that instant on; an
// unknown access token is refused.
//
// Refresh consumes a refresh token and mints a new pair for the same caller on
// the same lineage. A refresh token is single-use: once consumed it is refused.
// It is refused too once the refresh lifetime has passed since it was minted,
// and when it is unknown.
//
// Revoke ends the lineage a refresh token belongs to (logout): every access and
// refresh token minted on it is refused from then on, and every other lineage,
// the same caller's included, is untouched. Revoking a token it does not hold
// is not an error, so a double logout is idempotent.
type Sessions interface {
	Issue(ctx context.Context, callerID string) (Tokens, error)
	Resolve(ctx context.Context, access string) (callerID string, err error)
	Refresh(ctx context.Context, refresh string) (callerID string, t Tokens, err error)
	Revoke(ctx context.Context, refresh string) error
}

// Challenges is the login-challenge port; go/auth/challengetest checks an
// implementation against these promises. A refused challenge is a non-nil
// error.
//
// Issue mints a challenge for one login: 32 random bytes, a new one every
// call, and the instant it expires.
//
// Spend accepts a challenge Issue minted, once, before it expires, and the
// first Spend uses it up whether or not the login it carries succeeds. A
// challenge already spent is refused, and so is one presented at or after its
// expiry, and one Issue never minted.
type Challenges interface {
	Issue(ctx context.Context) (challenge []byte, expires time.Time, err error)
	Spend(ctx context.Context, challenge []byte) error
}

// Verifications is the email-verification port; go/auth/verificationtest
// checks an implementation against these promises. A refused call is a
// non-nil error, and ErrCodeWrong, ErrCodeSpent, ErrTooSoon and ErrVerified
// are the refusals a caller tells apart (errors.Is). It keeps a code's hash,
// never the code.
//
// Start opens a verification for a new account and sends it its first code:
// six decimal digits, which expire CodeTTL after it is issued. The account is
// unverified until Confirm accepts a code.
//
// Issue replaces the account's code with a new one, and the last is wrong
// from then on. It is refused with ErrTooSoon within CodeInterval of the last
// code, or once DailyCodes codes were issued in the 24 hours before; Start's
// code counts toward both. It is refused with ErrVerified for an account with
// no open verification.
//
// Confirm accepts the account's latest code before it expires, and the
// account is verified from then on. A wrong code is refused with ErrCodeWrong,
// and the MaxTries-th wrong code ends the code it was tried against. A code
// that expired or was ended is refused with ErrCodeSpent, as is every code
// once the account is verified.
//
// Status says whether the account is verified, as every account with no open
// verification is, and otherwise when its code expires and when Issue next
// accepts.
type Verifications interface {
	Start(ctx context.Context, userID string) (Code, error)
	Issue(ctx context.Context, userID string) (Code, error)
	Confirm(ctx context.Context, userID, code string) error
	Status(ctx context.Context, userID string) (Verification, error)
}

// The limits a Verifications holds, as library-api#216 decides them.
const (
	CodeTTL      = 15 * time.Minute
	MaxTries     = 5
	CodeInterval = time.Minute
	DailyCodes   = 10
)

var (
	ErrCodeWrong = errors.New("auth: verification code wrong")
	ErrCodeSpent = errors.New("auth: verification code expired or ended")
	ErrTooSoon   = errors.New("auth: verification code issued too recently or too often")
	ErrVerified  = errors.New("auth: email address already verified")
)

// Code is a freshly issued verification code: the digits to send, when they
// expire, and when Issue next accepts.
type Code struct {
	Code      string
	Expires   time.Time
	NextIssue time.Time
}

// Verification is an account's verification state. Expires and NextIssue
// are zero once it is verified.
type Verification struct {
	Verified  bool
	Expires   time.Time
	NextIssue time.Time
}

// ctxKey is unexported so only this package can put a value on a context; a
// handler reads them back through CallerFrom and RefreshCookieFrom.
type ctxKey int

const (
	callerKey ctxKey = iota
	refreshCookieKey
)

// CallerFrom returns the callerID the middleware resolved, or "" and false on a
// request that did not pass through it, or passed through OptionalMiddleware
// without a session. Writes and GetSelf require it.
func CallerFrom(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(callerKey).(string)
	return id, ok
}

// RefreshCookieFrom returns the refresh token the CookieAdapter read off the
// request's HttpOnly cookie, or "" and false when the request carried none. The
// Refresh and Logout handlers prefer it over the body field, so a browser can
// leave the field empty and let the cookie speak.
func RefreshCookieFrom(ctx context.Context) (string, bool) {
	tok, ok := ctx.Value(refreshCookieKey).(string)
	return tok, ok
}

// Middleware resolves the bearer access token against s and, on success,
// carries the callerID onto the request context for the handler beneath it. A
// missing or unresolvable token is a 401 in the contract's error envelope, and
// the handler never runs. The service layer chooses which routes it wraps — the
// authenticated content routes, not the session-establishing ones, which cannot
// require a live token to establish one. See Handlers.Register.
func Middleware(s Sessions) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			token, err := tokenFromHeader(r)
			if err != nil {
				server.WriteError(w, unauthorized("no bearer token"))
				return
			}
			callerID, err := s.Resolve(r.Context(), token)
			if err != nil {
				server.WriteError(w, unauthorized("token does not resolve to a caller"))
				return
			}
			ctx := context.WithValue(r.Context(), callerKey, callerID)
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// OptionalMiddleware is Middleware for routes some callers reach without a
// session: a request whose token resolves carries its callerID, and any other
// goes on without one, for the handler to refuse where it needs a caller.
func OptionalMiddleware(s Sessions) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if token, err := tokenFromHeader(r); err == nil {
				if callerID, err := s.Resolve(r.Context(), token); err == nil {
					r = r.WithContext(context.WithValue(r.Context(), callerKey, callerID))
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}

// unauthorized is the one 401 shape this package emits; its message never says
// whether the token was absent, malformed or unknown, to keep it from probing.
func unauthorized(logDetail string) *server.Error {
	return &server.Error{
		Status:  http.StatusUnauthorized,
		Code:    "unauthenticated",
		Message: "authentication required",
		Err:     errors.New(logDetail),
	}
}

func tokenFromHeader(r *http.Request) (string, error) {
	h := r.Header.Get("Authorization")
	if h == "" {
		return "", errors.New("authorization header missing")
	}
	scheme, token, ok := strings.Cut(h, " ")
	if !ok || !strings.EqualFold(scheme, "bearer") || token == "" {
		return "", errors.New("authorization header is not a bearer token")
	}
	return token, nil
}
