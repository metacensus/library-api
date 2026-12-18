package store

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParseID(t *testing.T) {
	const v7 = "0192a642-817d-7a3e-a282-d7a282ebd482"
	for _, tt := range []struct {
		name    string
		kind    IDKind
		id      string
		wantErr bool
	}{
		{name: "success - minted", kind: TopicID, id: NewID(TopicID)},
		{name: "success - canonical", kind: TopicID, id: "topc:" + v7},
		{name: "error - another kind", kind: UserID, id: "topc:" + v7, wantErr: true},
		{name: "error - no kind", kind: TopicID, id: v7, wantErr: true},
		{name: "error - empty", kind: TopicID, id: "", wantErr: true},
		{name: "error - uppercase", kind: TopicID, id: "topc:" + strings.ToUpper(v7), wantErr: true},
		{name: "error - no dashes", kind: TopicID, id: "topc:" + strings.ReplaceAll(v7, "-", ""), wantErr: true},
		{name: "error - urn form", kind: TopicID, id: "topc:urn:uuid:" + v7, wantErr: true},
		{name: "error - UUIDv4", kind: TopicID, id: "topc:0192a642-817d-4a3e-a282-d7a282ebd482", wantErr: true},
		{name: "error - not RFC 9562 variant", kind: TopicID, id: "topc:0192a642-817d-7a3e-c282-d7a282ebd482", wantErr: true},
		{name: "error - the old base64url minter", kind: TopicID, id: "topc:q83vEjRWeJq83vEjRWeJqw", wantErr: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			u, err := ParseID(tt.kind, tt.id)
			if tt.wantErr {
				if KindOf(err) != InvalidContent {
					t.Fatalf("want InvalidContent, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if want := tt.id[len(tt.kind)+1:]; u.String() != want {
				t.Errorf("suffix %s, want %s", u, want)
			}
		})
	}
}

// Ids minted in one process sort in the order they were minted.
func TestNewIDSortsByMint(t *testing.T) {
	prev := NewID(PropID)
	for range 1000 {
		next := NewID(PropID)
		if next <= prev {
			t.Fatalf("%s minted after %s sorts before it", next, prev)
		}
		prev = next
	}
}

// Kinds holds every IDKind constant declared in the package's non-test files,
// whether typed (`X IDKind = "x"`) or a conversion (`X = IDKind("x")`): a
// constant added anywhere in go/store and left out of Kinds fails here.
func TestKindsHoldEveryDeclaredKind(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var declared, listed []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			g, ok := d.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range g.Specs {
				v, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				switch g.Tok {
				case token.CONST:
					if isIDKind(v) {
						for _, n := range v.Names {
							declared = append(declared, n.Name)
						}
					}
				case token.VAR:
					if len(v.Names) == 1 && v.Names[0].Name == "Kinds" {
						for _, e := range v.Values[0].(*ast.CompositeLit).Elts {
							listed = append(listed, e.(*ast.Ident).Name)
						}
					}
				}
			}
		}
	}
	if len(declared) == 0 {
		t.Fatal("no IDKind constants found")
	}
	slices.Sort(declared)
	slices.Sort(listed)
	if !slices.Equal(declared, listed) {
		t.Errorf("Kinds lists %v, go/store declares %v", listed, declared)
	}
}

// isIDKind reports whether a const spec is typed IDKind or converts its value
// with IDKind(...).
func isIDKind(v *ast.ValueSpec) bool {
	if id, ok := v.Type.(*ast.Ident); ok && id.Name == "IDKind" {
		return true
	}
	if len(v.Values) == 1 {
		if c, ok := v.Values[0].(*ast.CallExpr); ok {
			id, ok := c.Fun.(*ast.Ident)
			return ok && id.Name == "IDKind"
		}
	}
	return false
}
