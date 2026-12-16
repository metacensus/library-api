package service

import (
	"context"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

func (h *Handlers) ListMethodologies(ctx context.Context, _ *v1.MethodologyListRequest) (*v1.MethodologyList, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	items, err := rs.ListMethodologies(ctx)
	if err != nil {
		return nil, mapErr(err)
	}
	return &v1.MethodologyList{Items: items}, nil
}

func (h *Handlers) GetMethodology(ctx context.Context, req *v1.MethodologyGetRequest) (*v1.Methodology, error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, rerr
	}
	m, err := rs.GetMethodology(ctx, req.GetMethodologyId())
	if err != nil {
		return nil, mapErr(err)
	}
	return m, nil
}
