// Tests of the browser monitoring script.

package rum

import (
	"strings"
	"testing"
)

// TestHeadNeedsBothSettings checks that there is no script until the two public ids are set, and that none of them can
// end it.
func TestHeadNeedsBothSettings(t *testing.T) {
	r := RUM{ApplicationID: "app"}
	if got := r.Head("dev", "1.0.0"); got != "" {
		t.Fatalf("half configured: %s", got)
	}
	r.ClientToken = "tok</script>"
	got := r.Head("", "1.0.0")
	for _, want := range []string{`src="` + sdk + `" crossorigin>`, `"applicationId":"app"`,
		`"service":"argus-web"`, `"env":"dev"`, `"version":"1.0.0"`, `"defaultPrivacyLevel":"mask-user-input"`,
		`"profilingSampleRate":100`, `e.view.name=`} {
		if !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if !strings.HasSuffix(got, "</script>") || strings.Contains(got, "tok</script>") {
		t.Errorf("a setting can end the script: %s", got)
	}
}
