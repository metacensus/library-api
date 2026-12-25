package service

import (
	"context"
	"net/http"

	"github.com/metacensus/library-api/go/auth"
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

// ListCredentials answers 501: credentials are not listable.
func (h *Handlers) ListCredentials(context.Context, *v1.CredentialListRequest) (*v1.CredentialList, error) {
	return nil, unimplemented("no store lists an account's credentials")
}

// CreateKeyRevocation ends keys of the caller's account. Before it ends any
// session, it refuses a revocation that sets `suspect_since` and one that
// would leave the account fewer than two live keys. It then ends every session
// of the account, this request's included, so a session a revoked key opened
// ends with it, and the store writes the revocation. The rest, the signature
// included, is the store's to check. It answers 501 where the sessions cannot
// end every session of an account.
func (h *Handlers) CreateKeyRevocation(ctx context.Context, req *v1.KeyRevocationCreateRequest) (*v1.KeyRevocationSigned, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	sessions, ok := h.sessions.(auth.AccountSessions)
	if !ok {
		return nil, unimplemented("the service cannot end every session of an account, so it revokes no key")
	}
	if req.GetContent().GetSuspectSince() != nil {
		return nil, &server.Error{Status: http.StatusUnprocessableEntity, Code: routes.CodeSuspectSinceSet, Message: "no service takes suspect_since"}
	}
	live, err := h.liveKeys(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, keyID := range req.GetContent().GetKeyIds() {
		delete(live, keyID)
	}
	if len(live) < 2 {
		return nil, &server.Error{Status: http.StatusConflict, Code: routes.CodeTooFewKeys, Message: "an account keeps at least two live keys"}
	}
	record := &v1.KeyRevocationSigned{
		Id:             store.NewID(store.KeyRevocationID),
		Recorded:       timestamppb.New(h.now()),
		Content:        req.GetContent(),
		Interpretation: req.GetInterpretation(),
		UserSignature:  req.GetUserSignature(),
	}
	if err := sessions.RevokeCaller(ctx, id); err != nil {
		return nil, authStoreErr(err, internal(err))
	}
	if err := h.store.CreateKeyRevocation(ctx, id, record); err != nil {
		return nil, mapErr(err)
	}
	return record, nil
}

// liveKeys is the set of userID's live key ids, as the store reads them: the
// sign-up key and each enrolled key, less every key a revocation names. A
// removed key or revocation names no key, and no route removes either.
func (h *Handlers) liveKeys(ctx context.Context, userID string) (map[string]bool, error) {
	user, err := h.store.GetUser(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	keys, err := h.store.ListKeys(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	revocations, err := h.store.ListKeyRevocations(ctx, userID)
	if err != nil {
		return nil, mapErr(err)
	}
	live := map[string]bool{user.GetUserSignature().GetKeyId(): true}
	for _, k := range keys {
		if k.GetContent() == nil {
			continue
		}
		pub, err := signing.DecodePublicKey(k.GetContent().GetPublicKey())
		if err != nil {
			return nil, internal(err)
		}
		keyID, err := signing.KeyID(pub)
		if err != nil {
			return nil, internal(err)
		}
		live[keyID] = true
	}
	for _, r := range revocations {
		for _, keyID := range r.GetContent().GetKeyIds() {
			delete(live, keyID)
		}
	}
	return live, nil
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
