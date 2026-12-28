package server

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	contract "github.com/metacensus/library-api/go/contract"
	"github.com/metacensus/library-api/go/kit"
	"github.com/metacensus/library-api/go/server/routes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// readBody reads the whole body under max, the route's cap. It is the only
// place the body is read — signatures are checked over the decoded message,
// not the raw bytes (see runtime.go) — and Content-Type is never inspected.
func (rt *Runtime) readBody(w http.ResponseWriter, r *http.Request, max int64) ([]byte, error) {
	raw, err := kit.ReadAll(http.MaxBytesReader(w, r.Body, max), max)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return nil, Errorf(http.StatusRequestEntityTooLarge, routes.CodeBodyTooLarge,
				"request body exceeds %d bytes", tooLarge.Limit)
		}
		return nil, &Error{Status: http.StatusBadRequest, Code: routes.CodeBodyUnreadable,
			Message: "could not read request body", Err: err}
	}
	return raw, nil
}

// checkFile holds an uploaded file to the cap; the body's cap admits a little
// more, the rest of the request's share.
func (rt *Runtime) checkFile(file []byte) error {
	if int64(len(file)) > rt.FileLimit() {
		return Errorf(http.StatusRequestEntityTooLarge, routes.CodeFileTooLarge,
			"file exceeds %d bytes", rt.FileLimit())
	}
	return nil
}

// decodeBody parses the body with the contract's UnmarshalOptions: unknown
// fields are a 400.
//
// Unlike elsewhere, the decoder's own error text crosses the wire here — a
// parse failure is unreadable without the offending token, so this
// deliberately echoes caller-supplied field names back.
func (rt *Runtime) decodeBody(raw []byte, m proto.Message) error {
	if err := contract.UnmarshalOptions.Unmarshal(raw, m); err != nil {
		return &Error{Status: http.StatusBadRequest, Code: routes.CodeBodyInvalid,
			Message: "request body is not valid " + string(m.ProtoReflect().Descriptor().Name()) + ": " + err.Error(),
			Err:     err}
	}
	return nil
}

// pathParam returns the path parameter named name. fromBody, if non-empty,
// is the value the body decode left in the same field — allowed to repeat
// the path-bound value but not to disagree with it. Path parameters win,
// since they're bound after the body.
func (rt *Runtime) pathParam(r *http.Request, name, fromBody string) (string, error) {
	v, err := rt.pathValue()(r, name)
	if err != nil {
		return "", err
	}
	if v == "" {
		// ServeMux never routes here without the segment; this guards a
		// pattern registered by hand.
		return "", Errorf(http.StatusBadRequest, routes.CodePathParamMissing, "path parameter %q is missing", name)
	}
	if fromBody != "" && fromBody != v {
		return "", Errorf(http.StatusBadRequest, routes.CodePathBodyConflict,
			"%q is %q in the path and %q in the body", name, v, fromBody)
	}
	return v, nil
}

func requireField[T any](v *T, jsonName string) error {
	if v != nil {
		return nil
	}
	return Errorf(http.StatusBadRequest, routes.CodeFieldMissing,
		"%q is required: this route carries signed content", jsonName)
}

// contentParam is a better error message, not a control: persistence keys the
// record off the signed content, so skipping this would file the record the
// signature describes, not the one the URL asked for — wrong, but not
// forgeable. Do not build anything on it that assumes otherwise.
func contentParam(jsonName, fromPath, fromContent string) error {
	if fromPath == fromContent {
		return nil
	}
	return Errorf(http.StatusBadRequest, routes.CodePathContentConflict,
		"%q is %q in the path and %q in the signed content", jsonName, fromPath, fromContent)
}

// bindQuery sets the named fields of m from the query string. Only fields in
// allowed are accepted, each at most once, matching the body's rejection of
// unknown fields; a route with no query field passes allowed as nil, so any
// query string on it is a 400 (this is what makes TestPaginationShape
// observable). Either spelling of a field name (topicId or topic_id) is
// accepted, matching protojson's body decoding.
func (rt *Runtime) bindQuery(r *http.Request, m proto.Message, allowed []string) error {
	msg := m.ProtoReflect()
	fields := msg.Descriptor().Fields()
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}
	seen := map[protoreflect.FieldNumber]string{}
	for key, values := range r.URL.Query() {
		fd := fields.ByJSONName(key)
		if fd == nil {
			fd = fields.ByTextName(key)
		}
		if fd == nil || !ok[fd.JSONName()] {
			return Errorf(http.StatusBadRequest, routes.CodeQueryUnknown, "unknown query parameter %q", key)
		}
		// Two spellings of one field would otherwise both bind, and the
		// winner would be map iteration order.
		if prev, dup := seen[fd.Number()]; dup {
			return Errorf(http.StatusBadRequest, routes.CodeQueryRepeated,
				"query parameter %q is the same field as %q", key, prev)
		}
		seen[fd.Number()] = key
		if fd.IsList() {
			list := msg.Mutable(fd).List()
			for _, s := range values {
				v, err := parseScalar(fd, s)
				if err != nil {
					return Errorf(http.StatusBadRequest, routes.CodeQueryInvalid, "query parameter %q: %v", key, err)
				}
				list.Append(v)
			}
			continue
		}
		if len(values) != 1 {
			return Errorf(http.StatusBadRequest, routes.CodeQueryRepeated, "query parameter %q given %d times", key, len(values))
		}
		v, err := parseScalar(fd, values[0])
		if err != nil {
			return Errorf(http.StatusBadRequest, routes.CodeQueryInvalid, "query parameter %q: %v", key, err)
		}
		msg.Set(fd, v)
	}
	return nil
}

func parseScalar(fd protoreflect.FieldDescriptor, s string) (protoreflect.Value, error) {
	switch fd.Kind() {
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(s), nil
	case protoreflect.BoolKind:
		b, err := strconv.ParseBool(s)
		return protoreflect.ValueOfBool(b), err
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		n, err := strconv.ParseInt(s, 10, 32)
		return protoreflect.ValueOfInt32(int32(n)), err
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		n, err := strconv.ParseInt(s, 10, 64)
		return protoreflect.ValueOfInt64(n), err
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		n, err := strconv.ParseUint(s, 10, 32)
		return protoreflect.ValueOfUint32(uint32(n)), err
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		n, err := strconv.ParseUint(s, 10, 64)
		return protoreflect.ValueOfUint64(n), err
	case protoreflect.FloatKind:
		f, err := strconv.ParseFloat(s, 32)
		return protoreflect.ValueOfFloat32(float32(f)), err
	case protoreflect.DoubleKind:
		f, err := strconv.ParseFloat(s, 64)
		return protoreflect.ValueOfFloat64(f), err
	case protoreflect.EnumKind:
		ev := fd.Enum().Values().ByName(protoreflect.Name(s))
		if ev == nil {
			return protoreflect.Value{}, fmt.Errorf("%q is not a value of %s", s, fd.Enum().FullName())
		}
		return protoreflect.ValueOfEnum(ev.Number()), nil
	default:
		return protoreflect.Value{}, fmt.Errorf("%s cannot travel in a query string", fd.Kind())
	}
}
