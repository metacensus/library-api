package service

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"net/http"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/signing"
)

// ListInstitutionKeys answers MetaCensus's public keys to anyone: Config's
// institution key, then each earlier one, or a 501 where the service holds
// none.
func (h *Handlers) ListInstitutionKeys(context.Context, *v1.InstitutionKeyListRequest) (*v1.InstitutionKeyList, error) {
	if h.institutionKeys == nil {
		return nil, &server.Error{Status: http.StatusNotImplemented, Code: routes.CodeUnimplemented, Message: "the service holds no institution key"}
	}
	return h.institutionKeys, nil
}

// institutionKeys lists current's public half, then each earlier key, each
// key once; nil with no current key. It panics where Config's comments say
// New does.
func institutionKeys(current *ecdsa.PrivateKey, earlier []*ecdsa.PublicKey) *v1.InstitutionKeyList {
	if current == nil {
		if len(earlier) > 0 {
			panic("service: Config.InstitutionKey is required with Config.EarlierInstitutionKeys")
		}
		return nil
	}
	list := &v1.InstitutionKeyList{}
	for _, pub := range append([]*ecdsa.PublicKey{&current.PublicKey}, earlier...) {
		if pub == nil || pub.Curve != elliptic.P256() {
			panic("service: Config.InstitutionKey and each of Config.EarlierInstitutionKeys must be a P-256 key")
		}
		keyID, err := signing.KeyID(pub)
		if err != nil {
			panic("service: an institution key: " + err.Error())
		}
		if slices.ContainsFunc(list.Items, func(k *v1.InstitutionKey) bool { return k.GetKeyId() == keyID }) {
			continue
		}
		publicKey, err := signing.EncodePublicKey(pub)
		if err != nil {
			panic("service: an institution key: " + err.Error())
		}
		list.Items = append(list.Items, &v1.InstitutionKey{KeyId: keyID, PublicKey: publicKey})
	}
	return list
}
