// Package server serves the dashboard UI and its JSON API.
//
// Users sign in with a Kubernetes bearer token, through OpenID Connect, or
// through an authenticating proxy, see package auth. A token or the tokens
// of an OIDC session are kept in HttpOnly cookies and forwarded with every
// request to the API server, so Kubernetes RBAC decides what each user may
// see and change. The server keeps no session state; only behind a proxy
// does it act through impersonation with a ServiceAccount of its own.
package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/watch"

	"github.com/kybernate/dashboard/internal/auth"
	"github.com/kybernate/dashboard/internal/kube"
)

// Cluster is the part of the Kubernetes API the dashboard uses, always on
// behalf of the user whose token is passed.
type Cluster interface {
	WhoAmI(ctx context.Context, token string) (kube.User, error)
	Access(ctx context.Context, token string) (kube.Access, error)
	ListGPUNodes(ctx context.Context, token string) ([]kube.GPUNode, error)
	WatchGPUNodes(ctx context.Context, token string) (watch.Interface, error)
	ListGPUWorkloads(ctx context.Context, token string) ([]kube.GPUWorkload, error)
	WatchGPUWorkloads(ctx context.Context, token string) (watch.Interface, error)
	SetWorkloadState(ctx context.Context, token, namespace, name, state string) error
	ListModels(ctx context.Context, token string) ([]kube.Model, error)
	WatchModels(ctx context.Context, token string) (watch.Interface, error)
	SetReservation(ctx context.Context, token, node, uuid string, reserved bool) (kube.GPUNode, error)
	ModelAction(ctx context.Context, token, namespace, name, action, value string) error
	ChangeModel(ctx context.Context, token, namespace, name string, change kube.ModelChange) (kube.Model, error)
}

const (
	// CookieName is the cookie that holds the user's token.
	CookieName = "kybernate_token"
	// RequestHeader must be set on every request that changes something. A
	// page of another origin cannot set it without a CORS preflight, which
	// the server never allows.
	RequestHeader = "X-Kybernate-Request"
	// maxTokenBytes keeps the cookie below the 4 KiB browsers accept.
	maxTokenBytes = 2800
	// sessionCookie holds the sealed OIDC session, split over numbered
	// cookies when it is large; pendingCookie the state of a sign-in.
	sessionCookie = "kybernate_session"
	pendingCookie = "kybernate_oidc"
	// sessionTTL bounds an OIDC session from the sign-in on, also with
	// refresh tokens.
	sessionTTL = 12 * time.Hour
	// cookiePart is the largest value of one cookie.
	cookiePart = 3500
	// maxBodyBytes is the largest request body of the API.
	maxBodyBytes = 64 << 10
)

// Codes of a failed OIDC sign-in in /?error=. The page has a fixed text for
// each of them and never shows the parameter itself: any link could set it.
const (
	signInExpired  = "expired"
	signInRefused  = "refused"
	signInFailed   = "failed"
	signInTooLarge = "too-large"
)

// Server serves the dashboard.
type Server struct {
	Cluster Cluster
	// TokenLogin allows signing in with a bearer token. The zero value
	// allows it unless OIDC or Proxy is set.
	TokenLogin *bool
	// OIDC, if set, signs users in through an OpenID Connect provider;
	// Sealer encrypts its sessions.
	OIDC   *auth.OIDC
	Sealer *auth.Sealer
	// Proxy, if set, takes the user from the headers of an authenticating
	// proxy and acts for them through impersonation.
	Proxy *auth.Proxy
	// ClusterName is shown in the header of the dashboard.
	ClusterName string
	// Static holds index.html and the assets of the UI.
	Static  fs.FS
	Version string
	Log     *slog.Logger

	renewals renewals
}

