package service

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/metacensus/library-api/go/auth"
	"github.com/metacensus/library-api/go/kit"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	// keyRequestTTL is how long a request lives, from its recorded.
	keyRequestTTL = 10 * time.Minute

	// keyRequestIDBytes is how many random bytes a request's id, and its
	// session secret, hold.
	keyRequestIDBytes = 32

	// userAgentMax is the most of a User-Agent header a request keeps, in
	// bytes.
	userAgentMax = 512
)

// keyRequestStore is the backend holding key requests, or a 503 if none does.
func (h *Handlers) keyRequestStore() (store.KeyRequests, *server.Error) {
	if h.keyRequests == nil {
		return nil, unavailable("no store for key requests is configured", nil)
	}
	return h.keyRequests, nil
}

// CreateKeyRequest stores a new device's request to add its key to the
// account its link names, unless a live request already holds the key or the
// account already holds it. It needs no session, so it counts against the
// caller's address. The store checks the possession, so a poster who holds
// only the id cannot wedge it with garbage.
func (h *Handlers) CreateKeyRequest(ctx context.Context, req *v1.KeyRequestCreateRequest) (*v1.KeyRequest, error) {
	ks, rerr := h.keyRequestStore()
	if rerr != nil {
		return nil, rerr
	}
	if err := takeIP(ctx, h.keyRequestIP); err != nil {
		return nil, err
	}
	if !validKeyRequestID(req.GetKeyRequestId()) {
		return nil, badRequest(routes.CodeFieldInvalid, "This add-a-key link is not valid.")
	}
	if !validKeyRequestID(req.GetSessionVerifier()) {
		return nil, badRequest(routes.CodeFieldInvalid, "session_verifier must be 32 bytes, base64url without padding")
	}
	keyID, err := keyIDOf(req.GetPublicKey())
	if err != nil {
		return nil, badRequest(routes.CodeFieldInvalid, "public_key must be a base64url SPKI DER P-256 key")
	}
	if req.GetCredentialId() == "" {
		return nil, badRequest(routes.CodeFieldInvalid, "credential_id is required")
	}
	if _, err := h.liveAccount(ctx, req.GetUserId()); err != nil {
		return nil, err
	}
	// A key already on the account never needs a request. It is checked
	// first: the request that approved it holds it until that request
	// expires. Approval is derived from the key, so one live request at a
	// time holds any other key.
	enrolled, err := h.keyApproved(ctx, req.GetUserId(), req.GetPublicKey())
	if err != nil {
		return nil, err
	}
	if enrolled {
		return nil, &server.Error{Status: http.StatusConflict, Code: routes.CodeKeyOnAccount, Message: "This key is already on the account."}
	}
	held, err := ks.KeyRequestHoldsKey(ctx, []string{keyID})
	if err != nil {
		return nil, mapErr(err)
	}
	if held {
		return nil, &server.Error{Status: http.StatusConflict, Code: routes.CodeAlreadyExists, Message: "Another request already holds this key."}
	}
	now := h.now()
	kr := &v1.KeyRequest{
		Id:           req.GetKeyRequestId(),
		Recorded:     timestamppb.New(now),
		Expires:      timestamppb.New(now.Add(keyRequestTTL)),
		UserId:       req.GetUserId(),
		PublicKey:    req.GetPublicKey(),
		CredentialId: req.GetCredentialId(),
		Possession:   req.GetPossession(),
		UserAgent:    userAgentFrom(ctx),
		Network:      coarseNetwork(clientIP(ctx)),
		State:        v1.KeyRequest_Pending,
	}
	if err := ks.CreateKeyRequest(ctx, store.KeyRequestCreate{Request: kr, SessionVerifier: req.GetSessionVerifier()}); err != nil {
		return nil, keyRequestErr(err, "Another device already answered this link.")
	}
	return kr, nil
}

// GetKeyRequest answers a request whole to the account it names, with the
// reader's coarse network beside the requester's. Any other caller reads only
// an Approved request's id, expires and state, and a Pending one is absent to
// them, so a reader who is not its account learns only that it was approved.
func (h *Handlers) GetKeyRequest(ctx context.Context, req *v1.KeyRequestGetRequest) (*v1.KeyRequest, error) {
	ks, rerr := h.keyRequestStore()
	if rerr != nil {
		return nil, rerr
	}
	id := req.GetKeyRequestId()
	if !validKeyRequestID(id) {
		return nil, keyRequestAbsent()
	}
	if err := h.keyRequestPoll.take(ctx, id); err != nil {
		return nil, err
	}
	kr, err := ks.GetKeyRequest(ctx, id)
	if err != nil {
		return nil, keyRequestErr(err, "")
	}
	approved, err := h.keyApproved(ctx, kr.GetUserId(), kr.GetPublicKey())
	if err != nil {
		return nil, err
	}
	if approved {
		kr.State = v1.KeyRequest_Approved
	}
	if caller, ok := auth.CallerFrom(ctx); ok && caller != "" && caller == kr.GetUserId() {
		kr.CallerNetwork = coarseNetwork(clientIP(ctx))
		return kr, nil
	}
	if !approved {
		return nil, keyRequestAbsent()
	}
	return &v1.KeyRequest{Id: kr.GetId(), Expires: kr.GetExpires(), State: kr.GetState()}, nil
}

