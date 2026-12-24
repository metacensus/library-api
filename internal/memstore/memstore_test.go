package memstore

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// A read checks an anchored record's content against the challenge its
// user signature carries — the one thing storetest cannot provoke through the interface.
func TestStore_ReadChecksTheChallenge(t *testing.T) {
	for _, tt := range []struct {
		name    string
		tamper  func(*v1.TopicSigned)
		wantErr bool
	}{
		{name: "error - content altered under its signature's challenge", tamper: func(r *v1.TopicSigned) { r.Content.Name += " (altered)" }, wantErr: true},
		{name: "error - signature time altered under its signature's challenge", tamper: func(r *v1.TopicSigned) {
			r.UserSignature.Time = timestamppb.New(r.GetUserSignature().GetTime().AsTime().Add(time.Second))
		}, wantErr: true},
		{name: "error - assertion missing", tamper: func(r *v1.TopicSigned) { r.UserSignature.Assertion = nil }, wantErr: true},
		{name: "error - clientDataJSON not base64url", tamper: func(r *v1.TopicSigned) { r.UserSignature.Assertion.ClientDataJson = "!" }, wantErr: true},
		{name: "error - challenge altered", tamper: func(r *v1.TopicSigned) {
			r.UserSignature.Assertion.ClientDataJson = base64.RawURLEncoding.EncodeToString([]byte(`{"challenge":"AAAA"}`))
		}, wantErr: true},
		{name: "success - as written", tamper: func(*v1.TopicSigned) {}},
		{name: "success - content removed", tamper: func(r *v1.TopicSigned) {
			r.Content, r.Removal = nil, &v1.Removal{UserId: "user:x"}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, topic := storedTopic(t)
			tt.tamper(s.topics[topic.GetId()])

			_, getErr := s.GetTopic(t.Context(), topic.GetId())
			_, listErr := s.ListTopics(t.Context())
			if (getErr != nil) != tt.wantErr || (listErr != nil) != tt.wantErr {
				t.Errorf("GetTopic = %v, ListTopics = %v, wantErr %v", getErr, listErr, tt.wantErr)
			}
		})
	}
}

// storedTopic is a soft store holding one topic by an enrolled key's owner.
func storedTopic(t *testing.T) (*Store, *v1.TopicSigned) {
	t.Helper()
	s := New(nil)
	owner := store.NewID(store.UserID)
	s.keys["key"] = enrolledKey{owner: owner}
	content := &v1.Topic{Name: "Challenge", Description: "A topic whose challenge a read checks."}
	interp, at := signing.Interpretation(content), timestamppb.New(time.Unix(1_700_000_000, 0))
	challenge, err := signing.UserChallenge(content, interp, "key", at)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	assertion, err := signing.Assert(key, challenge, signing.AuthenticatorData("rp", signing.FlagUP), signing.ClientData{Type: signing.TypeGet})
	if err != nil {
		t.Fatal(err)
	}
	topic := &v1.TopicSigned{
		Id:             store.NewID(store.TopicID),
		Recorded:       at,
		AuthorId:       owner,
		Content:        content,
		Interpretation: interp,
		UserSignature:  &v1.Signature{KeyId: "key", Time: at, Assertion: assertion},
	}
	if err := s.CreateTopic(context.Background(), owner, topic); err != nil {
		t.Fatal(err)
	}
	return s, topic
}
