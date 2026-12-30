// Package gate decides which requests reach core at all, and which of them act for whoever runs Argus. Who a person or
// an agent is and what they may do is core's (docs/pages/access.html).
//
// A request needs the edge Worker's shared secret, the API token or a sign-in of its own, which core checks. Health
// checks need nothing. The holder of the API token runs Argus. While nothing signs people in, so does everybody
// who comes through the edge. Else core asks them to sign in.
package gate

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	vp "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
	"github.com/cedar-policy/cedar-go"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
	"github.com/gstamatakis95/argus-knowledge-base/ports/access"
	"github.com/gstamatakis95/argus-knowledge-base/ports/identity"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/internal/config"
	_ "github.com/gstamatakis95/argus-platform/internal/datadog"
)

// The headers the edge and its callers speak.
const (
	edgeHeader      = "X-Argus-Edge-Auth"
	tenantHeader    = "Argus-Tenant"
	webTenantHeader = "X-Argus-Tenant"
	// callerHeader is machine when the edge checked its own API token on the request.
	callerHeader = "X-Argus-Edge-Caller"
	machine      = "machine"
	// homeTenant is the workspace of whoever names none.
	homeTenant = "default"
)

// Gate guards one server.
type Gate struct {
	cfg config.Config
	run string
}

// New makes the gate of a process.
func New(cfg config.Config) *Gate {
	g := &Gate{cfg: cfg, run: cfg.APIToken}
	if g.run == "" {
		g.run = rand.Text()
	}
	return g
}

// Token is the token core knows whoever runs Argus by: the API token, or one that never leaves the process.
func (g *Gate) Token() string { return g.run }

// open tells whether a path is a health check, which needs no credentials.
func open(path string) bool {
	return path == "/health" || path == "/healthz" || path == "/readyz"
}

// same compares secrets in constant time. An unset secret matches nothing.
func same(got, want string) bool {
	a, b := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
	return want != "" && subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

// edgeKey is the context key of whether the edge itself makes a request.
type edgeKey struct{}

// FromEdge tells whether the edge itself makes a request: it carried the edge's secret and is made for nobody.
func FromEdge(ctx context.Context) bool {
	is, _ := ctx.Value(edgeKey{}).(bool)
	return is
}

// Wrap puts the gate in front of a handler.
func (g *Gate) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if open(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		signed, edge := server.SignedIn(r.Header), same(r.Header.Get(edgeHeader), g.cfg.EdgeSecret)
		token := same(r.Header.Get("Authorization"), prefixed(g.cfg.APIToken)) ||
			edge && r.Header.Get(callerHeader) == machine
		switch {
		case token:
			count("machine", "ok")
			g.asRunner(r)
		case signed:
		case !edge && !g.cfg.Open:
			count("none", "refused")
			Answer(w, http.StatusUnauthorized, map[string]string{"detail": "missing or wrong credentials"})
			return
		case g.cfg.Cognito.Issuer == "" && fromElsewhere(r):
			count("none", "refused")
			Answer(w, http.StatusForbidden, map[string]string{"detail": "this request came from another site"})
			return
		case g.cfg.Cognito.Issuer == "":
			count("machine", "ok")
			g.asRunner(r)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), edgeKey{}, edge && !signed && !token)))
	})
}

// fromElsewhere tells whether another site made a browser send a change. The gate asks before it lends its own token,
// because core trusts a request that brings a token.
func fromElsewhere(r *http.Request) bool {
	var own http.CrossOriginProtection
	return own.Check(r) != nil
}

// asRunner makes a request one of whoever runs Argus.
func (g *Gate) asRunner(r *http.Request) {
	r.Header.Set("Authorization", prefixed(g.run))
	if r.Header.Get(tenantHeader)+r.Header.Get(webTenantHeader) == "" {
		r.Header.Set(tenantHeader, homeTenant)
	}
}

// prefixed is a token as the header Authorization has it, "" for none.
func prefixed(token string) string {
	if token == "" {
		return ""
	}
	return "Bearer " + token
}

// count reports how a request was let in. Those with a sign-in are counted where it is checked.
func count(method, outcome string) {
	telemetry.Count("argus.auth.requests", 1, map[string]string{"method": method, "outcome": outcome})
}

