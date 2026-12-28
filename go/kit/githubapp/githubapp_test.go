package githubapp_test

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/kit/githubapp"
)

// A key in either PEM form parses, and a JWT minted with it, the App named by
// its id or its client id, verifies against its public key and carries the
// App's claims.
func TestSigner_JWTVerifies(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pkcs1PEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	pkcs8PEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	tests := []struct {
		name    string
		pem     []byte
		signer  githubapp.Signer
		wantISS string
	}{
		{name: "PKCS1, app id", pem: pkcs1PEM, signer: githubapp.Signer{AppID: 4242}, wantISS: "4242"},
		{name: "PKCS8, app id", pem: pkcs8PEM, signer: githubapp.Signer{AppID: 4242}, wantISS: "4242"},
		{name: "PKCS1, client id", pem: pkcs1PEM, signer: githubapp.Signer{ClientID: "Iv23liExample"}, wantISS: "Iv23liExample"},
	}
	now := time.Unix(1_800_000_000, 0)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			parsed, err := githubapp.ParseKey(tt.pem)
			if err != nil {
				t.Fatalf("ParseKey: %v", err)
			}
			signer := tt.signer
			signer.Key = parsed
			token, err := signer.JWT(now)
			if err != nil {
				t.Fatalf("JWT: %v", err)
			}

			parts := strings.Split(token, ".")
			if len(parts) != 3 {
				t.Fatalf("token has %d parts; want 3", len(parts))
			}
			sig, err := base64.RawURLEncoding.DecodeString(parts[2])
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
				t.Fatalf("signature does not verify: %v", err)
			}

			var head struct{ Alg, Typ string }
			decode(t, parts[0], &head)
			if head.Alg != "RS256" || head.Typ != "JWT" {
				t.Errorf("header = %+v; want RS256 JWT", head)
			}
			var claims struct {
				IAT int64  `json:"iat"`
				EXP int64  `json:"exp"`
				ISS string `json:"iss"`
			}
			decode(t, parts[1], &claims)
			if claims.ISS != tt.wantISS {
				t.Errorf("iss = %q; want %q", claims.ISS, tt.wantISS)
			}
			if want := now.Add(-60 * time.Second).Unix(); claims.IAT != want {
				t.Errorf("iat = %d; want %d", claims.IAT, want)
			}
			if want := now.Add(9 * time.Minute).Unix(); claims.EXP != want {
				t.Errorf("exp = %d; want %d", claims.EXP, want)
			}
		})
	}
}

// What is not an RSA private key in PEM is refused.
func TestParseKey_Refuses(t *testing.T) {
	ec, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecPKCS8, err := x509.MarshalPKCS8PrivateKey(ec)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		data []byte
	}{
		{name: "no PEM", data: []byte("not a key")},
		{name: "other block type", data: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte{1}})},
		{name: "PKCS8 but not RSA", data: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecPKCS8})},
		{name: "PKCS1 garbage", data: pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: []byte{1, 2, 3}})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := githubapp.ParseKey(tt.data)
			if err == nil {
				t.Fatal("ParseKey succeeded; want an error")
			}
			if !strings.HasPrefix(err.Error(), "githubapp: ") {
				t.Errorf("error %q does not name the package", err)
			}
		})
	}
}

// A signer with no key, an app id that is not positive, or not exactly one of
// an app id and a client id mints nothing.
func TestSigner_JWTRefuses(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		signer githubapp.Signer
	}{
		{name: "no key", signer: githubapp.Signer{AppID: 1}},
		{name: "zero app id", signer: githubapp.Signer{AppID: 0, Key: key}},
		{name: "negative app id", signer: githubapp.Signer{AppID: -1, Key: key}},
		{name: "no client id either", signer: githubapp.Signer{ClientID: "", Key: key}},
		{name: "both", signer: githubapp.Signer{AppID: 1, ClientID: "Iv23liExample", Key: key}},
		{name: "client id, no key", signer: githubapp.Signer{ClientID: "Iv23liExample"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := tt.signer.JWT(time.Now()); err == nil {
				t.Error("JWT succeeded; want an error")
			}
		})
	}
}

func decode(t *testing.T, part string, v any) {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(part)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatal(err)
	}
}
