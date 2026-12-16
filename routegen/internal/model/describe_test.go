package model

import (
	"strings"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

// What describe refuses, as a list rather than as a memory. The rpcs are
// synthetic; the request and response messages are the real metacensus.v1
// ones, since describe reads Go type names off the generated structs and a
// made-up message has none.
func TestDescribeRejects(t *testing.T) {
	for _, tc := range []struct {
		name  string
		rpc   *descriptorpb.MethodDescriptorProto
		wants string
	}{
		{
			name:  "no http option",
			rpc:   rpc("NoOption", "TopicGetRequest", "Topic", nil),
			wants: "no google.api.http option",
		},
		{
			name: "additional bindings",
			rpc: rpc("Extra", "TopicGetRequest", "Topic", &annotations.HttpRule{
				Pattern:            &annotations.HttpRule_Get{Get: "/topic/{topic_id}"},
				AdditionalBindings: []*annotations.HttpRule{{Pattern: &annotations.HttpRule_Get{Get: "/t/{topic_id}"}}},
			}),
			wants: "additional_bindings",
		},
		{
			name: "unsupported http pattern",
			rpc: rpc("Custom", "TopicGetRequest", "Topic", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Custom{Custom: &annotations.CustomHttpPattern{Kind: "OPTIONS", Path: "/topic"}},
			}),
			wants: "unsupported http pattern",
		},
		{
			name: "unterminated path parameter",
			rpc: rpc("Unterminated", "TopicGetRequest", "Topic", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Get{Get: "/topic/{topic_id"},
			}),
			wants: "unterminated path parameter",
		},
		{
			// google.api.http's multi-segment wildcard; every renderer
			// narrows it to one segment silently.
			name: "multi-segment path pattern",
			rpc: rpc("Wildcard", "TopicGetRequest", "Topic", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Get{Get: "/topic/{topic_id=**}"},
			}),
			wants: "segment pattern",
		},
		{
			name: "single-segment path pattern",
			rpc: rpc("Star", "TopicGetRequest", "Topic", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Get{Get: "/topic/{topic_id=*}"},
			}),
			wants: "segment pattern",
		},
		{
			// net/http's ServeMux panics on a duplicate wildcard name.
			name: "path parameter twice",
			rpc: rpc("Twice", "TopicGetRequest", "Topic", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Get{Get: "/topic/{topic_id}/x/{topic_id}"},
			}),
			wants: "appears twice",
		},
		{
			name: "path parameter is not a field",
			rpc: rpc("Unknown", "TopicGetRequest", "Topic", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Get{Get: "/topic/{nope}"},
			}),
			wants: "is not a field of",
		},
		{
			// `content` really is a field of TopicCreateRequest, so this hits
			// the named-body rejection, not the missing-field one below.
			name: "body names a field",
			rpc: rpc("NamedBody", "TopicCreateRequest", "Topic", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Post{Post: "/topic"},
				Body:    "content",
			}),
			wants: `only body: "*" or no body is supported`,
		},
		{
			name: "body is not a field",
			rpc: rpc("BogusBody", "TopicCreateRequest", "Topic", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Post{Post: "/topic"},
				Body:    "nope",
			}),
			wants: "is not a field of",
		},
		{
			// PropCitation.start is uint32; path segments are strings.
			name: "non-string path parameter",
			rpc: rpc("NotAString", "PropCitation", "Topic", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Get{Get: "/x/{start}"},
			}),
			wants: "not a singular string",
		},
		{
			// Vote.citations is repeated PropCitation: a message-typed
			// field the query string cannot carry.
			name: "message-typed query parameter",
			rpc: rpc("MessageQuery", "Vote", "TopicSigned", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Get{Get: "/x/{topic_id}"},
			}),
			wants: "only scalar query fields are supported",
		},

		{
			// SignUpRequest.password is deliberately outside content (a
			// password must never be in a signed document), so binding it
			// from the path hits the missing-from-content rejection.
			name: "path parameter absent from signed content",
			rpc: rpc("PathOutsideContent", "SignUpRequest", "Session", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Post{Post: "/signup/{password}"},
				Body:    "*",
			}),
			wants: "does not carry it",
		},
		{
			name: "bytes over POST",
			rpc: rpc("BytesOverPost", "PublicationFileGetRequest", "."+HttpBody, &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Post{Post: "/publication/{publication_id}/file/{publication_file_id}"},
				Body:    "*",
			}),
			wants: "served over GET without a body",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			md := method(t, tc.rpc)
			r, err := describe(testPkg, md)
			if err == nil {
				t.Fatalf("accepted, as %+v", r)
			}
			if !strings.Contains(err.Error(), tc.wants) {
				t.Errorf("error %q does not mention %q", err, tc.wants)
			}
			if !strings.Contains(err.Error(), string(md.Name())) {
				t.Errorf("error %q does not name the rpc", err)
			}
		})
	}
}

