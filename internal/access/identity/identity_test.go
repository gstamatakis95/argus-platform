// Tests of token checks: the stub's tokens verify, and expired, foreign-audience and foreign-issuer tokens do not.

package identity

import (
	"context"
	"testing"
	"time"
)

// TestVerify checks a good token and three bad ones.
func TestVerify(t *testing.T) {
	ctx := context.Background()
	st, err := NewStub("http://stub.test", "http://app.test/access/")
	if err != nil {
		t.Fatal(err)
	}
	v := &Verifier{Issuer: st.Issuer, ClientID: "app", Source: st}
	good, _ := st.Sign("Ann@Example.org", "Ann", "app", time.Hour)
	p, err := v.Verify(ctx, good)
	if err != nil || p.Email != "ann@example.org" || !p.EmailVerified || p.Subject == "" {
		t.Fatalf("good token: %+v %v", p, err)
	}
	expired, _ := st.Sign("ann@example.org", "", "app", -time.Hour)
	foreign, _ := st.Sign("ann@example.org", "", "other-app", time.Hour)
	other, _ := NewStub("http://evil.test")
	forged, _ := other.Sign("ann@example.org", "", "app", time.Hour)
	for name, tok := range map[string]string{"expired": expired, "audience": foreign, "issuer": forged,
		"garbage": "abc"} {
		if _, err := v.Verify(ctx, tok); err == nil {
			t.Errorf("%s token was accepted", name)
		}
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
