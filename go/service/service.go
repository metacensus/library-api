// Package service is the middle of the MetaCensus API: it implements the
// generated handler interfaces (go/server) in terms of the persistence ports
// (go/store's Store, Unsigned, Files, Protocols, Reviews, Analyses, Runs,
// RunChats, DeviceLinks and Bytes) and the session port (go/auth). A backend
// supplies only its own stores and sessions, and either serves the handlers
// (Serve) or mounts them on its own mux (Register).
//
// Its job is everything that is neither routing nor persistence:
//
//   - resolve the caller from the session to a callerID (go/auth);
//   - mint the non-determinism a replicated executor cannot — ids and the
//     recorded timestamp;
//   - assemble the signed record from the client's content and signature plus
//     the minted fields. It wraps; it never modifies. id and recorded are
//     record-level, outside the {content, signature} the client hashed, so
//     nothing the server adds can invalidate a signature;
//   - call the store once per request — one handler, one atomic unit of work.
//     A create that answers with the record already holding its key
//     (CreatePaper, CreatePublication) reads it back as well;
//   - map a store.Kind to an HTTP status through *server.Error;
//   - echo the assembled record back, since store writes return only an error.
//
// It never verifies a signature — that happens inside the store boundary (see
// go/store). It fails fast only on checks that are O(1), state-independent, and
// re-enforced authoritatively below: that a caller is present, and that a vote's
// user_id equals the session caller. It sets a topic's and a prop's author_id
// from the caller; holding the caller to the owner the author signature's key_id
// resolves to needs the key history, so it is the store's, below the seam; no
// record carries a verification key for the edge to shortcut with. A paper's and
// a file's author_id is the caller too, though nobody signs a paper, and the
// institution key seals a file's record as it stores the bytes.
package service

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/metacensus/library-api/go/auth"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"github.com/metacensus/library-api/go/store"
)

