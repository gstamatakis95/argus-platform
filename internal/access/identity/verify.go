// Package identity turns a sign-in token into a person. In the cloud the token is a Cognito ID token for a Google
// account. Locally it comes from the stub issuer in this package. Either way it is an OIDC ID token checked against
// the issuer's published keys, its audience (the app client) and its expiry, and the address counts only when the
// issuer says it is verified.
package identity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// Person is who signed in.
type Person struct {
	Subject       string
	Email         string
	EmailVerified bool
	Name          string
	Picture       string
}

// ErrUnauthenticated is returned for a missing, malformed, expired or foreign token.
var ErrUnauthenticated = errors.New("sign-in required")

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
	TokenUse      string    `json:"token_use"`
	Email         string    `json:"email"`
	EmailVerified flexBool  `json:"email_verified"`
	Name          string    `json:"name"`
	Picture       string    `json:"picture"`
	ClientID      string    `json:"client_id"`
	Identities    []idEntry `json:"identities"`
}

// idEntry is one linked identity in a Cognito token.
type idEntry struct {
	ProviderName string `json:"providerName"`
}

// flexBool reads true and "true" alike: Cognito sends federated attributes as strings.
type flexBool bool

// UnmarshalJSON accepts a JSON boolean or a string.
func (b *flexBool) UnmarshalJSON(data []byte) error {
	s := strings.Trim(strings.ToLower(string(data)), `"`)
	*b = flexBool(s == "true")
	return nil
}

// Verify checks a bearer token and returns the person it names.
func (v *Verifier) Verify(ctx context.Context, raw string) (Person, error) {
	tok, err := jwt.ParseSigned(raw, []jose.SignatureAlgorithm{jose.RS256, jose.ES256})
	if err != nil || len(tok.Headers) == 0 {
		return Person{}, ErrUnauthenticated
	}
	var c claims
	if err := v.claimsOf(ctx, tok, &c); err != nil {
		return Person{}, err
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	err = c.ValidateWithLeeway(jwt.Expected{Issuer: v.Issuer, AnyAudience: jwt.Audience{v.ClientID}, Time: now()},
		time.Minute)
	if err != nil || (c.TokenUse != "" && c.TokenUse != "id") || c.Subject == "" {
		return Person{}, ErrUnauthenticated
	}
	return Person{Subject: c.Subject, Email: strings.ToLower(c.Email), EmailVerified: bool(c.EmailVerified),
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
			return ErrUnauthenticated
		}
		return nil
	}
	return ErrUnauthenticated
}

// Bearer returns the token of an Authorization header, or "".
func Bearer(h http.Header) string {
	v := h.Get("Authorization")
	if len(v) > 7 && strings.EqualFold(v[:7], "bearer ") {
		return strings.TrimSpace(v[7:])
	}
	return ""
}

// RemoteKeys fetches an issuer's JWKS through its discovery document and keeps it for ten minutes.
type RemoteKeys struct {
	Issuer string
	Client *http.Client
	mu     sync.Mutex
	set    *jose.JSONWebKeySet
	at     time.Time
}

// Keys returns the cached key set, fetching it when it is missing, old, or refresh is asked and it is a minute old.
func (r *RemoteKeys) Keys(ctx context.Context, refresh bool) (*jose.JSONWebKeySet, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	age := time.Since(r.at)
	if r.set != nil && age < 10*time.Minute && (!refresh || age < time.Minute) {
		return r.set, nil
	}
	var disc struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := r.getJSON(ctx, strings.TrimRight(r.Issuer, "/")+"/.well-known/openid-configuration", &disc); err != nil {
		return nil, err
	}
	var set jose.JSONWebKeySet
	if err := r.getJSON(ctx, disc.JWKSURI, &set); err != nil {
		return nil, err
	}
	r.set, r.at = &set, time.Now()
	return r.set, nil
}

// getJSON fetches one JSON document.
func (r *RemoteKeys) getJSON(ctx context.Context, url string, out any) error {
	client := r.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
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
