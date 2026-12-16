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
	country := func(c string) func(*v1.User, *string) { return func(u *v1.User, _ *string) { u.Country = c } }
	email := func(e string) func(*v1.User, *string) { return func(u *v1.User, _ *string) { u.Email = e } }
	password := func(p string) func(*v1.User, *string) { return func(_ *v1.User, pw *string) { *pw = p } }

	tests := []struct {
		name    string
		set     func(*v1.User, *string)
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
		{name: "error - 9-rune password", set: password("123456789"), refused: true},
		{name: "error - 73-byte password", set: password(strings.Repeat("a", 73)), refused: true},
		{name: "error - 72 runes over 72 bytes", set: password(strings.Repeat("é", 72)), refused: true},
		{name: "success - XK", set: country("XK")},
		{name: "success - GB", set: country("GB")},
		{name: "success - 10-rune password", set: password("1234567890")},
		{name: "success - 10 multi-byte runes", set: password(strings.Repeat("é", 10))},
		{name: "success - 72-byte password", set: password(strings.Repeat("a", 72))},
		{name: "success - 254-byte email", set: email(strings.Repeat("a", 64) + "@" + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 57) + ".com")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, mux := newTestServer(t)
			c := newClient(t, mux)
			user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
			pw := testPassword
			tt.set(user, &pw)
			interp, sig := c.sign(user)
			req := &v1.SignUpRequest{Content: user, Password: pw, Interpretation: interp, UserSignature: sig}
			if !tt.noKey {
				req.PublicKey = c.publicKey()
			}
			rec := c.do("POST", "/signup", req)

			// A login with the same credentials succeeds only if the user was enrolled.
			login := c.do("POST", "/login", &v1.LoginRequest{Email: user.Email, Password: pw})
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
