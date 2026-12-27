package daemon

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"mvdan.cc/sh/v3/syntax"
)

// A native hook may decline a direct checkout write or suggest repo_add.
// It must never grant permission, execute the proposed command, or trigger
// Claude's build routing. This is guidance for recognized calls, not a sandbox.
func nativeRepoGuard(w api.Work, cfg setup.Config, g api.Guard) api.GuardDecision {
	if w.Plain {
		return api.GuardDecision{}
	}
	deny := func(reason string) api.GuardDecision { return api.GuardDecision{Decision: "deny", Reason: reason} }
	check := func(path string) api.GuardDecision {
		if path == "" {
			return api.GuardDecision{}
		}
		path = abs(path, g.Cwd)
		for _, r := range w.Repos {
			if rel, err := filepath.Rel(r.Worktree, path); err == nil && filepath.IsLocal(rel) {
				return api.GuardDecision{}
			}
		}
		repo, _, known := inCheckout(cfg, path)
		name := repo.Name
		if !known {
			root, ok := mainCheckout(path)
			if !ok {
				return api.GuardDecision{}
			}
			name = filepath.Base(root)
		}
		return deny(fmt.Sprintf("This would modify the shared checkout of %s. Call Lasagna repo_add with its GitHub URL or local name and use the returned worktree for writes.", name))
	}
	if cwd, _ := g.Input["workdir"].(string); cwd != "" {
		g.Cwd = abs(cwd, g.Cwd)
	}
	cmd, _ := g.Input["command"].(string)
	switch strings.ToLower(g.Tool) {
	case "bash", "shell":
		if githubClone(cmd, expandHome(cfg.Workdir)) {
			return deny("Use Lasagna repo_add with the full GitHub repo or pull request URL. It clones into the configured code folder and gives this work an isolated worktree. Run any remaining steps there.")
		}
		if gitWrite.MatchString(cmd) {
			dir := g.Cwd
			if m := gitDashC.FindStringSubmatch(cmd); m != nil {
				dir = abs(unquote(m[1]), g.Cwd)
			} else if m := leadCd.FindStringSubmatch(cmd); m != nil {
				dir = abs(unquote(m[1]), g.Cwd)
			}
			return check(dir)
		}
	case "write", "edit", "write_file", "edit_file":
		for _, key := range []string{"file_path", "path"} {
			if path, _ := g.Input[key].(string); path != "" {
				return check(path)
			}
		}
	case "apply_patch", "applypatch":
		if cmd == "" {
			cmd, _ = g.Input["patch"].(string)
		}
		for line := range strings.SplitSeq(cmd, "\n") {
			for _, prefix := range []string{"*** Add File: ", "*** Update File: ", "*** Delete File: ", "*** Move to: "} {
				if path, ok := strings.CutPrefix(line, prefix); ok {
					if d := check(strings.TrimSpace(path)); d.Decision != "" {
						return d
					}
				}
			}
		}
	}
	return api.GuardDecision{}
}

// Parse shell syntax without expansion so quoted documentation, comments,
// and heredoc data are never mistaken for commands. Limit intervention to
// recognizable GitHub checkouts. Local mirrors and other hosts are untouched.
func githubClone(command, code string) bool {
	if code == "" || !strings.Contains(command, "clone") {
		return false
	}
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return false
	}
	blocked := false
	syntax.Walk(file, func(n syntax.Node) bool {
		if blocked {
			return false
		}
		call, ok := n.(*syntax.CallExpr)
		if !ok || len(call.Args) < 3 {
			return true
		}
		args := call.Args
		if args[0].Lit() == "command" {
			args = args[1:]
		}
		exe := filepath.Base(args[0].Lit())
		if exe == "git" {
			args = args[1:]
			// Global options precede the subcommand, e.g. git -C /tmp clone …
			for len(args) > 0 {
				opt := args[0].Lit()
				if opt == "-C" || opt == "-c" || opt == "--git-dir" || opt == "--work-tree" || opt == "--config-env" {
					if len(args) < 2 {
						return true
					}
					args = args[2:]
				} else if strings.HasPrefix(opt, "-") {
					args = args[1:]
				} else {
					break
				}
			}
		}
		switch {
		case exe == "gh" && len(args) >= 3 && args[1].Lit() == "repo" && args[2].Lit() == "clone":
			args = args[3:]
		case exe == "git" && len(args) > 0 && args[0].Lit() == "clone":
			args = args[1:]
		default:
			return true
		}
		for i, arg := range args {
			literal := strings.Trim(command[arg.Pos().Offset():arg.End().Offset()], "'\x22")
			if exe == "gh" && strings.Count(literal, "/") == 1 {
				literal = "https://github.com/" + literal
			}
			if _, ok := githubAddress(httpsOrigin(literal)); !ok {
				continue
			}
			if i+1 < len(args) {
				dest := args[i+1]
				path := strings.Trim(command[dest.Pos().Offset():dest.End().Offset()], "'\x22")
				if filepath.Dir(expandHome(path)) == filepath.Clean(code) {
					return true
				}
			}
			blocked = true
			break
		}
		return !blocked
	})
	return blocked
}
