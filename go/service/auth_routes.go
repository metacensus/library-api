package service

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/mail"
	"time"

	"github.com/metacensus/library-api/go/auth"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// CreateLoginChallenge mints the challenge one Login signs. Every attempt
// counts against the caller's address, as a Login does.
func (h *Handlers) CreateLoginChallenge(ctx context.Context, _ *v1.LoginChallengeCreateRequest) (*v1.LoginChallenge, error) {
	if err := takeIP(ctx, h.loginIP); err != nil {
		return nil, err
	}
	challenge, expires, err := h.challenges.Issue(ctx)
	if err != nil {
		return nil, authStoreErr(err, internal(err))
	}
	return &v1.LoginChallenge{Challenge: b64.EncodeToString(challenge), Expires: timestamppb.New(expires)}, nil
}

// Login opens a session for the account holding the key that made the
// assertion. The challenge the assertion signs rides in its clientDataJSON, and
// is spent before anything else is checked, so it serves one attempt and an
// assertion over anything Challenges did not mint, a record's digest among
// them, is refused. The assertion names no key: the store is asked in one call
// for the owner of whichever key recovered from its signature it holds. A key
// no account holds answers unknown_key, unless a live key request holds it,
// or the store cannot say: that key joins an account once its request is
// approved, so it answers unauthenticated. The session records the key: the
// recovered key the account holds live, read after the store answers; a login
// whose key is no longer live then answers unauthenticated, and one whose keys
// cannot be read answers as the read failed. Once the session is issued, the
// store is asked again; unless it names the same owner, the session is ended
// and the login answers unavailable where the store cannot say, and
// unauthenticated otherwise, so a login racing a revocation of its key keeps
// no session. Every attempt counts against the caller's address.
func (h *Handlers) Login(ctx context.Context, req *v1.LoginRequest) (*v1.Session, error) {
	if err := takeIP(ctx, h.loginIP); err != nil {
		return nil, err
	}
	refused := unauthenticated("authentication required")
	assertion := req.GetAssertion()
	challenge, err := loginChallenge(assertion)
	if err != nil {
		return nil, refused
	}
	if err := h.challenges.Spend(ctx, challenge); err != nil {
		return nil, authStoreErr(err, refused)
	}
	keys, err := signing.CandidateKeys(assertion)
	if err != nil {
		return nil, refused
	}
	keyIDs := make([]string, 0, len(keys))
	for _, k := range keys {
		id, err := signing.KeyID(k)
		if err != nil {
			return nil, internal(err)
		}
		keyIDs = append(keyIDs, id)
	}
	id, err := h.store.Authenticate(ctx, keyIDs, challenge, assertion)
	switch store.KindOf(err) {
	case store.UnknownKey:
		if held, herr := h.keyRequestHolds(ctx, keyIDs); held || herr != nil {
			return nil, refused
		}
		return nil, mapErr(err)
	case store.Unavailable, "":
		if err != nil {
			return nil, mapErr(err)
		}
	default:
		return nil, refused
	}
	keyID, err := h.signedInKey(ctx, id, keyIDs)
	if err != nil {
		return nil, err
	}
	if keyID == "" {
		return nil, refused
	}
	t, err := h.sessions.IssueWithKey(ctx, id, keyID)
	if err != nil {
		return nil, authStoreErr(err, internal(err))
	}
	if again, err := h.store.Authenticate(ctx, keyIDs, challenge, assertion); err != nil || again != id {
		if rerr := h.sessions.Revoke(context.WithoutCancel(ctx), t.Refresh); rerr != nil {
			slog.ErrorContext(ctx, "a refused login's session not ended", "user", id, "err", rerr)
		}
		if store.KindOf(err) == store.Unavailable {
			return nil, mapErr(err)
		}
		return nil, refused
	}
	return h.session(ctx, t), nil
}

// signedInKey is the one of keyIDs, the keys a login's assertion recovers, that
// is a live key of userID's account, or empty when none is, or the account is
// gone: the key the store authenticated, unless it was revoked since.
func (h *Handlers) signedInKey(ctx context.Context, userID string, keyIDs []string) (string, error) {
	user, err := h.store.GetUser(ctx, userID)
	if store.KindOf(err) == store.NotFound {
		return "", nil
	}
	if err != nil {
		return "", mapErr(err)
	}
	live, _, err := h.keysOf(ctx, user)
	if err != nil {
		return "", err
	}
	for _, keyID := range keyIDs {
		if live[keyID] {
			return keyID, nil
		}
	}
	return "", nil
}

