package cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Daytona is the Daytona provider, over Daytona's V2 API: the API its V2
// SDKs use (github.com/daytona/clients, contract/api-openapi.json), at
// https://api.daytona.com, with the key sent as a bearer token. Commands
// run through the sandbox's toolbox API (contract/toolbox-openapi.json).
type Daytona struct {
	Key string
	// BaseURL is the API; empty is DaytonaURL.
	BaseURL string
	// HTTP is the client; empty is one with a timeout.
	HTTP *http.Client
}

// DaytonaURL is Daytona Cloud's V2 API.
const DaytonaURL = "https://api.daytona.com"

// DaytonaKeyURL is where a person gets an API key.
const DaytonaKeyURL = "https://app.daytona.io/dashboard/keys"

// Daytona's published Linux sandbox prices, in US dollars an hour
// (daytona.io/pricing): per vCPU, per GiB of memory, and per GiB of disk
// past the first 5.
const (
	daytonaPerVCPU    = 0.0504
	daytonaPerGiBMem  = 0.0162
	daytonaPerGiBDisk = 0.000108
	daytonaFreeDisk   = 5
)

func (d *Daytona) Name() string { return "daytona" }

func (d *Daytona) UnitPrices() (float64, float64) { return daytonaPerVCPU, daytonaPerGiBMem }

func (d *Daytona) DiskPrice() (float64, int) { return daytonaPerGiBDisk, daytonaFreeDisk }

func (d *Daytona) Price(vcpu, memoryGiB, diskGiB int) float64 {
	p := float64(vcpu)*daytonaPerVCPU + float64(memoryGiB)*daytonaPerGiBMem
	if diskGiB > daytonaFreeDisk {
		p += float64(diskGiB-daytonaFreeDisk) * daytonaPerGiBDisk
	}
	return p
}

func (d *Daytona) base() string {
	if d.BaseURL != "" {
		return strings.TrimRight(d.BaseURL, "/")
	}
	return DaytonaURL
}