// The shapes describe accepts, so the list above is a boundary rather than a
// blanket refusal.
func TestDescribeAccepts(t *testing.T) {
	for _, tc := range []struct {
		name          string
		rpc           *descriptorpb.MethodDescriptorProto
		path          string
		params        []string
		body          string
		signed        bool
		contentParams []string
		raw           bool
		bytesField    string
		form          string
	}{
		{
			name: "no path parameters, no body",
			rpc: rpc("List", "TopicListRequest", "TopicList", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Get{Get: "/topic"},
			}),
			path: "/topic", form: "Anchored",
		},
		{
			name: "snake_case parameter is rewritten to its json name",
			rpc: rpc("Get", "TopicGetRequest", "Topic", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Get{Get: "/topic/{topic_id}"},
			}),
			path: "/topic/{topicId}", params: []string{"topicId"},
		},
		{
			// Both path ids are repeated inside Vote, so this is also
			// the signed case.
			name: "two distinct parameters and a star body",
			rpc: rpc("SetVote", "VoteSetRequest", "VoteSigned", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Post{Post: "/topic/{topic_id}/prop/{prop_id}/vote"},
				Body:    "*",
			}),
			path:   "/topic/{topicId}/prop/{propId}/vote",
			params: []string{"topicId", "propId"}, body: "*",
			signed: true, contentParams: []string{"topicId", "propId"}, form: "Anchored",
		},
		{
			// A signed route need not bind anything from the path.
			name: "signed with no path parameters",
			rpc: rpc("SignUp", "SignUpRequest", "Session", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Post{Post: "/signup"},
				Body:    "*",
			}),
			// Session declares no form, so the route takes the form of
			// the one formed record holding User content.
			path: "/signup", body: "*", signed: true, form: "Anchored",
		},
		{
			// Session declares no form and nothing signs the request, so
			// no stored record is looked for.
			name: "unsigned with a formless response",
			rpc: rpc("Login", "LoginRequest", "Session", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Post{Post: "/login"},
				Body:    "*",
			}),
			path: "/login", body: "*",
		},
		{
			name: "bytes served over a bodiless GET",
			rpc: rpc("GetFile", "PublicationFileGetRequest", "."+HttpBody, &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Get{Get: "/publication/{publication_id}/file/{publication_file_id}"},
			}),
			path:   "/publication/{publicationId}/file/{publicationFileId}",
			params: []string{"publicationId", "publicationFileId"}, raw: true,
		},
		{
			name: "a file uploaded beside signed content",
			rpc: rpc("CreateFile", "PublicationFileCreateRequest", "PublicationFileSigned", &annotations.HttpRule{
				Pattern: &annotations.HttpRule_Post{Post: "/publication-version/{publication_version_id}/file"},
				Body:    "*",
			}),
			path:   "/publication-version/{publicationVersionId}/file",
			params: []string{"publicationVersionId"}, body: "*",
			signed: true, contentParams: []string{"publicationVersionId"}, bytesField: "Bytes", form: "Anchored",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := describe(testPkg, method(t, tc.rpc))
			if err != nil {
				t.Fatal(err)
			}
			if r.Path != tc.path {
				t.Errorf("path %q, want %q", r.Path, tc.path)
			}
			if strings.Join(r.Params, ",") != strings.Join(tc.params, ",") {
				t.Errorf("params %v, want %v", r.Params, tc.params)
			}
			if r.Body != tc.body {
				t.Errorf("body %q, want %q", r.Body, tc.body)
			}
			if r.Signed != tc.signed {
				t.Errorf("signed %v, want %v", r.Signed, tc.signed)
			}
			var got []string
			for _, cp := range r.ContentParams {
				got = append(got, cp.JSONName)
				if cp.PathGoField == "" || cp.ContentGoField == "" {
					t.Errorf("%q: Go fields %q / %q", cp.JSONName, cp.PathGoField, cp.ContentGoField)
				}
			}
			if strings.Join(got, ",") != strings.Join(tc.contentParams, ",") {
				t.Errorf("content params %v, want %v", got, tc.contentParams)
			}
			if r.Raw() != tc.raw {
				t.Errorf("raw %v, want %v", r.Raw(), tc.raw)
			}
			if r.BytesGoField != tc.bytesField {
				t.Errorf("bytes field %q, want %q", r.BytesGoField, tc.bytesField)
			}
			if r.Form != tc.form {
				t.Errorf("form %q, want %q", r.Form, tc.form)
			}
		})
	}
}