// Answer writes a status and a JSON body.
func Answer(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

// Cognito signs people in with Google by way of Amazon Cognito, as an identity provider of core
// (core's ports/identity). It only says who somebody is. What they may do is core's. The flow is the authorization code
// flow with PKCE and has no secret. For a laptop there is a stub issuer that lets anybody in.

// maxAnswer bounds what the token endpoint may answer.
const maxAnswer = 1 << 20

// Provider is one app client of one issuer. It also takes an ID token as a bearer token, for programs.
type Provider struct {
	// ID and Label are what core and the button to sign in call it.
	ID, Label string
	// Ends says where the issuer has the two ends of the flow.
	Ends     func(ctx context.Context) (Ends, error)
	Verifier Verifier
	Client   *http.Client
}

// Ends are the addresses a browser is sent to and a code is traded at.
type Ends struct {
	Authorize string `json:"authorization_endpoint"`
	Token     string `json:"token_endpoint"`
}

// Core takes people from their browser and programs with a token.
var _ identity.Browser = (*Provider)(nil)

// NewCognito is the provider of a Cognito user pool. All else it needs is in the issuer's discovery document.
func NewCognito(issuer, clientID string) *Provider {
	remote := &Remote{Issuer: issuer}
	return &Provider{ID: "cognito", Label: "Google", Ends: remote.Ends,
		Verifier: Verifier{Issuer: issuer, ClientID: clientID, Source: remote},
		Client:   telemetry.Client("cognito", &http.Client{Timeout: 10 * time.Second})}
}

// Name is the name logins are kept under.
func (p *Provider) Name() string { return p.ID }

// Title is what the button says.
func (p *Provider) Title() string { return p.Label }

// Identify takes an ID token as the bearer token of a request.
func (p *Provider) Identify(ctx context.Context, h http.Header) (identity.Login, error) {
	scheme, token, _ := strings.Cut(h.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "bearer") || strings.Count(token, ".") != 2 {
		return identity.Login{}, identity.ErrNotMine
	}
	l, err := p.Verifier.Verify(ctx, strings.TrimSpace(token))
	outcome := "ok"
	if err != nil {
		outcome = "refused"
	}
	telemetry.Count("argus.auth.requests", 1, map[string]string{"method": "person", "outcome": outcome})
	return l, err
}

// Start gives the address of Google's sign-in page, by way of the issuer. What is kept is the verifier of PKCE.
func (p *Provider) Start(ctx context.Context, callback string) (string, []byte, error) {
	ends, err := p.Ends(ctx)
	if err != nil {
		return "", nil, err
	}
	u, err := url.Parse(ends.Authorize)
	if err != nil {
		return "", nil, err
	}
	verifier := rand.Text() + rand.Text()
	sum := sha256.Sum256([]byte(verifier))
	u.RawQuery = url.Values{"response_type": {"code"}, "client_id": {p.Verifier.ClientID}, "redirect_uri": {callback},
		"scope": {"openid email profile"}, "identity_provider": {"Google"}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}}.Encode()
	return u.String(), []byte(verifier), nil
}

