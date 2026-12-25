package service

import (
	"context"
	"math"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

// Healthcheck answers without touching the store; it reports that the API
// process is up, not that the backend is, and the file cap Register mounted
// the routes with.
func (h *Handlers) Healthcheck(_ context.Context, _ *v1.HealthcheckRequest) (*v1.HealthcheckResponse, error) {
	return &v1.HealthcheckResponse{
		Status:       "healthy",
		Ledger:       h.ledger,
		MaxFileBytes: uint32(min(h.fileCap.Load(), math.MaxUint32)),
	}, nil
}