// CreateKeyRequestSession trades an Approved request for a session on its
// account, once, for the device holding the secret whose hash it posted. It
// needs no session and prompts for no passkey. The store compares the
// secret's hash with the request's verifier as it spends. The session is
// issued before the request is spent, so a failed issue leaves the request
// to trade again; of concurrent trades, the one whose spend wins keeps its
// session, and every other ends its own. Once spent, the account and the
// approval are checked again; unless both still hold, the session is ended and
// the trade refused, as Login keeps a login racing a revocation of its key
// from keeping a session.
func (h *Handlers) CreateKeyRequestSession(ctx context.Context, req *v1.KeyRequestSessionCreateRequest) (*v1.Session, error) {
	ks, rerr := h.keyRequestStore()
	if rerr != nil {
		return nil, rerr
	}
	id := req.GetKeyRequestId()
	if !validKeyRequestID(id) {
		return nil, keyRequestAbsent()
	}
	if err := h.keyRequestSession.take(ctx, id); err != nil {
		return nil, err
	}
	verifier, ok := sessionVerifier(req.GetSessionSecret())
	if !ok {
		return nil, notTheRequester()
	}
	kr, err := ks.GetKeyRequest(ctx, id)
	if err != nil {
		return nil, keyRequestErr(err, "")
	}
	if err := h.keyRequestTradeable(ctx, kr); err != nil {
		return nil, err
	}
	userID := kr.GetUserId()
	keyID, err := keyIDOf(kr.GetPublicKey())
	if err != nil {
		return nil, internal(err)
	}
	t, err := h.sessions.IssueWithKey(ctx, userID, keyID)
	if err != nil {
		return nil, authStoreErr(err, internal(err))
	}
	if err := ks.SpendKeyRequest(ctx, store.KeyRequestSpend{ID: id, SessionVerifier: verifier}); err != nil {
		h.endRefusedSession(ctx, userID, t)
		return nil, keyRequestErr(err, "This request was already used to log in.")
	}
	if err := h.keyRequestTradeable(ctx, kr); err != nil {
		h.endRefusedSession(ctx, userID, t)
		return nil, err
	}
	return h.session(ctx, t), nil
}

// keyRequestTradeable refuses a request whose account is gone, as 404
// account_not_found, or whose key is not approved, as 422 invalid_content.
func (h *Handlers) keyRequestTradeable(ctx context.Context, kr *v1.KeyRequest) error {
	if _, err := h.liveAccount(ctx, kr.GetUserId()); err != nil {
		return err
	}
	approved, err := h.keyApproved(ctx, kr.GetUserId(), kr.GetPublicKey())
	if err != nil {
		return err
	}
	if !approved {
		return invalidContent("This key is not approved yet.")
	}
	return nil
}

// endRefusedSession ends a session a refused trade issued, logging where it
// cannot. It runs on even once the caller goes away, since the session's
// tokens were never returned.
func (h *Handlers) endRefusedSession(ctx context.Context, userID string, t auth.Tokens) {
	if err := h.sessions.Revoke(context.WithoutCancel(ctx), t.Refresh); err != nil {
		kit.Logger(ctx).ErrorContext(ctx, "a refused key request's session not ended", "user", userID, "err", err)
	}
}

// keyApproved reports whether publicKey is among userID's keys and none of
// their revocations names it: the approval a key request derives on every
// read and never stores.
func (h *Handlers) keyApproved(ctx context.Context, userID, publicKey string) (bool, error) {
	keys, err := h.store.ListKeys(ctx, userID)
	if err != nil {
		return false, mapErr(err)
	}
	if !slices.ContainsFunc(keys, func(k *v1.KeySigned) bool { return k.GetContent().GetPublicKey() == publicKey }) {
		return false, nil
	}
	revoked, err := h.revokedKeys(ctx, userID)
	if err != nil {
		return false, err
	}
	keyID, err := keyIDOf(publicKey)
	if err != nil {
		return false, internal(err)
	}
	return !revoked[keyID], nil
}