// Finish exchanges the code somebody came back with for who they are.
func (p *Provider) Finish(ctx context.Context, callback string, answer url.Values, keep []byte) (identity.Login,
	error) {
	code := answer.Get("code")
	if code == "" {
		return identity.Login{}, fmt.Errorf("%w: %s", identity.ErrRefused, answer.Get("error"))
	}
	ends, err := p.Ends(ctx)
	if err != nil {
		return identity.Login{}, err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {p.Verifier.ClientID}, "code": {code},
		"redirect_uri": {callback}, "code_verifier": {string(keep)}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ends.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return identity.Login{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := p.Client.Do(req)
	if err != nil {
		return identity.Login{}, err
	}
	defer func() { _ = res.Body.Close() }()
	var got struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	err = json.NewDecoder(io.LimitReader(res.Body, maxAnswer)).Decode(&got)
	switch {
	case got.Error == "invalid_grant":
		return identity.Login{}, fmt.Errorf("%w: the code does not work", identity.ErrRefused)
	case err != nil:
		return identity.Login{}, err
	case got.IDToken == "":
		return identity.Login{}, errors.New("the token endpoint answered " + res.Status + " " + got.Error)
	}
	return p.Verifier.Verify(ctx, got.IDToken)
}

// The stub issuer: a local stand-in for Cognito with Google, so the whole sign-in runs on a laptop. It speaks the
// same authorization code flow with PKCE and signs ID tokens with a key made at start. Its sign-in page asks for any
// address and treats it as verified: it must never run anywhere real, so the platform refuses it outside local and
// test.

// StubPath is where a browser finds the stub's sign-in page.
const StubPath = "/stub-idp"

// stubIssuer is the issuer in the stub's tokens. Nobody ever asks for that address.
const stubIssuer = "http://stub-idp.invalid"

// StubClient is the app client of the stub.
const StubClient = "argus-local"

// Stub is the local issuer.
type Stub struct {
	key    *rsa.PrivateKey
	signer jose.Signer
	mu     sync.Mutex
	codes  map[string]pending
}

// pending is an authorization code waiting to be exchanged.
type pending struct {
	email, name, clientID, redirect, challenge string
	at                                         time.Time
}

// NewStub makes a stub issuer.
func NewStub() (*Stub, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	opts := (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "stub-1")
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, opts)
	if err != nil {
		return nil, err
	}
	return &Stub{key: key, signer: signer, codes: map[string]pending{}}, nil
}

// stubProvider is the provider of a stub. Its page is where the browser found Argus, and it trades codes in the
// process.
type stubProvider struct{ Provider }

// Provider signs people in with the stub.
func (s *Stub) Provider() identity.Browser {
	return &stubProvider{Provider{ID: "stub", Label: "Google (a local stand-in)",
		Ends: at(""), Client: telemetry.Client("cognito", &http.Client{Transport: s}),
		Verifier: Verifier{Issuer: stubIssuer, ClientID: StubClient, Source: s}}}
}

// at are the ends of the flow of a stub in the Argus at some address. Codes are traded without a network.
func at(base string) func(context.Context) (Ends, error) {
	return func(context.Context) (Ends, error) {
		return Ends{Authorize: base + StubPath + "/oauth2/authorize", Token: stubIssuer + "/oauth2/token"}, nil
	}
}

// Start gives the address of the stub's page, at the address Argus itself has.
func (p *stubProvider) Start(ctx context.Context, callback string) (string, []byte, error) {
	back, err := url.Parse(callback)
	if err != nil {
		return "", nil, err
	}
	here := p.Provider
	here.Ends = at(back.Scheme + "://" + back.Host)
	return here.Start(ctx, callback)
}

// RoundTrip answers the provider's own requests without a network.
func (s *Stub) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	s.token(w, r)
	return w.Result(), nil
}

// Keys returns the stub's public key.
func (s *Stub) Keys(context.Context, bool) (*jose.JSONWebKeySet, error) {
	return &jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &s.key.PublicKey, KeyID: "stub-1", Algorithm: "RS256",
		Use: "sig"}}}, nil
}

// Handler serves the sign-in page relative to StubPath.
func (s *Stub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth2/authorize", s.authorizePage)
	mux.HandleFunc("POST /oauth2/authorize", s.authorize)
	return mux
}

