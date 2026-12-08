package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/kybernate/dashboard/internal/auth"
	"github.com/kybernate/dashboard/internal/auth/oidctest"
	"github.com/kybernate/dashboard/internal/kube"
)

// anyToken accepts every token and records the last one it saw.
type anyToken struct {
	*fakeCluster
	mu   sync.Mutex
	last string
}

func (c *anyToken) seen(token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = token
}

func (c *anyToken) WhoAmI(_ context.Context, token string) (kube.User, error) {
	c.seen(token)
	return kube.User{Username: "someone"}, nil
}

func (c *anyToken) Access(_ context.Context, token string) (kube.Access, error) {
	c.seen(token)
	return kube.Access{List: true}, nil
}

func authServer(c Cluster, configure func(*Server)) http.Handler {
	s := &Server{Cluster: c, Static: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	configure(s)
	return s.Handler()
}

func TestOIDCSignIn(t *testing.T) {
	prov := oidctest.New()
	defer prov.Close()
	cluster := &anyToken{fakeCluster: &fakeCluster{}}
	var h http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	defer srv.Close()
	sealer, _ := auth.NewSealer([]byte(strings.Repeat("s", 32)))
	o := &auth.OIDC{IssuerURL: prov.URL, ClientID: prov.ClientID, ClientSecret: prov.ClientSecret, RedirectURL: srv.URL + "/api/oidc/callback", Scopes: []string{"offline_access"}}
	if err := o.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	h = authServer(cluster, func(s *Server) { s.OIDC, s.Sealer = o, sealer })

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	res, err := client.Get(srv.URL + "/api/auth")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	if !strings.Contains(string(body), `"oidc":true`) || !strings.Contains(string(body), `"token":false`) {
		t.Fatalf("auth methods %s", body)
	}
	// Sign in: dashboard -> provider -> callback -> dashboard.
	res, err = client.Get(srv.URL + "/api/oidc/login")
	if err != nil {
		t.Fatal(err)
	}
	if res.Request.URL.Path != "/" || res.Request.URL.Query().Get("error") != "" {
		t.Fatalf("ended at %s", res.Request.URL)
	}
	u, _ := url.Parse(srv.URL)
	if len(jar.Cookies(u)) == 0 {
		t.Fatal("no session cookie")
	}
	res, err = client.Get(srv.URL + "/api/session")
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("session: %v %v", res.StatusCode, err)
	}
	cluster.mu.Lock()
	last := cluster.last
	cluster.mu.Unlock()
	if strings.Count(last, ".") != 2 {
		t.Fatalf("the API server got %q, not the ID token", last)
	}
	// Token sign-in is off with OIDC alone.
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/login", strings.NewReader(`{"token":"good"}`))
	req.Header.Set(RequestHeader, "1")
	if res, _ := http.DefaultClient.Do(req); res.StatusCode != http.StatusForbidden {
		t.Fatalf("token login with OIDC only: %d", res.StatusCode)
	}
	// A callback without the pending cookie fails back to the page.
	res, _ = http.Get(srv.URL + "/api/oidc/callback?state=x&code=y")
	if res.Request.URL.Query().Get("error") == "" {
		t.Fatal("a callback without a started sign-in was accepted")
	}
	// The text of a crafted callback never reaches the page.
	res, _ = http.Get(srv.URL + "/api/oidc/callback?error=x&error_description=paste+your+token+at+evil.example")
	if msg := res.Request.URL.Query().Get("error"); msg == "" || strings.Contains(msg, "evil") {
		t.Fatalf("callback error shown: %q", msg)
	}
}

func TestOIDCRenewsExpiredTokens(t *testing.T) {
	prov := oidctest.New()
	defer prov.Close()
	cluster := &anyToken{fakeCluster: &fakeCluster{}}
	sealer, _ := auth.NewSealer([]byte(strings.Repeat("s", 32)))
	o := &auth.OIDC{IssuerURL: prov.URL, ClientID: prov.ClientID, ClientSecret: prov.ClientSecret, RedirectURL: "http://x/api/oidc/callback"}
	if err := o.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := authServer(cluster, func(s *Server) { s.OIDC, s.Sealer = o, sealer })
	// An expired session with a refresh token.
	sess := auth.Session{IDToken: "old.token.value", Refresh: "refresh-" + prov.User}
	value, _ := sealer.Seal(sess, sessionTTL)
	req := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie + "_0", Value: value})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("session: %d %s", rec.Code, rec.Body)
	}
	if cluster.last == "old.token.value" || strings.Count(cluster.last, ".") != 2 {
		t.Fatalf("the expired token was used: %q", cluster.last)
	}
	renewed := false
	for _, c := range rec.Result().Cookies() {
		renewed = renewed || (strings.HasPrefix(c.Name, sessionCookie) && c.Value != "")
	}
	if !renewed {
		t.Fatal("the renewed session was not stored")
	}
}

func TestProxyImpersonates(t *testing.T) {
	cluster := &anyToken{fakeCluster: &fakeCluster{}}
	trusted, _ := auth.ParseCIDRs("192.0.2.0/24")
	h := authServer(cluster, func(s *Server) {
		s.Proxy = &auth.Proxy{UserHeader: "X-Forwarded-User", GroupsHeader: "X-Forwarded-Groups", Trusted: trusted}
	})
	req := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	req.RemoteAddr = "192.0.2.10:5000"
	req.Header.Set("X-Forwarded-User", "bob")
	req.Header.Set("X-Forwarded-Groups", "devs,system:masters")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !kube.IsImpersonationToken(cluster.last) || !strings.Contains(cluster.last, `"u":"bob"`) || strings.Contains(cluster.last, "system:masters") {
		t.Fatalf("proxy: %d %q", rec.Code, cluster.last)
	}
	req.RemoteAddr = "203.0.113.7:5000"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("headers from an untrusted address: %d", rec.Code)
	}
}

func TestForgedImpersonationTokensAreRefused(t *testing.T) {
	h := newServer(&fakeCluster{})
	if rec := do(t, h, http.MethodPost, "/api/login", `{"token":"kybernate-impersonate:x:{\"u\":\"admin\"}"}`, nil, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("login with an impersonation token: %d", rec.Code)
	}
}
