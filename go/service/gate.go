package service

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/metacensus/library-api/go/auth"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
)

// access is who a route admits.
type access int

const (
	// Open admits anyone.
	Open access = iota + 1
	// Cookie admits anyone, carrying the caller's address; the route reads and
	// writes the refresh cookie.
	Cookie
	// Optional admits anyone, carrying the caller's address, and the caller
	// when a session resolves.
	Optional
	// Session admits a caller with a live session.
	Session
	// Member admits a caller with a live session who is a member of the topic
	// the gate's path parameter names: a 404 for an unknown topic, then a 403
	// for a non-member.
	Member
)

func (a access) String() string {
	switch a {
	case Open:
		return "Open"
	case Cookie:
		return "Cookie"
	case Optional:
		return "Optional"
	case Session:
		return "Session"
	case Member:
		return "Member"
	}
	return fmt.Sprintf("access(%d)", int(a))
}

// gate is a route's access; topic is the path parameter a Member gate reads
// the topic id from.
type gate struct {
	kind  access
	topic string
}

var (
	open     = gate{kind: Open}
	cookie   = gate{kind: Cookie}
	optional = gate{kind: Optional}
	session  = gate{kind: Session}
	member   = gate{kind: Member, topic: "topicId"}
)

// gates is every route's access, keyed by RPC. The gate runs before the
// route's request binding and its handler, so it answers ahead of a malformed
// request and of a backend the service lacks.
//
// Two Session routes decide membership in their handler, because the route
// alone does not: CreateProp asks it only of a GuidelineStatement, which the
// body names, and ListRunChatMessages admits the run worker, who is no member,
// besides a member reading their own conversation.
//
// A route a backend serves outside Register goes through Gate, so its gate
// here is the whole of its access check, as for every other route.
var gates = map[string]gate{
	// A reader checks a seal without an account.
	"Healthcheck":         open,
	"ListInstitutionKeys": open,

	// Every auth route comes before a session, establishes one or ends one, so
	// none can require a live access token: Logout in particular must work
	// with an expired one.
	"CreateLoginChallenge": cookie,
	"Login":                cookie,
	"SignUp":               cookie,
	"Refresh":              cookie,
	"Logout":               cookie,

	// The device-link routes serve a device with no key: three need no
	// session, and LookupDeviceLink and CreateDeviceLinkClaim take whoever one
	// resolves to.
	"CreateDeviceLink":           optional,
	"GetDeviceLink":              optional,
	"LookupDeviceLink":           optional,
	"CreateDeviceLinkClaim":      optional,
	"CreateDeviceLinkPossession": optional,

	// The key-request routes serve a device with no key, and the signed-in
	// browser polling its request: GetKeyRequest answers whoever a session
	// resolves to, and CreateKeyRequestSession sets the refresh cookie, as
	// Login does.
	"CreateKeyRequest":        optional,
	"GetKeyRequest":           optional,
	"CreateKeyRequestSession": cookie,

	"ListAnalysisSpecs":        member,
	"GetAnalysisSpec":          member,
	"CreateAnalysisSpec":       member,
	"UpdateAnalysisSpec":       member,
	"SetAnalysisConfirmation":  member,
	"ListAnalyses":             member,
	"GetAnalysis":              member,
	"CreateAnalysis":           member,
	"UpdateAnalysis":           session, // the handler admits the analysis's runner
	"SendAnalysisChatMessage":  member,
	"ReplyAnalysisChatMessage": session, // the handler admits Config.Worker
	"ListAnalysisChatMessages": member,
	"GetAnalysisSession":       member,
	"ListAnalysisCalls":        session,

	"ListMethodologies": session,
	"GetMethodology":    session,

	"ListPapers":  session,
	"GetPaper":    session,
	"CreatePaper": session,

	"ListPaperFilters":   member,
	"GetPaperFilter":     member,
	"CreatePaperFilter":  member,
	"UpdatePaperFilter":  member,
	"PreviewPaperFilter": member,

	"ListProps":      session,
	"GetProp":        session,
	"CreateProp":     session, // the handler asks membership of a GuidelineStatement
	"ListVotes":      session,
	"ListTopicVotes": session,
	"SetVote":        session,

	"GetProtocol":                session,
	"CreateProtocol":             member,
	"UpdateProtocol":             member,
	"CreateProtocolRegistration": member,
	"ListProtocolRegistrations":  session,

	"GetPublication":           session,
	"CreatePublication":        session,
	"ListHits":                 session,
	"ListPublicationVersions":  session,
	"CreatePublicationVersion": session,
	"ListPublicationFiles":     session,
	"CreatePublicationFile":    session,
	"GetPublicationFile":       session,

	"ListQuestions":          member,
	"GetQuestion":            member,
	"SetHold":                member,
	"ListAnswers":            member,
	"SetAnswer":              member,
	"ListGrades":             member,
	"SetGrade":               member,
	"SetQuestionPaperFilter": member,

	"ListRuns":          member,
	"GetRun":            member,
	"CreateRun":         member,
	"ListResults":       member,
	"GetResult":         member,
	"CreateResult":      member,
	"ListVocabularies":  member,
	"CreateVocabulary":  member,
	"ListReviewSets":    member,
	"CreateReviewSet":   member,
	"ListJudgments":     member,
	"CreateJudgment":    member,
	"GetApprovedRun":    member,
	"UpdateApprovedRun": member,

	"SendRunChatMessage":  member,
	"ReplyRunChatMessage": session, // the handler admits Config.RunWorker
	"ListRunChatMessages": session, // the handler admits the run worker or a member

	"ListTopics":  session,
	"GetTopic":    session,
	"CreateTopic": session,
	"ListMembers": session,
	"GetMember":   session,

	"ListUsers":              session,
	"GetUser":                session,
	"GetSelf":                session,
	"CreateKey":              session,
	"ListKeys":               session,
	"ListCredentials":        session,
	"ListUserKeys":           session,
	"CreateKeyRevocation":    session,
	"ListKeyRevocations":     session,
	"ListUserKeyRevocations": session,
}