// page is the stub's sign-in form, with everything in it.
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
	redirect := r.PostForm.Get("redirect_uri")
	u, err := url.Parse(redirect)
	if !strings.Contains(email, "@") || err != nil || !strings.HasPrefix(u.Path, "/sign-in/") {
		http.Error(w, "an address and the redirect_uri of Argus are required", http.StatusBadRequest)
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
	http.Redirect(w, r, u.String(), http.StatusFound) //nolint:gosec // it goes back to whoever asked, on a laptop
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
	email = strings.ToLower(email)
	sum := sha256.Sum256([]byte(email))
	if name == "" {
		name = strings.SplitN(email, "@", 2)[0]
	}
	now := time.Now()
	c := map[string]any{
		"iss": stubIssuer, "sub": "stub-" + hex.EncodeToString(sum[:8]), "aud": clientID, "token_use": "id",
		"email": email, "email_verified": true, "name": name, "iat": now.Unix(), "exp": now.Add(ttl).Unix(),
	}
	return jwt.Signed(s.signer).Claims(c).Serialize()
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

// Checking an ID token against the issuer's published keys, its audience (the app client) and its expiry. The address
// counts only when the issuer says that it is verified.

// errToken refuses a missing, malformed, expired or foreign token.
var errToken = fmt.Errorf("%w: sign in again", identity.ErrRefused)

// KeySource gives the issuer's current public keys.
type KeySource interface {
	Keys(ctx context.Context, refresh bool) (*jose.JSONWebKeySet, error)
}

// Verifier checks ID tokens of one issuer for one client.
type Verifier struct {
	Issuer   string
	ClientID string
	Source   KeySource
	Now      func() time.Time
}

// claims are the parts of an ID token Argus reads.
type claims struct {
	jwt.Claims
	TokenUse      string   `json:"token_use"`
	Email         string   `json:"email"`
	EmailVerified flexBool `json:"email_verified"`
	Name          string   `json:"name"`
	Picture       string   `json:"picture"`
}

// flexBool reads true and "true" alike: Cognito sends federated attributes as strings.
type flexBool bool

// UnmarshalJSON accepts a JSON boolean or a string.
func (b *flexBool) UnmarshalJSON(data []byte) error {
	s := strings.Trim(strings.ToLower(string(data)), `"`)
	*b = flexBool(s == "true")
	return nil
}

// Verify checks a bearer token and returns whom it names.
func (v *Verifier) Verify(ctx context.Context, raw string) (identity.Login, error) {
	tok, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256, jose.ES256})
	if err != nil || len(tok.Headers) == 0 {
		return identity.Login{}, errToken
	}
	var c claims
	if err := v.claimsOf(ctx, tok, &c); err != nil {
		return identity.Login{}, err
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	err = c.ValidateWithLeeway(jwt.Expected{Issuer: v.Issuer, AnyAudience: jwt.Audience{v.ClientID}, Time: now()},
		time.Minute)
	if err != nil || (c.TokenUse != "" && c.TokenUse != "id") || c.Subject == "" {
		return identity.Login{}, errToken
	}
	return identity.Login{Subject: c.Subject, Email: strings.ToLower(c.Email), EmailVerified: bool(c.EmailVerified),
		Name: c.Name, Picture: c.Picture}, nil
}

// claimsOf finds the token's key, refreshing the key set once when the key id is unknown, and reads the claims.
func (v *Verifier) claimsOf(ctx context.Context, tok *jwt.JSONWebToken, c *claims) error {
	kid := tok.Headers[0].KeyID
	for _, refresh := range []bool{false, true} {
		set, err := v.Source.Keys(ctx, refresh)
		if err != nil {
			return fmt.Errorf("issuer keys: %w", err)
		}
		keys := set.Key(kid)
		if len(keys) == 0 {
			continue
		}
		if err := tok.Claims(keys[0].Public(), c); err != nil {
			return errToken
		}
		return nil
	}
	return errToken
}

// discovery is what an issuer publishes about itself.
type discovery struct {
	Ends
	KeysURL string `json:"jwks_uri"`
}

// Remote is an issuer on the network. It keeps what the issuer publishes for ten minutes.
type Remote struct {
	Issuer string
	Client *http.Client
	mu     sync.Mutex
	disc   discovery
	set    *jose.JSONWebKeySet
	at     time.Time
}

// Keys returns the kept key set, fetching it when it is missing, old, or refresh is asked and it is a minute old.
func (r *Remote) Keys(ctx context.Context, refresh bool) (*jose.JSONWebKeySet, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	err := r.fetch(ctx, refresh)
	return r.set, err
}

// Ends are the ends of the flow at the issuer.
func (r *Remote) Ends(ctx context.Context) (Ends, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	err := r.fetch(ctx, false)
	return r.disc.Ends, err
}

// fetch reads the discovery document and the keys when they are not fresh enough.
func (r *Remote) fetch(ctx context.Context, refresh bool) error {
	age := time.Since(r.at)
	if r.set != nil && age < 10*time.Minute && (!refresh || age < time.Minute) {
		return nil
	}
	var disc discovery
	if err := r.getJSON(ctx, strings.TrimRight(r.Issuer, "/")+"/.well-known/openid-configuration", &disc); err != nil {
		return err
	}
	var set jose.JSONWebKeySet
	if err := r.getJSON(ctx, disc.KeysURL, &set); err != nil {
		return err
	}
	r.disc, r.set, r.at = disc, &set, time.Now()
	return nil
}

