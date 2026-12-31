package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
	"github.com/metacensus/library-api/go/kit"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/internal/memstore"
)

// todayAccess is who may call each route, written out apart from the gates
// table, so a change to that table that changes who may call a route fails
// TestGatesAnswerAsPinned.
var todayAccess = map[string]access{
	"Healthcheck":         Open,
	"ListInstitutionKeys": Open,

	"CreateLoginChallenge": Cookie,
	"Login":                Cookie,
	"SignUp":               Cookie,
	"Refresh":              Cookie,
	"Logout":               Cookie,

	"CreateDeviceLink":           Optional,
	"GetDeviceLink":              Optional,
	"LookupDeviceLink":           Optional,
	"CreateDeviceLinkClaim":      Optional,
	"CreateDeviceLinkPossession": Optional,

	"CreateKeyRequest":        Optional,
	"GetKeyRequest":           Optional,
	"CreateKeyRequestSession": Cookie,

	"ListAnalysisSpecs":          Member,
	"GetAnalysisSpec":            Member,
	"CreateAnalysisSpec":         Member,
	"UpdateAnalysisSpec":         Member,
	"SetAnalysisConfirmation":    Member,
	"ListAnalyses":               Member,
	"GetAnalysis":                Member,
	"CreateAnalysis":             Member,
	"SendAnalysisChatMessage":    Member,
	"ListAnalysisChatMessages":   Member,
	"GetAnalysisSession":         Member,
	"ListPaperFilters":           Member,
	"GetPaperFilter":             Member,
	"CreatePaperFilter":          Member,
	"UpdatePaperFilter":          Member,
	"PreviewPaperFilter":         Member,
	"CreateProtocol":             Member,
	"UpdateProtocol":             Member,
	"CreateProtocolRegistration": Member,
	"ListQuestions":              Member,
	"GetQuestion":                Member,
	"SetHold":                    Member,
	"ListAnswers":                Member,
	"SetAnswer":                  Member,
	"ListGrades":                 Member,
	"SetGrade":                   Member,
	"SetQuestionPaperFilter":     Member,
	"ListRuns":                   Member,
	"GetRun":                     Member,
	"CreateRun":                  Member,
	"ListResults":                Member,
	"GetResult":                  Member,
	"CreateResult":               Member,
	"ListVocabularies":           Member,
	"CreateVocabulary":           Member,
	"ListReviewSets":             Member,
	"CreateReviewSet":            Member,
	"ListJudgments":              Member,
	"CreateJudgment":             Member,
	"GetApprovedRun":             Member,
	"UpdateApprovedRun":          Member,
	"SendRunChatMessage":         Member,
}

// handlerMember are the Session routes whose handler asks membership:
// ListRunChatMessages, whose handler asks membership of every caller but the
// run worker; CreateProp asks it only of a GuidelineStatement, which
// guideline_test.go holds.
var handlerMember = map[string]bool{
	"ListRunChatMessages": true,
}

// accessOf is todayAccess with every route it does not name a Session one.
func accessOf(rpc string) access {
	if a, ok := todayAccess[rpc]; ok {
		return a
	}
	return Session
}