// checkGates is an error naming each route of rs with no gate in gs, each gate
// naming no route, and each Member gate whose topic is not its route's path
// parameter.
func checkGates(gs map[string]gate, rs []routes.Route) error {
	var faults []string
	named := map[string]bool{}
	for _, r := range rs {
		named[r.RPC] = true
		g, ok := gs[r.RPC]
		switch {
		case !ok || g.kind < Open || g.kind > Member:
			faults = append(faults, r.RPC+" has no gate")
		case g.kind == Member && !slices.Contains(r.Params, g.topic):
			faults = append(faults, fmt.Sprintf("%s's Member gate reads %q, which is not its path parameter", r.RPC, g.topic))
		}
	}
	for rpc := range gs {
		if !named[rpc] {
			faults = append(faults, rpc+" is gated but names no route")
		}
	}
	if len(faults) == 0 {
		return nil
	}
	slices.Sort(faults)
	return fmt.Errorf("service: %s", strings.Join(faults, "; "))
}

// Gate is mux with every route registered through it behind its gate in
// gates, found by the route's method and its path under rt's prefix. Register
// mounts every route through it, and a backend that serves a route outside
// Register mounts it through Gate too. rt is the one the routes are registered
// under; Gate resolves its PathValue from mux as Register does, so pass the
// same rt on. A route the manifest does not hold panics as it is registered.
func (h *Handlers) Gate(mux server.Mux, rt *server.Runtime) server.Mux {
	rt = resolvePathValue(mux, rt)
	byPath := make(map[string]routes.Route, len(routes.Routes))
	for _, r := range routes.Routes {
		byPath[r.Method+" "+r.Path] = r
	}
	return gatedMux{inner: mux, h: h, rt: rt, byPath: byPath}
}

type gatedMux struct {
	inner  server.Mux
	h      *Handlers
	rt     *server.Runtime
	byPath map[string]routes.Route // "METHOD path", the path under the prefix
}

func (m gatedMux) Method(method, pattern string, handler http.Handler) {
	r, ok := m.byPath[method+" "+strings.TrimPrefix(pattern, m.rt.Prefix)]
	if !ok {
		panic(fmt.Sprintf("service: %s %s is no route of the manifest", method, pattern))
	}
	m.inner.Method(method, pattern, m.h.gated(r, gates[r.RPC], m.rt, handler))
}

// gated is next, route r's handler, behind g.
func (h *Handlers) gated(r routes.Route, g gate, rt *server.Runtime, next http.Handler) http.Handler {
	switch g.kind {
	case Open:
		return next
	case Cookie:
		// The auth routes carry the caller's address, which their rate limits key on.
		return withClientIP(h.trustedHops, auth.CookieAdapter(h.cookieConfig(rt))(next))
	case Optional:
		// The device-link and key-request routes carry the caller's address,
		// which their rate limits key on and a key request records, and the
		// User-Agent header a key request records.
		return withClientIP(h.trustedHops, withUserAgent(auth.OptionalMiddleware(h.sessions)(next)))
	case Session:
		return auth.Middleware(h.sessions)(next)
	case Member:
		return auth.Middleware(h.sessions)(h.membership(r.Service+"."+r.RPC, g.topic, rt, next))
	}
	panic(fmt.Sprintf("service: a gate of kind %v", g.kind))
}

// membership serves next once the caller is a member of the topic the path
// parameter param names. A 5xx goes to rt.OnError under route, as a generated
// route's does.
func (h *Handlers) membership(route, param string, rt *server.Runtime, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		topicID, err := rt.PathValue(r, param)
		if err != nil {
			server.WriteRequestError(w, r, err)
			return
		}
		if _, merr := h.member(r.Context(), topicID); merr != nil {
			if rt.OnError != nil && merr.Status >= http.StatusInternalServerError {
				rt.OnError(route, merr)
			}
			server.WriteRequestError(w, r, merr)
			return
		}
		next.ServeHTTP(w, r)
	})
}
