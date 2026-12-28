// Package auth signs users in to the dashboard in addition to a bearer
// token: through OpenID Connect, or through an authenticating proxy in
// front of the dashboard. Either way the dashboard acts with the identity
// of the user, and Kubernetes RBAC decides what they may do.
//
// With OIDC, the dashboard is a client of the identity provider. It hands
// the user's ID token to the API server, which must trust the same issuer.
// The tokens live encrypted in HttpOnly cookies, so the dashboard keeps no
// state of its own.
//
// With a proxy, the proxy names the user and their groups in request
// headers, and the dashboard acts for them through Kubernetes
// impersonation with its own ServiceAccount. It accepts the headers only
// from trusted addresses or with a shared secret, because whoever can set
// them can act as anyone.
package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Sealer encrypts and authenticates values for cookies with AES-GCM.
type Sealer struct {
	aead cipher.AEAD
	now  func() time.Time
}

// NewSealer derives the key from secret, which should have at least 32
// bytes of entropy.
func NewSealer(secret []byte) (*Sealer, error) {
	if len(secret) < 32 {
		return nil, errors.New("the session secret needs at least 32 bytes")
	}
	key := sha256.Sum256(secret)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead, now: time.Now}, nil
}

type sealed struct {
	Value json.RawMessage `json:"v"`
	Until int64           `json:"u"`
}

// Seal encrypts v, valid for ttl.
func (s *Sealer) Seal(v any, ttl time.Duration) (string, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	plain, err := json.Marshal(sealed{Value: raw, Until: s.now().Add(ttl).Unix()})
	if err != nil {
		return "", err
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, nil)), nil
}

// ErrInvalid is returned for a value that was tampered with, sealed with
// another key, or has expired.
var ErrInvalid = errors.New("invalid or expired session")

// Open decrypts a value sealed by Seal into v.
func (s *Sealer) Open(text string, v any) error {
	data, err := base64.RawURLEncoding.DecodeString(text)
	if err != nil || len(data) < s.aead.NonceSize() {
		return ErrInvalid
	}
	plain, err := s.aead.Open(nil, data[:s.aead.NonceSize()], data[s.aead.NonceSize():], nil)
	if err != nil {
		return ErrInvalid
	}
	var box sealed
	if err := json.Unmarshal(plain, &box); err != nil || s.now().Unix() > box.Until {
		return ErrInvalid
	}
	return json.Unmarshal(box.Value, v)
}

// OIDC signs users in with an OpenID Connect provider through the
// authorization code flow with PKCE.
type OIDC struct {
	// IssuerURL, ClientID and ClientSecret of the dashboard's client at the
	// provider; RedirectURL is the dashboard's /api/oidc/callback as the
	// browser reaches it.
	IssuerURL, ClientID, ClientSecret, RedirectURL string
	// Scopes besides openid, for example profile, email, groups and
	// offline_access for refresh tokens.
	Scopes []string
	// HTTPClient reaches the provider, for example with its CA.
	HTTPClient *http.Client

	verifier *oidc.IDTokenVerifier
	config   oauth2.Config
}

// Init discovers the provider's endpoints.
func (o *OIDC) Init(ctx context.Context) error {
	if o.HTTPClient != nil {
		ctx = oidc.ClientContext(ctx, o.HTTPClient)
	}
	p, err := oidc.NewProvider(ctx, o.IssuerURL)
	if err != nil {
		return fmt.Errorf("discovering the OIDC provider %s: %w", o.IssuerURL, err)
	}
	o.verifier = p.Verifier(&oidc.Config{ClientID: o.ClientID})
	scopes := []string{oidc.ScopeOpenID}
	for _, sc := range o.Scopes {
		if sc != "" && !slices.Contains(scopes, sc) {
			scopes = append(scopes, sc)
		}
	}
	o.config = oauth2.Config{ClientID: o.ClientID, ClientSecret: o.ClientSecret, RedirectURL: o.RedirectURL, Endpoint: p.Endpoint(), Scopes: scopes}
	return nil
}

