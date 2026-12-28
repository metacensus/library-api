package kit

import (
	"log/slog"
	"net/http"
)

// WriteError is the one write of an error response: status, with body under
// contentType. A response is never bodyless: an empty body is written as the
// status's text. A 5xx's cause is logged once, at error, through the
// request's Logger, as is a failure to write the response.
func WriteError(w http.ResponseWriter, r *http.Request, status int, contentType string, body []byte, cause error) {
	log := Logger(r.Context())
	if status >= 500 {
		log.ErrorContext(r.Context(), "error response", slog.Int("status", status), slog.Any("err", cause))
	}
	if len(body) == 0 {
		contentType, body = "text/plain; charset=utf-8", []byte(http.StatusText(status)+"\n")
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		log.WarnContext(r.Context(), "error response not written", slog.Int("status", status), slog.Any("err", err))
	}
}
