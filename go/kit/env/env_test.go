package env_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/kit/env"
)

func getenv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// writeTLS writes a self-signed certificate as ca.pem, cert.pem and key.pem
// into a temp dir and returns the dir.
func writeTLS(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		IsCA:         true,
		KeyUsage:     x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	for name, b := range map[string][]byte{
		"ca.pem":   certPEM,
		"cert.pem": certPEM,
		"key.pem":  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
	} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestRequiredNamesEveryUnsetVariable(t *testing.T) {
	r := env.New(getenv(nil))
	r.Temporal()
	r.HealthCheckAddress()
	r.Required("TASK_QUEUE")
	err := r.Err()
	if err == nil {
		t.Fatal("want an error")
	}
	for _, name := range []string{"TEMPORAL_ADDRESS", "TEMPORAL_NAMESPACE", "HEALTH_CHECK_ADDRESS", "TASK_QUEUE"} {
		if !strings.Contains(err.Error(), name+" is unset") {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
}

func TestAddress(t *testing.T) {
	tests := []struct {
		name, value string
		ok          bool
	}{
		{"host and port", "temporal:7233", true},
		{"empty host", ":8081", true},
		{"port zero", "127.0.0.1:0", true},
		{"no port", "temporal", false},
		{"empty port", "temporal:", false},
		{"non-numeric port", "temporal:http", false},
		{"port too large", "temporal:65536", false},
		{"unbracketed ipv6", "::1:7233", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := env.New(getenv(map[string]string{"ADDR": tt.value}))
			if got := r.Address("ADDR"); got != tt.value {
				t.Errorf("Address = %q, want %q", got, tt.value)
			}
			if err := r.Err(); (err == nil) != tt.ok {
				t.Errorf("Err = %v, ok want %v", err, tt.ok)
			}
		})
	}
}

func TestDialAddress(t *testing.T) {
	for value, ok := range map[string]bool{"temporal:7233": true, ":7233": false, "temporal:0": false, "temporal": false} {
		r := env.New(getenv(map[string]string{"ADDR": value}))
		r.DialAddress("ADDR")
		if err := r.Err(); (err == nil) != ok {
			t.Errorf("DialAddress(%q): Err = %v, ok want %v", value, err, ok)
		}
	}
}

func TestFailJoinsAppProblems(t *testing.T) {
	r := env.New(getenv(map[string]string{"N": "x"}))
	r.Required("MISSING")
	r.Fail("N", errors.New("not an integer"))
	err := r.Err()
	if err == nil || !strings.Contains(err.Error(), "MISSING is unset") || !strings.Contains(err.Error(), "N: not an integer") {
		t.Errorf("Err = %v", err)
	}
}

func TestTemporalPlaintext(t *testing.T) {
	r := env.New(getenv(map[string]string{
		"TEMPORAL_ADDRESS":   "temporal:7233",
		"TEMPORAL_NAMESPACE": "app-staging",
	}))
	got := r.Temporal()
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	if got.Address != "temporal:7233" || got.Namespace != "app-staging" || got.TLS != nil {
		t.Errorf("Temporal = %+v", got)
	}
}

func TestTemporalTLS(t *testing.T) {
	dir := writeTLS(t)
	r := env.New(getenv(map[string]string{
		"TEMPORAL_ADDRESS":         "temporal:7233",
		"TEMPORAL_NAMESPACE":       "app-staging",
		"TEMPORAL_TLS_CA_PATH":     filepath.Join(dir, "ca.pem"),
		"TEMPORAL_TLS_CERT_PATH":   filepath.Join(dir, "cert.pem"),
		"TEMPORAL_TLS_KEY_PATH":    filepath.Join(dir, "key.pem"),
		"TEMPORAL_TLS_SERVER_NAME": "frontend.example",
	}))
	got := r.Temporal()
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	if got.TLS == nil || got.TLS.ServerName != "frontend.example" || got.TLS.RootCAs == nil || len(got.TLS.Certificates) != 1 {
		t.Errorf("TLS = %+v", got.TLS)
	}
}

func TestTemporalPartialTLSRefused(t *testing.T) {
	trio := []string{"TEMPORAL_TLS_CA_PATH", "TEMPORAL_TLS_CERT_PATH", "TEMPORAL_TLS_KEY_PATH"}
	for _, set := range trio {
		t.Run(set, func(t *testing.T) {
			r := env.New(getenv(map[string]string{
				"TEMPORAL_ADDRESS":   "temporal:7233",
				"TEMPORAL_NAMESPACE": "app-staging",
				set:                  "/some/path",
			}))
			if got := r.Temporal(); got.TLS != nil {
				t.Errorf("TLS = %+v, want nil", got.TLS)
			}
			if err := r.Err(); err == nil || !strings.Contains(err.Error(), "set together or not at all") {
				t.Errorf("Err = %v", err)
			}
		})
	}
}

func TestTemporalReportsEveryTLSFailure(t *testing.T) {
	dir := writeTLS(t)
	r := env.New(getenv(map[string]string{
		"TEMPORAL_ADDRESS":       "temporal:7233",
		"TEMPORAL_NAMESPACE":     "app-staging",
		"TEMPORAL_TLS_CA_PATH":   "/nonexistent/ca.pem",
		"TEMPORAL_TLS_CERT_PATH": filepath.Join(dir, "cert.pem"),
		"TEMPORAL_TLS_KEY_PATH":  "/nonexistent/key.pem",
	}))
	r.Temporal()
	err := r.Err()
	if err == nil || !strings.Contains(err.Error(), "TEMPORAL_TLS_CA_PATH") || !strings.Contains(err.Error(), "TEMPORAL_TLS_KEY_PATH") {
		t.Errorf("Err = %v", err)
	}
}

func TestTemporalUnreadableTLSRefused(t *testing.T) {
	r := env.New(getenv(map[string]string{
		"TEMPORAL_ADDRESS":       "temporal:7233",
		"TEMPORAL_NAMESPACE":     "app-staging",
		"TEMPORAL_TLS_CA_PATH":   "/nonexistent/ca.pem",
		"TEMPORAL_TLS_CERT_PATH": "/nonexistent/cert.pem",
		"TEMPORAL_TLS_KEY_PATH":  "/nonexistent/key.pem",
	}))
	r.Temporal()
	if err := r.Err(); err == nil || !strings.Contains(err.Error(), "TEMPORAL_TLS_CA_PATH") {
		t.Errorf("Err = %v", err)
	}
}

func TestMalformedAddressesAreAllReported(t *testing.T) {
	r := env.New(getenv(map[string]string{
		"TEMPORAL_ADDRESS":     "temporal",
		"TEMPORAL_NAMESPACE":   "app-staging",
		"HEALTH_CHECK_ADDRESS": "8081",
	}))
	r.Temporal()
	r.HealthCheckAddress()
	err := r.Err()
	if err == nil || !strings.Contains(err.Error(), "TEMPORAL_ADDRESS") || !strings.Contains(err.Error(), "HEALTH_CHECK_ADDRESS") {
		t.Errorf("Err = %v", err)
	}
}

func TestOptionalAndAppFields(t *testing.T) {
	type app struct{ Queue, Region string }
	r := env.New(getenv(map[string]string{"TASK_QUEUE": "q"}))
	a := app{Queue: r.Required("TASK_QUEUE"), Region: r.Optional("REGION")}
	if err := r.Err(); err != nil {
		t.Fatal(err)
	}
	if a != (app{Queue: "q"}) {
		t.Errorf("app = %+v", a)
	}
}
