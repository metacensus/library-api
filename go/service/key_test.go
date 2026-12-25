package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"google.golang.org/protobuf/proto"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
)

// enrolKey is the request by which owner enrols device's key: owner vouches
// for the content and device proves it holds the key.
func enrolKey(owner, device *client, userID string) *v1.KeyCreateRequest {
	content := &v1.Key{PublicKey: device.publicKey(), CredentialId: "credential", UserId: userID}
	interp, userSig := owner.sign(content)
	_, possession := device.sign(content)
	return &v1.KeyCreateRequest{Content: content, Interpretation: interp, UserSignature: userSig, Possession: possession}
}

func TestKeyRoutes_CreateKey(t *testing.T) {
	for _, tt := range []struct {
		name   string
		draft  func(t *testing.T, ada, device, bob *client, adaID string) *v1.KeyCreateRequest
		signed bool // the caller holds a session
		status int
		code   string
	}{
		{
			name: "success - vouched by the account's key, proved by the new one",
			draft: func(_ *testing.T, ada, device, _ *client, id string) *v1.KeyCreateRequest {
				return enrolKey(ada, device, id)
			},
			signed: true,
			status: http.StatusOK,
		},
		{
			name: "error - possession absent",
			draft: func(_ *testing.T, ada, device, _ *client, id string) *v1.KeyCreateRequest {
				req := enrolKey(ada, device, id)
				req.Possession = nil
				return req
			},
			signed: true,
			status: http.StatusBadRequest,
			code:   "signature_invalid",
		},
		{
			name: "error - no session",
			draft: func(_ *testing.T, ada, device, _ *client, id string) *v1.KeyCreateRequest {
				return enrolKey(ada, device, id)
			},
			status: http.StatusUnauthorized,
			code:   "unauthenticated",
		},
		{
			name: "error - voucher is another account's key",
			draft: func(_ *testing.T, ada, device, bob *client, id string) *v1.KeyCreateRequest {
				return enrolKey(bob, device, id)
			},
			signed: true,
			status: http.StatusUnauthorized,
			code:   "unauthenticated",
		},
		{
			name: "error - user_id is another account",
			draft: func(t *testing.T, ada, device, bob *client, _ string) *v1.KeyCreateRequest {
				return enrolKey(ada, device, userIDOf(t, bob))
			},
			signed: true,
			status: http.StatusUnprocessableEntity,
			code:   "invalid_content",
		},
		{
			name:   "error - key already bound to an account",
			draft:  func(_ *testing.T, ada, _, bob *client, id string) *v1.KeyCreateRequest { return enrolKey(ada, bob, id) },
			signed: true,
			status: http.StatusConflict,
			code:   "already_exists",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, mux := newTestServer(t)
			ada, bob, device := newClient(t, mux), newClient(t, mux), newClient(t, mux)
			signUpAs(t, ada, "Ada", "ada@example.com")
			signUpAs(t, bob, "Bob", "bob@example.com")
			req := tt.draft(t, ada, device, bob, userIDOf(t, ada))
			if !tt.signed {
				ada.token = ""
			}
			rec := ada.do("POST", "/self/key", req)
			if rec.Code != tt.status {
				t.Fatalf("status %d, want %d; body %s", rec.Code, tt.status, rec.Body.String())
			}
			if tt.code != "" {
				if got := errorCode(t, rec); got != tt.code {
					t.Errorf("code %q, want %q", got, tt.code)
				}
				return
			}
			var signed v1.KeySigned
			decode(t, rec, &signed)
			if _, err := store.ParseID(store.KeyID, signed.GetId()); err != nil {
				t.Errorf("answered id %q, want a key id: %v", signed.GetId(), err)
			}
			if signed.GetRecorded() == nil || signed.GetContent().GetPublicKey() != device.publicKey() {
				t.Errorf("answered %v, want the minted record of the enrolled key", &signed)
			}
		})
	}
}

func TestKeyRoutes_ListKeys(t *testing.T) {
	_, mux := newTestServer(t)
	ada, bob, first, second := newClient(t, mux), newClient(t, mux), newClient(t, mux), newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")
	signUpAs(t, bob, "Bob", "bob@example.com")

	var none v1.KeyList
	decode(t, ada.do("GET", "/self/key", nil), &none)
	if len(none.GetItems()) != 0 {
		t.Fatalf("a new account lists %d keys, want none", len(none.GetItems()))
	}

	var a, b v1.KeySigned
	decode(t, ada.do("POST", "/self/key", enrolKey(ada, first, userIDOf(t, ada))), &a)
	// The enrolled key vouches for the next, and then signs as Ada.
	decode(t, ada.do("POST", "/self/key", enrolKey(first, second, userIDOf(t, ada))), &b)

	var list v1.KeyList
	decode(t, ada.do("GET", "/self/key", nil), &list)
	if got := list.GetItems(); len(got) != 2 || got[0].GetId() != a.GetId() || got[1].GetId() != b.GetId() {
		t.Errorf("listed %v, want the two enrolled keys, oldest first", got)
	}

	var others v1.KeyList
	decode(t, bob.do("GET", "/self/key", nil), &others)
	if len(others.GetItems()) != 0 {
		t.Errorf("Bob lists %d keys, want none of Ada's", len(others.GetItems()))
	}

	ada.token = ""
	if rec := ada.do("GET", "/self/key", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no session = %d, want 401", rec.Code)
	}
}

