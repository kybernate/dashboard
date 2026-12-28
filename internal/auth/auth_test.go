package auth

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/kybernate/dashboard/internal/auth/oidctest"
)

func TestSealer(t *testing.T) {
	s, err := NewSealer([]byte(strings.Repeat("k", 32)))
	if err != nil {
		t.Fatal(err)
	}
	box, err := s.Seal(Session{IDToken: "id", Refresh: "r"}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	var got Session
	if err := s.Open(box, &got); err != nil || got.IDToken != "id" || got.Refresh != "r" {
		t.Fatalf("open: %+v %v", got, err)
	}
	other, _ := NewSealer([]byte(strings.Repeat("x", 32)))
	if err := other.Open(box, &got); !errors.Is(err, ErrInvalid) {
		t.Fatalf("another key: %v", err)
	}
	if err := s.Open(box[:len(box)-2]+"AA", &got); !errors.Is(err, ErrInvalid) {
		t.Fatalf("tampered: %v", err)
	}
	s.now = func() time.Time { return time.Now().Add(2 * time.Minute) }
	if err := s.Open(box, &got); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expired: %v", err)
	}
	if _, err := NewSealer([]byte("short")); err == nil {
		t.Fatal("a short secret was accepted")
	}
}

func TestProxy(t *testing.T) {
	trusted, err := ParseCIDRs("10.0.0.0/8, 192.168.1.5")
	if err != nil {
		t.Fatal(err)
	}
	p := &Proxy{UserHeader: "X-Forwarded-User", GroupsHeader: "X-Forwarded-Groups", Trusted: trusted}
	if err := p.Validate(); err == nil {
		t.Fatal("a pod network without a secret was accepted")
	}
	p.Secret = "s3cret"
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	loopback, _ := ParseCIDRs("127.0.0.1,::1")
	if err := (&Proxy{UserHeader: "X-User", Trusted: loopback}).Validate(); err != nil {
		t.Fatalf("a proxy in the pod: %v", err)
	}
	req := func(remote, user, groups, secret string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/api/session", nil)
		r.RemoteAddr = remote
		if user != "" {
			r.Header.Set("X-Forwarded-User", user)
		}
		if groups != "" {
			r.Header.Set("X-Forwarded-Groups", groups)
		}
		if secret != "" {
			r.Header.Set(SecretHeader, secret)
		}
		return r
	}
	user, groups, ok, err := p.Identity(req("10.1.2.3:4000", "alice", "devs, system:masters ,ops, system:nodes", "s3cret"))
	if err != nil || !ok || user != "alice" || len(groups) != 2 || groups[0] != "devs" || groups[1] != "ops" {
		t.Fatalf("trusted: %q %v %v %v", user, groups, ok, err)
	}
	if _, _, ok, err := p.Identity(req("172.16.0.1:4000", "mallory", "", "s3cret")); !ok || !errors.Is(err, ErrNotTrusted) {
		t.Fatalf("untrusted: %v %v", ok, err)
	}
	if _, _, ok, err := p.Identity(req("10.1.2.3:4000", "mallory", "", "")); !ok || !errors.Is(err, ErrNotTrusted) {
		t.Fatalf("trusted network without the secret: %v %v", ok, err)
	}
	if _, _, ok, err := p.Identity(req("10.1.2.3:4000", "system:kube-controller-manager", "", "s3cret")); !ok || !errors.Is(err, ErrSystemUser) {
		t.Fatalf("system user: %v %v", ok, err)
	}
	if _, _, ok, _ := p.Identity(req("10.1.2.3:4000", "", "", "")); ok {
		t.Fatal("no header counted as an identity")
	}
	p = &Proxy{UserHeader: "X-Forwarded-User", Secret: "s3cret"}
	if _, _, _, err := p.Identity(req("1.2.3.4:5", "alice", "", "wrong")); !errors.Is(err, ErrNotTrusted) {
		t.Fatalf("wrong secret: %v", err)
	}
	if user, _, _, err := p.Identity(req("1.2.3.4:5", "alice", "", "s3cret")); err != nil || user != "alice" {
		t.Fatalf("secret: %q %v", user, err)
	}
	if err := (&Proxy{UserHeader: "X-User"}).Validate(); err == nil {
		t.Fatal("a proxy without trust was accepted")
	}
}

func TestOIDCFlow(t *testing.T) {
	prov := oidctest.New()
	defer prov.Close()
	o := &OIDC{IssuerURL: prov.URL, ClientID: prov.ClientID, ClientSecret: prov.ClientSecret,
		RedirectURL: "http://dashboard/api/oidc/callback", Scopes: []string{"profile", "groups", "offline_access"}}
	ctx := context.Background()
	if err := o.Init(ctx); err != nil {
		t.Fatal(err)
	}
	target, pending := o.Start()
	// The provider's sign-in redirects back with the code at once.
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	back, _ := url.Parse(res.Header.Get("Location"))
	q := back.Query()
	if _, err := o.Finish(ctx, pending, "other-state", q.Get("code")); err == nil {
		t.Fatal("a wrong state was accepted")
	}
	sess, err := o.Finish(ctx, pending, q.Get("state"), q.Get("code"))
	if err != nil {
		t.Fatal(err)
	}
	if sess.User != "alice" || sess.IDToken == "" || sess.Refresh == "" || time.Until(sess.Expiry) < 50*time.Minute {
		t.Fatalf("session %+v", sess)
	}
	sess.Until = time.Now().Add(time.Hour)
	renewed, err := o.Refresh(ctx, sess)
	if err != nil || renewed.IDToken == "" || renewed.Refresh == "" || !renewed.Until.Equal(sess.Until) {
		t.Fatalf("refresh: %+v %v", renewed, err)
	}
	if _, err := o.Refresh(ctx, Session{Until: sess.Until}); err == nil {
		t.Fatal("refreshed without a refresh token")
	}
}
