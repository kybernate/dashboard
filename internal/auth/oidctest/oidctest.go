// Package oidctest is a minimal OpenID Connect provider for tests: it
// serves discovery, its keys, an authorization endpoint that signs in a
// fixed user at once, and a token endpoint for codes and refresh tokens.
package oidctest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	jose "github.com/go-jose/go-jose/v4"
)

// Provider is the test provider.
type Provider struct {
	*httptest.Server
	ClientID, ClientSecret string
	// User is the preferred_username of the signed-in user, Groups their
	// groups. TTL is the lifetime of an ID token.
	User   string
	Groups []string
	TTL    time.Duration
	// Rotate accepts the refresh token only once. Down fails renewals as if
	// the provider had an outage.
	Rotate bool
	Down   atomic.Bool

	key    *rsa.PrivateKey
	mu     sync.Mutex
	codes  map[string]string // code -> PKCE challenge
	Issued int
	// refreshed counts the uses of the refresh token.
	refreshed int
}

func oauthError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

// New starts a provider.
func New() *Provider {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	p := &Provider{ClientID: "dashboard", ClientSecret: "secret", User: "alice", Groups: []string{"kybernate-editors"},
		TTL: time.Hour, key: key, codes: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/auth", "token_endpoint": p.URL + "/token",
			"jwks_uri": p.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("GET /auth", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		code := randomString()
		p.mu.Lock()
		p.codes[code] = q.Get("code_challenge")
		p.mu.Unlock()
		back, _ := url.Parse(q.Get("redirect_uri"))
		bq := back.Query()
		bq.Set("code", code)
		bq.Set("state", q.Get("state"))
		back.RawQuery = bq.Encode()
		http.Redirect(w, r, back.String(), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		id, secret, ok := r.BasicAuth()
		if !ok {
			id, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		if id != p.ClientID || secret != p.ClientSecret {
			oauthError(w, http.StatusUnauthorized, "invalid_client")
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			p.mu.Lock()
			challenge, ok := p.codes[r.Form.Get("code")]
			delete(p.codes, r.Form.Get("code"))
			p.mu.Unlock()
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
				oauthError(w, http.StatusBadRequest, "invalid_grant")
				return
			}
		case "refresh_token":
			if p.Down.Load() {
				http.Error(w, "maintenance", http.StatusServiceUnavailable)
				return
			}
			p.mu.Lock()
			ok := r.Form.Get("refresh_token") == "refresh-"+p.User && (!p.Rotate || p.refreshed == 0)
			p.refreshed++
			p.mu.Unlock()
			if !ok {
				oauthError(w, http.StatusBadRequest, "invalid_grant")
				return
			}
		default:
			oauthError(w, http.StatusBadRequest, "unsupported_grant_type")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "access", "token_type": "Bearer", "expires_in": int(p.TTL.Seconds()),
			"refresh_token": "refresh-" + p.User, "id_token": p.IDToken(),
		})
	})
	p.Server = httptest.NewServer(mux)
	return p
}

// IDToken signs an ID token for the user.
func (p *Provider) IDToken() string {
	p.mu.Lock()
	p.Issued++
	p.mu.Unlock()
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key}, (&jose.SignerOptions{}).WithHeader("kid", "k1"))
	if err != nil {
		panic(err)
	}
	now := time.Now()
	claims, _ := json.Marshal(map[string]any{
		"iss": p.URL, "sub": "user-" + p.User, "aud": p.ClientID, "iat": now.Unix(), "exp": now.Add(p.TTL).Unix(),
		"preferred_username": p.User, "groups": p.Groups,
	})
	obj, err := signer.Sign(claims)
	if err != nil {
		panic(err)
	}
	s, err := obj.CompactSerialize()
	if err != nil {
		panic(err)
	}
	return s
}

func randomString() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
