package server

import (
	"errors"
	"net/http"

	contract "github.com/metacensus/library-api/go/contract"
	"google.golang.org/genproto/googleapis/api/httpbody"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// respond writes resp as the contract's JSON, or err through the error model.
func (rt *Runtime) respond(w http.ResponseWriter, resp proto.Message, err error) {
	if err != nil {
		rt.writeError(w, err)
		return
	}
	if resp == nil || !resp.ProtoReflect().IsValid() {
		rt.writeError(w, errors.New("handler returned neither a response nor an error"))
		return
	}
	body, err := contract.Marshal(resp)
	if err != nil {
		rt.writeError(w, &Error{Status: http.StatusInternalServerError, Code: "encode_failed",
			Message: "could not encode response", Err: err})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// respondBytes writes a route's bytes as they are, under their content type,
// or err through the error model.
func (rt *Runtime) respondBytes(w http.ResponseWriter, resp *httpbody.HttpBody, err error) {
	if err != nil {
		rt.writeError(w, err)
		return
	}
	if resp == nil {
		rt.writeError(w, errors.New("handler returned neither a response nor an error"))
		return
	}
	if resp.GetContentType() == "" {
		rt.writeError(w, errors.New("handler returned bytes without a content type"))
		return
	}
	w.Header().Set("Content-Type", resp.GetContentType())
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(resp.GetData())
}

// WriteError writes err as {"error": message, "code": code}. An error that is
// not an *Error becomes a fixed-message 500 — its text stays server-side. The
// envelope is a google.protobuf.Struct, encoded via the contract's
// MarshalOptions, to keep encoding/json out of this module. Exported for a
// caller outside a generated handler — the auth middleware turns a failed
// session into a 401 this way; inside a handler the error is returned, and
// respond routes it here. The error's Header is written with it.
func WriteError(w http.ResponseWriter, err error) {
	var e *Error
	// A typed-nil *Error in a non-nil error interface reaches here as ok-and-nil.
	if !errors.As(err, &e) || e == nil {
		e = &Error{Status: http.StatusInternalServerError, Code: "internal", Message: "internal error", Err: err}
	}
	status := e.status()
	s, serr := structpb.NewStruct(map[string]any{"error": e.Message, "code": e.Code})
	if serr != nil {
		http.Error(w, e.Message, status)
		return
	}
	body, serr := contract.Marshal(s)
	if serr != nil {
		http.Error(w, e.Message, status)
		return
	}
	for k, vs := range e.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (rt *Runtime) writeError(w http.ResponseWriter, err error) { WriteError(w, err) }