// Handler returns the HTTP handler of the dashboard.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("GET /api/auth", s.authMethods)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/oidc/login", s.oidcLogin)
	mux.HandleFunc("GET /api/oidc/callback", s.oidcCallback)
	mux.HandleFunc("GET /api/session", s.withToken(s.session))
	mux.HandleFunc("GET /api/gpunodes", s.withToken(s.listGPUNodes))
	mux.HandleFunc("GET /api/gpunodes/events", s.withToken(s.gpuNodeEvents))
	mux.HandleFunc("PUT /api/gpunodes/{node}/gpus/{uuid}/reservation", s.withToken(s.setReservation))
	mux.HandleFunc("GET /api/workloads", s.withToken(s.listWorkloads))
	mux.HandleFunc("PUT /api/workloads/{namespace}/{name}/state", s.withToken(s.setWorkloadState))
	mux.HandleFunc("GET /api/models", s.withToken(s.listModels))
	mux.HandleFunc("PATCH /api/models/{namespace}/{name}", s.withToken(s.changeModel))
	mux.HandleFunc("POST /api/models/{namespace}/{name}/actions", s.withToken(s.modelAction))
	unknown := func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "unknown API endpoint"})
	}
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE"} {
		mux.HandleFunc(method+" /api/", unknown)
	}
	mux.Handle("GET /", http.FileServerFS(s.Static))
	return securityHeaders(readBody(sameOrigin(mux)))
}

type sessionBody struct {
	User        kube.User   `json:"user"`
	Access      kube.Access `json:"access"`
	ClusterName string      `json:"clusterName,omitempty"`
	Version     string      `json:"version,omitempty"`
}

type errorBody struct {
	Error string `json:"error"`
}

func (s *Server) tokenLogin() bool {
	if s.TokenLogin != nil {
		return *s.TokenLogin
	}
	return s.OIDC == nil && s.Proxy == nil
}

// authMethods tells the sign-in page which methods it offers.
func (s *Server) authMethods(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"token": s.tokenLogin(), "oidc": s.OIDC != nil, "proxy": s.Proxy != nil})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if !s.tokenLogin() {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "signing in with a token is turned off"})
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "the request is not valid JSON"})
		return
	}
	token := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(req.Token), "Bearer "))
	switch {
	case token == "":
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "enter a token"})
		return
	case len(token) > maxTokenBytes:
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "the token is too long for a browser cookie"})
		return
	case kube.IsImpersonationToken(token):
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "this is not a Kubernetes token"})
		return
	}
	body, err := s.sessionFor(r.Context(), token)
	if err != nil {
		s.writeError(w, err)
		return
	}
	http.SetCookie(w, tokenCookie(r, base64.RawURLEncoding.EncodeToString([]byte(token)), 0))
	// A browser is signed in with one method at a time.
	s.clearSession(w, r)
	s.Log.Info("user signed in", "user", body.User.Username)
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, tokenCookie(r, "", -1))
	s.clearSession(w, r)
	w.WriteHeader(http.StatusNoContent)
}

// oidcLogin sends the browser to the provider's sign-in.
func (s *Server) oidcLogin(w http.ResponseWriter, r *http.Request) {
	if s.OIDC == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "OIDC is not configured"})
		return
	}
	target, pending := s.OIDC.Start()
	sealedPending, err := s.Sealer.Seal(pending, 10*time.Minute)
	if err != nil {
		s.writeError(w, err)
		return
	}
	c := cookie(r, pendingCookie, sealedPending, 600) // #nosec G124 -- HttpOnly, Lax for the redirect back, Secure behind TLS
	c.SameSite = http.SameSiteLaxMode                 // the provider redirects back cross-site
	c.Path = "/api/oidc/"
	http.SetCookie(w, c)
	http.Redirect(w, r, target, http.StatusFound)
}

// oidcCallback finishes the sign-in and keeps the user's tokens.
func (s *Server) oidcCallback(w http.ResponseWriter, r *http.Request) {
	if s.OIDC == nil {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "OIDC is not configured"})
		return
	}
	fail := func(code string) {
		http.Redirect(w, r, "/?error="+code, http.StatusFound)
	}
	// Only a sign-in started here gets an answer about the provider: the
	// callback could be any link, and its text would show on this page.
	var pending auth.Pending
	c, err := r.Cookie(pendingCookie)
	if err != nil || s.Sealer.Open(c.Value, &pending) != nil {
		fail(signInExpired)
		return
	}
	if e := r.URL.Query().Get("error"); e != "" {
		s.Log.Info("the identity provider refused a sign-in", "error", e, "description", r.URL.Query().Get("error_description"))
		fail(signInRefused)
		return
	}
	gone := cookie(r, pendingCookie, "", -1) // #nosec G124 -- deletes the cookie
	gone.Path = "/api/oidc/"
	http.SetCookie(w, gone)
	sess, err := s.OIDC.Finish(r.Context(), pending, r.URL.Query().Get("state"), r.URL.Query().Get("code"))
	if err != nil {
		s.Log.Warn("OIDC sign-in failed", "error", err)
		fail(signInFailed)
		return
	}
	sess.Until = time.Now().Add(sessionTTL)
	if err := s.setSession(w, r, sess); err != nil {
		s.Log.Warn("OIDC sign-in failed", "user", sess.User, "error", err)
		if errors.Is(err, errSessionTooLarge) {
			fail(signInTooLarge)
		} else {
			fail(signInFailed)
		}
		return
	}
	// A browser is signed in with one method at a time.
	http.SetCookie(w, tokenCookie(r, "", -1))
	s.Log.Info("user signed in through OIDC", "user", sess.User)
	http.Redirect(w, r, "/", http.StatusFound)
}

