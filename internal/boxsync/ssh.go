package boxsync

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/fsutil"
	"github.com/vaibhavkaul/lasagna/internal/hostkeys"
)

// Host is one box as ssh reaches it: an alias, the provider's gateway and
// the login, which for Daytona carries a short-lived token.
type Host struct {
	Alias string
	Name  string // gateway host
	Port  int
	User  string
	// IdentityFile is the key to log in with; empty leaves ssh's defaults.
	IdentityFile string
	// ProxyCommand reaches the host through something else (a bastion,
	// AWS Session Manager); empty connects directly.
	ProxyCommand string
	// HostKeyAlias and KnownHostsFile, when set, pin the host's key under
	// that name in that file instead of under its address in Lasagna's
	// known_hosts, so a box that comes back on a new IP still matches.
	HostKeyAlias   string
	KnownHostsFile string
	// PinOnFirstUse lets ssh store the host's key the first time it
	// connects (a Daytona gateway, whose key Lasagna can't learn any other
	// way). Every other host's key is pinned before the first connection.
	// Either way, once a key is stored it's required.
	PinOnFirstUse bool
}

// SSHDir is where Lasagna keeps its ssh setup, apart from the person's
// ~/.ssh (never touched): config, known hosts, and the ssh and scp
// wrappers Mutagen uses.
func SSHDir(stateDir string) string { return filepath.Join(stateDir, "ssh") }

// BinDir holds the wrappers; MUTAGEN_SSH_PATH points at it.
func BinDir(stateDir string) string { return filepath.Join(SSHDir(stateDir), "bin") }

// ConfigPath is Lasagna's ssh config.
func ConfigPath(stateDir string) string { return filepath.Join(SSHDir(stateDir), "config") }

// KnownHostsPath is Lasagna's known_hosts for hosts that don't name a
// file of their own (SSH hosts and Daytona's gateways).
func KnownHostsPath(stateDir string) string { return filepath.Join(SSHDir(stateDir), "known_hosts") }

// Alias is a box's ssh host name in Lasagna's config.
func Alias(boxID string) string { return "lasagna-box-" + clean(boxID) }

// checkHost refuses a login that could break out of its config line.
func checkHost(h Host) error {
	if strings.ContainsAny(h.User, "\"\n\\") || strings.ContainsAny(h.Name, " \"\n") ||
		strings.ContainsAny(h.IdentityFile, "\"\n") || strings.Contains(h.ProxyCommand, "\n") ||
		strings.ContainsAny(h.HostKeyAlias, " \"\n") || strings.ContainsAny(h.KnownHostsFile, "\"\n") {
		return fmt.Errorf("unsafe ssh login for %s", h.Alias)
	}
	return nil
}

// hostBlock is one host's entry in Lasagna's ssh config.
// A key Lasagna made for the host (under stateDir) is the only one
// offered; a key from the person's own ssh config leaves ssh's others too.
func hostBlock(h Host, known, stateDir string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "\nHost %s\n\tHostName %s\n\tPort %d\n", h.Alias, h.Name, h.Port)
	if h.User != "" {
		fmt.Fprintf(&b, "\tUser \"%s\"\n", h.User)
	}
	if h.IdentityFile != "" {
		fmt.Fprintf(&b, "\tIdentityFile \"%s\"\n", h.IdentityFile)
		if strings.HasPrefix(h.IdentityFile, filepath.Clean(stateDir)+string(filepath.Separator)) {
			b.WriteString("\tIdentitiesOnly yes\n")
		}
	}
	if h.ProxyCommand != "" {
		fmt.Fprintf(&b, "\tProxyCommand %s\n", h.ProxyCommand)
	}
	if h.HostKeyAlias != "" {
		fmt.Fprintf(&b, "\tHostKeyAlias %s\n", h.HostKeyAlias)
	}
	if h.KnownHostsFile != "" {
		known = h.KnownHostsFile
	}
	name := h.HostKeyAlias
	if name == "" {
		name = hostkeys.Name(h.Name, h.Port)
	}
	fmt.Fprintf(&b, "\tStrictHostKeyChecking %s\n\tUserKnownHostsFile \"%s\"\n\tGlobalKnownHostsFile none\n\tServerAliveInterval 30\n\tServerAliveCountMax 4\n\tLogLevel ERROR\n",
		hostkeys.Strict(known, name, h.PinOnFirstUse), known)
	return b.String()
}

// WriteSSH writes Lasagna's ssh config for hosts (0600, in a 0700 dir: the
// logins hold tokens, which this way never appear in a process list) and
// the ssh and scp wrappers that use it. Host keys are checked strictly
// against Lasagna's own known_hosts files, never the person's.
func WriteSSH(stateDir string, hosts []Host) error {
	dir := SSHDir(stateDir)
	if err := os.MkdirAll(BinDir(stateDir), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].Alias < hosts[j].Alias })
	known := KnownHostsPath(stateDir)
	var b strings.Builder
	b.WriteString("# Written by Lasagna for its build boxes. Rewritten as tokens are refreshed.\n")
	for _, h := range hosts {
		b.WriteString(hostBlock(h, known, stateDir))
	}
	for _, h := range hosts {
		if err := checkHost(h); err != nil {
			return err
		}
	}
	cfg := ConfigPath(stateDir)
	if err := fsutil.WriteFile(cfg, []byte(b.String()), 0o600); err != nil {
		return err
	}
	for _, prog := range []string{"ssh", "scp"} {
		sys := "/usr/bin/" + prog
		script := fmt.Sprintf("#!/bin/sh\n# Lasagna's %s for Mutagen: the system one with Lasagna's config.\nexec %s -F %q \"$@\"\n", prog, sys, cfg)
		if err := fsutil.WriteFile(filepath.Join(BinDir(stateDir), prog), []byte(script), 0o700); err != nil {
			return err
		}
	}
	return nil
}
