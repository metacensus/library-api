package service

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/metacensus/library-api/go/auth"
	v1 "github.com/metacensus/library-api/go/metacensus/v1"
	"github.com/metacensus/library-api/internal/memstore"
)

// fakeSender keeps each code it is handed, by address.
type fakeSender struct{ sent map[string][]string }

func (f *fakeSender) SendVerification(_ context.Context, to, code string) error {
	f.sent[to] = append(f.sent[to], code)
	return nil
}

// last is the latest code sent to addr.
func (f *fakeSender) last(t *testing.T, addr string) string {
	t.Helper()
	codes := f.sent[addr]
	if len(codes) == 0 {
		t.Fatalf("no code was sent to %s", addr)
	}
	return codes[len(codes)-1]
}

type verificationRig struct {
	mux    http.Handler
	sender *fakeSender
	now    *time.Time
	ada    *client
}

// newVerificationRig serves a service that sends email, on a clock a test
// moves, with Ada signed up.
func newVerificationRig(t *testing.T, verifications auth.Verifications) *verificationRig {
	t.Helper()
	now := time.Unix(1_700_000_000, 0).UTC()
	clock := func() time.Time { return now }
	if verifications == nil {
		verifications = auth.NewMemoryVerifications(clock)
	}
	sender := &fakeSender{sent: map[string][]string{}}
	mem := memstore.New(nil).WithClock(clock)
	mux := mount(newInMemory(Config{Store: mem, DeviceLinks: mem, Now: clock, Sender: sender, Verifications: verifications}))
	ada := newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")
	return &verificationRig{mux: mux, sender: sender, now: &now, ada: ada}
}

// topic is Ada's signed write of a topic.
func (r *verificationRig) topic() *httptest.ResponseRecorder {
	topic := &v1.Topic{Name: "Elections", Description: "voting reform"}
	interp, sig := r.ada.sign(topic)
	return r.ada.do("POST", "/topic", &v1.TopicCreateRequest{Content: topic, Interpretation: interp, UserSignature: sig})
}

func (r *verificationRig) confirm(code string) *v1.EmailVerification {
	var v v1.EmailVerification
	decode(r.ada.t, r.ada.do("POST", "/self/email-verification", &v1.EmailVerificationCreateRequest{Code: code}), &v)
	return &v
}

func TestEmailVerification_SignUpSendsACode(t *testing.T) {
	rig := newVerificationRig(t, nil)
	if code := rig.sender.last(t, "ada@example.com"); len(code) != 6 {
		t.Errorf("sign-up sent %q, want six digits", code)
	}
	var v v1.EmailVerification
	decode(t, rig.ada.do("GET", "/self/email-verification", nil), &v)
	if v.GetVerified() {
		t.Fatal("a new account is verified before its code came back")
	}
	if got, want := v.GetCode().GetExpires().AsTime(), rig.now.Add(auth.CodeTTL); !got.Equal(want) {
		t.Errorf("code expires %v, want %v", got, want)
	}
	if got, want := v.GetCode().GetNextSend().AsTime(), rig.now.Add(auth.CodeInterval); !got.Equal(want) {
		t.Errorf("next send %v, want %v", got, want)
	}
}

func TestEmailVerification_UnverifiedWrites(t *testing.T) {
	rig := newVerificationRig(t, nil)
	ada := rig.ada

	wantRefusal(t, "a signed write", rig.topic(), http.StatusForbidden, "email_unverified")
	wantRefusal(t, "an unsigned write", ada.do("POST", "/publication", &v1.PublicationCreateRequest{}), http.StatusForbidden, "email_unverified")

	var self v1.UserSigned
	decode(t, ada.do("GET", "/self", nil), &self)
	var key v1.KeySigned
	decode(t, ada.do("POST", "/self/key", enrolKey(ada, newClient(t, rig.mux), self.GetId())), &key)
	dev := newClient(t, rig.mux)
	var link v1.DeviceLink
	decode(t, dev.do("POST", "/device-link", &v1.DeviceLinkCreateRequest{PublicKey: dev.publicKey(), CredentialId: linkCredential, DeviceLabel: "Phone"}), &link)
	var claim v1.DeviceLinkClaim
	decode(t, ada.do("POST", "/device-link/"+link.GetId()+"/claim", &v1.DeviceLinkClaimCreateRequest{}), &claim)

	if !rig.confirm(rig.sender.last(t, "ada@example.com")).GetVerified() {
		t.Fatal("confirm did not verify")
	}
	var topic v1.TopicSigned
	decode(t, rig.topic(), &topic)
}

