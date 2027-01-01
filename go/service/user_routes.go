package service

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/metacensus/library-api/go/auth"
	"github.com/metacensus/library-api/go/kit"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// ListUsers answers every user with `email` empty: a caller reads their own
// email only through GetSelf.

func (h *Handlers) ListUsers(ctx context.Context, _ *v1.UserListRequest) (*v1.UserList, error) {
	users, err := h.store.ListUsers(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	items := make([]*v1.UserSigned, len(users))
	for i, u := range users {
		items[i] = withoutEmail(u)
	}
	return &v1.UserList{Items: items}, nil
}

// GetUser answers one user with `email` empty, the caller included.
func (h *Handlers) GetUser(ctx context.Context, req *v1.UserGetRequest) (*v1.UserSigned, error) {
	user, err := h.store.GetUser(ctx, req.GetUserId())
	if err != nil {
		return nil, mapErr(err)
	}
	return withoutEmail(user), nil
}

// GetUserPreview names an account to a device with no session: its name and
// its email, masked. It counts against the caller's address.
func (h *Handlers) GetUserPreview(ctx context.Context, req *v1.UserPreviewGetRequest) (*v1.UserPreview, error) {
	if err := takeIP(ctx, h.userPreviewIP); err != nil {
		return nil, err
	}
	user, err := h.liveAccount(ctx, req.GetUserId())
	if err != nil {
		return nil, err
	}
	return &v1.UserPreview{UserId: user.GetId(), Name: user.GetContent().GetName(), Email: maskEmail(user.GetContent().GetEmail())}, nil
}

// maskEmail is email's first character, an ellipsis, and its domain, or the
// ellipsis alone for an email with no local part or no domain. The ellipsis
// stands for the rest of the local part whatever its length, so the mask
// hides how long it is.
func maskEmail(email string) string {
	local, domain, ok := strings.Cut(email, "@")
	first, _ := utf8.DecodeRuneInString(local)
	if !ok || local == "" || domain == "" || first == utf8.RuneError {
		return "…"
	}
	return string(first) + "…@" + domain
}

// GetSelf returns the session caller's own user record; it is GetUser bound to
// the caller rather than a path id.
func (h *Handlers) GetSelf(ctx context.Context, _ *v1.SelfGetRequest) (*v1.UserSigned, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	user, err := h.store.GetUser(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return user, nil
}

// CreateKey enrols a further key on the caller's account. A request without
// `possession` is refused before the store is called: nothing proves the key
// is held. The rest, both signatures included, is the store's to check.
func (h *Handlers) CreateKey(ctx context.Context, req *v1.KeyCreateRequest) (*v1.KeySigned, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if req.GetPossession() == nil {
		return nil, badRequest(routes.CodeSignatureInvalid, "enrolling a key must carry the new key's possession signature")
	}
	record := &v1.KeySigned{
		Id:             store.NewID(store.KeyID),
		Recorded:       timestamppb.New(h.now()),
		Content:        req.GetContent(),
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	if err := h.store.EnrollKey(ctx, id, record, req.GetPossession()); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// ListKeys answers the keys the caller's account enrolled through CreateKey,
// oldest first.
func (h *Handlers) ListKeys(ctx context.Context, _ *v1.KeyListRequest) (*v1.KeyList, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	keys, err := h.store.ListKeys(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.KeyList{Items: keys}, nil
}

// ListCredentials answers the passkey credential of every key the caller's
// account holds and has not revoked, the sign-up key's first, with the account's user handle.
func (h *Handlers) ListCredentials(ctx context.Context, _ *v1.CredentialListRequest) (*v1.CredentialList, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	list, err := h.store.ListCredentials(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return list, nil
}

// ListUserKeys answers the keys a user's account enrolled through CreateKey,
// oldest first. The user's sign-up key is not among them.
func (h *Handlers) ListUserKeys(ctx context.Context, req *v1.UserKeyListRequest) (*v1.KeyList, error) {
	if _, err := h.store.GetUser(ctx, req.GetUserId()); err != nil {
		return nil, mapErr(err)
	}
	keys, err := h.store.ListKeys(ctx, req.GetUserId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.KeyList{Items: keys}, nil
}

// CreateKeyRevocation ends keys of the caller's account. Before it ends any
// session, it refuses what it can tell from the store's reads: a revocation
// that sets `suspect_since`, one whose content the store would refuse, and one
// that would leave the account no live key. It then ends every
// session of the account, this request's included, so a session a revoked key
// opened ends with it, and the store writes the revocation, checking it again.
// Once the write is stored, it ends every session of the account a second
// time, ending a login whose second Authenticate read before the write; if
// that second ending fails, it logs the failure and still answers the stored
// revocation, which is in force. A login whose second Authenticate reads the
// write ends its own session, so the account keeps no session a revoked key
// opened, whatever the order. It answers 501 where the sessions cannot end
// every session of an account.
func (h *Handlers) CreateKeyRevocation(ctx context.Context, req *v1.KeyRevocationCreateRequest) (*v1.KeyRevocationSigned, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	sessions, ok := h.sessions.(auth.AccountSessions)
	if !ok {
		return nil, unimplemented("the service cannot end every session of an account, so it revokes no key")
	}
	content := req.GetContent()
	if content.GetSuspectSince() != nil {
		return nil, &server.Error{Status: http.StatusUnprocessableEntity, Code: routes.CodeSuspectSinceSet, Message: "no service takes suspect_since"}
	}
	named := content.GetKeyIds()
	if len(named) == 0 || content.GetUserId() != id {
		return nil, invalidContent("a revocation names at least one key of the caller's own account")
	}
	live, revoked, err := h.accountKeys(ctx, id)
	if err != nil {
		return nil, err
	}
	for i, keyID := range named {
		switch {
		case slices.Contains(named[:i], keyID):
			return nil, invalidContent("a revocation names each key once")
		case revoked[keyID]:
			return nil, &server.Error{Status: http.StatusConflict, Code: routes.CodeAlreadyExists, Message: "a named key is already revoked"}
		case !live[keyID]:
			return nil, invalidContent("a named key is not the caller's")
		}
		delete(live, keyID)
	}
	if len(live) == 0 {
		return nil, &server.Error{Status: http.StatusConflict, Code: routes.CodeTooFewKeys, Message: "an account keeps a live key"}
	}
	record := &v1.KeyRevocationSigned{
		Id:             store.NewID(store.KeyRevocationID),
		Recorded:       timestamppb.New(h.now()),
		Content:        content,
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	if err := sessions.RevokeCaller(ctx, id); err != nil {
		return nil, authStoreErr(err, internal(err))
	}
	if err := h.store.CreateKeyRevocation(ctx, id, record); err != nil {
		return nil, mapErr(err)
	}
	if err := sessions.RevokeCaller(ctx, id); err != nil {
		kit.Logger(ctx).ErrorContext(ctx, "sessions not ended after a stored key revocation", "user", id, "revocation", record.GetId(), "err", err)
	}
	return record, nil
}

// accountKeys is userID's live key ids and revoked key ids, as the store
// reads them: the sign-up key and each enrolled key, less every key a
// revocation names. A key or revocation whose content is removed names no key
// here; no route removes either, and the store holds the floor whatever this
// counts.
func (h *Handlers) accountKeys(ctx context.Context, userID string) (live, revoked map[string]bool, err error) {
	user, err := h.store.GetUser(ctx, userID)
	if err != nil {
		return nil, nil, mapErr(err)
	}
	return h.keysOf(ctx, user)
}

// keysOf is accountKeys over the user record already read.
func (h *Handlers) keysOf(ctx context.Context, user *v1.UserSigned) (live, revoked map[string]bool, err error) {
	keys, err := h.store.ListKeys(ctx, user.GetId())
	if err != nil {
		return nil, nil, mapErr(err)
	}
	revoked, err = h.revokedKeys(ctx, user.GetId())
	if err != nil {
		return nil, nil, err
	}
	live = map[string]bool{user.GetUserSignature().GetKeyId(): true}
	for _, k := range keys {
		if k.GetContent() == nil {
			continue
		}
		keyID, err := keyIDOf(k.GetContent().GetPublicKey())
		if err != nil {
			return nil, nil, internal(err)
		}
		live[keyID] = true
	}
	for keyID := range revoked {
		delete(live, keyID)
	}
	return live, revoked, nil
}

// revokedKeys is the set of key ids userID's revocations name.
func (h *Handlers) revokedKeys(ctx context.Context, userID string) (map[string]bool, error) {
	revocations, err := h.store.ListKeyRevocations(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	revoked := map[string]bool{}
	for _, r := range revocations {
		for _, keyID := range r.GetContent().GetKeyIds() {
			revoked[keyID] = true
		}
	}
	return revoked, nil
}

// keyIDOf is the key id of publicKey, as a Key's content carries it.
func keyIDOf(publicKey string) (string, error) {
	pub, err := signing.DecodePublicKey(publicKey)
	if err != nil {
		return "", err
	}
	return signing.KeyID(pub)
}

// ListKeyRevocations answers the caller's account's revocations, oldest
// first.
func (h *Handlers) ListKeyRevocations(ctx context.Context, _ *v1.KeyRevocationListRequest) (*v1.KeyRevocationList, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	revocations, err := h.store.ListKeyRevocations(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.KeyRevocationList{Items: revocations}, nil
}

// ListUserKeyRevocations answers a user's revocations, oldest first.
func (h *Handlers) ListUserKeyRevocations(ctx context.Context, req *v1.UserKeyRevocationListRequest) (*v1.KeyRevocationList, error) {
	if _, err := h.store.GetUser(ctx, req.GetUserId()); err != nil {
		return nil, mapErr(err)
	}
	revocations, err := h.store.ListKeyRevocations(ctx, req.GetUserId())
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.KeyRevocationList{Items: revocations}, nil
}

// withoutEmail is u with its content's email empty, leaving the stored record
// untouched. The signatures cover the email, so the record answered verifies
// only for the caller holding it whole.
func withoutEmail(u *v1.UserSigned) *v1.UserSigned {
	if u.GetContent().GetEmail() == "" {
		return u
	}
	u = proto.Clone(u).(*v1.UserSigned)
	u.Content.Email = ""
	return u
}
