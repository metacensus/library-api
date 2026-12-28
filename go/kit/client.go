package kit

import (
	"net/http"
	"time"
)

// NewClient is an outbound client bounded by timeout, which sends the
// request id of each request's context as RequestIDHeader. A zero or negative
// timeout panics: every outbound call is bounded.
func NewClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		panic("kit: NewClient needs a timeout")
	}
	return &http.Client{Timeout: timeout, Transport: requestIDTransport{http.DefaultTransport}}
}

type requestIDTransport struct{ next http.RoundTripper }

func (t requestIDTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if id := RequestID(req.Context()); id != "" && req.Header.Get(RequestIDHeader) == "" {
		req = req.Clone(req.Context())
		req.Header.Set(RequestIDHeader, id)
	}
	return t.next.RoundTrip(req)
}
