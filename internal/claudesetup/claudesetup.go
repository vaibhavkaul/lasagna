// Package claudesetup reads the Claude Code setup on this Mac (~/.claude
// and ~/.claude.json) as a checklist for a Lasagna machine, and builds what
// copying the chosen items takes. Secrets and things that only make sense
// on this Mac are flagged and left unticked; nothing is copied unless it's
// chosen.
package claudesetup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Home is where to read: the person's home, holding .claude and
// .claude.json.
type Home string

func (h Home) claude(parts ...string) string {
	return filepath.Join(append([]string{string(h), ".claude"}, parts...)...)
}

func readJSON(path string, v any) bool {
	b, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(b, v) == nil
}

// macPathHints are what marks a command or rule as tied to this Mac.
var macPathHints = []string{"/Users/", "/opt/homebrew", "/Applications/", "~/Library", "osascript", "/System/", "/Volumes/"}

// MacPath reports whether s names something only this Mac has.
func MacPath(s string) bool {
	for _, h := range macPathHints {
		if strings.Contains(s, h) {
			return true
		}
	}
	return false
}

var secretWords = []string{"token", "secret", "password", "apikey", "api_key", "api-key", "bearer", "auth"}

func secretish(s string) bool {
	l := strings.ToLower(s)
	for _, w := range secretWords {
		if strings.Contains(l, w) {
			return true
		}
	}
	return false
}

