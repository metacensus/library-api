package store_test

import (
	"testing"
	"time"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestTimely(t *testing.T) {
	recorded := time.Unix(1_700_000_000, 123_456_789).UTC()
	signedAt := func(d time.Duration) *v1.Signature {
		return &v1.Signature{Time: timestamppb.New(recorded.Add(d))}
	}
	for _, tt := range []struct {
		name     string
		sig      *v1.Signature
		recorded *timestamppb.Timestamp
		want     store.Kind
		wantErr  bool
	}{
		{name: "error - no signature", sig: nil, recorded: timestamppb.New(recorded), want: store.SignatureInvalid, wantErr: true},
		{name: "error - no time", sig: &v1.Signature{}, recorded: timestamppb.New(recorded), want: store.SignatureInvalid, wantErr: true},
		{name: "error - an invalid time", sig: &v1.Signature{Time: &timestamppb.Timestamp{Nanos: -1}}, recorded: timestamppb.New(recorded), want: store.SignatureInvalid, wantErr: true},
		{name: "error - no recorded", sig: signedAt(0), recorded: nil, want: store.InvalidContent, wantErr: true},
		{name: "error - an invalid recorded", sig: signedAt(0), recorded: &timestamppb.Timestamp{Nanos: -1}, want: store.InvalidContent, wantErr: true},
		{name: "success - at recorded", sig: signedAt(0), recorded: timestamppb.New(recorded)},
		{name: "success - just inside, earlier", sig: signedAt(-store.SignatureWindow + time.Nanosecond), recorded: timestamppb.New(recorded)},
		{name: "success - just inside, later", sig: signedAt(store.SignatureWindow - time.Nanosecond), recorded: timestamppb.New(recorded)},
		{name: "success - at the window, earlier", sig: signedAt(-store.SignatureWindow), recorded: timestamppb.New(recorded)},
		{name: "success - at the window, later", sig: signedAt(store.SignatureWindow), recorded: timestamppb.New(recorded)},
		{name: "error - just outside, earlier", sig: signedAt(-store.SignatureWindow - time.Nanosecond), recorded: timestamppb.New(recorded), want: store.SignatureStale, wantErr: true},
		{name: "error - just outside, later", sig: signedAt(store.SignatureWindow + time.Nanosecond), recorded: timestamppb.New(recorded), want: store.SignatureStale, wantErr: true},
		{name: "error - a year later", sig: signedAt(365 * 24 * time.Hour), recorded: timestamppb.New(recorded), want: store.SignatureStale, wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := store.Timely(tt.sig, tt.recorded)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Timely = %v, want error %t", err, tt.wantErr)
			}
			if got := store.KindOf(err); got != tt.want {
				t.Errorf("KindOf(Timely) = %q, want %q", got, tt.want)
			}
		})
	}
}
