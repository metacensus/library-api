package contract_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server/routes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

// formlessRecords lists the records a route answers with that declare no form,
// each with its reason; TestEveryRecordNamesAForm fails if either side drifts.
var formlessRecords = map[protoreflect.FullName]string{
	"metacensus.v1.LoginChallenge": "minted for one login; never stored as a record",
	"metacensus.v1.Member":         "derived from its topic's record; never written",
}

// unansweredRecords lists the messages that declare a form though no route
// answers with them, each with its reason; TestEveryRecordNamesAForm fails if
// either side drifts.
var unansweredRecords = map[protoreflect.FullName]string{
	"metacensus.v1.PaperSigned":           "the shape a paper had before it became Unsigned (library-api#410); a backend's code written against it compiles until it drops that code, and the message goes with it",
	"metacensus.v1.PublicationFileSigned": "the shape a file had before it became Sealed (library-api#410); held as PaperSigned is",
}

const removalType = "metacensus.v1.Removal"

func formOf(md protoreflect.MessageDescriptor) v1.Form_Kind {
	return proto.GetExtension(md.Options(), v1.E_Form).(v1.Form_Kind)
}

// recordOf is the record a route answers with: its response, or a List
// response's items. False for a route in unrecordedRoutes, and for one that
// serves bytes.
func recordOf(t *testing.T, r routes.Route) (protoreflect.MessageDescriptor, bool) {
	t.Helper()
	if _, ok := unrecordedRoutes[r.Method+" "+fullPath(r)]; ok || r.Response == httpBody {
		return nil, false
	}
	md := message(t, "metacensus.v1."+protoreflect.FullName(r.Response))
	if items := md.Fields().ByName("items"); items != nil && items.IsList() && items.Message() != nil {
		md = items.Message()
	}
	return md, true
}

func message(t *testing.T, name protoreflect.FullName) protoreflect.MessageDescriptor {
	t.Helper()
	d, err := protoregistry.GlobalFiles.FindDescriptorByName(name)
	md, ok := d.(protoreflect.MessageDescriptor)
	if err != nil || !ok {
		t.Fatalf("%s is not a registered message: %v", name, err)
	}
	return md
}

