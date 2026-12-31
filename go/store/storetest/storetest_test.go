package storetest

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
	"google.golang.org/protobuf/proto"
)

// The suite proves itself on the in-memory store each way below. Fresh and
// shared show no case leans on an empty store; Soft and Hard show the Hard-only
// cases are sound where they run, so a Soft store's skip hides nothing untested;
// one that is no store.Remover passes with the Remover cases skipped; one that
// is no store.Unsigned reaches its publications through Harness.Unsigned; and
// one that answers Unauthenticated for UnknownKey passes without
// Harness.UnknownKey.
func TestRun_Memstore(t *testing.T) {
	hard := signing.ParticipantPolicy(Origin)
	for _, tt := range []struct {
		name       string
		policy     *signing.Policy
		verify     Verification
		shared     bool
		noRemover  bool
		noUnsigned bool
		lags       bool
	}{
		{name: "soft, fresh per case", verify: Soft},
		{name: "soft, one shared store", verify: Soft, shared: true},
		{name: "hard, fresh per case", policy: &hard, verify: Hard},
		{name: "hard, one shared store", policy: &hard, verify: Hard, shared: true},
		{name: "hard, no Remover", policy: &hard, verify: Hard, noRemover: true},
		{name: "hard, no Unsigned", policy: &hard, verify: Hard, shared: true, noUnsigned: true},
		{name: "hard, no UnknownKey", policy: &hard, verify: Hard, lags: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(tt.policy)
			h := Harness{
				Parallel: !tt.shared,
				Open: func(*testing.T) store.Store {
					switch {
					case tt.noUnsigned:
						return struct {
							store.Store
							store.Remover
						}{shared, shared}
					case tt.shared:
						return shared
					case tt.lags:
						return lagging{memstore.New(tt.policy)}
					case tt.noRemover:
						m := memstore.New(tt.policy)
						return struct {
							store.Store
							store.Unsigned
						}{m, m}
					}
					return memstore.New(tt.policy)
				},
				Signatures:                tt.verify,
				RefusesForeignTopicAuthor: true,
				UnknownKey:                !tt.lags,
			}
			// Tamper reaches into memstore's own maps, so only the plain memstore
			// variants set it; the wrapped ones hide the concrete *memstore.Store.
			if !tt.noUnsigned && !tt.noRemover && !tt.lags {
				h.Tamper = func(_ *testing.T, s store.Store, record proto.Message) func() {
					return s.(*memstore.Store).Tamper(record)
				}
				h.Alter = func(_ *testing.T, s store.Store, record proto.Message) func() {
					return s.(*memstore.Store).Alter(record)
				}
			}
			if tt.noUnsigned {
				h.Unsigned = func(*testing.T) store.Unsigned { return shared }
			}
			Run(t, h)
		})
	}
}

type lagging struct{ *memstore.Store }

func (l lagging) Authenticate(ctx context.Context, keyIDs []string, challenge []byte, assertion *v1.Signature_Assertion) (string, error) {
	id, err := l.Store.Authenticate(ctx, keyIDs, challenge, assertion)
	if store.KindOf(err) == store.UnknownKey {
		return "", store.Unauthenticated
	}
	return id, err
}

func TestRunUnsigned_Memstore(t *testing.T) {
	for _, tt := range []struct {
		name   string
		shared bool
	}{
		{name: "fresh per case"},
		{name: "one shared store", shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(nil)
			RunUnsigned(t, UnsignedHarness{Parallel: !tt.shared, Open: func(*testing.T) store.Unsigned {
				if tt.shared {
					return shared
				}
				return memstore.New(nil)
			}})
		})
	}
}

func TestRunFiles_Memstore(t *testing.T) {
	for _, tt := range []struct {
		name   string
		shared bool
	}{
		{name: "fresh per case"},
		{name: "one shared store", shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(nil)
			RunFiles(t, FilesHarness{Parallel: !tt.shared, Open: func(*testing.T) store.Files {
				if tt.shared {
					return shared
				}
				return memstore.New(nil)
			}})
		})
	}
}

