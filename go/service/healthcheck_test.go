package service

import (
	"context"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

func TestHealthcheckSaysWhetherTheServerKeepsALedger(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want bool
	}{
		{"a backend that keeps a ledger answers true", Config{Store: panickingStore{}, Ledger: true}, true},
		{"the zero Config answers false", Config{Store: panickingStore{}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := newInMemory(tt.cfg).Healthcheck(context.Background(), &v1.HealthcheckRequest{})
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != "healthy" || got.Ledger != tt.want {
				t.Errorf("Healthcheck = %v, want healthy with ledger %v", got, tt.want)
			}
		})
	}
}
