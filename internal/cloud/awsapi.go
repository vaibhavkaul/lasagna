package cloud

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/smithy-go"
)

// A small client for the few EC2, IAM and SSM calls Lasagna makes: the
// SDK's own service clients add over 20 MB to the binary. Requests are
// signed with SigV4 using the credentials the SDK's chain loaded, so
// every way of signing in still works. EC2 and IAM speak the Query API
// (a form POST, XML back); SSM speaks JSON 1.1.

const (
	ec2Version = "2016-11-15"
	iamVersion = "2010-05-08"
)

// awsAPIError is an AWS service's refusal. It's a smithy.APIError, as the
// SDK's errors are, so callers read its code the same way.
type awsAPIError struct {
	Status  int
	Code    string
	Message string
}

func (e *awsAPIError) Error() string {
	return fmt.Sprintf("api error %s: %s", e.Code, e.Message)
}
func (e *awsAPIError) ErrorCode() string             { return e.Code }
func (e *awsAPIError) ErrorMessage() string          { return e.Message }
func (e *awsAPIError) ErrorFault() smithy.ErrorFault { return smithy.FaultUnknown }

var _ smithy.APIError = (*awsAPIError)(nil)

// awsAPI signs and sends requests with a loaded config.
type awsAPI struct {
	cfg aws.Config
}

func (c awsAPI) httpClient() aws.HTTPClient {
	if c.cfg.HTTPClient != nil {
		return c.cfg.HTTPClient
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// send signs a request for service in region and sends it, trying again
// on throttling and server errors. It returns the body of a 2xx answer.
func (c awsAPI) send(ctx context.Context, service, region, endpoint string, body []byte, header http.Header, parseErr func(int, http.Header, []byte) error) ([]byte, error) {
	if c.cfg.Credentials == nil {
		return nil, fmt.Errorf("no AWS credentials")
	}
	sum := sha256.Sum256(body)
	hash := hex.EncodeToString(sum[:])
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt*attempt) * 300 * time.Millisecond):
			}
		}
		creds, err := c.cfg.Credentials.Retrieve(ctx)
		if err != nil {
			return nil, fmt.Errorf("get credentials: %w", err)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		for k, v := range header {
			req.Header[k] = v
		}
		if err := v4.NewSigner().SignHTTP(ctx, creds, req, hash, service, region, time.Now()); err != nil {
			return nil, err
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return nil, err
			}
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			return data, nil
		}
		lastErr = parseErr(resp.StatusCode, resp.Header, data)
		ae, _ := lastErr.(*awsAPIError)
		if resp.StatusCode < 500 && (ae == nil || !strings.Contains(ae.Code, "Throttl") && ae.Code != "RequestLimitExceeded") {
			return nil, lastErr
		}
	}
	return nil, lastErr
}

// queryError reads a Query API error: EC2's <Response><Errors><Error> or
// IAM's <ErrorResponse><Error>.
func queryError(status int, _ http.Header, data []byte) error {
	var e struct {
		Errors []struct {
			Code    string `xml:"Code"`
			Message string `xml:"Message"`
		} `xml:"Errors>Error"`
		Error struct {
			Code    string `xml:"Code"`
			Message string `xml:"Message"`
		} `xml:"Error"`
	}
	_ = xml.Unmarshal(data, &e)
	out := &awsAPIError{Status: status, Code: e.Error.Code, Message: e.Error.Message}
	if len(e.Errors) > 0 {
		out.Code, out.Message = e.Errors[0].Code, e.Errors[0].Message
	}
	if out.Code == "" {
		out.Code = http.StatusText(status)
		out.Message = strings.TrimSpace(string(data))
	}
	return out
}

// query calls a Query API action and decodes the XML answer into out.
func (c awsAPI) query(ctx context.Context, service, region, endpoint, version, action string, params url.Values, out any) error {
	if params == nil {
		params = url.Values{}
	}
	params.Set("Action", action)
	params.Set("Version", version)
	h := http.Header{"Content-Type": {"application/x-www-form-urlencoded; charset=utf-8"}}
	data, err := c.send(ctx, service, region, endpoint, []byte(params.Encode()), h, queryError)
	if err != nil {
		return fmt.Errorf("operation error %s: %s, %w", strings.ToUpper(service), action, err)
	}
	if out == nil {
		return nil
	}
	return xml.Unmarshal(data, out)
}

