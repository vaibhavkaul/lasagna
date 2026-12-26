package cloud

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"

	"github.com/vaibhavkaul/lasagna/internal/hostkeys"
)

// AWS is the EC2 provider. It signs in through an AWS profile on this Mac
// (keys, SSO, an assumed role or a credential helper: the SDK's own chain
// handles each), so Lasagna keeps only the profile's name and the region,
// never an AWS secret. A machine is an EC2 instance on Debian 13 with a
// key pair of its own (the private half under KeyDir) and, unless it's
// reached through Session Manager, a security group of its own that lets
// in ssh from this Mac's public IP only.
type AWS struct {
	Profile string
	Region  string
	// SubnetID is where machines go; empty is a default subnet of the
	// default VPC.
	SubnetID string
	// AMI is the image; empty is the latest Debian 13 for Arch.
	AMI string
	// Arch is amd64 (the default) or arm64 (Graviton).
	Arch string
	// SSM reaches machines through Session Manager instead of an open
	// port 22. InstanceProfile is the instance profile that lets the
	// instance talk to Session Manager; empty looks for one with SSM in
	// its name.
	SSM             bool
	InstanceProfile string
	// SSHUser is the login on the image; empty is Debian's admin.
	SSHUser string
	// Tags go on everything Lasagna makes, next to its own (a company's
	// required tags).
	Tags map[string]string
	// KeyDir holds each machine's private key and the known hosts.
	KeyDir string

	// Config replaces the SDK's own (tests).
	Config *aws.Config
	// PublicIP is this Mac's public IPv4; nil asks checkip.amazonaws.com.
	PublicIP func(ctx context.Context) (string, error)
	// SSHProgram is the ssh Run uses; empty is /usr/bin/ssh.
	SSHProgram string

	mu      sync.Mutex
	cfg     *aws.Config
	cleanup sync.WaitGroup
}

// Tags Lasagna puts on what it makes for a machine, next to Label and
// LabelName.
const (
	awsTagSG   = "lasagna.sg"
	awsTagKey  = "lasagna.key"
	awsTagDisk = "lasagna.disk"
	awsTagSSM  = "lasagna.ssm"
	// awsTagHostKey marks a machine launched with a host key made on this
	// Mac and pinned before its first connection. One without it (made
	// by an older Lasagna) is pinned on first use instead.
	awsTagHostKey = "lasagna.hostkey"
	// awsRuleNote marks the ssh rule Lasagna adds, so a new IP replaces it.
	awsRuleNote = "lasagna: ssh from this Mac"
)

// AWSDefaultRegion is the region when neither the profile nor Lasagna
// names one.
const AWSDefaultRegion = "us-east-1"

func (a *AWS) Name() string { return "aws" }

// awsType is an instance type Lasagna picks from, with its on-demand
// Linux price in US dollars an hour in us-east-1. Prices are estimates
// (from AWS's price list in 2026) and vary by region.
type awsType struct {
	Name   string
	Arch   string
	VCPU   int
	MemGiB int
	Price  float64
}

var awsTypes = []awsType{
	{"t3.micro", "amd64", 2, 1, 0.0104}, {"t3.small", "amd64", 2, 2, 0.0208}, {"t3.medium", "amd64", 2, 4, 0.0416},
	{"t3.large", "amd64", 2, 8, 0.0832}, {"t3.xlarge", "amd64", 4, 16, 0.1664}, {"t3.2xlarge", "amd64", 8, 32, 0.3328},
	{"m7i.large", "amd64", 2, 8, 0.1008}, {"m7i.xlarge", "amd64", 4, 16, 0.2016}, {"m7i.2xlarge", "amd64", 8, 32, 0.4032},
	{"m7i.4xlarge", "amd64", 16, 64, 0.8064}, {"m7i.8xlarge", "amd64", 32, 128, 1.6128},
	{"m7i.12xlarge", "amd64", 48, 192, 2.4192}, {"m7i.16xlarge", "amd64", 64, 256, 3.2256},
	{"t4g.micro", "arm64", 2, 1, 0.0084}, {"t4g.small", "arm64", 2, 2, 0.0168}, {"t4g.medium", "arm64", 2, 4, 0.0336},
	{"t4g.large", "arm64", 2, 8, 0.0672}, {"t4g.xlarge", "arm64", 4, 16, 0.1344}, {"t4g.2xlarge", "arm64", 8, 32, 0.2688},
	{"m7g.large", "arm64", 2, 8, 0.0816}, {"m7g.xlarge", "arm64", 4, 16, 0.1632}, {"m7g.2xlarge", "arm64", 8, 32, 0.3264},
	{"m7g.4xlarge", "arm64", 16, 64, 0.6528}, {"m7g.8xlarge", "arm64", 32, 128, 1.3056},
	{"m7g.12xlarge", "arm64", 48, 192, 1.9584}, {"m7g.16xlarge", "arm64", 64, 256, 2.6112},
}

// gp3 storage, about $0.08 a GiB-month, by the hour. Billed stopped too.
const awsPerGiBDiskHour = 0.08 / 730

// AWSInstanceType is the cheapest type in Lasagna's table for arch with at
// least vcpu and memGiB, and its estimated price.
func AWSInstanceType(arch string, vcpu, memGiB int) (string, float64, bool) {
	if arch == "" {
		arch = "amd64"
	}
	best := awsType{}
	for _, t := range awsTypes {
		if t.Arch == arch && t.VCPU >= vcpu && t.MemGiB >= memGiB && (best.Name == "" || t.Price < best.Price) {
			best = t
		}
	}
	return best.Name, best.Price, best.Name != ""
}

func awsTypeByName(name string) (awsType, bool) {
	for _, t := range awsTypes {
		if t.Name == name {
			return t, true
		}
	}
	return awsType{}, false
}

// UnitPrices is a straight-line fit of the m7i family (general purpose,
// not burstable), for the app's estimate; Price uses the table.
func (a *AWS) UnitPrices() (float64, float64) { return 0.0252, 0.0063 }

func (a *AWS) DiskPrice() (float64, int) { return awsPerGiBDiskHour, 0 }

func (a *AWS) Price(vcpu, memoryGiB, diskGiB int) float64 {
	_, p, ok := AWSInstanceType(a.Arch, vcpu, memoryGiB)
	if !ok {
		perV, perM := a.UnitPrices()
		p = float64(vcpu)*perV + float64(memoryGiB)*perM
	}
	return p + float64(diskGiB)*awsPerGiBDiskHour
}

// AWSSignInError says an AWS profile needs a browser sign-in.
type AWSSignInError struct {
	Profile string
	Kind    string
	Err     error
}

