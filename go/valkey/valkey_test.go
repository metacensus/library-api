package valkey

import (
	"context"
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
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
)

func TestConfig_Options(t *testing.T) {
	ca := caPEM(t)
	caFile := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(caFile, ca, 0o600); err != nil {
		t.Fatal(err)
	}
	valid := func(edit func(*Config)) Config {
		cfg := Config{
			Sentinels:        []string{"sentinel-0:26379", "sentinel-1:26379"},
			MasterSet:        "primary-set",
			Username:         "standard",
			Password:         "store-password",
			SentinelUsername: "sentinel",
			SentinelPassword: "sentinel-password",
			Prefix:           "standard:",
		}
		if edit != nil {
			edit(&cfg)
		}
		return cfg
	}
	for _, tt := range []struct {
		name        string
		cfg         Config
		wantErr     bool
		wantTLS     bool
		wantTimeout time.Duration
	}{
		{name: "error - no Sentinels", cfg: valid(func(c *Config) { c.Sentinels = nil }), wantErr: true},
		{name: "error - no MasterSet", cfg: valid(func(c *Config) { c.MasterSet = "" }), wantErr: true},
		{name: "error - no Prefix", cfg: valid(func(c *Config) { c.Prefix = "" }), wantErr: true},
		{name: "error - both CAPEM and CAFile", cfg: valid(func(c *Config) { c.CAPEM, c.CAFile = ca, caFile }), wantErr: true},
		{name: "error - a CAPEM holding no certificate", cfg: valid(func(c *Config) { c.CAPEM = []byte("not a certificate") }), wantErr: true},
		{name: "error - a CAFile that cannot be read", cfg: valid(func(c *Config) { c.CAFile = filepath.Join(t.TempDir(), "missing.pem") }), wantErr: true},
		{name: "success - in the clear", cfg: valid(nil), wantTimeout: DefaultTimeout},
		{name: "success - TLS from CAPEM", cfg: valid(func(c *Config) { c.CAPEM = ca }), wantTLS: true, wantTimeout: DefaultTimeout},
		{name: "success - TLS from CAFile", cfg: valid(func(c *Config) { c.CAFile = caFile }), wantTLS: true, wantTimeout: DefaultTimeout},
		{name: "success - the default Sentinel user", cfg: valid(func(c *Config) { c.SentinelUsername = "" }), wantTimeout: DefaultTimeout},
		{name: "success - a Timeout of its own", cfg: valid(func(c *Config) { c.Timeout = 3 * time.Second }), wantTimeout: 3 * time.Second},
		{name: "success - a negative Timeout is the default", cfg: valid(func(c *Config) { c.Timeout = -time.Second }), wantTimeout: DefaultTimeout},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opt, err := tt.cfg.options()
			if (err != nil) != tt.wantErr {
				t.Fatalf("options() = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			s := opt.Sentinel
			if s.MasterSet != tt.cfg.MasterSet || s.Username != tt.cfg.SentinelUsername || s.Password != tt.cfg.SentinelPassword ||
				opt.Username != tt.cfg.Username || opt.Password != tt.cfg.Password ||
				len(opt.InitAddress) != len(tt.cfg.Sentinels) || !opt.DisableCache {
				t.Errorf("options() = %+v, not as cfg says", opt)
			}
			if gotTLS := opt.TLSConfig != nil && opt.TLSConfig.RootCAs != nil && s.TLSConfig == opt.TLSConfig; gotTLS != tt.wantTLS {
				t.Errorf("TLS to the store and the Sentinels = %v, want %v", gotTLS, tt.wantTLS)
			}
			if got := tt.cfg.timeout(); got != tt.wantTimeout {
				t.Errorf("timeout() = %v, want %v", got, tt.wantTimeout)
			}
		})
	}
}

var errConnectionRefused = errors.New("connection refused")

// TestFailed: a caller's own context ending reads as that context's error, and
// anything else, the Client's timeout passing among them, as a store that could
// not answer.
func TestFailed(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	for _, tt := range []struct {
		name            string
		ctx             context.Context
		err             func() error
		wantErr         error
		wantUnavailable bool
	}{
		{
			name:    "success - the caller's context canceled",
			ctx:     canceled,
			err:     func() error { return context.Canceled },
			wantErr: context.Canceled,
		},
		{
			name:    "success - the caller's deadline passed",
			ctx:     expired,
			err:     func() error { return context.DeadlineExceeded },
			wantErr: context.DeadlineExceeded,
		},
		{
			name: "error - the Client's timeout passed",
			ctx:  context.Background(),
			err: func() error {
				call, cancel := (&Client{timeout: time.Nanosecond}).bound(context.Background())
				defer cancel()
				<-call.Done()
				return call.Err()
			},
			wantErr:         context.DeadlineExceeded,
			wantUnavailable: true,
		},
		{
			name:            "error - the store's own error",
			ctx:             context.Background(),
			err:             func() error { return errConnectionRefused },
			wantErr:         errConnectionRefused,
			wantUnavailable: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := failed(tt.ctx, tt.err())
			if !errors.Is(got, tt.wantErr) {
				t.Errorf("failed() = %v, want one wrapping %v", got, tt.wantErr)
			}
			if gotUnavailable := errors.Is(got, auth.ErrUnavailable); gotUnavailable != tt.wantUnavailable {
				t.Errorf("failed() = %v, wrapping auth.ErrUnavailable %v; want %v", got, gotUnavailable, tt.wantUnavailable)
			}
		})
	}
}

// caPEM is a self-signed CA certificate in PEM.
func caPEM(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             time.Now(),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}
