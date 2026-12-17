package signing

import (
	"crypto/ecdsa"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// candidateVector is one assertion and the key ids of the keys recovered from
// it, in order. Go made some and ts/src/signing.ts the others; both languages
// read the file, so each recovers what the other signed.
type candidateVector struct {
	By        string `json:"by"`
	Signer    string `json:"signer"`
	Assertion struct {
		AuthenticatorData string `json:"authenticatorData"`
		ClientDataJSON    string `json:"clientDataJson"`
		Signature         string `json:"signature"`
	} `json:"assertion"`
	Candidates []string `json:"candidates"`
}

func TestCandidateKeys(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "candidate-keys.json"))
	if err != nil {
		t.Fatal(err)
	}
	var vectors []candidateVector
	if err := json.Unmarshal(b, &vectors); err != nil {
		t.Fatal(err)
	}
	fresh := signUser(t, key(t), &v1.Topic{Name: "n"}, Interpretation(&v1.Topic{Name: "n"}), origin).GetAssertion()
	withSignature := func(sig string) *v1.Signature_Assertion {
		return &v1.Signature_Assertion{AuthenticatorData: fresh.GetAuthenticatorData(), ClientDataJson: fresh.GetClientDataJson(), Signature: sig}
	}

	type candidateCase struct {
		name      string
		assertion *v1.Signature_Assertion
		want      []string // nil for an error
	}
	tests := []candidateCase{
		{name: "error - no assertion"},
		{name: "error - signature not base64url", assertion: withSignature("!")},
		{name: "error - signature not DER", assertion: withSignature(b64.EncodeToString([]byte("not der")))},
		{name: "error - r is zero", assertion: withSignature(b64.EncodeToString([]byte{0x30, 0x06, 0x02, 0x01, 0x00, 0x02, 0x01, 0x01}))},
	}
	for i, v := range vectors {
		if !slices.Contains(v.Candidates, v.Signer) {
			t.Fatalf("vector %d names candidates without its signer", i)
		}
		tests = append(tests, candidateCase{name: "success - signed by " + v.By, assertion: &v1.Signature_Assertion{
			AuthenticatorData: v.Assertion.AuthenticatorData, ClientDataJson: v.Assertion.ClientDataJSON, Signature: v.Assertion.Signature,
		}, want: v.Candidates})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keys, err := CandidateKeys(tt.assertion)
			if tt.want == nil {
				if err == nil {
					t.Fatalf("CandidateKeys = %d keys, want an error", len(keys))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, len(keys))
			for i, k := range keys {
				if got[i], err = KeyID(k); err != nil {
					t.Fatal(err)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("candidates %v, want %v", got, tt.want)
			}
		})
	}
}

// Every candidate verifies, and one is the signer's.
func TestCandidateKeys_HoldTheSigner(t *testing.T) {
	priv := key(t)
	content := &v1.Topic{Name: "n"}
	a := signUser(t, priv, content, Interpretation(content), origin).GetAssertion()
	keys, err := CandidateKeys(a)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) < 2 || len(keys) > 4 {
		t.Errorf("%d candidates, want two to four", len(keys))
	}
	authData, _ := b64.DecodeString(a.GetAuthenticatorData())
	cdj, _ := b64.DecodeString(a.GetClientDataJson())
	sig, _ := b64.DecodeString(a.GetSignature())
	signer := false
	for _, k := range keys {
		if !ecdsa.VerifyASN1(k, signedDigest(authData, cdj), sig) {
			t.Errorf("candidate %v does not verify the signature", k)
		}
		signer = signer || k.Equal(&priv.PublicKey)
	}
	if !signer {
		t.Error("the signer's key is not among the candidates")
	}
}