func (d *Daytona) client() *http.Client {
	if d.HTTP != nil {
		return d.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// do sends a request with the key and decodes a 2xx JSON answer into out
// (when not nil). Any other answer is the API's error, as it says it.
func (d *Daytona) do(ctx context.Context, method, rawURL string, body, out any) error {
	return d.doWith(ctx, d.client(), method, rawURL, body, out)
}

// doLong is do for a request the API holds open for up to wait, such as
// waiting on a process: the client's own 60-second timeout would cut it
// short, so ctx bounds it instead, a minute past wait.
func (d *Daytona) doLong(ctx context.Context, wait time.Duration, method, rawURL string, body, out any) error {
	c := d.HTTP
	if c == nil {
		c = &http.Client{}
	}
	ctx, cancel := context.WithTimeout(ctx, wait+time.Minute)
	defer cancel()
	return d.doWith(ctx, c, method, rawURL, body, out)
}

func (d *Daytona) doWith(ctx context.Context, c *http.Client, method, rawURL string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+d.Key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return daytonaError(resp.StatusCode, data)
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// daytonaError reads the V2 error envelope ({code, message, ...}).
func daytonaError(status int, data []byte) error {
	var e struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Limit   string `json:"limit"`
		Max     *int64 `json:"max"`
	}
	_ = json.Unmarshal(data, &e)
	msg := strings.TrimSpace(e.Message)
	if msg == "" {
		msg = strings.TrimSpace(string(data))
	}
	if msg == "" {
		msg = http.StatusText(status)
	}
	if e.Limit != "" && e.Max != nil {
		msg += fmt.Sprintf(" (limit %s: %d)", e.Limit, *e.Max)
	}
	if e.Code != "" {
		msg = fmt.Sprintf("Daytona: %s [%s]", msg, e.Code)
	} else {
		msg = "Daytona: " + msg
	}
	if status == http.StatusNotFound {
		return fmt.Errorf("%w: %s", ErrNotFound, msg)
	}
	return &APIError{Status: status, Message: msg}
}

// Check reads the key's project and organization (GET /api-keys/current)
// and the largest sandbox the organization may make (GET
// /orgs/{org_id}/limits). A key that can't read the limits still works.
func (d *Daytona) Check(ctx context.Context) (Account, error) {
	var key struct {
		Name    string `json:"name"`
		Context struct {
			OrgID       string `json:"org_id"`
			OrgName     string `json:"org_name"`
			ProjectName string `json:"project_name"`
		} `json:"context"`
	}
	if err := d.do(ctx, http.MethodGet, d.base()+"/api-keys/current", nil, &key); err != nil {
		return Account{}, err
	}
	acct := Account{Name: strings.Trim(key.Context.OrgName+" / "+key.Context.ProjectName, " /")}
	if key.Context.OrgID == "" {
		return acct, nil
	}
	var limits struct {
		SandboxResources struct {
			MaxCores     float64 `json:"max_cores"`
			MaxMemoryMiB int64   `json:"max_memory_mib"`
		} `json:"sandbox_resources"`
	}
	if err := d.do(ctx, http.MethodGet, d.base()+"/orgs/"+url.PathEscape(key.Context.OrgID)+"/limits", nil, &limits); err == nil {
		// One core is two vCPUs.
		acct.MaxVCPU = int(limits.SandboxResources.MaxCores * 2)
		acct.MaxMemoryGiB = int(limits.SandboxResources.MaxMemoryMiB / 1024)
	}
	return acct, nil
}

// sandbox is the part of a V2 Sandbox Lasagna reads.
type sandbox struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Status          string            `json:"status"`
	CPU             float64           `json:"cpu"`
	MemoryMiB       int64             `json:"memory_mib"`
	DiskMiB         int64             `json:"disk_mib"`
	Labels          map[string]string `json:"labels"`
	CreatedAt       string            `json:"created_at"`
	StartedAt       string            `json:"started_at"`
	Error           string            `json:"error"`
	ToolboxProxyURL string            `json:"toolbox_proxy_url"`
	Persistent      *bool             `json:"persistent"`
	LifecyclePolicy *struct {
		IdleExpirySeconds int64 `json:"idle_expiry_seconds"`
	} `json:"lifecycle_policy"`
}

func (s sandbox) machine() Machine {
	m := Machine{ID: s.ID, Name: s.Name, State: daytonaState(s.Status), Labels: s.Labels,
		VCPU: int(s.CPU * 2), MemoryGiB: int(s.MemoryMiB / 1024), DiskGiB: int(s.DiskMiB / 1024), Error: s.Error,
		Ephemeral: s.Persistent != nil && !*s.Persistent}
	if v := s.Labels[LabelName]; v != "" {
		m.Name = v
	}
	m.CreatedAt, _ = time.Parse(time.RFC3339Nano, s.CreatedAt)
	m.StartedAt, _ = time.Parse(time.RFC3339Nano, s.StartedAt)
	if s.LifecyclePolicy != nil && s.LifecyclePolicy.IdleExpirySeconds > 0 {
		m.AutoStopMinutes = int(s.LifecyclePolicy.IdleExpirySeconds / 60)
	}
	return m
}

// daytonaState maps a V2 SandboxStatus to Lasagna's states.
func daytonaState(s string) string {
	switch s {
	case "queued", "pending", "assigned", "booting":
		return Starting
	case "running":
		return Running
	case "pausing", "stopping":
		return Stopping
	case "paused", "stopped":
		return Stopped
	case "deleting":
		return Deleting
	case "deleted":
		return Gone
	case "failed", "lost":
		return Failed
	}
	return s
}

// Create makes a persistent sandbox (only a persistent one can be stopped
// and started again) on spec.Image, else on the platform's default image or,
// when spec.Docker, on Lasagna's Docker image, sized as asked: the
// V2 API counts CPU in cores, one core being two vCPUs, and memory and
// disk in MiB. It stops itself after AutoStopMinutes idle. Create returns
// once the sandbox is accepted; Get follows it from there.
func (d *Daytona) Create(ctx context.Context, spec Spec) (Machine, error) {
	if spec.VCPU < 1 || spec.MemoryGiB < 1 {
		return Machine{}, errors.New("a machine needs at least 1 vCPU and 1 GiB of memory")
	}
	disk := spec.DiskGiB
	if disk == 0 {
		disk = DefaultDiskGiB
	}
	idle := spec.AutoStopMinutes
	if idle == 0 {
		idle = DefaultAutoStopMinutes
	}
	labels := map[string]string{Label: "1"}
	for k, v := range spec.Labels {
		labels[k] = v
	}
	if spec.Name != "" {
		labels[LabelName] = spec.Name
	}
	cores := float64(spec.VCPU) / 2
	body := map[string]any{
		"cpu":            cores,
		"cores_max":      cores,
		"memory_mib":     spec.MemoryGiB * 1024,
		"memory_max_mib": spec.MemoryGiB * 1024,
		"disk_mib":       disk * 1024,
		"persistent":     true,
		"labels":         labels,
		"lifecycle_policy": map[string]any{
			"idle_expiry_seconds": idle * 60,
			"on_idle_timeout":     "stop",
			// Daytona's default lifetime pauses a box 5 minutes after every
			// start, busy or not: a build would be cut off mid-run.
			"timeout_seconds": daytonaLifetime,
			"on_timeout":      "stop",
		},
		"wait_seconds": 0,
	}
	own, err := d.findImage(ctx, spec.Image)
	if err != nil {
		return Machine{}, err
	}
	if own.Status == "ready" {
		body["image"] = own.ID
	} else if spec.Docker {
		img, err := d.dockerImage(ctx)
		if err != nil {
			return Machine{}, fmt.Errorf("the Docker image: %w", err)
		}
		body["image"] = img
	}
	var op struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		Status string `json:"status"`
	}
	if err := d.do(ctx, http.MethodPost, d.base()+"/sandboxes", body, &op); err != nil {
		return Machine{}, err
	}
	return Machine{ID: op.ID, Name: spec.Name, State: daytonaState(op.Status), VCPU: spec.VCPU,
		MemoryGiB: spec.MemoryGiB, DiskGiB: disk, AutoStopMinutes: idle, Labels: labels, CreatedAt: time.Now()}, nil
}