// Config is the composition root's input.
type Config struct {
	// Store is the persistence backend. Required.
	Store store.Store

	// Unsigned holds the unsigned records. Optional: without it, Store holds
	// them if it is a store.Unsigned, and otherwise the publication routes,
	// and a search's lookup of what is held, answer 503.
	Unsigned store.Unsigned

	// Files holds files' records, which the service seals with InstitutionKey.
	// Optional: without it, the file routes answer 503.
	Files store.Files

	// Bytes holds files' bytes. Optional: without it, uploading and reading a
	// file answer 503.
	Bytes store.Bytes

	// Protocols holds topics' protocols. Optional: without it, the protocol
	// routes answer 503.
	Protocols store.Protocols

	// Reviews holds methodologies, questions and their holds, answers and
	// grades. Optional: without it, the methodology and question routes answer
	// 503.
	Reviews store.Reviews

	// Analyses holds analysis specs, their confirmations and analyses.
	// Optional: without it, the analysis routes answer 501.
	Analyses store.Analyses

	// Worker is the caller ReplyAnalysisChatMessage admits: the one identity the
	// service binds to every spec's session, as one stats agent deployment
	// serves them all. Empty admits none.
	Worker string

	// Calls lists the stats library's calls. Optional: without it,
	// ListAnalysisCalls answers 501.
	Calls Calls

	// RunChats holds each member's conversation with an agent about a run.
	// Optional: without it, the run chat routes answer 501. It sits beside
	// Runs, whose approved version a reply's proposal is checked against, so
	// one backend holds both.
	RunChats store.RunChats

	// RunWorker is the caller ReplyRunChatMessage admits, and the one
	// identity ListRunChatMessages reads any member's conversation as: the
	// agent the service binds to every run's conversations. Empty admits
	// none, and SendRunChatMessage answers 503, as no agent would answer. It
	// differs from Worker when both are set, since each reply route refuses
	// the other's agent; New panics if they are equal. The agent reads the run
	// routes run_chat.proto names, which the backend must admit it on, as a
	// Store whose GetMember answers for it; go/service itself admits it only
	// on ListRunChatMessages and ReplyRunChatMessage.
	RunWorker string

	// Runs holds topics' runs and their results, vocabularies, review sets,
	// judgments and approved versions. Optional: without it, the run routes answer 501, and so
	// do a message about a cell and the save of a spec or a proposal, which are checked against their run.
	Runs store.Runs

	// InstitutionKey is MetaCensus's signing key: the key a finished run and
	// each uploaded file are sealed with, whose public half
	// ListInstitutionKeys serves. A deployed backend always passes one: the key
	// mounted from its environment's secret store, or else a P-256 key it makes
	// at start and logs as such. Only a service given none answers 501 to the
	// run-wide review set, which seals the run, to a file's upload, and to
	// ListInstitutionKeys. A key's seals verify while its
	// public half is served, so a generated key's stop at the next start. New
	// panics if it is not P-256.
	InstitutionKey *ecdsa.PrivateKey

	// EarlierInstitutionKeys are the public halves of the keys InstitutionKey
	// replaced. ListInstitutionKeys serves them after it, so the seals taken
	// under them still verify; they seal nothing. A key listed twice, or equal
	// to InstitutionKey's public half, is served once, so a key can be listed
	// before it is replaced. List no compromised key: whoever holds it can
	// still seal under it, at any time they claim. New panics on a nil key, on
	// one that is not P-256, and on any without InstitutionKey.
	EarlierInstitutionKeys []*ecdsa.PublicKey

	// InstitutionRPID is the API's host, which a seal's authenticator data
	// binds as its rpId, as signing.AuthenticatorData takes it. Required with
	// InstitutionKey.
	InstitutionRPID string

	// DeviceLinks holds device links. Optional: without it, the device-link
	// routes answer 503.
	DeviceLinks store.DeviceLinks

	// Sessions resolves a token to a caller. Required, on Now's clock;
	// auth.NewMemorySessionsWith is the in-memory one.
	Sessions auth.Sessions

	// Challenges mints and spends login challenges. Required, on Now's clock;
	// auth.NewMemoryChallenges is the in-memory one.
	Challenges auth.Challenges

	// Ledger says whether this backend keeps each Anchored record's digest on a ledger.
	Ledger bool

	// Sender emails a new account the code that verifies its address.
	// Optional: without it, sign-up verifies no address, and every account
	// counts as verified.
	Sender Sender

	// Verifications holds each account's verification while its address is
	// unverified. Required with Sender, on Now's clock;
	// auth.NewMemoryVerifications is the in-memory one.
	Verifications auth.Verifications

	// Now mints the recorded timestamp. Defaults to time.Now. Injectable so a
	// test controls the one clock the server stamps records with.
	Now func() time.Time

	// RefreshCookieName is the name of the HttpOnly refresh cookie. Defaults to
	// "mc_refresh".
	RefreshCookieName string

	// Resolver looks a posted identifier up at the bibliographic providers,
	// Resolvers{pubmed.New(...), doi.New(...)} for several.
	// Optional: without one, creating a publication no store holds answers 503.
	Resolver Resolver

	// Searcher searches the bibliographic provider. Optional: without one, a
	// search answers 503. pubmed.Client is both.
	Searcher Searcher

	// Answers is optional: without it, every search, and every lookup no
	// stored publication answers, goes to the provider.
	Answers Answers

	// InsecureCookies drops the Secure attribute from the refresh cookie so it
	// round-trips over plain http. For tests only; never set in production.
	InsecureCookies bool

	// RateLimits sets how fast logins and SignUp may be attempted; the zero
	// value takes the defaults, and RateLimits.Disabled turns them off.
	RateLimits RateLimits

	// Counters counts the rate limits every replica shares, on Now's clock.
	// Optional: without it, each limit counts in this process's memory, as it
	// does call by call while Counters errors. The limits keyed by what a
	// caller chooses freely (an email, a device link) count in memory always.
	Counters Counters
}