// TestGatesAnswerAsPinned pins, route by route, what a caller with no session,
// a non-member naming an unknown topic, and a non-member naming a held topic
// are answered, with every backend configured.
func TestGatesAnswerAsPinned(t *testing.T) {
	m := memstore.New(nil)
	cfg := Config{
		Store: m, Reviews: m, Protocols: m, Analyses: m, Runs: m, RunChats: m,
		Files: m, Bytes: m, DeviceLinks: m, KeyRequests: m, RateLimits: RateLimits{Disabled: true},
	}
	member := signedUpWith(t, cfg)
	mux := member.mux
	topic := member.topic()
	outsider := signedUpOn(t, mux, "grace@example.com")

	probe := func(r routes.Route, c *client, topicID string) *httptest.ResponseRecorder {
		path := r.Path
		for _, p := range r.Params {
			v := "x"
			if p == "topicId" {
				v = topicID
			}
			path = strings.Replace(path, "{"+p+"}", v, 1)
		}
		body := strings.NewReader("")
		switch {
		case r.Signed && hasParam(r, "topicId"):
			// A signed route binds its content's topic to the path's before
			// the handler runs.
			content := `"topicId":"` + topicID + `"`
			for _, p := range r.Params {
				if p != "topicId" {
					content += `,"` + p + `":"x"`
				}
			}
			body = strings.NewReader(`{"content":{` + content + `},"userSignature":{}}`)
		case r.Method == http.MethodPost:
			body = strings.NewReader("{}")
		}
		req := httptest.NewRequest(r.Method, r.Prefix+path, body)
		if c != nil {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	for _, r := range routes.Routes {
		t.Run(r.RPC, func(t *testing.T) {
			a := accessOf(r.RPC)
			anon := probe(r, nil, topic).Code
			switch a {
			case Session, Member:
				if anon != http.StatusUnauthorized {
					t.Errorf("without a session: %d, want 401", anon)
				}
			default:
				if anon == http.StatusUnauthorized && !answers401Alone[r.RPC] {
					t.Errorf("without a session: 401 from a %v route", a)
				}
			}
			if !hasParam(r, "topicId") {
				return
			}
			unknown := probe(r, outsider, "no-such-topic").Code
			held := probe(r, outsider, topic)
			if a == Member {
				if in := probe(r, member, topic); in.Code == http.StatusUnauthorized || in.Code == http.StatusForbidden || strings.Contains(in.Body.String(), string(routes.CodeNotMember)) {
					t.Errorf("a member naming their topic: %d %s", in.Code, in.Body)
				}
			}
			if a == Member || handlerMember[r.RPC] {
				if unknown != http.StatusNotFound {
					t.Errorf("a non-member naming an unknown topic: %d, want 404", unknown)
				}
				if held.Code != http.StatusForbidden || !strings.Contains(held.Body.String(), string(routes.CodeNotMember)) {
					t.Errorf("a non-member naming a held topic: %d %s, want 403 %s", held.Code, held.Body, routes.CodeNotMember)
				}
				return
			}
			if strings.Contains(held.Body.String(), string(routes.CodeNotMember)) {
				t.Errorf("a non-member naming a held topic: %d %s from a %v route", held.Code, held.Body, a)
			}
		})
	}
}

// answers401Alone are the routes without a session gate whose handler itself
// answers 401 to a request with no session or no refresh cookie.
var answers401Alone = map[string]bool{
	"Login":                 true,
	"Refresh":               true,
	"LookupDeviceLink":      true,
	"CreateDeviceLinkClaim": true,
}

func hasParam(r routes.Route, name string) bool {
	for _, p := range r.Params {
		if p == name {
			return true
		}
	}
	return false
}

// TestEveryRouteHasAGate: every route of the manifest has a gate, each gate
// names a route, and a Member gate reads its route's path parameter; New
// refuses a table that misses a route.
func TestEveryRouteHasAGate(t *testing.T) {
	if err := checkGates(gates, routes.Routes); err != nil {
		t.Fatal(err)
	}
	for rpc, g := range gates {
		if want := accessOf(rpc); g.kind != want {
			t.Errorf("%s is gated %v, pinned %v", rpc, g.kind, want)
		}
	}

	missing := maps.Clone(gates)
	delete(missing, "GetRun")
	if err := checkGates(missing, routes.Routes); err == nil || !strings.Contains(err.Error(), "GetRun has no gate") {
		t.Errorf("a table without GetRun: %v, want GetRun named", err)
	}
	bodyTopic := maps.Clone(gates)
	bodyTopic["GetRun"] = gate{kind: Member, topic: "content.topicId"}
	if err := checkGates(bodyTopic, routes.Routes); err == nil || !strings.Contains(err.Error(), "not its path parameter") {
		t.Errorf("a Member gate off the path: %v, want it refused", err)
	}

	held := gates["GetRun"]
	delete(gates, "GetRun")
	defer func() {
		gates["GetRun"] = held
		if got := fmt.Sprint(recover()); !strings.Contains(got, "GetRun has no gate") {
			t.Errorf("New panicked with %q, want GetRun named", got)
		}
	}()
	newInMemory(Config{Store: memstore.New(nil)})
}

// TestMemberGateAnswersBeforeABackendOrABody: a non-member is refused 403
// ahead of a backend the service lacks and of a body that does not bind.
func TestMemberGateAnswersBeforeABackendOrABody(t *testing.T) {
	m := memstore.New(nil)
	member := signedUpWith(t, Config{Store: m})
	topic := member.topic()
	outsider := signedUpOn(t, member.mux, "grace@example.com")
	for _, tt := range []struct {
		name, method, path, body string
	}{
		{name: "no runs backend", method: "GET", path: "/topic/" + topic + "/run"},
		{name: "no reviews backend", method: "GET", path: "/topic/" + topic + "/question"},
		{name: "no analyses backend", method: "GET", path: "/topic/" + topic + "/analysis"},
		{name: "a body that does not decode", method: "POST", path: "/topic/" + topic + "/protocol", body: "{"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, routes.Prefix+tt.path, strings.NewReader(tt.body))
			req.Header.Set("Authorization", "Bearer "+outsider.token)
			rec := httptest.NewRecorder()
			member.mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden || errorCode(t, rec) != string(routes.CodeNotMember) {
				t.Errorf("%d %s, want 403 not_member", rec.Code, rec.Body)
			}
		})
	}
}

// topicFails is a store whose GetTopic fails once fail is set, which a Member
// gate answers 500.
type topicFails struct {
	store.Store
	fail bool
}

func (s *topicFails) GetTopic(ctx context.Context, id string) (*v1.TopicSigned, error) {
	if s.fail {
		return nil, errors.New("the topic table is gone")
	}
	return s.Store.GetTopic(ctx, id)
}

