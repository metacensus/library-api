package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
)

func institutionKey(t *testing.T, curve elliptic.Curve) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// Each key is served once, under its own id, the current one first.
func TestHandlers_ListInstitutionKeys(t *testing.T) {
	current, first, second := institutionKey(t, elliptic.P256()), institutionKey(t, elliptic.P256()), institutionKey(t, elliptic.P256())
	tests := []struct {
		name    string
		earlier []*ecdsa.PublicKey
		want    []*ecdsa.PublicKey
	}{
		{name: "success - no earlier key", want: []*ecdsa.PublicKey{&current.PublicKey}},
		{name: "success - the earlier keys in their order", earlier: []*ecdsa.PublicKey{&second.PublicKey, &first.PublicKey}, want: []*ecdsa.PublicKey{&current.PublicKey, &second.PublicKey, &first.PublicKey}},
		{name: "success - an earlier key equal to the current one", earlier: []*ecdsa.PublicKey{&current.PublicKey, &first.PublicKey}, want: []*ecdsa.PublicKey{&current.PublicKey, &first.PublicKey}},
		{name: "success - an earlier key listed twice", earlier: []*ecdsa.PublicKey{&first.PublicKey, &first.PublicKey}, want: []*ecdsa.PublicKey{&current.PublicKey, &first.PublicKey}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			want := &v1.InstitutionKeyList{}
			for _, pub := range tt.want {
				keyID, err := signing.KeyID(pub)
				if err != nil {
					t.Fatal(err)
				}
				publicKey, err := signing.EncodePublicKey(pub)
				if err != nil {
					t.Fatal(err)
				}
				want.Items = append(want.Items, &v1.InstitutionKey{KeyId: keyID, PublicKey: publicKey})
			}
			h := newInMemory(Config{Store: memstore.New(nil), InstitutionKey: current, EarlierInstitutionKeys: tt.earlier, InstitutionRPID: "example.test"})
			got, err := h.ListInstitutionKeys(t.Context(), &v1.InstitutionKeyListRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if !proto.Equal(got, want) {
				t.Errorf("ListInstitutionKeys = %v, want %v", got, want)
			}
		})
	}
}

// A service with earlier keys seals with the current one.
func TestRunSeal_UsesTheCurrentKey(t *testing.T) {
	current, earlier := institutionKey(t, elliptic.P256()), institutionKey(t, elliptic.P256())
	r := recordingWith(t, current, &earlier.PublicKey)
	run := r.recorded(t, true)
	var sealed v1.Run
	decode(t, r.ada.do("GET", runPath(r.topicID, run.GetId(), ""), nil), &sealed)
	seal := sealed.GetSeal()
	if err := signing.VerifyUser(&current.PublicKey, seal.GetContent(), seal.GetInterpretation(), seal.GetInstitutionalSignature(), signing.SealPolicy()); err != nil {
		t.Errorf("the seal does not verify under the current key: %v", err)
	}
}

// A misconfigured institution key is a programming error, as a missing store is.
func TestNew_InstitutionKeys(t *testing.T) {
	p256, p384 := institutionKey(t, elliptic.P256()), institutionKey(t, elliptic.P384())
	offCurve := &ecdsa.PublicKey{Curve: elliptic.P256(), X: big.NewInt(1), Y: big.NewInt(1)}
	const notP256 = "must be a P-256 key"
	tests := []struct {
		name    string
		key     *ecdsa.PrivateKey
		earlier []*ecdsa.PublicKey
		rpID    string
		want    string
	}{
		{name: "error - a key with no rpId", key: p256, want: "Config.InstitutionRPID is required"},
		{name: "error - a key on another curve", key: p384, rpID: "example.test", want: notP256},
		{name: "error - earlier keys with no current key", earlier: []*ecdsa.PublicKey{&p256.PublicKey}, rpID: "example.test", want: "Config.InstitutionKey is required"},
		{name: "error - a nil earlier key", key: p256, earlier: []*ecdsa.PublicKey{nil}, rpID: "example.test", want: notP256},
		{name: "error - an earlier key on another curve", key: p256, earlier: []*ecdsa.PublicKey{&p384.PublicKey}, rpID: "example.test", want: notP256},
		{name: "error - an earlier key off its curve", key: p256, earlier: []*ecdsa.PublicKey{offCurve}, rpID: "example.test", want: "an institution key: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if got := fmt.Sprint(recover()); !strings.Contains(got, tt.want) {
					t.Errorf("New panicked with %q, want it to contain %q", got, tt.want)
				}
			}()
			newInMemory(Config{Store: memstore.New(nil), InstitutionKey: tt.key, EarlierInstitutionKeys: tt.earlier, InstitutionRPID: tt.rpID})
		})
	}
}
