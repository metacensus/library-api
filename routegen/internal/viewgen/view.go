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

type message struct {
	Name string
	JSON string
}

// Render writes routes.md: a table per form, in the order Form.Kind declares
// them, then routes whose record declares none; then each message the tables
// name, in the order they first name it.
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
			for _, md := range []protoreflect.MessageDescriptor{r.Descriptor.Input(), r.Descriptor.Output()} {
				if seen[string(md.Name())] {
					continue
				}
				seen[string(md.Name())] = true
				b, err := example(md.FullName())
				if err != nil {
					return nil, err
				}
				messages = append(messages, message{Name: string(md.Name()), JSON: string(b)})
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
