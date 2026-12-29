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
	"time"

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
	if msg := res.Request.URL.Query().Get("error"); msg != signInExpired {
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
	sess := auth.Session{IDToken: "old.token.value", Refresh: "refresh-" + prov.User, Until: time.Now().Add(sessionTTL)}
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

// oidcServer is a dashboard with OIDC and, if token, with the token sign-in.
func oidcServer(t *testing.T, token bool) (http.Handler, *anyToken, *auth.Sealer, *oidctest.Provider) {
	t.Helper()
	prov := oidctest.New()
	t.Cleanup(prov.Close)
	cluster := &anyToken{fakeCluster: &fakeCluster{}}
	sealer, _ := auth.NewSealer([]byte(strings.Repeat("s", 32)))
	o := &auth.OIDC{IssuerURL: prov.URL, ClientID: prov.ClientID, ClientSecret: prov.ClientSecret, RedirectURL: "http://x/api/oidc/callback"}
	if err := o.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	return authServer(cluster, func(s *Server) { s.OIDC, s.Sealer, s.TokenLogin = o, sealer, &token }), cluster, sealer, prov
}

func sessionWith(t *testing.T, sealer *auth.Sealer, sess auth.Session) *http.Cookie {
	t.Helper()
	value, err := sealer.Seal(sess, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Cookie{Name: sessionCookie + "_0", Value: value}
}

func serve(h http.Handler, method, path, body string, cookies ...*http.Cookie) *http.Response {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set(RequestHeader, "1")
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Result()
}

// cookies maps the names of the cookies an answer sets to whether they hold
// a value; deleted ones map to false.
func cookies(res *http.Response) map[string]bool {
	out := map[string]bool{}
	for _, c := range res.Cookies() {
		out[c.Name] = c.MaxAge >= 0 && c.Value != ""
	}
	return out
}

func TestSigningInEndsTheOtherMethod(t *testing.T) {
	h, _, sealer, _ := oidcServer(t, true)
	session := sessionWith(t, sealer, auth.Session{IDToken: "a.b.c", Expiry: time.Now().Add(time.Hour), Until: time.Now().Add(time.Hour)})

	// With a token, while an OIDC session exists.
	set := cookies(serve(h, http.MethodPost, "/api/login", `{"token":"admin-token"}`, session))
	if keep, ok := set[sessionCookie+"_0"]; !ok || keep || !set[CookieName] {
		t.Fatalf("the token sign-in set %v", set)
	}

	// Through OIDC, while a token cookie exists.
	start := serve(h, http.MethodGet, "/api/oidc/login", "")
	back, err := http.DefaultTransport.RoundTrip(httptest.NewRequest(http.MethodGet, start.Header.Get("Location"), nil))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = back.Body.Close() }()
	u, _ := url.Parse(back.Header.Get("Location"))
	token := &http.Cookie{Name: CookieName, Value: "YWRtaW4tdG9rZW4"}
	set = cookies(serve(h, http.MethodGet, u.RequestURI(), "", start.Cookies()[0], token))
	if keep, ok := set[CookieName]; !ok || keep || !set[sessionCookie+"_0"] {
		t.Fatalf("the OIDC sign-in set %v", set)
	}
}

// Browsers from before the two methods excluded each other may hold both
// cookies. Then nobody is signed in, also not with the token once the OIDC
// session cannot be renewed.
func TestTwoIdentitiesAreNone(t *testing.T) {
	h, cluster, sealer, _ := oidcServer(t, true)
	token := &http.Cookie{Name: CookieName, Value: "YWRtaW4tdG9rZW4"}
	session := sessionWith(t, sealer, auth.Session{IDToken: "a.b.c", Expiry: time.Now().Add(time.Hour), Until: time.Now().Add(time.Hour)})
	res := serve(h, http.MethodGet, "/api/session", "", token, session)
	if set := cookies(res); res.StatusCode != http.StatusUnauthorized || len(set) != 2 || set[CookieName] || set[sessionCookie+"_0"] {
		t.Fatalf("both cookies: %d, set %v", res.StatusCode, set)
	}
	if cluster.last != "" {
		t.Fatalf("the request acted with %q", cluster.last)
	}
}

func TestRenewalKeepsTheEndOfTheSession(t *testing.T) {
	h, _, sealer, prov := oidcServer(t, false)
	until := time.Now().Add(10 * time.Minute)
	old := auth.Session{IDToken: "a.b.c", Refresh: "refresh-" + prov.User, Until: until}
	res := serve(h, http.MethodGet, "/api/session", "", sessionWith(t, sealer, old))
	if res.StatusCode != http.StatusOK || len(res.Cookies()) != 1 {
		t.Fatalf("renewal: %d %v", res.StatusCode, res.Cookies())
	}
	c := res.Cookies()[0]
	var renewed auth.Session
	if err := sealer.Open(c.Value, &renewed); err != nil || !renewed.Until.Equal(until) || c.MaxAge > 600 {
		t.Fatalf("renewed until %v instead of %v, MaxAge %d, %v", renewed.Until, until, c.MaxAge, err)
	}
	// After its end, and without one, a session is not renewed.
	for _, end := range []time.Time{time.Now().Add(-time.Second), {}} {
		old.Until = end
		res = serve(h, http.MethodGet, "/api/session", "", sessionWith(t, sealer, old))
		if set := cookies(res); res.StatusCode != http.StatusUnauthorized || len(set) != 1 || set[sessionCookie+"_0"] {
			t.Fatalf("until %v: %d, set %v", end, res.StatusCode, set)
		}
	}
}

func TestParallelRequestsRenewOnce(t *testing.T) {
	h, _, sealer, prov := oidcServer(t, false)
	prov.Rotate = true
	c := sessionWith(t, sealer, auth.Session{IDToken: "a.b.c", Refresh: "refresh-" + prov.User, Until: time.Now().Add(time.Hour)})
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if res := serve(h, http.MethodGet, "/api/session", "", c); res.StatusCode != http.StatusOK || !cookies(res)[c.Name] {
				t.Errorf("parallel request: %d %v", res.StatusCode, cookies(res))
			}
		})
	}
	wg.Wait()
	// So does a request that was sent before the answers arrived.
	if res := serve(h, http.MethodGet, "/api/session", "", c); res.StatusCode != http.StatusOK {
		t.Fatalf("late request: %d", res.StatusCode)
	}
}