func (e *AWSSignInError) Error() string {
	if e.Kind == AWSKindLogin {
		return fmt.Sprintf("sign in to %s again in Lasagna, or run aws login --profile %q", e.Profile, e.Profile)
	}
	return "sign in to " + e.Profile + " (its AWS sign-in has expired)"
}

func (e *AWSSignInError) Unwrap() error { return e.Err }

// awsErr turns a missing instance into ErrNotFound and an AWS browser
// sign-in failure into AWSSignInError.
func (a *AWS) awsErr(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if strings.Contains(msg, "SSO") && (strings.Contains(msg, "expired") || strings.Contains(msg, "cached SSO token") ||
		strings.Contains(msg, "InvalidGrant") || strings.Contains(msg, "refresh")) {
		return &AWSSignInError{Profile: a.Profile, Err: err}
	}
	// The SDK's login provider uses internal error types for these cached
	// token and refresh failures, so recognize its actionable messages.
	if (strings.Contains(msg, "load login token: token file not found, please reauthenticate") ||
		strings.Contains(msg, "load login token: cached login token is malformed, please reauthenticate") ||
		strings.Contains(msg, "validate login token:") ||
		strings.Contains(msg, "create oauth2 token: login session ") && strings.Contains(msg, ", please reauthenticate")) &&
		a.profileKind() == AWSKindLogin {
		return &AWSSignInError{Profile: a.Profile, Kind: AWSKindLogin, Err: err}
	}
	var ae smithy.APIError
	if errors.As(err, &ae) {
		code := ae.ErrorCode()
		switch {
		case strings.HasSuffix(code, ".NotFound") && strings.Contains(code, "InstanceID"):
			return fmt.Errorf("%w: AWS: %s", ErrNotFound, ae.ErrorMessage())
		case code == "ExpiredToken" || code == "ExpiredTokenException":
			kind := a.profileKind()
			if kind == AWSKindLogin || kind == AWSKindSSO || strings.Contains(msg, "SSO") {
				return &AWSSignInError{Profile: a.Profile, Kind: kind, Err: err}
			}
		}
		return &APIError{Status: 400, Message: fmt.Sprintf("AWS: %s [%s]", ae.ErrorMessage(), code)}
	}
	return err
}

func (a *AWS) profileKind() string {
	ps, _ := DefaultAWSFiles().Profiles(time.Now())
	for _, p := range ps {
		if p.Name == a.Profile {
			return p.Kind
		}
	}
	return ""
}

func (a *AWS) conf(ctx context.Context) (aws.Config, error) {
	if a.Config != nil {
		return *a.Config, nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cfg != nil {
		return *a.cfg, nil
	}
	var opts []func(*config.LoadOptions) error
	if a.Profile != "" {
		opts = append(opts, config.WithSharedConfigProfile(a.Profile))
	}
	if a.Region != "" {
		opts = append(opts, config.WithRegion(a.Region))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return aws.Config{}, fmt.Errorf("the AWS profile %q: %w", a.Profile, err)
	}
	if cfg.Region == "" {
		cfg.Region = AWSDefaultRegion
	}
	a.cfg = &cfg
	return cfg, nil
}

func (a *AWS) api(ctx context.Context) (awsAPI, error) {
	cfg, err := a.conf(ctx)
	if err != nil {
		return awsAPI{}, err
	}
	return awsAPI{cfg: cfg}, nil
}

// AWSIdentity is who a profile acts as. The account ID is shortened
// (1234…7890), as the app shows it.
type AWSIdentity struct {
	Account   string
	Alias     string
	Principal string
	Region    string
}

// Identity asks STS who the profile is, and IAM for the account's alias
// (a profile that may not read it still works).
func (a *AWS) Identity(ctx context.Context) (AWSIdentity, error) {
	cfg, err := a.conf(ctx)
	if err != nil {
		return AWSIdentity{}, a.awsErr(err)
	}
	out, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return AWSIdentity{}, a.awsErr(err)
	}
	id := AWSIdentity{Account: maskAccount(aws.ToString(out.Account)), Principal: principalName(aws.ToString(out.Arn)), Region: cfg.Region}
	var al struct {
		Aliases []string `xml:"ListAccountAliasesResult>AccountAliases>member"`
	}
	if err := (awsAPI{cfg: cfg}).iam(ctx, "ListAccountAliases", nil, &al); err == nil && len(al.Aliases) > 0 {
		id.Alias = al.Aliases[0]
	}
	return id, nil
}

func maskAccount(id string) string {
	if len(id) < 8 {
		return id
	}
	return id[:4] + "…" + id[len(id)-4:]
}

// principalName is the role or user an ARN names: an SSO role's
// permission set ("Admin" for AWSReservedSSO_Admin_0123abcd).
func principalName(arn string) string {
	parts := strings.Split(arn, ":")
	res := parts[len(parts)-1]
	segs := strings.Split(res, "/")
	name := res
	switch {
	case strings.HasPrefix(res, "assumed-role/") && len(segs) >= 2:
		name = segs[1]
	case len(segs) >= 2:
		name = segs[len(segs)-1]
	}
	if strings.HasPrefix(name, "AWSReservedSSO_") {
		name = strings.TrimPrefix(name, "AWSReservedSSO_")
		if i := strings.LastIndex(name, "_"); i > 0 {
			name = name[:i]
		}
	}
	return name
}

// Check proves the profile signs in, and says who it is.
func (a *AWS) Check(ctx context.Context) (Account, error) {
	id, err := a.Identity(ctx)
	if err != nil {
		return Account{}, err
	}
	name := id.Account
	if id.Alias != "" {
		name = id.Alias + " (" + id.Account + ")"
	}
	if id.Principal != "" {
		name += " as " + id.Principal
	}
	return Account{Name: name}, nil
}

// AWSSubnet and AWSVPC are where a machine can go.
type AWSSubnet struct {
	ID      string
	Name    string
	Zone    string
	CIDR    string
	Public  bool // gives instances a public IP
	Default bool
}

type AWSVPC struct {
	ID      string
	Name    string
	CIDR    string
	Default bool
	Subnets []AWSSubnet
}