// Handlers implements every generated server route interface, each method by
// name, so a route the contract adds fails to compile until it is served.
type Handlers struct {
	store        store.Store
	unsigned     store.Unsigned    // nil if no backend holds unsigned records
	files        store.Files       // nil if no backend holds files' records
	bytes        store.Bytes       // nil if no backend holds files' bytes
	protocols    store.Protocols   // nil if no backend holds protocols
	reviews      store.Reviews     // nil if no backend holds reviews
	analyses     store.Analyses    // nil if no backend holds analyses
	runs         store.Runs        // nil if no backend holds runs
	deviceLinks  store.DeviceLinks // nil if no backend holds device links
	worker       string            // the caller ReplyAnalysisChatMessage admits; empty admits none
	calls        Calls             // nil if no backend lists the stats library's calls
	runChats     store.RunChats    // nil if no backend holds run conversations
	runWorker    string            // the caller ReplyRunChatMessage admits; empty admits none
	ledger       bool
	fileCap      atomic.Int64      // the file cap Register's runtime enforces; Healthcheck answers it
	institution  *ecdsa.PrivateKey // seals finished runs and files; nil if the service holds no key
	rpID         string            // the rpId a seal binds
	resolver     Resolver
	searcher     Searcher
	answers      Answers
	sessions     auth.Sessions
	challenges   auth.Challenges
	now          func() time.Time
	cookieName   string
	cookieSecure bool

	// Both nil if the service sends no email.
	sender        Sender
	verifications auth.Verifications

	// Each limiter holds one of Config.RateLimits' rates; nil when disabled.
	runChatUser                                                     *limiter
	loginIP, signUpIP, signUpEmail                                  *limiter
	linkIP, linkPoll, linkPossession, lookupMiss, lookupIP, claimIP *limiter
	trustedHops                                                     int

	// institutionKeys is what ListInstitutionKeys answers; nil if the service holds no key.
	institutionKeys *v1.InstitutionKeyList
}

var (
	_ server.AnalysisRoutes    = (*Handlers)(nil)
	_ server.AuthRoutes        = (*Handlers)(nil)
	_ server.HealthRoutes      = (*Handlers)(nil)
	_ server.DeviceLinkRoutes  = (*Handlers)(nil)
	_ server.InstitutionRoutes = (*Handlers)(nil)
	_ server.MethodologyRoutes = (*Handlers)(nil)
	_ server.PaperRoutes       = (*Handlers)(nil)
	_ server.PaperFilterRoutes = (*Handlers)(nil)
	_ server.PropRoutes        = (*Handlers)(nil)
	_ server.ProtocolRoutes    = (*Handlers)(nil)
	_ server.PublicationRoutes = (*Handlers)(nil)
	_ server.QuestionRoutes    = (*Handlers)(nil)
	_ server.RunRoutes         = (*Handlers)(nil)
	_ server.RunChatRoutes     = (*Handlers)(nil)
	_ server.TopicRoutes       = (*Handlers)(nil)
	_ server.UserRoutes        = (*Handlers)(nil)
)