func (o *OIDC) ctx(ctx context.Context) context.Context {
	if o.HTTPClient != nil {
		return context.WithValue(ctx, oauth2.HTTPClient, o.HTTPClient)
	}
	return ctx
}

// Pending is what the dashboard keeps between sending the browser to the
// provider and its return: the state and the PKCE verifier.
type Pending struct {
	State    string `json:"s"`
	Verifier string `json:"v"`
}

// Start returns the URL of the provider's sign-in and what to keep until
// the callback.
func (o *OIDC) Start() (string, Pending) {
	p := Pending{State: oauth2.GenerateVerifier(), Verifier: oauth2.GenerateVerifier()}
	return o.config.AuthCodeURL(p.State, oauth2.S256ChallengeOption(p.Verifier)), p
}

// Session holds the tokens of a signed-in user.
type Session struct {
	// Until is when the user has to sign in again. Renewing the tokens
	// keeps it.
	Until   time.Time `json:"u"`
	IDToken string    `json:"i"`
	Refresh string    `json:"r,omitempty"`
	Expiry  time.Time `json:"e"`
	User    string    `json:"n,omitempty"`
}

// Finish exchanges the code of the callback for the user's tokens.
func (o *OIDC) Finish(ctx context.Context, p Pending, state, code string) (Session, error) {
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(p.State)) != 1 {
		return Session{}, errors.New("the sign-in state does not match; start again")
	}
	tok, err := o.config.Exchange(o.ctx(ctx), code, oauth2.VerifierOption(p.Verifier))
	if err != nil {
		return Session{}, fmt.Errorf("exchanging the code: %w", err)
	}
	return o.session(ctx, tok, "")
}

// ErrSessionEnded means that a session cannot be renewed any more: the user
// has to sign in again. Other errors of Refresh may pass.
var ErrSessionEnded = errors.New("the session has ended, sign in again")

// Refresh renews an expired ID token with the refresh token.
func (o *OIDC) Refresh(ctx context.Context, s Session) (Session, error) {
	if s.Refresh == "" || !time.Now().Before(s.Until) {
		return Session{}, ErrSessionEnded
	}
	tok, err := o.config.TokenSource(o.ctx(ctx), &oauth2.Token{RefreshToken: s.Refresh, Expiry: time.Unix(1, 0)}).Token()
	if err != nil {
		if refreshRefused(err) {
			return Session{}, fmt.Errorf("%w (%w)", ErrSessionEnded, err)
		}
		return Session{}, fmt.Errorf("renewing the session: %w", err)
	}
	renewed, err := o.session(ctx, tok, s.Refresh)
	renewed.Until = s.Until
	return renewed, err
}

// refreshRefused reports whether the provider does not accept the refresh
// token any more, unlike when it cannot be reached.
func refreshRefused(err error) bool {
	var re *oauth2.RetrieveError
	if !errors.As(err, &re) {
		return false
	}
	// Some providers do not declare their answer as JSON, which leaves
	// ErrorCode empty.
	return re.ErrorCode == "invalid_grant" || (re.ErrorCode == "" && strings.Contains(string(re.Body), `"invalid_grant"`))
}

func (o *OIDC) session(ctx context.Context, tok *oauth2.Token, oldRefresh string) (Session, error) {
	raw, ok := tok.Extra("id_token").(string)
	if !ok || raw == "" {
		return Session{}, errors.New("the provider returned no ID token")
	}
	idt, err := o.verifier.Verify(o.ctx(ctx), raw)
	if err != nil {
		return Session{}, fmt.Errorf("verifying the ID token: %w", err)
	}
	var claims struct {
		Email string `json:"email"`
		Name  string `json:"preferred_username"`
	}
	_ = idt.Claims(&claims)
	s := Session{IDToken: raw, Refresh: tok.RefreshToken, Expiry: idt.Expiry, User: cmpOr(claims.Name, claims.Email, idt.Subject)}
	if s.Refresh == "" {
		s.Refresh = oldRefresh
	}
	return s, nil
}

