package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	rootMod = "module x\n\ngo 1.27.5\n\nrequire google.golang.org/protobuf v1.36.12\n"
	genMod  = "module x/routegen\n\ngo 1.27.5\ntoolchain go1.27.5\n\ntool (\n\tgithub.com/bufbuild/buf/cmd/buf\n\tgoogle.golang.org/protobuf/cmd/protoc-gen-go\n)\n\nrequire (\n\tgithub.com/bufbuild/buf v1.57.2 // indirect\n\tgoogle.golang.org/protobuf v1.36.12\n)\n"
	wire    = "// Package contract is documented.\npackage contract\n\n// Marshal encodes.\nfunc Marshal() {}\n\ntype T struct {\n\tA int\n\tB int\n}\n"
)

type fixture struct{ root, routegen, wire string }

func (f fixture) write(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":              f.root,
		"routegen/go.mod":     f.routegen,
		"go/contract/wire.go": f.wire,
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCompare(t *testing.T) {
	base := fixture{rootMod, genMod, wire}
	tests := []struct {
		name string
		mod  func(fixture) fixture
		want string // substring of the one difference; empty means equal
	}{
		{"equal", func(f fixture) fixture { return f }, ""},
		{"comments and doc ignored", func(f fixture) fixture {
			f.wire = "// Another package doc.\npackage contract\n\n// Other prose.\nfunc Marshal() {} // trailing\n\ntype T struct {\n\tA int\n\tB int\n}\n"
			return f
		}, ""},
		{"comment line in a body ignored", func(f fixture) fixture {
			f.wire = strings.Replace(f.wire, "\tA int\n", "\tA int\n\t// note\n", 1)
			return f
		}, ""},
		{"root go", func(f fixture) fixture { f.root = strings.Replace(f.root, "go 1.27.5", "go 1.27.4", 1); return f }, "root go.mod go:"},
		{"routegen go", func(f fixture) fixture {
			f.routegen = strings.Replace(f.routegen, "go 1.27.5\n", "go 1.27.4\n", 1)
			return f
		}, "routegen go.mod go:"},
		{"toolchain", func(f fixture) fixture { f.routegen = strings.Replace(f.routegen, "go1.27.5", "go1.27.6", 1); return f }, "routegen go.mod toolchain:"},
		{"toolchain absent", func(f fixture) fixture {
			f.routegen = strings.Replace(f.routegen, "toolchain go1.27.5\n", "", 1)
			return f
		}, "toolchain: go1.27.5 != (none)"},
		{"buf", func(f fixture) fixture { f.routegen = strings.Replace(f.routegen, "v1.57.2", "v1.58.0", 1); return f }, "github.com/bufbuild/buf:"},
		{"protobuf", func(f fixture) fixture { f.root = strings.Replace(f.root, "v1.36.12", "v1.36.11", 1); return f }, "root go.mod google.golang.org/protobuf:"},
		{"tool", func(f fixture) fixture {
			f.routegen = strings.Replace(f.routegen, "\tgoogle.golang.org/protobuf/cmd/protoc-gen-go\n", "", 1)
			return f
		}, "routegen go.mod tool:"},
		{"wire", func(f fixture) fixture { f.wire = strings.Replace(f.wire, "Marshal()", "Unmarshal()", 1); return f }, "go/contract/wire.go differs"},
	}
	a := base.write(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diffs, err := compare(a, tt.mod(base).write(t))
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			code := report(&out, diffs)
			if tt.want == "" {
				if code != 0 || len(diffs) != 0 {
					t.Fatalf("want equal, got %d: %v", code, diffs)
				}
				return
			}
			if code != 1 || len(diffs) != 1 || !strings.Contains(diffs[0], tt.want) {
				t.Fatalf("want one difference containing %q, got %d: %v", tt.want, code, diffs)
			}
		})
	}
}