// No real message carries one signing field without the other, so these two
// shapes are synthesized. describeSigned is called directly since a
// synthetic message has no generated Go type and can't survive goTypeOf.
func TestDescribeSignedPairing(t *testing.T) {
	for _, tc := range []struct {
		name  string
		field *descriptorpb.FieldDescriptorProto
		wants string
	}{
		{
			name:  "signature without content",
			field: messageField(SignatureField, 1, "."+testPkg.Proto+".Signature"),
			wants: "a signature over nothing attests to nothing",
		},
		{
			name:  "content without signature",
			field: messageField(ContentField, 1, "."+testPkg.Proto+".Topic"),
			wants: "content nobody signed",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			md := messageWith(t, "Synthetic", tc.field)
			_, _, _, _, err := describeSigned(testPkg, md, goType{}, nil)
			if err == nil {
				t.Fatal("accepted")
			}
			if !strings.Contains(err.Error(), tc.wants) {
				t.Errorf("error %q does not mention %q", err, tc.wants)
			}
		})
	}
}

func messageField(name string, number int32, typeName string) *descriptorpb.FieldDescriptorProto {
	return &descriptorpb.FieldDescriptorProto{
		Name:     proto.String(name),
		Number:   proto.Int32(number),
		Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
		TypeName: proto.String(typeName),
	}
}

// messageWith compiles a throwaway file holding one message and returns its
// descriptor. Its dependencies are the real metacensus/v1 files, so a field
// may be typed from them even though the message itself exists only here.
func messageWith(t *testing.T, name string, fields ...*descriptorpb.FieldDescriptorProto) protoreflect.MessageDescriptor {
	t.Helper()

	fdp := &descriptorpb.FileDescriptorProto{
		Name:       proto.String("routegen/describe_test_messages.proto"),
		Package:    proto.String(testPkg.Proto),
		Syntax:     proto.String("proto3"),
		Dependency: contractDeps(),
		MessageType: []*descriptorpb.DescriptorProto{{
			Name:  proto.String(name),
			Field: fields,
		}},
	}
	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatalf("building the synthetic message: %v", err)
	}
	return fd.Messages().Get(0)
}

// contractDeps is every registered file of the contract package under test,
// which is what lets a synthetic file name the real messages.
func contractDeps() []string {
	var deps []string
	protoregistry.GlobalFiles.RangeFiles(func(fd protoreflect.FileDescriptor) bool {
		if string(fd.Package()) == testPkg.Proto {
			deps = append(deps, fd.Path())
		}
		return true
	})
	return deps
}

// testPkg is looked up by name, not position, so reordering Packages does
// not silently change what this file tests.
var testPkg = packageNamed("metacensus.v1")

func packageNamed(proto string) Package {
	for _, pkg := range Packages {
		if pkg.Proto == proto {
			return pkg
		}
	}
	panic("no contract package " + proto)
}

