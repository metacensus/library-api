package contract_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/metacensus/library-api/go/server/routes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

// The schema half of the signing chain (see README.md); the runtime half is
// go/signing and ts/src/signing.ts.

// signatureType is the one message a signature may be; routegen names it too
// (model.SignatureType) and the two have to agree. Both layers use it — the
// participant's user_signature and the institution's countersignature are the
// same shape.
const (
	signatureType  = "metacensus.v1.Signature"
	contentField   = "content"
	signatureField = "userSignature"
)

// unsignedWrites lists routes that write but carry no signature, each with
// its reason; TestEveryWriteCarriesASignature fails if either side drifts.
var unsignedWrites = map[string]string{
	"POST /metacensus/api/v1/login-challenge":                                             "moves no content; it mints a challenge for one login",
	"POST /metacensus/api/v1/login":                                                       "moves no content; its assertion signs a login challenge, which is no record's digest",
	"POST /metacensus/api/v1/refresh":                                                     "moves no content; it exchanges a refresh token for a fresh access token",
	"POST /metacensus/api/v1/logout":                                                      "moves no content; it surrenders a token",
	"POST /metacensus/api/v1/publication/{publicationId}/version":                         "moves no content a member authors: a version is named by its stage and identifiers, unsigned and correctable like its Publication, and MetaCensus seals the PublicationFile that copies it",
	"POST /metacensus/api/v1/publication":                                                 "moves no content a member authors: the server fills the publication in from the provider, and a topic takes it up as an unsigned Paper",
	"POST /metacensus/api/v1/topic/{topicId}/paper":                                       "a paper is Unsigned (library-api#410): a member takes a publication up for a topic and nobody signs it, so an import prompts no passkey",
	"POST /metacensus/api/v1/publication-version/{publicationVersionId}/file":             "a file is Sealed (library-api#410): a member uploads the bytes, and the server hashes them and seals the record",
	"POST /metacensus/api/v1/topic/{topicId}/protocol":                                    "the draft is Unsigned: a topic's member writes it, and nobody signs it; its registration is the signed write",
	"POST /metacensus/api/v1/topic/{topicId}/protocol/{protocolId}":                       "as creating a protocol",
	"POST /metacensus/api/v1/topic/{topicId}/question/{questionId}/hold":                  "a hold is Unsigned until the review's forms are decided: a member claims or leaves a question, and nobody signs it",
	"POST /metacensus/api/v1/topic/{topicId}/question/{questionId}/answer":                "as a hold: a member's answer to one criterion",
	"POST /metacensus/api/v1/topic/{topicId}/question/{questionId}/grade":                 "as a hold: a member's overall answer, and its submission",
	"POST /metacensus/api/v1/topic/{topicId}/analysis-spec":                               "an analysis spec is Unsigned (library-api#280): a member or the agent acting for them revises it, and nobody signs it",
	"POST /metacensus/api/v1/topic/{topicId}/analysis-spec/{analysisSpecId}":              "as creating a spec",
	"POST /metacensus/api/v1/topic/{topicId}/analysis-spec/{analysisSpecId}/confirmation": "as a spec: a member's confirmation of one revision",
	"POST /metacensus/api/v1/topic/{topicId}/analysis":                                    "an analysis is Unsigned (library-api#280): a member starts it, and nobody signs it",
	"POST /metacensus/api/v1/topic/{topicId}/analysis/{analysisId}":                       "as starting one: the worker's findings or failure",
	"POST /metacensus/api/v1/topic/{topicId}/analysis-spec/{analysisSpecId}/message":      "a message is Unsigned and not evidence (library-api#280): a member's words to the spec's agent, and nobody signs them",
	"POST /metacensus/api/v1/topic/{topicId}/analysis-spec/{analysisSpecId}/reply":        "as a message: the agent's reply, posted by the worker bound to the spec's session",
	"POST /metacensus/api/v1/topic/{topicId}/run":                                         "a run is Sealed (library-api#375): a member records the engine's finished output, and the server seals it when the run-wide review set lands",
	"POST /metacensus/api/v1/topic/{topicId}/run/{runId}/result":                          "as recording a run: one paper's result, written once by the run's recorder",
	"POST /metacensus/api/v1/topic/{topicId}/run/{runId}/vocabulary":                      "as recording a run: one of its vocabularies",
	"POST /metacensus/api/v1/topic/{topicId}/run/{runId}/review-set":                      "as recording a run: its review set, the run-wide one sealing the run",
	"POST /metacensus/api/v1/device-link":                                                 "moves no content; a device with no key opens a link naming its new key, unsigned, kept 10 minutes, and it opens no session",
	"POST /metacensus/api/v1/device-link/{deviceLinkId}/claim":                            "moves no content; the caller claims a Pending link for their account, and the account's key signs the CreateKey that follows",
	"POST /metacensus/api/v1/device-link/{deviceLinkId}/possession":                       "relays CreateKey's possession for the approver to copy: EnrollKey verifies it again, the store checks it only so that garbage cannot wedge the link, and nothing keeps it beyond the link",
	"POST /metacensus/api/v1/key-request":                                                 "moves no content; the possession is relayed for the approver's CreateKey, which verifies it again",
	"POST /metacensus/api/v1/key-request/{keyRequestId}/session":                          "moves no content; it trades an approved request for a session, as Login does",
	"POST /metacensus/api/v1/topic/{topicId}/run/{runId}/judgment":                        "a judgment is Unsigned and records its actor (library-api#232)",
	"POST /metacensus/api/v1/topic/{topicId}/run/{runId}/approved-run":                    "an approved run is Unsigned and records its actor: a member saves the version of a run they stand behind, and each removal carries its Confirmed act",
	"POST /metacensus/api/v1/topic/{topicId}/run/{runId}/message":                         "a message is Unsigned and not evidence: a member's words to the run's agent, and nobody signs them",
	"POST /metacensus/api/v1/topic/{topicId}/run/{runId}/reply":                           "as a message: the agent's reply, posted by the worker the service bound",
	"POST /metacensus/api/v1/topic/{topicId}/paper-filter":                                "a paper filter is Unsigned and records its actor: a member saves a filter over a run's approved papers, and nobody signs it",
	"POST /metacensus/api/v1/topic/{topicId}/paper-filter/{paperFilterId}":                "as creating a paper filter",
	"POST /metacensus/api/v1/topic/{topicId}/paper-filter-preview":                        "moves no content; it stores nothing and answers the filter a save would store",
	"POST /metacensus/api/v1/topic/{topicId}/question/{questionId}/paper-filter":          "as a hold: a member moves the question onto a paper filter revision",
}