func (d *Daytona) get(ctx context.Context, id string) (sandbox, error) {
	var s sandbox
	err := d.do(ctx, http.MethodGet, d.base()+"/sandboxes/"+url.PathEscape(id), nil, &s)
	return s, err
}

func (d *Daytona) Get(ctx context.Context, id string) (Machine, error) {
	s, err := d.get(ctx, id)
	if err != nil {
		return Machine{}, err
	}
	return s.machine(), nil
}

// List searches for sandboxes carrying Lasagna's label, page by page.
func (d *Daytona) List(ctx context.Context) ([]Machine, error) {
	return d.search(ctx, `{"`+Label+`":"1"}`, nil)
}

// ListOthers is every sandbox in the project without Lasagna's label.
func (d *Daytona) ListOthers(ctx context.Context) ([]Machine, error) {
	return d.search(ctx, "", func(m Machine) bool { return m.Labels[Label] == "" })
}

// search lists sandboxes, those with labels when given, that keep passes
// (all when nil), page by page.
func (d *Daytona) search(ctx context.Context, labels string, keep func(Machine) bool) ([]Machine, error) {
	var out []Machine
	cursor := ""
	for page := 0; page < 20; page++ {
		q := url.Values{"limit": {"200"}}
		if labels != "" {
			q.Set("labels", labels)
		}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var res struct {
			Sandboxes  []sandbox `json:"sandboxes"`
			NextCursor string    `json:"next_cursor"`
		}
		if err := d.do(ctx, http.MethodGet, d.base()+"/sandboxes/search?"+q.Encode(), nil, &res); err != nil {
			return nil, err
		}
		for _, s := range res.Sandboxes {
			if m := s.machine(); m.State != Gone && (keep == nil || keep(m)) {
				out = append(out, m)
			}
		}
		if res.NextCursor == "" {
			break
		}
		cursor = res.NextCursor
	}
	return out, nil
}

