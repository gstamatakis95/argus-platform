// Tests of what the platform adds to core's OpenSearch index: a region in the URL signs every request.

package opensearch

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSigned checks that requests are signed with the process's credentials when the URL names a region, and only then.
func TestSigned(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "id")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret")
	got := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"status": "green"}`))
	}))
	defer srv.Close()
	for query, want := range map[string]string{"?aws=eu-central-1&prefix=x": "/eu-central-1/es/aws4_request", "": ""} {
		x, err := Open(t.Context(), "opensearch+"+srv.URL+query)
		if err != nil {
			t.Fatal(err)
		}
		if err := x.Ready(t.Context()); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(got, want) || (want == "") != (got == "") {
			t.Errorf("%q sends %q", query, got)
		}
	}
}
