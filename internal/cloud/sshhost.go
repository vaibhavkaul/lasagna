package cloud

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/hostkeys"
)

// SSHHost is the provider-neutral "a box you can SSH to": any host alias in
// the person's ~/.ssh/config. Lasagna can't make, start, stop or delete
// these; it only logs in, with the person's own ssh setup (bastions,
// proxies and keys keep working). Its sshd allows ssh -R.
type SSHHost struct {
	// Hosts is the aliases added as Lasagna machines, by machine id.
	Hosts func() map[string]string
	// Program is the ssh program; empty is /usr/bin/ssh.
	Program string
	// ConfigPath is the person's ssh config, for the host list; empty is
	// ~/.ssh/config.
	ConfigPath string
	// KnownHostsFile is Lasagna's known_hosts, where each host's key is
	// pinned when it's added (after the person confirms its fingerprint)
	// and checked strictly on every connection, Run's too. The person's own
	// known_hosts isn't used or changed.
	KnownHostsFile string
}

// SSHProviderName is the SSH host provider's name in machine records and
// API paths.
const SSHProviderName = "ssh"

// SSHHostID is the machine id of an SSH host alias.
func SSHHostID(alias string) string { return "ssh-" + CleanName(alias) }

func (h *SSHHost) Name() string { return SSHProviderName }

func (h *SSHHost) ssh() string {
	if h.Program != "" {
		return h.Program
	}
	return "/usr/bin/ssh"
}

func (h *SSHHost) alias(id string) (string, error) {
	if h.Hosts != nil {
		if a, ok := h.Hosts()[id]; ok {
			return a, nil
		}
	}
	return "", fmt.Errorf("%w: no SSH host %s", ErrNotFound, id)
}

func (h *SSHHost) Check(context.Context) (Account, error) { return Account{Name: "~/.ssh/config"}, nil }

func (h *SSHHost) Create(context.Context, Spec) (Machine, error) {
	return Machine{}, fmt.Errorf("%w: add a host from ~/.ssh/config instead", ErrUnsupported)
}

// Get says an added host runs: Lasagna can't start or stop it, so whether
// it answers is the transport's business.
func (h *SSHHost) Get(_ context.Context, id string) (Machine, error) {
	a, err := h.alias(id)
	if err != nil {
		return Machine{}, err
	}
	return Machine{ID: id, Name: CleanName(a), State: Running, Labels: map[string]string{Label: "1", LabelRole: RoleMachine}}, nil
}

func (h *SSHHost) List(ctx context.Context) ([]Machine, error) {
	var out []Machine
	if h.Hosts == nil {
		return nil, nil
	}
	for id := range h.Hosts() {
		if m, err := h.Get(ctx, id); err == nil {
			out = append(out, m)
		}
	}
	return out, nil
}

func (h *SSHHost) Start(context.Context, string) error  { return ErrUnsupported }
func (h *SSHHost) Stop(context.Context, string) error   { return ErrUnsupported }
func (h *SSHHost) Delete(context.Context, string) error { return nil }

// Run runs command on the host over the person's own ssh setup.
func (h *SSHHost) Run(ctx context.Context, id, command string, timeout time.Duration) (Result, error) {
	a, err := h.alias(id)
	if err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, h.ssh(), HostArgs(a, h.KnownHostsFile, command)...).CombinedOutput()
	var ee *exec.ExitError
	switch {
	case err != nil && ctx.Err() != nil:
		return Result{}, fmt.Errorf("ssh %s: %w: %s", a, ctx.Err(), strings.TrimSpace(string(out)))
	case err == nil:
		return Result{ExitCode: 0, Output: string(out)}, nil
	case errors.As(err, &ee) && ee.ExitCode() != 255:
		return Result{ExitCode: ee.ExitCode(), Output: string(out)}, nil
	}
	if hk := hostkeys.Check(string(out)); hk != nil {
		return Result{}, fmt.Errorf("ssh %s: %w", a, hk)
	}
	return Result{}, fmt.Errorf("ssh %s: %w: %s", a, err, strings.TrimSpace(string(out)))
}

// HostArgs is ssh's arguments to run command on alias without a terminal
// or a password prompt, requiring the host key pinned in known (when set).
func HostArgs(alias, known, command string) []string {
	args := []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=15"}
	if known != "" {
		args = append(args, "-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile="+known, "-o", "GlobalKnownHostsFile=none")
	}
	return append(args, "-T", alias, command)
}

func (h *SSHHost) Price(int, int, int) float64             { return 0 }
func (h *SSHHost) UnitPrices() (float64, float64)          { return 0, 0 }
func (h *SSHHost) DiskPrice() (float64, int)               { return 0, 0 }
func (h *SSHHost) KeepAlive(context.Context, string) error { return nil }

// SSH resolves the alias with `ssh -G`, so Lasagna's own ssh config reaches
// it the same way the person's does.
func (h *SSHHost) SSH(ctx context.Context, id string) (SSHLogin, error) {
	a, err := h.alias(id)
	if err != nil {
		return SSHLogin{}, err
	}
	return h.Resolve(ctx, a)
}

