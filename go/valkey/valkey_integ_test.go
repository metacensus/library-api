//go:build integration

package valkey

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	vk "github.com/valkey-io/valkey-go"

	"github.com/metacensus/library-api/go/auth"
	"github.com/metacensus/library-api/go/auth/challengetest"
	"github.com/metacensus/library-api/go/auth/sessiontest"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/go/service"
	"github.com/metacensus/library-api/go/service/counterstest"
	"github.com/metacensus/library-api/go/signing"
	"github.com/metacensus/library-api/go/store"
	"github.com/metacensus/library-api/go/store/storetest"
)

const (
	image            = "valkey/valkey:9.0.1-alpine"
	password         = "store-password"
	sentinelUser     = "sentinel"
	sentinelPassword = "sentinel-password"
	masterSet        = "primary-set"
)

// set is a primary and the Sentinel watching it, in one network.
type set struct {
	ids      []string          // the containers'
	sentinel string            // the Sentinel's address on this host
	dial     map[string]string // the address the Sentinel names, mapped to this host's
	ca       []byte            // the PEM CA that signs both's certificates; nil serves in the clear
}

// shared is the set every test but the outage's and TLS's reaches, started
// once in TestMain.
var shared set

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	network := "valkey-test-" + strings.ToLower(rand.Text())
	if _, err := docker("network", "create", network); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer docker("network", "rm", network)
	var err error
	shared, err = startSet(network, false)
	defer shared.remove()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	code := m.Run()
	if code != 0 {
		fmt.Fprintln(os.Stderr, shared.logs())
	}
	return code
}

// startSet starts a set in network, serving TLS alone under certificates it
// mints when withTLS is set. It answers the containers it started, whatever
// else fails.
func startSet(network string, withTLS bool) (set, error) {
	var s set
	primaryConf := "port 6379\n"
	sentinelConf := "port 26379\n"
	var files map[string][]byte
	if withTLS {
		ca, cert, key, err := certificates("primary")
		if err != nil {
			return s, err
		}
		s.ca = ca
		files = map[string][]byte{"/tmp/cert.pem": cert, "/tmp/key.pem": key, "/tmp/ca.pem": ca}
		tlsConf := "tls-cert-file /tmp/cert.pem\ntls-key-file /tmp/key.pem\ntls-ca-cert-file /tmp/ca.pem\ntls-auth-clients no\n"
		primaryConf = "port 0\ntls-port 6379\n" + tlsConf
		sentinelConf = "port 0\ntls-port 26379\ntls-replication yes\n" + tlsConf
	}
	primaryConf += "requirepass " + password + "\n"
	// The Sentinel admits a named user alone, its default user off.
	sentinelConf += fmt.Sprintf("user default off\nuser %s on >%s +@all\n"+
		"sentinel resolve-hostnames yes\nsentinel announce-hostnames yes\n"+
		"sentinel monitor %s primary 6379 1\nsentinel auth-pass %s %s\n", sentinelUser, sentinelPassword, masterSet, masterSet, password)

	primary, primaryAddr, err := start(network, "primary", "6379", "Ready to accept connections", serving("valkey-server", primaryConf, files)...)
	s.ids = append(s.ids, primary)
	if err != nil {
		return s, err
	}
	sentinel, sentinelAddr, err := start(network, "sentinel", "26379", "+monitor master "+masterSet, serving("valkey-sentinel", sentinelConf, files)...)
	s.ids = append(s.ids, sentinel)
	if err != nil {
		return s, err
	}
	s.sentinel = sentinelAddr
	s.dial = map[string]string{"primary:6379": primaryAddr}
	return s, nil
}

// serving is the command that writes files, each under its path, and conf,
// then runs server on conf.
func serving(server, conf string, files map[string][]byte) []string {
	var script strings.Builder
	for path, contents := range files {
		fmt.Fprintf(&script, "printf '%%s' '%s' > %s && ", contents, path)
	}
	fmt.Fprintf(&script, "printf '%%s' '%s' > /tmp/server.conf && exec %s /tmp/server.conf", conf, server)
	return []string{"sh", "-c", script.String()}
}

func (s set) remove() {
	for _, id := range s.ids {
		if id != "" {
			docker("rm", "-f", id)
		}
	}
}

