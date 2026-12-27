package service

import (
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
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