// getJSON fetches one JSON document.
func (r *Remote) getJSON(ctx context.Context, url string, out any) error {
	client := r.Client
	if client == nil {
		client = telemetry.Client("cognito", &http.Client{Timeout: 10 * time.Second})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Cedar decides about rights with Cedar instead of core's own engine (core's ports/access): each grant that
// core keeps is one static policy. Cedar runs in the process, and in the cloud Amazon Verified Permissions holds a copy
// of every policy and answers too. Entity ids: Argus::Workspace::"<tenant>", Argus::Namespace::"<tenant>/<ns>" (in its
// workspace), Argus::Team::"<tenant>/<team>", Argus::User::"<subject>" (in its teams).

// namespace is the Cedar namespace of every Argus entity type and action.
const namespace = "Argus"

// Entity type names.
const (
	typeUser      = namespace + "::User"
	typeTeam      = namespace + "::Team"
	typeWorkspace = namespace + "::Workspace"
	typeNamespace = namespace + "::Namespace"
	typeAction    = namespace + "::Action"
)

// userUID is the entity of a person.
func userUID(subject string) cedar.EntityUID {
	return cedar.NewEntityUID(typeUser, cedar.String(subject))
}

// teamUID is the entity of a team.
func teamUID(tenant, team string) cedar.EntityUID {
	return cedar.NewEntityUID(typeTeam, cedar.String(tenant+"/"+team))
}

// workspaceUID is the entity of a workspace.
func workspaceUID(tenant string) cedar.EntityUID {
	return cedar.NewEntityUID(typeWorkspace, cedar.String(tenant))
}

// namespaceUID is the entity of a namespace.
func namespaceUID(tenant, ns string) cedar.EntityUID {
	return cedar.NewEntityUID(typeNamespace, cedar.String(tenant+"/"+ns))
}

// actionUID is the entity of an action.
func actionUID(id string) cedar.EntityUID {
	return cedar.NewEntityUID(typeAction, cedar.String(id))
}

// resourceUID is the workspace when ns is empty, else the namespace.
func resourceUID(tenant, ns string) cedar.EntityUID {
	if ns == "" {
		return workspaceUID(tenant)
	}
	return namespaceUID(tenant, ns)
}

// ref writes an entity reference in Cedar syntax.
func ref(uid cedar.EntityUID) string {
	return string(uid.Type) + "::" + strconv.Quote(string(uid.ID))
}

// compile writes the static policy of a grant, or "" when it gives nothing.
func compile(tenant string, g access.Grant) string {
	if len(g.Actions) == 0 {
		return ""
	}
	principal := userUID(g.SubjectID)
	if g.SubjectKind == access.SubjectTeam {
		principal = teamUID(tenant, g.SubjectID)
	}
	refs := make([]string, len(g.Actions))
	for i, a := range slices.Sorted(slices.Values(g.Actions)) {
		refs[i] = ref(actionUID(a))
	}
	return fmt.Sprintf("permit (\n  principal in %s,\n  action in [%s],\n  resource in %s\n);\n",
		ref(principal), strings.Join(refs, ", "), ref(resourceUID(tenant, g.Namespace)))
}

// Local decides in the process.
type Local struct{}

// Decide evaluates the policies of the workspace's grants. The policies that permit it are the grants to name.
func (Local) Decide(_ context.Context, q access.Question) (access.Decision, error) {
	ps := cedar.NewPolicySet()
	for _, g := range q.Grants {
		text := compile(q.Tenant, g)
		if text == "" {
			continue
		}
		var p cedar.Policy
		if err := p.UnmarshalCedar([]byte(text)); err != nil {
			return access.Decision{}, fmt.Errorf("the policy of grant %s: %w", g.ID, err)
		}
		ps.Add(cedar.PolicyID(g.ID), &p)
	}
	ok, diag := cedar.Authorize(ps, entities(q), cedar.Request{Principal: userUID(q.Subject),
		Action: actionUID(q.Action), Resource: resourceUID(q.Tenant, q.Namespace), Context: cedar.NewRecord(nil)})
	d := access.Decision{Allowed: ok == cedar.Allow, Engine: "cedar-go"}
	for _, r := range diag.Reasons {
		d.Grants = append(d.Grants, string(r.PolicyID))
	}
	slices.Sort(d.Grants)
	return d, nil
}

// entities are what a question is about: the person in their teams, and the namespace in its workspace.
func entities(q access.Question) cedar.EntityMap {
	em := cedar.EntityMap{}
	parents := make([]cedar.EntityUID, 0, len(q.Teams))
	for _, t := range q.Teams {
		uid := teamUID(q.Tenant, t)
		parents = append(parents, uid)
		em[uid] = cedar.Entity{UID: uid}
	}
	user, ws := userUID(q.Subject), workspaceUID(q.Tenant)
	em[user] = cedar.Entity{UID: user, Parents: cedar.NewEntityUIDSet(parents...),
		Attributes: cedar.NewRecord(cedar.RecordMap{"email": cedar.String(q.Email)})}
	em[ws] = cedar.Entity{UID: ws}
	if q.Namespace != "" {
		uid := namespaceUID(q.Tenant, q.Namespace)
		em[uid] = cedar.Entity{UID: uid, Parents: cedar.NewEntityUIDSet(ws)}
	}
	return em
}

// Schema is the Cedar schema of the Argus namespace in the JSON form Verified Permissions takes.
func Schema() ([]byte, error) {
	resources := []string{"Workspace", "Namespace"}
	actions := map[string]any{}
	for _, a := range access.Catalogue() {
		res := resources
		if a.WorkspaceOnly {
			res = []string{"Workspace"}
		}
		actions[a.ID] = map[string]any{"appliesTo": map[string]any{
			"principalTypes": []string{"User"}, "resourceTypes": res,
			"context": map[string]any{"type": "Record", "attributes": map[string]any{}},
		}}
	}
	email := map[string]any{"type": "String", "required": false}
	doc := map[string]any{namespace: map[string]any{
		"entityTypes": map[string]any{
			"User": map[string]any{"memberOfTypes": []string{"Team"}, "shape": map[string]any{
				"type": "Record", "attributes": map[string]any{"email": email}}},
			"Team":      map[string]any{},
			"Workspace": map[string]any{},
			"Namespace": map[string]any{"memberOfTypes": []string{"Workspace"}},
		},
		"actions": actions,
	}}
	return json.MarshalIndent(doc, "", "  ")
}

// Verified Permissions: asking it, and the copy of every grant's policy there, which core keeps up to date.

// AVPClient is the part of the Verified Permissions API Argus uses.
type AVPClient interface {
	IsAuthorized(ctx context.Context, in *vp.IsAuthorizedInput, opts ...func(*vp.Options)) (*vp.IsAuthorizedOutput,
		error)
	CreatePolicy(ctx context.Context, in *vp.CreatePolicyInput, opts ...func(*vp.Options)) (*vp.CreatePolicyOutput,
		error)
	UpdatePolicy(ctx context.Context, in *vp.UpdatePolicyInput, opts ...func(*vp.Options)) (*vp.UpdatePolicyOutput,
		error)
	DeletePolicy(ctx context.Context, in *vp.DeletePolicyInput, opts ...func(*vp.Options)) (*vp.DeletePolicyOutput,
		error)
}

// AVP decides with Verified Permissions (access.Engine) and keeps its copy of the grants (access.Follower).
type AVP struct {
	Client  AVPClient
	StoreID string
}

// eid writes an entity identifier.
func eid(typ, id string) *types.EntityIdentifier {
	return &types.EntityIdentifier{EntityType: aws.String(typ), EntityId: aws.String(id)}
}

// Decide calls IsAuthorized with the person in their teams and the namespace in its workspace.
func (a AVP) Decide(ctx context.Context, r access.Question) (access.Decision, error) {
	items := make([]types.EntityItem, 0, len(r.Teams)+3)
	parents := make([]types.EntityIdentifier, 0, len(r.Teams))
	for _, t := range r.Teams {
		parents = append(parents, *eid(typeTeam, r.Tenant+"/"+t))
		items = append(items, types.EntityItem{Identifier: eid(typeTeam, r.Tenant+"/"+t)})
	}
	items = append(items, types.EntityItem{Identifier: eid(typeUser, r.Subject), Parents: parents,
		Attributes: map[string]types.AttributeValue{"email": &types.AttributeValueMemberString{Value: r.Email}}},
		types.EntityItem{Identifier: eid(typeWorkspace, r.Tenant)})
	if r.Namespace != "" {
		items = append(items, types.EntityItem{Identifier: eid(typeNamespace, r.Tenant+"/"+r.Namespace),
			Parents: []types.EntityIdentifier{*eid(typeWorkspace, r.Tenant)}})
	}
	res := resourceUID(r.Tenant, r.Namespace)
	out, err := a.Client.IsAuthorized(ctx, &vp.IsAuthorizedInput{
		PolicyStoreId: aws.String(a.StoreID),
		Principal:     eid(typeUser, r.Subject),
		Action: &types.ActionIdentifier{ActionType: aws.String(typeAction),
			ActionId: aws.String(r.Action)},
		Resource: eid(string(res.Type), string(res.ID)),
		Entities: &types.EntitiesDefinitionMemberEntityList{Value: items},
	})
	if err != nil {
		return access.Decision{}, err
	}
	return access.Decision{Allowed: out.Decision == types.DecisionAllow, Engine: "verified-permissions"}, nil
}

// nothing is the id of a grant that gives nothing and so has no policy.
const nothing = "-"

// Put creates or replaces a grant's policy and returns its policy id.
func (a AVP) Put(ctx context.Context, tenant string, g access.Grant, existing string) (string, error) {
	cedar := compile(tenant, g)
	if cedar == "" {
		return nothing, a.Delete(ctx, existing)
	}
	if existing != "" && existing != nothing {
		_, err := a.Client.UpdatePolicy(ctx, &vp.UpdatePolicyInput{PolicyStoreId: aws.String(a.StoreID),
			PolicyId: aws.String(existing),
			Definition: &types.UpdatePolicyDefinitionMemberStatic{Value: types.UpdateStaticPolicyDefinition{
				Statement: aws.String(cedar)}}})
		if err == nil || !notFound(err) {
			return existing, err
		}
	}
	out, err := a.Client.CreatePolicy(ctx, &vp.CreatePolicyInput{PolicyStoreId: aws.String(a.StoreID),
		ClientToken: aws.String(clientToken(tenant, g.ID, cedar)),
		Definition: &types.PolicyDefinitionMemberStatic{Value: types.StaticPolicyDefinition{
			Statement: aws.String(cedar), Description: aws.String(fmt.Sprintf("grant %s/%s", tenant, g.ID))}}})
	if err != nil {
		return "", err
	}
	return aws.ToString(out.PolicyId), nil
}

// Delete removes a policy. One already gone counts as removed.
func (a AVP) Delete(ctx context.Context, policyID string) error {
	if policyID == "" || policyID == nothing {
		return nil
	}
	_, err := a.Client.DeletePolicy(ctx, &vp.DeletePolicyInput{PolicyStoreId: aws.String(a.StoreID),
		PolicyId: aws.String(policyID)})
	if err != nil && notFound(err) {
		return nil
	}
	return err
}

// notFound reports a missing policy.
func notFound(err error) bool {
	var nf *types.ResourceNotFoundException
	return errors.As(err, &nf)
}

// clientToken makes CreatePolicy idempotent for one grant's text (the API allows 64 characters).
func clientToken(tenant, grantID, cedar string) string {
	t := fmt.Sprintf("%s-%s-%x", tenant, grantID, len(cedar))
	t = strings.NewReplacer("/", "-", "_", "-").Replace(t)
	if len(t) > 64 {
		t = t[len(t)-64:]
	}
	return t
}

// Verified Permissions next to Cedar in the process. Core's grants are the truth. The hybrid asks Verified Permissions
// only for workspaces whose copy is current, so a change (a revoke above all) takes effect at once, and it compares
// both answers to catch drift.

// Hybrid asks Remote when the workspace's policies are there, and Local otherwise.
type Hybrid struct{ Remote access.Engine }

// Decide answers from Verified Permissions when its copy is current, else from Cedar in the process. When they disagree
// the answer is no.
func (h Hybrid) Decide(ctx context.Context, q access.Question) (access.Decision, error) {
	local, err := Local{}.Decide(ctx, q)
	if err != nil || !q.Synced {
		return local, err
	}
	remote, err := h.Remote.Decide(ctx, q)
	if err != nil {
		telemetry.Count("argus.access.engine_errors", 1, nil)
		slog.Warn("verified permissions unavailable, answered with cedar-go", "err", err, "tenant", q.Tenant)
		return local, nil
	}
	if remote.Allowed != local.Allowed {
		slog.Error("decision drift between verified permissions and cedar-go", "tenant", q.Tenant,
			"action", q.Action, "namespace", q.Namespace, "remote", remote.Allowed, "local", local.Allowed)
		return access.Decision{Engine: "drift"}, nil
	}
	local.Engine = remote.Engine
	return local, nil
}