// Resolve is an alias's login as `ssh -G` resolves it.
func (h *SSHHost) Resolve(ctx context.Context, a string) (SSHLogin, error) {
	if strings.HasPrefix(a, "-") {
		return SSHLogin{}, fmt.Errorf("no SSH host %q", a)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, h.ssh(), "-G", a).Output()
	if err != nil {
		return SSHLogin{}, fmt.Errorf("ssh -G %s: %w", a, err)
	}
	home, _ := os.UserHomeDir()
	return ParseSSHG(string(out), home, fileExists), nil
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// HostKeyName is the name a login's host key is pinned under: its
// HostKeyAlias, or the host (with its port when that isn't 22), as ssh
// looks it up.
func HostKeyName(l SSHLogin) string {
	if l.HostKeyAlias != "" {
		return l.HostKeyAlias
	}
	return hostkeys.Name(l.Host, l.Port)
}

// ProbeHostKey connects to alias the way the person's ssh setup does
// (proxies and bastions too) with an empty, throwaway known_hosts, and
// returns the host key the server showed, for the person to confirm
// before Lasagna pins it. Whether the login itself works doesn't matter:
// ssh stores the key before it authenticates. Nothing is pinned here.
func (h *SSHHost) ProbeHostKey(ctx context.Context, a string) (string, error) {
	if strings.HasPrefix(a, "-") {
		return "", fmt.Errorf("no SSH host %q", a)
	}
	dir, err := os.MkdirTemp("", "lasagna-hostkey-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "known_hosts")
	// Inside the app's 30-second request timeout.
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, h.ssh(), "-o", "BatchMode=yes", "-o", "ConnectTimeout=15",
		"-o", "StrictHostKeyChecking=accept-new", "-o", "UserKnownHostsFile="+file, "-o", "GlobalKnownHostsFile=none",
		"-o", "HashKnownHosts=no", "-o", "UpdateHostKeys=no", "-T", a, "true").CombinedOutput()
	for _, line := range strings.Split(readFile(file), "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 && !strings.HasPrefix(f[0], "@") {
			if k, err := hostkeys.Parse(f[1] + " " + f[2]); err == nil {
				return k, nil
			}
		}
	}
	if ctx.Err() != nil {
		return "", fmt.Errorf("%s didn't answer: %w", a, ctx.Err())
	}
	return "", fmt.Errorf("%s showed no host key: %s", a, strings.TrimSpace(tailLines(string(out), 4)))
}

func readFile(p string) string { b, _ := os.ReadFile(p); return string(b) }

func tailLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// ParseSSHG reads `ssh -G` output into a login: the host name, port and
// user it resolves to, the first identity file that exists, and a proxy
// command (a ProxyJump made one). The login never ends; its sshd takes -R.
func ParseSSHG(out, home string, exists func(string) bool) SSHLogin {
	l := SSHLogin{Port: 22, ReverseForward: true, Expires: time.Now().AddDate(10, 0, 0)}
	var jump string
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.ToLower(k) {
		case "hostname":
			l.Host = v
		case "user":
			l.User = v
		case "port":
			if p, err := strconv.Atoi(v); err == nil {
				l.Port = p
			}
		case "identityfile":
			p := v
			if strings.HasPrefix(p, "~/") {
				p = filepath.Join(home, p[2:])
			}
			if l.IdentityFile == "" && exists(p) {
				l.IdentityFile = p
			}
		case "hostkeyalias":
			if v != "none" {
				l.HostKeyAlias = v
			}
		case "proxycommand":
			if v != "none" {
				l.ProxyCommand = v
			}
		case "proxyjump":
			if v != "none" {
				jump = v
			}
		}
	}
	if l.ProxyCommand == "" && jump != "" {
		hops := strings.Split(jump, ",")
		last := hops[len(hops)-1]
		cmd := "/usr/bin/ssh"
		if len(hops) > 1 {
			cmd += " -J " + strings.Join(hops[:len(hops)-1], ",")
		}
		l.ProxyCommand = cmd + " -W [%h]:%p " + jumpDestination(last)
	}
	return l
}

// jumpDestination is a ProxyJump hop ([user@]host[:port]) as ssh's
// destination argument, which takes a port only in ssh:// form.
func jumpDestination(hop string) string {
	if strings.HasPrefix(hop, "ssh://") {
		return hop
	}
	host := hop[strings.LastIndex(hop, "@")+1:]
	if strings.HasPrefix(host, "[") || strings.Count(host, ":") == 1 {
		return "ssh://" + hop
	}
	return hop
}

// SSHConfigHosts lists the host aliases in an ssh config (and the files it
// includes), skipping patterns with wildcards or negations.
func SSHConfigHosts(path string) []string {
	seen := map[string]bool{}
	var out []string
	var read func(p string, depth int)
	read = func(p string, depth int) {
		if depth > 5 {
			return
		}
		f, err := os.Open(p)
		if err != nil {
			return
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			f := strings.Fields(strings.ReplaceAll(line, "=", " "))
			if len(f) < 2 {
				continue
			}
			switch strings.ToLower(f[0]) {
			case "host":
				for _, a := range f[1:] {
					if strings.ContainsAny(a, "*?!") || seen[a] {
						continue
					}
					seen[a] = true
					out = append(out, a)
				}
			case "include":
				for _, pat := range f[1:] {
					if strings.HasPrefix(pat, "~/") {
						home, _ := os.UserHomeDir()
						pat = filepath.Join(home, pat[2:])
					} else if !filepath.IsAbs(pat) {
						pat = filepath.Join(filepath.Dir(path), pat)
					}
					matches, _ := filepath.Glob(pat)
					for _, m := range matches {
						read(m, depth+1)
					}
				}
			}
		}
	}
	read(path, 0)
	return out
}

// HostsPath is the person's ssh config for SSHConfigHosts.
func (h *SSHHost) HostsPath() string {
	if h.ConfigPath != "" {
		return h.ConfigPath
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".ssh", "config")
}
