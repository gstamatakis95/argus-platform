// Tests for the settings: their guards, and that every variable the Go code reads is documented.

package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestAuthGuards checks that an unprotected service starts only in a local run.
func TestAuthGuards(t *testing.T) {
	for _, c := range []struct {
		cfg Config
		ok  bool
	}{
		{Config{Env: "prod", RequireAuth: true, EdgeSecret: "s"}, true},
		{Config{Env: "local", RequireAuth: true, APIToken: "t"}, true},
		{Config{Env: "local"}, true},
		{Config{Env: "local", RequireAuth: true}, false},
		{Config{Env: "prod"}, false},
		{Config{Env: "dev", RequireAuth: true, EdgeSecret: "s"}, true},
		{Config{Env: "dev"}, false},
		{Config{Env: "local", RequireSignIn: true}, false},
		{Config{Env: "local", RequireSignIn: true, AccessURL: "http://access"}, true},
	} {
		if err := c.cfg.CheckAuth(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.cfg, err)
		}
	}
}

// TestLoad checks defaults, values from the environment and a bad number.
func TestLoad(t *testing.T) {
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); strings.HasPrefix(name, "ARGUS_") {
			t.Setenv(name, "")
		}
	}
	t.Setenv("ARGUS_DATABASE_URL", "postgres://x")
	t.Setenv("ARGUS_JOBS_KEEP_DONE_DAYS", "2")
	c, err := Load()
	if err != nil || c.DatabaseURL != "postgres://x" || !c.RequireAuth || c.RequireSignIn ||
		c.JobsKeepDone != 48*time.Hour || c.Telemetry != "datadog" || c.UploadMax != 50<<20 {
		t.Fatalf("%+v %v", c, err)
	}
	t.Setenv("ARGUS_JOBS_BATCH", "many")
	if _, err := Load(); err == nil {
		t.Fatal("a bad number is refused")
	}
}

// TestEverySettingIsDocumented looks up every ARGUS_ variable of the Go code in docs/configuration.md.
func TestEverySettingIsDocumented(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	doc, err := os.ReadFile(filepath.Join(root, "docs", "configuration.md"))
	if err != nil {
		t.Fatal(err)
	}
	name := regexp.MustCompile(`"(ARGUS_[A-Z0-9_]*[A-Z0-9])"`)
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(p string, _ fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(p, ".go") {
				return err
			}
			src, err := os.ReadFile(p)
			for _, m := range name.FindAllStringSubmatch(string(src), -1) {
				if !strings.Contains(string(doc), "`"+m[1]+"`") {
					t.Errorf("%s reads %s, which docs/configuration.md does not list", p, m[1])
				}
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
