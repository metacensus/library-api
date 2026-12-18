package service

import (
	"context"
	"net/http"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/signing"
)

// ListInstitutionKeys answers MetaCensus's public keys to anyone: Config's
// institution key, once, or a 501 where the service holds none.
func (h *Handlers) ListInstitutionKeys(context.Context, *v1.InstitutionKeyListRequest) (*v1.InstitutionKeyList, error) {
	if h.institution == nil {
		return nil, &server.Error{Status: http.StatusNotImplemented, Code: "unimplemented", Message: "the service holds no institution key"}
	}
	keyID, err := signing.KeyID(&h.institution.PublicKey)
	if err != nil {
		return nil, mapErr(err)
	}
	publicKey, err := signing.EncodePublicKey(&h.institution.PublicKey)
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.InstitutionKeyList{Items: []*v1.InstitutionKey{{KeyId: keyID, PublicKey: publicKey}}}, nil
}