// loginChallenge reads the challenge a login assertion's clientDataJSON
// carries.
func loginChallenge(a *v1.Signature_Assertion) ([]byte, error) {
	cdj, err := b64.DecodeString(a.GetClientDataJson())
	if err != nil {
		return nil, err
	}
	var cd struct {
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal(cdj, &cd); err != nil {
		return nil, err
	}
	return b64.DecodeString(cd.Challenge)
}

// SignUp enrolls a user and returns a session for the new id. The enrolling key
// travels on the request (trust on first use), not on the signature — the store
// binds it under the signature's key_id, which must thumbprint it. The signature
// carries no signer id: the id is minted here, and the author is the enrolled
// key's owner, never a client claim. Every attempt counts against the caller's
// address and the email, checked before the content. The content is refused,
// never rewritten, as invalid_content unless the country is an assigned
// ISO 3166-1 alpha-2 code or XK and the email is a bare address of at most 254
// bytes. The passkey's credential id and the account's user handle are
// refused as field_invalid unless both are base64url, the handle of 1 to 64
// bytes.
func (h *Handlers) SignUp(ctx context.Context, req *v1.SignUpRequest) (*v1.Session, error) {
	if err := takeIP(ctx, h.signUpIP); err != nil {
		return nil, err
	}
	if err := h.signUpEmail.take(ctx, emailKey(req.GetContent().GetEmail())); err != nil {
		return nil, err
	}
	if err := validateSignUp(req); err != nil {
		return nil, err
	}
	if req.GetPublicKey() == "" {
		return nil, badRequest("field_invalid", "sign-up must carry the enrolling public key in public_key")
	}
	if err := validateCredential(req); err != nil {
		return nil, err
	}

	record := &v1.UserSigned{
		Id:             store.NewID(store.UserID),
		Recorded:       timestamppb.New(h.now()),
		Content:        req.GetContent(),
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	if err := h.store.CreateAccount(ctx, record, req.GetPublicKey(), req.GetCredentialId(), req.GetUserHandle()); err != nil {
		return nil, mapErr(err)
	}
	return h.issue(ctx, record.Id, record.GetUserSignature().GetKeyId())
}

// validateCredential refuses a credential id or user handle the store would
// keep unchecked and the browser could not read back.
func validateCredential(req *v1.SignUpRequest) error {
	if _, err := b64.DecodeString(req.GetCredentialId()); err != nil || req.GetCredentialId() == "" {
		return badRequest(routes.CodeFieldInvalid, "credential_id must be the passkey's credential id, base64url")
	}
	if handle, err := b64.DecodeString(req.GetUserHandle()); err != nil || len(handle) == 0 || len(handle) > 64 {
		return badRequest(routes.CodeFieldInvalid, "user_handle must be base64url of 1 to 64 bytes")
	}
	return nil
}

// validateSignUp refuses the content the store would keep unchecked.
func validateSignUp(req *v1.SignUpRequest) error {
	if _, ok := countryCodes[req.GetContent().GetCountry()]; !ok {
		return invalidContent("country must be an ISO 3166-1 alpha-2 code in upper case, or XK")
	}
	email := req.GetContent().GetEmail()
	if addr, err := mail.ParseAddress(email); err != nil || addr.Address != email || len(email) > 254 {
		return invalidContent("email must be one address of at most 254 bytes, without a name")
	}
	return nil
}

// Refresh rotates the refresh token, minting a fresh session. It prefers the
// token the adapter read from the cookie over the request body. A missing,
// expired or already-rotated token is all one 401. A session whose account the
// store no longer holds, or holds removed, answers account_gone, and the first
// renewal to find it gone ends every session of that account at once; where the
// sessions cannot end an account's (auth.AccountSessions), it ends its own. A
// session whose key the account no longer holds live, as after a reseed that
// keeps the account and changes its keys, answers account_gone too and ends
// alone: the account's other keys still stand. A store that cannot read the
// account, or is unavailable for its keys, leaves the session renewed: the
// refresh token is the credential, and the next renewal reads them again. Keys
// read but unusable, such as one that does not decode, end the session and
// answer as the read failed.
func (h *Handlers) Refresh(ctx context.Context, req *v1.RefreshRequest) (*v1.Session, error) {
	token := req.GetRefreshToken()
	if c, ok := auth.RefreshCookieFrom(ctx); ok && c != "" {
		token = c
	}
	if token == "" {
		return nil, unauthenticated("authentication required")
	}
	caller, keyID, t, err := h.sessions.RenewWithKey(ctx, token)
	if err != nil {
		return nil, authStoreErr(err, unauthenticated("authentication required"))
	}
	user, err := h.store.GetUser(ctx, caller)
	if store.KindOf(err) == store.NotFound || (err == nil && user.GetRemoval() != nil) {
		if rerr := h.endGone(ctx, caller, t.Refresh); rerr != nil {
			slog.ErrorContext(ctx, "a gone account's sessions not ended", "user", caller, "err", rerr)
		}
		return nil, &server.Error{Status: http.StatusUnauthorized, Code: routes.CodeAccountGone, Message: "the session's account no longer exists or was removed"}
	}
	if err != nil {
		slog.WarnContext(ctx, "a session renewed without reading its account", "user", caller, "err", err)
		return h.session(ctx, t), nil
	}
	if keyID == "" {
		return h.session(ctx, t), nil
	}
	live, _, kerr := h.keysOf(ctx, user)
	if se := (*server.Error)(nil); errors.As(kerr, &se) && se.Status == http.StatusServiceUnavailable {
		slog.WarnContext(ctx, "a session renewed without reading its account's keys", "user", caller, "err", kerr)
		return h.session(ctx, t), nil
	}
	if kerr != nil {
		if rerr := h.sessions.Revoke(ctx, t.Refresh); rerr != nil {
			slog.ErrorContext(ctx, "a session whose keys could not be read not ended", "user", caller, "err", rerr)
		}
		return nil, kerr
	}
	if !live[keyID] {
		if rerr := h.sessions.Revoke(ctx, t.Refresh); rerr != nil {
			slog.ErrorContext(ctx, "a gone key's session not ended", "user", caller, "key", keyID, "err", rerr)
		}
		return nil, &server.Error{Status: http.StatusUnauthorized, Code: routes.CodeAccountGone, Message: "the session's key is no longer on its account"}
	}
	return h.session(ctx, t), nil
}

// endGone ends every session of caller, whose account is gone, or the lineage
// refresh belongs to where the sessions cannot end them all.
func (h *Handlers) endGone(ctx context.Context, caller, refresh string) error {
	if sessions, ok := h.sessions.(auth.AccountSessions); ok {
		return sessions.RevokeCaller(ctx, caller)
	}
	return h.sessions.Revoke(ctx, refresh)
}

// Logout revokes the session its refresh token names — the token, its rotation
// lineage and its access tokens. It prefers the cookie the adapter carried over
// the body field. No token is a no-op success, and revoking one already gone is
// not an error, so a double logout is idempotent.
func (h *Handlers) Logout(ctx context.Context, req *v1.LogoutRequest) (*v1.LogoutResponse, error) {
	token := req.GetRefreshToken()
	if c, ok := auth.RefreshCookieFrom(ctx); ok && c != "" {
		token = c
	}
	if token != "" {
		if err := h.sessions.Revoke(ctx, token); err != nil {
			return nil, authStoreErr(err, internal(err))
		}
	}
	return &v1.LogoutResponse{}, nil
}

// b64 is the encoding every byte string in the signing chain uses.
var b64 = base64.RawURLEncoding

func (h *Handlers) issue(ctx context.Context, id, keyID string) (*v1.Session, error) {
	t, err := h.sessions.IssueWithKey(ctx, id, keyID)
	if err != nil {
		return nil, authStoreErr(err, internal(err))
	}
	return h.session(ctx, t), nil
}

// authStoreErr answers an error from Sessions or Challenges as
// auth.ErrUnavailable says, and with otherwise for anything else.
func authStoreErr(err error, otherwise *server.Error) *server.Error {
	if errors.Is(err, auth.ErrUnavailable) {
		return unavailable("the backend is temporarily unavailable", err)
	}
	return otherwise
}

// session maps a freshly minted token pair to the wire Session, and records the
// refresh token's remaining lifetime as the refresh cookie's Max-Age, unless
// the pair carries no RefreshExpiry. expires_in is the access token's remaining
// lifetime in whole seconds; refresh_token rides the body until the cookie
// adapter lifts it into an HttpOnly cookie for a browser.
func (h *Handlers) session(ctx context.Context, t auth.Tokens) *v1.Session {
	if !t.RefreshExpiry.IsZero() {
		auth.SetRefreshCookieMaxAge(ctx, t.RefreshExpiry.Sub(h.now()))
	}
	return &v1.Session{
		Token:        t.Access,
		ExpiresIn:    int32(t.AccessExpiry.Sub(h.now()) / time.Second),
		RefreshToken: t.Refresh,
	}
}
