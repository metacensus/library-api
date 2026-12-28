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

// backdate is how far before now a JWT's iat is set, to absorb clock drift
// between this host and GitHub's.
const backdate = 60 * time.Second

// lifetime is how long after now a JWT expires; GitHub refuses more than ten
// minutes.
const lifetime = 9 * time.Minute

// Signer mints JWTs for an App, signed with its private key. The App is named
// by exactly one of AppID and ClientID, either of which GitHub takes as the
// JWT's issuer.
type Signer struct {
	AppID    int64
	ClientID string
	Key      *rsa.PrivateKey
}

var header = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))

// JWT returns a token issued by the App, valid from backdate before now until
// lifetime after it.
func (s Signer) JWT(now time.Time) (string, error) {
	iss, err := s.issuer()
	if err != nil {
		return "", err
	}
	if s.Key == nil {
		return "", errors.New("githubapp: no key")
	}
	claims, err := json.Marshal(struct {
		IAT int64  `json:"iat"`
		EXP int64  `json:"exp"`
		ISS string `json:"iss"`
	}{
		IAT: now.Add(-backdate).Unix(),
		EXP: now.Add(lifetime).Unix(),
		ISS: iss,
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

// issuer is the JWT's iss: the App's id or its client id, whichever is set.
func (s Signer) issuer() (string, error) {
	switch {
	case s.AppID != 0 && s.ClientID != "":
		return "", errors.New("githubapp: both an app id and a client id are set")
	case s.ClientID != "":
		return s.ClientID, nil
	case s.AppID > 0:
		return strconv.FormatInt(s.AppID, 10), nil
	case s.AppID < 0:
		return "", fmt.Errorf("githubapp: app id %d is not positive", s.AppID)
	default:
		return "", errors.New("githubapp: neither an app id nor a client id is set")
	}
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
