package cloud

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/credentials/logincreds"
	"github.com/aws/aws-sdk-go-v2/service/signin"
	"github.com/aws/aws-sdk-go-v2/service/signin/types"

	"github.com/vaibhavkaul/lasagna/internal/hostkeys"
)

// The profiles in a sample ~/.aws, with how each signs in.
func TestAWSProfiles(t *testing.T) {
	dir := t.TempDir()
	f := AWSFiles{Config: filepath.Join(dir, "config"), Credentials: filepath.Join(dir, "credentials"),
		SSOCache: filepath.Join(dir, "cache"), LoginCache: dir}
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

[profile console]
login_session = sample-login
region = us-west-1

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
	loginPath, err := logincreds.StandardCachedTokenFilepath("sample-login", f.LoginCache)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loginPath, []byte(`{"accessToken":{"expiresAt":"2026-12-16T11:00:00Z"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	ps, err := f.Profiles(now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]AWSProfile{}
	for _, p := range ps {
		got[p.Name] = p
	}
	if len(ps) != 7 {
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
	if p := got["console"]; p.Kind != AWSKindLogin || p.Region != "us-west-1" || !p.SignedIn || p.Expires.Sub(now) != time.Hour || p.SSOSession != "" {
		t.Fatalf("console: %+v", p)
	}
	expired, err := f.Profiles(now.Add(8 * time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range expired {
		if p.SignedIn {
			t.Errorf("%s still reads as signed in", p.Name)
		}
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

type expiredAWSLogin struct{ code types.OAuth2ErrorCode }

func (e expiredAWSLogin) CreateOAuth2Token(context.Context, *signin.CreateOAuth2TokenInput, ...func(*signin.Options)) (*signin.CreateOAuth2TokenOutput, error) {
	return nil, &types.AccessDeniedException{Error_: e.code, Message: aws.String("sample raw credentials error")}
}

func TestAWSLoginCredentialErrors(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config")
	t.Setenv("AWS_CONFIG_FILE", cfgPath)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", filepath.Join(dir, "credentials"))
	t.Setenv("AWS_LOGIN_CACHE_DIRECTORY", dir)
	if err := os.WriteFile(cfgPath, []byte(`[profile console]
login_session = sample-login
region = us-east-1
`), 0o600); err != nil {
		t.Fatal(err)
	}
	token := `{"accessToken":{"accessKeyId":"sample-access-key","secretAccessKey":"sample-secret-key",
		"sessionToken":"sample-session-token","accountId":"123456789000","expiresAt":"2000-01-01T00:00:00Z"},
		"clientId":"sample-client-id","refreshToken":"sample-refresh-token","dpopKey":"sample-dpop-key"}`
	for _, tc := range []struct {
		name   string
		token  string
		code   types.OAuth2ErrorCode
		signIn bool
	}{
		{name: "missing cache", signIn: true},
		{name: "malformed cache", token: "invalid JSON", signIn: true},
		{name: "expired session", token: token, code: types.OAuth2ErrorCodeTokenExpired, signIn: true},
		{name: "password changed", token: token, code: types.OAuth2ErrorCodeUserCredentialsChanged, signIn: true},
		{name: "insufficient permissions", token: token, code: types.OAuth2ErrorCodeInsufficientPermissions},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "token.json")
			if tc.token != "" {
				if err := os.WriteFile(path, []byte(tc.token), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			a := stubAWS(t, func(action string, _ url.Values) (int, string) {
				t.Fatalf("unexpected AWS request: %s", action)
				return 0, ""
			})
			a.Profile = "console"
			a.Config.Credentials = aws.NewCredentialsCache(logincreds.New(expiredAWSLogin{code: tc.code}, path))

			_, err := a.Check(context.Background())
			var signIn *AWSSignInError
			if errors.As(err, &signIn) != tc.signIn {
				t.Fatalf("wrong sign-in state for error %v", err)
			}
			if tc.signIn && (signIn.Kind != AWSKindLogin || !strings.Contains(err.Error(), `aws login --profile "console"`) ||
				strings.Contains(err.Error(), "cached credentials")) {
				t.Fatalf("expected an actionable sign-in error: %v", err)
			}
			if !tc.signIn && (err == nil || !strings.Contains(err.Error(), "insufficient permissions")) {
				t.Fatalf("expected a permission error: %v", err)
			}
		})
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

func TestAWSDirectSSHAfterVPNDisconnect(t *testing.T) {
	const key = "lasagna-al-dente-abc123"
	inst := xmlInstance("i-0b", "t3.small", "running", map[string]string{
		Label: "1", LabelName: "al-dente", awsTagKey: key, awsTagSG: "sg-test",
	})
	var changes []string
	a := stubAWS(t, func(action string, form url.Values) (int, string) {
		switch action {
		case "DescribeInstances":
			return 200, `<DescribeInstancesResponse><reservationSet><item><instancesSet>` + inst + `</instancesSet></item></reservationSet></DescribeInstancesResponse>`
		case "DescribeSecurityGroups":
			return 200, `<DescribeSecurityGroupsResponse><securityGroupInfo><item><groupId>sg-test</groupId>
				<ipPermissions><item><fromPort>22</fromPort><ipRanges>
				<item><cidrIp>192.0.2.1/32</cidrIp><description>` + awsRuleNote + `</description></item>
				<item><cidrIp>192.0.2.2/32</cidrIp><description>other rule</description></item>
				</ipRanges></item></ipPermissions></item></securityGroupInfo></DescribeSecurityGroupsResponse>`
		case "AuthorizeSecurityGroupIngress", "RevokeSecurityGroupIngress":
			const perm = "IpPermissions.1."
			if form.Get("GroupId") != "sg-test" || form.Get(perm+"IpProtocol") != "tcp" ||
				form.Get(perm+"FromPort") != "22" || form.Get(perm+"ToPort") != "22" ||
				form.Has(perm+"IpRanges.2.CidrIp") {
				t.Errorf("unexpected SSH rule change: %v", form)
			}
			changes = append(changes, action+" "+form.Get(perm+"IpRanges.1.CidrIp"))
			return 200, "<Response/>"
		default:
			t.Fatalf("unexpected action %s", action)
			return 400, ""
		}
	})
	a.PublicIP = func(context.Context) (string, error) { return "198.51.100.5", nil }
	if err := os.WriteFile(filepath.Join(a.KeyDir, key), []byte("sample"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SSH(t.Context(), "i-0b"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(changes, ", "); got != "AuthorizeSecurityGroupIngress 198.51.100.5/32, RevokeSecurityGroupIngress 192.0.2.1/32" {
		t.Fatalf("expected just the new Mac address followed by removal of Lasagna's old rule, got %s", got)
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

// A new machine boots with a host key made on this Mac, pinned under its
// instance ID before anything connects, and its logins require that key.
// Its root volume is encrypted and its metadata service takes IMDSv2 only.
// Through Session Manager it gets Lasagna's own instance profile (made,
// then waited for) and a security group that lets nothing in.
func TestAWSCreate(t *testing.T) {
	defer func(w time.Duration) { awsProfileWait = w }(awsProfileWait)
	awsProfileWait = 0
	var mu sync.Mutex
	calls := map[string]url.Values{}
	var order []string
	runs := 0
	a := stubAWS(t, func(action string, form url.Values) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		calls[action] = form
		order = append(order, action)
		switch action {
		case "DescribeImages":
			return 200, `<DescribeImagesResponse><imagesSet><item><rootDeviceName>/dev/xvda</rootDeviceName></item></imagesSet></DescribeImagesResponse>`
		case "DescribeSubnets":
			return 200, `<DescribeSubnetsResponse><subnetSet><item><subnetId>subnet-0a</subnetId><vpcId>vpc-0a</vpcId><availabilityZone>us-east-1a</availabilityZone><defaultForAz>true</defaultForAz></item></subnetSet></DescribeSubnetsResponse>`
		case "GetInstanceProfile":
			return 404, `<ErrorResponse><Error><Code>NoSuchEntity</Code><Message>not found</Message></Error></ErrorResponse>`
		case "DescribeInstanceTypeOfferings", "ImportKeyPair", "CreateRole", "AttachRolePolicy", "CreateInstanceProfile", "AddRoleToInstanceProfile":
			return 200, `<Response></Response>`
		case "CreateSecurityGroup":
			return 200, `<CreateSecurityGroupResponse><groupId>sg-0a</groupId></CreateSecurityGroupResponse>`
		case "RunInstances":
			if runs++; runs == 1 {
				return 400, `<Response><Errors><Error><Code>InvalidParameterValue</Code><Message>Value (lasagna-ssm) for parameter iamInstanceProfile.name is invalid. Invalid IAM Instance Profile name</Message></Error></Errors></Response>`
			}
			return 200, `<RunInstancesResponse><instancesSet>` + xmlInstance("i-0new", "t3.small", "pending", nil) + `</instancesSet></RunInstancesResponse>`
		}
		return 400, `<Response><Errors><Error><Code>Unexpected</Code><Message>` + action + `</Message></Error></Errors></Response>`
	})
	a.AMI, a.SSM = "ami-0sample", true
	m, err := a.Create(context.Background(), Spec{Name: "al-dente", VCPU: 2, MemoryGiB: 2})
	if err != nil || m.ID != "i-0new" {
		t.Fatalf("create: %+v %v", m, err)
	}
	if calls["AuthorizeSecurityGroupIngress"] != nil || calls["CreateSecurityGroup"] == nil || runs != 2 {
		t.Fatalf("calls: %v", order)
	}
	if !strings.Contains(calls["CreateRole"].Get("AssumeRolePolicyDocument"), `"Service":"ec2.amazonaws.com"`) ||
		calls["AttachRolePolicy"].Get("PolicyArn") != "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore" ||
		calls["AddRoleToInstanceProfile"].Get("RoleName") != AWSSSMName {
		t.Fatalf("the Session Manager role: %v", calls)
	}
	run := calls["RunInstances"]
	if run.Get("IamInstanceProfile.Name") != AWSSSMName || run.Get("NetworkInterface.1.SecurityGroupId.1") != "sg-0a" ||
		run.Get("NetworkInterface.1.AssociatePublicIpAddress") != "" {
		t.Fatalf("run: %v", run)
	}
	if run.Get("BlockDeviceMapping.1.Ebs.Encrypted") != "true" || run.Get("MetadataOptions.HttpTokens") != "required" ||
		run.Get("MetadataOptions.HttpPutResponseHopLimit") != "1" {
		t.Fatalf("the root volume isn't encrypted or IMDSv2 isn't required with one hop: %v", run)
	}
	ud, _ := base64.StdEncoding.DecodeString(run.Get("UserData"))
	var cfg struct {
		Keys map[string]string `json:"ssh_keys"`
	}
	if !strings.HasPrefix(string(ud), "#cloud-config\n") || json.Unmarshal(ud[len("#cloud-config\n"):], &cfg) != nil ||
		!strings.Contains(cfg.Keys["ed25519_private"], "OPENSSH PRIVATE KEY") || !strings.Contains(string(ud), "amazon-ssm-agent") {
		t.Fatalf("user data:\n%s", ud)
	}
	pinned := hostkeys.Keys(filepath.Join(a.KeyDir, "known_hosts"), "i-0new")
	if len(pinned) != 1 || pinned[0] != cfg.Keys["ed25519_public"] {
		t.Fatalf("pinned %v, booted with %q", pinned, cfg.Keys["ed25519_public"])
	}
	if !strings.Contains(run.Encode(), "lasagna.hostkey") {
		t.Fatalf("the instance isn't marked as pinned: %v", run)
	}
	args := strings.Join(a.SSHArgs("i-0new", SSHLogin{Port: 22, KnownHostsFile: filepath.Join(a.KeyDir, "known_hosts"), HostKeyAlias: "i-0new"}), " ")
	if !strings.Contains(args, "StrictHostKeyChecking=yes") {
		t.Fatalf("ssh args: %s", args)
	}
}

func awsFirstBootScript(t *testing.T, a *AWS, docker bool) string {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(a.userData("us-east-1", docker, "private", "public"))
	if err != nil {
		t.Fatal(err)
	}
	var config struct {
		Run [][]string `json:"runcmd"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(string(data), "#cloud-config\n")), &config); err != nil {
		t.Fatal(err)
	}
	if len(config.Run) == 0 {
		return ""
	}
	if len(config.Run) != 1 || len(config.Run[0]) != 3 || config.Run[0][0] != "sh" || config.Run[0][1] != "-c" {
		t.Fatalf("unexpected first-boot command: %v", config.Run)
	}
	return config.Run[0][2]
}

