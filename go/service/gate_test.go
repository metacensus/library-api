package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/metacensus/library-api/go/server/routes"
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
	"ListRunChatMessages":        Member,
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
		Files: m, Bytes: m, DeviceLinks: m, RateLimits: RateLimits{Disabled: true},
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
