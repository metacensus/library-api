package viewgen

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/metacensus/library-api/go/contract"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// at is every example's time, and the time every example id was minted.
var at = time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)

// idKinds maps the resource an id field names to the kind go/store mints it
// under. A resource missing here mints under its own name.
var idKinds = map[string]store.IDKind{
	"user":        store.UserID,
	"member":      store.UserID,
	"topic":       store.TopicID,
	"prop":        store.PropID,
	"publication": store.PublicationID,
	"paper":       store.PaperID,
}

// strs is the placeholder for a string field, by `Message.field` and then by
// field; a field in neither shows as `<field>`.
var strs = map[string]string{
	"Topic.name":         "DPYD variants and fluoropyrimidine toxicity",
	"Topic.description":  "Which DPYD variants predict severe toxicity from 5-FU and capecitabine.",
	"Prop.description":   "Include the 2021 cohort: it reports DPYD*2A carriers separately.",
	"User.name":          "Ada Lovelace",
	"Publication.title":  "DPYD genotype-guided dosing of fluoropyrimidines",
	"email":              "ada@example.org",
	"country":            "GB",
	"password":           "correct horse battery staple",
	"token":              "at_3q2-7wEAAAA",
	"refresh_token":      "rt_JkQx1n0aAAAA",
	"status":             "ok",
	"term":               "DPYD fluoropyrimidine toxicity",
	"explanation":        "Its effect sizes are reported per variant.",
	"doi":                "10.1200/jco.21.01234",
	"pmid":               "34567890",
	"journal":            "Journal of Clinical Oncology",
	"published":          "2021 Mar 4",
	"abstract":           "A prospective study of genotype-guided fluoropyrimidine dosing.",
	"family":             "Henricks",
	"given":              "Linda M",
	"literal":            "",
	"orcid":              "0000-0002-1825-0097",
	"spec":               signing.Spec,
	"key_id":             opaque("key_id", 32),
	"public_key":         opaque("public_key", 91),
	"authenticator_data": opaque("authenticator_data", 37),
	"client_data_json":   opaque("client_data_json", 120),
	"signature":          opaque("signature", 71),
}

// unset names the fields an example leaves empty: removal is set only on a
// record whose content is gone, and each example holds its content.
var unset = map[string]bool{"removal": true}

// nums is the placeholder for a numeric field, by field; any other is 1.
var nums = map[string]int32{
	"expires_in": 900,
	"start":      112,
	"end":        187,
}

// example is one instance of the message, every field set, as the contract's
// JSON indented for reading.
func example(name protoreflect.FullName) ([]byte, error) {
	mt, err := protoregistry.GlobalTypes.FindMessageByName(name)
	if err != nil {
		return nil, err
	}
	m := mt.New()
	fill(m, map[protoreflect.FullName]bool{})
	wire, err := contract.Marshal(m.Interface())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	// protojson varies its whitespace on purpose; compacting first makes the
	// indented result byte-stable.
	var compact, out bytes.Buffer
	if err := json.Compact(&compact, wire); err != nil {
		return nil, err
	}
	if err := json.Indent(&out, compact.Bytes(), "", "  "); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// fill sets every field of m but those unset names, the first member of each
// oneof, and one element of each list and map. A message already on the path
// is left empty, so a recursive message ends.
func fill(m protoreflect.Message, path map[protoreflect.FullName]bool) {
	md := m.Descriptor()
	if md.FullName() == "google.protobuf.Timestamp" {
		m.Set(md.Fields().ByName("seconds"), protoreflect.ValueOfInt64(at.Unix()))
		return
	}
	path[md.FullName()] = true
	defer delete(path, md.FullName())

	fields := md.Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		o := fd.ContainingOneof()
		switch {
		case unset[string(fd.Name())],
			o != nil && o.Fields().Get(0) != fd,
			fd.Message() != nil && !fd.IsMap() && path[fd.Message().FullName()]:
			continue
		}
		switch {
		case fd.IsMap():
			m.Mutable(fd).Map().Set(value(m, fd.MapKey(), path).MapKey(), value(m, fd.MapValue(), path))
		case fd.IsList():
			m.Mutable(fd).List().Append(value(m, fd, path))
		default:
			m.Set(fd, value(m, fd, path))
		}
	}

	// A signed message's interpretation names the message its content holds.
	if content, interp := fields.ByName("content"), fields.ByName("interpretation"); content != nil && interp != nil && content.Message() != nil {
		im := m.Mutable(interp).Message()
		im.Set(im.Descriptor().Fields().ByName("content_type"), protoreflect.ValueOfString(string(content.Message().FullName())))
	}
}

// value is a placeholder for one field of owner, or one element of it.
func value(owner protoreflect.Message, fd protoreflect.FieldDescriptor, path map[protoreflect.FullName]bool) protoreflect.Value {
	name := string(fd.Name())
	switch fd.Kind() {
	case protoreflect.MessageKind, protoreflect.GroupKind:
		mt, err := protoregistry.GlobalTypes.FindMessageByName(fd.Message().FullName())
		if err != nil {
			panic(err) // every contract message is registered
		}
		m := mt.New()
		fill(m, path)
		return protoreflect.ValueOfMessage(m)
	case protoreflect.EnumKind:
		values := fd.Enum().Values()
		v := values.Get(0)
		if values.Len() > 1 {
			v = values.Get(1)
		}
		return protoreflect.ValueOfEnum(v.Number())
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(true)
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(str(owner.Descriptor(), name))
	case protoreflect.BytesKind:
		return protoreflect.ValueOfBytes([]byte(name))
	}
	// The contract's only numbers are 32-bit integers (TestNoWideNumbersCrossJCS).
	n, ok := nums[name]
	if !ok {
		n = 1
	}
	if fd.Kind() == protoreflect.Uint32Kind || fd.Kind() == protoreflect.Fixed32Kind {
		return protoreflect.ValueOfUint32(uint32(n))
	}
	return protoreflect.ValueOfInt32(n)
}

// str is the placeholder for a string field of owner. An id is
// `<kind>:<UUIDv7>`, the kind read off the field's name, or the record's for
// a bare `id`.
func str(owner protoreflect.MessageDescriptor, field string) string {
	if s, ok := strs[string(owner.Name())+"."+field]; ok {
		return s
	}
	if s, ok := strs[field]; ok {
		return s
	}
	resource, isID := strings.CutSuffix(field, "_id")
	if field == "id" {
		resource, isID = strings.ToLower(strings.TrimSuffix(string(owner.Name()), "Signed")), true
	}
	if !isID {
		return "<" + field + ">"
	}
	kind, ok := idKinds[resource]
	if !ok {
		kind = store.IDKind(resource)
	}
	return string(kind) + ":" + uuidV7(string(kind))
}

// uuidV7 is a UUIDv7 minted at `at`, its random bits drawn from seed, so an
// id of one kind is the same id everywhere it appears.
func uuidV7(seed string) string {
	var b [16]byte
	sum := sha256.Sum256([]byte(seed))
	copy(b[6:], sum[:10])
	var ms [8]byte
	binary.BigEndian.PutUint64(ms[:], uint64(at.UnixMilli()))
	copy(b[:6], ms[2:])
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// opaque is n bytes drawn from seed, as base64url: a stand-in for a key,
// thumbprint or assertion part.
func opaque(seed string, n int) string {
	var out []byte
	for block := sha256.Sum256([]byte(seed)); len(out) < n; block = sha256.Sum256(block[:]) {
		out = append(out, block[:]...)
	}
	return base64.RawURLEncoding.EncodeToString(out[:n])
}
