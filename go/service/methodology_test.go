package service

import (
	"net/http"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
)

// A signed-in user who belongs to no topic lists and reads methodologies; an
// unknown id is a 404.
func TestMethodologiesAreReadBySignedInNonMembers(t *testing.T) {
	r := reviewing(t)
	var list v1.MethodologyList
	decode(t, r.cat.do("GET", "/methodology", nil), &list)
	if len(list.GetItems()) != 1 {
		t.Fatalf("listed %d methodologies, want 1", len(list.GetItems()))
	}
	id := list.GetItems()[0].GetId()
	var got v1.Methodology
	decode(t, r.cat.do("GET", "/methodology/"+id, nil), &got)
	if got.GetId() != id || got.GetMinReviewers() != 2 {
		t.Errorf("methodology = %v, want %s with min_reviewers 2", &got, id)
	}
	if rec := r.cat.do("GET", "/methodology/"+store.NewID(store.MethodologyID), nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown methodology = %d, want 404", rec.Code)
	}
}