func TestAWSDefaultDebianUserDataScope(t *testing.T) {
	script := awsFirstBootScript(t, &AWS{SSM: true, Arch: "arm64"}, true)
	for _, want := range []string{
		"latest/debian_arm64/amazon-ssm-agent.deb",
		"apt-get -o DPkg::Lock::Timeout=600 install -y -qq docker.io",
		"usermod -aG docker admin",
		"systemctl enable --now docker",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("default Debian with SSM and Docker lacks %q", want)
		}
	}
	if strings.Count(script, "apt-get update") != 1 || strings.Contains(script, "sudo") {
		t.Fatal("only the requested Docker packages belong in the first-boot apt path")
	}
	for _, a := range []*AWS{{AMI: "ami-custom"}, {SSHUser: "custom-admin"}} {
		if got := awsFirstBootScript(t, a, false); got != "" {
			t.Fatalf("custom machine has unexpected first-boot changes: %s", got)
		}
		got := awsFirstBootScript(t, a, true)
		if want := "apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq docker.io && usermod -aG docker " + a.sshUser() + " && systemctl enable --now docker\n"; got != want {
			t.Fatalf("custom machine Docker setup: %s", got)
		}
	}
}

func TestAWSDefaultDebianFirstBoot(t *testing.T) {
	for _, tc := range []struct {
		name       string
		failReload bool
	}{{"success", false}, {"failed SSH reload", true}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(path, content string, mode os.FileMode) {
				t.Helper()
				full := filepath.Join(dir, path)
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(full, []byte(content), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("ssh/sshd_config", "X11Forwarding yes\n", 0o644)
			write("bin/sshd", "#!/bin/sh\nif [ \"$1\" = -T ]; then printf 'permitrootlogin no\nx11forwarding no\nallowtcpforwarding yes\ndisableforwarding no\n'; fi\n", 0o755)
			write("bin/apt-get", "#!/bin/sh\nprintf '%s\n' \"$*\" >> \"$APT_LOG\"\n", 0o755)
			write("bin/systemctl", "#!/bin/sh\nif [ \"$1\" = reload ] && [ \"$FAIL_RELOAD\" = true ]; then exit 1; fi\n", 0o755)

			script := awsFirstBootScript(t, &AWS{}, false)
			// Only sandbox paths and stubbed service/package commands are used.
			script = strings.NewReplacer(
				"/usr/sbin/sshd", filepath.Join(dir, "bin", "sshd"),
				"/etc/ssh", filepath.Join(dir, "ssh"),
				"/etc/systemd", filepath.Join(dir, "systemd"),
				"/run/sshd", filepath.Join(dir, "run", "sshd"),
			).Replace(script)
			cmd := exec.Command("/bin/sh", "-c", script)
			aptLog := filepath.Join(dir, "apt.log")
			cmd.Env = append(cmd.Environ(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"),
				"FAIL_RELOAD="+fmt.Sprint(tc.failReload), "APT_LOG="+aptLog)
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.failReload {
				t.Fatalf("first boot: %v\n%s", err, out)
			}
			ssh, err := os.ReadFile(filepath.Join(dir, "ssh", "sshd_config.d", "00-lasagna.conf"))
			if tc.failReload {
				if !os.IsNotExist(err) || !strings.Contains(string(out), "restored SSH configuration") {
					t.Fatalf("expected SSH rollback: %s %v\n%s", ssh, err, out)
				}
			} else if err != nil || string(ssh) != "PermitRootLogin no\nX11Forwarding no\n" {
				t.Fatalf("SSH defaults: %s %v", ssh, err)
			}
			if resolver, err := os.ReadFile(filepath.Join(dir, "systemd", "resolved.conf.d", "90-lasagna.conf")); err != nil || string(resolver) != "[Resolve]\nLLMNR=no\n" {
				t.Fatalf("resolver defaults: %s %v", resolver, err)
			}
			if log, err := os.ReadFile(aptLog); !os.IsNotExist(err) {
				t.Fatalf("unexpected first-boot apt invocation: %s %v", log, err)
			}
		})
	}
}

// The permission check picks Session Manager whenever it can work (here
// Lasagna may make its own role); without the session-manager-plugin it
// falls back to port 22 and says why.
func TestAWSPermissionsPreferSSM(t *testing.T) {
	defer func(f func() string) { sessionManagerPlugin = f }(sessionManagerPlugin)
	defer func(f func() bool) { awsCLI = f }(awsCLI)
	awsCLI = func() bool { return true }
	var simulated []string
	var mu sync.Mutex
	a := stubAWS(t, func(action string, form url.Values) (int, string) {
		mu.Lock()
		defer mu.Unlock()
		if form.Get("DryRun") == "true" {
			return 412, `<Response><Errors><Error><Code>DryRunOperation</Code><Message>would have worked</Message></Error></Errors></Response>`
		}
		switch action {
		case "GetCallerIdentity":
			return 200, `<GetCallerIdentityResponse><GetCallerIdentityResult><Arn>arn:aws:iam::123456789012:user/sample</Arn><UserId>AIDSAMPLE</UserId><Account>123456789012</Account></GetCallerIdentityResult></GetCallerIdentityResponse>`
		case "DescribeSubnets":
			return 200, `<DescribeSubnetsResponse><subnetSet><item><subnetId>subnet-0a</subnetId><vpcId>vpc-0a</vpcId><availabilityZone>us-east-1a</availabilityZone><defaultForAz>true</defaultForAz></item></subnetSet></DescribeSubnetsResponse>`
		case "GetInstanceProfile":
			return 404, `<ErrorResponse><Error><Code>NoSuchEntity</Code><Message>not found</Message></Error></ErrorResponse>`
		case "SimulatePrincipalPolicy":
			simulated = append(simulated, form.Get("ResourceArns.member.1"))
			return 200, `<SimulatePrincipalPolicyResponse><SimulatePrincipalPolicyResult><EvaluationResults><member><EvalActionName>x</EvalActionName><EvalDecision>allowed</EvalDecision></member></EvaluationResults></SimulatePrincipalPolicyResult></SimulatePrincipalPolicyResponse>`
		}
		return 200, `<Response></Response>`
	})
	a.AMI = "ami-0sample"
	for _, plugin := range []string{"/opt/sample/session-manager-plugin", ""} {
		sessionManagerPlugin = func() string { return plugin }
		rep, err := a.Permissions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var ssm AWSPerm
		for _, p := range rep.Perms {
			if p.ID == "ssm" {
				ssm = p
			}
		}
		switch {
		case plugin != "" && (!rep.UseSSM || ssm.Status != PermOK || !strings.Contains(ssm.Detail, "Lasagna will make it")):
			t.Fatalf("with the plugin: %+v %+v", rep.UseSSM, ssm)
		case plugin == "" && (rep.UseSSM || ssm.Status != PermWarn || !strings.Contains(ssm.Detail, "port 22")):
			t.Fatalf("without the plugin: %+v %+v", rep.UseSSM, ssm)
		}
	}
	if !strings.Contains(strings.Join(simulated, " "), "arn:aws:iam::123456789012:role/lasagna-ssm") {
		t.Fatalf("simulated on %v", simulated)
	}
}

// The suggested policy hands out only Lasagna's role, tags only while
// making, and opens sessions only to Lasagna's machines over ssh.
func TestAWSPolicy(t *testing.T) {
	var doc struct {
		Statement []struct {
			Action    []string
			Resource  any
			Condition map[string]map[string]any
		}
	}
	if err := json.Unmarshal([]byte(AWSPolicy()), &doc); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, s := range doc.Statement {
		for _, act := range s.Action {
			seen[act] = true
			res := fmt.Sprint(s.Resource)
			switch act {
			case "iam:PassRole", "iam:CreateRole", "iam:AttachRolePolicy":
				if res != "arn:aws:iam::*:role/lasagna-ssm" {
					t.Errorf("%s on %s", act, res)
				}
			case "ec2:CreateTags":
				if fmt.Sprint(s.Condition["StringEquals"]["ec2:CreateAction"]) != "[RunInstances ImportKeyPair CreateSecurityGroup]" {
					t.Errorf("CreateTags: %v", s.Condition)
				}
			case "ssm:StartSession":
				if !(res == "arn:aws:ssm:*::document/AWS-StartSSHSession" ||
					res == "arn:aws:ec2:*:*:instance/*" && s.Condition["StringEquals"]["ssm:resourceTag/lasagna"] == "1") {
					t.Errorf("StartSession on %s %v", res, s.Condition)
				}
			}
			if res == "*" && strings.HasPrefix(act, "iam:") && act != "iam:ListAccountAliases" && act != "iam:GetRole" && act != "iam:SimulatePrincipalPolicy" {
				t.Errorf("%s on every resource", act)
			}
		}
	}
	if !seen["iam:CreateInstanceProfile"] || !seen["iam:AddRoleToInstanceProfile"] || !seen["ssm:StartSession"] || seen["iam:ListInstanceProfiles"] {
		t.Fatalf("actions: %v", seen)
	}
}
