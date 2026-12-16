package boxsync

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Host is one box as ssh reaches it: an alias, the provider's gateway and
// the login, which for Daytona carries a short-lived token.
type Host struct {
	Alias string
	Name  string // gateway host
	Port  int
	User  string
	// IdentityFile and ProxyCommand, when the machine has a key of its own
	// or is reached through a proxy (AWS).
	IdentityFile string
	ProxyCommand string
}

// SSHDir is where Lasagna keeps its ssh setup, apart from the person's
// ~/.ssh (never touched): config, known hosts, and the ssh and scp
// wrappers Mutagen uses.
func SSHDir(stateDir string) string { return filepath.Join(stateDir, "ssh") }

// BinDir holds the wrappers; MUTAGEN_SSH_PATH points at it.
func BinDir(stateDir string) string { return filepath.Join(SSHDir(stateDir), "bin") }

// ConfigPath is Lasagna's ssh config.
func ConfigPath(stateDir string) string { return filepath.Join(SSHDir(stateDir), "config") }

// Alias is a box's ssh host name in Lasagna's config.
func Alias(boxID string) string { return "lasagna-box-" + clean(boxID) }

// WriteSSH writes Lasagna's ssh config for hosts (0600, in a 0700 dir: the
// logins hold tokens, which this way never appear in a process list) and
// the ssh and scp wrappers that use it. Host keys are pinned per gateway
// in Lasagna's own known_hosts, never the person's.
func WriteSSH(stateDir string, hosts []Host) error {
	dir := SSHDir(stateDir)
	if err := os.MkdirAll(BinDir(stateDir), 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	sort.Slice(hosts, func(i, j int) bool { return hosts[i].Alias < hosts[j].Alias })
	known := filepath.Join(dir, "known_hosts")
	var b strings.Builder
	b.WriteString("# Written by Lasagna for its build boxes. Rewritten as tokens are refreshed.\n")
	for _, h := range hosts {
		if strings.ContainsAny(h.User, "\"\n\\") || strings.ContainsAny(h.Name, " \"\n") {
			return fmt.Errorf("unsafe ssh login for %s", h.Alias)
		}
		fmt.Fprintf(&b, "\nHost %s\n\tHostName %s\n\tPort %d\n\tUser \"%s\"\n\tStrictHostKeyChecking accept-new\n\tUserKnownHostsFile \"%s\"\n\tGlobalKnownHostsFile none\n\tServerAliveInterval 30\n\tServerAliveCountMax 4\n\tLogLevel ERROR\n",
			h.Alias, h.Name, h.Port, h.User, known)
		if strings.ContainsAny(h.IdentityFile, "\"\n") || strings.ContainsAny(h.ProxyCommand, "\n") {
			return fmt.Errorf("unsafe ssh login for %s", h.Alias)
		}
		if h.IdentityFile != "" {
			fmt.Fprintf(&b, "\tIdentityFile \"%s\"\n\tIdentitiesOnly yes\n", h.IdentityFile)
		}
		if h.ProxyCommand != "" {
			fmt.Fprintf(&b, "\tProxyCommand %s\n", h.ProxyCommand)
		}
	}
	cfg := ConfigPath(stateDir)
	tmp := cfg + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, cfg); err != nil {
		return err
	}
	for _, prog := range []string{"ssh", "scp"} {
		sys := "/usr/bin/" + prog
		script := fmt.Sprintf("#!/bin/sh\n# Lasagna's %s for Mutagen: the system one with Lasagna's config.\nexec %s -F %q \"$@\"\n", prog, sys, cfg)
		if err := os.WriteFile(filepath.Join(BinDir(stateDir), prog), []byte(script), 0o700); err != nil {
			return err
		}
	}
	return nil
}