// Every record a route answers with declares its form, unless listed in
// formlessRecords; and only a record does, so the option never drifts onto
// content or a request.
func TestEveryRecordNamesAForm(t *testing.T) {
	records := map[protoreflect.FullName]bool{}
	for _, r := range routes.Routes {
		if md, ok := recordOf(t, r); ok {
			records[md.FullName()] = true
		}
	}

	for _, name := range slices.Sorted(maps.Keys(records)) {
		_, formless := formlessRecords[name]
		switch form := formOf(message(t, name)); {
		case form == v1.Form_Unspecified && !formless:
			t.Errorf("%s is a record and declares no form. Give it `option (form) = …;` "+
				"(common.proto's Form.Kind), or add it to formlessRecords with the reason "+
				"it has none.", name)
		case form != v1.Form_Unspecified && formless:
			t.Errorf("%s is listed in formlessRecords and declares %s now; strike it off.", name, form)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(formlessRecords)) {
		if !records[name] {
			t.Errorf("%s is listed in formlessRecords and no route answers with it; strike it off.", name)
		}
	}
	answered := map[protoreflect.FullName]bool{}
	forEachContractMessage(t, func(md protoreflect.MessageDescriptor) {
		_, unanswered := unansweredRecords[md.FullName()]
		switch {
		case formOf(md) == v1.Form_Unspecified:
		case unanswered && records[md.FullName()]:
			t.Errorf("%s is listed in unansweredRecords and a route answers with it now; strike it off.", md.FullName())
		case unanswered:
			answered[md.FullName()] = true
		case !records[md.FullName()]:
			t.Errorf("%s declares a form and no route answers with it. A form is a "+
				"record's: declare it on the message a route returns, or add it to "+
				"unansweredRecords with the reason it has none.", md.FullName())
		}
	})
	for _, name := range slices.Sorted(maps.Keys(unansweredRecords)) {
		if !answered[name] {
			t.Errorf("%s is listed in unansweredRecords and declares no form, or is gone; strike it off.", name)
		}
	}
}

// A Get sits beneath its List: a GET List* route at path P and a GET Get*
// route at P/{id} read the same collection, so they state the same form, even
// where the List answers with a summary of the record the Get reads. A Get that
// serves bytes reads no record and states none.
func TestAGetStatesItsListsForm(t *testing.T) {
	gets := map[string]routes.Route{}
	for _, r := range routes.Routes {
		if r.Method == "GET" && strings.HasPrefix(r.RPC, "Get") && r.Response != httpBody {
			gets[fullPath(r)] = r
		}
	}
	pairs := 0
	for _, list := range routes.Routes {
		if list.Method != "GET" || !strings.HasPrefix(list.RPC, "List") {
			continue
		}
		for path, get := range gets {
			rest, ok := strings.CutPrefix(path, fullPath(list)+"/")
			if !ok || strings.Contains(rest, "/") || !strings.HasPrefix(rest, "{") {
				continue
			}
			pairs++
			if list.Form != get.Form {
				t.Errorf("%s has form %q and %s, beneath it, has %q: a Get sits beneath its List, "+
					"so state the same form on the List's items.", list.RPC, list.Form, get.RPC, get.Form)
			}
		}
	}
	if pairs == 0 {
		t.Error("no List has a Get beneath it; strike this test if the pairs are gone.")
	}
}

// A record's shape follows its form: nobody signs an unsigned or a sealed
// record, the institution's seal being a Seal and no Signature; a signed or
// anchored one is {Resource}Signed, carrying the user signature; and only an
// anchored one can have its content removed, so only it carries `removal`.
func TestRecordsKeepTheirForm(t *testing.T) {
	forEachContractMessage(t, func(md protoreflect.MessageDescriptor) {
		form := formOf(md)
		if form == v1.Form_Unspecified {
			return
		}
		fields := md.Fields()
		removal := fields.ByName("removal")
		if form == v1.Form_Anchored {
			if removal == nil || removal.Message() == nil || removal.Message().FullName() != removalType {
				t.Errorf("%s is anchored and carries no `removal` %s: a read of it could "+
					"not say its content was removed.", md.FullName(), removalType)
			}
		} else if removal != nil {
			t.Errorf("%s is %s and carries `removal`: only an anchored record's content "+
				"is removed.", md.FullName(), form)
		}

		if form == v1.Form_Unsigned || form == v1.Form_Sealed {
			for i := 0; i < fields.Len(); i++ {
				if fd := fields.Get(i); fd.Message() != nil && fd.Message().FullName() == signatureType {
					t.Errorf("%s is %s and carries %s, a %s: nobody signs a "+
						"record of that form.", md.FullName(), form, fd.Name(), signatureType)
				}
			}
			return
		}
		if !strings.HasSuffix(string(md.Name()), "Signed") {
			t.Errorf("%s is %s; name it {Resource}Signed.", md.FullName(), form)
		}
		if fields.ByJSONName(signatureField) == nil {
			t.Errorf("%s is %s and carries no %s.", md.FullName(), form, signatureField)
		}
	})
}

// storedFormOf is the form of the one formed top-level message whose own `content` is
// the type a signed route's request carries as `content`: the record the write
// stores. Empty when no message or several are.
func storedFormOf(t *testing.T, r routes.Route) string {
	t.Helper()
	content := message(t, "metacensus.v1."+protoreflect.FullName(r.Request)).Fields().ByName("content")
	var forms []string
	forEachContractFile(t, func(fd protoreflect.FileDescriptor) {
		for i := 0; i < fd.Messages().Len(); i++ {
			md := fd.Messages().Get(i)
			own := md.Fields().ByName("content")
			if formOf(md) != v1.Form_Unspecified && own != nil && own.Message() != nil &&
				own.Message().FullName() == content.Message().FullName() {
				forms = append(forms, formOf(md).String())
			}
		}
	})
	if len(forms) != 1 {
		return ""
	}
	return forms[0]
}

// The manifest carries each route's form as its record declares it, or, for a
// signed route whose response declares none, as the record it stores does, for
// a reader that holds the route table and not the descriptors.
func TestManifestCarriesEachRecordsForm(t *testing.T) {
	for _, r := range routes.Routes {
		want := ""
		if md, ok := recordOf(t, r); ok {
			if form := formOf(md); form != v1.Form_Unspecified {
				want = form.String()
			}
		}
		if want == "" && r.Signed {
			want = storedFormOf(t, r)
		}
		if r.Form != want {
			t.Errorf("%s %s: manifest Form %q, want %q", r.Method, fullPath(r), r.Form, want)
		}
	}
}
