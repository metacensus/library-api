package contract_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/contract"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// testdata/protocol holds a protocol's draft and its registration as the
// contract encodes them. Each file is named for its message, with an optional
// "-<case>" suffix. Protocol.json is written by hand; the registration files
// are rebuilt from it by TestProtocolRegistration_Update (make
// registration-testdata).
var protocolExamples = map[string]func() proto.Message{
	"Protocol":                          func() proto.Message { return new(v1.Protocol) },
	"ProtocolRegistrationCreateRequest": func() proto.Message { return new(v1.ProtocolRegistrationCreateRequest) },
	"ProtocolRegistrationSigned":        func() proto.Message { return new(v1.ProtocolRegistrationSigned) },
	"ProtocolRegistrationList":          func() proto.Message { return new(v1.ProtocolRegistrationList) },
}

// Each example decodes and encodes back to the same document.
func TestProtocolExamplesRoundTrip(t *testing.T) {
	files, err := filepath.Glob("testdata/protocol/*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no examples in testdata/protocol: %v", err)
	}
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".json")
		t.Run(name, func(t *testing.T) {
			newMessage, ok := protocolExamples[strings.SplitN(name, "-", 2)[0]]
			if !ok {
				t.Fatalf("%s names no message in protocolExamples", file)
			}
			golden, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			m := newMessage()
			if err := contract.Unmarshal(golden, m); err != nil {
				t.Fatalf("decode: %v", err)
			}
			encoded, err := contract.Marshal(m)
			if err != nil {
				t.Fatalf("encode: %v", err)
			}
			var want, got any
			if err := json.Unmarshal(golden, &want); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(encoded, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("%s does not round-trip; the contract encodes it as\n%s", file, encoded)
			}
		})
	}
}

const (
	testMemberRPID   = "metacensus.test"
	testMemberOrigin = "https://metacensus.test"
)

// testMemberKey is the passkey testdata/protocol's registrations are signed
// with, and testInstitutionKey the institution's countersignature: fixed
// scalars, so the key ids in the files stay the same whenever they are rebuilt.
// They sign nothing outside these tests.
func testMemberKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	d, err := hex.DecodeString("1c8e4b7a3d9f2056e1a4c7b8d3f09a6e5b2c8d1f4a7e0b3c6d9f2a5e8b1c4d70")
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), d)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// editedDraft is the draft after one edit: the first section retitled.
func editedDraft(draft *v1.Protocol) *v1.Protocol {
	edited := proto.Clone(draft).(*v1.Protocol)
	edited.Recorded = timestamppb.New(draft.GetRecorded().AsTime().Add(time.Hour))
	edited.Sections[0].Title += " (revised)"
	return edited
}

