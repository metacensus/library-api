// Package failuregen renders go/server/routes/failure.go and
// ts/src/failure.ts: the refusal codes `Failure`'s two lists hold, each with
// the statuses it answers, in Go and in TypeScript.
package failuregen

import (
	"bytes"
	_ "embed"
	"slices"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/metacensus/library-api/internal/protoscan"
	"github.com/metacensus/library-api/routegen/internal/model"
)

//go:embed failure.go.tmpl
var goTmplSrc string

//go:embed failure.ts.tmpl
var tsTmplSrc string

var (
	funcs  = template.FuncMap{"statuses": statusList}
	goTmpl = template.Must(template.New("failure.go.tmpl").Funcs(funcs).Parse(goTmplSrc))
	tsTmpl = template.Must(template.New("failure.ts.tmpl").Funcs(funcs).Parse(tsTmplSrc))
)

// code is one refusal code and the statuses it answers, ascending.
type code struct {
	Code     string
	GoConst  string
	Statuses []int
}

// codes merges both lists into one entry per code, sorted by code.
func codes(f protoscan.Failure) []code {
	statuses := map[string][]int{}
	for _, list := range [][]protoscan.Refusal{f.Routes, f.Everyone} {
		for _, r := range list {
			statuses[r.Code] = append(statuses[r.Code], r.Status)
		}
	}
	out := make([]code, 0, len(statuses))
	for c, ss := range statuses {
		slices.Sort(ss)
		out = append(out, code{Code: c, GoConst: "Code" + pascal(c), Statuses: ss})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out
}

// statusList renders statuses as "400, 422".
func statusList(ss []int) string {
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = strconv.Itoa(s)
	}
	return strings.Join(parts, ", ")
}

// initialisms are the words Go spells in capitals.
var initialisms = map[string]string{
	"doi": "DOI", "http": "HTTP", "id": "ID", "json": "JSON",
	"pdf": "PDF", "pmcid": "PMCID", "pmid": "PMID", "url": "URL",
}

// pascal turns snake_case into a Go name: stale_revision → StaleRevision,
// not_pdf → NotPDF.
func pascal(snake string) string {
	var b strings.Builder
	for _, w := range strings.Split(snake, "_") {
		if up, ok := initialisms[w]; ok {
			b.WriteString(up)
		} else if w != "" {
			b.WriteString(strings.ToUpper(w[:1]) + w[1:])
		}
	}
	return b.String()
}

// RenderGo writes go/server/routes/failure.go: the type routes.Code, a
// constant per code and routes.Codes.
func RenderGo(f protoscan.Failure) ([]byte, error) {
	var b bytes.Buffer
	if err := goTmpl.Execute(&b, codes(f)); err != nil {
		return nil, err
	}
	return model.GoFormat("go/server/routes/failure.go", b.Bytes())
}

// RenderTS writes ts/src/failure.ts: the type FailureCode and failureCodes.
func RenderTS(f protoscan.Failure) ([]byte, error) {
	var b bytes.Buffer
	if err := tsTmpl.Execute(&b, codes(f)); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
