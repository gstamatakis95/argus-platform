// Checking an ID token against the issuer's published keys, its audience (the app client) and its expiry. The address
// counts only when the issuer says that it is verified.

package cognito

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/gstamatakis95/argus-knowledge-base/ports/identity"
	"github.com/gstamatakis95/argus-knowledge-base/ports/telemetry"
)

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
