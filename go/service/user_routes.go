package service

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/proto"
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
