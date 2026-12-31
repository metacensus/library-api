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
	"github.com/metacensus/library-api/routegen/internal/model"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// at is every example's time, and the time every example id was minted.
var at = time.Date(2026, 12, 14, 16, 0, 0, 0, time.UTC)

// idKinds maps a resource an id names to the kind go/store mints it under: the
// record's name, or the name an id field carries before `_id`, lowercased with
// its `_` and `-` removed (`publication_file` and PublicationFile are
// `publicationfile`). It is the one place a name becomes a kind.
var idKinds = map[string]store.IDKind{
	"user":                 store.UserID,
	"member":               store.UserID,
	"author":               store.UserID,
	"topic":                store.TopicID,
	"prop":                 store.PropID,
	"key":                  store.KeyID,
	"keyrevocation":        store.KeyRevocationID,
	"publication":          store.PublicationID,
	"publicationversion":   store.PublicationVersionID,
	"publicationfile":      store.PublicationFileID,
	"paper":                store.PaperID,
	"keptpaper":            store.PaperID,
	"droppedpaper":         store.PaperID,
	"protocol":             store.ProtocolID,
	"protocolsection":      store.ProtocolSectionID,
	"section":              store.ProtocolSectionID,
	"protocolelement":      store.ProtocolElementID,
	"element":              store.ProtocolElementID,
	"protocolregistration": store.ProtocolRegistrationID,
	"methodology":          store.MethodologyID,
	"question":             store.QuestionID,
	"analysisspec":         store.AnalysisSpecID,
	"analysis":             store.AnalysisID,
	"paperfilter":          store.PaperFilterID,
	"scale":                store.MethodologyScaleID,
	"strengthscale":        store.MethodologyScaleID,
	"methodologyscale":     store.MethodologyScaleID,
	"group":                store.MethodologyGroupID,
	"methodologygroup":     store.MethodologyGroupID,
	"criterion":            store.MethodologyCriterionID,
	"methodologycriterion": store.MethodologyCriterionID,
	"run":                  store.RunID,
	"result":               store.ResultID,
	"vocabulary":           store.VocabularyID,
	"reviewset":            store.ReviewSetID,
	"judgment":             store.JudgmentID,
}

// sealed is the record a seal's example entry names.
const sealed = "Run"

// strs is the placeholder for a string field, by `Message.field` and then by
// field; a field in neither shows as `<field>`.
var strs = map[string]string{
	"Topic.name":                   "DPYD variants and fluoropyrimidine toxicity",
	"Topic.description":            "Which DPYD variants predict severe toxicity from 5-FU and capecitabine.",
	"Prop.description":             "Include the 2021 cohort: it reports DPYD*2A carriers separately.",
	"User.name":                    "Ada Lovelace",
	"UserPreview.name":             "Ada Lovelace",
	"UserPreview.email":            "a…@example.org",
	"PublicationDate.year":         "2021",
	"PublicationDate.month":        "Mar",
	"PublicationDate.day":          "4",
	"PublicationDate.season":       "Spring",
	"PublicationDate.medline_date": "2021 Mar-Apr",
	"Publication.title":            "DPYD genotype-guided dosing of fluoropyrimidines",
	"email":                        "ada@example.org",
	"country":                      "GB",
	"status":                       "healthy",
	"term":                         "DPYD fluoropyrimidine toxicity",
	"explanation":                  "Its effect sizes are reported per variant.",
	"journal":                      "Journal of Clinical Oncology",
	// An Identifier's value is the entry its scheme names, lowercased.
	"doi":       "10.1200/jco.21.01234",
	"pmid":      "34567890",
	"published": "2021 Mar 4",
	"abstract":  "A prospective study of genotype-guided fluoropyrimidine dosing.",
	"family":    "Henricks",
	"given":     "Linda M",
	"literal":   "",
	"orcid":     "0000-0002-1825-0097",
	"spec":      signing.Spec,
	// A key request's observations of its requester and its reader.
	"user_agent":     "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/143.0.0.0 Safari/537.36",
	"network":        "203.0.113.0/24",
	"caller_network": "198.51.100.0/24",
}

// opaques is the length in bytes of a token, key, thumbprint or assertion
// part, by field; its value is drawn from the instance and the signature, if
// any, it sits in.
var opaques = map[string]int{
	"token":              32,
	"refresh_token":      32,
	"key_id":             32,
	"credential_id":      32,
	"key_request_id":     32,
	"session_verifier":   32,
	"session_secret":     32,
	"user_handle":        32,
	"public_key":         91,
	"authenticator_data": 37,
	"client_data_json":   120,
	"signature":          71,
}

