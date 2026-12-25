// Package valkey keeps a service's short-lived state in Valkey: sessions
// (auth.Sessions), login challenges (auth.Challenges), rate counts
// (service.Counters) and the pacing of calls to an outside provider (Pacer),
// each shared by every replica that connects to the same store.
//
// A Client finds the primary through Sentinel and follows a failover by
// itself. Every key it writes begins with Config.Prefix, and expires when the
// state it holds does, so the store needs no sweep and may be wiped: a wipe
// signs everyone out and restarts every count, and loses nothing else.
//
// Each instant a promise turns on is the caller's clock, passed into the
// store, so a token or window ends exactly when its expiry says; the Pacer
// alone reads the store's clock, the one every replica shares.
//
// A store that cannot answer is an error wrapping auth.ErrUnavailable, never a
// refusal.
package valkey

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"time"

	vk "github.com/valkey-io/valkey-go"

	"github.com/metacensus/library-api/go/auth"
)

// Config says how to reach the store and where in it to keep the keys.
type Config struct {
	// Sentinels are the host:port of each Sentinel watching the store.
	// Required.
	Sentinels []string
	// MasterSet is the name the Sentinels know the store's primary by.
	// Required.
	MasterSet string

	// Username and Password authenticate to the store; both empty sends no
	// AUTH.
	Username string
	Password string
	// SentinelPassword authenticates to the Sentinels; empty sends no AUTH.
	SentinelPassword string

	// CAPEM, or the file CAFile names, holds the PEM certificates that sign
	// the store's and the Sentinels' TLS certificates; set one, and every
	// connection is TLS. Neither connects in the clear.
	CAPEM  []byte
	CAFile string

	// Prefix begins every key the Client writes, such as "standard:", so
	// services sharing a store keep apart. Required.
	Prefix string
}

// Client is a connection to the store, safe for concurrent use. The zero
// value is not ready; use New.
type Client struct {
	vk     vk.Client
	prefix string
}

// New connects to the store cfg names.
func New(cfg Config) (*Client, error) {
	opt, err := cfg.options()
	if err != nil {
		return nil, err
	}
	return dial(opt, cfg.Prefix)
}

func dial(opt vk.ClientOption, prefix string) (*Client, error) {
	c, err := vk.NewClient(opt)
	if err != nil {
		return nil, fmt.Errorf("valkey: connect: %w", unavailable(err))
	}
	return &Client{vk: c, prefix: prefix}, nil
}

// Close closes the Client's connections.
func (c *Client) Close() { c.vk.Close() }

// topologyRefresh is how often the Client asks the Sentinels which node is
// primary, beside the failover events it hears; it catches one it missed.
const topologyRefresh = 5 * time.Second

// options is cfg as the client takes it, or why it cannot be.
func (cfg Config) options() (vk.ClientOption, error) {
	switch {
	case len(cfg.Sentinels) == 0:
		return vk.ClientOption{}, errors.New("valkey: Config.Sentinels is required")
	case cfg.MasterSet == "":
		return vk.ClientOption{}, errors.New("valkey: Config.MasterSet is required")
	case cfg.Prefix == "":
		return vk.ClientOption{}, errors.New("valkey: Config.Prefix is required")
	case cfg.CAPEM != nil && cfg.CAFile != "":
		return vk.ClientOption{}, errors.New("valkey: set Config.CAPEM or Config.CAFile, not both")
	}
	pem := cfg.CAPEM
	if cfg.CAFile != "" {
		b, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return vk.ClientOption{}, fmt.Errorf("valkey: read Config.CAFile: %w", err)
		}
		pem = b
	}
	var tlsConfig *tls.Config
	if pem != nil {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return vk.ClientOption{}, errors.New("valkey: the CA holds no PEM certificate")
		}
		tlsConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return vk.ClientOption{
		InitAddress: cfg.Sentinels,
		Username:    cfg.Username,
		Password:    cfg.Password,
		TLSConfig:   tlsConfig,
		Sentinel: vk.SentinelOption{
			MasterSet:               cfg.MasterSet,
			Password:                cfg.SentinelPassword,
			TLSConfig:               tlsConfig,
			TopologyRefreshInterval: topologyRefresh,
		},
		// Every read here is of state another replica may change.
		DisableCache: true,
	}, nil
}

// key is the Client's key for parts, joined by colons after its prefix.
func (c *Client) key(kind, id string) string { return c.prefix + kind + ":" + id }

// digest is the hex SHA-256 of a token: the store holds no token it hands out,
// so reading the store yields none a caller could present.
func digest(token []byte) string {
	sum := sha256.Sum256(token)
	return hex.EncodeToString(sum[:])
}

// unavailable marks err as a store that could not answer.
func unavailable(err error) error { return fmt.Errorf("%w: %w", auth.ErrUnavailable, err) }

// refused reports whether err is the store's nil reply, which every script
// here returns for a refusal; any other error is the store's failure.
func refused(err error) bool { return vk.IsValkeyNil(err) }