// TestEveryWriteCarriesASignature: a login token says who is connected, not
// who authored a record, so every write carries content and a signature over
// it unless listed in unsignedWrites.
func TestEveryWriteCarriesASignature(t *testing.T) {
	got := map[string]bool{}
	for _, r := range routes.Routes {
		// Every method but GET, not every route with a body: Logout writes
		// entirely via the path and carries nothing to sign.
		if r.Method == "GET" {
			continue
		}
		if !r.Signed {
			got[r.Method+" "+fullPath(r)] = true
		}
	}

	for _, key := range slices.Sorted(maps.Keys(got)) {
		if _, ok := unsignedWrites[key]; !ok {
			t.Errorf("%s writes without a signature. A session token says who is "+
				"connected; only a signature says who authored the record. Give the "+
				"request a `content` message and a `%s` over it — or add it to "+
				"unsignedWrites with the reason it moves no content.", key, signatureType)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(unsignedWrites)) {
		if !got[key] {
			t.Errorf("%s is listed as an unsigned write and is not one any more; "+
				"strike it off unsignedWrites.", key)
		}
	}
}

// sealType is the one message whose content only the institution signs, as
// `institutionalSignature`: a run's seal, written by the server and never
// posted.
const sealType = "metacensus.v1.Seal"

// Holds, at read time, the shape routegen's describeSigned refuses to generate.
func TestSignedRoutesPairContentAndSignature(t *testing.T) {
	forEachContractMessage(t, func(md protoreflect.MessageDescriptor) {
		fields := md.Fields()
		content := fields.ByJSONName(contentField)
		sig := fields.ByJSONName(signatureField)
		if md.FullName() == sealType {
			if content == nil || sig != nil || fields.ByJSONName("institutionalSignature") == nil {
				t.Errorf("%s carries content and the institution's signature over it, and no %s",
					md.FullName(), signatureField)
			}
			return
		}
		switch {
		case content == nil && sig == nil:
			return
		case content == nil:
			t.Errorf("%s carries %s and no %s: a signature over nothing attests to nothing",
				md.FullName(), signatureField, contentField)
			return
		case sig == nil:
			t.Errorf("%s carries %s and no %s: content nobody signed is what the "+
				"signing chain exists to remove", md.FullName(), contentField, signatureField)
			return
		}
		if got := string(sig.Message().FullName()); got != signatureType {
			t.Errorf("%s.%s is a %s, want %s", md.FullName(), signatureField, got, signatureType)
		}
	})
}

// Keeps the schema to the numbers JCS (RFC 8785) can carry across Go and
// TypeScript identically — see go/signing/jcs.go's writeNumber and README.md
// ("The digest").
func TestNoWideNumbersCrossJCS(t *testing.T) {
	wide := map[protoreflect.Kind]bool{
		protoreflect.Int64Kind: true, protoreflect.Sint64Kind: true, protoreflect.Sfixed64Kind: true,
		protoreflect.Uint64Kind: true, protoreflect.Fixed64Kind: true,
		protoreflect.FloatKind: true, protoreflect.DoubleKind: true,
	}
	forEachContractMessage(t, func(md protoreflect.MessageDescriptor) {
		fields := md.Fields()
		for i := 0; i < fields.Len(); i++ {
			fd := fields.Get(i)
			if wide[fd.Kind()] {
				t.Errorf("%s.%s is %s. The signing digest is JCS (RFC 8785) over this "+
					"schema, and JCS numbers are ECMAScript numbers; a 64-bit integer or "+
					"a float is where a Go and a TypeScript canonicaliser stop agreeing. "+
					"Use int32/uint32, or a string.", md.FullName(), fd.Name(), fd.Kind())
			}
		}
	})
}

// A `*Content` message may hold no singular message field: protojson omits an
// absent one rather than defaulting it, which would be a digest ambiguity a
// signer and verifier could disagree about. Repeated/map fields are exempt
// (EmitDefaultValues always gives `[]`/`{}`). Signature.time is the one such
// field the digest depends on, made required instead to remove the ambiguity.
func TestContentHasNoSingularMessageFields(t *testing.T) {
	forEachContractMessage(t, func(md protoreflect.MessageDescriptor) {
		if !strings.HasSuffix(string(md.Name()), "Content") {
			return
		}
		fields := md.Fields()
		for i := 0; i < fields.Len(); i++ {
			fd := fields.Get(i)
			if fd.IsList() || fd.IsMap() {
				continue
			}
			if fd.Kind() == protoreflect.MessageKind || fd.Kind() == protoreflect.GroupKind {
				t.Errorf("%s.%s is a singular message. Inside signed content that is a "+
					"presence case the canonical form carries and no reader can see: an "+
					"absent message is a missing key, so a signer and a verifier can "+
					"disagree about the document without either being wrong.",
					md.FullName(), fd.Name())
			}
		}
	})
}

// Every stored signed record reserves the field just past its last signature,
// so the next signature layer is a pure field addition the wire already
// protects. See README.md ("The signing chain").
func TestSignedRecordsReserveTheNextField(t *testing.T) {
	forEachContractMessage(t, func(md protoreflect.MessageDescriptor) {
		fields := md.Fields()
		var last protoreflect.FieldNumber
		for i := 0; i < fields.Len(); i++ {
			fd := fields.Get(i)
			if fd.Message() != nil && fd.Message().FullName() == signatureType && fd.Number() > last {
				last = fd.Number()
			}
		}
		// Requests carry a signature too but are never stored.
		if last == 0 || strings.HasSuffix(string(md.Name()), "Request") {
			return
		}
		want := last + 1
		ranges := md.ReservedRanges()
		for i := 0; i < ranges.Len(); i++ {
			if r := ranges.Get(i); want >= r[0] && want < r[1] {
				return
			}
		}
		t.Errorf("%s stores a signature but does not `reserved %d;`. That number is "+
			"the home the next signature layer will need, held open on the wire, and a "+
			"comment saying so is found by the next reader rather than by protoc.",
			md.FullName(), want)
	})
}

// serverOwnedFields are the fields the server writes onto a stored record;
// posted content that declared one would be a value the client signs and the
// server then has to overwrite or trust.
var serverOwnedFields = []string{"id", "recorded", "authorId"}

func serverOwnedIn(content protoreflect.MessageDescriptor) []string {
	var owned []string
	for _, name := range serverOwnedFields {
		if content.Fields().ByJSONName(name) != nil {
			owned = append(owned, name)
		}
	}
	return owned
}

func TestServerOwnedIn(t *testing.T) {
	for _, tt := range []struct {
		name   string
		fields []string
		want   []string
	}{
		{"error - id", []string{"id"}, []string{"id"}},
		{"error - recorded", []string{"name", "recorded"}, []string{"recorded"}},
		{"error - authorId", []string{"author_id"}, []string{"authorId"}},
		{"error - both in rule order", []string{"recorded", "id"}, []string{"id", "recorded"}},
		{"success - empty", nil, nil},
		{"success - ordinary content", []string{"name", "description"}, nil},
		{"success - similar names", []string{"topic_id", "recorded_at"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := serverOwnedIn(messageOf(t, tt.fields...)); !slices.Equal(got, tt.want) {
				t.Errorf("serverOwnedIn(%q) = %q, want %q", tt.fields, got, tt.want)
			}
		})
	}
}

// messageOf compiles a throwaway message of string fields, so a check can be
// shown a shape the contract does not hold.
func messageOf(t *testing.T, fields ...string) protoreflect.MessageDescriptor {
	t.Helper()
	var fds []*descriptorpb.FieldDescriptorProto
	for i, name := range fields {
		fds = append(fds, &descriptorpb.FieldDescriptorProto{
			Name:   proto.String(name),
			Number: proto.Int32(int32(i + 1)),
			Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
			Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
		})
	}
	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:        proto.String("contract_test/message_of.proto"),
		Package:     proto.String("contract_test"),
		Syntax:      proto.String("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{{Name: proto.String("Content"), Field: fds}},
	}, new(protoregistry.Files))
	if err != nil {
		t.Fatal(err)
	}
	return fd.Messages().Get(0)
}

