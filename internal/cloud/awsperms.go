package cloud

import (
	"cmp"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"
)

// Permission check outcomes.
const (
	PermOK      = "ok"
	PermBlocked = "blocked"
	PermWarn    = "warn"
)

// AWSPerm is one thing the permission check tried, and what it found.
type AWSPerm struct {
	ID     string
	Title  string
	Status string
	Detail string
}

// AWSPermReport is the permission check: each step, the tags the account
// seems to require, and the IAM policy for an admin to grant.
type AWSPermReport struct {
	Perms        []AWSPerm
	RequiredTags []string
	Policy       string
	// UseSSM says Session Manager can work, so new machines use it (no
	// open port); without it they fall back to port 22 from this Mac.
	UseSSM bool
}

// AWSPolicy is the IAM policy for exactly what Lasagna does: making,
// starting, stopping and deleting its machines (only those tagged
// lasagna=1 once made), their key pairs and security groups, reading the
// Debian image, and Session Manager. Tags can be added only while
// creating; Session Manager reaches only Lasagna's machines, over ssh;
// the only role that can be handed to an instance is lasagna-ssm, which
// Lasagna may make with only AmazonSSMManagedInstanceCore attached. A
// named instance profile's role needs its own iam:PassRole.
func AWSPolicy() string {
	type stmt struct {
		Sid       string         `json:"Sid"`
		Effect    string         `json:"Effect"`
		Action    []string       `json:"Action"`
		Resource  any            `json:"Resource"`
		Condition map[string]any `json:"Condition,omitempty"`
	}
	role := "arn:aws:iam::*:role/" + AWSSSMName
	profile := "arn:aws:iam::*:instance-profile/" + AWSSSMName
	doc := struct {
		Version   string `json:"Version"`
		Statement []stmt `json:"Statement"`
	}{"2012-10-17", []stmt{
		{Sid: "LasagnaRead", Effect: "Allow", Resource: "*", Action: []string{
			"ec2:DescribeInstances", "ec2:DescribeImages", "ec2:DescribeVpcs", "ec2:DescribeSubnets",
			"ec2:DescribeSecurityGroups", "ec2:DescribeInstanceTypeOfferings", "ec2:DescribeKeyPairs",
			"ssm:DescribeInstanceInformation", "iam:ListAccountAliases",
			"iam:GetRole", "iam:SimulatePrincipalPolicy", "sts:GetCallerIdentity", "sts:DecodeAuthorizationMessage"}},
		{Sid: "LasagnaDebianImage", Effect: "Allow", Action: []string{"ssm:GetParameter"},
			Resource: "arn:aws:ssm:*::parameter/aws/service/debian/*"},
		{Sid: "LasagnaMake", Effect: "Allow", Resource: "*", Action: []string{
			"ec2:RunInstances", "ec2:ImportKeyPair", "ec2:CreateSecurityGroup"}},
		{Sid: "LasagnaTagWhileMaking", Effect: "Allow", Resource: "*", Action: []string{"ec2:CreateTags"},
			Condition: map[string]any{"StringEquals": map[string][]string{"ec2:CreateAction": {"RunInstances", "ImportKeyPair", "CreateSecurityGroup"}}}},
		{Sid: "LasagnaOwnMachines", Effect: "Allow", Resource: "*", Action: []string{
			"ec2:StartInstances", "ec2:StopInstances", "ec2:TerminateInstances", "ec2:DeleteKeyPair",
			"ec2:DeleteSecurityGroup", "ec2:AuthorizeSecurityGroupIngress", "ec2:RevokeSecurityGroupIngress"},
			Condition: map[string]any{"StringEquals": map[string]string{"aws:ResourceTag/" + Label: "1"}}},
		{Sid: "LasagnaSessionsToOwnMachines", Effect: "Allow", Action: []string{"ssm:StartSession"},
			Resource:  "arn:aws:ec2:*:*:instance/*",
			Condition: map[string]any{"StringEquals": map[string]string{"ssm:resourceTag/" + Label: "1"}}},
		{Sid: "LasagnaSessionsOverSSH", Effect: "Allow", Action: []string{"ssm:StartSession"},
			Resource: "arn:aws:ssm:*::document/AWS-StartSSHSession"},
		{Sid: "LasagnaEndOwnSessions", Effect: "Allow", Action: []string{"ssm:TerminateSession", "ssm:ResumeSession"},
			Resource: "arn:aws:ssm:*:*:session/${aws:userid}-*"},
		{Sid: "LasagnaPassSessionManagerRole", Effect: "Allow", Action: []string{"iam:PassRole"}, Resource: role,
			Condition: map[string]any{"StringEquals": map[string]string{"iam:PassedToService": "ec2.amazonaws.com"}}},
		{Sid: "LasagnaMakeSessionManagerRole", Effect: "Allow", Action: []string{"iam:CreateRole"}, Resource: role},
		{Sid: "LasagnaSessionManagerRolePolicy", Effect: "Allow", Action: []string{"iam:AttachRolePolicy"}, Resource: role,
			Condition: map[string]any{"ArnEquals": map[string]string{"iam:PolicyARN": "arn:aws:iam::aws:policy/AmazonSSMManagedInstanceCore"}}},
		{Sid: "LasagnaSessionManagerProfile", Effect: "Allow", Resource: profile, Action: []string{
			"iam:GetInstanceProfile", "iam:CreateInstanceProfile", "iam:AddRoleToInstanceProfile"}},
	}}
	b, _ := json.MarshalIndent(doc, "", "  ")
	return string(b)
}

