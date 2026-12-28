// Tests of signing in: the stub's tokens verify, wrong ones do not, and the flow in a browser ends with a person.

package cognito

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gstamatakis95/argus-knowledge-base/ports/identity"
	"github.com/gstamatakis95/argus-knowledge-base/ports/identity/identitytest"
)

// stub makes a stub and its provider.
func stub(t *testing.T) (*Stub, identity.Browser) {
	t.Helper()
	s, err := NewStub()
	if err != nil {
		t.Fatal(err)
	}
	return s, s.Provider()
}

// token signs a token that is good for ttl.
func token(t *testing.T, s *Stub, client string, ttl time.Duration) http.Header {
	t.Helper()
	raw, err := s.Sign("Ann@Example.org", "Ann", client, ttl)
	if err != nil {
		t.Fatal(err)
	}
	return http.Header{"Authorization": {"Bearer " + raw}}
}

// post sends the stub's form with an address and returns what the browser is told.
func post(s *Stub, form url.Values) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/oauth2/authorize", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

// visit fills in the stub's page as a person does.
func visit(t *testing.T, s *Stub, to string) url.Values {
	t.Helper()
	u, err := url.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	form := u.Query()
	form.Set("email", "Ann@Example.org")
	form.Set("name", "Ann")
	back, err := url.Parse(post(s, form).Header().Get("Location"))
	if err != nil || back.Query().Get("code") == "" {
		t.Fatalf("no code in %v, %v", back, err)
	}
	return back.Query()
}

// TestProvider runs core's checks of an identity provider, with tokens that are no good.
func TestProvider(t *testing.T) {
	s, p := stub(t)
	other, _ := stub(t)
	good := token(t, s, StubClient, time.Hour)
	who, err := p.Identify(t.Context(), good)
	if err != nil || who.Email != "ann@example.org" || !who.EmailVerified {
		t.Fatalf("%+v %v", who, err)
	}
	identitytest.Run(t, identitytest.Case{Provider: p, Known: good, Want: who, Wrong: map[string]http.Header{
		"an expired token": token(t, s, StubClient, -time.Hour), "another client": token(t, s, "other", time.Hour),
		"another issuer": token(t, other, StubClient, time.Hour), "nonsense": {"Authorization": {"Bearer a.b.c"}}},
		Visit: func(to string) url.Values { return visit(t, s, to) }})
}

// TestCodes tries a code twice and with another verifier, and has the stub send somebody to another site.
func TestCodes(t *testing.T) {
	s, p := stub(t)
	to, keep, err := p.Start(t.Context(), identitytest.Callback)
	if err != nil {
		t.Fatal(err)
	}
	refused := func(name string, answer url.Values, keep []byte) {
		t.Helper()
		if _, err := p.Finish(t.Context(), identitytest.Callback, answer, keep); !errors.Is(err, identity.ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	refused("another verifier", visit(t, s, to), []byte("x"))
	code := visit(t, s, to)
	if _, err := p.Finish(t.Context(), identitytest.Callback, code, keep); err != nil {
		t.Fatal(err)
	}
	refused("the same code again", code, keep)
	if w := post(s, url.Values{"email": {"a@b.c"}, "redirect_uri": {"http://evil.test/"}}); w.Code !=
		http.StatusBadRequest {
		t.Errorf("another address to come back to: %d", w.Code)
	}
}

// TestFlexBool reads Cognito's string booleans.
func TestFlexBool(t *testing.T) {
	var b flexBool
	for in, want := range map[string]bool{`true`: true, `"true"`: true, `"false"`: false, `false`: false} {
		if err := b.UnmarshalJSON([]byte(in)); err != nil || bool(b) != want {
			t.Errorf("%s: got %v", in, b)
		}
	}
}
