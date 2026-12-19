package viewgen

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	"github.com/metacensus/library-api/go/contract"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/routegen/internal/model"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

var id = regexp.MustCompile(`"([a-z_-]+):([0-9a-f-]{36})"`)

var wholeID = regexp.MustCompile(`^([a-z_-]+):[0-9a-f-]{36}$`)

// Both instances of every example decode as the contract's JSON into their
// own message, and every id in them is one go/store would accept.
func TestExamplesAreWire(t *testing.T) {
	routes, err := model.Walk()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range routes {
		for _, md := range shown(r) {
			for _, second := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/second=%t", md.Name(), second), func(t *testing.T) {
					b, err := example(md.FullName(), second)
					if err != nil {
						t.Fatal(err)
					}
					if err := contract.Unmarshal(b, dynamicpb.NewMessage(md)); err != nil {
						t.Errorf("does not decode: %v\n%s", err, b)
					}
					for _, m := range id.FindAllStringSubmatch(string(b), -1) {
						if !isStoreKind(store.IDKind(m[1])) {
							t.Errorf("%s: %q is not a go/store kind", m[0], m[1])
							continue
						}
						if _, err := store.ParseID(store.IDKind(m[1]), m[1]+":"+m[2]); err != nil {
							t.Errorf("%s: %v", m[0], err)
						}
					}
				})
			}
		}
	}
}

func isStoreKind(k store.IDKind) bool {
	return slices.Contains(store.Kinds, k)
}

// idKinds names every kind go/store declares and no other.
func TestIDKindsAreGoStoreKinds(t *testing.T) {
	named := map[store.IDKind]bool{}
	for name, k := range idKinds {
		named[k] = true
		if !isStoreKind(k) {
			t.Errorf("idKinds[%q] = %q is not in store.Kinds", name, k)
		}
	}
	for _, k := range store.Kinds {
		if !named[k] {
			t.Errorf("store kind %q is named by no idKinds entry", k)
		}
	}
}

// Where go/contract/testdata holds the wire form of a route's output, each id
// in its example has the kind the fixture's id at the same JSON path has.
func TestExampleIDKindsMatchWireFixtures(t *testing.T) {
	routes, err := model.Walk()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[protoreflect.FullName]bool{}
	compared := 0
	for _, r := range routes {
		out := r.Descriptor.Output()
		if r.Raw() || seen[out.FullName()] {
			continue
		}
		seen[out.FullName()] = true
		var fixtures []string
		for _, pattern := range []string{string(out.Name()) + ".json", string(out.Name()) + "-*.json"} {
			files, err := filepath.Glob(filepath.Join("..", "..", "..", "go", "contract", "testdata", "*", pattern))
			if err != nil {
				t.Fatal(err)
			}
			fixtures = append(fixtures, files...)
		}
		if len(fixtures) == 0 {
			continue
		}
		// The kinds every fixture of the output holds, by path.
		kinds := map[string]map[string]bool{}
		for _, file := range fixtures {
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var want any
			if err := json.Unmarshal(raw, &want); err != nil {
				t.Fatalf("%s: %v", file, err)
			}
			kindsAt("$", want, kinds)
		}
		for _, second := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/second=%t", out.Name(), second), func(t *testing.T) {
				b, err := example(out.FullName(), second)
				if err != nil {
					t.Fatal(err)
				}
				var got any
				if err := json.Unmarshal(b, &got); err != nil {
					t.Fatal(err)
				}
				compared += compareKinds(t, string(out.Name()), "$", got, kinds)
			})
		}
	}
	if compared == 0 {
		t.Error("no example id was compared with a fixture")
	}
}

// kindsAt collects the kinds of the ids, and "" for each other non-empty string, in v by JSON path, an array's items
// sharing one path: a list may hold records of several kinds.
func kindsAt(path string, v any, into map[string]map[string]bool) {
	switch v := v.(type) {
	case map[string]any:
		for k, c := range v {
			kindsAt(path+"."+k, c, into)
		}
	case []any:
		for _, c := range v {
			kindsAt(path+"[]", c, into)
		}
	case string:
		kind, ok := idKind(v)
		if !ok && v == "" {
			return // an unset field says nothing of what it holds
		}
		if into[path] == nil {
			into[path] = map[string]bool{}
		}
		into[path][kind] = true // "" for a string that is not an id
	}
}

// compareKinds reports each id of an example whose kind is not among those the
// fixture holds at its path. A path the fixture holds no id at is not compared.
// It returns the ids compared.
func compareKinds(t *testing.T, file, path string, got any, want map[string]map[string]bool) int {
	t.Helper()
	switch g := got.(type) {
	case map[string]any:
		n := 0
		for k, v := range g {
			n += compareKinds(t, file, path+"."+k, v, want)
		}
		return n
	case []any:
		n := 0
		for _, v := range g {
			n += compareKinds(t, file, path+"[]", v, want)
		}
		return n
	case string:
		kind, ok := idKind(g)
		kinds := want[path]
		if !ok || kinds == nil {
			return 0
		}
		if !kinds[kind] {
			t.Errorf("%s: id at %s has kind %q, the wire fixture's has %q (\"\" for a string that is not an id)", file, path, kind, slices.Sorted(maps.Keys(kinds)))
		}
		return 1
	}
	return 0
}

// idKind is the kind of s when s is exactly an id.
func idKind(s string) (string, bool) {
	m := wholeID.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	return m[1], true
}
