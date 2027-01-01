// Tests for the settings: their guards, and that the guide shows the whole file and every variable.

package config

import (
	"html"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/gstamatakis95/argus-knowledge-base/server"
)

// clean leaves only a database in the environment and works in an empty folder.
func clean(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, name := range []string{"ARGUS_ORIGIN_SHARED_SECRET", "ARGUS_API_TOKEN", "ARGUS_SECRETS_KEY"} {
		t.Setenv(name, "")
	}
	t.Setenv("ARGUS_DATABASE_URL", "postgres://x")
}

// TestAuthGuards checks that an unprotected service starts only in a local run.
func TestAuthGuards(t *testing.T) {
	for _, c := range []struct {
		cfg Config
		ok  bool
	}{
		{Config{Env: "prod", EdgeSecret: "s"}, true},
		{Config{Env: "local", APIToken: "t"}, true},
		{Config{Env: "local", Open: true}, true},
		{Config{Env: "local"}, false},
		{Config{Env: "prod", Open: true}, false},
		{Config{Env: "dev", EdgeSecret: "s"}, true},
		{Config{Env: "dev", Open: true}, false},
	} {
		if err := c.cfg.CheckAuth(); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c.cfg, err)
		}
	}
}

// TestLoad checks the defaults.
func TestLoad(t *testing.T) {
	clean(t)
	c, err := Load("", nil)
	if err != nil || c.DatabaseURL != "postgres://x" || c.Env != "local" || c.Addr != ":8000" || c.Open ||
		c.Telemetry != "datadog" || c.SearchIn(c.DatabaseURL) != c.DatabaseURL ||
		c.MaxUpload() != 50<<20 || !reflect.DeepEqual(c.SignIn.Creators, []string{"*"}) {
		t.Fatalf("%+v %v", c, err)
	}
}

// TestLoadAFile checks values of core and of the platform in one file, and one given at the start.
func TestLoadAFile(t *testing.T) {
	clean(t)
	file := "env: dev\nsearch_url: postgres://search/argus\nsettings: {uploads: {max_mb: 5}}\n"
	if err := os.WriteFile("argus.yaml", []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load("", []string{"sign_in.creators=[ann@example.org]"})
	if err != nil || c.Env != "dev" || c.SearchURL != "postgres://search/argus" ||
		c.MaxUpload() != 5<<20 || len(c.SignIn.Creators) != 1 {
		t.Fatalf("%+v %v", c, err)
	}
}

// TestCredentials reads the secrets from the files that argus.yaml names, and refuses their old variables.
func TestCredentials(t *testing.T) {
	clean(t)
	for name, text := range map[string]string{"edge": "s\n", "token": "t"} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	set := []string{"edge_secret_file=edge", "api_token_file=token"}
	if c, err := Load("", set); err != nil || c.EdgeSecret != "s" || c.APIToken != "t" {
		t.Errorf("%q %q %v", c.EdgeSecret, c.APIToken, err)
	}
	if _, err := Load("", []string{"edge_secret_file=no-such-file"}); err == nil {
		t.Error("a missing file is ignored")
	}
	t.Setenv("ARGUS_ORIGIN_SHARED_SECRET", "s")
	if _, err := Load("", set); err == nil {
		t.Error("the old variable is ignored")
	}
}

// TestRefused checks what stops the start of a deployed environment.
func TestRefused(t *testing.T) {
	clean(t)
	if err := os.WriteFile("argus.yaml", []byte("env: dev\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, set := range []string{"cognito.issuer=stub", "cognito.issuer=https://pool", "nothing=1", "open=maybe",
		"bedrock=[{embed_dim: 256}]", "bedrock=[{region: eu-central-1, prices: 3}]",
		"bedrock=[{region: eu-central-1}, {region: eu-west-1}]", "uploads_url=http://files"} {
		if _, err := Load("", []string{set}); err == nil {
			t.Errorf("%s is accepted", set)
		}
	}
	if c, err := Load("", []string{"cognito={issuer: 'https://pool', client_id: app}"}); err != nil || !c.SignsIn() {
		t.Errorf("Cognito signs nobody in: %v", err)
	}
	if _, err := Load("", []string{"cognito={issuer: 'https://pool', client_id: app}",
		"sign_in.open=true"}); err == nil {
		t.Error("everybody signs in, and nobody does")
	}
	t.Setenv("ARGUS_DATABASE_URL", "memory://")
	if _, err := Load("", nil); err == nil {
		t.Error("a deployed environment keeps its data in memory")
	}
}

// TestTheGuideShowsEverything reads the example of docs/pages/configuration.html as a file and looks up each
// setting in it.
func TestTheGuideShowsEverything(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "pages", "configuration.html"))
	if err != nil {
		t.Fatal(err)
	}
	clean(t)
	m := regexp.MustCompile(`(?s)<code class="language-yaml">(.*?)</code>`).FindSubmatch(doc)
	if m == nil {
		t.Fatal("no file in the guide")
	}
	if err := os.WriteFile("argus.yaml", []byte(html.UnescapeString(string(m[1]))), 0o600); err != nil {
		t.Fatal(err)
	}
	var c Config
	if err := server.ReadFile("", nil, &c); err != nil {
		t.Error(err)
	}
	for _, f := range reflect.VisibleFields(reflect.TypeFor[Config]()) {
		name := f.Tag.Get("yaml")
		if len(f.Index) == 1 && !f.Anonymous && name != "-" && !regexp.MustCompile(`(?m)^`+name+`:`).Match(m[1]) {
			t.Errorf("the guide does not show %s", name)
		}
	}
	if !strings.Contains(string(doc), "<code>ARGUS_DATABASE_URL</code>") {
		t.Error("the guide does not tell of ARGUS_DATABASE_URL")
	}
}

// TestFewReadTheEnvironment keeps variables to this package and to Datadog's own.
func TestFewReadTheEnvironment(t *testing.T) {
	root, reads := filepath.Join("..", ".."), regexp.MustCompile(`os\.(Getenv|LookupEnv|Environ|ExpandEnv)\(`)
	for _, dir := range []string{"cmd", "internal", "tools"} {
		if err := filepath.WalkDir(filepath.Join(root, dir), func(p string, _ os.DirEntry, err error) error {
			own := strings.Contains(filepath.ToSlash(p), "internal/config/") ||
				strings.Contains(filepath.ToSlash(p), "internal/datadog/")
			if err != nil || own || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			src, err := os.ReadFile(p)
			if reads.Match(src) {
				t.Errorf("%s reads the environment, put it into Config", p)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}
