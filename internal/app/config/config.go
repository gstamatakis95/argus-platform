// Package config is everything the platform's processes read from their environment. Core's own settings
// (ARGUS_DATABASE_URL, the model and search settings) are read here only where the platform needs them too. Every
// variable is listed in docs/configuration.md, which a test checks. Secrets have no default.
package config

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Config are the settings of one process.
type Config struct {
	Env         string
	Addr        string
	DatabaseURL string
	SearchURL   string
	LogLevel    string
	Telemetry   string

	EdgeSecret    string
	APIToken      string
	RequireAuth   bool
	RequireSignIn bool
	DefaultTenant string

	Issuer      string
	ClientID    string
	PublicURL   string
	Owners      []string
	Creators    []string
	PolicyStore string

	RelayInterval time.Duration

	JobsBatch     int
	JobsLease     time.Duration
	JobsAttempts  int
	JobsTenantCap int
	JobsKeepDone  time.Duration

	Bucket       string
	UploadMax    int64
	UploadTTL    time.Duration
	TapTenant    string
	TapNamespace string
}

// reader collects the first unreadable value while settings are read.
type reader struct{ err error }

// text reads a variable with a default.
func (r *reader) text(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

// core reads a setting core has too, empty when unset.
func (r *reader) core(name string) string {
	return r.text("ARGUS_"+name, "")
}

// words reads several values with commas or spaces between them.
func (r *reader) words(name, def string) []string {
	return strings.FieldsFunc(r.text(name, def), func(c rune) bool { return c == ',' || c == ' ' })
}

// flag reads a yes or no.
func (r *reader) flag(name string, def bool) bool {
	v := strings.ToLower(r.text(name, strconv.FormatBool(def)))
	return slices.Contains([]string{"1", "true", "yes", "on"}, v)
}

// number reads a number that must be positive.
func (r *reader) number(name string, def float64) float64 {
	v := r.text(name, "")
	if v == "" {
		return def
	}
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || f <= 0 {
		if r.err == nil {
			r.err = fmt.Errorf("%s must be a number above zero, not %q", name, v)
		}
		return def
	}
	return f
}

// seconds reads a duration in seconds.
func (r *reader) seconds(name string, def float64) time.Duration {
	return time.Duration(r.number(name, def) * float64(time.Second))
}

// Load reads the settings.
func Load() (Config, error) {
	r := &reader{}
	c := Config{
		Env: r.text("ARGUS_ENV", "local"), Addr: r.text("ARGUS_ADDR", ":8000"),
		DatabaseURL: r.core("DATABASE_URL"), SearchURL: r.core("SEARCH_URL"),
		LogLevel: r.text("ARGUS_LOG_LEVEL", "INFO"), Telemetry: r.text("ARGUS_TELEMETRY", "datadog"),
		EdgeSecret: r.text("ARGUS_ORIGIN_SHARED_SECRET", ""), APIToken: r.text("ARGUS_API_TOKEN", ""),
		RequireAuth: r.flag("ARGUS_REQUIRE_AUTH", true), RequireSignIn: r.flag("ARGUS_REQUIRE_SIGN_IN", false),
		DefaultTenant: r.text("ARGUS_DEFAULT_TENANT", "default"),
		Issuer:        r.text("ARGUS_ACCESS_ISSUER", ""), ClientID: r.text("ARGUS_ACCESS_CLIENT_ID", ""),
		PublicURL:     r.text("ARGUS_ACCESS_PUBLIC_URL", ""),
		Owners:        r.words("ARGUS_ACCESS_BOOTSTRAP_OWNERS", ""),
		Creators:      r.words("ARGUS_ACCESS_WORKSPACE_CREATORS", "*"),
		PolicyStore:   r.text("ARGUS_ACCESS_POLICY_STORE_ID", ""),
		RelayInterval: r.seconds("ARGUS_RELAY_INTERVAL_S", 1),
		JobsBatch:     int(r.number("ARGUS_JOBS_BATCH", 4)), JobsLease: r.seconds("ARGUS_JOBS_LEASE_S", 300),
		JobsAttempts:  int(r.number("ARGUS_JOBS_MAX_ATTEMPTS", 5)),
		JobsTenantCap: int(r.number("ARGUS_JOBS_TENANT_CAP", 2)),
		JobsKeepDone:  86400 * r.seconds("ARGUS_JOBS_KEEP_DONE_DAYS", 7),
		Bucket:        r.text("ARGUS_UPLOADS_BUCKET", ""),
		UploadMax:     int64(r.number("ARGUS_UPLOAD_MAX_BYTES", 50<<20)),
		UploadTTL:     r.seconds("ARGUS_UPLOAD_URL_TTL_S", 900),
		TapTenant:     r.text("ARGUS_TAP_TENANT", "default"),
		TapNamespace:  r.text("ARGUS_TAP_NAMESPACE", "wikipedia"),
	}
	if r.err == nil && c.DatabaseURL == "" {
		r.err = errors.New("ARGUS_DATABASE_URL must name the Postgres database")
	}
	if r.err == nil && strings.HasPrefix(c.DatabaseURL, "memory:") && !c.Local() {
		r.err = errors.New("a database in memory ends with the process, so it needs ARGUS_ENV local or test")
	}
	if r.err == nil {
		r.err = c.checkAccess()
	}
	return c, r.err
}

// StubIssuer as the issuer is a stand-in for Cognito in the process, for a laptop and for tests.
const StubIssuer = "stub"

// checkAccess refuses settings about people and rights that would be unsafe or cannot work.
func (c Config) checkAccess() error {
	switch {
	case c.Issuer == StubIssuer && !c.Local():
		return errors.New("the stub issuer signs in anyone: it runs only with ARGUS_ENV local or test")
	case c.Issuer != "" && c.Issuer != StubIssuer && c.ClientID == "":
		return errors.New("ARGUS_ACCESS_ISSUER also needs ARGUS_ACCESS_CLIENT_ID")
	}
	return nil
}

// Local tells whether this is a run on somebody's machine or in a test. The deployed environment is called dev, so
// dev is not local.
func (c Config) Local() bool {
	return slices.Contains([]string{"local", "test"}, c.Env)
}

// CheckAuth refuses to serve without protection anywhere but in a local run.
func (c Config) CheckAuth() error {
	if c.RequireAuth && c.EdgeSecret == "" && c.APIToken == "" {
		return errors.New("ARGUS_REQUIRE_AUTH is on but neither ARGUS_ORIGIN_SHARED_SECRET nor ARGUS_API_TOKEN is set")
	}
	if !c.RequireAuth && !c.Local() {
		return fmt.Errorf("auth may be off only when ARGUS_ENV is local or test, not %q", c.Env)
	}
	if c.RequireSignIn && c.Issuer == "" {
		return errors.New("ARGUS_REQUIRE_SIGN_IN is on but nothing signs people in (ARGUS_ACCESS_ISSUER)")
	}
	return nil
}