// daytonaLifetime is the longest a box runs from a start (the plan's
// maximum, 24h); the idle stop is what normally stops it.
const daytonaLifetime = 86400

func (d *Daytona) Start(ctx context.Context, id string) error {
	if err := d.do(ctx, http.MethodPost, d.base()+"/sandboxes/"+url.PathEscape(id)+"/start", nil, nil); err != nil {
		return err
	}
	// Boxes made before the lifetime was set at create still carry the
	// 5-minute default. Best effort: the box runs either way.
	_ = d.do(ctx, http.MethodPatch, d.base()+"/sandboxes/"+url.PathEscape(id)+"/lifecycle-policy",
		map[string]any{"timeout_seconds": daytonaLifetime, "on_timeout": "stop"}, nil)
	return nil
}

// SetLabels replaces a sandbox's labels (PUT /sandboxes/{id}/labels).
func (d *Daytona) SetLabels(ctx context.Context, id string, labels map[string]string) error {
	return d.do(ctx, http.MethodPut, d.base()+"/sandboxes/"+url.PathEscape(id)+"/labels",
		map[string]any{"labels": labels}, nil)
}

// SetLifecycle sets a sandbox's idle stop and restarts its lifetime
// countdown (PATCH /sandboxes/{id}/lifecycle-policy): supplying a timeout
// restarts it, which is how a Lasagna machine runs past the plan's longest
// lifetime while its works are busy.
func (d *Daytona) SetLifecycle(ctx context.Context, id string, idleMinutes, lifetimeSeconds int) error {
	body := map[string]any{"on_idle_timeout": "stop", "on_timeout": "stop"}
	if idleMinutes > 0 {
		body["idle_expiry_seconds"] = idleMinutes * 60
	}
	if lifetimeSeconds > 0 {
		body["timeout_seconds"] = lifetimeSeconds
	}
	return d.do(ctx, http.MethodPatch, d.base()+"/sandboxes/"+url.PathEscape(id)+"/lifecycle-policy", body, nil)
}

func (d *Daytona) Stop(ctx context.Context, id string) error {
	return d.do(ctx, http.MethodPost, d.base()+"/sandboxes/"+url.PathEscape(id)+"/stop", nil, nil)
}

func (d *Daytona) Delete(ctx context.Context, id string) error {
	return d.do(ctx, http.MethodDelete, d.base()+"/sandboxes/"+url.PathEscape(id), nil, nil)
}

// toolbox is a sandbox's toolbox API base: its toolbox_proxy_url, scoped to
// the sandbox (the V2 SDK appends the id unless the URL has a placeholder).
func (d *Daytona) toolbox(ctx context.Context, id string) (string, error) {
	s, err := d.get(ctx, id)
	if err != nil {
		return "", err
	}
	if s.ToolboxProxyURL == "" {
		return "", fmt.Errorf("Daytona gave sandbox %s no toolbox URL", id)
	}
	base := strings.TrimRight(s.ToolboxProxyURL, "/")
	seg := url.PathEscape(id)
	if strings.Contains(base, "{sandboxId}") || strings.Contains(base, "{sandbox_id}") {
		return strings.NewReplacer("{sandboxId}", seg, "{sandbox_id}", seg).Replace(base), nil
	}
	return base + "/" + seg, nil
}

