// The stub issuer: a local stand-in for Cognito with Google, so the whole sign-in runs on a laptop. It speaks the
// same authorization code flow with PKCE at the same paths (/oauth2/authorize, /oauth2/token, /logout) and signs ID
// tokens with a key made at start. Its sign-in page asks for any address and treats it as verified: it must never
// run anywhere real, so the service refuses it outside local and test.

package identity

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// Stub is the local issuer. With Unverified its tokens say that nobody checked the address, for tests.
type Stub struct {
	Issuer     string
	Redirects  []string
	Unverified bool
	key        *rsa.PrivateKey
	signer     jose.Signer
	mu         sync.Mutex
	codes      map[string]pending
}

// pending is an authorization code waiting to be exchanged.
type pending struct {
	email, name, clientID, redirect, challenge string
	at                                         time.Time
}

// NewStub makes a stub issuer whose issuer URL is issuer (the address its routes are mounted at) and that sends
// browsers back only to the redirect URIs listed, like an app client's callback list.
func NewStub(issuer string, redirects ...string) (*Stub, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	opts := (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "stub-1")
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, opts)
	if err != nil {
		return nil, err
	}
	return &Stub{Issuer: strings.TrimRight(issuer, "/"), Redirects: redirects, key: key, signer: signer,
		codes: map[string]pending{}}, nil
}

// Keys returns the stub's public key.
func (s *Stub) Keys(context.Context, bool) (*jose.JSONWebKeySet, error) {
	return &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &s.key.PublicKey, KeyID: "stub-1", Algorithm: "RS256",
		Use: "sig"}}}, nil
}

// Handler serves the issuer's routes relative to its mount point.
func (s *Stub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", s.discovery)
	mux.HandleFunc("GET /.well-known/jwks.json", s.jwks)
	mux.HandleFunc("GET /oauth2/authorize", s.authorizePage)
	mux.HandleFunc("POST /oauth2/authorize", s.authorize)
	mux.HandleFunc("POST /oauth2/token", s.token)
	mux.HandleFunc("GET /logout", s.logout)
	return mux
}

// discovery serves the OIDC discovery document.
func (s *Stub) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer": s.Issuer, "jwks_uri": s.Issuer + "/.well-known/jwks.json",
		"authorization_endpoint": s.Issuer + "/oauth2/authorize", "token_endpoint": s.Issuer + "/oauth2/token",
		"response_types_supported": []string{"code"}, "id_token_signing_alg_values_supported": []string{"RS256"},
		"code_challenge_methods_supported": []string{"S256"},
	})
}

// jwks serves the public key.
func (s *Stub) jwks(w http.ResponseWriter, r *http.Request) {
	set, _ := s.Keys(r.Context(), false)
	writeJSON(w, http.StatusOK, set)
}

// page is the stub's sign-in form, styled like the access screens.
var page = template.Must(template.New("signin").Parse(`<!doctype html><html lang="en"><head><meta charset="utf-8">
<title>Sign in (local stub)</title><meta name="viewport" content="width=device-width,initial-scale=1">
<style>body{font:15px/1.5 system-ui,sans-serif;background:#f6f4ef;color:#1d1b16;display:grid;place-items:center;
min-height:100vh;margin:0}form{background:#fff;border:1px solid #e2ddd2;border-radius:14px;padding:28px 32px;
width:340px;box-shadow:0 8px 30px rgba(0,0,0,.06)}h1{font-size:19px;margin:0 0 4px}p{color:#6b6559;margin:0 0 18px;
font-size:13px}label{display:block;font-size:13px;margin:12px 0 4px;color:#4a463d}
input{width:100%;box-sizing:border-box;
padding:9px 11px;border:1px solid #d6d0c3;border-radius:8px;font:inherit}button{margin-top:20px;width:100%;padding:10px;
border:0;border-radius:8px;background:#1d1b16;color:#fff;font:inherit;cursor:pointer}.who{display:flex;flex-wrap:wrap;
gap:6px;margin-top:8px}.who a{font-size:12px;padding:3px 8px;border-radius:99px;background:#efeadf;color:#4a463d;
text-decoration:none;cursor:pointer}</style></head><body><form method="post">
<h1>Sign in with Google</h1><p>Local stub issuer: any address signs in as a verified Google account.</p>
{{range $k, $v := .Params}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
<label for="email">Google account address</label>
<input id="email" name="email" type="email" required autofocus placeholder="you@example.org">
<label for="name">Name (optional)</label><input id="name" name="name" placeholder="Ada Lovelace">
<div class="who">{{range .Recent}}<a data-email="{{.}}">{{.}}</a>{{end}}</div>
<button type="submit">Sign in</button></form><script>
for (const a of document.querySelectorAll(".who a")) a.addEventListener("click", () => {
document.getElementById("email").value = a.dataset.email; });</script></body></html>`))

