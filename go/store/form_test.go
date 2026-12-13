package store_test

import (
	"bytes"
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestFormOf(t *testing.T) {
	for _, tt := range []struct {
		name   string
		record proto.Message
		want   v1.Form_Kind
	}{
		{"success - content declares none", &v1.Topic{}, v1.Form_Unspecified},
		{"success - a derived record declares none", &v1.Member{}, v1.Form_Unspecified},
		{"success - unsigned", &v1.Publication{}, v1.Form_Unsigned},
		{"success - anchored", &v1.TopicSigned{}, v1.Form_Anchored},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := store.FormOf(tt.record); got != tt.want {
				t.Errorf("FormOf(%T) = %v, want %v", tt.record, got, tt.want)
			}
		})
	}
}

func TestDigest(t *testing.T) {
	content := &v1.Topic{Name: "Digest"}
	interp := signing.Interpretation(content)
	sig := &v1.Signature{KeyId: "key", Time: timestamppb.New(time.Unix(1_700_000_000, 0))}
	challenge, err := signing.UserChallenge(content, interp, sig.GetKeyId(), sig.GetTime())
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name   string
		record proto.Message
		want   []byte
		err    store.Kind
	}{
		{name: "error - unsigned", record: &v1.Publication{}, err: store.InvalidContent},
		{name: "error - content removed", record: &v1.TopicSigned{Interpretation: interp, UserSignature: sig}, err: store.InvalidContent},
		{name: "success - the user signature's challenge", record: &v1.TopicSigned{Content: content, Interpretation: interp, UserSignature: sig}, want: challenge},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := store.Digest(tt.record)
			if store.KindOf(err) != tt.err || !bytes.Equal(got, tt.want) {
				t.Errorf("Digest = %x, %v; want %x, Kind %q", got, err, tt.want, tt.err)
			}
		})
	}
}
