package service

import (
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
)

func TestNormalizeDOI(t *testing.T) {
	for _, posted := range []string{
		"10.1000/x",
		"doi:10.1000/x",
		"DOI: 10.1000/x",
		" https://doi.org/10.1000/X ",
		"doi: https://doi.org/10.1000/x",
	} {
		t.Run(posted, func(t *testing.T) {
			got, err := normalizeIdentifier(&v1.Identifier{Scheme: v1.Identifier_Doi, Value: posted})
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if got.GetValue() != "10.1000/x" {
				t.Errorf("normalized to %q, want %q", got.GetValue(), "10.1000/x")
			}
		})
	}
}