// Networks lists the region's VPCs and their subnets.
func (a *AWS) Networks(ctx context.Context) ([]AWSVPC, error) {
	c, err := a.api(ctx)
	if err != nil {
		return nil, a.awsErr(err)
	}
	var vpcs struct {
		Vpcs []struct {
			VpcID     string   `xml:"vpcId"`
			CIDR      string   `xml:"cidrBlock"`
			IsDefault bool     `xml:"isDefault"`
			Tags      []ec2Tag `xml:"tagSet>item"`
		} `xml:"vpcSet>item"`
	}
	if err := c.ec2(ctx, "DescribeVpcs", nil, &vpcs); err != nil {
		return nil, a.awsErr(err)
	}
	subs, err := c.describeSubnets(ctx, ec2Params{})
	if err != nil {
		return nil, a.awsErr(err)
	}
	var out []AWSVPC
	for _, v := range vpcs.Vpcs {
		vpc := AWSVPC{ID: v.VpcID, Name: tagValue(v.Tags, "Name"), CIDR: v.CIDR, Default: v.IsDefault}
		for _, s := range subs {
			if s.VpcID == vpc.ID {
				vpc.Subnets = append(vpc.Subnets, AWSSubnet{ID: s.SubnetID, Name: tagValue(s.Tags, "Name"),
					Zone: s.Zone, CIDR: s.CIDR, Public: s.MapPublicIP, Default: s.DefaultForAz})
			}
		}
		sort.Slice(vpc.Subnets, func(i, j int) bool { return vpc.Subnets[i].Zone < vpc.Subnets[j].Zone })
		out = append(out, vpc)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Default && !out[j].Default })
	return out, nil
}

// subnet is the subnet a new machine goes in, and its VPC: SubnetID, or
// a default subnet of the default VPC in a zone that offers the type.
func (a *AWS) subnet(ctx context.Context, c awsAPI, instanceType string) (subnetID, vpcID string, err error) {
	if a.SubnetID != "" {
		p := ec2Params{}
		p.list("SubnetId", []string{a.SubnetID})
		subs, err := c.describeSubnets(ctx, p)
		if err != nil {
			return "", "", a.awsErr(err)
		}
		if len(subs) == 0 {
			return "", "", fmt.Errorf("AWS has no subnet %s in %s", a.SubnetID, c.cfg.Region)
		}
		return a.SubnetID, subs[0].VpcID, nil
	}
	p := ec2Params{}
	p.filters([]ec2Filter{{"default-for-az", []string{"true"}}})
	subs, err := c.describeSubnets(ctx, p)
	if err != nil {
		return "", "", a.awsErr(err)
	}
	if len(subs) == 0 {
		return "", "", errors.New("this region has no default VPC: pick a VPC and subnet")
	}
	zones := map[string]bool{}
	if instanceType != "" {
		op := ec2Params{}
		op.set("LocationType", "availability-zone")
		op.filters([]ec2Filter{{"instance-type", []string{instanceType}}})
		var off struct {
			Zones []string `xml:"instanceTypeOfferingSet>item>location"`
		}
		if err := c.ec2(ctx, "DescribeInstanceTypeOfferings", url.Values(op), &off); err == nil {
			for _, z := range off.Zones {
				zones[z] = true
			}
		}
	}
	sort.Slice(subs, func(i, j int) bool { return subs[i].Zone < subs[j].Zone })
	for _, s := range subs {
		if len(zones) == 0 || zones[s.Zone] {
			return s.SubnetID, s.VpcID, nil
		}
	}
	return "", "", fmt.Errorf("no default subnet offers %s", instanceType)
}

func (a *AWS) arch() string {
	if a.Arch == "arm64" {
		return "arm64"
	}
	return "amd64"
}

// AWSDebianParam is the public SSM parameter that names the latest Debian
// 13 AMI for an architecture.
func AWSDebianParam(arch string) string { return "/aws/service/debian/release/13/latest/" + arch }

// image is the AMI a new machine boots: AMI, or the latest Debian 13.
func (a *AWS) image(ctx context.Context) (string, error) {
	if a.AMI != "" {
		return a.AMI, nil
	}
	c, err := a.api(ctx)
	if err != nil {
		return "", a.awsErr(err)
	}
	var out struct {
		Parameter struct {
			Value string `json:"Value"`
		} `json:"Parameter"`
	}
	if err := c.ssm(ctx, "GetParameter", map[string]string{"Name": AWSDebianParam(a.arch())}, &out); err != nil {
		return "", fmt.Errorf("the latest Debian 13 image: %w", a.awsErr(err))
	}
	return out.Parameter.Value, nil
}

func (a *AWS) sshUser() string {
	if a.SSHUser != "" {
		return a.SSHUser
	}
	return "admin"
}

// tags are Lasagna's tags and the person's extra ones, as EC2 tags.
func (a *AWS) tags(extra map[string]string) []ec2Tag {
	all := map[string]string{}
	for k, v := range a.Tags {
		all[k] = v
	}
	for k, v := range extra {
		all[k] = v
	}
	all[Label] = "1"
	keys := make([]string, 0, len(all))
	for k := range all {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]ec2Tag, 0, len(keys))
	for _, k := range keys {
		out = append(out, ec2Tag{Key: k, Value: all[k]})
	}
	return out
}