// The object a client posts never declares a field the server owns.
func TestContentHasNoServerOwnedFields(t *testing.T) {
	checked := 0
	for _, r := range routes.Routes {
		if r.Method == "GET" {
			continue
		}
		content := requestMessage(t, r).Fields().ByJSONName(contentField)
		if content == nil || content.Message() == nil {
			continue
		}
		checked++
		for _, name := range serverOwnedIn(content.Message()) {
			t.Errorf("%s %s posts %s, which declares %q. The server owns that "+
				"field: it belongs on %sSigned, beside the signature, not in the "+
				"content the client signs.", r.Method, fullPath(r),
				content.Message().FullName(), name, content.Message().Name())
		}
	}
	if checked == 0 {
		t.Fatal("no write route posts a content message")
	}
}

// signedRecordsWithoutAnAuthor lists the records carrying a user signature that
// need no `authorId`, each with its reason.
var signedRecordsWithoutAnAuthor = map[protoreflect.FullName]string{
	"metacensus.v1.VoteSigned":          "its content names its voter, `Vote.user_id`, which the store holds to the signer",
	"metacensus.v1.KeySigned":           "its content names the account it enrols a key for, `Key.user_id`",
	"metacensus.v1.KeyRevocationSigned": "its content names the account whose keys end, `KeyRevocation.user_id`",
	"metacensus.v1.UserSigned":          "it is the signer's own user record, so its `id` is the signer",
}