var errSessionTooLarge = errors.New("the ID token is too large for browser cookies; limit the groups in the token")

// setSession seals an OIDC session into cookies, valid until its end.
func (s *Server) setSession(w http.ResponseWriter, r *http.Request, sess auth.Session) error {
	ttl := time.Until(sess.Until)
	value, err := s.Sealer.Seal(sess, ttl)
	if err != nil {
		return err
	}
	parts := (len(value) + cookiePart - 1) / cookiePart
	if parts > 3 {
		return errSessionTooLarge
	}
	for i := 0; i < 3; i++ {
		name := fmt.Sprintf("%s_%d", sessionCookie, i)
		if i < parts {
			end := min((i+1)*cookiePart, len(value))
			http.SetCookie(w, cookie(r, name, value[i*cookiePart:end], max(1, int(ttl.Seconds()))))
		} else if _, err := r.Cookie(name); err == nil {
			http.SetCookie(w, cookie(r, name, "", -1))
		}
	}
	return nil
}

// session reads the OIDC session from the cookies, or false.
func (s *Server) readSession(r *http.Request) (auth.Session, bool) {
	if s.OIDC == nil || s.Sealer == nil {
		return auth.Session{}, false
	}
	var b strings.Builder
	for i := 0; i < 3; i++ {
		c, err := r.Cookie(fmt.Sprintf("%s_%d", sessionCookie, i))
		if err != nil {
			break
		}
		b.WriteString(c.Value)
	}
	var sess auth.Session
	if b.Len() == 0 || s.Sealer.Open(b.String(), &sess) != nil {
		return auth.Session{}, false
	}
	return sess, true
}

// signedInTwice reports whether a request carries a token and an OIDC
// session. Signing in never leaves both, so it is unclear who the user is.
func (s *Server) signedInTwice(r *http.Request) bool {
	if s.OIDC == nil || !s.tokenLogin() {
		return false
	}
	token, err := r.Cookie(CookieName)
	if err != nil || token.Value == "" {
		return false
	}
	_, err = r.Cookie(sessionCookie + "_0")
	return err == nil
}

// renewSession returns the session with a fresh ID token, or false after
// answering the request.
func (s *Server) renewSession(w http.ResponseWriter, r *http.Request, sess auth.Session) (auth.Session, bool) {
	renewed, err := s.renewals.do(r.Context(), sess, s.OIDC.Refresh)
	switch {
	case errors.Is(err, auth.ErrSessionEnded):
		s.Log.Info("an OIDC session ended", "user", sess.User, "reason", err)
		s.clearSession(w, r)
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: auth.ErrSessionEnded.Error()})
		return auth.Session{}, false
	case err != nil && time.Now().Before(sess.Expiry):
		return sess, true // still valid, the next request tries again
	case err != nil:
		s.Log.Warn("renewing an OIDC session failed", "user", sess.User, "error", err)
		writeJSON(w, http.StatusServiceUnavailable, errorBody{Error: "the identity provider could not renew the session, try again"})
		return auth.Session{}, false
	}
	if err := s.setSession(w, r, renewed); err != nil {
		s.clearSession(w, r)
		writeJSON(w, http.StatusUnauthorized, errorBody{Error: err.Error()})
		return auth.Session{}, false
	}
	return renewed, true
}

func (s *Server) clearSession(w http.ResponseWriter, r *http.Request) {
	for i := 0; i < 3; i++ {
		name := fmt.Sprintf("%s_%d", sessionCookie, i)
		if _, err := r.Cookie(name); err == nil {
			http.SetCookie(w, cookie(r, name, "", -1))
		}
	}
}

