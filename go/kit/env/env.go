// Package env reads a Go worker's environment at startup: the Temporal
// connection and the health address every worker shares, and the app's own
// fields through the same Reader. Nothing has a default, and Err names every
// problem at once. It imports only the standard library and holds no globals:
// the environment arrives as a getenv function, os.Getenv in main.
package env

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
)

// Reader reads named variables and keeps each problem it finds. Its methods
// return the zero value for a problem, and Err reports them together.
type Reader struct {
	getenv func(string) string
	errs   []error
}

// New is a Reader over getenv, os.Getenv in a binary.
func New(getenv func(string) string) *Reader {
	return &Reader{getenv: getenv}
}

// Err is every problem the Reader found, joined, or nil.
func (r *Reader) Err() error {
	return errors.Join(r.errs...)
}

func (r *Reader) fail(format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf(format, args...))
}

// Required is the value of name, a problem when it is unset or empty.
func (r *Reader) Required(name string) string {
	v := r.getenv(name)
	if v == "" {
		r.fail("%s is unset", name)
	}
	return v
}

// Optional is the value of name, empty when unset.
func (r *Reader) Optional(name string) string {
	return r.getenv(name)
}

// Fail records err as a problem with name, for an app's own parse of a value
// it read: an integer, a duration, a bool.
func (r *Reader) Fail(name string, err error) {
	r.fail("%s: %v", name, err)
}

// Address is the value of name, a problem when it is not a host:port to listen
// on. The host may be empty (":8081") and the port may be 0.
func (r *Reader) Address(name string) string {
	return r.address(name, false)
}

// DialAddress is the value of name, a problem when it is not a host:port to
// dial: the host is non-empty and the port is above 0.
func (r *Reader) DialAddress(name string) string {
	return r.address(name, true)
}

func (r *Reader) address(name string, dial bool) string {
	v := r.Required(name)
	if v == "" {
		return v
	}
	host, port, err := net.SplitHostPort(v)
	if err != nil {
		r.fail("%s is %q, want host:port", name, v)
		return v
	}
	p, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		r.fail("%s is %q, whose port is not 0 to 65535", name, v)
	} else if dial && (host == "" || p == 0) {
		r.fail("%s is %q, want a host and a port above 0 to dial", name, v)
	}
	return v
}

// HealthCheckAddress is HEALTH_CHECK_ADDRESS, the host:port the worker's
// health endpoint listens on.
func (r *Reader) HealthCheckAddress() string {
	return r.Address("HEALTH_CHECK_ADDRESS")
}

// Temporal is a worker's connection to its Temporal frontend.
type Temporal struct {
	// Address is TEMPORAL_ADDRESS, the frontend's host:port.
	Address string
	// Namespace is TEMPORAL_NAMESPACE.
	Namespace string
	// TLS is built from the TEMPORAL_TLS_* variables, nil for a plaintext dial.
	// TEMPORAL_TLS_SERVER_NAME applies only with the full trio of paths.
	TLS *tls.Config
}

// Temporal reads TEMPORAL_ADDRESS and TEMPORAL_NAMESPACE, and builds the TLS
// config from TEMPORAL_TLS_CA_PATH, TEMPORAL_TLS_CERT_PATH and
// TEMPORAL_TLS_KEY_PATH, which are set together or not at all, with
// TEMPORAL_TLS_SERVER_NAME as the name the frontend's certificate bears.
func (r *Reader) Temporal() Temporal {
	t := Temporal{
		Address:   r.DialAddress("TEMPORAL_ADDRESS"),
		Namespace: r.Required("TEMPORAL_NAMESPACE"),
	}
	paths := []string{
		r.Optional("TEMPORAL_TLS_CA_PATH"),
		r.Optional("TEMPORAL_TLS_CERT_PATH"),
		r.Optional("TEMPORAL_TLS_KEY_PATH"),
	}
	set := 0
	for _, p := range paths {
		if p != "" {
			set++
		}
	}
	switch set {
	case 0:
	case len(paths):
		t.TLS = r.tlsConfig(paths[0], paths[1], paths[2], r.Optional("TEMPORAL_TLS_SERVER_NAME"))
	default:
		r.fail("TEMPORAL_TLS_CA_PATH, TEMPORAL_TLS_CERT_PATH and TEMPORAL_TLS_KEY_PATH are set together or not at all")
	}
	return t
}

func (r *Reader) tlsConfig(caPath, certPath, keyPath, serverName string) *tls.Config {
	failed := false
	pool := x509.NewCertPool()
	if ca, err := os.ReadFile(caPath); err != nil {
		r.fail("TEMPORAL_TLS_CA_PATH: %v", err)
		failed = true
	} else if !pool.AppendCertsFromPEM(ca) {
		r.fail("TEMPORAL_TLS_CA_PATH %q holds no PEM certificate", caPath)
		failed = true
	}
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		r.fail("TEMPORAL_TLS_CERT_PATH and TEMPORAL_TLS_KEY_PATH: %v", err)
		failed = true
	}
	if failed {
		return nil
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS12,
		RootCAs:      pool,
		Certificates: []tls.Certificate{cert},
		ServerName:   serverName,
	}
}
