package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
)

// protocolsUp is a member's client and a topic of theirs, over a service whose
// memstore holds protocols.
func protocolsUp(t *testing.T) (*client, string) {
	t.Helper()
	m := memstore.New(nil)
	c := signedUpWith(t, Config{Store: m, Protocols: m})
	return c, c.topic()
}

// study is a section of a Text and a Radio element, posted with no ids.
func study() *v1.ProtocolSection {
	return &v1.ProtocolSection{Title: "Study", Elements: []*v1.ProtocolElement{
		{Type: v1.ProtocolElement_Text, Name: "first_author", Label: "First author", Required: true},
		{Type: v1.ProtocolElement_Radio, Name: "design", Label: "Design", Options: []*v1.ProtocolOption{
			{Value: "rct", Label: "Randomized controlled trial"}, {Value: "cohort", Label: "Cohort"},
		}},
	}}
}

func (c *client) protocol(topicID string, sections ...*v1.ProtocolSection) *v1.Protocol {
	c.t.Helper()
	var p v1.Protocol
	decode(c.t, c.do("POST", "/topic/"+topicID+"/protocol", &v1.ProtocolCreateRequest{TopicId: topicID, Sections: sections}), &p)
	return &p
}

// TestProtocolJourney creates a protocol, reads it, and edits it: kept parts
// keep their ids, new ones are minted, and one left out is gone.
func TestProtocolJourney(t *testing.T) {
	c, topicID := protocolsUp(t)
	if rec := c.do("GET", "/topic/"+topicID+"/protocol", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("GET a topic with no protocol = %d, want 404", rec.Code)
	}

	created := c.protocol(topicID, study())
	if _, err := store.ParseID(store.ProtocolID, created.GetId()); err != nil {
		t.Fatalf("minted protocol id: %v", err)
	}
	sec := created.GetSections()[0]
	if _, err := store.ParseID(store.ProtocolSectionID, sec.GetSectionId()); err != nil {
		t.Fatalf("minted section id: %v", err)
	}
	for _, e := range sec.GetElements() {
		if _, err := store.ParseID(store.ProtocolElementID, e.GetElementId()); err != nil {
			t.Fatalf("minted element id: %v", err)
		}
	}
	if sec.GetElements()[1].GetOptions()[1].GetLabel() != "Cohort" {
		t.Fatalf("created protocol lost its posted order: %v", created)
	}

	var got v1.Protocol
	decode(t, c.do("GET", "/topic/"+topicID+"/protocol", nil), &got)
	if !proto.Equal(&got, created) {
		t.Fatalf("GET = %v, want the created record %v", &got, created)
	}

	edit := proto.Clone(sec).(*v1.ProtocolSection)
	edit.Elements = []*v1.ProtocolElement{edit.GetElements()[1], {Type: v1.ProtocolElement_Number, Name: "patients", Label: "Patients"}}
	var updated v1.Protocol
	decode(t, c.do("POST", "/topic/"+topicID+"/protocol/"+created.GetId(), &v1.ProtocolUpdateRequest{
		TopicId: topicID, ProtocolId: created.GetId(), Sections: []*v1.ProtocolSection{edit},
	}), &updated)
	els := updated.GetSections()[0].GetElements()
	if updated.GetId() != created.GetId() || updated.GetSections()[0].GetSectionId() != sec.GetSectionId() || len(els) != 2 {
		t.Fatalf("updated = %v", &updated)
	}
	if els[0].GetElementId() != sec.GetElements()[1].GetElementId() {
		t.Errorf("kept element's id = %s, want %s", els[0].GetElementId(), sec.GetElements()[1].GetElementId())
	}
	if _, err := store.ParseID(store.ProtocolElementID, els[1].GetElementId()); err != nil {
		t.Errorf("new element's id: %v", err)
	}
	decode(t, c.do("GET", "/topic/"+topicID+"/protocol", nil), &got)
	if !proto.Equal(&got, &updated) {
		t.Fatalf("GET after the edit = %v, want %v", &got, &updated)
	}
}

func TestCreateProtocolMintsEveryId(t *testing.T) {
	c, topicID := protocolsUp(t)
	posted := study()
	posted.SectionId = "psec:posted"
	posted.Elements[0].ElementId = "pelm:posted"
	created := c.protocol(topicID, posted)
	if created.GetSections()[0].GetSectionId() == "psec:posted" || created.GetSections()[0].GetElements()[0].GetElementId() == "pelm:posted" {
		t.Fatalf("create kept a posted id: %v", created)
	}
}

