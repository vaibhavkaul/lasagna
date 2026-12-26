package daemon_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
)

// fakeAWS signs in only as the profile "work".
type fakeAWS struct {
	cloud.Provider
	profile string
}

func (f fakeAWS) Name() string                   { return "aws" }
func (f fakeAWS) UnitPrices() (float64, float64) { return 0.0252, 0.0063 }
func (f fakeAWS) DiskPrice() (float64, int)      { return 0.0001, 0 }
func (f fakeAWS) List(context.Context) ([]cloud.Machine, error) {
	return nil, nil
}
func (f fakeAWS) Check(context.Context) (cloud.Account, error) {
	if f.profile != "work" {
		return cloud.Account{}, &cloud.AWSSignInError{Profile: f.profile}
	}
	return cloud.Account{Name: "sample-co (1234…7890) as Admin"}, nil
}

// Settings > Machines > Add AWS: the profiles in ~/.aws, pasting keys
// into a profile there, then choosing a profile. Lasagna keeps the
// profile's name, never a secret.
func TestAWSProvider(t *testing.T) {
	aws := t.TempDir()
	cfg, creds := filepath.Join(aws, "config"), filepath.Join(aws, "credentials")
	os.WriteFile(cfg, []byte("[sso-session co]\nsso_start_url = https://sample-co.awsapps.com/start\nsso_region = us-east-1\n\n[profile work]\nsso_session = co\nsso_account_id = 123456789012\nsso_role_name = Admin\nregion = eu-west-2\n"), 0o600)
	t.Setenv("AWS_CONFIG_FILE", cfg)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", creds)
	defer daemon.UseAWS(func(set api.AWSSettings) cloud.Provider { return fakeAWS{profile: set.Profile} })()
	c, _ := start(t)
	dir := stateDir[c.Base]

	p, err := c.AWSPasteKeys(api.AWSKeys{AccessKeyID: "AKIAEXAMPLEEXAMPLE00", SecretAccessKey: "sample/secret+key", Region: "us-west-2"})
	if err != nil || p.Name != "lasagna" || p.Kind != api.AWSKindKeys || p.Region != "us-west-2" {
		t.Fatalf("pasted keys: %+v %v", p, err)
	}
	ps, err := c.AWSProfiles()
	if err != nil || len(ps) != 2 || ps[1].Name != "work" || ps[1].Kind != api.AWSKindSSO || ps[1].SSORole != "Admin" || ps[1].SignedIn {
		t.Fatalf("profiles: %+v %v", ps, err)
	}

	if _, err := c.SetAWS(api.AWSSettings{Profile: "lasagna"}); err == nil || !strings.Contains(err.Error(), "sign in to lasagna") {
		t.Fatalf("a profile that can't sign in: %v", err)
	}
	got, err := c.SetAWS(api.AWSSettings{Profile: "work", Region: "us-east-1", Tags: map[string]string{"owner": "sample"}})
	if err != nil || !got.Configured || !got.OK || got.Source != "profile" || got.Profile != "work" || !strings.Contains(got.Account, "as Admin") {
		t.Fatalf("saved: %+v %v", got, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "providers", "aws.json"))
	if !strings.Contains(string(b), `"profile": "work"`) || strings.Contains(string(b), "secret") {
		t.Fatalf("saved settings: %s", b)
	}
	if set, err := c.AWSSettings(); err != nil || set.Tags["owner"] != "sample" {
		t.Fatalf("settings: %+v %v", set, err)
	}
	if _, err := c.RemoveProviderKey("aws"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "providers", "aws.json")); !os.IsNotExist(err) {
		t.Fatal("removing AWS left its settings")
	}
}

func TestAWSBrowserSignIn(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	profiles := `[profile console]
login_session = sample-login

[profile work]
sso_session = sample-sso

[profile keys]
aws_access_key_id = sample-key

[profile outdated]
login_session = sample-other
`
	if err := os.WriteFile(cfg, []byte(profiles), 0o600); err != nil {
		t.Fatal(err)
	}
	cli := `#!/bin/sh
for arg in "$@"; do
  if [ "$arg" = outdated ]; then exit 2; fi
done
printf '%s\n' "$@"
`
	if err := os.WriteFile(filepath.Join(dir, "aws"), []byte(cli), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", cfg)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_LOGIN_CACHE_DIRECTORY", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	s := &daemon.Server{StateDir: t.TempDir()}

	for name, command := range map[string]string{
		"console": "login\n--profile\nconsole",
		"work":    "sso\nlogin\n--profile\nwork",
	} {
		res, err := s.AWSSignIn(name)
		if err != nil || !res.Started || res.Output != command {
			t.Errorf("%s: %+v, %v", name, res, err)
		}
	}
	if _, err := s.AWSSignIn("keys"); err == nil || !strings.Contains(err.Error(), "doesn't use browser sign-in") {
		t.Errorf("keys: %v", err)
	}
	if _, err := s.AWSSignIn("outdated"); err == nil || !strings.Contains(err.Error(), `aws login --profile "outdated"`) {
		t.Errorf("outdated CLI: %v", err)
	}
}

func TestAWSLoginHealth(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config")
	if err := os.WriteFile(cfg, []byte("[profile console]\nlogin_session = sample-login\nregion = us-east-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", cfg)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_LOGIN_CACHE_DIRECTORY", dir)
	t.Setenv("AWS_ENDPOINT_URL", "http://127.0.0.1:1")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	s := &daemon.Server{StateDir: t.TempDir()}
	providersDir := filepath.Join(s.StateDir, "providers")
	if err := os.MkdirAll(providersDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(providersDir, "aws.json"), []byte(`{"profile":"console"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h := s.LocalHandler()
	const action = `aws login --profile "console"`
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/providers/aws/check", `{"profile":"console"}`},
		{http.MethodPost, "/providers/aws/perms", `{"profile":"console"}`},
		{http.MethodGet, "/providers/aws/networks?profile=console", ""},
		{http.MethodPut, "/providers/aws", `{"profile":"console"}`},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), action) {
			t.Errorf("%s %s: HTTP %d, %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/providers", nil))
	var providers []api.Provider
	if err := json.NewDecoder(rec.Body).Decode(&providers); err != nil {
		t.Fatal(err)
	}
	for _, p := range providers {
		if p.Name == "aws" {
			if !p.Configured || p.OK || !p.NeedsSignIn || p.Profile != "console" || !strings.Contains(p.Error, action) {
				t.Errorf("AWS provider health: %+v", p)
			}
			return
		}
	}
	t.Fatal("missing AWS provider")
}
