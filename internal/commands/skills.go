package commands

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

var skillToken = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,95}$`)

// NativeForWork keeps built-ins available even when discovery is unavailable.
// A skill's text is never interpolated into a shell command.
func NativeForWork(agent, home, folder string) []api.Command {
	list := Native(agent)
	seen := make(map[string]bool)
	for _, c := range list {
		seen[c.Name] = true
	}
	add := func(name, desc, source string) {
		if !skillToken.MatchString(name) || seen[name] || len(list) >= 512 {
			return
		}
		switch strings.ToLower(name) {
		case "new", "clear", "fork", "exit", "quit", "resume":
			return
		}
		seen[name] = true
		token := "/" + name
		if agent == "codex" {
			token = "$" + name
		}
		list = append(list, api.Command{Name: name, Description: oneLine(desc), Source: source, InsertText: token})
	}
	switch agent {
	case "codex":
		if filepath.IsAbs(folder) {
			codexSkills(filepath.Join(folder, ".agents", "skills"), SourceProject, add)
		}
		if filepath.IsAbs(home) {
			codexSkills(filepath.Join(home, ".agents", "skills"), SourceUser, add)
			config := os.Getenv("CODEX_HOME")
			if !filepath.IsAbs(config) {
				config = filepath.Join(home, ".codex")
			}
			codexSkills(filepath.Join(config, "skills"), SourceUser, add)
		}
	case "muse":
		if filepath.IsAbs(folder) {
			museSkills(folder, add)
		}
	}
	return list
}

// Only read front matter from regular files inside this skills root.
// In particular a checkout cannot symlink SKILL.md to a private file.
func codexSkills(dir, source string, add func(string, string, string)) {
	rootPath := filepath.Dir(dir)
	for _, p := range []string{rootPath, dir} {
		if fi, err := os.Lstat(p); err != nil || !fi.IsDir() {
			return
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return
	}
	defer root.Close()
	children, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, d := range children[:min(len(children), 512)] {
		if !d.IsDir() || !skillToken.MatchString(d.Name()) {
			continue
		}
		path := filepath.Join(d.Name(), "SKILL.md")
		if fi, e := root.Lstat(path); e != nil || !fi.Mode().IsRegular() {
			continue
		}
		f, e := root.Open(path)
		if e != nil {
			continue
		}
		meta := readFrontmatter(bufio.NewScanner(io.LimitReader(f, 16<<10)))
		_ = f.Close()
		if meta["name"] != "" {
			add(meta["name"], meta["description"], source)
		}
	}
}

// Ask the installed Muse CLI for enabled skills, including bundled ones.
// Do not grant workspace trust, update software or read a transcript here.
func museSkills(folder string, add func(string, string, string)) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "muse", "skills", "list", "--enabled-only", "--workspace", folder, "--json")
	cmd.Dir = folder
	cmd.Env = append(cmd.Environ(), "MUSE_NO_AUTO_UPDATE=1", "NO_COLOR=1")
	cmd.WaitDelay = 250 * time.Millisecond
	var b bytes.Buffer
	cmd.Stdout = &boundedSkillOutput{&b}
	if cmd.Run() != nil {
		return
	}
	var resp struct {
		Skills []struct{ Name, Description, Scope string }
	}
	if json.Unmarshal(b.Bytes(), &resp) != nil {
		return
	}
	for _, c := range resp.Skills {
		source := SourceUser
		switch c.Scope {
		case "project":
			source = SourceProject
		case "bundled", "built-in":
			source = SourceBuiltin
		}
		add(c.Name, c.Description, source)
	}
}

type boundedSkillOutput struct{ b *bytes.Buffer }

func (w *boundedSkillOutput) Write(p []byte) (int, error) {
	if w.b.Len()+len(p) > 2<<20 {
		return 0, io.ErrShortWrite
	}
	return w.b.Write(p)
}