func TestRunBytes_Memstore(t *testing.T) {
	for _, tt := range []struct {
		name   string
		shared bool
	}{
		{name: "fresh per case"},
		{name: "one shared store", shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(nil)
			RunBytes(t, BytesHarness{Parallel: !tt.shared, Open: func(*testing.T) store.Bytes {
				if tt.shared {
					return shared
				}
				return memstore.New(nil)
			}})
		})
	}
}

func TestRunProtocols_Memstore(t *testing.T) {
	for _, tt := range []struct {
		name   string
		shared bool
	}{
		{name: "fresh per case"},
		{name: "one shared store", shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(nil)
			RunProtocols(t, ProtocolsHarness{Parallel: !tt.shared, Open: func(*testing.T) store.Protocols {
				if tt.shared {
					return shared
				}
				return memstore.New(nil)
			}})
		})
	}
}

func TestRunReviews_Memstore(t *testing.T) {
	for _, tt := range []struct {
		name   string
		shared bool
	}{
		{name: "fresh per case"},
		{name: "one shared store", shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(nil)
			RunReviews(t, ReviewsHarness{Parallel: !tt.shared, Open: func(*testing.T) store.Reviews {
				if tt.shared {
					return shared
				}
				return memstore.New(nil)
			}})
		})
	}
}

func TestRunAnalyses_Memstore(t *testing.T) {
	for _, tt := range []struct {
		name   string
		shared bool
	}{
		{name: "fresh per case"},
		{name: "one shared store", shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(nil)
			RunAnalyses(t, AnalysesHarness{Parallel: !tt.shared, Open: func(*testing.T) store.Analyses {
				if tt.shared {
					return shared
				}
				return memstore.New(nil)
			}})
		})
	}
}

func TestRunRuns_Memstore(t *testing.T) {
	for _, tt := range []struct {
		name   string
		shared bool
	}{
		{name: "fresh per case"},
		{name: "one shared store", shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(nil)
			RunRuns(t, RunsHarness{Parallel: !tt.shared, Open: func(*testing.T) store.Runs {
				if tt.shared {
					return shared
				}
				return memstore.New(nil)
			}})
		})
	}
}

func TestRunRunChats_Memstore(t *testing.T) {
	for _, tt := range []struct {
		name   string
		shared bool
	}{
		{name: "fresh per case"},
		{name: "one shared store", shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(nil)
			RunRunChats(t, RunChatsHarness{Parallel: !tt.shared, Open: func(*testing.T) RunChatsStore {
				if tt.shared {
					return shared
				}
				return memstore.New(nil)
			}})
		})
	}
}

func TestRunDeviceLinks_Memstore(t *testing.T) {
	hard := signing.ParticipantPolicy(Origin)
	for _, tt := range []struct {
		name   string
		policy *signing.Policy
		verify Verification
		shared bool
	}{
		{name: "soft, fresh per case", verify: Soft},
		{name: "soft, one shared store", verify: Soft, shared: true},
		{name: "hard, fresh per case", policy: &hard, verify: Hard},
		{name: "hard, one shared store", policy: &hard, verify: Hard, shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(tt.policy)
			RunDeviceLinks(t, DeviceLinksHarness{Parallel: !tt.shared, Signatures: tt.verify, Open: func(*testing.T) store.DeviceLinks {
				if tt.shared {
					return shared
				}
				return memstore.New(tt.policy)
			}})
		})
	}
}