func TestEmailVerification_Confirm(t *testing.T) {
	rig := newVerificationRig(t, nil)
	code := rig.sender.last(t, "ada@example.com")
	other := "000000"
	if code == other {
		other = "000001"
	}
	wantRefusal(t, "a wrong code", rig.ada.do("POST", "/self/email-verification", &v1.EmailVerificationCreateRequest{Code: other}), http.StatusUnprocessableEntity, "code_wrong")
	rig.confirm(code)
	wantRefusal(t, "a used code", rig.ada.do("POST", "/self/email-verification", &v1.EmailVerificationCreateRequest{Code: code}), http.StatusUnprocessableEntity, "code_spent")

	var v v1.EmailVerification
	decode(t, rig.ada.do("GET", "/self/email-verification", nil), &v)
	if !v.GetVerified() || v.GetCode() != nil {
		t.Errorf("after confirm = %v, want verified and no code", &v)
	}
	wantRefusal(t, "a new code once verified", rig.ada.do("POST", "/self/email-verification/code", &v1.EmailVerificationCodeCreateRequest{}), http.StatusUnprocessableEntity, "invalid_content")
}

func TestEmailVerification_Expired(t *testing.T) {
	rig := newVerificationRig(t, nil)
	*rig.now = rig.now.Add(auth.CodeTTL)
	// The session expires with the code, so Ada logs in again.
	var session v1.Session
	decode(t, rig.ada.login(), &session)
	rig.ada.token = session.GetToken()
	wantRefusal(t, "an expired code", rig.ada.do("POST", "/self/email-verification", &v1.EmailVerificationCreateRequest{Code: rig.sender.last(t, "ada@example.com")}), http.StatusUnprocessableEntity, "code_spent")
}

func TestEmailVerification_NewCode(t *testing.T) {
	rig := newVerificationRig(t, nil)
	first := rig.sender.last(t, "ada@example.com")

	soon := rig.ada.do("POST", "/self/email-verification/code", &v1.EmailVerificationCodeCreateRequest{})
	wantRefusal(t, "a new code within a minute", soon, http.StatusTooManyRequests, "rate_limited")
	if got := soon.Header().Get("Retry-After"); got != "60" {
		t.Errorf("Retry-After = %q, want 60", got)
	}

	*rig.now = rig.now.Add(auth.CodeInterval)
	var c v1.EmailVerificationCode
	decode(t, rig.ada.do("POST", "/self/email-verification/code", &v1.EmailVerificationCodeCreateRequest{}), &c)
	if got := len(rig.sender.sent["ada@example.com"]); got != 2 {
		t.Fatalf("%d codes sent, want 2", got)
	}
	if got, want := c.GetExpires().AsTime(), rig.now.Add(auth.CodeTTL); !got.Equal(want) {
		t.Errorf("new code expires %v, want %v", got, want)
	}
	if second := rig.sender.last(t, "ada@example.com"); second != first {
		wantRefusal(t, "the replaced code", rig.ada.do("POST", "/self/email-verification", &v1.EmailVerificationCreateRequest{Code: first}), http.StatusUnprocessableEntity, "code_wrong")
		rig.confirm(second)
	}
}

// failingStart is a Verifications that cannot be reached.
type failingStart struct{ auth.Verifications }

func (failingStart) Start(context.Context, string) (auth.Code, error) {
	return auth.Code{}, errors.New("verifications unreachable")
}

func TestEmailVerification_StoreUnreachableEnrolsNoAccount(t *testing.T) {
	mem := memstore.New(nil)
	mux := mount(newInMemory(Config{Store: mem, Sender: &fakeSender{sent: map[string][]string{}}, Verifications: failingStart{}}))
	c := newClient(t, mux)
	user := &v1.User{Name: "Ada", Email: "ada@example.com", Country: "GB"}
	interp, sig := c.sign(user)
	wantRefusal(t, "sign-up", c.do("POST", "/signup", &v1.SignUpRequest{
		Content: user, Interpretation: interp, PublicKey: c.publicKey(), CredentialId: c.credentialID, UserHandle: c.userHandle, UserSignature: sig,
	}), http.StatusServiceUnavailable, "unavailable")
	if users, _ := mem.ListUsers(t.Context()); len(users) != 0 {
		t.Errorf("%d accounts enrolled, want none", len(users))
	}
}

// Without a Sender, every account counts as verified.
func TestEmailVerification_NoSender(t *testing.T) {
	_, mux := newTestServer(t)
	ada := newClient(t, mux)
	signUpAs(t, ada, "Ada", "ada@example.com")

	var v v1.EmailVerification
	decode(t, ada.do("GET", "/self/email-verification", nil), &v)
	if !v.GetVerified() {
		t.Error("an account is unverified where the service sends no email")
	}
	wantRefusal(t, "a new code", ada.do("POST", "/self/email-verification/code", &v1.EmailVerificationCodeCreateRequest{}), http.StatusUnprocessableEntity, "invalid_content")
}