// dryRun reads a DryRun call's answer: allowed, refused (with AWS's
// message), or another error.
func dryRun(err error) (allowed bool, refusal string, other error) {
	var ae smithy.APIError
	if errors.As(err, &ae) {
		switch ae.ErrorCode() {
		case "DryRunOperation":
			return true, "", nil
		case "UnauthorizedOperation", "AccessDenied", "AccessDeniedException", "TagPolicyViolation":
			return false, ae.ErrorMessage(), nil
		}
	}
	if err == nil {
		return true, "", nil
	}
	return false, "", err
}

var (
	encodedMsg   = regexp.MustCompile(`Encoded authorization failure message: ([A-Za-z0-9_-]+)`)
	requestTagRe = regexp.MustCompile(`aws:RequestTag/([A-Za-z0-9_.:/=+@-]+)`)
	quotedKeyRe  = regexp.MustCompile(`tag key[s]?:? ['"]([^'"]+)['"]`)
)

// requiredTags guesses the tags a refusal asks for: from a tag policy's
// message, or from the decoded authorization message's conditions.
func (a *AWS) requiredTags(ctx context.Context, refusal string, have map[string]bool) []string {
	found := map[string]bool{}
	for _, m := range quotedKeyRe.FindAllStringSubmatch(refusal, -1) {
		found[m[1]] = true
	}
	if m := encodedMsg.FindStringSubmatch(refusal); m != nil {
		if cfg, err := a.conf(ctx); err == nil {
			if out, err := sts.NewFromConfig(cfg).DecodeAuthorizationMessage(ctx, &sts.DecodeAuthorizationMessageInput{EncodedMessage: aws.String(m[1])}); err == nil {
				for _, k := range requestTagRe.FindAllStringSubmatch(aws.ToString(out.DecodedMessage), -1) {
					found[k[1]] = true
				}
			}
		}
	}
	var out []string
	for k := range found {
		if !have[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// samplePublicKey is a throwaway ed25519 public key in OpenSSH form, for
// ImportKeyPair's dry run.
func samplePublicKey() []byte {
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	var blob []byte
	for _, part := range [][]byte{[]byte("ssh-ed25519"), pub} {
		blob = binary.BigEndian.AppendUint32(blob, uint32(len(part)))
		blob = append(blob, part...)
	}
	return []byte("ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob) + " lasagna-check")
}

// SessionManagerPlugin is where the session-manager-plugin is on this Mac,
// or "" when it isn't installed.
func SessionManagerPlugin() string {
	if p, err := exec.LookPath("session-manager-plugin"); err == nil {
		return p
	}
	for _, p := range []string{"/usr/local/sessionmanagerplugin/bin/session-manager-plugin", "/usr/local/bin/session-manager-plugin", "/opt/homebrew/bin/session-manager-plugin"} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// Permissions checks, before anything is made, what the profile may do:
// with EC2's DryRun where it has one (RunInstances with Lasagna's tags,
// ImportKeyPair, CreateSecurityGroup, AuthorizeSecurityGroupIngress on the
// VPC's default group, and Start, Stop and Terminate on a Lasagna machine
// when there is one), and whether Session Manager can reach a machine.
// Nothing is made or changed.
func (a *AWS) Permissions(ctx context.Context) (AWSPermReport, error) {
	rep := AWSPermReport{Policy: AWSPolicy()}
	add := func(id, title, status, detail string) {
		rep.Perms = append(rep.Perms, AWSPerm{ID: id, Title: title, Status: status, Detail: detail})
	}
	c, err := a.api(ctx)
	if err != nil {
		return rep, a.awsErr(err)
	}
	if _, err := a.Identity(ctx); err != nil {
		return rep, err
	}

	ami, err := a.image(ctx)
	if err != nil {
		add("image", "Read the Debian 13 image", PermBlocked, err.Error())
	} else {
		add("image", "Read the Debian 13 image", PermOK, ami)
	}
	itype, _, _ := AWSInstanceType(a.arch(), 2, 2)
	subnetID, vpcID, err := a.subnet(ctx, c, itype)
	if err != nil {
		add("network", "Find a subnet", PermBlocked, err.Error())
	} else {
		add("network", "Find a subnet", PermOK, subnetID)
	}

	// Launch, with every tag Lasagna and the person put on a machine.
	checkTags := a.tags(map[string]string{LabelName: "check", "Name": "check"})
	have := map[string]bool{}
	for _, t := range checkTags {
		have[t.Key] = true
	}
	if ami != "" && subnetID != "" {
		rp := runParams{AMI: ami, Type: itype, Subnet: subnetID, Plain: true, DryRun: true,
			Tags: []ec2TagSpec{{"instance", checkTags}, {"volume", checkTags}}}
		ok, why, err := dryRun(c.ec2(ctx, "RunInstances", rp.params(), nil))
		switch {
		case err != nil:
			add("launch", "Make instances, tagged", PermWarn, a.awsErr(err).Error())
		case ok:
			add("launch", "Make instances, tagged", PermOK, "")
		default:
			rep.RequiredTags = a.requiredTags(ctx, why, have)
			if len(rep.RequiredTags) > 0 {
				add("tags", "Required tags: "+strings.Join(rep.RequiredTags, ", "), PermWarn, "Every instance must carry them: add them in Tags")
			}
			add("launch", "Make instances, tagged", PermBlocked, shortRefusal(why))
		}
	}

	kp := ec2Params{}
	kp.set("KeyName", "lasagna-check")
	kp.set("PublicKeyMaterial", base64.StdEncoding.EncodeToString(samplePublicKey()))
	kp.dryRun(true)
	ok, why, err := dryRun(c.ec2(ctx, "ImportKeyPair", url.Values(kp), nil))
	add("keypair", "Import a key pair", status(ok, err), detail(why, err))

	// Start, stop and delete: EC2 checks a real instance before the
	// permission, so this needs a Lasagna machine to try them on.
	if list, err := a.List(ctx); err == nil && len(list) > 0 {
		id := list[0].ID
		okS, whyS, errS := dryRun(c.instanceAction(ctx, "StartInstances", true, id))
		okP, whyP, errP := dryRun(c.instanceAction(ctx, "StopInstances", true, id))
		add("startstop", "Start and stop instances", status(okS && okP, errors.Join(errS, errP)), detail(whyS+whyP, errors.Join(errS, errP)))
		okT, whyT, errT := dryRun(c.instanceAction(ctx, "TerminateInstances", true, id))
		add("delete", "Delete instances", status(okT, errT), detail(whyT, errT))
	} else {
		st, msg := a.simulate(ctx, []string{"ec2:StartInstances", "ec2:StopInstances", "ec2:TerminateInstances"}, nil, nil)
		add("startstop", "Start, stop and delete instances", st, msg)
	}

	// Port 22 from this Mac: a group of its own, and the rule (tried on the
	// VPC's default group, which every VPC has).
	sshStatus := PermWarn
	if vpcID != "" {
		gp := ec2Params{}
		gp.set("VpcId", vpcID)
		gp.set("GroupName", "lasagna-check")
		gp.set("GroupDescription", "lasagna check")
		gp.dryRun(true)
		okG, whyG, errG := dryRun(c.ec2(ctx, "CreateSecurityGroup", url.Values(gp), nil))
		okR, whyR, errR := true, "", error(nil)
		dp := ec2Params{}
		dp.filters([]ec2Filter{{"vpc-id", []string{vpcID}}, {"group-name", []string{"default"}}})
		if def, err := c.describeSecurityGroups(ctx, dp); err == nil && len(def) > 0 {
			rp := ec2Params{}
			rp.set("GroupId", def[0].GroupID)
			rp.sshRule("IpPermissions.1", []ec2IPRange{{CidrIP: "192.0.2.1/32"}})
			rp.dryRun(true)
			okR, whyR, errR = dryRun(c.ec2(ctx, "AuthorizeSecurityGroupIngress", url.Values(rp), nil))
		}
		sshStatus = status(okG && okR, errors.Join(errG, errR))
		d := detail(whyG+whyR, errors.Join(errG, errR))
		if sshStatus == PermBlocked {
			d = "Blocked by your organisation. Not needed with Session Manager."
		}
		add("port22", "Open port 22 to your IP", sshStatus, d)
	}

	// Session Manager is the way in whenever it can work: no open port.
	// Otherwise machines fall back to port 22 from this Mac's IP, and the
	// step says why.
	ssmOK, ssmWhy := a.checkSSM(ctx, c, ami, subnetID, itype)
	st := PermOK
	if !ssmOK {
		st = PermWarn
		if a.SSM || sshStatus == PermBlocked {
			st = PermBlocked
		} else {
			ssmWhy = "Machines will use ssh on port 22, open to your IP only, because " + ssmWhy
		}
	}
	add("ssm", "Session Manager", st, ssmWhy)
	rep.UseSSM = ssmOK
	return rep, nil
}

func status(ok bool, err error) string {
	switch {
	case err != nil:
		return PermWarn
	case ok:
		return PermOK
	}
	return PermBlocked
}

func detail(why string, err error) string {
	if err != nil {
		return err.Error()
	}
	return shortRefusal(why)
}

// shortRefusal drops the encoded blob from an authorization refusal.
func shortRefusal(why string) string {
	if i := strings.Index(why, " Encoded authorization failure message"); i > 0 {
		why = why[:i]
	}
	return strings.TrimSpace(why)
}

// sessionManagerPlugin finds the session-manager-plugin; tests replace it.
var sessionManagerPlugin = SessionManagerPlugin

// awsCLI says whether the aws command, which ssh runs to open a Session
// Manager connection, is on this Mac; tests replace it.
var awsCLI = func() bool {
	_, err := exec.LookPath("aws")
	return err == nil
}

// checkSSM says whether Session Manager can reach a machine: the profile
// may use it, an instance profile can be given to the instance (a
// RunInstances dry run checks iam:PassRole), or Lasagna may make its own,
// and this Mac has the session-manager-plugin. When it can, new machines
// use it; when not, the answer says why.
func (a *AWS) checkSSM(ctx context.Context, c awsAPI, ami, subnetID, itype string) (bool, string) {
	var missing []string
	if err := c.ssm(ctx, "DescribeInstanceInformation", map[string]int{"MaxResults": 5}, nil); err != nil {
		missing = append(missing, "this access can't use Session Manager")
	}
	profile, note := a.InstanceProfile, ""
	if profile == "" {
		exists, hasRole, err := a.ssmProfile(ctx, c)
		switch {
		case err != nil:
			missing = append(missing, "can't look for the "+AWSSSMName+" instance profile: "+err.Error())
		case exists && hasRole:
			profile = AWSSSMName
		default:
			if st, why := a.simulateSSMProfile(ctx); st == PermOK {
				note = " (Lasagna will make it: a role only EC2 may assume, with only AmazonSSMManagedInstanceCore)"
			} else {
				missing = append(missing, "there's no "+AWSSSMName+" instance profile and this access can't make one ("+why+")")
			}
		}
	}
	if profile != "" && ami != "" && subnetID != "" {
		rp := runParams{AMI: ami, Type: itype, Subnet: subnetID, Plain: true, DryRun: true, Profile: profile,
			Tags: []ec2TagSpec{{"instance", a.tags(map[string]string{LabelName: "check"})}}}
		ok, _, err := dryRun(c.ec2(ctx, "RunInstances", rp.params(), nil))
		if !ok || err != nil {
			missing = append(missing, "can't give an instance the "+profile+" role (iam:PassRole)")
		}
	}
	if sessionManagerPlugin() == "" {
		missing = append(missing, "this Mac needs the session-manager-plugin (brew install --cask session-manager-plugin)")
	}
	if !awsCLI() {
		missing = append(missing, "this Mac needs the aws command (brew install awscli)")
	}
	if len(missing) > 0 {
		return false, strings.Join(missing, "; ")
	}
	return true, "Reach the box with no open port, through the " + cmp.Or(profile, AWSSSMName) + " instance profile" + note
}

// simulateSSMProfile asks IAM whether this access may make Lasagna's
// Session Manager role and instance profile and give it to instances.
func (a *AWS) simulateSSMProfile(ctx context.Context) (string, string) {
	cfg, err := a.conf(ctx)
	if err != nil {
		return PermWarn, err.Error()
	}
	part := awsPartition(cfg.Region)
	ctxKeys := map[string]string{"iam:PassedToService": "ec2.amazonaws.com", "iam:PolicyARN": awsSSMCorePolicy(cfg.Region)}
	st, why := a.simulate(ctx, []string{"iam:CreateRole", "iam:AttachRolePolicy", "iam:PassRole"},
		func(acct string) string { return "arn:" + part + ":iam::" + acct + ":role/" + AWSSSMName }, ctxKeys)
	if st != PermOK {
		return st, why
	}
	return a.simulate(ctx, []string{"iam:GetInstanceProfile", "iam:CreateInstanceProfile", "iam:AddRoleToInstanceProfile"},
		func(acct string) string { return "arn:" + part + ":iam::" + acct + ":instance-profile/" + AWSSSMName }, nil)
}

// simulate asks IAM whether the profile's own policies allow actions (an
// organisation's rules aren't seen), for when there's no machine to try a
// dry run on.
// resource, when given, names the resource for the account; extra adds
// condition keys to the request.
func (a *AWS) simulate(ctx context.Context, actions []string, resource func(account string) string, extra map[string]string) (string, string) {
	cfg, err := a.conf(ctx)
	if err != nil {
		return PermWarn, err.Error()
	}
	who, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return PermWarn, a.awsErr(err).Error()
	}
	c := awsAPI{cfg: cfg}
	arn := aws.ToString(who.Arn)
	if strings.Contains(arn, ":assumed-role/") {
		role := strings.Split(arn[strings.Index(arn, ":assumed-role/")+len(":assumed-role/"):], "/")[0]
		var r struct {
			Arn string `xml:"GetRoleResult>Role>Arn"`
		}
		if err := c.iam(ctx, "GetRole", url.Values{"RoleName": {role}}, &r); err != nil || r.Arn == "" {
			return PermWarn, "checked on the first machine (this access can't read its own role)"
		}
		arn = r.Arn
	}
	p := url.Values{"PolicySourceArn": {arn},
		"ContextEntries.member.1.ContextKeyName":            {"aws:ResourceTag/" + Label},
		"ContextEntries.member.1.ContextKeyType":            {"string"},
		"ContextEntries.member.1.ContextKeyValues.member.1": {"1"}}
	for i, act := range actions {
		p.Set("ActionNames.member."+strconv.Itoa(i+1), act)
	}
	if resource != nil {
		p.Set("ResourceArns.member.1", resource(aws.ToString(who.Account)))
	}
	keys := make([]string, 0, len(extra))
	for k := range extra {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for i, k := range keys {
		n := "ContextEntries.member." + strconv.Itoa(i+2)
		p.Set(n+".ContextKeyName", k)
		p.Set(n+".ContextKeyType", "string")
		p.Set(n+".ContextKeyValues.member.1", extra[k])
	}
	var out struct {
		Results []struct {
			Action   string `xml:"EvalActionName"`
			Decision string `xml:"EvalDecision"`
		} `xml:"SimulatePrincipalPolicyResult>EvaluationResults>member"`
	}
	if err := c.iam(ctx, "SimulatePrincipalPolicy", p, &out); err != nil {
		return PermWarn, "checked on the first machine (this access can't simulate its policies)"
	}
	var denied []string
	for _, r := range out.Results {
		if r.Decision != "allowed" {
			denied = append(denied, r.Action)
		}
	}
	if len(denied) > 0 {
		return PermBlocked, "not allowed: " + strings.Join(denied, ", ")
	}
	return PermOK, "allowed by its IAM policies"
}
