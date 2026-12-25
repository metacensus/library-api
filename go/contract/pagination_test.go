package contract_test

import (
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
)

// A list that pages takes page_size (uint32) and page_token (string) on its
// request and answers next_page_token (string) beside items. No route pages
// yet, so the triple appears nowhere and every other page word needs a reason.
func TestPaginationShape(t *testing.T) {
	pageWords := map[string]bool{
		"page": true, "page_size": true, "page_token": true, "next_page_token": true,
		"total_count": true, "total_size": true, "next_cursor": true,
		"count": true, "offset": true, "limit": true,
		"cursor": true, "per_page": true, "skip": true, "take": true, "total": true,
	}

	// The legitimate uses of those words on this surface.
	allowed := map[string]bool{
		// The field of an arm row that holds its denominator.
		"metacensus.v1.AnalysisCounts.total": true,
		// The page of a publication version a datum lies on.
		"metacensus.v1.Anchor.page":      true,
		"metacensus.v1.Anchor.Quad.page": true,
	}

	// The messages that page: none yet. A route that pages is added here
	// beside its request and response, whose types the loop below then holds.
	paging := map[protoreflect.FullName]bool{}

	forEachContractMessage(t, func(md protoreflect.MessageDescriptor) {
		fields := md.Fields()
		for i := 0; i < fields.Len(); i++ {
			fd := fields.Get(i)
			name := string(fd.Name())
			if !pageWords[name] || allowed[string(fd.FullName())] {
				continue
			}
			if !paging[md.FullName()] {
				t.Errorf("%s: %q is a page word and no route pages yet. Rename it if it "+
					"means something else, allow-list it here with its meaning, or add "+
					"the message to the paging set.", md.FullName(), name)
				continue
			}
			switch name {
			case "page_size":
				if fd.Kind() != protoreflect.Uint32Kind || fd.IsList() {
					t.Errorf("%s.page_size is %s, want uint32", md.FullName(), fd.Kind())
				}
			case "page_token", "next_page_token":
				if fd.Kind() != protoreflect.StringKind || fd.IsList() {
					t.Errorf("%s.%s is %s, want string", md.FullName(), name, fd.Kind())
				}
			default:
				t.Errorf("%s.%s: a page is page_size, page_token and next_page_token only", md.FullName(), name)
			}
		}
	})
}
