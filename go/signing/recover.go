package signing

import (
	"crypto/ecdsa"
	"crypto/elliptic"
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
	r, s, err := parseSignature(der)
	if err != nil {
		return nil, err
	}

	curve := elliptic.P256()
	params := curve.Params()
	n, p := params.N, params.P
	if r.Sign() == 0 || r.Cmp(n) >= 0 || s.Sign() == 0 || s.Cmp(n) >= 0 {
		return nil, errors.New("signing: signature's r or s is out of range")
	}

	// Q = r⁻¹(sR − eG) = u1·G + u2·R, for each point R whose x is r mod n.
	rInv := new(big.Int).ModInverse(r, n)
	e := new(big.Int).SetBytes(signedDigest(authData, cdj))
	u1 := new(big.Int).Mul(e, rInv)
	u1.Neg(u1).Mod(u1, n)
	u2 := new(big.Int).Mul(s, rInv)
	u2.Mod(u2, n)
	gx, gy := curve.ScalarBaseMult(u1.Bytes())

	var keys []*ecdsa.PublicKey
	for x := new(big.Int).Set(r); x.Cmp(p) < 0; x = new(big.Int).Add(x, n) {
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

// parseSignature reads an ECDSA signature as DER holds it, refusing every
// other spelling of it: SEQUENCE { INTEGER r, INTEGER s } with short-form
// lengths, each integer non-negative and minimally encoded, and nothing
// after either. ts/src/signing.ts's parseSignature holds the same rules.
func parseSignature(der []byte) (r, s *big.Int, err error) {
	malformed := errors.New("signing: signature is not one DER ECDSA signature")
	if len(der) < 2 || der[0] != 0x30 || der[1] >= 0x80 || int(der[1]) != len(der)-2 {
		return nil, nil, malformed
	}
	rest := der[2:]
	var ints [2]*big.Int
	for i := range ints {
		if len(rest) < 2 || rest[0] != 0x02 || rest[1] == 0 || rest[1] >= 0x80 || int(rest[1]) > len(rest)-2 {
			return nil, nil, malformed
		}
		v := rest[2 : 2+rest[1]]
		if v[0]&0x80 != 0 || (len(v) > 1 && v[0] == 0 && v[1]&0x80 == 0) {
			return nil, nil, malformed
		}
		ints[i] = new(big.Int).SetBytes(v)
		rest = rest[2+rest[1]:]
	}
	if len(rest) != 0 {
		return nil, nil, malformed
	}
	return ints[0], ints[1], nil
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