func TestAnOutageOfTheProviderKeepsTheSession(t *testing.T) {
	h, _, sealer, prov := oidcServer(t, false)
	sess := auth.Session{IDToken: "a.b.c", Refresh: "refresh-" + prov.User, Until: time.Now().Add(time.Hour)}
	c := sessionWith(t, sealer, sess)
	prov.Down.Store(true)
	if res := serve(h, http.MethodGet, "/api/session", "", c); res.StatusCode != http.StatusServiceUnavailable || len(res.Cookies()) != 0 {
		t.Fatalf("outage: %d %v", res.StatusCode, res.Cookies())
	}
	// An ID token that is still valid works on.
	sess.Expiry = time.Now().Add(20 * time.Second)
	if res := serve(h, http.MethodGet, "/api/session", "", sessionWith(t, sealer, sess)); res.StatusCode != http.StatusOK {
		t.Fatalf("outage with a valid token: %d", res.StatusCode)
	}
	prov.Down.Store(false)
	if res := serve(h, http.MethodGet, "/api/session", "", c); res.StatusCode != http.StatusOK {
		t.Fatalf("after the outage: %d", res.StatusCode)
	}
	// A refresh token the provider refuses ends the session.
	sess.Refresh, sess.Expiry = "revoked", time.Time{}
	res := serve(h, http.MethodGet, "/api/session", "", sessionWith(t, sealer, sess))
	if set := cookies(res); res.StatusCode != http.StatusUnauthorized || len(set) != 1 || set[c.Name] {
		t.Fatalf("revoked: %d, set %v", res.StatusCode, set)
	}
}