// Run starts a shell command as a toolbox process (POST /processes), waits
// for it (GET /processes/{id}/wait) and reads its output (GET
// /processes/{id}/logs, as text, page by page).
func (d *Daytona) Run(ctx context.Context, id, command string, timeout time.Duration) (Result, error) {
	base, err := d.toolbox(ctx, id)
	if err != nil {
		return Result{}, err
	}
	var proc struct {
		ID string `json:"id"`
	}
	body := map[string]any{"shellCommand": command, "timeoutMs": timeout.Milliseconds()}
	if err := d.do(ctx, http.MethodPost, base+"/processes", body, &proc); err != nil {
		return Result{}, err
	}
	var exit struct {
		ExitCode *int `json:"exitCode"`
	}
	waitURL := base + "/processes/" + url.PathEscape(proc.ID) + "/wait?timeoutMs=" + strconv.FormatInt(timeout.Milliseconds(), 10)
	if err := d.doLong(ctx, timeout, http.MethodGet, waitURL, nil, &exit); err != nil {
		return Result{}, err
	}
	var out strings.Builder
	cursor := ""
	for page := 0; page < 200; page++ {
		q := url.Values{"encoding": {"text"}, "limit": {"1000"}}
		if cursor != "" {
			q.Set("cursor", cursor)
		}
		var logs struct {
			EOF    bool `json:"eof"`
			Frames []struct {
				Data string `json:"data"`
			} `json:"frames"`
			NextCursor string `json:"nextCursor"`
		}
		if err := d.do(ctx, http.MethodGet, base+"/processes/"+url.PathEscape(proc.ID)+"/logs?"+q.Encode(), nil, &logs); err != nil {
			break // the exit code still counts; output is a courtesy
		}
		for _, f := range logs.Frames {
			out.WriteString(f.Data)
		}
		if logs.EOF || logs.NextCursor == "" || logs.NextCursor == cursor || len(logs.Frames) == 0 {
			break
		}
		cursor = logs.NextCursor
	}
	r := Result{ExitCode: -1, Output: out.String()}
	if exit.ExitCode != nil {
		r.ExitCode = *exit.ExitCode
	}
	return r, nil
}

// sshTokenTTL is how long a minted SSH token lives; Lasagna mints a new
// one well before it ends.
const sshTokenTTL = 3600

// SSH reads the sandbox's SSH gateway (ssh_gateway_host and
// ssh_gateway_port, reported by GET /sandboxes/{id}) and mints a
// short-lived sandbox access token for the ssh operation (POST
// /sandboxes/{id}/access-token). Daytona's gateway takes the token in the
// login: `ssh -p <port> '<sandbox id>#<token>@<host>'`.
func (d *Daytona) SSH(ctx context.Context, id string) (SSHLogin, error) {
	var s struct {
		Host string `json:"ssh_gateway_host"`
		Port int    `json:"ssh_gateway_port"`
	}
	if err := d.do(ctx, http.MethodGet, d.base()+"/sandboxes/"+url.PathEscape(id), nil, &s); err != nil {
		return SSHLogin{}, err
	}
	if s.Host == "" || s.Port == 0 {
		return SSHLogin{}, fmt.Errorf("Daytona reports no SSH gateway for sandbox %s", id)
	}
	var tok struct {
		Token   string `json:"access_token"`
		Expires string `json:"expires_at"`
	}
	body := map[string]any{"operations": []string{"ssh"}, "ttl_seconds": sshTokenTTL}
	if err := d.do(ctx, http.MethodPost, d.base()+"/sandboxes/"+url.PathEscape(id)+"/access-token", body, &tok); err != nil {
		return SSHLogin{}, err
	}
	if tok.Token == "" {
		return SSHLogin{}, fmt.Errorf("Daytona gave no SSH token for sandbox %s", id)
	}
	exp, err := time.Parse(time.RFC3339Nano, tok.Expires)
	if err != nil {
		exp = time.Now().Add(sshTokenTTL * time.Second)
	}
	// The gateway refuses every remote forward (ssh -R).
	// Its host key is the gateway's, shared by every sandbox behind it, and
	// Daytona publishes it nowhere Lasagna can read beforehand. So it's
	// trusted on first use: ssh stores it under [host]:port in Lasagna's
	// known_hosts the first time, and from then on Lasagna's config
	// requires that key (StrictHostKeyChecking yes). A gateway that
	// presents a different key later is refused, never re-trusted.
	return SSHLogin{Host: s.Host, Port: s.Port, User: id + "#" + tok.Token, Expires: exp, ReverseForward: false, PinOnFirstUse: true}, nil
}

