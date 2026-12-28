// Package clientgen renders ts/src/client.ts: one batteries-included client
// per surface, one or two typed methods per rpc, over fetch. See README.md,
// "The generated client".
package clientgen

import (
	"bytes"
	_ "embed"
	"fmt"
	"sort"
	"strings"
	"text/template"
	"unicode"

	"google.golang.org/protobuf/reflect/protoreflect"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/routegen/internal/model"
)

//go:embed client.ts.tmpl
var tmplSrc string

var funcs = template.FuncMap{
	"lowerFirst": lowerFirst,
	"join":       func(sep string, items []string) string { return strings.Join(items, sep) },
}

var tmpl = template.Must(template.New("client.ts.tmpl").Funcs(funcs).Parse(tmplSrc))

// tsRef names a ts-proto type and the generated file that declares it.
// ts-proto names nested declarations Parent_Child.
type tsRef struct {
	Name string
	File string // e.g. "./metacensus/v1/topic.js"
}

func refOf(md protoreflect.MessageDescriptor) tsRef {
	var parts []string
	for d := protoreflect.Descriptor(md); d != nil; d = d.Parent() {
		if _, isFile := d.(protoreflect.FileDescriptor); isFile {
			break
		}
		parts = append([]string{string(d.Name())}, parts...)
	}
	path := "./" + strings.TrimSuffix(md.ParentFile().Path(), ".proto") + ".js"
	return tsRef{Name: strings.Join(parts, "_"), File: path}
}