// rpc builds one synthetic method over real metacensus.v1 messages, or a
// response named in full from its leading dot. rule nil means no
// google.api.http option at all.
func rpc(name, in, out string, rule *annotations.HttpRule) *descriptorpb.MethodDescriptorProto {
	if !strings.HasPrefix(out, ".") {
		out = "." + testPkg.Proto + "." + out
	}
	m := &descriptorpb.MethodDescriptorProto{
		Name:       proto.String(name),
		InputType:  proto.String("." + testPkg.Proto + "." + in),
		OutputType: proto.String(out),
	}
	if rule != nil {
		m.Options = &descriptorpb.MethodOptions{}
		proto.SetExtension(m.Options, annotations.E_Http, rule)
	}
	return m
}

// method compiles a throwaway file holding one service and returns its
// single method, so md.Input() and md.Output() resolve to the same real
// descriptors Walk and goTypeOf use.
func method(t *testing.T, m *descriptorpb.MethodDescriptorProto) protoreflect.MethodDescriptor {
	t.Helper()

	fdp := &descriptorpb.FileDescriptorProto{
		Name:       proto.String("routegen/describe_test.proto"),
		Package:    proto.String(testPkg.Proto),
		Syntax:     proto.String("proto3"),
		Dependency: append(contractDeps(), "google/api/httpbody.proto"),
		Service: []*descriptorpb.ServiceDescriptorProto{{
			Name:   proto.String("DescribeTestRoutes"),
			Method: []*descriptorpb.MethodDescriptorProto{m},
		}},
	}

	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatalf("building the synthetic file: %v", err)
	}
	return fd.Services().Get(0).Methods().Get(0)
}

// No contract message carries a file without signed content, so the refusal
// is held on its own.
func TestRefuseUnsignedUpload(t *testing.T) {
	if err := refuseUnsignedUpload("Bytes", false); err == nil || !strings.Contains(err.Error(), "signed write") {
		t.Errorf("an unsigned upload: error %v, want a refusal naming the signed write", err)
	}
	for _, tc := range []struct {
		field  string
		signed bool
	}{{"Bytes", true}, {"", false}, {"", true}} {
		if err := refuseUnsignedUpload(tc.field, tc.signed); err != nil {
			t.Errorf("field %q signed %v: %v", tc.field, tc.signed, err)
		}
	}
}

// A signed write's form is the form of the one formed record holding its
// content's type as its own content; none or several leave it empty.
func TestStoredForm(t *testing.T) {
	formed := func(name, content string, form v1.Form_Kind) *descriptorpb.DescriptorProto {
		opts := &descriptorpb.MessageOptions{}
		proto.SetExtension(opts, v1.E_Form, form)
		return &descriptorpb.DescriptorProto{
			Name:    proto.String(name),
			Field:   []*descriptorpb.FieldDescriptorProto{messageField(ContentField, 1, "."+testPkg.Proto+"."+content)},
			Options: opts,
		}
	}
	unformed := formed("Plain", "Topic", v1.Form_Unspecified)
	fdp := &descriptorpb.FileDescriptorProto{
		Name:       proto.String("routegen/stored_form_test.proto"),
		Package:    proto.String(testPkg.Proto),
		Syntax:     proto.String("proto3"),
		Dependency: contractDeps(),
		MessageType: []*descriptorpb.DescriptorProto{
			formed("OneOfTopic", "Topic", v1.Form_Anchored),
			formed("TwoOfTopic", "Topic", v1.Form_Signed),
			formed("OnlyOfProp", "Prop", v1.Form_Unsigned),
			unformed,
		},
	}
	fd, err := protodesc.NewFile(fdp, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	var messages []protoreflect.MessageDescriptor
	for i := 0; i < fd.Messages().Len(); i++ {
		messages = append(messages, fd.Messages().Get(i))
	}
	content := func(name string) protoreflect.MessageDescriptor {
		md, err := protoregistry.GlobalFiles.FindDescriptorByName(protoreflect.FullName(testPkg.Proto + "." + name))
		if err != nil {
			t.Fatal(err)
		}
		return md.(protoreflect.MessageDescriptor)
	}
	for _, tc := range []struct{ name, content, want string }{
		{"one match", "Prop", "Unsigned"},
		{"no match", "User", ""},
		{"two matches", "Topic", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := storedForm(content(tc.content), messages); got != tc.want {
				t.Errorf("form %q, want %q", got, tc.want)
			}
		})
	}
}
