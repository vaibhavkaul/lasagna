// Package commands lists the slash commands a work's agent has: Claude
// Code's own, the user's and the project's custom commands and skills, and
// those of installed plugins. The Mac app's composer shows them as you type
// "/".
package commands

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Sources, in the order a name defined twice is decided: a project's own
// command wins over the user's, the user's over a plugin's, and a plugin's
// over a built-in.
const (
	SourceProject = "project"
	SourceUser    = "yours"
	SourceBuiltin = "built-in"
)

func rank(source string) int {
	switch source {
	case SourceProject:
		return 0
	case SourceUser:
		return 1
	case SourceBuiltin:
		return 3
	}
	return 2 // a plugin's name
}

// List returns the commands for an agent running in folder, with the
// given repo folders (each repo's main checkout and worktree), for the user
// whose home is home. Sorted by name.
func List(home, folder string, repos []string) []api.Command {
	var all []api.Command
	all = append(all, Builtins()...)
	all = append(all, plugins(home)...)
	all = append(all, dir(filepath.Join(home, ".claude"), SourceUser)...)
	seen := map[string]bool{}
	for _, d := range append([]string{folder}, repos...) {
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		all = append(all, dir(filepath.Join(d, ".claude"), SourceProject)...)
	}
	best := map[string]api.Command{}
	for _, c := range all {
		if have, ok := best[c.Name]; !ok || rank(c.Source) < rank(have.Source) {
			best[c.Name] = c
		}
	}
	out := make([]api.Command, 0, len(best))
	for _, c := range best {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// dir reads a .claude folder's commands/ (subfolders namespace them as
// a:b) and skills/*/SKILL.md.
func dir(claude, source string) []api.Command {
	return within(claude, source, "")
}

// within reads commands and skills under root, each name prefixed with
// prefix (a plugin's "name:").
func within(root, source, prefix string) []api.Command {
	var out []api.Command
	cmds := filepath.Join(root, "commands")
	_ = filepath.WalkDir(cmds, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		rel, _ := filepath.Rel(cmds, strings.TrimSuffix(path, ".md"))
		name, desc := "", ""
		fm := frontmatter(path)
		name = prefix + strings.ReplaceAll(filepath.ToSlash(rel), "/", ":")
		desc = fm["description"]
		if desc == "" {
			desc = firstLine(path)
		}
		out = append(out, api.Command{Name: name, Description: desc, Source: source})
		return nil
	})
	skills, _ := os.ReadDir(filepath.Join(root, "skills"))
	for _, s := range skills {
		if !s.IsDir() && s.Type()&os.ModeSymlink == 0 {
			continue
		}
		file := filepath.Join(root, "skills", s.Name(), "SKILL.md")
		if _, err := os.Stat(file); err != nil {
			continue
		}
		fm := frontmatter(file)
		name := fm["name"]
		if name == "" {
			name = s.Name()
		}
		out = append(out, api.Command{Name: prefix + name, Description: fm["description"], Source: source})
	}
	return out
}

// plugins reads Claude Code's installed_plugins.json and lists each
// installed plugin's commands and skills, named plugin:command.
func plugins(home string) []api.Command {
	data, err := os.ReadFile(filepath.Join(home, ".claude", "plugins", "installed_plugins.json"))
	if err != nil {
		return nil
	}
	var f struct {
		Plugins map[string][]struct {
			InstallPath string `json:"installPath"`
		} `json:"plugins"`
	}
	if json.Unmarshal(data, &f) != nil {
		return nil
	}
	var out []api.Command
	for key, installs := range f.Plugins {
		name, _, _ := strings.Cut(key, "@")
		if name == "" || len(installs) == 0 || installs[0].InstallPath == "" {
			continue
		}
		out = append(out, within(installs[0].InstallPath, name, name+":")...)
	}
	return out
}

// frontmatter reads the simple key: value lines between a file's opening
// "---" lines.
func frontmatter(path string) map[string]string {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		return out
	}
	defer f.Close()
	return readFrontmatter(bufio.NewScanner(f))
}

func readFrontmatter(sc *bufio.Scanner) map[string]string {
	out := map[string]string{}
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != "---" {
		return out
	}
	for n := 0; sc.Scan() && n < 60; n++ {
		line := sc.Text()
		if strings.TrimSpace(line) == "---" {
			break
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, " ") {
			continue
		}
		out[strings.TrimSpace(k)] = oneLine(strings.Trim(strings.TrimSpace(v), `"'`))
	}
	return out
}

// firstLine is a file's first line of text after any frontmatter, without
// a heading's #s.
func firstLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	inFM := false
	for n := 0; sc.Scan() && n < 80; n++ {
		line := strings.TrimSpace(sc.Text())
		if n == 0 && line == "---" {
			inFM = true
			continue
		}
		if inFM {
			if line == "---" {
				inFM = false
			}
			continue
		}
		if line = strings.TrimSpace(strings.TrimLeft(line, "#")); line != "" {
			return oneLine(line)
		}
	}
	return ""
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 140 {
		s = string(r[:137]) + "..."
	}
	return s
}
