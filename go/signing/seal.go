package signing

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Leaf is a record's digest as a seal entry or a protocol registration carries
// it: SHA-256 of its canonical JSON (Canonical), "sha256:" and 64 lowercase
// hex characters. A
// record's `seal` is unset first, so a Run's digest is the same before and
// after the seal it holds is set.
func Leaf(record proto.Message) (string, error) {
	m := proto.Clone(record)
	r := m.ProtoReflect()
	if f := r.Descriptor().Fields().ByName("seal"); f != nil {
		r.Clear(f)
	}
	b, err := Canonical(m)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:]), nil
}

// Seal signs set as the institution: it names priv's key, stamps at, and signs
// the participant challenge over set under TypeSeal, bound to rpID as
// AuthenticatorData does. The returned seal verifies under SealPolicy with
// priv's public key.
func Seal(priv *ecdsa.PrivateKey, rpID string, set *v1.SealSet, at time.Time) (*v1.Seal, error) {
	keyID, err := KeyID(&priv.PublicKey)
	if err != nil {
		return nil, err
	}
	interp := Interpretation(set)
	t := timestamppb.New(at)
	challenge, err := UserChallenge(set, interp, keyID, t)
	if err != nil {
		return nil, err
	}
	assertion, err := Assert(priv, challenge, AuthenticatorData(rpID, FlagUP), ClientData{Type: TypeSeal})
	if err != nil {
		return nil, fmt.Errorf("signing: seal: %w", err)
	}
	return &v1.Seal{
		Content:                set,
		Interpretation:         interp,
		InstitutionalSignature: &v1.Signature{KeyId: keyID, Time: t, Assertion: assertion},
	}, nil
}