func TestKeyRoutes_ListUserKeys(t *testing.T) {
	_, mux := newTestServer(t)
	ada, bob, first, second := newClient(t, mux), newClient(t, mux), newClient(t, mux), newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")
	signUpAs(t, bob, "Bob", "bob@example.com")
	adaID := userIDOf(t, ada)

	var none v1.KeyList
	decode(t, bob.do("GET", "/user/"+adaID+"/key", nil), &none)
	if len(none.GetItems()) != 0 {
		t.Fatalf("a new account lists %d keys, want none: the sign-up key is not among them", len(none.GetItems()))
	}

	var a, b v1.KeySigned
	decode(t, ada.do("POST", "/self/key", enrolKey(ada, first, adaID)), &a)
	decode(t, ada.do("POST", "/self/key", enrolKey(first, second, adaID)), &b)

	// Another member reads Ada's keys: the same items Ada's own list answers.
	var list, own v1.KeyList
	decode(t, bob.do("GET", "/user/"+adaID+"/key", nil), &list)
	decode(t, ada.do("GET", "/self/key", nil), &own)
	got := list.GetItems()
	if len(got) != 2 || got[0].GetId() != a.GetId() || got[1].GetId() != b.GetId() {
		t.Fatalf("listed %v, want the two enrolled keys, oldest first", got)
	}
	if got[0].GetContent().GetPublicKey() != first.publicKey() || got[0].GetContent().GetCredentialId() != "credential" {
		t.Errorf("first item content %v, want the enrolled key whole", got[0].GetContent())
	}
	for _, item := range got {
		if item.GetContent().GetPublicKey() == ada.publicKey() {
			t.Errorf("the sign-up key %q is among the items", item.GetId())
		}
	}
	if len(own.GetItems()) != len(got) {
		t.Fatalf("/self/key lists %d, /user/{id}/key %d, want the same", len(own.GetItems()), len(got))
	}
	for i := range got {
		if !proto.Equal(got[i], own.GetItems()[i]) {
			t.Errorf("item %d is %v, want Ada's own %v whole", i, got[i], own.GetItems()[i])
		}
	}

	var bobs v1.KeyList
	decode(t, ada.do("GET", "/user/"+userIDOf(t, bob)+"/key", nil), &bobs)
	if len(bobs.GetItems()) != 0 {
		t.Errorf("Bob lists %d keys, want none of Ada's", len(bobs.GetItems()))
	}

	rec := bob.do("GET", "/user/user:00000000-0000-7000-8000-000000000000/key", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown user = %d, want 404; body %s", rec.Code, rec.Body.String())
	} else if code := errorCode(t, rec); code != "not_found" {
		t.Errorf("unknown user code %q, want not_found", code)
	}

	bob.token = ""
	if rec := bob.do("GET", "/user/"+adaID+"/key", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no session = %d, want 401", rec.Code)
	}
}

func userIDOf(t *testing.T, c *client) string {
	t.Helper()
	var self v1.UserSigned
	decode(t, c.do("GET", "/self", nil), &self)
	return self.GetId()
}

// The caller's own credentials: the sign-up passkey's first, then each enrolled
// key's, under the account's handle.
func TestKeyRoutes_ListCredentials(t *testing.T) {
	_, mux := newTestServer(t)
	ada, bob, first := newClient(t, mux), newClient(t, mux), newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")
	signUpAs(t, bob, "Bob", "bob@example.com")
	decode(t, ada.do("POST", "/self/key", enrolKey(ada, first, userIDOf(t, ada))), new(v1.KeySigned))

	var list v1.CredentialList
	decode(t, ada.do("GET", "/self/credential", nil), &list)
	want := &v1.CredentialList{
		Items: []*v1.Credential{
			{CredentialId: ada.credentialID, KeyId: ada.keyID()},
			{CredentialId: "credential", KeyId: first.keyID()},
		},
		UserHandle: ada.userHandle,
	}
	if !proto.Equal(&list, want) {
		t.Errorf("GET /self/credential = %v, want %v", &list, want)
	}

	var bobs v1.CredentialList
	decode(t, bob.do("GET", "/self/credential", nil), &bobs)
	if len(bobs.GetItems()) != 1 || bobs.GetItems()[0].GetCredentialId() != bob.credentialID || bobs.GetUserHandle() != bob.userHandle {
		t.Errorf("Bob lists %v, want his sign-up credential alone under his handle", &bobs)
	}

	ada.token = ""
	if rec := ada.do("GET", "/self/credential", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("no session = %d, want 401", rec.Code)
	}
}

// The service ends no account's every session, so the key-revocation routes
// answer 501 to a signed-in caller.
func TestKeyRevocationRoutes(t *testing.T) {
	_, mux := newTestServer(t)
	ada := newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")

	revocation := &v1.KeyRevocation{UserId: userIDOf(t, ada)}
	interp, sig := ada.sign(revocation)
	for _, rec := range []*httptest.ResponseRecorder{
		ada.do("POST", "/self/key-revocation", &v1.KeyRevocationCreateRequest{Content: revocation, Interpretation: interp, UserSignature: sig}),
		ada.do("GET", "/self/key-revocation", nil),
		ada.do("GET", "/user/"+userIDOf(t, ada)+"/key-revocation", nil),
	} {
		if rec.Code != http.StatusNotImplemented || errorCode(t, rec) != "unimplemented" {
			t.Errorf("%d %s, want 501 unimplemented", rec.Code, rec.Body.String())
		}
	}
}