func (s *Server) session(w http.ResponseWriter, r *http.Request, token string) {
	body, err := s.sessionFor(r.Context(), token)
	if err != nil {
		if errors.Is(err, kube.ErrUnauthorized) {
			http.SetCookie(w, tokenCookie(r, "", -1))
		}
		s.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Server) sessionFor(ctx context.Context, token string) (sessionBody, error) {
	user, err := s.Cluster.WhoAmI(ctx, token)
	if err != nil {
		return sessionBody{}, err
	}
	access, err := s.Cluster.Access(ctx, token)
	if err != nil {
		return sessionBody{}, err
	}
	return sessionBody{User: user, Access: access, ClusterName: s.ClusterName, Version: s.Version}, nil
}

func (s *Server) listGPUNodes(w http.ResponseWriter, r *http.Request, token string) {
	nodes, err := s.Cluster.ListGPUNodes(r.Context(), token)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": nodes})
}

// Timing of the event stream and of request bodies. Variables so that tests can shorten them.
var (
	eventDebounce     = 250 * time.Millisecond
	eventKeepAlive    = 25 * time.Second
	eventWatchRestart = time.Second
	eventWriteTimeout = 30 * time.Second
	bodyReadTimeout   = 15 * time.Second
)

// gpuNodeEvents streams the GPUNodes and the GPUWorkloads as server-sent
// events: once at the start and again after every change of either,
// debounced. The watches run with the user's token, so RBAC applies as for
// every other request. When the token expires, the stream ends and the
// browser's reconnect fails with 401.
func (s *Server) gpuNodeEvents(w http.ResponseWriter, r *http.Request, token string) {
	if _, ok := w.(http.Flusher); !ok {
		writeJSON(w, http.StatusInternalServerError, errorBody{Error: "streaming is not supported"})
		return
	}
	ctx := r.Context()
	snapshot, err := s.snapshot(ctx, token)
	if err != nil {
		s.writeError(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	// A client that stops reading ends its stream instead of blocking it.
	ctl := http.NewResponseController(w)
	deadline := func() { _ = ctl.SetWriteDeadline(time.Now().Add(eventWriteTimeout)) }
	defer func() { _ = ctl.SetWriteDeadline(time.Time{}) }()

	send := func(payload map[string]any) bool {
		raw, err := json.Marshal(payload)
		if err != nil {
			return false
		}
		deadline()
		if _, err := fmt.Fprintf(w, "event: gpunodes\ndata: %s\n\n", raw); err != nil {
			return false
		}
		return ctl.Flush() == nil
	}
	if !send(snapshot) {
		return
	}

	beat := func() bool {
		deadline()
		_, err := fmt.Fprint(w, ": keep-alive\n\n")
		return err == nil && ctl.Flush() == nil
	}

	keepAlive := time.NewTicker(eventKeepAlive)
	defer keepAlive.Stop()
	for ctx.Err() == nil {
		watchers, err := s.watchAll(ctx, token)
		if err != nil {
			s.Log.Warn("watching GPUNodes failed", "error", err)
			return
		}
		cont := s.streamChanges(ctx, watchers, keepAlive.C, beat, token, send)
		for _, wt := range watchers {
			wt.Stop()
		}
		if !cont {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(eventWatchRestart):
		}
	}
}

// snapshot reads the GPUNodes, the GPUWorkloads and the Models.
func (s *Server) snapshot(ctx context.Context, token string) (map[string]any, error) {
	nodes, err := s.Cluster.ListGPUNodes(ctx, token)
	if err != nil {
		return nil, err
	}
	workloads, err := s.Cluster.ListGPUWorkloads(ctx, token)
	if err != nil {
		return nil, err
	}
	models, err := s.Cluster.ListModels(ctx, token)
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": nodes, "workloads": workloads, "models": models}, nil
}

// watchAll watches the GPUNodes and, if the user may, the GPUWorkloads.
func (s *Server) watchAll(ctx context.Context, token string) ([]watch.Interface, error) {
	nodes, err := s.Cluster.WatchGPUNodes(ctx, token)
	if err != nil {
		return nil, err
	}
	out := []watch.Interface{nodes}
	if wl, err := s.Cluster.WatchGPUWorkloads(ctx, token); err == nil {
		out = append(out, wl)
	}
	if ms, err := s.Cluster.WatchModels(ctx, token); err == nil {
		out = append(out, ms)
	}
	return out, nil
}

// streamChanges sends a snapshot after changes until a watch ends. It
// returns false if the client is gone or the lists cannot be read.
func (s *Server) streamChanges(ctx context.Context, watchers []watch.Interface, keepAlive <-chan time.Time, beat func() bool, token string, send func(map[string]any) bool) bool {
	changed := make(chan struct{}, 1)
	ended := make(chan struct{}, len(watchers))
	for _, wt := range watchers {
		go func(wt watch.Interface) {
			for range wt.ResultChan() {
				select {
				case changed <- struct{}{}:
				default:
				}
			}
			ended <- struct{}{}
		}(wt)
	}
	var debounce <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return false
		case <-ended:
			return true
		case <-keepAlive:
			if !beat() {
				return false
			}
		case <-changed:
			if debounce == nil {
				debounce = time.After(eventDebounce)
			}
		case <-debounce:
			debounce = nil
			snapshot, err := s.snapshot(ctx, token)
			if err != nil {
				s.Log.Warn("reading the state for the event stream failed", "error", err)
				return false
			}
			if !send(snapshot) {
				return false
			}
		}
	}
}

func (s *Server) listModels(w http.ResponseWriter, r *http.Request, token string) {
	models, err := s.Cluster.ListModels(r.Context(), token)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": models})
}

// modelAction asks the gateway for an action on a model, see
// kube.Client.ModelAction.
func (s *Server) modelAction(w http.ResponseWriter, r *http.Request, token string) {
	var req struct {
		Action string `json:"action"`
		Value  string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Action == "" {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: `the body must be {"action": "wake"|"end-replica"|"end-idle"|"build", "value": "…"}`})
		return
	}
	ns, name := r.PathValue("namespace"), r.PathValue("name")
	if err := s.Cluster.ModelAction(r.Context(), token, ns, name, req.Action, req.Value); err != nil {
		s.writeError(w, err)
		return
	}
	s.Log.Info("model action", "model", ns+"/"+name, "action", req.Action, "value", req.Value)
	w.WriteHeader(http.StatusAccepted)
}