func loadProtocol(t *testing.T, name string, m proto.Message) {
	t.Helper()
	b, err := os.ReadFile("testdata/protocol/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	if err := contract.Unmarshal(b, m); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// registrationOf is the content a member signs to register draft.
func registrationOf(t *testing.T, draft *v1.Protocol) *v1.ProtocolRegistration {
	t.Helper()
	digest, err := signing.Leaf(draft)
	if err != nil {
		t.Fatal(err)
	}
	return &v1.ProtocolRegistration{TopicId: draft.GetTopicId(), ProtocolId: draft.GetId(), ProtocolSha256: digest}
}

// TestProtocolRegistration_Update rebuilds the registration files from
// Protocol.json, so a field added to a protocol is a rebuild and not a hand
// edit. It runs only under -update.
func TestProtocolRegistration_Update(t *testing.T) {
	if !*update {
		t.Skip("run with -update to rebuild the registrations (make registration-testdata)")
	}
	draft := new(v1.Protocol)
	loadProtocol(t, "Protocol", draft)
	member := testMemberKey(t)
	memberID, err := signing.KeyID(&member.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	inst := testInstitutionKey(t)
	instID, err := signing.KeyID(&inst.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	sign := func(content *v1.ProtocolRegistration, signedAt *timestamppb.Timestamp) (*v1.Interpretation, *v1.Signature) {
		interp := signing.Interpretation(content)
		challenge, err := signing.UserChallenge(content, interp, memberID, signedAt)
		if err != nil {
			t.Fatal(err)
		}
		a, err := signing.Assert(member, challenge, signing.AuthenticatorData(testMemberRPID, signing.FlagUP|signing.FlagUV),
			signing.ClientData{Type: signing.TypeGet, Origin: testMemberOrigin})
		if err != nil {
			t.Fatal(err)
		}
		return interp, &v1.Signature{KeyId: memberID, Time: signedAt, Assertion: a}
	}
	countersign := func(userSig *v1.Signature, interp *v1.Interpretation) *v1.Signature {
		at := timestamppb.New(userSig.GetTime().AsTime().Add(time.Second))
		challenge, err := signing.CountersignChallenge(userSig, interp, instID, at)
		if err != nil {
			t.Fatal(err)
		}
		a, err := signing.Assert(inst, challenge, signing.AuthenticatorData(testMemberRPID, signing.FlagUP), signing.ClientData{Type: signing.TypeCountersign})
		if err != nil {
			t.Fatal(err)
		}
		return &v1.Signature{KeyId: instID, Time: at, Assertion: a}
	}
	const authorID = "user:01a27548-4400-74f8-996d-a763b7a969b1"
	stored := func(id string, content *v1.ProtocolRegistration, signedAt time.Time) *v1.ProtocolRegistrationSigned {
		interp, sig := sign(content, timestamppb.New(signedAt))
		return &v1.ProtocolRegistrationSigned{
			Id:                     id,
			Recorded:               timestamppb.New(sig.GetTime().AsTime().Add(time.Second)),
			Content:                content,
			Interpretation:         interp,
			UserSignature:          sig,
			InstitutionalSignature: countersign(sig, interp),
			AuthorId:               authorID,
		}
	}
	first := stored("preg:01a27548-4400-7b61-a3d2-5e9c0f47b18e", registrationOf(t, draft), time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC))
	second := stored("preg:01a27548-4400-7c0d-9f58-1b6e2a83d470", registrationOf(t, editedDraft(draft)), time.Date(2026, 12, 14, 17, 0, 0, 0, time.UTC))
	request := &v1.ProtocolRegistrationCreateRequest{
		TopicId:        first.GetContent().GetTopicId(),
		ProtocolId:     first.GetContent().GetProtocolId(),
		Content:        first.GetContent(),
		Interpretation: first.GetInterpretation(),
		UserSignature:  first.GetUserSignature(),
	}
	for name, m := range map[string]proto.Message{
		"ProtocolRegistrationCreateRequest": request,
		"ProtocolRegistrationSigned":        first,
		"ProtocolRegistrationList":          &v1.ProtocolRegistrationList{Items: []*v1.ProtocolRegistrationSigned{first, second}},
	} {
		raw, err := contract.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		var compact, out bytes.Buffer
		if err := json.Compact(&compact, raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
			t.Fatal(err)
		}
		out.WriteByte('\n')
		if err := os.WriteFile("testdata/protocol/"+name+".json", out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A registration's digest is signing.Leaf of the draft it names, its signatures
// verify under the member's key and the institution's, its ids are the draft's,
// and the digest moves with an edit, so registering again adds a registration
// naming the edited draft.
func TestProtocolRegistration_Examples(t *testing.T) {
	draft := new(v1.Protocol)
	loadProtocol(t, "Protocol", draft)
	signed := new(v1.ProtocolRegistrationSigned)
	loadProtocol(t, "ProtocolRegistrationSigned", signed)
	request := new(v1.ProtocolRegistrationCreateRequest)
	loadProtocol(t, "ProtocolRegistrationCreateRequest", request)
	list := new(v1.ProtocolRegistrationList)
	loadProtocol(t, "ProtocolRegistrationList", list)

	if !proto.Equal(signed.GetContent(), registrationOf(t, draft)) {
		t.Errorf("the registration's content is %v, want the digest and ids of Protocol.json: %v", signed.GetContent(), registrationOf(t, draft))
	}
	member := testMemberKey(t)
	policy := signing.ParticipantPolicy(testMemberOrigin)
	inst := testInstitutionKey(t)
	verify := func(name string, r *v1.ProtocolRegistrationSigned) {
		t.Helper()
		if store.FormOf(r) != v1.Form_Anchored {
			t.Errorf("%s is %v, want Anchored", name, store.FormOf(r))
		}
		if _, err := store.ParseID(store.ProtocolRegistrationID, r.GetId()); err != nil {
			t.Errorf("%s's id: %v", name, err)
		}
		if err := signing.VerifyUser(&member.PublicKey, r.GetContent(), r.GetInterpretation(), r.GetUserSignature(), policy); err != nil {
			t.Errorf("%s's user signature does not verify: %v", name, err)
		}
		if err := signing.VerifyCountersign(&inst.PublicKey, r.GetUserSignature(), r.GetInterpretation(), r.GetInstitutionalSignature(), signing.InstitutionPolicy()); err != nil {
			t.Errorf("%s's institutional signature does not verify: %v", name, err)
		}
	}
	verify("ProtocolRegistrationSigned.json", signed)
	if err := signing.VerifyUser(&member.PublicKey, request.GetContent(), request.GetInterpretation(), request.GetUserSignature(), policy); err != nil {
		t.Errorf("the request's user signature does not verify: %v", err)
	}
	if request.GetTopicId() != request.GetContent().GetTopicId() || request.GetProtocolId() != request.GetContent().GetProtocolId() {
		t.Errorf("the request's path ids %q, %q differ from its content's", request.GetTopicId(), request.GetProtocolId())
	}
	if !proto.Equal(request.GetContent(), signed.GetContent()) || !proto.Equal(request.GetUserSignature(), signed.GetUserSignature()) {
		t.Errorf("the stored registration is not the request's content and signature")
	}

	items := list.GetItems()
	if len(items) != 2 {
		t.Fatalf("ProtocolRegistrationList holds %d registrations, want the first and a re-registration", len(items))
	}
	for i, item := range items {
		verify(fmt.Sprintf("list item %d", i), item)
	}
	if !proto.Equal(items[0], signed) {
		t.Errorf("the list's first registration is not ProtocolRegistrationSigned.json")
	}
	if !proto.Equal(items[1].GetContent(), registrationOf(t, editedDraft(draft))) {
		t.Errorf("the list's second registration is %v, want the edited draft's digest", items[1].GetContent())
	}
	if items[0].GetContent().GetProtocolSha256() == items[1].GetContent().GetProtocolSha256() {
		t.Errorf("an edit left the draft's digest unchanged")
	}
	if !items[0].GetRecorded().AsTime().Before(items[1].GetRecorded().AsTime()) {
		t.Errorf("the list is not oldest first")
	}
}

// A draft's digest is the lowercase hex SHA-256 of its canonical JSON, written
// "sha256:" first, as a seal's entries are.
func TestProtocolRegistration_DigestForm(t *testing.T) {
	signed := new(v1.ProtocolRegistrationSigned)
	loadProtocol(t, "ProtocolRegistrationSigned", signed)
	got := signed.GetContent().GetProtocolSha256()
	rest, ok := strings.CutPrefix(got, "sha256:")
	if _, err := hex.DecodeString(rest); !ok || err != nil || len(rest) != 64 || rest != strings.ToLower(rest) {
		t.Errorf("protocol_sha256 = %q, want \"sha256:\" and 64 lowercase hex characters", got)
	}
}