func cmpOr(vs ...string) string {
	for _, v := range vs {
		if v != "" {
			return v
		}
	}
	return ""
}

// Proxy reads the identity an authenticating proxy put into the headers of
// a request.
type Proxy struct {
	// UserHeader and GroupsHeader name the user and their groups, groups
	// separated by commas.
	UserHeader, GroupsHeader string
	// Trusted are the networks the proxy sends from; Secret, if set, must
	// arrive in the header X-Kybernate-Proxy-Secret. The secret is required
	// unless the proxy runs in the dashboard's own pod (loopback only):
	// a pod network is shared with every other workload of the cluster.
	Trusted []*net.IPNet
	Secret  string
}

// SecretHeader carries the shared secret of the proxy.
const SecretHeader = "X-Kybernate-Proxy-Secret"

// systemPrefix starts the users and groups of Kubernetes itself, such as
// system:masters or system:kube-controller-manager. The dashboard never
// impersonates them.
const systemPrefix = "system:"

// ErrNotTrusted means the request carries identity headers but does not
// come from the proxy.
var ErrNotTrusted = errors.New("identity headers from an untrusted source")

// ErrSystemUser means the proxy named a user of Kubernetes itself.
var ErrSystemUser = errors.New("the dashboard does not act for system users")

// isLoopback reports whether a network holds only loopback addresses.
func isLoopback(n *net.IPNet) bool {
	ones, bits := n.Mask.Size()
	return n.IP.IsLoopback() && ((bits == 32 && ones >= 8) || (bits == 128 && ones == 128))
}

// Validate checks that the proxy can be trusted at all.
func (p *Proxy) Validate() error {
	if p.UserHeader == "" {
		return errors.New("the proxy needs a user header")
	}
	loopbackOnly := len(p.Trusted) > 0 && !slices.ContainsFunc(p.Trusted, func(n *net.IPNet) bool { return !isLoopback(n) })
	if p.Secret == "" && !loopbackOnly {
		return errors.New("the proxy needs a shared secret, unless it runs in the dashboard's pod and only loopback addresses are trusted; otherwise every pod in a trusted network could act as anyone")
	}
	return nil
}

// Identity returns the user and groups the proxy named. ok is false when
// the request carries no user header.
func (p *Proxy) Identity(r *http.Request) (user string, groups []string, ok bool, err error) {
	user = strings.TrimSpace(r.Header.Get(p.UserHeader))
	if user == "" {
		return "", nil, false, nil
	}
	if strings.HasPrefix(user, systemPrefix) {
		return "", nil, true, ErrSystemUser
	}
	if len(p.Trusted) > 0 {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		ip := net.ParseIP(host)
		if ip == nil || !slices.ContainsFunc(p.Trusted, func(n *net.IPNet) bool { return n.Contains(ip) }) {
			return "", nil, true, ErrNotTrusted
		}
	}
	if p.Secret != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get(SecretHeader)), []byte(p.Secret)) != 1 {
		return "", nil, true, ErrNotTrusted
	}
	if p.GroupsHeader != "" {
		for _, g := range strings.Split(r.Header.Get(p.GroupsHeader), ",") {
			if g = strings.TrimSpace(g); g != "" && !strings.HasPrefix(g, systemPrefix) {
				groups = append(groups, g)
			}
		}
	}
	return user, groups, true, nil
}

// ParseCIDRs parses comma-separated networks; single addresses are allowed.
func ParseCIDRs(list string) ([]*net.IPNet, error) {
	var out []*net.IPNet
	for _, s := range strings.Split(list, ",") {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "/") {
			if strings.Contains(s, ":") {
				s += "/128"
			} else {
				s += "/32"
			}
		}
		_, n, err := net.ParseCIDR(s)
		if err != nil {
			return nil, fmt.Errorf("invalid network %q: %w", s, err)
		}
		out = append(out, n)
	}
	return out, nil
}
