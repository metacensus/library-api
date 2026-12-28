package server

import (
	"errors"
	"net/http"

	contract "github.com/metacensus/library-api/go/contract"
	"github.com/metacensus/library-api/go/kit"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/server/routes"
	"google.golang.org/genproto/googleapis/api/httpbody"
	"google.golang.org/protobuf/proto"
)

// respond writes resp as the contract's JSON, or err through the error model.
func (rt *Runtime) respond(w http.ResponseWriter, r *http.Request, route string, resp proto.Message, err error) {
	if err != nil {
		rt.writeError(w, r, route, err)
		return
	}
	if resp == nil || !resp.ProtoReflect().IsValid() {
		rt.writeError(w, r, route, errors.New("handler returned neither a response nor an error"))
		return
	}
	body, err := contract.Marshal(resp)
	if err != nil {
		rt.writeError(w, r, route, &Error{Status: http.StatusInternalServerError, Code: routes.CodeEncodeFailed,
			Message: "could not encode response", Err: err})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// respondBytes writes a route's bytes as they are, under their content type,
// or err through the error model.
func (rt *Runtime) respondBytes(w http.ResponseWriter, r *http.Request, route string, resp *httpbody.HttpBody, err error) {
	if err != nil {
		rt.writeError(w, r, route, err)
		return
	}
	if resp == nil {
		rt.writeError(w, r, route, errors.New("handler returned neither a response nor an error"))
		return
	}
	if resp.GetContentType() == "" {
		rt.writeError(w, r, route, errors.New("handler returned bytes without a content type"))
		return
	}
	w.Header().Set("Content-Type", resp.GetContentType())
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(resp.GetData())
}

// WriteError writes err as {"error": message, "code": code} through
// kit.WriteError. An error that is not an *Error becomes a fixed-message 500 —
// its text stays server-side. The envelope is a v1.Failure, encoded via the
// contract's MarshalOptions, and the error's Header is written with it.
// Exported for a caller outside a generated handler, as the auth middleware
// turning a failed session into a 401; inside a handler the error is
// returned, and respond writes it. WriteError has no request, so a 5xx's
// cause is logged without its request id: a caller holding the request writes
// through WriteRequestError.
func WriteError(w http.ResponseWriter, err error) {
	WriteRequestError(w, nil, err)
}

// WriteRequestError is WriteError for a caller holding r: a 5xx's cause is
// logged through r's Logger, under its request id. A nil r is WriteError.
func WriteRequestError(w http.ResponseWriter, r *http.Request, err error) {
	writeError(w, r, asError(err))
}

// asError is err as the *Error the response is written from.
func asError(err error) *Error {
	var e *Error
	// A typed-nil *Error in a non-nil error interface reaches here as ok-and-nil.
	if !errors.As(err, &e) || e == nil {
		e = &Error{Status: http.StatusInternalServerError, Code: routes.CodeInternal, Message: "internal error", Err: err}
	}
	return e
}

func writeError(w http.ResponseWriter, r *http.Request, e *Error) {
	for k, vs := range e.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	body, err := contract.Marshal(&v1.Failure{Error: e.Message, Code: string(e.Code)})
	if err != nil {
		kit.WriteError(w, r, e.status(), "text/plain; charset=utf-8", []byte(e.Message), errors.Join(e, err))
		return
	}
	kit.WriteError(w, r, e.status(), "application/json", body, e)
}

// writeError writes err as WriteError does, and first hands a 5xx's error to
// rt.OnError with the route's name.
func (rt *Runtime) writeError(w http.ResponseWriter, r *http.Request, route string, err error) {
	e := asError(err)
	if rt.OnError != nil && e.status() >= 500 {
		rt.OnError(route, e)
	}
	writeError(w, r, e)
}
