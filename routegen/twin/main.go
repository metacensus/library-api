// Command twin compares this contract's generator toolchain and wire.go with
// a sibling contract's checkout, and exits 1 naming each difference.
//
// Run it from routegen with the sibling's root as the argument:
//
//	cd routegen && GOWORK=off go run ./twin <other contract root>
//
// It compares, for the root module and routegen's: the go and toolchain
// directives; the versions of github.com/bufbuild/buf and
// google.golang.org/protobuf; the tool directives; and go/contract/wire.go
// compared as tokens, so its package doc and prose are not compared.
package main

import (
	"fmt"
	"go/scanner"
	"go/token"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

const (
	bufPath      = "github.com/bufbuild/buf"
	protobufPath = "google.golang.org/protobuf"
	absent       = "(none)"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: twin <other contract root>")
		os.Exit(2)
	}
	diffs, err := compare("..", os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "twin:", err)
		os.Exit(2)
	}
	os.Exit(report(os.Stdout, diffs))
}

func report(w io.Writer, diffs []string) int {
	for _, d := range diffs {
		fmt.Fprintln(w, d)
	}
	if len(diffs) > 0 {
		return 1
	}
	return 0
}

// compare returns one line per difference between two contract roots.
func compare(a, b string) ([]string, error) {
	var diffs []string
	for _, mod := range []struct{ name, dir string }{{"root", "."}, {"routegen", "routegen"}} {
		fa, err := modFacts(filepath.Join(a, mod.dir, "go.mod"))
		if err != nil {
			return nil, err
		}
		fb, err := modFacts(filepath.Join(b, mod.dir, "go.mod"))
		if err != nil {
			return nil, err
		}
		for _, k := range []string{"go", "toolchain", bufPath, protobufPath, "tool"} {
			if fa[k] != fb[k] {
				diffs = append(diffs, fmt.Sprintf("%s go.mod %s: %s != %s", mod.name, k, fa[k], fb[k]))
			}
		}
	}
	wa, err := wireText(filepath.Join(a, "go/contract/wire.go"))
	if err != nil {
		return nil, err
	}
	wb, err := wireText(filepath.Join(b, "go/contract/wire.go"))
	if err != nil {
		return nil, err
	}
	if wa != wb {
		diffs = append(diffs, "go/contract/wire.go differs"+firstDiff(wa, wb))
	}
	return diffs, nil
}

// modFacts reads the directives a twin pins from a go.mod file. A directive
// the file lacks reads as absent; tool directives are one sorted list.
func modFacts(path string) (map[string]string, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	facts := map[string]string{"go": absent, "toolchain": absent, bufPath: absent, protobufPath: absent}
	var tools []string
	block := ""
	for _, line := range strings.Split(string(src), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if f[0] == ")" {
			block = ""
			continue
		}
		if block == "" && len(f) == 2 && f[1] == "(" {
			block = f[0]
			continue
		}
		verb, args := block, f
		if block == "" {
			verb, args = f[0], f[1:]
		}
		switch {
		case verb == "go" || verb == "toolchain":
			facts[verb] = args[0]
		case verb == "tool":
			tools = append(tools, args[0])
		case verb == "require" && len(args) >= 2:
			if _, ok := facts[args[0]]; ok {
				facts[args[0]] = args[1]
			}
		}
	}
	sort.Strings(tools)
	facts["tool"] = strings.Join(tools, " ")
	if len(tools) == 0 {
		facts["tool"] = absent
	}
	return facts, nil
}

// wireText is the file's tokens, one per line. The scanner skips comments, so
// the package doc, prose and the lines they occupy are not compared.
func wireText(path string) (string, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	fset := token.NewFileSet()
	file := fset.AddFile(path, fset.Base(), len(src))
	var s scanner.Scanner
	var scanErr error
	s.Init(file, src, func(pos token.Position, msg string) { scanErr = fmt.Errorf("%s: %s", pos, msg) }, 0)
	var buf strings.Builder
	for {
		_, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		fmt.Fprintf(&buf, "%s %s\n", tok, lit)
	}
	return buf.String(), scanErr
}

func firstDiff(a, b string) string {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(la) || i < len(lb); i++ {
		var x, y string
		if i < len(la) {
			x = la[i]
		}
		if i < len(lb) {
			y = lb[i]
		}
		if x != y {
			return fmt.Sprintf(" at line %d: %q != %q", i+1, x, y)
		}
	}
	return ""
}