// New builds the handlers, filling defaults. It panics on a programming error:
// a nil Store, Sessions or Challenges; Sender without Verifications;
// InstitutionKey without InstitutionRPID;
// InstitutionKey or EarlierInstitutionKeys not as its field says; Worker equal
// to RunWorker.
func New(cfg Config) *Handlers {
	if cfg.Store == nil {
		panic("service: Config.Store is required")
	}
	if cfg.Sessions == nil {
		panic("service: Config.Sessions is required")
	}
	if cfg.Challenges == nil {
		panic("service: Config.Challenges is required")
	}
	if cfg.Sender != nil && cfg.Verifications == nil {
		panic("service: Config.Verifications is required with Config.Sender")
	}
	if cfg.InstitutionKey != nil && cfg.InstitutionRPID == "" {
		panic("service: Config.InstitutionRPID is required with Config.InstitutionKey")
	}
	if cfg.Worker != "" && cfg.Worker == cfg.RunWorker {
		panic("service: Config.Worker and Config.RunWorker must differ: each reply route refuses the other's agent")
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	verifications := cfg.Verifications
	if cfg.Sender == nil {
		verifications = nil
	}
	cookieName := cfg.RefreshCookieName
	if cookieName == "" {
		cookieName = "mc_refresh"
	}
	unsigned := cfg.Unsigned
	if unsigned == nil {
		unsigned, _ = cfg.Store.(store.Unsigned)
	}
	return &Handlers{
		store:          cfg.Store,
		unsigned:       unsigned,
		files:          cfg.Files,
		bytes:          cfg.Bytes,
		protocols:      cfg.Protocols,
		reviews:        cfg.Reviews,
		analyses:       cfg.Analyses,
		runs:           cfg.Runs,
		deviceLinks:    cfg.DeviceLinks,
		worker:         cfg.Worker,
		calls:          cfg.Calls,
		runChats:       cfg.RunChats,
		runWorker:      cfg.RunWorker,
		ledger:         cfg.Ledger,
		institution:    cfg.InstitutionKey,
		rpID:           cfg.InstitutionRPID,
		resolver:       cfg.Resolver,
		searcher:       cfg.Searcher,
		answers:        cfg.Answers,
		sessions:       cfg.Sessions,
		challenges:     cfg.Challenges,
		sender:         cfg.Sender,
		verifications:  verifications,
		now:            now,
		cookieName:     cookieName,
		cookieSecure:   !cfg.InsecureCookies,
		trustedHops:    cfg.RateLimits.TrustedProxyHops,
		runChatUser:    cfg.RateLimits.limiterFor("run-chat-user", cfg.RateLimits.RunChatPerUser, defaultRates.RunChatPerUser, now, cfg.Counters),
		loginIP:        cfg.RateLimits.limiterFor("login-ip", cfg.RateLimits.LoginPerIP, defaultRates.LoginPerIP, now, cfg.Counters),
		signUpIP:       cfg.RateLimits.limiterFor("signup-ip", cfg.RateLimits.SignUpPerIP, defaultRates.SignUpPerIP, now, cfg.Counters),
		signUpEmail:    failingOpen(cfg.RateLimits.limiterFor("signup-email", cfg.RateLimits.SignUpPerEmail, defaultRates.SignUpPerEmail, now, cfg.Counters)),
		linkIP:         cfg.RateLimits.limiterFor("link-ip", cfg.RateLimits.DeviceLinkPerIP, defaultRates.DeviceLinkPerIP, now, cfg.Counters),
		linkPoll:       failingOpen(cfg.RateLimits.limiterFor("link-poll", cfg.RateLimits.DeviceLinkPerLink, defaultRates.DeviceLinkPerLink, now, cfg.Counters)),
		linkPossession: failingOpen(cfg.RateLimits.limiterFor("link-possession", cfg.RateLimits.DeviceLinkPossessionPerLink, defaultRates.DeviceLinkPossessionPerLink, now, cfg.Counters)),
		claimIP:        cfg.RateLimits.limiterFor("claim-ip", cfg.RateLimits.DeviceLinkClaimPerIP, defaultRates.DeviceLinkClaimPerIP, now, cfg.Counters),
		lookupMiss:     cfg.RateLimits.limiterFor("lookup-miss", cfg.RateLimits.LookupMissPerUser, defaultRates.LookupMissPerUser, now, cfg.Counters),
		lookupIP:       cfg.RateLimits.limiterFor("lookup-ip", cfg.RateLimits.LookupPerIP, defaultRates.LookupPerIP, now, cfg.Counters),

		institutionKeys: institutionKeys(cfg.InstitutionKey, cfg.EarlierInstitutionKeys),
	}
}

// Register mounts every service on mux under rt. Health, the institution's keys
// and the auth routes mount open; the device-link routes mount behind the optional session
// middleware, which carries a caller when the token resolves; every other route
// is wrapped in the session middleware.
//
// Healthcheck answers rt's file cap, which every Register call on one Handlers
// shares: a call whose rt resolves to a different cap panics.
func (h *Handlers) Register(mux server.Mux, rt *server.Runtime) {
	if limit := rt.FileLimit(); !h.fileCap.CompareAndSwap(0, limit) && h.fileCap.Load() != limit {
		panic(fmt.Sprintf("service: Register with a file cap of %d bytes after one of %d", limit, h.fileCap.Load()))
	}
	// Wrapping the mux (for the middleware, and for the auth split) hides a
	// StdMux from the runtime's own path-value inference, which would then
	// panic. Resolve the convention once, here, from the real mux, so a StdMux
	// caller still needs no PathValue and a chi caller still gets the guiding
	// panic if they forgot server.EscapedPathValue.
	rt = resolvePathValue(mux, rt)
	// An unverified account's writes are refused inside the session middleware,
	// once it has resolved the caller.
	authed := h.verifiedMux(middlewareMux{inner: mux, mw: auth.Middleware(h.sessions)}, rt)
	// The auth routes carry the caller's address, which their rate limits key on.
	cookieMW := auth.CookieAdapter(h.cookieConfig(rt))
	cookie := middlewareMux{inner: mux, mw: func(next http.Handler) http.Handler {
		return withClientIP(h.trustedHops, cookieMW(next))
	}}

	server.RegisterHealthRoutes(mux, rt, h)
	// A reader checks a seal without an account, so the keys mount open.
	server.RegisterInstitutionRoutes(mux, rt, h)
	server.RegisterUserRoutes(authed, rt, h)
	server.RegisterTopicRoutes(authed, rt, h)
	server.RegisterPropRoutes(authed, rt, h)
	server.RegisterPublicationRoutes(authed, rt, h)
	server.RegisterPaperRoutes(authed, rt, h)
	server.RegisterProtocolRoutes(authed, rt, h)
	server.RegisterMethodologyRoutes(authed, rt, h)
	server.RegisterQuestionRoutes(authed, rt, h)
	server.RegisterAnalysisRoutes(authed, rt, h)
	server.RegisterRunRoutes(authed, rt, h)
	server.RegisterPaperFilterRoutes(authed, rt, h)
	server.RegisterRunChatRoutes(authed, rt, h)
	// The device-link routes serve a device with no key: three need no
	// session, and two (CreateDeviceLinkClaim and LookupDeviceLink) take
	// whoever one resolves to. All carry the caller's address, which their rate
	// limits key on.
	linking := middlewareMux{inner: mux, mw: func(next http.Handler) http.Handler {
		return withClientIP(h.trustedHops, auth.OptionalMiddleware(h.sessions)(next))
	}}
	server.RegisterDeviceLinkRoutes(linking, rt, h)
	// Every auth route comes before a session, establishes one or ends one,
	// so none can require a live access token: all five mount behind the
	// cookie adapter (which reads and writes the refresh cookie) and none
	// behind the bearer middleware. CreateLoginChallenge is how a caller
	// without a session starts a login, and Logout in particular must work
	// with an expired access token.
	server.RegisterAuthRoutes(cookie, rt, h)
}

// cookieConfig is the refresh-cookie policy the adapter enforces. The cookie is
// scoped to the API prefix — both routes that consume it, /refresh and /logout,
// hang off that prefix as siblings, and an RFC 6265 path only matches a request
// under it, so a cookie pinned to /refresh alone would never reach /logout and
// browser logout could not revoke the lineage. Only the auth routes are wrapped
// by the adapter, so the cookie riding the other prefixed routes is inert there.
func (h *Handlers) cookieConfig(rt *server.Runtime) auth.CookieConfig {
	path := rt.Prefix
	if path == "" {
		path = "/"
	}
	return auth.CookieConfig{
		Name:     h.cookieName,
		Path:     path,
		Secure:   h.cookieSecure,
		SameSite: http.SameSiteStrictMode,
	}
}

// middlewareMux wraps every handler registered through it before handing it to
// the real mux, so a whole service is mounted behind the session middleware
// with one decorator rather than a wrapper per route.
type middlewareMux struct {
	inner server.Mux
	mw    func(http.Handler) http.Handler
}

func (m middlewareMux) Method(method, pattern string, handler http.Handler) {
	m.inner.Method(method, pattern, m.mw(handler))
}

// resolvePathValue returns rt unchanged if it already carries a PathValue, or a
// copy defaulted to StdPathValue when the real mux is a StdMux. For any other
// router with no PathValue it leaves rt alone, so server's registration panics
// with the message naming the convention that router needs.
func resolvePathValue(mux server.Mux, rt *server.Runtime) *server.Runtime {
	if rt.PathValue != nil {
		return rt
	}
	if _, ok := mux.(server.StdMux); !ok {
		return rt
	}
	cp := *rt
	cp.PathValue = server.StdPathValue
	return &cp
}

// unsignedStore is the backend holding unsigned records, or a 503 if none
// does.
func (h *Handlers) unsignedStore() (store.Unsigned, *server.Error) {
	if h.unsigned == nil {
		return nil, unavailable("no store for unsigned records is configured", nil)
	}
	return h.unsigned, nil
}

// reviewStore is the backend holding reviews, or a 503 if none does.
func (h *Handlers) reviewStore() (store.Reviews, *server.Error) {
	if h.reviews == nil {
		return nil, unavailable("no store for reviews is configured", nil)
	}
	return h.reviews, nil
}

// reviewer is the reviews backend and the caller, once the caller is a member
// of the topic.
func (h *Handlers) reviewer(ctx context.Context, topicID string) (store.Reviews, string, *server.Error) {
	rs, rerr := h.reviewStore()
	if rerr != nil {
		return nil, "", rerr
	}
	caller, merr := h.member(ctx, topicID)
	if merr != nil {
		return nil, "", merr
	}
	return rs, caller, nil
}

// caller returns the session caller, or a 401 if the request carried none.
// That is a bug on a route behind the session middleware, and the answer on a
// route behind auth.OptionalMiddleware (the device-link routes) whose request
// has no session.
func (h *Handlers) caller(ctx context.Context) (string, *server.Error) {
	id, ok := auth.CallerFrom(ctx)
	if !ok || id == "" {
		return "", unauthenticated("authentication required")
	}
	return id, nil
}

// mapErr turns a store error into a client response. The store's Kind chooses
// the status; the backend's own message stays in Err, for logs, never the wire.
func mapErr(err error) *server.Error {
	switch store.KindOf(err) {
	case store.NotFound:
		return &server.Error{Status: http.StatusNotFound, Code: routes.CodeNotFound, Message: "not found", Err: err}
	case store.AlreadyExists:
		return &server.Error{Status: http.StatusConflict, Code: routes.CodeAlreadyExists, Message: "already exists", Err: err}
	case store.InvalidContent:
		return &server.Error{Status: http.StatusUnprocessableEntity, Code: routes.CodeInvalidContent, Message: "the request cannot be satisfied against current state", Err: err}
	case store.SignatureInvalid:
		return &server.Error{Status: http.StatusBadRequest, Code: routes.CodeSignatureInvalid, Message: "the signature does not verify", Err: err}
	case store.SignatureStale:
		return &server.Error{Status: http.StatusBadRequest, Code: routes.CodeSignatureStale, Message: "the signature's time is outside the window around the record's recorded time", Err: err}
	case store.Unauthenticated:
		return &server.Error{Status: http.StatusUnauthorized, Code: routes.CodeUnauthenticated, Message: "authentication required", Err: err}
	case store.UnknownKey:
		return &server.Error{Status: http.StatusUnauthorized, Code: routes.CodeUnknownKey, Message: "no account holds the key", Err: err}
	case store.Unavailable:
		return &server.Error{Status: http.StatusServiceUnavailable, Code: routes.CodeUnavailable, Message: "the backend is temporarily unavailable", Err: err}
	case store.NotHolder:
		return &server.Error{Status: http.StatusForbidden, Code: routes.CodeNotHolder, Message: "the caller does not hold the question", Err: err}
	case store.Submitted:
		return &server.Error{Status: http.StatusConflict, Code: routes.CodeSubmitted, Message: "the caller has submitted their review of the question", Err: err}
	case store.Incomplete:
		return &server.Error{Status: http.StatusBadRequest, Code: routes.CodeIncomplete, Message: "the submission lacks the grade, a required answer or a required reason", Err: err}
	case store.ReasonOmitted:
		return &server.Error{Status: http.StatusBadRequest, Code: routes.CodeReasonOmitted, Message: "a reason is set where the criterion asks none", Err: err}
	case store.StaleRevision:
		return &server.Error{Status: http.StatusConflict, Code: routes.CodeStaleRevision, Message: "the revision is not the record's latest", Err: err}
	case store.Unconfirmed:
		return &server.Error{Status: http.StatusConflict, Code: routes.CodeUnconfirmed, Message: "no member has confirmed the spec revision", Err: err}
	case store.NotRunner:
		return &server.Error{Status: http.StatusForbidden, Code: routes.CodeNotRunner, Message: "the caller is not the worker bound to the write", Err: err}
	case store.Finished:
		return &server.Error{Status: http.StatusConflict, Code: routes.CodeFinished, Message: "the analysis is no longer running, or the run is complete", Err: err}
	case store.SandboxRequired:
		return &server.Error{Status: http.StatusConflict, Code: routes.CodeSandboxRequired, Message: "the spec's latest revision names no sandbox", Err: err}
	case store.SandboxChanged:
		return &server.Error{Status: http.StatusConflict, Code: routes.CodeSandboxChanged, Message: "the sandbox is not the one the spec's session opened in", Err: err}
	default:
		return &server.Error{Status: http.StatusInternalServerError, Code: routes.CodeInternal, Message: "internal error", Err: err}
	}
}

func unauthenticated(msg string) *server.Error {
	return &server.Error{Status: http.StatusUnauthorized, Code: routes.CodeUnauthenticated, Message: msg}
}

func internal(err error) *server.Error {
	return &server.Error{Status: http.StatusInternalServerError, Code: routes.CodeInternal, Message: "internal error", Err: err}
}

func badRequest(code routes.Code, msg string) *server.Error {
	return &server.Error{Status: http.StatusBadRequest, Code: code, Message: msg}
}

func notMember(msg string) *server.Error {
	return &server.Error{Status: http.StatusForbidden, Code: routes.CodeNotMember, Message: msg}
}

func invalidContent(msg string) *server.Error {
	return &server.Error{Status: http.StatusUnprocessableEntity, Code: routes.CodeInvalidContent, Message: msg}
}

func sealUnverified(msg string) *server.Error {
	return &server.Error{Status: http.StatusUnprocessableEntity, Code: routes.CodeSealUnverified, Message: msg}
}

func unavailable(msg string, err error) *server.Error {
	return &server.Error{Status: http.StatusServiceUnavailable, Code: routes.CodeUnavailable, Message: msg, Err: err}
}

// unimplemented is a 501 for a route the contract designs and this service
// does not serve.
func unimplemented(msg string) *server.Error {
	return &server.Error{Status: http.StatusNotImplemented, Code: routes.CodeUnimplemented, Message: msg}
}
