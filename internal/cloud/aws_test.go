package cloud

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
)

// The profiles in a sample ~/.aws, with how each signs in.
func TestAWSProfiles(t *testing.T) {
	dir := t.TempDir()
	f := AWSFiles{Config: filepath.Join(dir, "config"), Credentials: filepath.Join(dir, "credentials"), SSOCache: filepath.Join(dir, "cache")}
	os.WriteFile(f.Config, []byte(`[default]
region = us-west-2

[sso-session sample-co]
sso_start_url = https://sample-co.awsapps.com/start
sso_region = us-east-1

[profile experiments]
sso_session = sample-co
sso_account_id = 123456789012
sso_role_name = Admin
region = us-east-1

[profile prod-readonly]
sso_session = sample-co
sso_role_name = ReadOnly

[profile sandbox]
role_arn = arn:aws:iam::123456789012:role/Sandbox
source_profile = personal

[profile vault]
credential_process = aws-vault export --format=json vault
`), 0o600)
	os.WriteFile(f.Credentials, []byte("[personal]\naws_access_key_id = AKIAEXAMPLEEXAMPLE00\naws_secret_access_key = sample\n"), 0o600)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	sum := sha1.Sum([]byte("sample-co"))
	os.MkdirAll(f.SSOCache, 0o700)
	os.WriteFile(filepath.Join(f.SSOCache, hex.EncodeToString(sum[:])+".json"), []byte(`{"expiresAt":"2026-12-16T17:00:00Z"}`), 0o600)

	ps, err := f.Profiles(now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]AWSProfile{}
	for _, p := range ps {
		got[p.Name] = p
	}
	if len(ps) != 6 {
		t.Fatalf("profiles: %+v", ps)
	}
	if p := got["experiments"]; p.Kind != AWSKindSSO || p.SSORole != "Admin" || !p.SignedIn || p.Expires.Sub(now) != 7*time.Hour || p.Region != "us-east-1" {
		t.Fatalf("experiments: %+v", p)
	}
	if p := got["prod-readonly"]; p.Kind != AWSKindSSO || p.Region != "us-east-1" {
		t.Fatalf("prod-readonly takes the session's region: %+v", p)
	}
	if p := got["sandbox"]; p.Kind != AWSKindRole || p.RoleName != "Sandbox" || p.Through != "personal" {
		t.Fatalf("sandbox: %+v", p)
	}
	if got["personal"].Kind != AWSKindKeys || got["vault"].Kind != AWSKindProcess || got["default"].Kind != AWSKindUnknown {
		t.Fatalf("kinds: %+v", got)
	}
	if exp := now.Add(8 * time.Hour); func() bool { ps, _ := f.Profiles(exp); return ps[1].SignedIn }() {
		t.Fatal("an expired sign-in reads as signed in")
	}

	// Set up SSO adds a session and a profile; it won't overwrite one.
	sso := AWSSSOSetup{Profile: "team", StartURL: "https://sample-co.awsapps.com/start", SSORegion: "us-east-1", AccountID: "123456789012", RoleName: "Dev"}
	if err := f.SetupSSO(sso); err != nil {
		t.Fatal(err)
	}
	if err := f.SetupSSO(sso); err == nil {
		t.Fatal("set up the same profile twice")
	}
	// Pasted keys replace an older lasagna profile and keep the rest.
	for _, secret := range []string{"first", "second"} {
		if err := f.PasteKeys(AWSKeys{AccessKeyID: "AKIAEXAMPLEEXAMPLE01", SecretAccessKey: secret, Region: "eu-west-1"}); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(f.Credentials)
	if strings.Count(string(b), "[lasagna]") != 1 || strings.Contains(string(b), "first") || !strings.Contains(string(b), "[personal]") {
		t.Fatalf("credentials:\n%s", b)
	}
	ps, _ = f.Profiles(now)
	got = map[string]AWSProfile{}
	for _, p := range ps {
		got[p.Name] = p
	}
	if got["team"].Kind != AWSKindSSO || got["team"].SSOSession != "team" || got["team"].SignedIn || got["lasagna"].Kind != AWSKindKeys || got["lasagna"].Region != "eu-west-1" {
		t.Fatalf("after setup: %+v", got)
	}
}

// ec2Stub answers EC2's query API from canned XML.
type ec2Stub func(action string, form url.Values) (int, string)

func (s ec2Stub) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	form, _ := url.ParseQuery(string(b))
	code, body := s(form.Get("Action"), form)
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{"Content-Type": {"text/xml"}}, Request: r}, nil
}

func stubAWS(t *testing.T, s ec2Stub) *AWS {
	cfg := aws.Config{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AKIAEXAMPLEEXAMPLE00", "sample", ""),
		HTTPClient: &http.Client{Transport: s}}
	return &AWS{Profile: "experiments", Config: &cfg, KeyDir: t.TempDir()}
}

func xmlInstance(id, typ, state string, tags map[string]string) string {
	var tg strings.Builder
	for k, v := range tags {
		tg.WriteString("<item><key>" + k + "</key><value>" + v + "</value></item>")
	}
	return `<item><instanceId>` + id + `</instanceId><instanceType>` + typ + `</instanceType><instanceState><code>0</code><name>` + state + `</name></instanceState>
<launchTime>2026-12-16T10:00:00.000Z</launchTime><rootDeviceName>/dev/xvda</rootDeviceName><ipAddress>192.0.2.10</ipAddress>
<blockDeviceMapping><item><deviceName>/dev/xvda</deviceName><ebs><attachTime>2026-12-15T09:00:00.000Z</attachTime></ebs></item></blockDeviceMapping>
<tagSet>` + tg.String() + `</tagSet></item>`
}

