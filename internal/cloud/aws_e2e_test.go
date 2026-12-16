//go:build awse2e

package cloud

// A real run against an AWS account: go test -tags awse2e -run TestAWSE2E
// ./internal/cloud with LASAGNA_AWS_E2E_PROFILE (and optionally
// LASAGNA_AWS_E2E_REGION) set. It makes one t3.small, tagged
// purpose=lasagna-test, and removes everything so tagged when it ends,
// pass or fail. It never logs the account.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

const e2eTag = "lasagna-test"

func TestAWSE2E(t *testing.T) {
	profile := os.Getenv("LASAGNA_AWS_E2E_PROFILE")
	if profile == "" {
		t.Skip("LASAGNA_AWS_E2E_PROFILE isn't set")
	}
	region := os.Getenv("LASAGNA_AWS_E2E_REGION")
	if region == "" {
		region = "us-east-1"
	}
	a := &AWS{Profile: profile, Region: region, KeyDir: t.TempDir(), Tags: map[string]string{"purpose": e2eTag}}
	ctx := context.Background()
	c, err := a.api(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sweep(t, a, c) })

	id, err := a.Identity(ctx)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	t.Logf("check: signed in as %s, alias %q, region %s", id.Principal, id.Alias, id.Region)

	rep, err := a.Permissions(ctx)
	if err != nil {
		t.Fatalf("perms: %v", err)
	}
	for _, p := range rep.Perms {
		t.Logf("perms: %-8s %s: %s", p.Status, p.Title, p.Detail)
	}
	if len(rep.RequiredTags) > 0 {
		t.Logf("perms: required tags %v", rep.RequiredTags)
	}

	name := "e2e-" + randomSuffix()
	m, err := a.Create(ctx, Spec{Name: name, VCPU: 2, MemoryGiB: 2, DiskGiB: 10})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Logf("create: %s (%s) state %s", m.ID, name, m.State)
	waitState(t, a, m.ID, Running, 5*time.Minute)

	res, err := a.Run(ctx, m.ID, "uname -sm; whoami; . /etc/os-release; echo $PRETTY_NAME", 2*time.Minute)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("run: %+v %v", res, err)
	}
	t.Logf("run: %s", strings.ReplaceAll(strings.TrimSpace(res.Output), "\n", " | "))

	login, err := a.SSH(ctx, m.ID)
	if err != nil {
		t.Fatalf("ssh login: %v", err)
	}
	t.Logf("ssh login: user %s, key %v, proxy %q, reverse forward %v", login.User, login.IdentityFile != "", login.ProxyCommand, login.ReverseForward)
	checkReverse(t, a, m.ID, login)

	// Stop, move the ssh rule to another IP as if this Mac had moved, and
	// start: the rule follows this Mac again.
	if err := a.Stop(ctx, m.ID); err != nil {
		t.Fatalf("stop: %v", err)
	}
	waitState(t, a, m.ID, Stopped, 5*time.Minute)
	t.Log("stop: stopped")
	in, _ := a.instance(ctx, c, m.ID)
	sg := tagValue(in.Tags, awsTagSG)
	realIP := a.PublicIP
	a.PublicIP = func(context.Context) (string, error) { return "192.0.2.77", nil }
	if err := a.refreshSSHRule(ctx, c, sg); err != nil {
		t.Fatalf("moving the rule away: %v", err)
	}
	a.PublicIP = realIP
	if err := a.Start(ctx, m.ID); err != nil {
		t.Fatalf("start: %v", err)
	}
	waitState(t, a, m.ID, Running, 5*time.Minute)
	ip, _ := a.publicIP(ctx)
	rules := ruleCIDRs(t, c, sg)
	if len(rules) != 1 || rules[0] != ip+"/32" {
		t.Fatalf("after start the ssh rule is %v", rules)
	}
	t.Log("start: running, ssh rule back on this Mac's IP")
	res, err = a.Run(ctx, m.ID, "uptime", 2*time.Minute)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("run after start: %+v %v", res, err)
	}
	t.Logf("run after start: %s", strings.TrimSpace(res.Output))

	if err := a.Delete(ctx, m.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	a.WaitCleanup()
	if _, err := os.Stat(a.keyPath(tagValue(in.Tags, awsTagKey))); !os.IsNotExist(err) {
		t.Fatal("delete left the private key")
	}
	for deadline := time.Now().Add(5 * time.Minute); ; time.Sleep(5 * time.Second) {
		if _, err := a.Get(ctx, m.ID); errors.Is(err, ErrNotFound) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the machine still reads as there after delete")
		}
	}
	t.Log("delete: done, the machine reads as gone")
	if left := leftovers(t, c, 3*time.Minute); left != "" {
		t.Fatalf("left behind: %s", left)
	}
	t.Log("verify: nothing tagged purpose=" + e2eTag + " remains")
}

func waitState(t *testing.T, a *AWS, id, want string, limit time.Duration) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		m, err := a.Get(context.Background(), id)
		if err == nil && m.State == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s isn't %s after %s: %+v %v", id, want, limit, m, err)
		}
		time.Sleep(5 * time.Second)
	}
}

