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

func TestReadIdentifier(t *testing.T) {
	tests := []struct {
		name, posted string
		scheme       v1.Identifier_Scheme
		value, code  string
	}{
		{"success - 10. shape", "10.1000/X", v1.Identifier_Doi, "10.1000/x", ""},
		{"success - doi prefix", "doi: 10.1000/x", v1.Identifier_Doi, "10.1000/x", ""},
		{"success - resolver prefix", " https://doi.org/10.1000/x ", v1.Identifier_Doi, "10.1000/x", ""},
		{"success - pmcid", "PMC123", v1.Identifier_Pmcid, "PMC123", ""},
		{"success - lowercase pmcid", "pmc123", v1.Identifier_Pmcid, "PMC123", ""},
		{"success - digits", "31452104", v1.Identifier_Pmid, "31452104", ""},
		{"success - pmid prefix", "pmid: 31452104", v1.Identifier_Pmid, "31452104", ""},
		{"success - upper case pmid prefix", "PMID:31452104", v1.Identifier_Pmid, "31452104", ""},
		{"error - eleven digits", "12345678901", 0, "", "identifier_invalid"},
		{"error - isbn-13", "9780306406157", 0, "", "identifier_invalid"},
		{"error - leading zero", "0123", 0, "", "identifier_invalid"},
		{"error - prefixed leading zero", "pmid:0123", 0, "", "identifier_invalid"},
		{"error - bad doi", "10.1/x", 0, "", "identifier_invalid"},
		{"error - pmid prefix without digits", "pmid:abc", 0, "", "identifier_invalid"},
		{"error - words", "a paper", 0, "", "identifier_invalid"},
		{"error - empty", "  ", 0, "", "identifier_invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readIdentifier(&v1.Identifier{Value: tt.posted})
			if tt.code != "" {
				if err == nil || err.Status != 400 || string(err.Code) != tt.code {
					t.Fatalf("got %v, want 400 %s", err, tt.code)
				}
				return
			}
			if err != nil {
				t.Fatalf("refused: %v", err)
			}
			if got.GetScheme() != tt.scheme || got.GetValue() != tt.value {
				t.Errorf("got %v %q, want %v %q", got.GetScheme(), got.GetValue(), tt.scheme, tt.value)
			}
		})
	}
}
