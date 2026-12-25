// Package server is the Go half of the contract: request binding, the error
// model, response encoding, the mux seam, and the Runtime every generated
// handler runs against.
package server

// DefaultMaxBodyBytes caps a request body when Runtime.MaxBodyBytes is zero.
const DefaultMaxBodyBytes int64 = 1 << 20

// DefaultMaxFileBytes caps an uploaded file when Runtime.MaxFileBytes is zero.
const DefaultMaxFileBytes int64 = 32 << 20

// Runtime is what every generated handler runs against. The zero value works
// on a StdMux; any other Mux must set PathValue. It persists nothing and
// validates only what binding requires — persistence and auth are the
// implementer's.
//
// There is no hook here that sees a raw request body: a signature is
// verified over the decoded message, not the octets (see Signature).
type Runtime struct {
	// Prefix is the path every route hangs off; "" means already mounted
	// there. Use routes.Prefix for the origin root.
	Prefix string

	// MaxBodyBytes bounds a request body; a larger one is a 413. Zero means
	// DefaultMaxBodyBytes.
	MaxBodyBytes int64

	// MaxFileBytes bounds the file a request uploads in its bytes field; a
	// larger one is a 413. That request's body may be as large as the file in
	// base64 plus MaxBodyBytes. Zero means DefaultMaxFileBytes.
	MaxFileBytes int64

	// PathValue reads one path parameter out of a matched request; the
	// extraction convention differs across routers (see StdPathValue and
	// EscapedPathValue). Register<Service> panics if unset on any Mux but
	// StdMux.
	PathValue PathValueFunc

	// OnError, if set, is called for the error behind every 5xx a generated
	// route answers, before the response is written, with the route's name
	// as "Service.Method" (the manifest's service and RPC). It receives the
	// *Error the response is written from; its Err is the cause the handler
	// returned. It never sees the request or its body, and is not called for
	// a 4xx. Unset, nothing is reported.
	OnError func(route string, err error)
}

// checkPathValue panics at registration time if PathValue is unset on
// anything but a StdMux, whose convention can be inferred safely.
func (rt *Runtime) checkPathValue(mux Mux) {
	if rt.PathValue != nil {
		return
	}
	if _, ok := mux.(StdMux); ok {
		return
	}
	panic("server: Runtime.PathValue is unset and mux is not a StdMux. " +
		"Set it to the convention this router uses: a chi.Router needs " +
		"server.EscapedPathValue, a *http.ServeMux wrapped in server.StdMux " +
		"needs server.StdPathValue. Guessing binds a wrong id with a 200.")
}

// pathValue returns rt.PathValue, falling back to StdPathValue — safe
// because checkPathValue already ensures that only happens on a StdMux.
func (rt *Runtime) pathValue() PathValueFunc {
	if rt.PathValue != nil {
		return rt.PathValue
	}
	return StdPathValue
}

func (rt *Runtime) maxBody() int64 {
	if rt.MaxBodyBytes > 0 {
		return rt.MaxBodyBytes
	}
	return DefaultMaxBodyBytes
}

// FileLimit is the largest file a request may upload: MaxFileBytes, or
// DefaultMaxFileBytes when it is zero.
func (rt *Runtime) FileLimit() int64 {
	return rt.maxFile()
}

func (rt *Runtime) maxFile() int64 {
	if rt.MaxFileBytes > 0 {
		return rt.MaxFileBytes
	}
	return DefaultMaxFileBytes
}

// maxUploadBody caps the body of a request carrying a file: the largest file
// in base64, as protojson writes bytes, beside the rest of a request.
func (rt *Runtime) maxUploadBody() int64 {
	return (rt.maxFile()+2)/3*4 + rt.maxBody()
}