// checkReverse runs ssh -R from this Mac to the machine and fetches a page
// served here from the machine, through the forward.
func checkReverse(t *testing.T, a *AWS, id string, login SSHLogin) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "hello from the mac") }))
	port := ln.Addr().(*net.TCPAddr).Port
	args := append([]string{"-o", "ExitOnForwardFailure=yes", "-R", "17434:127.0.0.1:" + strconv.Itoa(port)}, a.SSHArgs(id, login)...)
	args = append(args, "curl -s --max-time 10 http://127.0.0.1:17434/")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/ssh", args...).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "hello from the mac") {
		t.Fatalf("ssh -R: %v %s", err, out)
	}
	t.Log("ssh -R: the machine reached this Mac through the forward")
}

func ruleCIDRs(t *testing.T, c awsAPI, sg string) []string {
	p := ec2Params{}
	p.list("GroupId", []string{sg})
	groups, err := c.describeSecurityGroups(context.Background(), p)
	if err != nil || len(groups) == 0 {
		t.Fatalf("security group: %v", err)
	}
	var cidrs []string
	for _, perm := range groups[0].IPPerms {
		for _, r := range perm.IPRanges {
			cidrs = append(cidrs, r.CidrIP)
		}
	}
	return cidrs
}

func testFilter(more ...ec2Filter) url.Values {
	p := ec2Params{}
	p.filters(append([]ec2Filter{{"tag:purpose", []string{e2eTag}}}, more...))
	return url.Values(p)
}

type e2eKeyPairs struct {
	Keys []struct {
		Name string `xml:"keyName"`
		ID   string `xml:"keyPairId"`
	} `xml:"keySet>item"`
}

type e2eVolumes struct {
	Volumes []struct {
		ID     string `xml:"volumeId"`
		Status string `xml:"status"`
	} `xml:"volumeSet>item"`
}

// leftovers is what's still tagged purpose=lasagna-test, waiting up to
// limit for volumes and groups to go.
func leftovers(t *testing.T, c awsAPI, limit time.Duration) string {
	ctx := context.Background()
	deadline := time.Now().Add(limit)
	for {
		var left []string
		if list, err := c.describeInstances(ctx, ec2Params(testFilter(ec2Filter{"instance-state-name",
			[]string{"pending", "running", "stopping", "stopped", "shutting-down"}}))); err == nil {
			for _, in := range list {
				left = append(left, "instance "+in.InstanceID)
			}
		} else {
			left = append(left, "instances: "+err.Error())
		}
		if groups, err := c.describeSecurityGroups(ctx, ec2Params(testFilter())); err == nil {
			for _, g := range groups {
				left = append(left, "security group "+g.GroupID)
			}
		}
		var keys e2eKeyPairs
		if err := c.ec2(ctx, "DescribeKeyPairs", testFilter(), &keys); err == nil {
			for _, k := range keys.Keys {
				left = append(left, "key pair "+k.Name)
			}
		}
		var vols e2eVolumes
		if err := c.ec2(ctx, "DescribeVolumes", testFilter(), &vols); err == nil {
			for _, v := range vols.Volumes {
				left = append(left, "volume "+v.ID+" "+v.Status)
			}
		}
		if len(left) == 0 || time.Now().After(deadline) {
			return strings.Join(left, ", ")
		}
		time.Sleep(10 * time.Second)
	}
}

// sweep removes everything tagged purpose=lasagna-test, whatever happened.
func sweep(t *testing.T, a *AWS, c awsAPI) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if list, err := c.describeInstances(ctx, ec2Params(testFilter())); err == nil {
		var ids []string
		for _, in := range list {
			if in.State != "terminated" {
				ids = append(ids, in.InstanceID)
			}
		}
		if len(ids) > 0 {
			t.Logf("sweep: terminating %v", ids)
			_ = c.instanceAction(ctx, "TerminateInstances", false, ids...)
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Minute)
			_ = waitTerminated(wctx, c, ids)
			wcancel()
		}
	}
	a.WaitCleanup()
	var keys e2eKeyPairs
	if err := c.ec2(ctx, "DescribeKeyPairs", testFilter(), &keys); err == nil {
		for _, k := range keys.Keys {
			t.Logf("sweep: key pair %s", k.Name)
			_ = c.ec2(ctx, "DeleteKeyPair", url.Values{"KeyPairId": {k.ID}}, nil)
		}
	}
	for i := 0; i < 12; i++ {
		groups, err := c.describeSecurityGroups(ctx, ec2Params(testFilter()))
		if err != nil || len(groups) == 0 {
			break
		}
		for _, g := range groups {
			_ = c.ec2(ctx, "DeleteSecurityGroup", url.Values{"GroupId": {g.GroupID}}, nil)
		}
		time.Sleep(10 * time.Second)
	}
	var vols e2eVolumes
	if err := c.ec2(ctx, "DescribeVolumes", testFilter(ec2Filter{"status", []string{"available"}}), &vols); err == nil {
		for _, v := range vols.Volumes {
			t.Logf("sweep: volume %s", v.ID)
			_ = c.ec2(ctx, "DeleteVolume", url.Values{"VolumeId": {v.ID}}, nil)
		}
	}
	if left := leftovers(t, c, 2*time.Minute); left != "" {
		t.Errorf("sweep: still there: %s", left)
	}
}
