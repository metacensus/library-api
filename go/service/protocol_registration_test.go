package service

import (
	"net/http"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
)

// register posts c's signed registration of digest for the protocol.
func (c *client) register(topicID, protocolID, digest string) (int, *v1.ProtocolRegistrationSigned, string) {
	c.t.Helper()
	content := &v1.ProtocolRegistration{TopicId: topicID, ProtocolId: protocolID, ProtocolSha256: digest}
	interp, sig := c.sign(content)
	rec := c.do("POST", "/topic/"+topicID+"/protocol/"+protocolID+"/registration", &v1.ProtocolRegistrationCreateRequest{
		TopicId: topicID, ProtocolId: protocolID, Content: content, Interpretation: interp, UserSignature: sig,
	})
	if rec.Code != http.StatusOK {
		return rec.Code, nil, errorCode(c.t, rec)
	}
	var got v1.ProtocolRegistrationSigned
	decode(c.t, rec, &got)
	return rec.Code, &got, ""
}

// TestProtocolRegistrations registers a draft, edits it, registers again, and
// reads both back oldest first: the protocol stays editable throughout.
func TestProtocolRegistrations(t *testing.T) {
	c, topicID := protocolsUp(t)
	held := c.protocol(topicID, study())
	first, err := signing.Leaf(held)
	if err != nil {
		t.Fatal(err)
	}
	code, one, _ := c.register(topicID, held.GetId(), first)
	if code != http.StatusOK {
		t.Fatalf("register = %d, want 200", code)
	}
	if _, err := store.ParseID(store.ProtocolRegistrationID, one.GetId()); err != nil {
		t.Errorf("minted registration id: %v", err)
	}

	var edited v1.Protocol
	renamed := held.GetSections()
	renamed[0].Title = "Study, renamed"
	decode(t, c.do("POST", "/topic/"+topicID+"/protocol/"+held.GetId(), &v1.ProtocolUpdateRequest{
		TopicId: topicID, ProtocolId: held.GetId(), Sections: renamed,
	}), &edited)
	second, err := signing.Leaf(&edited)
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("an edit left the draft's digest as it was")
	}
	code, two, _ := c.register(topicID, held.GetId(), second)
	if code != http.StatusOK {
		t.Fatalf("register after an edit = %d, want 200", code)
	}

	var list v1.ProtocolRegistrationList
	decode(t, c.do("GET", "/topic/"+topicID+"/protocol/"+held.GetId()+"/registration", nil), &list)
	if got := list.GetItems(); len(got) != 2 || got[0].GetId() != one.GetId() || got[1].GetId() != two.GetId() {
		t.Errorf("registrations = %v, want the first then the second", got)
	}
}

func TestProtocolRegistrationRefusals(t *testing.T) {
	c, topicID := protocolsUp(t)
	held := c.protocol(topicID, study())
	leaf, err := signing.Leaf(held)
	if err != nil {
		t.Fatal(err)
	}
	stale := "sha256:" + "0000000000000000000000000000000000000000000000000000000000000000"

	if code, _, got := c.register(topicID, held.GetId(), stale); code != http.StatusUnprocessableEntity || got != "invalid_content" {
		t.Errorf("a digest that is not the draft's = %d %s, want 422 invalid_content", code, got)
	}
	other := store.NewID(store.ProtocolID)
	if code, _, _ := c.register(topicID, other, leaf); code != http.StatusNotFound {
		t.Errorf("another protocol = %d, want 404", code)
	}
	if rec := c.do("GET", "/topic/"+topicID+"/protocol/"+other+"/registration", nil); rec.Code != http.StatusNotFound {
		t.Errorf("listing another protocol = %d, want 404", rec.Code)
	}

	outsider := signedUpOn(t, c.mux, "bob@example.com")
	if code, _, got := outsider.register(topicID, held.GetId(), leaf); code != http.StatusForbidden || got != "not_member" {
		t.Errorf("a non-member = %d %s, want 403 not_member", code, got)
	}
	var list v1.ProtocolRegistrationList
	decode(t, outsider.do("GET", "/topic/"+topicID+"/protocol/"+held.GetId()+"/registration", nil), &list)
	if len(list.GetItems()) != 0 {
		t.Errorf("refused registrations were stored: %v", list.GetItems())
	}
}

func TestProtocolRegistrationsWithoutAStore(t *testing.T) {
	c := signedUp(t, nil)
	topicID := c.topic()
	protocolID := store.NewID(store.ProtocolID)
	if code, _, _ := c.register(topicID, protocolID, "sha256:x"); code != http.StatusServiceUnavailable {
		t.Errorf("register with no protocols store = %d, want 503", code)
	}
	if rec := c.do("GET", "/topic/"+topicID+"/protocol/"+protocolID+"/registration", nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("list with no protocols store = %d, want 503", rec.Code)
	}
}