// rejectBytes refuses a message tree with a bytes field: ts-proto types bytes
// as Uint8Array, which JSON.stringify/parse cannot round-trip as protojson's
// base64. upload, when set, is the one a write or post encodes itself (see
// m_write and m_post).
func rejectBytes(md protoreflect.MessageDescriptor, upload protoreflect.FieldDescriptor, seen map[protoreflect.FullName]bool) error {
	if seen[md.FullName()] {
		return nil
	}
	seen[md.FullName()] = true
	for i := 0; i < md.Fields().Len(); i++ {
		fd := md.Fields().Get(i)
		if fd.Kind() == protoreflect.BytesKind && fd != upload {
			return fmt.Errorf("field %s is bytes; JSON.stringify cannot encode Uint8Array as protojson base64", fd.FullName())
		}
		if fd.Kind() == protoreflect.MessageKind {
			if err := rejectBytes(fd.Message(), nil, seen); err != nil {
				return err
			}
		}
	}
	return nil
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// pathExpr renders a route's path as a TypeScript expression: a template
// literal percent-encoding each parameter when the route has any, else the
// quoted literal. src prefixes each parameter read — "req." when the request
// object is read directly, "" when the parameters were destructured out first.
func pathExpr(path string, params []string, src string) string {
	if len(params) == 0 {
		return fmt.Sprintf("%q", path)
	}
	var b strings.Builder
	b.WriteString("`")
	for len(path) > 0 {
		open := strings.IndexByte(path, '{')
		if open < 0 {
			b.WriteString(path)
			break
		}
		shut := strings.IndexByte(path[open:], '}')
		if shut < 0 {
			b.WriteString(path)
			break
		}
		shut += open
		b.WriteString(path[:open])
		fmt.Fprintf(&b, "${param(%s%s)}", src, path[open+1:shut])
		path = path[shut+1:]
	}
	b.WriteString("`")
	return b.String()
}

// queryExpr renders the query string a route's request carries, appended to
// its path expression, or "" for a route with none. src is as for pathExpr.
func queryExpr(query []string, src string) string {
	if len(query) == 0 {
		return ""
	}
	var fields []string
	for _, q := range query {
		fields = append(fields, fmt.Sprintf("%s: %s%s", q, src, q))
	}
	return " + query({ " + strings.Join(fields, ", ") + " })"
}

// optionalQuery types a read's request with its query fields optional, since a
// zero query field means no filter: req, or req with those fields made partial.
func optionalQuery(req string, query []string) string {
	if len(query) == 0 {
		return req
	}
	keys := `"` + strings.Join(query, `" | "`) + `"`
	return fmt.Sprintf("Omit<%s, %s> & Partial<Pick<%s, %s>>", req, keys, req, keys)
}

// listElem returns the element type of an {items: T[]} list envelope and true,
// or md unchanged and false.
func listElem(md protoreflect.MessageDescriptor) (protoreflect.MessageDescriptor, bool) {
	if md.Fields().Len() == 1 {
		f := md.Fields().Get(0)
		if f.JSONName() == "items" && f.IsList() && f.Kind() == protoreflect.MessageKind {
			return f.Message(), true
		}
	}
	return md, false
}

// envelopeContent reports whether md is a {content, userSignature} envelope,
// returning the content message.
func envelopeContent(md protoreflect.MessageDescriptor) (content protoreflect.MessageDescriptor, ok bool) {
	c := md.Fields().ByName(model.ContentField)
	s := md.Fields().ByName(model.SignatureField)
	if c == nil || s == nil || c.Kind() != protoreflect.MessageKind {
		return nil, false
	}
	return c.Message(), true
}

// envelopeFields names the server-owned fields an envelope carries beside its
// content, in declaration order: every field but the content, the
// interpretation, the removal (which hasRemoval carries) and the signatures.
func envelopeFields(envelope protoreflect.MessageDescriptor) []string {
	var names []string
	fields := envelope.Fields()
	for i := 0; i < fields.Len(); i++ {
		f := fields.Get(i)
		switch {
		case f.Name() == model.ContentField, f.Name() == "interpretation", f.Name() == "removal":
		case f.Kind() == protoreflect.MessageKind && f.Message().Name() == "Signature":
		default:
			names = append(names, f.JSONName())
		}
	}
	return names
}

// recordType is a flat record alias and its flatten helper, emitted once per
// content type however many methods return it.
type recordType struct {
	Name     string // "TopicRecord"
	Content  string // "Topic"
	Envelope string // "TopicSigned"
	// Fields are the envelope's server-owned fields that ride on the flat
	// record (`id`, `recorded`, `authorId`, ...).
	Fields []string
	// HasRemoval: an anchored envelope's `removal` rides on its flat record,
	// so a read of removed content says so.
	HasRemoval bool
	Flatten    string // "flattenTopic"
}

func hasRemoval(envelope protoreflect.MessageDescriptor) bool {
	return envelope.Fields().ByName("removal") != nil
}

// clientMethod is one method a client class emits. Kind selects the template
// that renders it; the other fields carry what that template needs.
type clientMethod struct {
	Name     string // "getTopic", "getTopicSigned", "createTopic", ...
	Service  string
	RPC      string
	HTTP     string
	Path     string
	Params   []string // path parameters, for a write's destructuring
	Req      string   // request type, or Omit<Req, "userSignature"> for a write
	Return   string
	Kind     string // raw|url|list|flatten|flattenList|post|login|logout|write|signup
	Envelope string // envelope type, for flatten and raw single
	List     string // list type, for flattenList and list
	Flatten  string // "flattenTopic"
	CType    string // contentType a write signs under
	PathExpr string // the rendered path expression
	BodyArg  string // the body argument for a raw method
	Upload   string // the bytes field a write or post sends in base64, by JSON name
}

// surface is one client class: the routes it serves, and the machinery those
// routes imply. A package's routes make two: its UnsignedClient, for the routes
// whose manifest form is Unsigned or Sealed, which no caller signs, and its
// Client, for the rest.
type surface struct {
	Class     string
	Options   string
	TSConst   string
	Summary   string
	Unsigned  bool   // this is the UnsignedClient
	Signed    string // the Client class that holds an UnsignedClient, on the UnsignedClient
	HasSigner bool
	// UnsignedClass is the UnsignedClient a Client holds as `unsigned`.
	UnsignedClass string
	Methods       []clientMethod
}

// unsignedForm is the manifest form of a record carrying no signature, and
// sealedForm that of a record the institution signs after its caller has
// written it; neither is signed by the caller.
const (
	unsignedForm = "Unsigned"
	sealedForm   = "Sealed"
)

// describeSurface classifies one package's routes into the methods its two
// client classes emit, accumulating the record types and type imports the whole
// file needs. It returns the UnsignedClient first, then the Client, and ok=false
// for a package with no routes.
func describeSurface(pkg model.Package, routes []model.Route, records *[]recordType, seen map[string]bool, refs *[]tsRef) ([]surface, bool, error) {
	unsignedClass := "Unsigned" + pkg.TSClient
	client := surface{Class: pkg.TSClient, Options: pkg.TSClient + "Options", TSConst: pkg.TSConst, Summary: pkg.Summary, UnsignedClass: unsignedClass}
	unsigned := surface{Class: unsignedClass, Options: unsignedClass + "Options", TSConst: pkg.TSConst, Summary: pkg.Summary, Unsigned: true, Signed: pkg.TSClient}
	addRecord := func(rt recordType) {
		if !seen[rt.Name] {
			seen[rt.Name] = true
			*records = append(*records, rt)
		}
	}
	for _, r := range routes {
		if r.Pkg.Proto != pkg.Proto {
			continue
		}
		for _, q := range r.Query {
			if r.Descriptor.Input().Fields().ByJSONName(q).IsList() {
				return nil, false, fmt.Errorf("%s.%s: query parameter %q is repeated; the batteries-included client sends scalars only", r.Service, r.RPC, q)
			}
		}
		if err := rejectBytes(r.Descriptor.Input(), uploadField(r), map[protoreflect.FullName]bool{}); err != nil {
			return nil, false, fmt.Errorf("%s.%s: %w", r.Service, r.RPC, err)
		}
		if !r.Raw() {
			if err := rejectBytes(r.Descriptor.Output(), nil, map[protoreflect.FullName]bool{}); err != nil {
				return nil, false, fmt.Errorf("%s.%s: %w", r.Service, r.RPC, err)
			}
		}
		for _, m := range classify(r, addRecord, refs) {
			if r.Form == unsignedForm || r.Form == sealedForm {
				unsigned.Methods = append(unsigned.Methods, m)
			} else {
				client.Methods = append(client.Methods, m)
			}
		}
	}
	if len(client.Methods)+len(unsigned.Methods) == 0 {
		return nil, false, nil
	}
	if len(unsigned.Methods) == 0 {
		return nil, false, fmt.Errorf("%s has no route of form %s: its Client holds an UnsignedClient", pkg.Proto, unsignedForm)
	}
	for _, m := range client.Methods {
		client.HasSigner = client.HasSigner || m.Kind == "write" || m.Kind == "signup"
	}
	return []surface{unsigned, client}, true, nil
}

// uploadField is the bytes field a write carries its file in, the one
// model.Route.BytesGoField names, or nil.
func uploadField(r model.Route) protoreflect.FieldDescriptor {
	if r.BytesGoField == "" {
		return nil
	}
	fields := r.Descriptor.Input().Fields()
	for i := 0; i < fields.Len(); i++ {
		if fields.Get(i).Kind() == protoreflect.BytesKind {
			return fields.Get(i)
		}
	}
	return nil
}

// classify turns one route into the one or two methods its client emits. A
// signed-envelope read yields two: the flat getX and the raw getXSigned. A
// route that serves bytes yields its URL, which the caller fetches itself.
func classify(r model.Route, addRecord func(recordType), refs *[]tsRef) []clientMethod {
	in := refOf(r.Descriptor.Input())
	if r.Raw() {
		*refs = append(*refs, in)
		return []clientMethod{{
			Name: lowerFirst(r.RPC), Service: r.Service, RPC: r.RPC,
			HTTP: r.Method, Path: r.Path, Req: optionalQuery(in.Name, r.Query), Return: "string", Kind: "url",
			PathExpr: pathExpr(r.Path, r.Params, "req.") + queryExpr(r.Query, "req."),
		}}
	}
	out := refOf(r.Descriptor.Output())
	elem, isList := listElem(r.Descriptor.Output())
	elemRef := refOf(elem)
	*refs = append(*refs, in, out, elemRef)

	base := clientMethod{
		Name: lowerFirst(r.RPC), Service: r.Service, RPC: r.RPC,
		HTTP: r.Method, Path: r.Path, Params: r.Params, Req: in.Name,
	}
	respHasToken := r.Descriptor.Output().Fields().ByName("token") != nil

	if r.Signed {
		reqContent := r.Descriptor.Input().Fields().ByName(model.ContentField).Message()
		*refs = append(*refs, refOf(r.Descriptor.Input().Fields().ByName(model.SignatureField).Message()))
		if interp := r.Descriptor.Input().Fields().ByName("interpretation"); interp != nil {
			*refs = append(*refs, refOf(interp.Message()))
		}
		m := base
		// The signer supplies interpretation, the signature, and (sign-up only)
		// the enrolling public key; a caller passes flat content, never these.
		m.Req = "Omit<" + in.Name + `, "userSignature" | "interpretation" | "publicKey">`
		m.CType = string(reqContent.FullName())
		m.PathExpr = pathExpr(r.Path, r.Params, "")
		if respHasToken { // sign-up: enrols the key and logs in
			m.Kind, m.Return = "signup", out.Name
			return []clientMethod{m}
		}
		content, _ := envelopeContent(elem)
		cRef := refOf(content)
		*refs = append(*refs, cRef)
		addRecord(recordType{Name: cRef.Name + "Record", Content: cRef.Name, Envelope: elemRef.Name, Fields: envelopeFields(elem), HasRemoval: hasRemoval(elem), Flatten: "flatten" + cRef.Name})
		m.Kind, m.Return, m.Envelope, m.Flatten = "write", cRef.Name+"Record", elemRef.Name, "flatten"+cRef.Name
		if f := uploadField(r); f != nil {
			m.Upload = f.JSONName()
		}
		return []clientMethod{m}
	}

	base.PathExpr = pathExpr(r.Path, r.Params, "req.") + queryExpr(r.Query, "req.")
	base.Req = optionalQuery(in.Name, r.Query)

	if respHasToken { // login
		m := base
		m.Kind, m.Return = "login", out.Name
		return []clientMethod{m}
	}
	if r.RPC == "Logout" { // the one route whose success drops the token
		m := base
		m.Kind, m.Return = "logout", out.Name
		return []clientMethod{m}
	}

	if content, ok := envelopeContent(elem); ok {
		cRef := refOf(content)
		*refs = append(*refs, cRef)
		addRecord(recordType{Name: cRef.Name + "Record", Content: cRef.Name, Envelope: elemRef.Name, Fields: envelopeFields(elem), HasRemoval: hasRemoval(elem), Flatten: "flatten" + cRef.Name})

		flat := base
		flat.Envelope, flat.List, flat.Flatten = elemRef.Name, out.Name, "flatten"+cRef.Name
		signed := base
		signed.Name, signed.List = base.Name+"Signed", out.Name
		if isList {
			flat.Kind, flat.Return = "flattenList", cRef.Name+"Record[]"
			signed.Kind, signed.Return = "list", elemRef.Name+"[]"
		} else {
			flat.Kind, flat.Return = "flatten", cRef.Name+"Record"
			signed.Kind, signed.Return, signed.BodyArg = "raw", elemRef.Name, "undefined"
		}
		return []clientMethod{flat, signed}
	}

	// An already-flat record (Member) read back: returned as-is. Written, it
	// falls through to a plain POST (Publication).
	if elem.Fields().ByName("id") != nil && elem.Fields().ByName(model.ContentField) == nil && r.Body != "*" {
		m := base
		m.List = out.Name
		if isList {
			m.Kind, m.Return = "list", elemRef.Name+"[]"
		} else {
			m.Kind, m.Return, m.BodyArg = "raw", elemRef.Name, "undefined"
		}
		return []clientMethod{m}
	}

	// A plain response: a body-carrying POST (a publication), a list of
	// unsigned, id-less items unwrapped to them (answers), or a bare GET (the
	// healthcheck, and a list with a field beside its items, search hits).
	m := base
	m.Return = out.Name
	if isList && r.Body != "*" && r.Descriptor.Output().Fields().Len() == 1 {
		m.Kind, m.List, m.Return = "list", out.Name, elemRef.Name+"[]"
	} else if r.Body == "*" {
		m.Kind = "post"
		if f := uploadField(r); f != nil {
			m.Upload = f.JSONName()
		}
	} else {
		m.Kind, m.BodyArg = "raw", "undefined"
	}
	return []clientMethod{m}
}

// fileImport is one generated file and the type names pulled from it, sorted so
// re-running the generator is stable.
type fileImport struct {
	File  string
	Names []string
}

// Render writes ts/src/client.ts: one batteries-included client class per
// surface, the view types and flatten helpers its reads share, and the
// ApiError they throw with isFailure over it.
func Render(routes []model.Route) ([]byte, error) {
	var (
		surfaces []surface
		records  []recordType
		refs     []tsRef
	)
	seen := map[string]bool{}
	for _, pkg := range model.Packages {
		ss, ok, err := describeSurface(pkg, routes, &records, seen, &refs)
		if err != nil {
			return nil, err
		}
		if ok {
			surfaces = append(surfaces, ss...)
		}
	}
	sort.Slice(records, func(i, j int) bool { return records[i].Name < records[j].Name })

	refs = append(refs, refOf((*v1.Failure)(nil).ProtoReflect().Descriptor()), tsRef{Name: "FailureCode", File: "./failure.js"})

	var b bytes.Buffer
	if err := execute(&b, "header", nil); err != nil {
		return nil, err
	}

	// Type-only imports, grouped by generated file.
	byFile := map[string]map[string]bool{}
	for _, ref := range refs {
		if byFile[ref.File] == nil {
			byFile[ref.File] = map[string]bool{}
		}
		byFile[ref.File][ref.Name] = true
	}
	var files []string
	for f := range byFile {
		files = append(files, f)
	}
	sort.Strings(files)
	for _, f := range files {
		var names []string
		for n := range byFile[f] {
			names = append(names, n)
		}
		sort.Strings(names)
		if err := execute(&b, "import", fileImport{File: f, Names: names}); err != nil {
			return nil, err
		}
	}

	// The prefix constants and requestIdHeader come from route-manifest.ts,
	// their one home.
	consts := map[string]bool{"requestIdHeader": true}
	for _, s := range surfaces {
		consts[s.TSConst] = true
	}
	var constNames []string
	for c := range consts {
		constNames = append(constNames, c)
	}
	sort.Strings(constNames)
	if err := execute(&b, "valueImport", fileImport{File: "./route-manifest.js", Names: constNames}); err != nil {
		return nil, err
	}

	// An upload sends its bytes through base64.ts, which falls back where the
	// runtime lacks Uint8Array's own codec.
	hasUpload := false
	for _, s := range surfaces {
		for _, m := range s.Methods {
			hasUpload = hasUpload || m.Upload != ""
		}
	}
	if hasUpload {
		if err := execute(&b, "valueImport", fileImport{File: "./base64.js", Names: []string{"encodeBase64"}}); err != nil {
			return nil, err
		}
	}

	if err := execute(&b, "apiError", nil); err != nil {
		return nil, err
	}

	hasSigner := false
	for _, s := range surfaces {
		hasSigner = hasSigner || s.HasSigner
	}
	if hasSigner {
		if err := execute(&b, "signer", nil); err != nil {
			return nil, err
		}
	}

	if err := execute(&b, "requestHelper", nil); err != nil {
		return nil, err
	}

	for _, rt := range records {
		if err := execute(&b, "recordType", rt); err != nil {
			return nil, err
		}
	}
	if len(records) > 0 {
		b.WriteString("\n")
	}
	for _, rt := range records {
		if err := execute(&b, "flatten", rt); err != nil {
			return nil, err
		}
	}

	for _, s := range surfaces {
		if s.Unsigned {
			if err := execute(&b, "transport", s); err != nil {
				return nil, err
			}
		}
		if err := execute(&b, "classOpen", s); err != nil {
			return nil, err
		}
		for _, m := range s.Methods {
			if err := tmpl.ExecuteTemplate(&b, "m_"+m.Kind, m); err != nil {
				return nil, fmt.Errorf("client.ts.tmpl: %s.%s (%s): %w", m.Service, m.RPC, m.Kind, err)
			}
		}
		if err := execute(&b, "classClose", nil); err != nil {
			return nil, err
		}
	}
	return b.Bytes(), nil
}

// execute runs one named block, naming the template and the block on failure.
func execute(b *bytes.Buffer, block string, data any) error {
	if err := tmpl.ExecuteTemplate(b, block, data); err != nil {
		return fmt.Errorf("client.ts.tmpl: %s: %w", block, err)
	}
	return nil
}
