package service

import (
	"context"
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
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	// keyRequestTTL is how long a request lives, from its recorded.
	keyRequestTTL = 10 * time.Minute

	// keyRequestIDBytes is how many random bytes a request's id holds.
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
// account its link names. It needs no session, so it counts against the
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
	if _, err := signing.DecodePublicKey(req.GetPublicKey()); err != nil {
		return nil, badRequest(routes.CodeFieldInvalid, "public_key must be a base64url SPKI DER P-256 key")
	}
	if req.GetCredentialId() == "" {
		return nil, badRequest(routes.CodeFieldInvalid, "credential_id is required")
	}
	if err := h.liveAccount(ctx, req.GetUserId()); err != nil {
		return nil, err
	}
	now := h.now()
	ua := userAgentFrom(ctx)
	kr := &v1.KeyRequest{
		Id:           req.GetKeyRequestId(),
		Recorded:     timestamppb.New(now),
		Expires:      timestamppb.New(now.Add(keyRequestTTL)),
		UserId:       req.GetUserId(),
		PublicKey:    req.GetPublicKey(),
		CredentialId: req.GetCredentialId(),
		Possession:   req.GetPossession(),
		UserAgent:    ua,
		DeviceName:   deviceName(ua),
		Network:      coarseNetwork(clientIP(ctx)),
		State:        v1.KeyRequest_Pending,
	}
	if err := ks.CreateKeyRequest(ctx, store.KeyRequestCreate{Request: kr}); err != nil {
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
// account, once. It needs no session and prompts for no passkey. Once the
// session is issued, approval is derived again; unless it still holds, the
// session is ended and the trade refused, as Login keeps a login racing a
// revocation of its key from keeping a session.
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
	kr, err := ks.GetKeyRequest(ctx, id)
	if err != nil {
		return nil, keyRequestErr(err, "")
	}
	userID := kr.GetUserId()
	if err := h.liveAccount(ctx, userID); err != nil {
		return nil, err
	}
	approved, err := h.keyApproved(ctx, userID, kr.GetPublicKey())
	if err != nil {
		return nil, err
	}
	if !approved {
		return nil, invalidContent("This key is not approved yet.")
	}
	if err := ks.SpendKeyRequest(ctx, store.KeyRequestSpend{ID: id}); err != nil {
		return nil, keyRequestErr(err, "This request was already used to log in.")
	}
	t, err := h.sessions.Issue(ctx, userID)
	if err != nil {
		return nil, authStoreErr(err, internal(err))
	}
	if again, err := h.keyApproved(ctx, userID, kr.GetPublicKey()); err != nil || !again {
		if rerr := h.sessions.Revoke(ctx, t.Refresh); rerr != nil {
			kit.Logger(ctx).ErrorContext(ctx, "a refused key request's session not ended", "user", userID, "err", rerr)
		}
		if err != nil {
			return nil, err
		}
		return nil, invalidContent("This key is not approved yet.")
	}
	return h.session(ctx, t), nil
}

// keyApproved reports whether publicKey is among userID's keys and none of
// their revocations names it: the approval a key request or a device link
// derives on every read and never stores.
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

// liveAccount refuses, as 404 account_not_found, a user id that names no
// account, or names one whose content was removed.
func (h *Handlers) liveAccount(ctx context.Context, userID string) error {
	if _, err := store.ParseID(store.UserID, userID); err != nil {
		return accountNotFound()
	}
	user, err := h.store.GetUser(ctx, userID)
	switch {
	case store.KindOf(err) == store.NotFound:
		return accountNotFound()
	case err != nil:
		return mapErr(err)
	case user.GetRemoval() != nil:
		return accountNotFound()
	}
	return nil
}

// keyRequestHolds reports whether a live device link or key request holds a
// key among keyIDs, and errs when either store cannot say.
func (h *Handlers) keyRequestHolds(ctx context.Context, keyIDs []string) (bool, error) {
	if h.deviceLinks != nil {
		if held, err := h.deviceLinks.DeviceLinkHoldsKey(ctx, keyIDs); held || err != nil {
			return held, err
		}
	}
	if h.keyRequests != nil {
		return h.keyRequests.KeyRequestHoldsKey(ctx, keyIDs)
	}
	return false, nil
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

func accountNotFound() *server.Error {
	return &server.Error{Status: http.StatusNotFound, Code: routes.CodeAccountNotFound, Message: "This account no longer exists."}
}

// validKeyRequestID reports whether id is 32 bytes, base64url without
// padding, in its one canonical spelling.
func validKeyRequestID(id string) bool {
	b, err := b64.Strict().DecodeString(id)
	return err == nil && len(b) == keyRequestIDBytes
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

// browsers and platforms are what deviceName looks for in a User-Agent, in
// order: a browser's token appears in the user agents of the browsers built on
// it (every Chromium browser names Chrome and Safari), and Android's names
// Linux, so the narrower comes first.
var (
	browsers = []struct{ token, name string }{
		{"Edg/", "Edge"},
		{"EdgiOS/", "Edge"},
		{"EdgA/", "Edge"},
		{"OPR/", "Opera"},
		{"SamsungBrowser/", "Samsung Internet"},
		{"Firefox/", "Firefox"},
		{"FxiOS/", "Firefox"},
		{"CriOS/", "Chrome"},
		{"Chrome/", "Chrome"},
		{"Safari/", "Safari"},
	}
	platforms = []struct{ token, name string }{
		{"iPhone", "iOS"},
		{"iPad", "iPadOS"},
		{"Android", "Android"},
		{"Windows", "Windows"},
		{"CrOS", "ChromeOS"},
		{"Macintosh", "macOS"},
		{"Linux", "Linux"},
	}
)

// deviceName is the browser and platform a User-Agent names, such as "Chrome
// on Windows", or empty when it names either one this does not know.
func deviceName(ua string) string {
	find := func(list []struct{ token, name string }) string {
		for _, e := range list {
			if strings.Contains(ua, e.token) {
				return e.name
			}
		}
		return ""
	}
	browser, platform := find(browsers), find(platforms)
	if browser == "" || platform == "" {
		return ""
	}
	return browser + " on " + platform
}
