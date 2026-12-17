package signing

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/asn1"
	"errors"
	"fmt"
	"math/big"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// CandidateKeys recovers the public keys a's signature verifies under: up to
// four, two for each x whose value mod n is r, the even y first, in the order
// ts/src/signing.ts's candidateKeys returns them. One of them is the
// signer's, so a login names no key: the server looks each candidate's KeyID
// up among the keys it holds. It checks nothing else of a; VerifyAssertion
// does.
//
// The curve arithmetic is elliptic's, deprecated for secret scalars. Every
// value here is public, so its timing reveals nothing.
func CandidateKeys(a *v1.Signature_Assertion) ([]*ecdsa.PublicKey, error) {
	if a == nil {
		return nil, errors.New("signing: no assertion")
	}
	authData, err := b64.DecodeString(a.GetAuthenticatorData())
	if err != nil {
		return nil, fmt.Errorf("signing: authenticatorData is not base64url: %w", err)
	}
	cdj, err := b64.DecodeString(a.GetClientDataJson())
	if err != nil {
		return nil, fmt.Errorf("signing: clientDataJSON is not base64url: %w", err)
	}
	der, err := b64.DecodeString(a.GetSignature())
	if err != nil {
		return nil, fmt.Errorf("signing: signature is not base64url: %w", err)
	}
	var sig struct{ R, S *big.Int }
	if rest, err := asn1.Unmarshal(der, &sig); err != nil || len(rest) != 0 {
		return nil, errors.New("signing: signature is not one DER ECDSA signature")
	}

	curve := elliptic.P256()
	params := curve.Params()
	n, p := params.N, params.P
	if sig.R.Sign() <= 0 || sig.R.Cmp(n) >= 0 || sig.S.Sign() <= 0 || sig.S.Cmp(n) >= 0 {
		return nil, errors.New("signing: signature's r or s is out of range")
	}

	// Q = r⁻¹(sR − eG) = u1·G + u2·R, for each point R whose x is r mod n.
	rInv := new(big.Int).ModInverse(sig.R, n)
	e := new(big.Int).SetBytes(signedDigest(authData, cdj))
	u1 := new(big.Int).Mul(e, rInv)
	u1.Neg(u1).Mod(u1, n)
	u2 := new(big.Int).Mul(sig.S, rInv)
	u2.Mod(u2, n)
	gx, gy := curve.ScalarBaseMult(u1.Bytes())

	var keys []*ecdsa.PublicKey
	for x := new(big.Int).Set(sig.R); x.Cmp(p) < 0; x = new(big.Int).Add(x, n) {
		y := yFor(params, x)
		if y == nil {
			continue
		}
		for _, ry := range []*big.Int{y, new(big.Int).Sub(p, y)} {
			px, py := curve.ScalarMult(x, ry, u2.Bytes())
			qx, qy := curve.Add(px, py, gx, gy)
			if qx.Sign() == 0 && qy.Sign() == 0 {
				continue // the point at infinity is no key
			}
			key, err := ecdsa.ParseUncompressedPublicKey(curve, uncompressed(qx, qy))
			if err != nil {
				return nil, fmt.Errorf("signing: a recovered key: %w", err)
			}
			keys = append(keys, key)
		}
	}
	return keys, nil
}

// yFor is the even y of the point on P-256 at x, or nil if no point has that
// x. P-256's p is 3 mod 4, so a square root is a power.
func yFor(params *elliptic.CurveParams, x *big.Int) *big.Int {
	p := params.P
	rhs := new(big.Int).Exp(x, big.NewInt(3), p)
	threeX := new(big.Int).Mul(x, big.NewInt(3))
	rhs.Sub(rhs, threeX).Add(rhs, params.B).Mod(rhs, p)
	exp := new(big.Int).Add(p, big.NewInt(1))
	exp.Rsh(exp, 2)
	y := new(big.Int).Exp(rhs, exp, p)
	if new(big.Int).Exp(y, big.NewInt(2), p).Cmp(rhs) != 0 {
		return nil
	}
	if y.Bit(0) == 1 {
		y.Sub(p, y)
	}
	return y
}

// uncompressed is SEC 1's 0x04 ‖ x ‖ y, each 32 bytes.
func uncompressed(x, y *big.Int) []byte {
	out := make([]byte, 65)
	out[0] = 4
	x.FillBytes(out[1:33])
	y.FillBytes(out[33:])
	return out
}
