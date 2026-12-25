package contract_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

// goDir is the Go tree under the repository root, relative to this package.
const goDir = ".."

// sessionCode is the session code under goDir, which another team owns and
// which names its codes as it chooses.
var sessionCode = []string{"auth", filepath.Join("service", "auth_routes.go")}

// literalCodes lists, as file:line, each string literal passed where a refusal
// code goes: the Code of a server.Error literal, or an argument a function
// declares as a routes.Code.
func literalCodes(fset *token.FileSet, files []*ast.File) []string {
	params := map[string][]int{} // function name → indexes of its routes.Code parameters
	for _, f := range files {
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok {
				continue
			}
			i := 0
			for _, field := range fn.Type.Params.List {
				n := max(len(field.Names), 1)
				if isSelector(field.Type, "routes", "Code") {
					for k := range n {
						params[fn.Name.Name] = append(params[fn.Name.Name], i+k)
					}
				}
				i += n
			}
		}
	}
	var found []string
	flag := func(e ast.Expr) {
		if lit, ok := e.(*ast.BasicLit); ok && lit.Kind == token.STRING {
			p := fset.Position(lit.Pos())
			found = append(found, fmt.Sprintf("%s:%d %s", p.Filename, p.Line, lit.Value))
		}
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CompositeLit:
				if isSelector(n.Type, "server", "Error") || (f.Name.Name == "server" && isIdent(n.Type, "Error")) {
					for _, el := range n.Elts {
						if kv, ok := el.(*ast.KeyValueExpr); ok && isIdent(kv.Key, "Code") {
							flag(kv.Value)
						}
					}
				}
			case *ast.CallExpr:
				name := ""
				switch fun := n.Fun.(type) {
				case *ast.Ident:
					name = fun.Name
				case *ast.SelectorExpr:
					name = fun.Sel.Name
				}
				for _, i := range params[name] {
					if i < len(n.Args) {
						flag(n.Args[i])
					}
				}
			}
			return true
		})
	}
	return found
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

func isSelector(e ast.Expr, pkg, name string) bool {
	sel, ok := e.(*ast.SelectorExpr)
	return ok && isIdent(sel.X, pkg) && sel.Sel.Name == name
}

func TestLiteralCodesAreFound(t *testing.T) {
	const src = `package service

func badRequest(code routes.Code, msg string) *server.Error { return nil }

func f() {
	_ = &server.Error{Status: 400, Code: "run_invalid"}
	_ = server.Errorf(400, "run_invalid", "x")
	_ = badRequest("run_invalid", "x")
	_ = badRequest(routes.CodeRunInvalid, "x")
	_ = &server.Error{Code: routes.CodeRunInvalid}
}

func Errorf(status int, code routes.Code, format string, args ...any) *server.Error { return nil }
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := literalCodes(fset, []*ast.File{f})
	want := []string{`x.go:6 "run_invalid"`, `x.go:7 "run_invalid"`, `x.go:8 "run_invalid"`}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("literalCodes =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRefusalCodesAreConstants holds that handler code names a refusal code by
// its routes constant, so a code Failure does not list fails to compile.
func TestRefusalCodesAreConstants(t *testing.T) {
	fset := token.NewFileSet()
	var files []*ast.File
	err := filepath.WalkDir(goDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(goDir, path)
		for _, s := range sessionCode {
			if rel == s {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		if !ast.IsGenerated(f) {
			files = append(files, f)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range literalCodes(fset, files) {
		t.Errorf("%s: a refusal code is named by its routes constant, as routes.CodeNotFound", at)
	}
}