// DockerImageName is Lasagna's image for boxes with Docker, registered once
// per Daytona project and reused. Its Dockerfile is DockerImageDockerfile;
// a change to it takes a new name.
const DockerImageName = "lasagna-docker-v1"

// DockerImageDockerfile is Debian-family (the install uses apt) with Docker
// Engine, which Daytona starts at boot, and nothing in /var/lib/docker
// (Daytona prepares Docker's storage itself and won't over a non-empty
// one).
const DockerImageDockerfile = `FROM ubuntu:24.04
RUN apt-get update \
 && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends docker.io containerd ca-certificates curl git sudo \
 && rm -rf /var/lib/apt/lists/* /var/lib/docker
`

// dockerImageWait bounds the wait for the Docker image's first build.
var dockerImageWait = 10 * time.Minute

type daytonaImage struct {
	ID     string  `json:"id"`
	Status string  `json:"status"`
	Error  *string `json:"error"`
}

// findImage looks an image up by name; none, or only failed ones, is empty.
func (d *Daytona) findImage(ctx context.Context, name string) (daytonaImage, error) {
	if name == "" {
		return daytonaImage{}, nil
	}
	var page struct {
		Images []daytonaImage `json:"images"`
	}
	// GET /images is retired on Daytona V2 ("use GET /images/search").
	q := url.Values{"name": {name}}
	if err := d.do(ctx, http.MethodGet, d.base()+"/images/search?"+q.Encode(), nil, &page); err != nil {
		return daytonaImage{}, err
	}
	for _, i := range page.Images {
		if i.Status != "failed" {
			return i, nil
		}
	}
	return daytonaImage{}, nil
}

// dockerImage returns the id of Lasagna's Docker image, looking it up by
// name (GET /images?name=) and registering it from its Dockerfile (POST
// /images) when it isn't there, then waiting until it's built.
func (d *Daytona) dockerImage(ctx context.Context) (string, error) {
	img, err := d.findImage(ctx, DockerImageName)
	if err != nil {
		return "", err
	}
	if img.ID == "" {
		body := map[string]any{"name": DockerImageName, "dockerfile": DockerImageDockerfile}
		if err := d.do(ctx, http.MethodPost, d.base()+"/images", body, &img); err != nil {
			return "", err
		}
	}
	deadline := time.Now().Add(dockerImageWait)
	for img.Status != "ready" {
		if img.Status == "failed" {
			why := "the build failed"
			if img.Error != nil && *img.Error != "" {
				why = *img.Error
			}
			return "", errors.New(why)
		}
		if time.Now().After(deadline) {
			return "", fmt.Errorf("it was still %s after %s", img.Status, dockerImageWait)
		}
		wq := url.Values{"wait": {"ready"}, "timeout_ms": {"30000"}}
		if err := d.do(ctx, http.MethodGet, d.base()+"/images/"+url.PathEscape(img.ID)+"?"+wq.Encode(), nil, &img); err != nil {
			return "", err
		}
	}
	return img.ID, nil
}

// DockerState reads the toolbox's GET /docker/status, waiting up to a
// second for a starting engine to settle.
func (d *Daytona) DockerState(ctx context.Context, id string) (string, string, error) {
	base, err := d.toolbox(ctx, id)
	if err != nil {
		return "", "", err
	}
	var st struct {
		State  string  `json:"state"`
		Reason *string `json:"reason"`
	}
	if err := d.do(ctx, http.MethodGet, base+"/docker/status?waitMs=1000", nil, &st); err != nil {
		return "", "", err
	}
	reason := ""
	if st.Reason != nil {
		reason = *st.Reason
	}
	return st.State, reason, nil
}

// KeepAlive resets the sandbox's idle timer (POST
// /sandboxes/{id}/reset-idle-timer).
func (d *Daytona) KeepAlive(ctx context.Context, id string) error {
	return d.do(ctx, http.MethodPost, d.base()+"/sandboxes/"+url.PathEscape(id)+"/reset-idle-timer", nil, nil)
}