// mcpServer is the part of an MCP server's config the flags read.
type mcpServer struct {
	Type    string            `json:"type"`
	Command string            `json:"command"`
	Args    []string          `json:"args"`
	Env     map[string]string `json:"env"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
}

// MCPFlags says whether an MCP server's config carries a secret (any env
// or headers, a token-like argument or URL query) and whether it runs a
// path on this Mac.
func MCPFlags(raw json.RawMessage) (secret, mac bool) {
	var m mcpServer
	_ = json.Unmarshal(raw, &m)
	secret = len(m.Env) > 0 || len(m.Headers) > 0
	for _, a := range m.Args {
		if secretish(a) {
			secret = true
		}
		if MacPath(a) {
			mac = true
		}
	}
	if u, err := url.Parse(m.URL); err == nil {
		for k := range u.Query() {
			if secretish(k) {
				secret = true
			}
		}
		if u.User != nil {
			secret = true
		}
	}
	if MacPath(m.Command) {
		mac = true
	}
	return secret, mac
}

// Inventory lists what a machine could get from this Mac's Claude setup.
func Inventory(h Home) api.ClaudeInventory {
	var items []api.ClaudeItem
	if st, err := os.Stat(h.claude("CLAUDE.md")); err == nil {
		items = append(items, api.ClaudeItem{ID: "claude-md", Kind: api.ClaudeMD, Name: "CLAUDE.md",
			Detail: "~/.claude/CLAUDE.md", Default: true, Size: st.Size()})
	}
	for _, d := range []struct{ dir, kind string }{{"skills", api.ClaudeSkill}, {"agents", api.ClaudeAgent}, {"commands", api.ClaudeCommand}} {
		entries, _ := os.ReadDir(h.claude(d.dir))
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := h.claude(d.dir, e.Name())
			name := strings.TrimSuffix(e.Name(), ".md")
			items = append(items, api.ClaudeItem{ID: d.kind + ":" + e.Name(), Kind: d.kind, Name: name,
				Detail: "~/.claude/" + d.dir + "/" + e.Name(), Default: true, Size: treeSize(p)})
		}
	}
	for _, p := range plugins(h) {
		items = append(items, api.ClaudeItem{ID: "plugin:" + p.Name + "@" + p.Marketplace, Kind: api.ClaudePlugin,
			Name: p.Name, Detail: "reinstalled from " + p.Marketplace, Default: p.Source != ""})
	}
	var settings map[string]json.RawMessage
	readJSON(h.claude("settings.json"), &settings)
	if raw, ok := settings["permissions"]; ok && len(raw) > 2 {
		var perms map[string][]string
		_ = json.Unmarshal(raw, &perms)
		n := len(perms["allow"]) + len(perms["deny"]) + len(perms["ask"])
		mac := MacPath(string(raw))
		items = append(items, api.ClaudeItem{ID: "permissions", Kind: api.ClaudePermissions, Name: "Permissions",
			Detail: fmt.Sprintf("%d allow, deny and ask rules from settings.json", n), MacPath: mac, Default: !mac})
	}
	if raw, ok := settings["hooks"]; ok {
		var hooks map[string]json.RawMessage
		_ = json.Unmarshal(raw, &hooks)
		for _, ev := range sortedKeys(hooks) {
			mac := MacPath(string(hooks[ev]))
			detail := "runs on " + ev
			if mac {
				detail += "; calls paths on this Mac"
			}
			items = append(items, api.ClaudeItem{ID: "hook:" + ev, Kind: api.ClaudeHook, Name: ev + " hooks",
				Detail: detail, MacPath: mac, Default: !mac})
		}
	}
	var cj struct {
		MCP map[string]json.RawMessage `json:"mcpServers"`
	}
	readJSON(filepath.Join(string(h), ".claude.json"), &cj)
	for _, name := range sortedKeys(cj.MCP) {
		secret, mac := MCPFlags(cj.MCP[name])
		var notes []string
		if secret {
			notes = append(notes, "carries a secret")
		}
		if mac {
			notes = append(notes, "runs a path on this Mac")
		}
		items = append(items, api.ClaudeItem{ID: "mcp:" + name, Kind: api.ClaudeMCP, Name: name,
			Detail: strings.Join(notes, "; "), HasSecret: secret, MacPath: mac, Default: !secret && !mac})
	}
	if items == nil {
		items = []api.ClaudeItem{}
	}
	return api.ClaudeInventory{Items: items}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func treeSize(p string) int64 {
	var n int64
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	if n == 0 {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			n = st.Size()
		}
	}
	return n
}

// Plugin is an installed plugin and the marketplace source it comes from.
type Plugin struct {
	Name, Marketplace string
	// Source is what `claude plugin marketplace add` takes: owner/repo for
	// GitHub, else a git URL or path; empty when unknown.
	Source string
}

func plugins(h Home) []Plugin {
	var installed struct {
		Plugins map[string][]struct {
			Scope string `json:"scope"`
		} `json:"plugins"`
	}
	readJSON(h.claude("plugins", "installed_plugins.json"), &installed)
	var markets map[string]struct {
		Source struct {
			Source string `json:"source"`
			Repo   string `json:"repo"`
			URL    string `json:"url"`
		} `json:"source"`
	}
	readJSON(h.claude("plugins", "known_marketplaces.json"), &markets)
	var out []Plugin
	for _, key := range sortedKeys(installed.Plugins) {
		user := false
		for _, in := range installed.Plugins[key] {
			if in.Scope == "" || in.Scope == "user" {
				user = true
			}
		}
		name, market, ok := strings.Cut(key, "@")
		if !user || !ok {
			continue
		}
		p := Plugin{Name: name, Marketplace: market}
		if m, ok := markets[market]; ok {
			switch {
			case m.Source.Repo != "":
				p.Source = m.Source.Repo
			case m.Source.URL != "" && !strings.HasPrefix(m.Source.URL, "/"):
				p.Source = m.Source.URL
			}
		}
		out = append(out, p)
	}
	return out
}

// Copy is what copying the chosen items takes.
type Copy struct {
	// Files is a gzipped tar of the chosen files, relative to ~/.claude;
	// nil when there are none.
	Files []byte
	// Settings are settings.json keys to merge in (permissions, hooks).
	Settings map[string]json.RawMessage
	// MCP are servers for ~/.claude.json's mcpServers.
	MCP map[string]json.RawMessage
	// Plugins to reinstall from their marketplaces.
	Plugins []Plugin
	// Names are the items copied, for the record.
	Names []string
}

// Build gathers the chosen items (by id).
func Build(h Home, ids []string) (Copy, error) {
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	inv := Inventory(h)
	var c Copy
	var files []string
	var settings map[string]json.RawMessage
	readJSON(h.claude("settings.json"), &settings)
	var hooks map[string]json.RawMessage
	if raw, ok := settings["hooks"]; ok {
		_ = json.Unmarshal(raw, &hooks)
	}
	var cj struct {
		MCP map[string]json.RawMessage `json:"mcpServers"`
	}
	readJSON(filepath.Join(string(h), ".claude.json"), &cj)
	allPlugins := plugins(h)
	chosenHooks := map[string]json.RawMessage{}
	for _, it := range inv.Items {
		if !want[it.ID] {
			continue
		}
		c.Names = append(c.Names, it.ID)
		switch it.Kind {
		case api.ClaudeMD:
			files = append(files, "CLAUDE.md")
		case api.ClaudeSkill, api.ClaudeAgent, api.ClaudeCommand:
			dir := map[string]string{api.ClaudeSkill: "skills", api.ClaudeAgent: "agents", api.ClaudeCommand: "commands"}[it.Kind]
			files = append(files, filepath.Join(dir, strings.SplitN(it.ID, ":", 2)[1]))
		case api.ClaudePlugin:
			for _, p := range allPlugins {
				if "plugin:"+p.Name+"@"+p.Marketplace == it.ID {
					c.Plugins = append(c.Plugins, p)
				}
			}
		case api.ClaudePermissions:
			if c.Settings == nil {
				c.Settings = map[string]json.RawMessage{}
			}
			c.Settings["permissions"] = settings["permissions"]
		case api.ClaudeHook:
			ev := strings.TrimPrefix(it.ID, "hook:")
			chosenHooks[ev] = hooks[ev]
		case api.ClaudeMCP:
			if c.MCP == nil {
				c.MCP = map[string]json.RawMessage{}
			}
			c.MCP[strings.TrimPrefix(it.ID, "mcp:")] = cj.MCP[strings.TrimPrefix(it.ID, "mcp:")]
		}
	}
	if len(chosenHooks) > 0 {
		if c.Settings == nil {
			c.Settings = map[string]json.RawMessage{}
		}
		b, _ := json.Marshal(chosenHooks)
		c.Settings["hooks"] = b
	}
	if len(files) > 0 {
		var err error
		if c.Files, err = tarFiles(h.claude(), files); err != nil {
			return Copy{}, err
		}
	}
	return c, nil
}

// tarFiles packs the named files and folders under root, following
// symlinks (a skill linked from elsewhere arrives as its files).
func tarFiles(root string, rels []string) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	add := func(path, name string) error {
		st, err := os.Stat(path)
		if err != nil {
			return err
		}
		if st.IsDir() {
			return tw.WriteHeader(&tar.Header{Name: name + "/", Mode: 0o755, Typeflag: tar.TypeDir, ModTime: st.ModTime()})
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: int64(st.Mode().Perm()), Size: st.Size(), ModTime: st.ModTime()}); err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		return err
	}
	var walk func(path, name string, depth int) error
	walk = func(path, name string, depth int) error {
		if depth > 20 {
			return nil
		}
		if err := add(path, name); err != nil {
			return err
		}
		st, _ := os.Stat(path)
		if st == nil || !st.IsDir() {
			return nil
		}
		entries, err := os.ReadDir(path)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if e.Name() == ".git" {
				continue
			}
			if err := walk(filepath.Join(path, e.Name()), name+"/"+e.Name(), depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	for _, r := range rels {
		if err := walk(filepath.Join(root, r), filepath.ToSlash(r), 0); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// MergeSettings adds keys to a settings.json's content: permissions' rule
// lists are joined without repeats, hooks are set per event, and other
// keys replaced. Empty content is an empty file.
func MergeSettings(current []byte, add map[string]json.RawMessage) ([]byte, error) {
	cur := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(current)) > 0 {
		if err := json.Unmarshal(current, &cur); err != nil {
			return nil, fmt.Errorf("the machine's settings.json isn't JSON: %w", err)
		}
	}
	for k, v := range add {
		switch k {
		case "permissions", "hooks":
			var have, more map[string]json.RawMessage
			_ = json.Unmarshal(cur[k], &have)
			_ = json.Unmarshal(v, &more)
			if have == nil {
				have = map[string]json.RawMessage{}
			}
			for kk, vv := range more {
				if k == "permissions" {
					var a, b []string
					if json.Unmarshal(have[kk], &a) == nil && json.Unmarshal(vv, &b) == nil {
						seen := map[string]bool{}
						var both []string
						for _, x := range append(a, b...) {
							if !seen[x] {
								seen[x] = true
								both = append(both, x)
							}
						}
						vv, _ = json.Marshal(both)
					}
				}
				have[kk] = vv
			}
			cur[k], _ = json.Marshal(have)
		default:
			cur[k] = v
		}
	}
	return json.MarshalIndent(cur, "", "  ")
}

// MergeMCP adds servers to a ~/.claude.json's mcpServers, keeping the rest
// of the file as it is.
func MergeMCP(current []byte, servers map[string]json.RawMessage) ([]byte, error) {
	cur := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(current)) > 0 {
		if err := json.Unmarshal(current, &cur); err != nil {
			return nil, fmt.Errorf("the machine's .claude.json isn't JSON: %w", err)
		}
	}
	have := map[string]json.RawMessage{}
	_ = json.Unmarshal(cur["mcpServers"], &have)
	for k, v := range servers {
		have[k] = v
	}
	cur["mcpServers"], _ = json.Marshal(have)
	return json.MarshalIndent(cur, "", "  ")
}

// onboardingKeys are what Claude Code's first run asks for (the theme, then
// a trust screen of its own) and records in ~/.claude.json.
var onboardingKeys = []string{"theme", "lastOnboardingVersion"}

// SkipOnboarding marks a machine's ~/.claude.json as past Claude Code's
// first run, so agents there start straight away: hasCompletedOnboarding,
// and the theme and onboarding version from mac (this Mac's ~/.claude.json),
// dark when this Mac has no theme. Keys the machine already has are kept.
func SkipOnboarding(current, mac []byte) ([]byte, error) {
	cur := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(current)) > 0 {
		if err := json.Unmarshal(current, &cur); err != nil {
			return nil, fmt.Errorf("the machine's .claude.json isn't JSON: %w", err)
		}
	}
	from := map[string]json.RawMessage{}
	_ = json.Unmarshal(mac, &from)
	if _, ok := from["theme"]; !ok {
		from["theme"] = json.RawMessage(`"dark"`)
	}
	cur["hasCompletedOnboarding"] = json.RawMessage("true")
	for _, k := range onboardingKeys {
		if _, have := cur[k]; !have && from[k] != nil {
			cur[k] = from[k]
		}
	}
	return json.MarshalIndent(cur, "", "  ")
}
