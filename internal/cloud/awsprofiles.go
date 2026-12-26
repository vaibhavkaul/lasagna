package cloud

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials/logincreds"

	"github.com/vaibhavkaul/lasagna/internal/fsutil"
)

// AWS profile kinds: how a profile signs in.
const (
	AWSKindSSO     = "sso"
	AWSKindLogin   = "login"
	AWSKindKeys    = "keys"
	AWSKindRole    = "role"
	AWSKindProcess = "process"
	AWSKindUnknown = "unknown"
)

// AWSFiles are the AWS CLI's files Lasagna reads, and writes only when the
// person sets up SSO or pastes keys. Lasagna keeps none of their contents.
type AWSFiles struct {
	Config      string // ~/.aws/config, or AWS_CONFIG_FILE
	Credentials string // ~/.aws/credentials, or AWS_SHARED_CREDENTIALS_FILE
	SSOCache    string // ~/.aws/sso/cache
	LoginCache  string // AWS_LOGIN_CACHE_DIRECTORY; empty uses the SDK default
}

// DefaultAWSFiles are the files the AWS CLI and SDK use, with the same
// environment overrides.
func DefaultAWSFiles() AWSFiles {
	home, _ := os.UserHomeDir()
	f := AWSFiles{
		Config:      filepath.Join(home, ".aws", "config"),
		Credentials: filepath.Join(home, ".aws", "credentials"),
		SSOCache:    filepath.Join(home, ".aws", "sso", "cache"),
		LoginCache:  os.Getenv("AWS_LOGIN_CACHE_DIRECTORY"),
	}
	if v := os.Getenv("AWS_CONFIG_FILE"); v != "" {
		f.Config = v
	}
	if v := os.Getenv("AWS_SHARED_CREDENTIALS_FILE"); v != "" {
		f.Credentials = v
	}
	return f
}

// AWSProfile is one profile from the AWS files, as the app lists it.
type AWSProfile struct {
	Name   string
	Kind   string
	Region string
	// SSO: the session (or the legacy start URL) and the role it signs in
	// as.
	SSOSession string
	SSORole    string
	// SignedIn and Expires describe the cached token for browser profiles.
	SignedIn bool
	Expires  time.Time
	// Role: the role's name and the profile (or credential source) it's
	// assumed through.
	RoleName string
	Through  string
}

// iniFile is an INI file as the AWS files write it: sections of key = value
// lines. Nested blocks (s3 = ...) are read as plain keys and ignored.
type iniFile map[string]map[string]string

func readINI(path string) (iniFile, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return iniFile{}, nil
		}
		return nil, err
	}
	defer f.Close()
	out := iniFile{}
	section := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' || line[0] == ';' {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.Join(strings.Fields(line[1:len(line)-1]), " ")
			if out[section] == nil {
				out[section] = map[string]string{}
			}
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || section == "" {
			continue
		}
		out[section][strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	return out, sc.Err()
}

