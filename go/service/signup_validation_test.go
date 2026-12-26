package service

import (
	"net/http"
	"strings"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

func TestCountryCodes_Count(t *testing.T) {
	// 249 assigned ISO 3166-1 alpha-2 codes, plus XK.
	if got := len(countryCodes); got != 250 {
		t.Errorf("len(countryCodes) = %d, want 250", got)
	}
	for _, code := range []string{"BQ", "CW", "SX", "SS", "AX", "BL", "MF", "XK"} {
		if _, ok := countryCodes[code]; !ok {
			t.Errorf("countryCodes lacks %q", code)
		}
	}
	for _, code := range []string{"AC", "TA", "ZZ"} {
		if _, ok := countryCodes[code]; ok {
			t.Errorf("countryCodes holds %q", code)
		}
	}
}

func TestSignUp_Content(t *testing.T) {
	country := func(c string) func(*v1.User) { return func(u *v1.User) { u.Country = c } }
	email := func(e string) func(*v1.User) { return func(u *v1.User) { u.Email = e } }

	tests := []struct {
		name    string
		set     func(*v1.User)
		noKey   bool
		refused bool
	}{
		{name: "error - unassigned country", set: country("ZZ"), refused: true},
		{name: "error - reserved country", set: country("AC"), refused: true},
		{name: "error - reserved country TA", set: country("TA"), refused: true},
		{name: "error - lower-case country", set: country("us"), refused: true},
		{name: "error - alpha-3 country", set: country("USA"), refused: true},
		{name: "error - empty country", set: country(""), refused: true},
		{name: "error - not an address", set: email("not-an-email"), refused: true},
		{name: "error - display name", set: email("Ada <ada@example.com>"), refused: true},
		{name: "error - leading space", set: email(" ada@example.com"), refused: true},
		{name: "error - 255-byte email", set: email(strings.Repeat("a", 64) + "@" + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 58) + ".com"), refused: true},
		{name: "error - bracketed address", set: email("<ada@example.com>"), refused: true},
		{name: "error - trailing space", set: email("ada@example.com "), refused: true},
		{name: "error - bad country, no public key", set: country("ZZ"), noKey: true, refused: true},
		{name: "success - XK", set: country("XK")},
		{name: "success - GB", set: country("GB")},
		{name: "success - 254-byte email", set: email(strings.Repeat("a", 64) + "@" + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 57) + ".com")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, mux := newTestServer(t)
			c := newClient(t, mux)
			user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
			tt.set(user)
			interp, sig := c.sign(user)
			req := &v1.SignUpRequest{Content: user, Interpretation: interp, CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: sig}
			if !tt.noKey {
				req.PublicKey = c.publicKey()
			}
			rec := c.do("POST", "/signup", req)

			// A login with the same key succeeds only if the user was enrolled.
			login := c.login()
			if !tt.refused {
				if rec.Code != http.StatusOK || login.Code != http.StatusOK {
					t.Fatalf("sign-up = %d, login = %d, want 200 and 200; body %s", rec.Code, login.Code, rec.Body.String())
				}
				return
			}
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "invalid_content") {
				t.Fatalf("sign-up = %d %s, want 422 invalid_content", rec.Code, rec.Body.String())
			}
			if login.Code != http.StatusUnauthorized {
				t.Errorf("login after a refused sign-up = %d, want 401: the user was enrolled", login.Code)
			}
		})
	}
}

func TestSignUp_Credential(t *testing.T) {
	tests := []struct {
		name    string
		set     func(*v1.SignUpRequest)
		refused bool
	}{
		{name: "error - credential_id absent", set: func(r *v1.SignUpRequest) { r.CredentialId = "" }, refused: true},
		{name: "error - credential_id not base64url", set: func(r *v1.SignUpRequest) { r.CredentialId = "a+b/" }, refused: true},
		{name: "error - user_handle absent", set: func(r *v1.SignUpRequest) { r.UserHandle = "" }, refused: true},
		{name: "error - user_handle not base64url", set: func(r *v1.SignUpRequest) { r.UserHandle = "a+b/" }, refused: true},
		{name: "error - user_handle of 65 bytes", set: func(r *v1.SignUpRequest) { r.UserHandle = b64.EncodeToString(make([]byte, 65)) }, refused: true},
		{name: "success - user_handle of 1 byte", set: func(r *v1.SignUpRequest) { r.UserHandle = b64.EncodeToString([]byte{0}) }},
		{name: "success - user_handle of 64 bytes", set: func(r *v1.SignUpRequest) { r.UserHandle = b64.EncodeToString(make([]byte, 64)) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, mux := newTestServer(t)
			c := newClient(t, mux)
			user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
			interp, sig := c.sign(user)
			req := &v1.SignUpRequest{Content: user, Interpretation: interp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: sig}
			tt.set(req)
			rec := c.do("POST", "/signup", req)

			login := c.login()
			if !tt.refused {
				if rec.Code != http.StatusOK || login.Code != http.StatusOK {
					t.Fatalf("sign-up = %d, login = %d, want 200 and 200; body %s", rec.Code, login.Code, rec.Body.String())
				}
				return
			}
			if rec.Code != http.StatusBadRequest || errorCode(t, rec) != "field_invalid" {
				t.Fatalf("sign-up = %d %s, want 400 field_invalid", rec.Code, rec.Body.String())
			}
			if login.Code != http.StatusUnauthorized {
				t.Errorf("login after a refused sign-up = %d, want 401: the user was enrolled", login.Code)
			}
		})
	}
}