// changeModel changes the bounds or the nodes of a model.
func (s *Server) changeModel(w http.ResponseWriter, r *http.Request, token string) {
	var change kube.ModelChange
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&change); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: "the body may only set minReplicas, maxReplicas, minStandby, maxStandby and nodeNames, with the generation: " + err.Error()})
		return
	}
	ns, name := r.PathValue("namespace"), r.PathValue("name")
	m, err := s.Cluster.ChangeModel(r.Context(), token, ns, name, change)
	if err != nil {
		s.writeError(w, err)
		return
	}
	s.Log.Info("model changed", "model", ns+"/"+name)
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) listWorkloads(w http.ResponseWriter, r *http.Request, token string) {
	workloads, err := s.Cluster.ListGPUWorkloads(r.Context(), token)
	if err != nil {
		s.writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": workloads})
}

func (s *Server) setWorkloadState(w http.ResponseWriter, r *http.Request, token string) {
	var req struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: `the body must be {"state": "Running"|"Suspended"|"Disk"|"Exported"}`})
		return
	}
	ns, name := r.PathValue("namespace"), r.PathValue("name")
	if err := s.Cluster.SetWorkloadState(r.Context(), token, ns, name, req.State); err != nil {
		s.writeError(w, err)
		return
	}
	s.Log.Info("workload state changed", "workload", ns+"/"+name, "state", req.State)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setReservation(w http.ResponseWriter, r *http.Request, token string) {
	var req struct {
		Reserved *bool `json:"reserved"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Reserved == nil {
		writeJSON(w, http.StatusBadRequest, errorBody{Error: `the body must be {"reserved": true|false}`})
		return
	}
	node, uuid := r.PathValue("node"), r.PathValue("uuid")
	updated, err := s.Cluster.SetReservation(r.Context(), token, node, uuid, *req.Reserved)
	if err != nil {
		s.writeError(w, err)
		return
	}
	s.Log.Info("reservation changed", "node", node, "gpu", uuid, "reserved", *req.Reserved)
	writeJSON(w, http.StatusOK, updated)
}

// withToken passes the identity of the request to h, or answers 401: the
// user named by a trusted proxy, the ID token of an OIDC session, renewed
// when it has expired, or the token from the cookie.
func (s *Server) withToken(h func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.Proxy != nil {
			user, groups, ok, err := s.Proxy.Identity(r)
			switch {
			case err != nil:
				s.Log.Warn("identity headers refused", "remote", r.RemoteAddr, "error", err)
				writeJSON(w, http.StatusForbidden, errorBody{Error: err.Error()})
				return
			case ok:
				h(w, r, kube.ImpersonationToken(user, groups))
				return
			}
		}
		if s.signedInTwice(r) {
			http.SetCookie(w, tokenCookie(r, "", -1))
			s.clearSession(w, r)
			writeJSON(w, http.StatusUnauthorized, errorBody{Error: "signed in with a token and through OIDC at once, sign in again"})
			return
		}
		if sess, ok := s.readSession(r); ok {
			if time.Until(sess.Expiry) < 30*time.Second {
				if sess, ok = s.renewSession(w, r, sess); !ok {
					return
				}
			}
			h(w, r, sess.IDToken)
			return
		}
		if !s.tokenLogin() {
			writeJSON(w, http.StatusUnauthorized, errorBody{Error: "not signed in"})
			return
		}
		cookie, err := r.Cookie(CookieName)
		if err != nil || cookie.Value == "" {
			writeJSON(w, http.StatusUnauthorized, errorBody{Error: "not signed in"})
			return
		}
		token, err := base64.RawURLEncoding.DecodeString(cookie.Value)
		if err != nil || len(token) == 0 || kube.IsImpersonationToken(string(token)) {
			http.SetCookie(w, tokenCookie(r, "", -1))
			writeJSON(w, http.StatusUnauthorized, errorBody{Error: "not signed in"})
			return
		}
		h(w, r, string(token))
	}
}

func (s *Server) writeError(w http.ResponseWriter, err error) {
	status := http.StatusBadGateway
	msg := err.Error()
	switch {
	case errors.Is(err, kube.ErrUnauthorized):
		status, msg = http.StatusUnauthorized, "the Kubernetes API server does not accept this token, or it has expired"
	case errors.Is(err, kube.ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, kube.ErrNotInstalled), errors.Is(err, kube.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, kube.ErrUnknownGPU), errors.Is(err, kube.ErrInvalidState), errors.Is(err, kube.ErrInvalid):
		status = http.StatusBadRequest
	case errors.Is(err, kube.ErrManaged), errors.Is(err, kube.ErrConflict):
		status = http.StatusConflict
	default:
		s.Log.Warn("request to the Kubernetes API failed", "error", err)
		msg = "the Kubernetes API server could not be reached or failed: " + msg
	}
	writeJSON(w, status, errorBody{Error: msg})
}

func tokenCookie(r *http.Request, value string, maxAge int) *http.Cookie {
	return cookie(r, CookieName, value, maxAge)
}

func cookie(r *http.Request, name, value string, maxAge int) *http.Cookie {
	// Secure whenever the browser reaches the dashboard over TLS; plain
	// HTTP stays possible for kubectl port-forward.
	return &http.Cookie{ // #nosec G124 -- HttpOnly, SameSite=Strict, Secure behind TLS
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
		SameSite: http.SameSiteStrictMode,
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// readBody reads the body of a request before it is handled, with a limit
// and a deadline, so that nobody can hold a connection by sending slowly.
func readBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength == 0 || r.Body == nil || r.Body == http.NoBody {
			next.ServeHTTP(w, r)
			return
		}
		ctl := http.NewResponseController(w)
		_ = ctl.SetReadDeadline(time.Now().Add(bodyReadTimeout))
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
		if err != nil {
			status, msg := http.StatusRequestTimeout, "the request body did not arrive in time"
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				status, msg = http.StatusRequestEntityTooLarge, "the request body is too large"
			}
			w.Header().Set("Connection", "close")
			writeJSON(w, status, errorBody{Error: msg})
			return
		}
		// The deadline would also end a request that takes longer to handle.
		_ = ctl.SetReadDeadline(time.Time{})
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r)
	})
}

// sameOrigin rejects requests that change something unless they carry
// RequestHeader and, if the browser sends an Origin, come from this host.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead:
		default:
			if r.Header.Get(RequestHeader) != "1" {
				writeJSON(w, http.StatusForbidden, errorBody{Error: "missing header " + RequestHeader})
				return
			}
			if origin := r.Header.Get("Origin"); origin != "" {
				u, err := url.Parse(origin)
				if err != nil || u.Host != r.Host {
					writeJSON(w, http.StatusForbidden, errorBody{Error: "cross-origin request rejected"})
					return
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		next.ServeHTTP(w, r)
	})
}