// Every record a route answers with that carries a `userSignature` names its
// signer: `authorId`, set by the server to the owner the signature's key
// resolves to, outside every signature, unless its content names them.
func TestSignedRecordsNameTheirSigner(t *testing.T) {
	seen := map[protoreflect.FullName]bool{}
	for _, r := range routes.Routes {
		md, ok := recordOf(t, r)
		if !ok || seen[md.FullName()] || md.Fields().ByJSONName(signatureField) == nil {
			continue
		}
		seen[md.FullName()] = true
		_, exempt := signedRecordsWithoutAnAuthor[md.FullName()]
		switch has := md.Fields().ByJSONName("authorId") != nil; {
		case !has && !exempt:
			t.Errorf("%s carries a %s and no authorId. The server sets it to the owner "+
				"the signature's key resolves to, so a reader can ask whose keys to check "+
				"the signature against; or add it to signedRecordsWithoutAnAuthor with the "+
				"reason its content names the signer.", md.FullName(), signatureField)
		case has && exempt:
			t.Errorf("%s is listed in signedRecordsWithoutAnAuthor and carries an authorId; strike it off.", md.FullName())
		}
	}
	for _, name := range slices.Sorted(maps.Keys(signedRecordsWithoutAnAuthor)) {
		if !seen[name] {
			t.Errorf("%s is listed in signedRecordsWithoutAnAuthor and no route answers with a signed record of it; strike it off.", name)
		}
	}
}
