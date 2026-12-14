package service

import (
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/protobuf/proto"
)

func TestWithIdentifiers(t *testing.T) {
	doi := &v1.Identifier{Scheme: v1.Identifier_Doi, Value: "10.1/x"}
	pmid := &v1.Identifier{Scheme: v1.Identifier_Pmid, Value: "1"}
	tests := map[string]struct {
		in, want *v1.Publication
	}{
		"stored before identifiers": {
			&v1.Publication{Doi: "10.1/x", Pmid: "1"},
			&v1.Publication{Doi: "10.1/x", Pmid: "1", Identifiers: []*v1.Identifier{doi, pmid}},
		},
		"a PMID alone": {
			&v1.Publication{Pmid: "1"},
			&v1.Publication{Pmid: "1", Identifiers: []*v1.Identifier{pmid}},
		},
		"already listed": {
			&v1.Publication{Doi: "10.1/x", Identifiers: []*v1.Identifier{doi}},
			&v1.Publication{Doi: "10.1/x", Identifiers: []*v1.Identifier{doi}},
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			before := proto.Clone(tc.in)
			if got := withIdentifiers(tc.in); !proto.Equal(got, tc.want) {
				t.Errorf("withIdentifiers = %v, want %v", got, tc.want)
			}
			if !proto.Equal(tc.in, before) {
				t.Errorf("withIdentifiers changed its argument to %v", tc.in)
			}
		})
	}
}
