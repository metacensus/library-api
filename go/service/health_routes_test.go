package service

import (
	"net/http"
	"net/http/httptest"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/internal/memstore"
)

func TestHealthcheckReportsTheRuntimesFileCap(t *testing.T) {
	for _, tt := range []struct {
		name string
		rt   *server.Runtime
		want uint32
	}{
		{"success - the default", &server.Runtime{Prefix: routes.Prefix}, uint32(server.DefaultMaxFileBytes)},
		{"success - a set cap", &server.Runtime{Prefix: routes.Prefix, MaxFileBytes: 5 << 20}, 5 << 20},
		{"success - a cap past uint32", &server.Runtime{Prefix: routes.Prefix, MaxFileBytes: 1 << 40}, 1<<32 - 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			mux := http.NewServeMux()
			newInMemory(Config{Store: memstore.New(nil)}).Register(server.StdMux{ServeMux: mux}, tt.rt)
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequest("GET", routes.Prefix+"/healthcheck", nil))
			var got v1.HealthcheckResponse
			decode(t, rec, &got)
			if got.GetMaxFileBytes() != tt.want {
				t.Errorf("maxFileBytes = %d, want %d", got.GetMaxFileBytes(), tt.want)
			}
		})
	}
}

func TestRegisterPanicsOnAnotherFileCap(t *testing.T) {
	h := newInMemory(Config{Store: memstore.New(nil)})
	h.Register(server.StdMux{ServeMux: http.NewServeMux()}, &server.Runtime{Prefix: routes.Prefix, MaxFileBytes: 1 << 20})
	h.Register(server.StdMux{ServeMux: http.NewServeMux()}, &server.Runtime{Prefix: routes.Prefix, MaxFileBytes: 1 << 20})
	defer func() {
		if recover() == nil {
			t.Error("Register with another cap did not panic")
		}
	}()
	h.Register(server.StdMux{ServeMux: http.NewServeMux()}, &server.Runtime{Prefix: routes.Prefix, MaxFileBytes: 2 << 20})
}