// TestMemberGate5xxLogsItsRequestID: a Member gate's 5xx logs its cause under
// the request id its access line carries.
func TestMemberGate5xxLogsItsRequestID(t *testing.T) {
	st := &topicFails{Store: memstore.New(nil)}
	var logs bytes.Buffer
	mux := kit.Handler(kit.NewLogger(&logs), mount(newInMemory(Config{Store: st, Now: func() time.Time { return testNow }})))
	member := signedUpOn(t, mux, "ada@example.com")
	topic := member.topic()
	st.fail = true
	logs.Reset()

	if rec := member.do("GET", "/topic/"+topic+"/run", nil); rec.Code != http.StatusInternalServerError {
		t.Fatalf("%d %s, want 500", rec.Code, rec.Body)
	}
	byMsg := map[string]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("a log line that is not JSON: %q", line)
		}
		byMsg[entry["msg"].(string)] = entry
	}
	access, errLine := byMsg["access"], byMsg["error response"]
	if access == nil || errLine == nil {
		t.Fatalf("want an access line and an error response line, got %s", logs.String())
	}
	if id := access["request_id"]; id == nil || id == "" || errLine["request_id"] != id {
		t.Errorf("error response request_id %v, access request_id %v; want the same id", errLine["request_id"], id)
	}
}

// sentRunChat is a backend's own RunChatRoutes, counting the sends it serves.
type sentRunChat struct {
	server.UnimplementedRunChatRoutes
	sends int
}

func (s *sentRunChat) SendRunChatMessage(context.Context, *v1.RunChatMessageSendRequest) (*v1.RunChatMessage, error) {
	s.sends++
	return &v1.RunChatMessage{}, nil
}

// TestGateServesARouteOutsideRegister: a backend's own route, mounted through
// Gate, answers a non-member 403 before its handler runs, and serves a member.
func TestGateServesARouteOutsideRegister(t *testing.T) {
	m := memstore.New(nil)
	sessions := auth.NewMemorySessionsWith(auth.MemoryConfig{Now: func() time.Time { return testNow }})
	cfg := Config{Store: m, Sessions: sessions}
	member := signedUpWith(t, cfg)
	topic := member.topic()
	outsider := signedUpOn(t, member.mux, "grace@example.com")

	h := newInMemory(cfg)
	own := &sentRunChat{}
	mux := http.NewServeMux()
	rt := &server.Runtime{Prefix: routes.Prefix}
	server.RegisterRunChatRoutes(h.Gate(server.StdMux{ServeMux: mux}, rt), &server.Runtime{Prefix: routes.Prefix, PathValue: server.StdPathValue}, own)

	path := "/topic/" + topic + "/run/x/message"
	outsider.mux, member.mux = mux, mux
	if rec := outsider.do("POST", path, &v1.RunChatMessageSendRequest{Text: "Why?"}); rec.Code != http.StatusForbidden || errorCode(t, rec) != string(routes.CodeNotMember) {
		t.Errorf("a non-member: %d %s, want 403 not_member", rec.Code, rec.Body)
	}
	if own.sends != 0 {
		t.Fatalf("the backend's handler ran %d times for a non-member", own.sends)
	}
	if rec := member.do("POST", path, &v1.RunChatMessageSendRequest{Text: "Why?"}); rec.Code != http.StatusOK || own.sends != 1 {
		t.Errorf("a member: %d %s, %d sends; want 200 and one send", rec.Code, rec.Body, own.sends)
	}
}

// memberUnavailable is a store whose membership lookup is down.
type memberUnavailable struct{ store.Store }

func (memberUnavailable) GetMember(context.Context, string, string) (*v1.Member, error) {
	return nil, store.Unavailable
}

// TestMemberGateReportsA5xx: a membership lookup that fails 5xx goes to
// rt.OnError under the route's name, as a generated route's 5xx does.
func TestMemberGateReportsA5xx(t *testing.T) {
	m := memstore.New(nil)
	sessions := auth.NewMemorySessionsWith(auth.MemoryConfig{Now: func() time.Time { return testNow }})
	member := signedUpWith(t, Config{Store: m, Sessions: sessions})
	topic := member.topic()

	var reported []string
	mux := http.NewServeMux()
	newInMemory(Config{Store: memberUnavailable{m}, Runs: m, Sessions: sessions}).Register(server.StdMux{ServeMux: mux}, &server.Runtime{
		Prefix:  routes.Prefix,
		OnError: func(route string, _ error) { reported = append(reported, route) },
	})
	member.mux = mux
	if rec := member.do("GET", "/topic/"+topic+"/run", nil); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("%d %s, want 503", rec.Code, rec.Body)
	}
	if len(reported) != 1 || reported[0] != "RunRoutes.ListRuns" {
		t.Errorf("OnError saw %v, want [RunRoutes.ListRuns]", reported)
	}
}