// nums is the placeholder for a numeric field, by field; any other is 1.
var nums = map[string]int32{
	"expires_in": 900,
	"start":      112,
	"end":        187,
}

// removable is whether md is a record whose content can be removed.
func removable(md protoreflect.MessageDescriptor) bool {
	return md.Fields().ByName("content") != nil && md.Fields().ByName("removal") != nil
}

// example is one instance of the message, as the contract's JSON indented for
// reading. The second instance is another case of the first: other ids, the
// next enum value and oneof member, and each removable record removed.
func example(name protoreflect.FullName, second bool) ([]byte, error) {
	mt, err := protoregistry.GlobalTypes.FindMessageByName(name)
	if err != nil {
		return nil, err
	}
	m := mt.New()
	f := filler{second: second, path: map[protoreflect.FullName]bool{}}
	f.fill(m)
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

// filler sets the fields of one instance. path holds the messages being
// filled, so a recursive message ends; seed is the signature being filled, so
// each signature's parts are its own.
type filler struct {
	second bool
	path   map[protoreflect.FullName]bool
	seed   string
}

// fill sets every field of m, one member of each oneof, and one element of
// each list and map. A removable record holds content in the first instance
// and removal in the second.
func (f filler) fill(m protoreflect.Message) {
	md := m.Descriptor()
	if md.FullName() == "google.protobuf.Timestamp" {
		m.Set(md.Fields().ByName("seconds"), protoreflect.ValueOfInt64(at.Unix()))
		return
	}
	f.path[md.FullName()] = true
	defer delete(f.path, md.FullName())

	skip := "removal"
	if f.second {
		skip = "content"
	}
	fields := md.Fields()
	for i := 0; i < fields.Len(); i++ {
		fd := fields.Get(i)
		o := fd.ContainingOneof()
		switch {
		case removable(md) && string(fd.Name()) == skip,
			o != nil && o.Fields().Get(f.pick(o.Fields().Len())) != fd,
			fd.Message() != nil && !fd.IsMap() && f.path[fd.Message().FullName()]:
			continue
		}
		switch {
		case fd.IsMap():
			m.Mutable(fd).Map().Set(f.value(m, fd.MapKey()).MapKey(), f.value(m, fd.MapValue()))
		case fd.IsList():
			m.Mutable(fd).List().Append(f.value(m, fd))
		default:
			m.Set(fd, f.value(m, fd))
		}
	}

	// A prop's first instance admits a user and its second expels one, so its
	// target is always set.
	if md.FullName() == "metacensus.v1.Prop" {
		typ := fields.ByName("type").Enum().Values().ByName("UserAdmit")
		if f.second {
			typ = fields.ByName("type").Enum().Values().ByName("UserExpulse")
		}
		m.Set(fields.ByName("type"), protoreflect.ValueOfEnum(typ.Number()))
		// Both types act on a user, so no paper is their subject and they
		// grade nothing.
		m.Clear(fields.ByName("subject"))
		m.Clear(fields.ByName("guideline"))
	}

	// A prop list is filtered by a paper type, so `paperId` has subjects to match.
	if md.FullName() == "metacensus.v1.PropListRequest" {
		name := protoreflect.Name("PaperScreen")
		if f.second {
			name = "PaperEligible"
		}
		typ := fields.ByName("type")
		m.Set(typ, protoreflect.ValueOfEnum(typ.Enum().Values().ByName(name).Number()))
	}

	// A vote's first instance is For and its second Abstain, so citations show
	// at a position other than Against.
	if md.FullName() == "metacensus.v1.Vote" && f.second {
		pos := fields.ByName("position")
		m.Set(pos, protoreflect.ValueOfEnum(pos.Enum().Values().ByName("Abstain").Number()))
	}

	// An identifier's value is its scheme's, as the fields named for it hold.
	if md.FullName() == "metacensus.v1.Identifier" {
		scheme := fields.ByName("scheme")
		name := scheme.Enum().Values().ByNumber(m.Get(scheme).Enum()).Name()
		if s, ok := strs[strings.ToLower(string(name))]; ok {
			m.Set(fields.ByName("value"), protoreflect.ValueOfString(s))
		}
	}

	// A seal's entry names the record it seals, and carries its id.
	if md.FullName() == "metacensus.v1.SealSet.Entry" {
		m.Set(fields.ByName("content_type"), protoreflect.ValueOfString(string(md.ParentFile().Package())+"."+sealed))
		instance := ""
		if f.second {
			instance = "/2"
		}
		m.Set(fields.ByName("id"), protoreflect.ValueOfString(mintID(kindOf(sealed), "id", instance)))
	}

	// A signed message's interpretation names the message its content holds.
	if content, interp := fields.ByName("content"), fields.ByName("interpretation"); content != nil && interp != nil && content.Message() != nil {
		im := m.Mutable(interp).Message()
		im.Set(im.Descriptor().Fields().ByName("content_type"), protoreflect.ValueOfString(string(content.Message().FullName())))
	}
}

// pick is the index of this instance's choice among n: the first, or the
// second where there is one.
func (f filler) pick(n int) int {
	if f.second && n > 1 {
		return 1
	}
	return 0
}

// value is a placeholder for one field of owner, or one element of it.
func (f filler) value(owner protoreflect.Message, fd protoreflect.FieldDescriptor) protoreflect.Value {
	name := string(fd.Name())
	switch fd.Kind() {
	case protoreflect.MessageKind, protoreflect.GroupKind:
		mt, err := protoregistry.GlobalTypes.FindMessageByName(fd.Message().FullName())
		if err != nil {
			panic(err) // every contract message is registered
		}
		if fd.Message().FullName() == model.SignatureType {
			f.seed = name
		}
		m := mt.New()
		f.fill(m)
		return protoreflect.ValueOfMessage(m)
	case protoreflect.EnumKind:
		// Past Unspecified, where the enum has more values.
		values := fd.Enum().Values()
		return protoreflect.ValueOfEnum(values.Get(min(1+f.pick(values.Len()-1), values.Len()-1)).Number())
	case protoreflect.BoolKind:
		return protoreflect.ValueOfBool(true)
	case protoreflect.StringKind:
		return protoreflect.ValueOfString(f.str(owner.Descriptor(), name))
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
// a bare `id`; a summary's is the record it summarizes.
func (f filler) str(owner protoreflect.MessageDescriptor, field string) string {
	if s, ok := strs[string(owner.Name())+"."+field]; ok {
		return s
	}
	if s, ok := strs[field]; ok {
		return s
	}
	instance := ""
	if f.second {
		instance = "/2"
	}
	if owner.Name() == "PropTarget" {
		instance += "/target" // a user other than the prop's author
	}
	if owner.Name() == "KeyRequest" && field == "id" {
		field = "key_request_id" // a secret the client mints, not a `<kind>:` id
	}
	if n, ok := opaques[field]; ok {
		return opaque(f.seed+"."+field+instance, n)
	}
	// Ids the engine names: a row's key, `<run>/<entity>/<hash>`, and an entry's
	// word.
	switch {
	case strings.HasSuffix(field, "row_id"), owner.Name() == "ResultRow" && field == "key":
		sum := sha256.Sum256([]byte(f.seed + "." + field + instance))
		return fmt.Sprintf("synthetic-workshop/arm/%x", sum[:6])
	case owner.Name() == "VocabularyEntry" && field == "id", owner.Name() == "ValueTerm" && field == "id", field == "old_id":
		if f.second {
			return "film"
		}
		return "foil"
	}
	resource, isID := strings.CutSuffix(field, "_id")
	if field == "id" {
		resource, isID = recordOf(owner), true
	}
	if !isID {
		return "<" + field + ">"
	}
	return mintID(kindOf(resource), field, instance)
}

// kindOf is the kind of the id of resource: idKinds', else its own spelling,
// which TestExamplesAreWire refuses.
func kindOf(resource string) store.IDKind {
	if k, ok := idKinds[strings.NewReplacer("_", "", "-", "").Replace(strings.ToLower(resource))]; ok {
		return k
	}
	return store.IDKind(strings.ToLower(resource))
}

// mintID is an id of kind for field, the same everywhere one instance holds
// it; two fields of one kind hold different ids.
func mintID(kind store.IDKind, field, instance string) string {
	return string(kind) + ":" + uuidV7(string(kind)+"."+field+instance)
}

// recordOf is the name of the record whose id owner carries: owner's own, or,
// for a `<Record>Summary` beside a message `<Record>` holding an `id`, that
// record's.
func recordOf(owner protoreflect.MessageDescriptor) string {
	name := strings.TrimSuffix(string(owner.Name()), "Signed")
	if record, ok := strings.CutSuffix(name, "Summary"); ok {
		pkg := owner.FullName().Parent()
		if d, err := protoregistry.GlobalFiles.FindDescriptorByName(pkg.Append(protoreflect.Name(record))); err == nil {
			if md, ok := d.(protoreflect.MessageDescriptor); ok && md.Fields().ByName("id") != nil {
				return record
			}
		}
	}
	return name
}

// uuidV7 is a UUIDv7 minted at `at`, its random bits drawn from seed, so an
// id of one kind is the same id everywhere one instance holds it.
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
