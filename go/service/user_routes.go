package service

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server/routes"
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

// ListCredentials answers the passkey credential of every key the caller's
// account holds, the sign-up key's first, with the account's user handle.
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

// ListCredentials answers 501: no store lists an account's credentials.
func (h *Handlers) ListCredentials(context.Context, *v1.CredentialListRequest) (*v1.CredentialList, error) {
	return nil, unimplemented("no store lists an account's credentials")
}

// CreateKeyRevocation answers 501: the service cannot end every session of an
// account, so it revokes no key.
func (h *Handlers) CreateKeyRevocation(context.Context, *v1.KeyRevocationCreateRequest) (*v1.KeyRevocationSigned, error) {
	return nil, unimplemented("the service cannot end every session of an account, so it revokes no key")
}

// ListKeyRevocations answers 501, as CreateKeyRevocation does.
func (h *Handlers) ListKeyRevocations(context.Context, *v1.KeyRevocationListRequest) (*v1.KeyRevocationList, error) {
	return nil, unimplemented("the service holds no key revocations")
}

// ListUserKeyRevocations answers 501, as CreateKeyRevocation does.
func (h *Handlers) ListUserKeyRevocations(context.Context, *v1.UserKeyRevocationListRequest) (*v1.KeyRevocationList, error) {
	return nil, unimplemented("the service holds no key revocations")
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