// liveAccount is the user userID names, refusing as 404 account_not_found a
// user id that names no account, or names one whose content was removed.
func (h *Handlers) liveAccount(ctx context.Context, userID string) (*v1.UserSigned, error) {
	if _, err := store.ParseID(store.UserID, userID); err != nil {
		return nil, accountNotFound()
	}
	user, err := h.store.GetUser(ctx, userID)
	switch {
	case store.KindOf(err) == store.NotFound:
		return nil, accountNotFound()
	case err != nil:
		return nil, mapErr(err)
	case user.GetRemoval() != nil:
		return nil, accountNotFound()
	}
	return user, nil
}

// keyRequestHolds reports whether a live key request holds a key among
// keyIDs, and errs when the store cannot say.
func (h *Handlers) keyRequestHolds(ctx context.Context, keyIDs []string) (bool, error) {
	if h.keyRequests == nil {
		return false, nil
	}
	return h.keyRequests.KeyRequestHoldsKey(ctx, keyIDs)
}

// keyRequestErr is mapErr, with the sentence each key-request refusal shows a
// person; exists is the route's for AlreadyExists.
func keyRequestErr(err error, exists string) *server.Error {
	e := mapErr(err)
	switch store.KindOf(err) {
	case store.NotFound:
		e.Message = keyRequestAbsent().Message
	case store.AlreadyExists:
		e.Message = exists
	case store.Unauthenticated:
		e.Message = notTheRequester().Message
	case store.SignatureInvalid:
		e.Message = "The new key's proof did not verify, so make the key again."
	case store.SignatureStale:
		e.Message = "The new key's proof is too old, so make the key again."
	}
	return e
}

func keyRequestAbsent() *server.Error {
	return &server.Error{Status: http.StatusNotFound, Code: routes.CodeNotFound, Message: "No device has answered this link, or the request expired."}
}

func notTheRequester() *server.Error {
	return unauthenticated("This device did not make the request.")
}

func accountNotFound() *server.Error {
	return &server.Error{Status: http.StatusNotFound, Code: routes.CodeAccountNotFound, Message: "This account no longer exists."}
}

// validKeyRequestID reports whether id is 32 bytes, base64url without
// padding, in its one canonical spelling, as a request's id and its session
// verifier are.
func validKeyRequestID(id string) bool {
	b, err := b64.Strict().DecodeString(id)
	return err == nil && len(b) == keyRequestIDBytes
}

// sessionVerifier is the verifier a session secret hashes to: the SHA-256 of
// its 32 bytes, base64url without padding. It is false for a secret that is
// not 32 bytes, which no verifier matches.
func sessionVerifier(secret string) (string, bool) {
	b, err := b64.Strict().DecodeString(secret)
	if err != nil || len(b) != keyRequestIDBytes {
		return "", false
	}
	sum := sha256.Sum256(b)
	return b64.EncodeToString(sum[:]), true
}

// coarseNetwork is the network an address sits in: its /24 for IPv4, an
// IPv4-mapped IPv6 address included, or its /48 for IPv6, in CIDR form. It is
// empty for anything that is not an address.
func coarseNetwork(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	addr = addr.Unmap().WithZone("")
	bits := 48
	if addr.Is4() {
		bits = 24
	}
	p, err := addr.Prefix(bits)
	if err != nil {
		return ""
	}
	return p.String()
}

// clientIP is the caller's address, as the route's gate carried it; empty
// for a call that bypassed its gate.
func clientIP(ctx context.Context) string {
	ip, _ := ctx.Value(clientIPKey{}).(string)
	return ip
}

type userAgentKey struct{}

// withUserAgent puts the request's User-Agent header in its context, valid
// UTF-8 and cut to its first userAgentMax bytes.
func withUserAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), userAgentKey{}, clipUserAgent(r.UserAgent()))))
	})
}

// userAgentFrom is the User-Agent header the route's gate carried; empty for
// a call that bypassed it.
func userAgentFrom(ctx context.Context) string {
	ua, _ := ctx.Value(userAgentKey{}).(string)
	return ua
}

// clipUserAgent is ua as valid UTF-8, cut to at most userAgentMax bytes on a
// character's boundary.
func clipUserAgent(ua string) string {
	ua = strings.ToValidUTF8(ua, "")
	if len(ua) <= userAgentMax {
		return ua
	}
	ua = ua[:userAgentMax]
	for !utf8.ValidString(ua) {
		ua = ua[:len(ua)-1]
	}
	return ua
}
