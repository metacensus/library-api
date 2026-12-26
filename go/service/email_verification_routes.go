package service

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/metacensus/library-api/go/auth"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server"
	"github.com/metacensus/library-api/go/server/routes"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Sender emails a person the code that verifies their address. An error means
// the email was not sent.
type Sender interface {
	SendVerification(ctx context.Context, to, code string) error
}

// GetEmailVerification answers whether the caller's address is verified, and
// if not, its latest code's expiry and when another may be sent.
func (h *Handlers) GetEmailVerification(ctx context.Context, _ *v1.EmailVerificationGetRequest) (*v1.EmailVerification, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	v, err := h.verificationOf(ctx, id)
	if err != nil {
		return nil, unavailable("the verification store cannot be reached", err)
	}
	return emailVerification(v), nil
}

// CreateEmailVerification verifies the caller's address with the code its
// email carried.
func (h *Handlers) CreateEmailVerification(ctx context.Context, req *v1.EmailVerificationCreateRequest) (*v1.EmailVerification, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if h.verifications == nil {
		return nil, codeSpent()
	}
	switch err := h.verifications.Confirm(ctx, id, req.GetCode()); {
	case errors.Is(err, auth.ErrCodeWrong):
		return nil, &server.Error{Status: http.StatusUnprocessableEntity, Code: routes.CodeCodeWrong, Message: "the code is wrong"}
	case errors.Is(err, auth.ErrCodeSpent):
		return nil, codeSpent()
	case err != nil:
		return nil, unavailable("the verification store cannot be reached", err)
	}
	return &v1.EmailVerification{Verified: true}, nil
}

// CreateEmailVerificationCode sends the caller a new code, which replaces the
// last.
func (h *Handlers) CreateEmailVerificationCode(ctx context.Context, _ *v1.EmailVerificationCodeCreateRequest) (*v1.EmailVerificationCode, error) {
	id, cerr := h.caller(ctx)
	if cerr != nil {
		return nil, cerr
	}
	if h.verifications == nil {
		return nil, invalidContent("the email address is verified")
	}
	code, err := h.verifications.Issue(ctx, id)
	switch {
	case errors.Is(err, auth.ErrVerified):
		return nil, invalidContent("the email address is verified")
	case errors.Is(err, auth.ErrTooSoon):
		v, err := h.verifications.Status(ctx, id)
		if err != nil {
			return nil, unavailable("the verification store cannot be reached", err)
		}
		return nil, rateLimited(v.NextIssue.Sub(h.now()))
	case err != nil:
		return nil, unavailable("the verification store cannot be reached", err)
	}
	user, err := h.store.GetUser(ctx, id)
	if err != nil {
		return nil, mapErr(err)
	}
	h.send(ctx, user.GetContent().GetEmail(), code)
	return &v1.EmailVerificationCode{Expires: timestamppb.New(code.Expires), NextSend: timestamppb.New(code.NextIssue)}, nil
}

// send emails code to the address. A failed send is logged: the person asks
// for another code.
func (h *Handlers) send(ctx context.Context, to string, code auth.Code) {
	if err := h.sender.SendVerification(ctx, to, code.Code); err != nil {
		slog.ErrorContext(ctx, "verification email not sent", "event", "verification_send_failed", "error", err)
	}
}

// verificationOf is the account's verification state; every account is
// verified when the service sends no email.
func (h *Handlers) verificationOf(ctx context.Context, userID string) (auth.Verification, error) {
	if h.verifications == nil {
		return auth.Verification{Verified: true}, nil
	}
	return h.verifications.Status(ctx, userID)
}

func emailVerification(v auth.Verification) *v1.EmailVerification {
	if v.Verified {
		return &v1.EmailVerification{Verified: true}
	}
	return &v1.EmailVerification{Code: &v1.EmailVerificationCode{Expires: timestamppb.New(v.Expires), NextSend: timestamppb.New(v.NextIssue)}}
}

func codeSpent() *server.Error {
	return &server.Error{Status: http.StatusUnprocessableEntity, Code: routes.CodeCodeSpent, Message: "the code expired, used its last try or was already used; ask for a new one"}
}

// unverifiedExempt are the writes an account makes before its address is
// verified: the two that verify it, and CreateKey, so sign-up's second key
// does not wait on the email (library-api#347).
var unverifiedExempt = map[string]bool{
	"CreateEmailVerification":     true,
	"CreateEmailVerificationCode": true,
	"CreateKey":                   true,
}

// verifiedMux refuses an unverified caller's writes, but the exempt ones,
// registered through it. It sits inside the session middleware, which
// resolves the caller first.
type verifiedMux struct {
	inner  server.Mux
	h      *Handlers
	exempt map[string]bool // by "METHOD pattern"
}

func (h *Handlers) verifiedMux(inner server.Mux, rt *server.Runtime) verifiedMux {
	exempt := map[string]bool{}
	for _, r := range routes.Routes {
		if unverifiedExempt[r.RPC] {
			exempt[r.Method+" "+rt.Prefix+r.Path] = true
		}
	}
	return verifiedMux{inner: inner, h: h, exempt: exempt}
}

func (m verifiedMux) Method(method, pattern string, handler http.Handler) {
	if method == http.MethodGet || m.exempt[method+" "+pattern] {
		m.inner.Method(method, pattern, handler)
		return
	}
	m.inner.Method(method, pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, _ := auth.CallerFrom(r.Context())
		v, err := m.h.verificationOf(r.Context(), id)
		if err != nil {
			server.WriteError(w, unavailable("the verification store cannot be reached", err))
			return
		}
		if !v.Verified {
			server.WriteError(w, &server.Error{Status: http.StatusForbidden, Code: routes.CodeEmailUnverified, Message: "verify the account's email address before writing"})
			return
		}
		handler.ServeHTTP(w, r)
	}))
}
