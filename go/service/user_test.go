package service

import (
	"net/http"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
)

// signUpAs signs c up as name, with email.
func signUpAs(t *testing.T, c *client, name, email string) {
	t.Helper()
	user := &v1.User{Name: name, Email: email, Country: "GB"}
	interp, sig := c.sign(user)
	var session v1.Session
	decode(t, c.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: interp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: sig,
	}), &session)
	c.token = session.GetToken()
}

func TestEmailIsReadOnlyThroughSelf(t *testing.T) {
	_, mux := newTestServer(t)
	ada, bob := newClient(t, mux), newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")
	signUpAs(t, bob, "Bob", "bob@example.com")

	var self v1.UserSigned
	decode(t, ada.do("GET", "/self", nil), &self)
	if got := self.GetContent().GetEmail(); got != "ada@example.com" {
		t.Errorf("/self email = %q, want the caller's own", got)
	}

	var list v1.UserList
	decode(t, ada.do("GET", "/user", nil), &list)
	if len(list.GetItems()) != 2 {
		t.Fatalf("/user listed %d users, want 2", len(list.GetItems()))
	}
	for _, u := range list.GetItems() {
		if u.GetContent().GetName() == "" || u.GetContent().GetEmail() != "" {
			t.Errorf("/user item %s content = %v, want its name and no email", u.GetId(), u.GetContent())
		}
	}

	for _, u := range list.GetItems() {
		var got v1.UserSigned
		decode(t, ada.do("GET", "/user/"+u.GetId(), nil), &got)
		if got.GetContent().GetEmail() != "" {
			t.Errorf("/user/%s email = %q, want empty", u.GetId(), got.GetContent().GetEmail())
		}
	}
}

func TestUserRoutes_GetUserPreview(t *testing.T) {
	for _, tt := range []struct {
		name   string
		userID func(r *requestRig) string
		status int
		code   string
	}{
		{name: "success - with no session", userID: func(r *requestRig) string { return r.adaID }, status: http.StatusOK},
		{name: "error - no account has the id", userID: func(*requestRig) string { return store.NewID(store.UserID) }, status: http.StatusNotFound, code: "account_not_found"},
		{name: "error - the id is not a user id", userID: func(*requestRig) string { return "ada" }, status: http.StatusNotFound, code: "account_not_found"},
		{name: "error - a removed account", userID: func(r *requestRig) string { r.removeAda(); return r.adaID }, status: http.StatusNotFound, code: "account_not_found"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rig := newRequestRig(t, RateLimits{})
			rec := rig.dev.do("GET", "/user/"+tt.userID(rig)+"/preview", nil)
			wantStatus(t, rec, tt.status, tt.code)
			if tt.code != "" {
				return
			}
			var preview v1.UserPreview
			decode(t, rec, &preview)
			if preview.GetUserId() != rig.adaID || preview.GetName() != "Ada" || preview.GetEmail() != "a…@example.com" {
				t.Errorf("answered %v, want Ada's name and her email masked", &preview)
			}
		})
	}
}

// GetUserPreview counts against the caller's address.
func TestUserRoutes_GetUserPreviewRateLimit(t *testing.T) {
	rig := newRequestRig(t, RateLimits{UserPreviewPerIP: Rate{2, time.Minute}})
	for range 2 {
		wantStatus(t, rig.dev.do("GET", "/user/"+rig.adaID+"/preview", nil), http.StatusOK, "")
	}
	wantStatus(t, rig.dev.do("GET", "/user/"+rig.adaID+"/preview", nil), http.StatusTooManyRequests, "rate_limited")
}

func TestMaskEmail(t *testing.T) {
	for _, tt := range []struct{ email, want string }{
		{"ada@example.org", "a…@example.org"},
		{"émile@example.org", "é…@example.org"},
		{"a@example.org", "a…@example.org"},
		{"@example.org", "…"},
		{"ada@", "…"},
		{"ada", "…"},
		{"", "…"},
		{"\xff@example.org", "…"},
	} {
		t.Run(tt.email, func(t *testing.T) {
			if got := maskEmail(tt.email); got != tt.want {
				t.Errorf("maskEmail(%q) = %q, want %q", tt.email, got, tt.want)
			}
		})
	}
}
