// Package config is what an operator decides about the platform's processes, read once at the start. Most of it comes
// from argus.yaml, which holds core's settings (server.Config) and the platform's own side by side. Credentials
// are files that it names, and the environment holds only the address of the database, which core reads. Datadog's and
// the AWS SDK's own variables are read by their packages. docs/pages/configuration.html shows all, which a test checks.
package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gstamatakis95/argus-knowledge-base/server"

	"github.com/gstamatakis95/argus-platform/internal/bedrock"
	"github.com/gstamatakis95/argus-platform/internal/datadog/rum"
)

// Config is everything an operator can decide about one process.
type Config struct {
	server.Config `yaml:",inline"`

	Env         string  `yaml:"env"`            // local, test, or the name of a deployed environment
	LogLevel    string  `yaml:"log_level"`      // debug, info, warn or error
	Bucket      string  `yaml:"uploads_bucket"` // the S3 bucket browsers upload to, "memory" in tests
	BucketURL   string  `yaml:"uploads_url"`    // where browsers reach the bucket, when not at the SDK's address
	Open        bool    `yaml:"open"`           // requests need no secret, for local runs only
	Cognito     Cognito `yaml:"cognito"`
	RUM         rum.RUM `yaml:"rum"`          // Datadog's browser monitoring, none without its two ids
	PolicyStore string  `yaml:"policy_store"` // Verified Permissions, Cedar decides in the process without it

	// Bedrock serves models on AWS: any number of registrations, such as one for each region.
	Bedrock []bedrock.Config `yaml:"bedrock"`

	EdgeSecretFile string `yaml:"edge_secret_file"` // the file with the secret that the edge sends

	// These are read from the environment and the files of the credentials.
	DatabaseURL string `yaml:"-"`
	EdgeSecret  string `yaml:"-"`
	APIToken    string `yaml:"-"`
}

// Cognito is the user pool that signs people in. With an issuer everybody has to sign in.
type Cognito struct {
	Issuer   string `yaml:"issuer"`
	ClientID string `yaml:"client_id"`
}

// StubIssuer as the issuer is a stand-in for Cognito in the process, for a laptop and for tests.
const StubIssuer = "stub"

// uploadMB is the largest upload when nobody decides otherwise.
const uploadMB = 50

// Load reads a file, argus.yaml when it has no name, puts the path=value pairs of set on top and reads the credentials.
func Load(file string, set []string) (Config, error) {
	c := Config{Env: "local", LogLevel: "info"}
	c.Addr, c.Telemetry, c.SignIn.Creators = ":8000", "datadog", []string{"*"}
	if err := server.ReadFile(file, set, &c); err != nil {
		return c, err
	}
	s, err := c.Complete()
	if err != nil {
		return c, err
	}
	c.DatabaseURL, c.APIToken = s.DatabaseURL, s.APIToken
	if err := server.Moved("ARGUS_ORIGIN_SHARED_SECRET", "edge_secret_file"); err != nil {
		return c, err
	}
	if c.EdgeSecret, err = server.Credential(c.EdgeSecretFile, "edge_secret_file"); err != nil {
		return c, err
	}
	return c, c.check()
}

// check refuses what would be unsafe or cannot work.
func (c Config) check() error {
	switch {
	case c.DatabaseURL == "":
		return errors.New("ARGUS_DATABASE_URL must name the Postgres database")
	case strings.HasPrefix(c.DatabaseURL, "memory:") && !c.Local():
		return errors.New("a database in memory ends with the process, so env has to be local or test")
	case c.Cognito.Issuer == StubIssuer && !c.Local():
		return errors.New("the stub issuer signs in anyone, so env has to be local or test")
	case c.Cognito.Issuer != "" && c.Cognito.Issuer != StubIssuer && c.Cognito.ClientID == "":
		return errors.New("cognito.issuer also needs cognito.client_id")
	case c.Cognito.Issuer != "" && c.SignIn.Open:
		return errors.New("sign_in.open says that nobody signs in, and cognito.issuer that they do")
	case c.BucketURL != "" && !strings.HasPrefix(c.BucketURL, "https://") && !c.Local():
		return errors.New("uploads_url needs https:// outside of env local and test")
	}
	return bedrock.Check(c.Bedrock)
}

// Local tells whether this is a run on somebody's machine or in a test. The deployed environment is called dev, so
// dev is not local.
func (c Config) Local() bool {
	return slices.Contains([]string{"local", "test"}, c.Env)
}

// SignsIn tells whether people sign in here: with Cognito, its stand-in, or a provider in another process
// (sign_in.plugins). Without any, whoever gets past the edge runs Argus.
func (c Config) SignsIn() bool {
	return c.Cognito.Issuer != "" || len(c.SignIn.Plugins) > 0
}

// MaxUpload is the size of the largest upload in bytes.
func (c Config) MaxUpload() int64 {
	if mb := c.Settings.GetUploads().GetMaxMb(); mb > 0 {
		return int64(mb) << 20
	}
	return uploadMB << 20
}

// CheckAuth refuses to serve without protection anywhere but in a local run.
func (c Config) CheckAuth() error {
	if !c.Open && c.EdgeSecret == "" && c.APIToken == "" {
		return errors.New("set edge_secret_file or api_token_file, or open: true for a local run")
	}
	if c.Open && !c.Local() {
		return fmt.Errorf("open is only for env local or test, not %q", c.Env)
	}
	return nil
}
