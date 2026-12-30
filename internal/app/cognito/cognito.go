// Package cognito signs people in with Google by way of Amazon Cognito, as an identity provider of core
// (core's ports/identity). It only says who somebody is. What they may do is core's. The flow is the authorization code
// flow with PKCE and has no secret. For a laptop there is a stub issuer that lets anybody in (stub.go).
package cognito

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gstamatakis95/argus-knowledge-base/ports/identity"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"

	_ "github.com/gstamatakis95/argus-platform/internal/app/metrics" // argus.auth.requests
)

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

// New is the provider of a Cognito user pool. All else it needs is in the issuer's discovery document.
func New(issuer, clientID string) *Provider {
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