// Profiles lists every profile in the config and credentials files, with
// its sign-in method, region and any current browser sign-in cache.
func (f AWSFiles) Profiles(now time.Time) ([]AWSProfile, error) {
	cfg, err := readINI(f.Config)
	if err != nil {
		return nil, err
	}
	creds, err := readINI(f.Credentials)
	if err != nil {
		return nil, err
	}
	merged := map[string]map[string]string{}
	add := func(name string, kv map[string]string) {
		if merged[name] == nil {
			merged[name] = map[string]string{}
		}
		for k, v := range kv {
			merged[name][k] = v
		}
	}
	for sec, kv := range creds {
		add(sec, kv)
	}
	for sec, kv := range cfg {
		switch {
		case sec == "default":
			add("default", kv)
		case strings.HasPrefix(sec, "profile "):
			add(strings.TrimPrefix(sec, "profile "), kv)
		}
	}
	var out []AWSProfile
	for name, kv := range merged {
		p := AWSProfile{Name: name, Region: kv["region"]}
		switch {
		case kv["role_arn"] != "":
			p.Kind = AWSKindRole
			p.RoleName = kv["role_arn"][strings.LastIndex(kv["role_arn"], "/")+1:]
			p.Through = kv["source_profile"]
			if p.Through == "" {
				p.Through = kv["credential_source"]
			}
		case kv["sso_session"] != "" || kv["sso_start_url"] != "":
			p.Kind = AWSKindSSO
			p.SSORole = kv["sso_role_name"]
			key := kv["sso_start_url"]
			if s := kv["sso_session"]; s != "" {
				p.SSOSession, key = s, s
				if p.Region == "" {
					p.Region = cfg["sso-session "+s]["sso_region"]
				}
			} else {
				p.SSOSession = key
			}
			if exp, ok := f.ssoExpiry(key); ok {
				p.Expires = exp
				p.SignedIn = exp.After(now)
			}
		case kv["login_session"] != "" && (kv["aws_access_key_id"] == "" || kv["aws_secret_access_key"] == ""):
			p.Kind = AWSKindLogin
			p.Expires = f.loginExpiry(kv["login_session"])
			p.SignedIn = p.Expires.After(now)
		case kv["credential_process"] != "":
			p.Kind = AWSKindProcess
		case kv["aws_access_key_id"] != "":
			p.Kind = AWSKindKeys
		default:
			p.Kind = AWSKindUnknown
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// ssoExpiry reads the cached SSO sign-in for a session name (or a legacy
// start URL): the CLI names the cache file after the SHA-1 of it.
func (f AWSFiles) ssoExpiry(key string) (time.Time, bool) {
	sum := sha1.Sum([]byte(key))
	b, err := os.ReadFile(filepath.Join(f.SSOCache, hex.EncodeToString(sum[:])+".json"))
	if err != nil {
		return time.Time{}, false
	}
	var tok struct {
		ExpiresAt string `json:"expiresAt"`
	}
	if json.Unmarshal(b, &tok) != nil {
		return time.Time{}, false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05UTC"} {
		if t, err := time.Parse(layout, tok.ExpiresAt); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// loginExpiry reports the expiry of the cached access token. The SDK may be
// able to refresh that token, so the profile's health check decides whether
// a browser sign-in is required.
func (f AWSFiles) loginExpiry(session string) time.Time {
	path, err := logincreds.StandardCachedTokenFilepath(session, f.LoginCache)
	if err != nil {
		return time.Time{}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return time.Time{}
	}
	var tok struct {
		AccessToken struct {
			ExpiresAt time.Time `json:"expiresAt"`
		} `json:"accessToken"`
	}
	if json.Unmarshal(b, &tok) != nil {
		return time.Time{}
	}
	return tok.AccessToken.ExpiresAt
}

// AWSSSOSetup is what "Set up SSO" asks for: the company's start URL and
// its region, and the account and role to sign in as.
type AWSSSOSetup struct {
	Profile   string
	Session   string // the sso-session's name; the profile's name when empty
	StartURL  string
	SSORegion string
	AccountID string
	RoleName  string
	Region    string // the profile's region; SSORegion when empty
}

var (
	awsNameRe    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
	awsAccountRe = regexp.MustCompile(`^[0-9]{12}$`)
	awsRegionRe  = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-[0-9]$`)
	awsSafeValue = regexp.MustCompile(`^[^\s\[\]=]{1,256}$`)
)

// SetupSSO appends an sso-session and a profile using it to the config
// file. It refuses to touch a profile or session that's already there.
func (f AWSFiles) SetupSSO(s AWSSSOSetup) error {
	if s.Session == "" {
		s.Session = s.Profile
	}
	if s.Region == "" {
		s.Region = s.SSORegion
	}
	switch {
	case !awsNameRe.MatchString(s.Profile) || !awsNameRe.MatchString(s.Session):
		return errors.New("the profile and session names may hold letters, digits, dots, dashes and underscores")
	case !strings.HasPrefix(s.StartURL, "https://") || !awsSafeValue.MatchString(s.StartURL):
		return errors.New("the start URL should look like https://your-company.awsapps.com/start")
	case !awsRegionRe.MatchString(s.SSORegion) || !awsRegionRe.MatchString(s.Region):
		return errors.New("the region should look like us-east-1")
	case !awsAccountRe.MatchString(s.AccountID):
		return errors.New("the account ID is 12 digits")
	case !awsNameRe.MatchString(s.RoleName):
		return errors.New("the role name may hold letters, digits, dots, dashes and underscores")
	}
	cfg, err := readINI(f.Config)
	if err != nil {
		return err
	}
	if _, ok := cfg["profile "+s.Profile]; ok || (s.Profile == "default" && cfg["default"] != nil) {
		return fmt.Errorf("a profile called %s is already in %s", s.Profile, f.Config)
	}
	if _, ok := cfg["sso-session "+s.Session]; ok {
		return fmt.Errorf("an sso-session called %s is already in %s", s.Session, f.Config)
	}
	block := fmt.Sprintf("[sso-session %s]\nsso_start_url = %s\nsso_region = %s\nsso_registration_scopes = sso:account:access\n\n[profile %s]\nsso_session = %s\nsso_account_id = %s\nsso_role_name = %s\nregion = %s\n",
		s.Session, s.StartURL, s.SSORegion, s.Profile, s.Session, s.AccountID, s.RoleName, s.Region)
	return appendBlock(f.Config, block)
}

// AWSKeysProfile is the profile "Paste access keys" writes.
const AWSKeysProfile = "lasagna"

// AWSKeys are pasted access keys.
type AWSKeys struct {
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
	Region          string
}

var (
	awsKeyIDRe = regexp.MustCompile(`^(AKIA|ASIA)[A-Z0-9]{12,124}$`)
	// A session token is long (Go's regexp caps a repeat count at 1000, so
	// its length is checked apart): one line with no spaces or brackets.
	awsTokenRe = regexp.MustCompile(`^[^\s\[\]]+$`)
)

// PasteKeys writes the keys as the lasagna profile in the credentials file
// (replacing an older lasagna profile there) and its region in the config
// file, where the CLI and SDK expect them.
func (f AWSFiles) PasteKeys(k AWSKeys) error {
	k.AccessKeyID = strings.TrimSpace(k.AccessKeyID)
	k.SecretAccessKey = strings.TrimSpace(k.SecretAccessKey)
	k.SessionToken = strings.TrimSpace(k.SessionToken)
	switch {
	case !awsKeyIDRe.MatchString(k.AccessKeyID):
		return errors.New("the access key ID starts with AKIA or ASIA")
	case !awsSafeValue.MatchString(k.SecretAccessKey):
		return errors.New("the secret access key looks wrong")
	case k.SessionToken != "" && (len(k.SessionToken) > 4096 || !awsTokenRe.MatchString(k.SessionToken)):
		return errors.New("the session token looks wrong")
	case k.Region != "" && !awsRegionRe.MatchString(k.Region):
		return errors.New("the region should look like us-east-1")
	}
	creds := fmt.Sprintf("[%s]\naws_access_key_id = %s\naws_secret_access_key = %s\n", AWSKeysProfile, k.AccessKeyID, k.SecretAccessKey)
	if k.SessionToken != "" {
		creds += "aws_session_token = " + k.SessionToken + "\n"
	}
	if err := replaceBlock(f.Credentials, AWSKeysProfile, creds); err != nil {
		return err
	}
	if k.Region == "" {
		return nil
	}
	return replaceBlock(f.Config, "profile "+AWSKeysProfile, fmt.Sprintf("[profile %s]\nregion = %s\n", AWSKeysProfile, k.Region))
}

// appendBlock adds a block at the end of a file, made 0600 in a 0700
// folder when it's new.
func appendBlock(path, block string) error {
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	s := string(old)
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	if s != "" {
		s += "\n"
	}
	return writeKeep(path, s+block)
}

// replaceBlock swaps the section [name] (its header to the next header)
// for block, or appends block when there's no such section.
func replaceBlock(path, name, block string) error {
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	lines := strings.SplitAfter(string(old), "\n")
	var b strings.Builder
	skipping, found := false, false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
			skipping = strings.Join(strings.Fields(t[1:len(t)-1]), " ") == name
			if skipping && !found {
				found = true
				b.WriteString(block)
			}
		}
		if !skipping {
			b.WriteString(l)
		}
	}
	if !found {
		return appendBlock(path, block)
	}
	return writeKeep(path, b.String())
}

// writeKeep writes a file whole, keeping its mode (0600 when new).
func writeKeep(path, content string) error {
	mode := os.FileMode(0o600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fsutil.WriteFile(path, []byte(content), mode)
}

// AWSSignInCommand opens the AWS sign-in page in the browser on this Mac.
func AWSSignInCommand(ctx context.Context, profile, kind string) (*exec.Cmd, error) {
	if !awsNameRe.MatchString(profile) {
		return nil, errors.New("no such profile")
	}
	var args []string
	switch kind {
	case AWSKindLogin:
		args = []string{"login"}
	case AWSKindSSO:
		args = []string{"sso", "login"}
	default:
		return nil, errors.New("this AWS profile doesn't use browser sign-in")
	}
	bin, err := exec.LookPath("aws")
	if err != nil {
		home, _ := os.UserHomeDir()
		for _, p := range []string{filepath.Join(home, ".local", "bin", "aws"), "/usr/local/bin/aws", "/opt/homebrew/bin/aws"} {
			if _, e := os.Stat(p); e == nil {
				bin, err = p, nil
				break
			}
		}
	}
	if err != nil {
		return nil, errors.New("the AWS CLI isn't installed; get it at https://aws.amazon.com/cli/")
	}
	return exec.CommandContext(ctx, bin, append(args, "--profile", profile)...), nil
}
