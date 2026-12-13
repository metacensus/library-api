package memstore

import (
	"context"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// A read checks an anchored record's content against the digest it was
// written with — the one thing storetest cannot provoke through the interface.
func TestStore_ReadChecksTheDigest(t *testing.T) {
	for _, tt := range []struct {
		name    string
		tamper  func(*v1.TopicSigned)
		wantErr bool
	}{
		{name: "error - content altered under its digest", tamper: func(r *v1.TopicSigned) { r.Content.Name += " (altered)" }, wantErr: true},
		{name: "error - signature time altered under its digest", tamper: func(r *v1.TopicSigned) {
			r.UserSignature.Time = timestamppb.New(r.GetUserSignature().GetTime().AsTime().Add(time.Second))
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
	content := &v1.Topic{Name: "Digest", Description: "A topic whose digest a read checks."}
	topic := &v1.TopicSigned{
		Id:             store.NewID(store.TopicID),
		Content:        content,
		Interpretation: signing.Interpretation(content),
		UserSignature:  &v1.Signature{KeyId: "key", Time: timestamppb.New(time.Unix(1_700_000_000, 0))},
	}
	if err := s.CreateTopic(context.Background(), owner, topic); err != nil {
		t.Fatal(err)
	}
	return s, topic
}

// Removing a paper's content frees its publication for the topic: FindPaper no
// longer matches it.
func TestStore_RemovedPaperIsNotFound(t *testing.T) {
	s, topic := storedTopic(t)
	pub := &v1.Publication{Id: store.NewID(store.PublicationID), Pmid: "11111111"}
	if err := s.CreatePublication(t.Context(), pub); err != nil {
		t.Fatal(err)
	}
	content := &v1.Paper{TopicId: topic.GetId(), PublicationId: pub.GetId()}
	paper := &v1.PaperSigned{
		Id:             store.NewID(store.PaperID),
		Content:        content,
		Interpretation: signing.Interpretation(content),
		UserSignature:  topic.GetUserSignature(),
	}
	if err := s.CreatePaper(t.Context(), s.keys["key"].owner, paper); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FindPaper(t.Context(), topic.GetId(), pub.GetId()); err != nil {
		t.Fatalf("FindPaper before removal: %v", err)
	}

	if err := s.RemoveContent(t.Context(), paper, &v1.Removal{UserId: "user:x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FindPaper(t.Context(), topic.GetId(), pub.GetId()); store.KindOf(err) != store.NotFound {
		t.Errorf("FindPaper after removal = %v, want NotFound", err)
	}
}