// logs is every container's log in the set.
func (s set) logs() string {
	var all strings.Builder
	for _, id := range s.ids {
		logs, _ := docker("logs", id)
		fmt.Fprintln(&all, logs)
	}
	return all.String()
}

// certificates mints a CA, and a certificate it signs for names and this
// host's loopback, answering the CA's, the certificate's and its key's PEM.
func certificates(names ...string) (ca, cert, key []byte, err error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, err
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: names[0]},
		DNSNames:     names,
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}, caTemplate, &leafKey.PublicKey, caKey)
	if err != nil {
		return nil, nil, nil, err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(leafKey)
	if err != nil {
		return nil, nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}),
		pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), nil
}

// start runs image in network under alias with args, publishing port on this
// host's loopback, and waits until its log holds ready. It answers the
// container's id, once there is one, and the published port's address.
func start(network, alias, port, ready string, args ...string) (id, addr string, err error) {
	id, err = docker(append([]string{"run", "-d", "--quiet", "--network", network, "--network-alias", alias, "-p", "127.0.0.1::" + port, image}, args...)...)
	if err != nil {
		return "", "", err
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		logs, err := docker("logs", id)
		if err != nil {
			return id, "", err
		}
		if strings.Contains(logs, ready) {
			break
		}
		if time.Now().After(deadline) {
			return id, "", fmt.Errorf("%s: no %q in its log after 30s:\n%s", alias, ready, logs)
		}
	}
	addr, err = docker("port", id, port+"/tcp")
	return id, strings.SplitN(addr, "\n", 2)[0], err
}

// docker runs the Docker CLI, answering its trimmed output.
func docker(args ...string) (string, error) {
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out)), nil
}

// client is a Client on the set, built from a Config as a service builds
// one, under a prefix of the test's own. The Sentinel names the primary by its
// address inside the containers' network, which this host reaches at another,
// and its certificate by that name.
func (s set) client(t *testing.T) *Client {
	t.Helper()
	prefix := "test-" + rand.Text() + ":"
	opt, err := Config{
		Sentinels:        []string{s.sentinel},
		MasterSet:        masterSet,
		Password:         password,
		SentinelUsername: sentinelUser,
		SentinelPassword: sentinelPassword,
		CAPEM:            s.ca,
		Prefix:           prefix,
	}.options()
	if err != nil {
		t.Fatal(err)
	}
	opt.DialCtxFn = func(ctx context.Context, addr string, d *net.Dialer, tc *tls.Config) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, err
		}
		if mapped, ok := s.dial[addr]; ok {
			addr = mapped
		}
		if tc == nil {
			return d.DialContext(ctx, "tcp", addr)
		}
		tc = tc.Clone()
		tc.ServerName = host
		return (&tls.Dialer{NetDialer: d, Config: tc}).DialContext(ctx, "tcp", addr)
	}
	c, err := dial(opt, prefix, DefaultTimeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	return c
}

// TestSentinel_OverTLS: a Client configured with a CA reaches a set serving
// TLS alone, Sentinel and primary both.
func TestSentinel_OverTLS(t *testing.T) {
	network := "valkey-test-" + strings.ToLower(rand.Text())
	if _, err := docker("network", "create", network); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { docker("network", "rm", network) })
	s, err := startSet(network, true)
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(s.logs())
		}
		s.remove()
	})
	if err != nil {
		t.Fatal(err)
	}
	sessions := NewSessions(s.client(t), auth.MemoryConfig{})
	tok, err := sessions.IssueWithKey(t.Context(), "user:ada", "key:ada")
	if err != nil {
		t.Fatal(err)
	}
	if caller, err := sessions.Resolve(t.Context(), tok.Access); err != nil || caller != "user:ada" {
		t.Errorf("Resolve = %q, %v; want user:ada", caller, err)
	}
}

func TestSessions_Conformance(t *testing.T) {
	c := shared.client(t)
	sessiontest.Run(t, sessiontest.Harness{
		Open: func(_ *testing.T, now func() time.Time) auth.Sessions {
			return NewSessions(c, auth.MemoryConfig{Now: now})
		},
	})
}

func TestChallenges_Conformance(t *testing.T) {
	c := shared.client(t)
	challengetest.Run(t, challengetest.Harness{
		Open: func(_ *testing.T, now func() time.Time) auth.Challenges {
			return NewChallenges(c, auth.ChallengeConfig{Now: now})
		},
	})
}

