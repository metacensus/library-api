// Package viewgen renders routes.md: every route grouped by the form of its
// record, for a person to review, with a wire-JSON example of each request and
// response beside it.
package viewgen

import (
	"bytes"
	_ "embed"
	"strings"
	"text/template"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/routegen/internal/model"
	"google.golang.org/protobuf/reflect/protoreflect"
)

//go:embed routes.md.tmpl
var tmplSrc string

var tmpl = template.Must(template.New("routes.md.tmpl").Funcs(template.FuncMap{
	"lower": strings.ToLower,
}).Parse(tmplSrc))

type group struct {
	Form   string
	Routes []model.Route
}

// message is a message's two instances; Second is empty where it would repeat
// First, and Removed says it is a removed record.
type message struct {
	Name          string
	First, Second string
	Removed       bool
}

// Render writes routes.md: a table per form, in the order Form.Kind declares
// them, then routes whose record declares none; then each message the tables
// name, in the order they first name it, with its two instances.
func Render(routes []model.Route) ([]byte, error) {
	var groups []group
	values := v1.Form_Unspecified.Descriptor().Values()
	for i := 1; i <= values.Len(); i++ {
		form, heading := "", "None"
		if i < values.Len() {
			form = string(values.Get(i).Name())
			heading = form
		}
		g := group{Form: heading}
		for _, r := range routes {
			if r.Form == form {
				g.Routes = append(g.Routes, r)
			}
		}
		groups = append(groups, g)
	}

	var messages []message
	seen := map[string]bool{}
	for _, g := range groups {
		for _, r := range g.Routes {
			for _, md := range shown(r) {
				if seen[string(md.Name())] {
					continue
				}
				seen[string(md.Name())] = true
				first, err := example(md.FullName(), false)
				if err != nil {
					return nil, err
				}
				second, err := example(md.FullName(), true)
				if err != nil {
					return nil, err
				}
				msg := message{Name: string(md.Name()), First: string(first), Removed: removable(md)}
				if !bytes.Equal(first, second) {
					msg.Second = string(second)
				}
				messages = append(messages, msg)
			}
		}
	}

	var b bytes.Buffer
	err := tmpl.Execute(&b, struct {
		Packages []model.Package
		Groups   []group
		Messages []message
	}{model.Packages, groups, messages})
	return b.Bytes(), err
}

// shown is the messages a route's row links to: its request and response, but
// the bytes a route serves, which have no example on the wire.
func shown(r model.Route) []protoreflect.MessageDescriptor {
	if r.Raw() {
		return []protoreflect.MessageDescriptor{r.Descriptor.Input()}
	}
	return []protoreflect.MessageDescriptor{r.Descriptor.Input(), r.Descriptor.Output()}
}
