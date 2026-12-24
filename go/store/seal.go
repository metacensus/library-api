package store

import (
	"cmp"
	"fmt"
	"slices"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"google.golang.org/protobuf/proto"
)

// RunSealSet is the set a finished run's seal commits to: an entry for the
// run, which comes first, and one for each of its results, vocabularies and
// review sets, the run-wide one included, ordered by content_type and then id.
// Judgments are no part of it. A caller signs the set it returns (signing.Seal)
// and a backend compares it with the seal it is given (CheckSeal).
func RunSealSet(run *v1.Run, results []*v1.Result, vocabularies []*v1.Vocabulary, sets []*v1.ReviewSet) (*v1.SealSet, error) {
	entry := func(record interface {
		proto.Message
		GetId() string
	}) (*v1.SealSet_Entry, error) {
		leaf, err := signing.Leaf(record)
		if err != nil {
			return nil, err
		}
		return &v1.SealSet_Entry{ContentType: string(record.ProtoReflect().Descriptor().FullName()), Id: record.GetId(), Sha256: leaf}, nil
	}
	head, err := entry(run)
	if err != nil {
		return nil, err
	}
	var rest []*v1.SealSet_Entry
	add := func(e *v1.SealSet_Entry, err error) error {
		if err == nil {
			rest = append(rest, e)
		}
		return err
	}
	for _, r := range results {
		if err := add(entry(r)); err != nil {
			return nil, err
		}
	}
	for _, v := range vocabularies {
		if err := add(entry(v)); err != nil {
			return nil, err
		}
	}
	for _, s := range sets {
		if err := add(entry(s)); err != nil {
			return nil, err
		}
	}
	slices.SortFunc(rest, func(a, b *v1.SealSet_Entry) int {
		return cmp.Or(cmp.Compare(a.GetContentType(), b.GetContentType()), cmp.Compare(a.GetId(), b.GetId()))
	})
	return &v1.SealSet{Entries: append([]*v1.SealSet_Entry{head}, rest...)}, nil
}

// CheckSeal is InvalidContent unless seal commits to exactly the set RunSealSet
// gives for these records: no record missing, none extra, none changed. Its
// error names the first record that breaks it, where one does. It reads no
// signature; the key is the caller's, not the store's. Its interpretation must
// be signing.Interpretation of the set, as a verifier reads it.
func CheckSeal(seal *v1.Seal, run *v1.Run, results []*v1.Result, vocabularies []*v1.Vocabulary, sets []*v1.ReviewSet) error {
	if seal.GetContent() == nil || seal.GetInstitutionalSignature() == nil {
		return fmt.Errorf("%w: the seal holds no content or no signature", InvalidContent)
	}
	want, err := RunSealSet(run, results, vocabularies, sets)
	if err != nil {
		return err
	}
	if !proto.Equal(seal.GetInterpretation(), signing.Interpretation(want)) {
		return fmt.Errorf("%w: the seal's interpretation is not this package's reading of a SealSet", InvalidContent)
	}
	if !proto.Equal(seal.GetContent(), want) {
		return fmt.Errorf("%w: %s", InvalidContent, sealMismatch(seal.GetContent(), want))
	}
	return nil
}

// sealMismatch names the first record whose entry in got is not its entry in
// want: a stored record with no entry or a changed one, then an entry for no
// stored record. Entries that differ only in order or repetition name none.
func sealMismatch(got, want *v1.SealSet) string {
	type key struct{ contentType, id string }
	held := map[key]string{}
	for _, e := range got.GetEntries() {
		held[key{e.GetContentType(), e.GetId()}] = e.GetSha256()
	}
	for _, e := range want.GetEntries() {
		k := key{e.GetContentType(), e.GetId()}
		sha, ok := held[k]
		switch {
		case !ok:
			return fmt.Sprintf("%s has no entry", e.GetId())
		case sha != e.GetSha256():
			return fmt.Sprintf("%s no longer matches its entry", e.GetId())
		}
		delete(held, k)
	}
	for _, e := range got.GetEntries() {
		if _, ok := held[key{e.GetContentType(), e.GetId()}]; ok {
			return fmt.Sprintf("the entry for %s names no record the run holds", e.GetId())
		}
	}
	return "the seal does not commit to exactly the run's records"
}

// FileSealSet is the set a file's seal commits to: one entry, the file's leaf.
// A caller signs the set it returns (signing.Seal) and a backend compares it
// with the seal on the record it is given (CheckFileSeal).
func FileSealSet(file *v1.PublicationFile) (*v1.SealSet, error) {
	leaf, err := signing.Leaf(file)
	if err != nil {
		return nil, err
	}
	return &v1.SealSet{Entries: []*v1.SealSet_Entry{{
		ContentType: string(file.ProtoReflect().Descriptor().FullName()),
		Id:          file.GetId(),
		Sha256:      leaf,
	}}}, nil
}

// CheckFileSeal is InvalidContent unless file's seal commits to exactly the set
// FileSealSet gives for it: this record, with none changed and none beside it.
// It reads no signature, as CheckSeal does not, and holds the seal's
// interpretation to signing.Interpretation of the set.
func CheckFileSeal(file *v1.PublicationFile) error {
	seal := file.GetSeal()
	if seal.GetContent() == nil || seal.GetInstitutionalSignature() == nil {
		return fmt.Errorf("%w: the seal holds no content or no signature", InvalidContent)
	}
	want, err := FileSealSet(file)
	if err != nil {
		return err
	}
	if !proto.Equal(seal.GetInterpretation(), signing.Interpretation(want)) {
		return fmt.Errorf("%w: the seal's interpretation is not this package's reading of a SealSet", InvalidContent)
	}
	if !proto.Equal(seal.GetContent(), want) {
		return fmt.Errorf("%w: the seal does not commit to exactly this file", InvalidContent)
	}
	return nil
}