// EC2's instance states map to Lasagna's, a missing instance is
// ErrNotFound, and a Session Manager machine's login goes through aws ssm.
func TestAWSMachines(t *testing.T) {
	own := func(name string, extra ...string) map[string]string {
		m := map[string]string{Label: "1", LabelName: name, awsTagDisk: "20", awsTagKey: "lasagna-" + name + "-abc123"}
		for i := 0; i+1 < len(extra); i += 2 {
			m[extra[i]] = extra[i+1]
		}
		return m
	}
	insts := xmlInstance("i-0a", "t3.xlarge", "running", own("crispy-rigatoni", awsTagSSM, "1")) +
		xmlInstance("i-0b", "t4g.small", "stopped", own("al-dente")) +
		xmlInstance("i-0c", "m7i.large", "shutting-down", own("zesty-orzo"))
	a := stubAWS(t, func(action string, form url.Values) (int, string) {
		if action != "DescribeInstances" {
			return 400, `<Response><Errors><Error><Code>Unexpected</Code><Message>` + action + `</Message></Error></Errors></Response>`
		}
		if id := form.Get("InstanceId.1"); id == "i-0gone" {
			return 400, `<Response><Errors><Error><Code>InvalidInstanceID.NotFound</Code><Message>The instance ID 'i-0gone' does not exist</Message></Error></Errors><RequestID>r</RequestID></Response>`
		} else if id == "i-0a" {
			return 200, `<DescribeInstancesResponse><reservationSet><item><instancesSet>` + xmlInstance("i-0a", "t3.xlarge", "running", own("crispy-rigatoni", awsTagSSM, "1")) + `</instancesSet></item></reservationSet></DescribeInstancesResponse>`
		}
		return 200, `<DescribeInstancesResponse><reservationSet><item><instancesSet>` + insts + `</instancesSet></item></reservationSet></DescribeInstancesResponse>`
	})
	ctx := context.Background()
	list, err := a.List(ctx)
	if err != nil || len(list) != 3 {
		t.Fatalf("list: %+v %v", list, err)
	}
	want := map[string]string{"i-0a": Running, "i-0b": Stopped, "i-0c": Deleting}
	for _, m := range list {
		if m.State != want[m.ID] {
			t.Fatalf("%s is %s, want %s", m.ID, m.State, want[m.ID])
		}
	}
	if m := list[0]; m.Name != "crispy-rigatoni" || m.VCPU != 4 || m.MemoryGiB != 16 || m.DiskGiB != 20 ||
		m.CreatedAt.Day() != 15 || m.StartedAt.Day() != 16 {
		t.Fatalf("running machine: %+v", m)
	}
	if !list[1].StartedAt.IsZero() {
		t.Fatal("a stopped machine has a start time")
	}
	if _, err := a.Get(ctx, "i-0gone"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing machine: %v", err)
	}

	os.WriteFile(filepath.Join(a.KeyDir, "lasagna-crispy-rigatoni-abc123"), []byte("sample"), 0o600)
	l, err := a.SSH(ctx, "i-0a")
	if err != nil || l.Host != "i-0a" || l.User != "admin" || !l.ReverseForward || l.IdentityFile == "" ||
		!strings.Contains(l.ProxyCommand, "AWS-StartSSHSession") || !strings.Contains(l.ProxyCommand, "--profile experiments --region us-east-1") {
		t.Fatalf("ssh login: %+v %v", l, err)
	}
}

// When AWS keeps the key pair after the instance is terminated, Delete
// says so but still removes the private key and the security group.
func TestAWSDeleteKeyPairFails(t *testing.T) {
	var mu sync.Mutex
	var terminated, groupDeleted bool
	tags := map[string]string{Label: "1", LabelName: "al-dente", awsTagKey: "lasagna-al-dente-abc123", awsTagSG: "sg-0a"}
	a := stubAWS(t, func(action string, form url.Values) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		switch action {
		case "DescribeInstances":
			state := "running"
			if terminated {
				state = "terminated"
			}
			return 200, `<DescribeInstancesResponse><reservationSet><item><instancesSet>` + xmlInstance("i-0a", "t3.xlarge", state, tags) + `</instancesSet></item></reservationSet></DescribeInstancesResponse>`
		case "TerminateInstances":
			terminated = true
			return 200, `<TerminateInstancesResponse><instancesSet></instancesSet></TerminateInstancesResponse>`
		case "DeleteSecurityGroup":
			groupDeleted = true
			return 200, `<DeleteSecurityGroupResponse><return>true</return></DeleteSecurityGroupResponse>`
		}
		return 400, `<Response><Errors><Error><Code>UnauthorizedOperation</Code><Message>` + action + `</Message></Error></Errors></Response>`
	})
	key := filepath.Join(a.KeyDir, "lasagna-al-dente-abc123")
	os.WriteFile(key, []byte("sample"), 0o600)
	if err := a.Delete(context.Background(), "i-0a"); err == nil {
		t.Fatal("the key pair's failure wasn't reported")
	}
	a.WaitCleanup()
	if _, err := os.Stat(key); !os.IsNotExist(err) {
		t.Error("the private key is still here")
	}
	if !groupDeleted {
		t.Error("the security group wasn't deleted")
	}
}