func TestProtocolRefuses(t *testing.T) {
	foreign := study()
	foreign.SectionId = store.NewID(store.ProtocolSectionID)
	untyped := study()
	untyped.Elements[0].Type = v1.ProtocolElement_Unspecified
	unchosen := study()
	unchosen.Elements[1].Options = nil
	optioned := study()
	optioned.Elements[0].Options = []*v1.ProtocolOption{{Value: "x", Label: "X"}}

	for _, tt := range []struct {
		name string
		do   func(c *client, topicID string, held *v1.Protocol) int
		want int
	}{
		{name: "error - a second create", want: http.StatusConflict, do: func(c *client, topicID string, _ *v1.Protocol) int {
			return c.do("POST", "/topic/"+topicID+"/protocol", &v1.ProtocolCreateRequest{TopicId: topicID, Sections: []*v1.ProtocolSection{study()}}).Code
		}},
		{name: "error - create on an unknown topic", want: http.StatusNotFound, do: func(c *client, _ string, _ *v1.Protocol) int {
			id := store.NewID(store.TopicID)
			return c.do("POST", "/topic/"+id+"/protocol", &v1.ProtocolCreateRequest{TopicId: id}).Code
		}},
		{name: "error - an element with no type", want: http.StatusBadRequest, do: update(untyped)},
		{name: "error - a Radio with no options", want: http.StatusBadRequest, do: update(unchosen)},
		{name: "error - options on a Text", want: http.StatusBadRequest, do: update(optioned)},
		{name: "error - an id the protocol does not hold", want: http.StatusBadRequest, do: update(foreign)},
		{name: "error - an id posted twice", want: http.StatusBadRequest, do: func(c *client, topicID string, held *v1.Protocol) int {
			s := held.GetSections()[0]
			return c.do("POST", "/topic/"+topicID+"/protocol/"+held.GetId(), &v1.ProtocolUpdateRequest{
				TopicId: topicID, ProtocolId: held.GetId(), Sections: []*v1.ProtocolSection{s, s},
			}).Code
		}},
		{name: "error - update on a topic with no protocol", want: http.StatusNotFound, do: func(c *client, _ string, _ *v1.Protocol) int {
			topicID := c.topic()
			id := store.NewID(store.ProtocolID)
			return c.do("POST", "/topic/"+topicID+"/protocol/"+id, &v1.ProtocolUpdateRequest{TopicId: topicID, ProtocolId: id}).Code
		}},
		{name: "error - update names another protocol", want: http.StatusNotFound, do: func(c *client, topicID string, _ *v1.Protocol) int {
			id := store.NewID(store.ProtocolID)
			return c.do("POST", "/topic/"+topicID+"/protocol/"+id, &v1.ProtocolUpdateRequest{TopicId: topicID, ProtocolId: id}).Code
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, topicID := protocolsUp(t)
			held := c.protocol(topicID, study())
			if got := tt.do(c, topicID, held); got != tt.want {
				t.Errorf("status = %d, want %d", got, tt.want)
			}
			var got v1.Protocol
			decode(t, c.do("GET", "/topic/"+topicID+"/protocol", nil), &got)
			if !proto.Equal(&got, held) {
				t.Errorf("a refused write changed the protocol: %v, want %v", &got, held)
			}
		})
	}
}

// update posts held's sections with section in place of the first.
func update(section *v1.ProtocolSection) func(*client, string, *v1.Protocol) int {
	return func(c *client, topicID string, held *v1.Protocol) int {
		return c.do("POST", "/topic/"+topicID+"/protocol/"+held.GetId(), &v1.ProtocolUpdateRequest{
			TopicId: topicID, ProtocolId: held.GetId(), Sections: []*v1.ProtocolSection{section},
		}).Code
	}
}

// TestProtocolWritesNeedAMember: a signed-in user who is not the topic's
// member reads its protocol and writes none.
func TestProtocolWritesNeedAMember(t *testing.T) {
	c, topicID := protocolsUp(t)
	held := c.protocol(topicID, study())

	other := newClient(t, c.mux)
	user := &v1.User{Name: "Bob", Email: "bob@example.com", Country: "GB"}
	interp, sig := other.sign(user)
	var session v1.Session
	decode(t, other.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: interp, PublicKey: other.publicKey(), CredentialId: other.credentialID, UserHandle: other.userHandle, UserSignature: sig,
	}), &session)
	other.token = session.GetToken()

	var got v1.Protocol
	decode(t, other.do("GET", "/topic/"+topicID+"/protocol", nil), &got)
	if rec := other.do("POST", "/topic/"+topicID+"/protocol/"+held.GetId(), &v1.ProtocolUpdateRequest{
		TopicId: topicID, ProtocolId: held.GetId(),
	}); rec.Code != http.StatusForbidden {
		t.Errorf("a non-member's edit = %d, want 403", rec.Code)
	}

	ownTopic := other.topic()
	if rec := other.do("POST", "/topic/"+topicID+"/protocol", &v1.ProtocolCreateRequest{TopicId: topicID}); rec.Code != http.StatusForbidden {
		t.Errorf("a non-member's create = %d, want 403", rec.Code)
	}
	other.protocol(ownTopic, study())
}

// registration posts the caller's signed registration of the protocol by
// digest.
func (c *client) registration(topicID, protocolID, digest string) *httptest.ResponseRecorder {
	c.t.Helper()
	content := &v1.ProtocolRegistration{TopicId: topicID, ProtocolId: protocolID, ProtocolSha256: digest}
	interp, sig := c.sign(content)
	return c.do("POST", "/topic/"+topicID+"/protocol/"+protocolID+"/registration", &v1.ProtocolRegistrationCreateRequest{
		TopicId: topicID, ProtocolId: protocolID, Content: content, Interpretation: interp, UserSignature: sig,
	})
}

