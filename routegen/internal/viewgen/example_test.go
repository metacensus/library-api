package viewgen

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/metacensus/library-api/go/contract"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/routegen/internal/model"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
)

var id = regexp.MustCompile(`"([a-z]+):([0-9a-f-]{36})"`)

// Both instances of every example decode as the contract's JSON into their
// own message, and every id in them is one go/store would accept.
func TestExamplesAreWire(t *testing.T) {
	routes, err := model.Walk()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range routes {
		for _, md := range []protoreflect.MessageDescriptor{r.Descriptor.Input(), r.Descriptor.Output()} {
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
						if _, err := store.ParseID(store.IDKind(m[1]), m[1]+":"+m[2]); err != nil {
							t.Errorf("%s: %v", m[0], err)
						}
					}
				})
			}
		}
	}
}