func TestKeyRequests_Conformance(t *testing.T) {
	c := shared.client(t)
	storetest.RunKeyRequests(t, storetest.KeyRequestsHarness{
		Open: func(*testing.T) store.KeyRequests {
			return NewKeyRequests(c, signing.ParticipantPolicy(storetest.Origin), nil)
		},
		Signatures: storetest.Hard,
		Concurrent: true,
	})
}

// TestKeyRequests_CallerCancelled: a call whose caller's context has ended
// answers that context's error, as is.
func TestKeyRequests_CallerCancelled(t *testing.T) {
	k := NewKeyRequests(shared.client(t), signing.ParticipantPolicy(storetest.Origin), nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := k.GetKeyRequest(ctx, "a-request"); !errors.Is(err, context.Canceled) || store.KindOf(err) != "" {
		t.Errorf("GetKeyRequest = %v, want context.Canceled and no Kind", err)
	}
}

// moving is a clock the test moves.
type moving struct {
	mu sync.Mutex
	t  time.Time
}

func (m *moving) now() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.t
}

func (m *moving) pass(d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.t = m.t.Add(d)
}

// openKeyRequests is a KeyRequests on a clock the test moves, and a request
// builder on it: a request for key recorded now and expiring after ttl.
func openKeyRequests(t *testing.T) (*KeyRequests, *moving, func(key *ecdsa.PrivateKey, ttl time.Duration) (*v1.KeyRequest, string)) {
	t.Helper()
	clock := &moving{t: time.Now().UTC()}
	k := NewKeyRequests(shared.client(t), signing.ParticipantPolicy(storetest.Origin), clock.now)
	request := func(key *ecdsa.PrivateKey, ttl time.Duration) (*v1.KeyRequest, string) {
		t.Helper()
		keyID, err := signing.KeyID(&key.PublicKey)
		if err != nil {
			t.Fatal(err)
		}
		now := clock.now()
		return storetest.KeyRequest(t, key, storetest.RPID, now, now.Add(ttl)), keyID
	}
	return k, clock, request
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

// TestKeyRequests_ExpireOnTheClock: a request written while live is absent
// once the store's clock passes its expires, and its id is free again, under
// the verifier it is posted again with.
func TestKeyRequests_ExpireOnTheClock(t *testing.T) {
	k, clock, request := openKeyRequests(t)
	ctx := t.Context()
	req, keyID := request(newKey(t), 10*time.Minute)
	if err := k.CreateKeyRequest(ctx, store.KeyRequestCreate{Request: req, SessionVerifier: "first"}); err != nil {
		t.Fatalf("CreateKeyRequest = %v, want nil", err)
	}
	if err := k.CreateKeyRequest(ctx, store.KeyRequestCreate{Request: req}); store.KindOf(err) != store.AlreadyExists {
		t.Fatalf("CreateKeyRequest while live = %v, want AlreadyExists", err)
	}

	clock.pass(10 * time.Minute)

	if _, err := k.GetKeyRequest(ctx, req.GetId()); store.KindOf(err) != store.NotFound {
		t.Errorf("GetKeyRequest after expires = %v, want NotFound", err)
	}
	if err := k.SpendKeyRequest(ctx, store.KeyRequestSpend{ID: req.GetId(), SessionVerifier: "first"}); store.KindOf(err) != store.NotFound {
		t.Errorf("SpendKeyRequest after expires = %v, want NotFound", err)
	}
	if held, err := k.KeyRequestHoldsKey(ctx, []string{keyID}); err != nil || held {
		t.Errorf("KeyRequestHoldsKey after expires = %v, %v; want false, nil", held, err)
	}
	again, _ := request(newKey(t), 10*time.Minute)
	again.Id = req.GetId()
	if err := k.CreateKeyRequest(ctx, store.KeyRequestCreate{Request: again, SessionVerifier: "second"}); err != nil {
		t.Fatalf("CreateKeyRequest under the expired id = %v, want nil", err)
	}
	got, err := k.GetKeyRequest(ctx, again.GetId())
	if err != nil || got.GetPublicKey() != again.GetPublicKey() {
		t.Errorf("GetKeyRequest = %v, %v; want the request posted again", got, err)
	}
	if err := k.SpendKeyRequest(ctx, store.KeyRequestSpend{ID: again.GetId(), SessionVerifier: "first"}); store.KindOf(err) != store.Unauthenticated {
		t.Errorf("SpendKeyRequest under the expired request's verifier = %v, want Unauthenticated", err)
	}
	if err := k.SpendKeyRequest(ctx, store.KeyRequestSpend{ID: again.GetId(), SessionVerifier: "second"}); err != nil {
		t.Errorf("SpendKeyRequest under its own verifier = %v, want nil", err)
	}
}

// TestKeyRequests_KeyHeldByTheLaterRequest: a key two requests name is held
// until the later of them expires.
func TestKeyRequests_KeyHeldByTheLaterRequest(t *testing.T) {
	k, clock, request := openKeyRequests(t)
	ctx := t.Context()
	key := newKey(t)
	later, keyID := request(key, 10*time.Minute)
	earlier, _ := request(key, 5*time.Minute)
	for _, req := range []*v1.KeyRequest{later, earlier} {
		if err := k.CreateKeyRequest(ctx, store.KeyRequestCreate{Request: req}); err != nil {
			t.Fatalf("CreateKeyRequest = %v, want nil", err)
		}
	}

	clock.pass(5 * time.Minute)
	if held, err := k.KeyRequestHoldsKey(ctx, []string{keyID}); err != nil || !held {
		t.Errorf("KeyRequestHoldsKey once the earlier expires = %v, %v; want true, nil", held, err)
	}

	clock.pass(5 * time.Minute)
	if held, err := k.KeyRequestHoldsKey(ctx, []string{keyID}); err != nil || held {
		t.Errorf("KeyRequestHoldsKey once the later expires = %v, %v; want false, nil", held, err)
	}
}

func TestCounters_Conformance(t *testing.T) {
	c := shared.client(t)
	counterstest.Run(t, counterstest.Harness{
		Open: func(_ *testing.T, now func() time.Time) service.Counters { return NewCounters(c, now) },
	})
}

// TestSessions_RenewWithoutAKey: a refresh token that records no key, as one
// written before sessions recorded keys, ends its lineage when it is renewed,
// and is refused; the lineage leaves its caller's, and the caller's other
// lineages stand.
func TestSessions_RenewWithoutAKey(t *testing.T) {
	c := shared.client(t)
	ctx := t.Context()
	s := NewSessions(c, auth.MemoryConfig{})
	caller := "user:" + rand.Text()
	tok, err := s.IssueWithKey(ctx, caller, "key:ada")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.IssueWithKey(ctx, caller, "key:ada")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimPrefix(lineageKey(t, ctx, c, s.refreshKey(tok.Refresh)), c.key("session:lineage", ""))
	if err := c.vk.Do(ctx, c.vk.B().Hdel().Key(s.refreshKey(tok.Refresh)).Field("key").Build()).Error(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.RenewWithKey(ctx, tok.Refresh); err == nil {
		t.Error("RenewWithKey of a token that records no key succeeded, want it refused")
	}
	if _, err := s.Resolve(ctx, tok.Access); err == nil {
		t.Error("the lineage's access token still resolves, want it ended")
	}
	member, err := c.vk.Do(ctx, c.vk.B().Sismember().Key(c.key("session:caller", caller)).Member(id).Build()).AsBool()
	if err != nil {
		t.Fatal(err)
	}
	if member {
		t.Error("the ended lineage is still among the caller's")
	}
	if got, err := s.Resolve(ctx, other.Access); err != nil || got != caller {
		t.Errorf("the caller's other lineage: Resolve = %q, %v; want %q", got, err, caller)
	}
	if _, _, _, err := s.RenewWithKey(ctx, other.Refresh); err != nil {
		t.Errorf("the caller's other lineage does not renew: %v", err)
	}
}

// TestKeys_UnderThePrefix: every key a store writes begins with the prefix,
// and expires.
func TestKeys_UnderThePrefix(t *testing.T) {
	c := shared.client(t)
	ctx := t.Context()
	tok, err := NewSessions(c, auth.MemoryConfig{}).IssueWithKey(ctx, "user:ada", "key:ada")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewChallenges(c, auth.ChallengeConfig{}).Issue(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := NewCounters(c, nil).Take(ctx, "k", service.Rate{Max: 1, Window: time.Minute}); err != nil {
		t.Fatal(err)
	}
	if err := NewPacer(c, "p", time.Minute, nil).Wait(ctx); err != nil {
		t.Fatal(err)
	}
	keys, err := c.vk.Do(ctx, c.vk.B().Keys().Pattern(c.prefix+"*").Build()).AsStrSlice()
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 7 {
		t.Errorf("keys under the prefix = %q, want a session's access, refresh, lineage and caller's lineages, a challenge, a count and a pace", keys)
	}
	for _, k := range keys {
		ttl, err := c.vk.Do(ctx, c.vk.B().Pttl().Key(k).Build()).AsInt64()
		if err != nil || ttl <= 0 {
			t.Errorf("PTTL %s = %d, %v; want it to expire", k, ttl, err)
		}
	}
	if _, err := NewSessions(c, auth.MemoryConfig{}).Resolve(ctx, tok.Access); err != nil {
		t.Errorf("Resolve: %v", err)
	}
}

// TestSessions_CallerLineages: a caller's lineages hold only those still live,
// so they stay as many as the caller's sessions. Each case issues lineages,
// ends some, then issues one more, which drops those gone.
func TestSessions_CallerLineages(t *testing.T) {
	c := shared.client(t)
	s := NewSessions(c, auth.MemoryConfig{})
	for _, tt := range []struct {
		name  string
		issue int
		end   func(t *testing.T, ctx context.Context, caller string, issued []auth.Tokens)
		want  int64
	}{
		{name: "success - one per lineage", issue: 2, want: 3},
		{name: "success - Revoke drops its lineage", issue: 2, end: func(t *testing.T, ctx context.Context, _ string, issued []auth.Tokens) {
			if err := s.Revoke(ctx, issued[0].Refresh); err != nil {
				t.Fatal(err)
			}
		}, want: 2},
		{name: "success - IssueWithKey drops a lineage gone", issue: 2, end: func(t *testing.T, ctx context.Context, _ string, issued []auth.Tokens) {
			// As expiry would: every key of the first lineage gone.
			for _, k := range []string{lineageKey(t, ctx, c, s.refreshKey(issued[0].Refresh)), s.accessKey(issued[0].Access), s.refreshKey(issued[0].Refresh)} {
				if err := c.vk.Do(ctx, c.vk.B().Del().Key(k).Build()).Error(); err != nil {
					t.Fatal(err)
				}
			}
		}, want: 2},
		{name: "success - RevokeCaller drops them all", issue: 2, end: func(t *testing.T, ctx context.Context, caller string, _ []auth.Tokens) {
			if err := s.RevokeCaller(ctx, caller); err != nil {
				t.Fatal(err)
			}
		}, want: 1},
		{name: "success - RenewWithKey adds back a lineage missing from them", issue: 1, end: func(t *testing.T, ctx context.Context, caller string, issued []auth.Tokens) {
			id := strings.TrimPrefix(lineageKey(t, ctx, c, s.refreshKey(issued[0].Refresh)), c.key("session:lineage", ""))
			if err := c.vk.Do(ctx, c.vk.B().Srem().Key(c.key("session:caller", caller)).Member(id).Build()).Error(); err != nil {
				t.Fatal(err)
			}
			_, _, rotated, err := s.RenewWithKey(ctx, issued[0].Refresh)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.RevokeCaller(ctx, caller); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Resolve(ctx, rotated.Access); err == nil {
				t.Error("Resolve of the refreshed lineage after RevokeCaller succeeded, want it refused")
			}
		}, want: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			caller := "user:" + rand.Text()
			issued := make([]auth.Tokens, tt.issue)
			for i := range issued {
				tok, err := s.IssueWithKey(ctx, caller, "key:ada")
				if err != nil {
					t.Fatal(err)
				}
				issued[i] = tok
			}
			if tt.end != nil {
				tt.end(t, ctx, caller, issued)
			}
			if _, err := s.IssueWithKey(ctx, caller, "key:ada"); err != nil {
				t.Fatal(err)
			}
			got, err := c.vk.Do(ctx, c.vk.B().Scard().Key(c.key("session:caller", caller)).Build()).AsInt64()
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("SCARD of the caller's lineages = %d, want %d", got, tt.want)
			}
		})
	}
}

// TestSessions_CallerLineagesExpiry: a caller's lineages expire no sooner than
// the latest of its lineages, whichever IssueWithKey or RenewWithKey set it.
func TestSessions_CallerLineagesExpiry(t *testing.T) {
	c := shared.client(t)
	short := NewSessions(c, auth.MemoryConfig{RefreshTTL: time.Hour})
	long := NewSessions(c, auth.MemoryConfig{RefreshTTL: 2 * time.Hour})
	for _, tt := range []struct {
		name string
		// latest makes the caller's lineages and answers the refresh token
		// of the one that expires last.
		latest func(t *testing.T, ctx context.Context, caller string) string
	}{
		{name: "success - RenewWithKey extends them", latest: func(t *testing.T, ctx context.Context, caller string) string {
			tok, err := short.IssueWithKey(ctx, caller, "key:ada")
			if err != nil {
				t.Fatal(err)
			}
			_, _, rotated, err := long.RenewWithKey(ctx, tok.Refresh)
			if err != nil {
				t.Fatal(err)
			}
			return rotated.Refresh
		}},
		{name: "success - a shorter IssueWithKey keeps them", latest: func(t *testing.T, ctx context.Context, caller string) string {
			tok, err := long.IssueWithKey(ctx, caller, "key:ada")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := short.IssueWithKey(ctx, caller, "key:ada"); err != nil {
				t.Fatal(err)
			}
			return tok.Refresh
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			caller := "user:" + rand.Text()
			lineage := lineageKey(t, ctx, c, short.refreshKey(tt.latest(t, ctx, caller)))
			want, err := c.vk.Do(ctx, c.vk.B().Pexpiretime().Key(lineage).Build()).AsInt64()
			if err != nil || want <= 0 {
				t.Fatalf("PEXPIRETIME of the lineage = %d, %v; want it to expire", want, err)
			}
			got, err := c.vk.Do(ctx, c.vk.B().Pexpiretime().Key(c.key("session:caller", caller)).Build()).AsInt64()
			if err != nil {
				t.Fatal(err)
			}
			if got < want {
				t.Errorf("PEXPIRETIME of the caller's lineages = %d, want at least the lineage's %d", got, want)
			}
		})
	}
}

// lineageKey is the key of the lineage the token at key belongs to.
func lineageKey(t *testing.T, ctx context.Context, c *Client, key string) string {
	t.Helper()
	id, err := c.vk.Do(ctx, c.vk.B().Hget().Key(key).Field("lineage").Build()).ToString()
	if err != nil {
		t.Fatal(err)
	}
	return c.key("session:lineage", id)
}

// TestPacer_Wait: calls through Pacers on two Clients, as two replicas make
// them, go one interval apart.
func TestPacer_Wait(t *testing.T) {
	const interval = 100 * time.Millisecond
	const calls = 6
	name := rand.Text()
	first, second := shared.client(t), shared.client(t)
	second.prefix = first.prefix
	pacers := []*Pacer{NewPacer(first, name, interval, nil), NewPacer(second, name, interval, nil)}
	start := time.Now()
	var wg sync.WaitGroup
	for i := range calls {
		wg.Go(func() {
			if err := pacers[i%2].Wait(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if elapsed, want := time.Since(start), (calls-1)*interval; elapsed < want-interval/2 {
		t.Errorf("%d calls took %v, want at least %v", calls, elapsed, want)
	}
}

// TestStopped_IsUnavailable: once the store stops, every method answers an
// error wrapping auth.ErrUnavailable within the Client's timeout, on a context
// with no deadline of its own, never a refusal, and a Pacer with a fallback
// waits on it instead.
func TestStopped_IsUnavailable(t *testing.T) {
	ctx := t.Context()
	network := "valkey-test-" + strings.ToLower(rand.Text())
	if _, err := docker("network", "create", network); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { docker("network", "rm", network) })
	primary, addr, err := start(network, "store", "6379", "Ready to accept connections")
	if primary != "" {
		t.Cleanup(func() { docker("rm", "-f", primary) })
	}
	if err != nil {
		t.Fatal(err)
	}
	c, err := dial(vk.ClientOption{InitAddress: []string{addr}, DisableCache: true}, "test:", DefaultTimeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	sessions := NewSessions(c, auth.MemoryConfig{})
	challenges := NewChallenges(c, auth.ChallengeConfig{})
	counters := NewCounters(c, nil)
	keyRequests := NewKeyRequests(c, signing.ParticipantPolicy(storetest.Origin), nil)
	tok, err := sessions.IssueWithKey(ctx, "user:ada", "key:ada")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := docker("stop", primary); err != nil {
		t.Fatal(err)
	}

	// within is the Client's timeout and the slack a call takes to return.
	within := DefaultTimeout + time.Second
	var fellBack bool
	fallback := func(context.Context) error { fellBack = true; return nil }
	for _, tt := range []struct {
		name string
		call func(ctx context.Context) error
	}{
		{name: "error - Sessions.IssueWithKey", call: func(ctx context.Context) error {
			_, err := sessions.IssueWithKey(ctx, "user:ada", "key:ada")
			return err
		}},
		{name: "error - Sessions.Resolve", call: func(ctx context.Context) error { _, err := sessions.Resolve(ctx, tok.Access); return err }},
		{name: "error - Sessions.RenewWithKey", call: func(ctx context.Context) error { _, _, _, err := sessions.RenewWithKey(ctx, tok.Refresh); return err }},
		{name: "error - Sessions.Revoke", call: func(ctx context.Context) error { return sessions.Revoke(ctx, tok.Refresh) }},
		{name: "error - Sessions.RevokeCaller", call: func(ctx context.Context) error { return sessions.RevokeCaller(ctx, "user:ada") }},
		{name: "error - Challenges.Issue", call: func(ctx context.Context) error { _, _, err := challenges.Issue(ctx); return err }},
		{name: "error - Challenges.Spend", call: func(ctx context.Context) error { return challenges.Spend(ctx, make([]byte, 32)) }},
		{name: "error - KeyRequests.CreateKeyRequest", call: func(ctx context.Context) error {
			now := time.Now()
			req := storetest.KeyRequest(t, newKey(t), storetest.RPID, now, now.Add(time.Minute))
			return keyRequests.CreateKeyRequest(ctx, store.KeyRequestCreate{Request: req})
		}},
		{name: "error - KeyRequests.GetKeyRequest", call: func(ctx context.Context) error {
			_, err := keyRequests.GetKeyRequest(ctx, "a-request")
			return err
		}},
		{name: "error - KeyRequests.SpendKeyRequest", call: func(ctx context.Context) error {
			return keyRequests.SpendKeyRequest(ctx, store.KeyRequestSpend{ID: "a-request"})
		}},
		{name: "error - KeyRequests.KeyRequestHoldsKey", call: func(ctx context.Context) error {
			_, err := keyRequests.KeyRequestHoldsKey(ctx, []string{"a-key"})
			return err
		}},
		{name: "error - Counters.Take", call: func(ctx context.Context) error {
			_, _, err := counters.Take(ctx, "k", service.Rate{Max: 1, Window: time.Minute})
			return err
		}},
		{name: "error - Counters.Give", call: func(ctx context.Context) error { return counters.Give(ctx, "k") }},
		{name: "error - Pacer.Wait", call: func(ctx context.Context) error { return NewPacer(c, "p", time.Second, nil).Wait(ctx) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := returnsWithin(t, within, tt.call); !errors.Is(err, auth.ErrUnavailable) {
				t.Errorf("err = %v, want one wrapping auth.ErrUnavailable", err)
			}
		})
	}
	t.Run("success - Pacer.Wait falls back", func(t *testing.T) {
		err := returnsWithin(t, within, NewPacer(c, "p", time.Second, fallback).Wait)
		if err != nil || !fellBack {
			t.Errorf("Wait = %v, fell back %v; want nil, true", err, fellBack)
		}
	})
}

// returnsWithin is call's error on a context with no deadline, failing the
// test if call has not returned once within passes.
func returnsWithin(t *testing.T, within time.Duration, call func(context.Context) error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- call(context.Background()) }()
	select {
	case err := <-done:
		return err
	case <-time.After(within):
		t.Fatalf("no answer after %v", within)
		return nil
	}
}