func TestRunKeyRequests_Memstore(t *testing.T) {
	hard := signing.ParticipantPolicy(Origin)
	for _, tt := range []struct {
		name   string
		policy *signing.Policy
		verify Verification
		shared bool
	}{
		{name: "soft, fresh per case", verify: Soft},
		{name: "soft, one shared store", verify: Soft, shared: true},
		{name: "hard, fresh per case", policy: &hard, verify: Hard},
		{name: "hard, one shared store", policy: &hard, verify: Hard, shared: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			shared := memstore.New(tt.policy)
			RunKeyRequests(t, KeyRequestsHarness{Parallel: !tt.shared, Signatures: tt.verify, Open: func(*testing.T) store.KeyRequests {
				if tt.shared {
					return shared
				}
				return memstore.New(tt.policy)
			}})
		})
	}
}

// lockedRequests serializes a memstore's spends, as lockedLinks does its
// claims.
type lockedRequests struct {
	mu sync.Mutex
	store.KeyRequests
}

func (l *lockedRequests) SpendKeyRequest(ctx context.Context, spend store.KeyRequestSpend) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.KeyRequests.SpendKeyRequest(ctx, spend)
}

func TestRunKeyRequests_Concurrent(t *testing.T) {
	RunKeyRequests(t, KeyRequestsHarness{Parallel: true, Signatures: Soft, Concurrent: true, Open: func(*testing.T) store.KeyRequests {
		return &lockedRequests{KeyRequests: memstore.New(nil)}
	}})
}

// lockedLinks serializes a memstore, which is not safe for concurrent use, so
// that the concurrent case runs against something sound.
type lockedLinks struct {
	mu sync.Mutex
	store.DeviceLinks
}

func (l *lockedLinks) ClaimDeviceLink(ctx context.Context, id string, claim *v1.DeviceLinkClaim) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.DeviceLinks.ClaimDeviceLink(ctx, id, claim)
}

func TestRunDeviceLinks_Concurrent(t *testing.T) {
	RunDeviceLinks(t, DeviceLinksHarness{Parallel: true, Signatures: Soft, Concurrent: true, Open: func(*testing.T) store.DeviceLinks {
		return &lockedLinks{DeviceLinks: memstore.New(nil)}
	}})
}

// lockedRunChats serializes a memstore's run writes, as lockedLinks does.
type lockedRunChats struct {
	mu sync.Mutex
	RunChatsStore
}

func (l *lockedRunChats) UpdateApprovedRun(ctx context.Context, record *v1.ApprovedRun, expected uint32) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.RunChatsStore.UpdateApprovedRun(ctx, record, expected)
}

func (l *lockedRunChats) SendRunChatMessage(ctx context.Context, m *v1.RunChatMessage) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.RunChatsStore.SendRunChatMessage(ctx, m)
}

func (l *lockedRunChats) ReplyRunChatMessage(ctx context.Context, m *v1.RunChatMessage) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.RunChatsStore.ReplyRunChatMessage(ctx, m)
}

func TestRunRuns_Concurrent(t *testing.T) {
	RunRuns(t, RunsHarness{Parallel: true, Concurrent: true, Open: func(*testing.T) store.Runs {
		return &lockedRunChats{RunChatsStore: memstore.New(nil)}
	}})
}

func TestRunRunChats_Concurrent(t *testing.T) {
	RunRunChats(t, RunChatsHarness{Parallel: true, Concurrent: true, Open: func(*testing.T) RunChatsStore {
		return &lockedRunChats{RunChatsStore: memstore.New(nil)}
	}})
}

// lockedAnalyses serializes a memstore's chat writes, as lockedLinks does.
type lockedAnalyses struct {
	mu sync.Mutex
	store.Analyses
}

func (l *lockedAnalyses) SendAnalysisChatMessage(ctx context.Context, m *v1.AnalysisChatMessage) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.Analyses.SendAnalysisChatMessage(ctx, m)
}

func (l *lockedAnalyses) ReplyAnalysisChatMessage(ctx context.Context, m *v1.AnalysisChatMessage) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.Analyses.ReplyAnalysisChatMessage(ctx, m)
}

func TestRunAnalyses_Concurrent(t *testing.T) {
	RunAnalyses(t, AnalysesHarness{Concurrent: true, Open: func(*testing.T) store.Analyses {
		return &lockedAnalyses{Analyses: memstore.New(nil)}
	}})
}