func (a *AWS) publicIP(ctx context.Context) (string, error) {
	if a.PublicIP != nil {
		return a.PublicIP(ctx)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://checkip.amazonaws.com", nil)
	if err != nil {
		return "", err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return "", fmt.Errorf("finding this Mac's public IP: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	ip := net.ParseIP(strings.TrimSpace(string(b)))
	if ip == nil || ip.To4() == nil {
		return "", errors.New("finding this Mac's public IP: no IPv4 address in the answer")
	}
	return ip.String(), nil
}

func randomSuffix() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// knownHosts is where AWS machines' host keys are pinned, by instance ID.
func (a *AWS) knownHosts() string { return filepath.Join(a.KeyDir, "known_hosts") }

// keyPath is a machine's private key on this Mac.
func (a *AWS) keyPath(keyName string) string { return filepath.Join(a.KeyDir, filepath.Base(keyName)) }

// newKey makes an ed25519 key with ssh-keygen, private half 0600 in
// KeyDir, and returns the public half.
func (a *AWS) newKey(ctx context.Context, keyName string) ([]byte, error) {
	if a.KeyDir == "" {
		return nil, errors.New("no folder for machine keys")
	}
	if err := os.MkdirAll(a.KeyDir, 0o700); err != nil {
		return nil, err
	}
	path := a.keyPath(keyName)
	cmd := exec.CommandContext(ctx, "/usr/bin/ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", keyName, "-f", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("making the machine's ssh key: %v %s", err, strings.TrimSpace(string(out)))
	}
	pub, err := os.ReadFile(path + ".pub")
	_ = os.Remove(path + ".pub")
	if err != nil {
		return nil, err
	}
	return pub, os.Chmod(path, 0o600)
}

// Debian's sshd includes drop-ins before its packaged settings. Check the
// proposed configuration and the installed drop-in before reloading sshd.
const awsDebianDefaults = `(
  set -eu
  install -d -m 0755 /run/sshd /etc/ssh/sshd_config.d
  ssh_dropin=/etc/ssh/sshd_config.d/00-lasagna.conf
  tmp=$(mktemp -d /etc/ssh/sshd_config.d/.lasagna.XXXXXX)
  trap 'rm -rf "$tmp"' EXIT
  printf 'PermitRootLogin no\nX11Forwarding no\n' > "$tmp/defaults"
  cat "$tmp/defaults" /etc/ssh/sshd_config > "$tmp/sshd_config"

  ssh_defaults_ok() {
    /usr/sbin/sshd -t "$@" &&
      effective=$(/usr/sbin/sshd -T "$@") &&
      printf '%s\n' "$effective" | grep -qx 'permitrootlogin no' &&
      printf '%s\n' "$effective" | grep -qx 'x11forwarding no' &&
      printf '%s\n' "$effective" | grep -Eqx 'allowtcpforwarding (yes|all)' &&
      printf '%s\n' "$effective" | grep -qx 'disableforwarding no'
  }
  reload_ssh() {
    if systemctl is-active --quiet ssh.service; then
      systemctl reload ssh.service
    fi
  }

  if ! ssh_defaults_ok -f "$tmp/sshd_config"; then
    echo "Lasagna: proposed SSH defaults failed validation" >&2
    exit 1
  fi
  if [ -e "$ssh_dropin" ]; then cp -p "$ssh_dropin" "$tmp/previous"; fi
  chmod 0644 "$tmp/defaults"
  mv "$tmp/defaults" "$ssh_dropin"
  if ! ssh_defaults_ok || ! reload_ssh; then
    if [ -f "$tmp/previous" ]; then
      mv "$tmp/previous" "$ssh_dropin"
    else
      rm -f "$ssh_dropin"
    fi
    reload_ssh || true
    echo "Lasagna: restored SSH configuration after validation or reload failed" >&2
    exit 1
  fi
)
ssh_result=$?

(
  set -eu
  install -d -m 0755 /etc/systemd/resolved.conf.d
  printf '[Resolve]\nLLMNR=no\n' > /etc/systemd/resolved.conf.d/90-lasagna.conf
  if systemctl is-active --quiet systemd-resolved.service; then
    systemctl restart systemd-resolved.service
  fi
)
resolve_result=$?
if [ "$ssh_result" -ne 0 ] || [ "$resolve_result" -ne 0 ]; then result=1; fi
`

// userData is the first-boot setup EC2 hands cloud-init, as cloud-config
// (JSON, which YAML reads as it is). It carries the machine's host key,
// which cloud-init writes before sshd first starts, in place of any key
// the image would make, so the only key the box ever shows is the one
// Lasagna pinned on this Mac. Then a script runs as root: the Session
// Manager agent (Debian's image doesn't carry it) and Docker Engine, when
// asked. The stock Debian image also gets Lasagna's SSH and resolver
// defaults and an up-to-date sudo package.
//
// User data isn't secret. Anyone in the account allowed
// ec2:DescribeInstanceAttribute can read it, and so can anything on the
// box through the instance metadata service, for as long as the instance
// lives. That host key belongs to this one box only, and having it lets
// someone pose as the box to Lasagna only if they can also get between
// the Mac and it. EC2 lets user data change only while the instance is
// stopped, so Lasagna leaves it as it is.
func (a *AWS) userData(region string, docker bool, hostPrivate, hostPublic string) string {
	var b strings.Builder
	if a.SSM {
		arch := a.arch()
		fmt.Fprintf(&b, `if ! systemctl list-unit-files amazon-ssm-agent.service >/dev/null 2>&1 || ! systemctl cat amazon-ssm-agent >/dev/null 2>&1; then
  curl -fsSL -o /tmp/ssm.deb https://s3.%s.amazonaws.com/amazon-ssm-%s/latest/debian_%s/amazon-ssm-agent.deb
  dpkg -i /tmp/ssm.deb && systemctl enable --now amazon-ssm-agent
fi
`, region, region, arch)
	}
	if a.AMI == "" && a.SSHUser == "" {
		// Keep apt in cloud-init's existing Docker install path. Lasagna's
		// own package setup waits for cloud-init to finish before using apt.
		b.WriteString("result=$?\n")
		b.WriteString(awsDebianDefaults)
		packages := "sudo"
		if docker {
			packages += " docker.io"
		}
		fmt.Fprintf(&b, "(apt-get update -qq --error-on=any -o Acquire::Retries=3 && DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=600 install -y -qq %s", packages)
		if docker {
			fmt.Fprintf(&b, " && usermod -aG docker %s && systemctl enable --now docker", a.sshUser())
		}
		b.WriteString(") || result=1\nexit \"$result\"\n")
	} else if docker {
		fmt.Fprintf(&b, "apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq docker.io && usermod -aG docker %s && systemctl enable --now docker\n", a.sshUser())
	}
	cfg := map[string]any{
		"ssh_deletekeys":  true,
		"ssh_genkeytypes": []string{},
		"ssh_keys":        map[string]string{"ed25519_private": hostPrivate, "ed25519_public": hostPublic},
	}
	if b.Len() > 0 {
		cfg["runcmd"] = [][]string{{"sh", "-c", b.String()}}
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(cfg)
	return base64.StdEncoding.EncodeToString([]byte("#cloud-config\n" + out.String()))
}

// AWSSSMName is the IAM role and instance profile Lasagna makes for
// Session Manager when none is named: only EC2 may assume the role, and
// only AWS's AmazonSSMManagedInstanceCore policy is attached to it.
const AWSSSMName = "lasagna-ssm"

// awsPartition is the ARN partition for region.
func awsPartition(region string) string {
	switch {
	case strings.HasPrefix(region, "cn-"):
		return "aws-cn"
	case strings.HasPrefix(region, "us-gov-"):
		return "aws-us-gov"
	}
	return "aws"
}

func awsSSMCorePolicy(region string) string {
	return "arn:" + awsPartition(region) + ":iam::aws:policy/AmazonSSMManagedInstanceCore"
}

func isAWSCode(err error, code string) bool {
	var ae smithy.APIError
	return errors.As(err, &ae) && ae.ErrorCode() == code
}

// ssmProfile says whether Lasagna's own instance profile is there, and
// whether it holds a role.
func (a *AWS) ssmProfile(ctx context.Context, c awsAPI) (exists, hasRole bool, err error) {
	var out struct {
		Roles []string `xml:"GetInstanceProfileResult>InstanceProfile>Roles>member>RoleName"`
	}
	err = c.iam(ctx, "GetInstanceProfile", url.Values{"InstanceProfileName": {AWSSSMName}}, &out)
	if isAWSCode(err, "NoSuchEntity") {
		return false, false, nil
	}
	if err != nil {
		return false, false, a.awsErr(err)
	}
	return true, len(out.Roles) > 0, nil
}

// instanceProfile is the instance profile a Session Manager machine runs
// with: InstanceProfile when one is named, or Lasagna's own, made here if
// it's missing. made says it was just made: IAM takes a few seconds before
// EC2 accepts a new profile.
func (a *AWS) instanceProfile(ctx context.Context, c awsAPI) (name string, made bool, err error) {
	if a.InstanceProfile != "" {
		return a.InstanceProfile, false, nil
	}
	exists, hasRole, err := a.ssmProfile(ctx, c)
	if err != nil {
		return "", false, err
	}
	if exists && hasRole {
		return AWSSSMName, false, nil
	}
	trust := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"Service":"ec2.amazonaws.com"},"Action":"sts:AssumeRole"}]}`
	type step struct {
		action string
		params url.Values
	}
	steps := []step{
		{"CreateRole", url.Values{"RoleName": {AWSSSMName}, "AssumeRolePolicyDocument": {trust},
			"Description": {"Lasagna machines: Session Manager only"}}},
		{"AttachRolePolicy", url.Values{"RoleName": {AWSSSMName}, "PolicyArn": {awsSSMCorePolicy(c.cfg.Region)}}},
	}
	if !exists {
		steps = append(steps, step{"CreateInstanceProfile", url.Values{"InstanceProfileName": {AWSSSMName}}})
	}
	steps = append(steps, step{"AddRoleToInstanceProfile", url.Values{"InstanceProfileName": {AWSSSMName}, "RoleName": {AWSSSMName}}})
	for _, st := range steps {
		if err := c.iam(ctx, st.action, st.params, nil); err != nil && !isAWSCode(err, "EntityAlreadyExists") {
			return "", false, fmt.Errorf("making the %s role for Session Manager: %w", AWSSSMName, a.awsErr(err))
		}
	}
	return AWSSSMName, true, nil
}

// awsProfileWait and awsProfileTries bound RunInstances' retries while a
// new instance profile reaches EC2.
var (
	awsProfileWait  = 5 * time.Second
	awsProfileTries = 12
)

// profileNotReady is EC2 not seeing an instance profile yet.
func profileNotReady(err error) bool {
	var ae smithy.APIError
	return errors.As(err, &ae) && ae.ErrorCode() == "InvalidParameterValue" &&
		strings.Contains(strings.ToLower(ae.ErrorMessage()), "iaminstanceprofile")
}

// runParams are RunInstances' parameters for a machine of type itype from
// ami in subnetID.
type runParams struct {
	AMI, Type, Subnet, KeyName, RootDevice, Profile, UserData string
	Groups                                                    []string
	PublicIP                                                  bool
	DiskGiB                                                   int
	Tags                                                      []ec2TagSpec
	DryRun                                                    bool
	// Plain puts the subnet on the request, not on a network interface
	// (the permission check's dry runs).
	Plain bool
}

func (r runParams) params() url.Values {
	p := ec2Params{}
	p.set("ImageId", r.AMI)
	p.set("InstanceType", r.Type)
	p.set("MinCount", "1")
	p.set("MaxCount", "1")
	if r.Plain {
		p.set("SubnetId", r.Subnet)
	} else {
		p.set("NetworkInterface.1.DeviceIndex", "0")
		p.set("NetworkInterface.1.SubnetId", r.Subnet)
		p.set("NetworkInterface.1.DeleteOnTermination", "true")
		p.list("NetworkInterface.1.SecurityGroupId", r.Groups)
		if r.PublicIP {
			p.set("NetworkInterface.1.AssociatePublicIpAddress", "true")
		}
	}
	if r.KeyName != "" {
		p.set("KeyName", r.KeyName)
	}
	if r.RootDevice != "" {
		p.set("BlockDeviceMapping.1.DeviceName", r.RootDevice)
		p.set("BlockDeviceMapping.1.Ebs.VolumeSize", strconv.Itoa(r.DiskGiB))
		p.set("BlockDeviceMapping.1.Ebs.VolumeType", "gp3")
		p.set("BlockDeviceMapping.1.Ebs.DeleteOnTermination", "true")
		// With the account's default EBS key (aws/ebs) unless the account
		// sets its own default.
		p.set("BlockDeviceMapping.1.Ebs.Encrypted", "true")
	}
	if !r.Plain {
		// IMDSv2 only, and one hop: a container on the box (one more hop)
		// can't reach the metadata service or the instance's role.
		p.set("MetadataOptions.HttpEndpoint", "enabled")
		p.set("MetadataOptions.HttpTokens", "required")
		p.set("MetadataOptions.HttpPutResponseHopLimit", "1")
	}
	if r.Profile != "" {
		p.set("IamInstanceProfile.Name", r.Profile)
	}
	if r.UserData != "" {
		p.set("UserData", r.UserData)
	}
	p.tagSpecs(r.Tags)
	p.dryRun(r.DryRun)
	return url.Values(p)
}

// Create makes the machine: its key pair, its security group (ssh from
// this Mac's IP only, or nothing in at all with Session Manager, whose
// instance profile it makes first when it must), then the instance, all
// tagged. If a step fails, what was made before it is removed.
// It returns once EC2 accepts the instance; Get follows it from there.
func (a *AWS) Create(ctx context.Context, spec Spec) (Machine, error) {
	if spec.VCPU < 1 || spec.MemoryGiB < 1 {
		return Machine{}, errors.New("a machine needs at least 1 vCPU and 1 GiB of memory")
	}
	if spec.Name == "" || !ValidName(spec.Name) {
		return Machine{}, errors.New("a machine needs a name of lowercase letters, digits and hyphens")
	}
	itype, _, ok := AWSInstanceType(a.arch(), spec.VCPU, spec.MemoryGiB)
	if !ok {
		return Machine{}, fmt.Errorf("Lasagna has no %s instance type with %d vCPU and %d GiB", a.arch(), spec.VCPU, spec.MemoryGiB)
	}
	disk := spec.DiskGiB
	if disk == 0 {
		disk = DefaultDiskGiB
	}
	c, err := a.api(ctx)
	if err != nil {
		return Machine{}, a.awsErr(err)
	}
	ami, err := a.image(ctx)
	if err != nil {
		return Machine{}, err
	}
	ip := ec2Params{}
	ip.list("ImageId", []string{ami})
	var img struct {
		Images []struct {
			RootDeviceName string `xml:"rootDeviceName"`
		} `xml:"imagesSet>item"`
	}
	if err := c.ec2(ctx, "DescribeImages", url.Values(ip), &img); err != nil {
		return Machine{}, a.awsErr(err)
	}
	if len(img.Images) == 0 {
		return Machine{}, fmt.Errorf("AWS has no image %s here", ami)
	}
	rootDev := img.Images[0].RootDeviceName
	subnetID, vpcID, err := a.subnet(ctx, c, itype)
	if err != nil {
		return Machine{}, err
	}
	var profile string
	var madeProfile bool
	if a.SSM {
		if profile, madeProfile, err = a.instanceProfile(ctx, c); err != nil {
			return Machine{}, err
		}
	}

	base := "lasagna-" + spec.Name + "-" + randomSuffix()
	own := map[string]string{LabelName: spec.Name, "Name": spec.Name}
	var undo []func()
	rollback := func() {
		for i := len(undo) - 1; i >= 0; i-- {
			undo[i]()
		}
	}
	later := func(action string, p ec2Params) func() {
		return func() {
			bg, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			_ = c.ec2(bg, action, url.Values(p), nil)
		}
	}

	pub, err := a.newKey(ctx, base)
	if err != nil {
		return Machine{}, err
	}
	// The box's host key, made here so it's known before the first
	// connection; the private half goes only into the user data.
	hostPrivate, hostPublic, err := hostkeys.Generate(base)
	if err != nil {
		_ = os.Remove(a.keyPath(base))
		return Machine{}, err
	}
	undo = append(undo, func() { _ = os.Remove(a.keyPath(base)) })
	kp := ec2Params{}
	kp.set("KeyName", base)
	kp.set("PublicKeyMaterial", base64.StdEncoding.EncodeToString(pub))
	kp.tagSpecs([]ec2TagSpec{{"key-pair", a.tags(own)}})
	if err := c.ec2(ctx, "ImportKeyPair", url.Values(kp), nil); err != nil {
		rollback()
		return Machine{}, a.awsErr(err)
	}
	undo = append(undo, later("DeleteKeyPair", ec2Params{"KeyName": {base}}))

	// A security group of its own: with Session Manager it lets nothing
	// in; otherwise it lets in ssh from this Mac's public IP only.
	myIP := ""
	if !a.SSM {
		if myIP, err = a.publicIP(ctx); err != nil {
			rollback()
			return Machine{}, err
		}
	}
	gp := ec2Params{}
	gp.set("GroupName", base)
	if a.SSM {
		gp.set("GroupDescription", "Lasagna machine "+spec.Name+": no inbound, reached through Session Manager")
	} else {
		gp.set("GroupDescription", "Lasagna machine "+spec.Name+": ssh from this Mac only")
	}
	gp.set("VpcId", vpcID)
	gp.tagSpecs([]ec2TagSpec{{"security-group", a.tags(own)}})
	var sg struct {
		GroupID string `xml:"groupId"`
	}
	if err := c.ec2(ctx, "CreateSecurityGroup", url.Values(gp), &sg); err != nil {
		rollback()
		return Machine{}, a.awsErr(err)
	}
	sgID := sg.GroupID
	undo = append(undo, later("DeleteSecurityGroup", ec2Params{"GroupId": {sgID}}))
	if !a.SSM {
		if err := a.allowSSH(ctx, c, sgID, myIP); err != nil {
			rollback()
			return Machine{}, a.awsErr(err)
		}
	}
	groups := []string{sgID}

	instTags := map[string]string{awsTagKey: base, awsTagDisk: strconv.Itoa(disk), awsTagHostKey: "1"}
	for k, v := range own {
		instTags[k] = v
	}
	for k, v := range spec.Labels {
		instTags[k] = v
	}
	instTags[awsTagSG] = sgID
	if a.SSM {
		instTags[awsTagSSM] = "1"
	}
	// With Session Manager the subnet decides on a public IP: in a default
	// VPC it's the box's only way out to Session Manager, and the group
	// lets nothing in through it.
	rp := runParams{AMI: ami, Type: itype, Subnet: subnetID, KeyName: base, RootDevice: rootDev, Profile: profile,
		Groups: groups, PublicIP: !a.SSM, DiskGiB: disk, UserData: a.userData(c.cfg.Region, spec.Docker, hostPrivate, hostPublic),
		Tags: []ec2TagSpec{{"instance", a.tags(instTags)}, {"volume", a.tags(own)}}}
	var out struct {
		Instances []ec2Instance `xml:"instancesSet>item"`
	}
	for try := 1; ; try++ {
		err = c.ec2(ctx, "RunInstances", rp.params(), &out)
		if err == nil || !madeProfile || !profileNotReady(err) || try >= awsProfileTries {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(awsProfileWait):
		}
	}
	if err != nil {
		rollback()
		return Machine{}, a.awsErr(err)
	}
	if len(out.Instances) == 0 {
		rollback()
		return Machine{}, errors.New("AWS accepted the machine but returned no instance")
	}
	m := a.machine(out.Instances[0])
	// Pinned under the instance ID (the HostKeyAlias every login uses)
	// before anything connects. Without the pin no connection would be
	// trusted, so the machine goes.
	if err := hostkeys.Pin(a.knownHosts(), m.ID, hostPublic); err != nil {
		_ = c.instanceAction(context.Background(), "TerminateInstances", false, m.ID)
		a.cleanup.Add(1)
		go func() {
			defer a.cleanup.Done()
			_ = a.deleteGroupWhenFree(c, m.ID, sgID)
		}()
		_ = os.Remove(a.keyPath(base))
		later("DeleteKeyPair", ec2Params{"KeyName": {base}})()
		return Machine{}, fmt.Errorf("pinning the machine's host key: %w", err)
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now()
	}
	return m, nil
}

// allowSSH lets ip in on port 22.
func (a *AWS) allowSSH(ctx context.Context, c awsAPI, sgID, ip string) error {
	p := ec2Params{}
	p.set("GroupId", sgID)
	p.sshRule("IpPermissions.1", []ec2IPRange{{CidrIP: ip + "/32", Description: awsRuleNote}})
	return c.ec2(ctx, "AuthorizeSecurityGroupIngress", url.Values(p), nil)
}

// refreshSSHRule makes the machine's ssh rule match this Mac's public IP
// now: it adds the new one and drops Lasagna's older ones.
func (a *AWS) refreshSSHRule(ctx context.Context, c awsAPI, sgID string) error {
	ip, err := a.publicIP(ctx)
	if err != nil {
		return err
	}
	gp := ec2Params{}
	gp.list("GroupId", []string{sgID})
	groups, err := c.describeSecurityGroups(ctx, gp)
	if err != nil {
		return a.awsErr(err)
	}
	if len(groups) == 0 {
		return fmt.Errorf("the machine's security group %s is gone", sgID)
	}
	want, have := ip+"/32", false
	var stale []ec2IPRange
	for _, p := range groups[0].IPPerms {
		if p.FromPort != 22 {
			continue
		}
		for _, r := range p.IPRanges {
			switch {
			case r.CidrIP == want:
				have = true
			case r.Description == awsRuleNote:
				stale = append(stale, ec2IPRange{CidrIP: r.CidrIP})
			}
		}
	}
	if !have {
		if err := a.allowSSH(ctx, c, sgID, ip); err != nil {
			return a.awsErr(err)
		}
	}
	if len(stale) > 0 {
		p := ec2Params{}
		p.set("GroupId", sgID)
		p.sshRule("IpPermissions.1", stale)
		if err := c.ec2(ctx, "RevokeSecurityGroupIngress", url.Values(p), nil); err != nil {
			return a.awsErr(err)
		}
	}
	return nil
}

// awsState maps an EC2 instance state to Lasagna's states.
func awsState(s string) string {
	switch s {
	case "pending":
		return Starting
	case "running":
		return Running
	case "stopping":
		return Stopping
	case "stopped":
		return Stopped
	case "shutting-down":
		return Deleting
	case "terminated":
		return Gone
	}
	return s
}

func (a *AWS) machine(in ec2Instance) Machine {
	labels := map[string]string{}
	for _, t := range in.Tags {
		labels[t.Key] = t.Value
	}
	m := Machine{ID: in.InstanceID, Name: labels[LabelName], Labels: labels, State: awsState(in.State)}
	if t, ok := awsTypeByName(in.InstanceType); ok {
		m.VCPU, m.MemoryGiB = t.VCPU, t.MemGiB
	} else {
		m.VCPU = in.CoreCount * in.ThreadsPerCore
	}
	m.DiskGiB, _ = strconv.Atoi(labels[awsTagDisk])
	for _, b := range in.BlockDevices {
		if b.DeviceName == in.RootDeviceName && !b.AttachTime.IsZero() {
			m.CreatedAt = b.AttachTime
		}
	}
	if m.State == Running && !in.LaunchTime.IsZero() {
		m.StartedAt = in.LaunchTime
		if m.CreatedAt.IsZero() {
			m.CreatedAt = in.LaunchTime
		}
	}
	if m.State != Running && m.State != Starting {
		if code := in.StateReason.Code; code != "" && !strings.Contains(code, "UserInitiated") {
			m.Error = in.StateReason.Message
		}
	}
	return m
}

func (a *AWS) instance(ctx context.Context, c awsAPI, id string) (ec2Instance, error) {
	p := ec2Params{}
	p.list("InstanceId", []string{id})
	list, err := c.describeInstances(ctx, p)
	if err != nil {
		return ec2Instance{}, a.awsErr(err)
	}
	if len(list) == 0 {
		return ec2Instance{}, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	if tagValue(list[0].Tags, Label) != "1" {
		return ec2Instance{}, fmt.Errorf("%w: %s isn't a Lasagna machine", ErrNotFound, id)
	}
	return list[0], nil
}

func (a *AWS) Get(ctx context.Context, id string) (Machine, error) {
	c, err := a.api(ctx)
	if err != nil {
		return Machine{}, a.awsErr(err)
	}
	in, err := a.instance(ctx, c, id)
	if err != nil {
		return Machine{}, err
	}
	// EC2 lists a terminated instance for a while; to Lasagna it's gone.
	if in.State == "terminated" {
		return Machine{}, fmt.Errorf("%w: %s was deleted", ErrNotFound, id)
	}
	return a.machine(in), nil
}

// List is every instance tagged lasagna=1 that isn't terminated.
func (a *AWS) List(ctx context.Context) ([]Machine, error) {
	c, err := a.api(ctx)
	if err != nil {
		return nil, a.awsErr(err)
	}
	p := ec2Params{}
	p.filters([]ec2Filter{
		{"tag:" + Label, []string{"1"}},
		{"instance-state-name", []string{"pending", "running", "stopping", "stopped", "shutting-down"}},
	})
	list, err := c.describeInstances(ctx, p)
	if err != nil {
		return nil, a.awsErr(err)
	}
	var out []Machine
	for _, in := range list {
		out = append(out, a.machine(in))
	}
	return out, nil
}

// Start lets this Mac's current IP in (it may have changed since the
// machine was made), then starts the instance.
func (a *AWS) Start(ctx context.Context, id string) error {
	c, err := a.api(ctx)
	if err != nil {
		return a.awsErr(err)
	}
	in, err := a.instance(ctx, c, id)
	if err != nil {
		return err
	}
	if sg := tagValue(in.Tags, awsTagSG); sg != "" && tagValue(in.Tags, awsTagSSM) != "1" {
		if err := a.refreshSSHRule(ctx, c, sg); err != nil {
			return err
		}
	}
	return a.awsErr(c.instanceAction(ctx, "StartInstances", false, id))
}

func (a *AWS) Stop(ctx context.Context, id string) error {
	c, err := a.api(ctx)
	if err != nil {
		return a.awsErr(err)
	}
	if _, err := a.instance(ctx, c, id); err != nil {
		return err
	}
	return a.awsErr(c.instanceAction(ctx, "StopInstances", false, id))
}

// Delete terminates the instance and removes its key pair, private key
// and pinned host key, then, once the instance is gone (it holds the
// group until then), its security group, in the background.
func (a *AWS) Delete(ctx context.Context, id string) error {
	c, err := a.api(ctx)
	if err != nil {
		return a.awsErr(err)
	}
	in, err := a.instance(ctx, c, id)
	if err != nil {
		return err
	}
	if err := c.instanceAction(ctx, "TerminateInstances", false, id); err != nil {
		return a.awsErr(err)
	}
	// The instance is gone either way, so the group's cleanup starts and
	// the private key goes even when AWS keeps the key pair.
	if sg := tagValue(in.Tags, awsTagSG); sg != "" {
		a.cleanup.Add(1)
		go func() {
			defer a.cleanup.Done()
			_ = a.deleteGroupWhenFree(c, id, sg)
		}()
	}
	var errs []error
	if err := hostkeys.Remove(a.knownHosts(), id); err != nil {
		errs = append(errs, err)
	}
	if key := tagValue(in.Tags, awsTagKey); key != "" {
		if err := c.ec2(ctx, "DeleteKeyPair", url.Values{"KeyName": {key}}, nil); err != nil {
			errs = append(errs, a.awsErr(err))
		}
		if err := os.Remove(a.keyPath(key)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// WaitCleanup waits for Delete's background work (security groups).
func (a *AWS) WaitCleanup() { a.cleanup.Wait() }

// waitTerminated waits until every instance in ids is terminated.
func waitTerminated(ctx context.Context, c awsAPI, ids []string) error {
	for {
		p := ec2Params{}
		p.list("InstanceId", ids)
		list, err := c.describeInstances(ctx, p)
		done := err == nil
		for _, in := range list {
			if in.State != "terminated" {
				done = false
			}
		}
		if done {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
}

// deleteGroupWhenFree waits for the instance to be terminated, then
// deletes its security group.
func (a *AWS) deleteGroupWhenFree(c awsAPI, id, sgID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	wctx, wcancel := context.WithTimeout(ctx, 14*time.Minute)
	_ = waitTerminated(wctx, c, []string{id})
	wcancel()
	var err error
	for i := 0; i < 10; i++ {
		err = c.ec2(ctx, "DeleteSecurityGroup", url.Values{"GroupId": {sgID}}, nil)
		var ae smithy.APIError
		if err == nil || (errors.As(err, &ae) && ae.ErrorCode() == "InvalidGroup.NotFound") {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(10 * time.Second):
		}
	}
	return err
}

// SSH is the machine's login: its public IP with its own key, or, through
// Session Manager, its instance ID with a ProxyCommand. The ssh rule is
// brought up to date with this Mac's IP first. EC2's sshd allows ssh -R.
func (a *AWS) SSH(ctx context.Context, id string) (SSHLogin, error) {
	c, err := a.api(ctx)
	if err != nil {
		return SSHLogin{}, a.awsErr(err)
	}
	in, err := a.instance(ctx, c, id)
	if err != nil {
		return SSHLogin{}, err
	}
	if in.State != "running" {
		return SSHLogin{}, fmt.Errorf("%s isn't running", id)
	}
	key := a.keyPath(tagValue(in.Tags, awsTagKey))
	if _, err := os.Stat(key); err != nil {
		return SSHLogin{}, fmt.Errorf("this machine's ssh key isn't on this Mac (%s)", key)
	}
	login := SSHLogin{Port: 22, User: a.sshUser(), IdentityFile: key, ReverseForward: true,
		HostKeyAlias: id, KnownHostsFile: a.knownHosts(), PinOnFirstUse: tagValue(in.Tags, awsTagHostKey) != "1",
		// Nothing expires; an hour makes the daemon look again, for a new IP.
		Expires: time.Now().Add(time.Hour)}
	if tagValue(in.Tags, awsTagSSM) == "1" {
		login.Host = id
		login.ProxyCommand = a.ssmProxyCommand(c.cfg.Region)
		return login, nil
	}
	if sg := tagValue(in.Tags, awsTagSG); sg != "" {
		if err := a.refreshSSHRule(ctx, c, sg); err != nil {
			return SSHLogin{}, err
		}
	}
	login.Host = in.PublicIP
	if login.Host == "" {
		return SSHLogin{}, fmt.Errorf("%s has no public IP: use Session Manager for a private subnet", id)
	}
	return login, nil
}

func (a *AWS) ssmProxyCommand(region string) string {
	cmd := "aws ssm start-session --target %h --document-name AWS-StartSSHSession --parameters portNumber=%p"
	if a.Profile != "" {
		cmd += " --profile " + a.Profile
	}
	return cmd + " --region " + region
}

// SSHArgs are ssh's options for a login, before the command: its key,
// proxy, the known-hosts file and host key alias SSH gives it (EC2 reuses
// IPs), and keep-alives.
func (a *AWS) SSHArgs(id string, l SSHLogin) []string {
	args := []string{"-p", strconv.Itoa(l.Port), "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes",
		"-o", "StrictHostKeyChecking=" + hostkeys.Strict(l.KnownHostsFile, l.HostKeyAlias, l.PinOnFirstUse),
		"-o", "UserKnownHostsFile=" + l.KnownHostsFile, "-o", "GlobalKnownHostsFile=none",
		"-o", "HostKeyAlias=" + l.HostKeyAlias, "-o", "ConnectTimeout=15", "-o", "ServerAliveInterval=30", "-o", "LogLevel=ERROR"}
	if l.IdentityFile != "" {
		args = append(args, "-i", l.IdentityFile)
	}
	if l.ProxyCommand != "" {
		args = append(args, "-o", "ProxyCommand="+l.ProxyCommand)
	}
	return append(args, l.User+"@"+l.Host)
}

// awsConnectWait bounds Run's retries while a new machine's sshd comes up.
var awsConnectWait = 3 * time.Minute

// Run runs a command over ssh and waits for it. While the machine is
// still booting (ssh can't connect, exit 255) it tries again.
func (a *AWS) Run(ctx context.Context, id, command string, timeout time.Duration) (Result, error) {
	login, err := a.SSH(ctx, id)
	if err != nil {
		return Result{}, err
	}
	prog := a.SSHProgram
	if prog == "" {
		prog = "/usr/bin/ssh"
	}
	deadline := time.Now().Add(awsConnectWait)
	for {
		rctx, cancel := context.WithTimeout(ctx, timeout)
		cmd := exec.CommandContext(rctx, prog, append(a.SSHArgs(id, login), command)...)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		ctxErr := rctx.Err()
		cancel()
		if err != nil && ctxErr != nil {
			return Result{}, fmt.Errorf("ssh to %s: %w: %s", id, ctxErr, strings.TrimSpace(out.String()))
		}
		code := 0
		if err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				return Result{}, err
			}
			code = ee.ExitCode()
		}
		if code == 255 && time.Now().Before(deadline) && ctx.Err() == nil && sshNotUp(out.String()) {
			time.Sleep(5 * time.Second)
			continue
		}
		if code == 255 {
			if hk := hostkeys.Check(out.String()); hk != nil {
				return Result{}, fmt.Errorf("ssh to %s: %w", id, hk)
			}
			return Result{}, fmt.Errorf("ssh to %s: %s", id, strings.TrimSpace(out.String()))
		}
		return Result{ExitCode: code, Output: out.String()}, nil
	}
}

func sshNotUp(out string) bool {
	for _, s := range []string{"Connection refused", "timed out", "No route to host", "Connection closed", "Connection reset", "kex_exchange_identification", "Permission denied"} {
		if strings.Contains(out, s) {
			return true
		}
	}
	return false
}

// KeepAlive does nothing: EC2 has no idle stop. The daemon's own idle
// rule stops the machine.
func (a *AWS) KeepAlive(ctx context.Context, id string) error { return nil }