// authorizePage shows the sign-in form, carrying the request's parameters through.
func (s *Stub) authorizePage(w http.ResponseWriter, r *http.Request) {
	params := map[string]string{}
	for _, k := range []string{"client_id", "redirect_uri", "state", "code_challenge", "code_challenge_method"} {
		params[k] = r.URL.Query().Get(k)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = page.Execute(w, map[string]any{"Params": params,
		"Recent": []string{"owner@example.org", "invitee@example.org", "reviewer@example.org"}})
}

// authorize issues a code for the address typed and sends the browser back.
func (s *Stub) authorize(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	email := strings.ToLower(strings.TrimSpace(r.PostForm.Get("email")))
	redirect, ok := s.allowed(r.PostForm.Get("redirect_uri"))
	u, err := url.Parse(redirect)
	if email == "" || !strings.Contains(email, "@") || !ok || err != nil {
		http.Error(w, "an address and a registered redirect_uri are required", http.StatusBadRequest)
		return
	}
	code := randomHex(16)
	s.mu.Lock()
	s.codes[code] = pending{email: email, name: strings.TrimSpace(r.PostForm.Get("name")),
		clientID: r.PostForm.Get("client_id"), redirect: redirect,
		challenge: r.PostForm.Get("code_challenge"), at: time.Now()}
	s.mu.Unlock()
	q := u.Query()
	q.Set("code", code)
	q.Set("state", r.PostForm.Get("state"))
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusFound)
}

// token exchanges a code (with its PKCE verifier) for an ID token.
func (s *Stub) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	p, ok := s.take(r.PostForm.Get("code"))
	if !ok || !pkceOK(p.challenge, r.PostForm.Get("code_verifier")) || p.redirect != r.PostForm.Get("redirect_uri") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_grant"})
		return
	}
	idToken, err := s.Sign(p.email, p.name, p.clientID, time.Hour)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "server_error"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id_token": idToken, "access_token": idToken,
		"token_type": "Bearer", "expires_in": 3600})
}

// take removes and returns a code issued in the last two minutes.
func (s *Stub) take(code string) (pending, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.codes[code]
	delete(s.codes, code)
	return p, ok && time.Since(p.at) < 2*time.Minute
}

// Sign makes an ID token for an address, as Cognito would for a Google account.
func (s *Stub) Sign(email, name, clientID string, ttl time.Duration) (string, error) {
	sum := sha256.Sum256([]byte(email))
	if name == "" {
		name = strings.SplitN(email, "@", 2)[0]
	}
	now := time.Now()
	c := map[string]any{
		"iss": s.Issuer, "sub": "stub-" + hex.EncodeToString(sum[:8]), "aud": clientID, "token_use": "id",
		"email": email, "email_verified": !s.Unverified, "name": name, "iat": now.Unix(), "exp": now.Add(ttl).Unix(),
		"identities": []map[string]string{{"providerName": "Google"}},
	}
	return jwt.Signed(s.signer).Claims(c).Serialize()
}

// logout sends the browser to logout_uri.
func (s *Stub) logout(w http.ResponseWriter, r *http.Request) {
	target, ok := s.allowed(r.URL.Query().Get("logout_uri"))
	if !ok {
		target = "/"
	}
	http.Redirect(w, r, target, http.StatusFound)
}

// allowed returns the registered redirect URI equal to uri.
func (s *Stub) allowed(uri string) (string, bool) {
	for _, r := range s.Redirects {
		if r == uri {
			return r, true
		}
	}
	return "", false
}

// pkceOK checks an S256 code verifier against its challenge.
func pkceOK(challenge, verifier string) bool {
	if challenge == "" || verifier == "" {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:]) == challenge
}

// randomHex returns n random bytes as hex.
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// writeJSON writes one JSON response.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