// ec2 calls an EC2 action in the config's region.
func (c awsAPI) ec2(ctx context.Context, action string, params url.Values, out any) error {
	return c.query(ctx, "ec2", c.cfg.Region, "https://ec2."+c.cfg.Region+".amazonaws.com/", ec2Version, action, params, out)
}

// iam calls an IAM action; IAM is global, signed in us-east-1.
func (c awsAPI) iam(ctx context.Context, action string, params url.Values, out any) error {
	return c.query(ctx, "iam", "us-east-1", "https://iam.amazonaws.com/", iamVersion, action, params, out)
}

// ssm calls an SSM action (JSON 1.1) in the config's region.
func (c awsAPI) ssm(ctx context.Context, action string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	h := http.Header{"Content-Type": {"application/x-amz-json-1.1"}, "X-Amz-Target": {"AmazonSSM." + action}}
	data, err := c.send(ctx, "ssm", c.cfg.Region, "https://ssm."+c.cfg.Region+".amazonaws.com/", body, h, jsonError)
	if err != nil {
		return fmt.Errorf("operation error SSM: %s, %w", action, err)
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// jsonError reads a JSON protocol error ({"__type": "...#Code", "message"}).
func jsonError(status int, h http.Header, data []byte) error {
	var e struct {
		Type     string `json:"__type"`
		Message  string `json:"message"`
		MessageU string `json:"Message"`
	}
	_ = json.Unmarshal(data, &e)
	code := e.Type
	if code == "" {
		code = h.Get("X-Amzn-ErrorType")
	}
	if i := strings.LastIndex(code, "#"); i >= 0 {
		code = code[i+1:]
	}
	if i := strings.Index(code, ":"); i >= 0 {
		code = code[:i]
	}
	if code == "" {
		code = http.StatusText(status)
	}
	msg := e.Message
	if msg == "" {
		msg = e.MessageU
	}
	return &awsAPIError{Status: status, Code: code, Message: msg}
}

// Query parameter builders, in EC2's flattened form (Name.1.Key...).

type ec2Params url.Values

func (p ec2Params) set(k, v string) { url.Values(p).Set(k, v) }

func (p ec2Params) list(prefix string, vals []string) {
	for i, v := range vals {
		p.set(prefix+"."+strconv.Itoa(i+1), v)
	}
}

func (p ec2Params) filters(fs []ec2Filter) {
	for i, f := range fs {
		pre := "Filter." + strconv.Itoa(i+1)
		p.set(pre+".Name", f.Name)
		p.list(pre+".Value", f.Values)
	}
}

func (p ec2Params) tagSpecs(specs []ec2TagSpec) {
	for i, s := range specs {
		pre := "TagSpecification." + strconv.Itoa(i+1)
		p.set(pre+".ResourceType", s.ResourceType)
		for j, t := range s.Tags {
			tp := pre + ".Tag." + strconv.Itoa(j+1)
			p.set(tp+".Key", t.Key)
			p.set(tp+".Value", t.Value)
		}
	}
}

func (p ec2Params) dryRun(on bool) {
	if on {
		p.set("DryRun", "true")
	}
}

func (p ec2Params) sshRule(prefix string, cidrs []ec2IPRange) {
	p.set(prefix+".IpProtocol", "tcp")
	p.set(prefix+".FromPort", "22")
	p.set(prefix+".ToPort", "22")
	for i, r := range cidrs {
		rp := prefix + ".IpRanges." + strconv.Itoa(i+1)
		p.set(rp+".CidrIp", r.CidrIP)
		if r.Description != "" {
			p.set(rp+".Description", r.Description)
		}
	}
}

type ec2Filter struct {
	Name   string
	Values []string
}

type ec2Tag struct {
	Key   string `xml:"key"`
	Value string `xml:"value"`
}

type ec2TagSpec struct {
	ResourceType string
	Tags         []ec2Tag
}

type ec2IPRange struct {
	CidrIP      string `xml:"cidrIp"`
	Description string `xml:"description"`
}

// The parts of EC2's answers Lasagna reads.

type ec2Instance struct {
	InstanceID     string    `xml:"instanceId"`
	InstanceType   string    `xml:"instanceType"`
	State          string    `xml:"instanceState>name"`
	LaunchTime     time.Time `xml:"launchTime"`
	RootDeviceName string    `xml:"rootDeviceName"`
	PublicIP       string    `xml:"ipAddress"`
	BlockDevices   []struct {
		DeviceName string    `xml:"deviceName"`
		AttachTime time.Time `xml:"ebs>attachTime"`
	} `xml:"blockDeviceMapping>item"`
	Tags        []ec2Tag `xml:"tagSet>item"`
	StateReason struct {
		Code    string `xml:"code"`
		Message string `xml:"message"`
	} `xml:"stateReason"`
	CoreCount      int `xml:"cpuOptions>coreCount"`
	ThreadsPerCore int `xml:"cpuOptions>threadsPerCore"`
}

type ec2Instances struct {
	Reservations []struct {
		Instances []ec2Instance `xml:"instancesSet>item"`
	} `xml:"reservationSet>item"`
	NextToken string `xml:"nextToken"`
}

type ec2Subnet struct {
	SubnetID     string   `xml:"subnetId"`
	VpcID        string   `xml:"vpcId"`
	Zone         string   `xml:"availabilityZone"`
	CIDR         string   `xml:"cidrBlock"`
	MapPublicIP  bool     `xml:"mapPublicIpOnLaunch"`
	DefaultForAz bool     `xml:"defaultForAz"`
	Tags         []ec2Tag `xml:"tagSet>item"`
}

type ec2SecurityGroup struct {
	GroupID string            `xml:"groupId"`
	IPPerms []ec2IPPermission `xml:"ipPermissions>item"`
}

type ec2IPPermission struct {
	FromPort int          `xml:"fromPort"`
	IPRanges []ec2IPRange `xml:"ipRanges>item"`
}

func tagValue(tags []ec2Tag, key string) string {
	for _, t := range tags {
		if t.Key == key {
			return t.Value
		}
	}
	return ""
}

// describeInstances is every instance matching params, page by page.
func (c awsAPI) describeInstances(ctx context.Context, p ec2Params) ([]ec2Instance, error) {
	var out []ec2Instance
	for page := 0; page < 50; page++ {
		var res ec2Instances
		if err := c.ec2(ctx, "DescribeInstances", url.Values(p), &res); err != nil {
			return nil, err
		}
		for _, r := range res.Reservations {
			out = append(out, r.Instances...)
		}
		if res.NextToken == "" {
			break
		}
		p.set("NextToken", res.NextToken)
	}
	return out, nil
}

func (c awsAPI) describeSubnets(ctx context.Context, p ec2Params) ([]ec2Subnet, error) {
	var res struct {
		Subnets []ec2Subnet `xml:"subnetSet>item"`
	}
	err := c.ec2(ctx, "DescribeSubnets", url.Values(p), &res)
	return res.Subnets, err
}

func (c awsAPI) describeSecurityGroups(ctx context.Context, p ec2Params) ([]ec2SecurityGroup, error) {
	var res struct {
		Groups []ec2SecurityGroup `xml:"securityGroupInfo>item"`
	}
	err := c.ec2(ctx, "DescribeSecurityGroups", url.Values(p), &res)
	return res.Groups, err
}

// instanceAction runs StartInstances, StopInstances or TerminateInstances.
func (c awsAPI) instanceAction(ctx context.Context, action string, dry bool, ids ...string) error {
	p := ec2Params{}
	p.list("InstanceId", ids)
	p.dryRun(dry)
	return c.ec2(ctx, action, url.Values(p), nil)
}