func leaf(t *testing.T, p *v1.Protocol) string {
	t.Helper()
	digest, err := signing.Leaf(p)
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

// TestProtocolRegistrationJourney registers a draft, edits it, and registers
// it again: each registration names its author and lists oldest first.
func TestProtocolRegistrationJourney(t *testing.T) {
	c, topicID := protocolsUp(t)
	held := c.protocol(topicID, study())
	path := "/topic/" + topicID + "/protocol/" + held.GetId() + "/registration"

	var empty v1.ProtocolRegistrationList
	decode(t, c.do("GET", path, nil), &empty)
	if len(empty.GetItems()) != 0 {
		t.Fatalf("a protocol never registered lists %v", empty.GetItems())
	}

	var first v1.ProtocolRegistrationSigned
	decode(t, c.registration(topicID, held.GetId(), leaf(t, held)), &first)
	if _, err := store.ParseID(store.ProtocolRegistrationID, first.GetId()); err != nil {
		t.Fatalf("minted registration id: %v", err)
	}
	if first.GetAuthorId() != userIDOf(t, c) {
		t.Errorf("authorId = %q, want the caller", first.GetAuthorId())
	}

	var edited v1.Protocol
	decode(t, c.do("POST", "/topic/"+topicID+"/protocol/"+held.GetId(), &v1.ProtocolUpdateRequest{
		TopicId: topicID, ProtocolId: held.GetId(), Sections: append(held.GetSections(), study()),
	}), &edited)
	if rec := c.registration(topicID, held.GetId(), leaf(t, held)); rec.Code != http.StatusUnprocessableEntity || errorCode(t, rec) != "invalid_content" {
		t.Errorf("registering the draft as it stood before an edit = %d %s, want 422 invalid_content", rec.Code, rec.Body.String())
	}
	var second v1.ProtocolRegistrationSigned
	decode(t, c.registration(topicID, held.GetId(), leaf(t, &edited)), &second)

	var list v1.ProtocolRegistrationList
	decode(t, c.do("GET", path, nil), &list)
	if items := list.GetItems(); len(items) != 2 || !proto.Equal(items[0], &first) || !proto.Equal(items[1], &second) {
		t.Errorf("list = %v, want both registrations, oldest first", items)
	}
}

func TestProtocolRegistrationRefuses(t *testing.T) {
	c, topicID := protocolsUp(t)
	held := c.protocol(topicID, study())
	digest := leaf(t, held)
	other := store.NewID(store.ProtocolID)

	signed := c.registration(topicID, held.GetId(), digest)
	if signed.Code != http.StatusOK {
		t.Fatalf("register = %d %s", signed.Code, signed.Body.String())
	}
	bob := newClient(t, c.mux)
	signUpAs(t, bob, "Bob", "bob@example.com")

	tests := []struct {
		name string
		rec  *httptest.ResponseRecorder
		code int
		want string
	}{
		{"error - a signed registration posted again", c.registration(topicID, held.GetId(), digest), http.StatusConflict, "already_exists"},
		{"error - a digest that is not the draft's", c.registration(topicID, held.GetId(), "sha256:"+strings.Repeat("0", 64)), http.StatusUnprocessableEntity, "invalid_content"},
		{"error - a protocol that is not the topic's", c.registration(topicID, other, digest), http.StatusNotFound, "not_found"},
		{"error - a list of a protocol that is not the topic's", c.do("GET", "/topic/"+topicID+"/protocol/"+other+"/registration", nil), http.StatusNotFound, "not_found"},
		{"error - a non-member's registration", bob.registration(topicID, held.GetId(), digest), http.StatusForbidden, "not_member"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.rec.Code != tt.code || errorCode(t, tt.rec) != tt.want {
				t.Errorf("= %d %s, want %d %s", tt.rec.Code, tt.rec.Body.String(), tt.code, tt.want)
			}
		})
	}
}

// With no protocols store, every protocol route answers 503.
func TestProtocolRoutesWithoutAStore(t *testing.T) {
	c := signedUp(t, nil)
	topicID := c.topic()
	protocolID := store.NewID(store.ProtocolID)
	for _, rec := range []*httptest.ResponseRecorder{
		c.do("GET", "/topic/"+topicID+"/protocol", nil),
		c.do("POST", "/topic/"+topicID+"/protocol", &v1.ProtocolCreateRequest{TopicId: topicID}),
		c.do("POST", "/topic/"+topicID+"/protocol/"+protocolID, &v1.ProtocolUpdateRequest{TopicId: topicID, ProtocolId: protocolID}),
		c.registration(topicID, protocolID, "sha256:"+strings.Repeat("0", 64)),
		c.do("GET", "/topic/"+topicID+"/protocol/"+protocolID+"/registration", nil),
	} {
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("with no protocols store = %d, want 503", rec.Code)
		}
	}
}
