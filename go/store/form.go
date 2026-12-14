package store

import (
	"context"
	"fmt"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"google.golang.org/protobuf/proto"
)

// FormOf is the form record's message declares with common.proto's `form`
// option, and Unspecified for a message that declares none. A backend reads it
// to choose where a record goes and what a read of it checks.
func FormOf(record proto.Message) v1.Form_Kind {
	return proto.GetExtension(record.ProtoReflect().Descriptor().Options(), v1.E_Form).(v1.Form_Kind)
}

// Digest is the digest a ledger protects for an anchored record: its user
// signature's challenge, recomputed from the record's content, interpretation
// and signature by signing.UserChallenge. It is the challenge in that
// signature's clientDataJSON (base64url), so a backend keeps no second copy: an
// anchored read checks the content against the stored signature's challenge,
// which Digest recomputes. InvalidContent if the record is not anchored or
// holds no content.
func Digest(record proto.Message) ([]byte, error) {
	if FormOf(record) != v1.Form_Anchored {
		return nil, fmt.Errorf("%w: %s is not anchored", InvalidContent, record.ProtoReflect().Descriptor().FullName())
	}
	m := record.ProtoReflect()
	fields := m.Descriptor().Fields()
	content := fields.ByName("content")
	if !m.Has(content) {
		return nil, fmt.Errorf("%w: %s holds no content", InvalidContent, m.Descriptor().FullName())
	}
	interp := m.Get(fields.ByName("interpretation")).Message().Interface().(*v1.Interpretation)
	sig := m.Get(fields.ByName("user_signature")).Message().Interface().(*v1.Signature)
	return signing.UserChallenge(m.Get(content).Message().Interface(), interp, sig.GetKeyId(), sig.GetTime())
}

// Remover is a Store that can remove an anchored record's content. A backend
// offers it by implementing it, and storetest runs its cases only against a
// store that does, so declaring it reaches no backend that does not.
type Remover interface {
	// RemoveContent removes the content of the stored record that record, as a
	// read returned it, names, and sets removal on it; the removal is fully
	// minted. The record keeps both signatures: a later read returns it
	// with removal set and no content, its signatures as written.
	//
	// Removing a record already removed succeeds and changes nothing: its
	// first removal is kept. record may be as a read returned it after removal,
	// or as originally written.
	//
	// A removed paper stays a record: FindPaper still returns a removed paper,
	// with removal set. CreatePaper still refuses the (topic, publication) pair
	// of a removed paper.
	//
	// InvalidContent if the record's form is not Anchored. NotFound if the
	// store does not hold the record as given.
	RemoveContent(ctx context.Context, record proto.Message, removal *v1.Removal) error
}