func TestHarness_Validate(t *testing.T) {
	open := func(*testing.T) store.Store { return memstore.New(nil) }
	for _, tt := range []struct {
		name    string
		harness Harness
		wantErr bool
	}{
		{name: "error - no Open", harness: Harness{Signatures: Soft}, wantErr: true},
		{name: "error - Signatures undeclared", harness: Harness{Open: open}, wantErr: true},
		{name: "error - Signatures out of range", harness: Harness{Open: open, Signatures: Hard + 1}, wantErr: true},
		{name: "success - Soft", harness: Harness{Open: open, Signatures: Soft}},
		{name: "success - Hard", harness: Harness{Open: open, Signatures: Hard}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.harness.validate(); (err != nil) != tt.wantErr {
				t.Errorf("validate() = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

// A store.Store, store.Remover, store.Unsigned, store.Bytes, store.Protocols,
// store.Reviews, store.Analyses, store.Runs, store.RunChats, store.DeviceLinks or store.KeyRequests method with no cases would land unchecked; a table keyed by a
// method that no longer exists would never run.
func TestSuiteCoversEveryStoreMethod(t *testing.T) {
	for _, tt := range []struct {
		name    string
		methods []string
		suite   map[string][]storeCase
	}{
		{name: "Run", methods: storeMethods(), suite: suite},
		{name: "RunUnsigned", methods: unsignedMethods(), suite: unsignedSuite},
		{name: "RunFiles", methods: filesMethods(), suite: filesSuite},
		{name: "RunBytes", methods: bytesMethods(), suite: bytesSuite},
		{name: "RunProtocols", methods: protocolsMethods(), suite: protocolsSuite},
		{name: "RunReviews", methods: reviewsMethods(), suite: reviewsSuite},
		{name: "RunAnalyses", methods: analysesMethods(), suite: analysesSuite},
		{name: "RunRuns", methods: runsMethods(), suite: runsSuite},
		{name: "RunRunChats", methods: runChatsMethods(), suite: runChatsSuite},
		{name: "RunDeviceLinks", methods: deviceLinksMethods(), suite: deviceLinksSuite},
		{name: "RunKeyRequests", methods: keyRequestsMethods(), suite: keyRequestsSuite},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, m := range tt.methods {
				if len(tt.suite[m]) == 0 {
					t.Errorf("%s has no conformance cases", m)
				}
			}
			for m := range tt.suite {
				if !slices.Contains(tt.methods, m) {
					t.Errorf("the suite has cases for %s, which the interfaces it runs do not declare", m)
				}
			}
		})
	}
}

func TestEveryPromiseIsQuoted(t *testing.T) {
	var doc strings.Builder
	for _, f := range []string{"doc.go", "store.go", "unsigned.go", "files.go", "bytes.go", "protocols.go", "reviews.go", "analyses.go", "runs.go", "run_chats.go", "device_links.go", "key_requests.go", "errors.go", "form.go", "window.go"} {
		b, err := os.ReadFile(filepath.Join("..", f))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(b), "\n") {
			if text, ok := strings.CutPrefix(strings.TrimSpace(line), "//"); ok {
				doc.WriteString(text + " ")
			}
		}
	}
	quoted := normalize(doc.String())

	var promises []string
	for _, s := range []map[string][]storeCase{suite, unsignedSuite, filesSuite, bytesSuite, protocolsSuite, reviewsSuite, analysesSuite, runsSuite, runChatsSuite, deviceLinksSuite, keyRequestsSuite} {
		for _, cases := range s {
			for _, c := range cases {
				promises = append(promises, c.promise)
			}
		}
	}
	for _, p := range promises {
		if p == "" || !strings.Contains(quoted, normalize(p)) {
			t.Errorf("promise %q is not quoted from go/store's doc comments", p)
		}
	}
}

func normalize(s string) string { return strings.Join(strings.Fields(s), " ") }
