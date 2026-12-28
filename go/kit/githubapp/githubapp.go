// Package githubapp mints the JWT a GitHub App authenticates as, the token it
// trades for an installation's access token. It signs RS256 with the standard
// library alone.
package githubapp

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Backdate is how far before now a JWT's iat is set, to absorb clock drift
// between this host and GitHub's.
const Backdate = 60 * time.Second

// Lifetime is how long after now a JWT expires; GitHub refuses more than ten
// minutes.
const Lifetime = 9 * time.Minute

// Signer mints JWTs for the App AppID, signed with its private key.
type Signer struct {
	AppID int64
	Key   *rsa.PrivateKey
}

// header is the JOSE header every JWT carries: base64url of
// {"alg":"RS256","typ":"JWT"}.
var header = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))

// JWT returns a token issued by the App, valid from Backdate before now until
// Lifetime after it.
func (s Signer) JWT(now time.Time) (string, error) {
	if s.AppID <= 0 {
		return "", fmt.Errorf("githubapp: app id %d is not positive", s.AppID)
	}
	if s.Key == nil {
		return "", errors.New("githubapp: no key")
	}
	claims, err := json.Marshal(struct {
		IAT int64  `json:"iat"`
		EXP int64  `json:"exp"`
		ISS string `json:"iss"`
	}{
		IAT: now.Add(-Backdate).Unix(),
		EXP: now.Add(Lifetime).Unix(),
		ISS: strconv.FormatInt(s.AppID, 10),
	})
	if err != nil {
		return "", err
	}
	signed := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.Key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("githubapp: sign: %w", err)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// ParseKey reads an App's private key from PEM, in PKCS1 ("RSA PRIVATE KEY",
// as GitHub issues it) or PKCS8 ("PRIVATE KEY") form.
func ParseKey(data []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("githubapp: no PEM block")
	}
	switch block.Type {
	case "RSA PRIVATE KEY":
		key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("githubapp: PKCS1 key: %w", err)
		}
		return key, nil
	case "PRIVATE KEY":
		key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("githubapp: PKCS8 key: %w", err)
		}
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("githubapp: PKCS8 key is %T, not RSA", key)
		}
		return rsaKey, nil
	default:
		return nil, fmt.Errorf("githubapp: PEM block %q is not an RSA private key", block.Type)
	}
}
