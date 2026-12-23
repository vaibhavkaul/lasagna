package doclinks

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Touch is a pull request or ticket a tool call changed, so it belongs with
// the work. A PR is known by its address (PRURL), by repo and number, or
// only by where it is: a number, branch or the current branch of the
// checkout at Dir, which the daemon looks up with gh.
type Touch struct {
	PRURL  string
	Repo   string // owner/name, when the call named it
	Number int
	// Branch is the PR's head branch to look up; with Number 0 and Branch
	// "", the current branch of Dir.
	Branch string
	Dir    string
	// Push is a git push: only an open PR for the pushed branch counts.
	Push bool
	// Ticket is a Jira issue key.
	Ticket string
}

// NeedsLookup reports whether the daemon has to ask gh which PR this is.
func (t Touch) NeedsLookup() bool {
	return t.Ticket == "" && t.PRURL == "" && (t.Repo == "" || t.Number == 0)
}

// URL is the PR's address when the call named it outright.
func (t Touch) URL() string {
	if t.PRURL != "" {
		return t.PRURL
	}
	if t.Repo != "" && t.Number > 0 {
		return "https://github.com/" + t.Repo + "/pull/" + strconv.Itoa(t.Number)
	}
	return ""
}

var (
	issueKey = regexp.MustCompile(`^[A-Z][A-Z0-9]+-\d+$`)
	number   = regexp.MustCompile(`^#?\d+$`)

	// gh pr subcommands that change a PR (or check one out to change it).
	prWrites = map[string]bool{"merge": true, "edit": true, "comment": true, "review": true, "ready": true,
		"close": true, "reopen": true, "checkout": true, "update-branch": true}
	// gh pr flags that take a value, so the value isn't read as the PR.
	ghValueFlags = map[string]bool{"-b": true, "--body": true, "-F": true, "--body-file": true, "-t": true, "--title": true,
		"-B": true, "--base": true, "-H": true, "--head": true, "-R": true, "--repo": true, "-m": true, "--milestone": true,
		"-a": true, "--assignee": true, "-r": true, "--reviewer": true, "-l": true, "--label": true,
		"--add-label": true, "--remove-label": true, "--add-reviewer": true, "--remove-reviewer": true,
		"--add-assignee": true, "--remove-assignee": true, "--add-project": true, "--remove-project": true,
		"--subject": true, "--author-email": true, "--match-head-commit": true, "-T": true, "--template": true, "-e": true}
	// acli jira workitem subcommands that change an issue.
	acliWrites = map[string]bool{"edit": true, "transition": true, "comment": true, "assign": true}

	// MCP tools that change a Jira issue, by their action's name.
	jiraWrite = regexp.MustCompile(`(?i)edit|transition|comment|update|assign|worklog`)
	// A new issue's key in a create call's response: its browse address,
	// or a "key" field (escaped when the JSON came as text).
	createdKey = regexp.MustCompile(`/browse/([A-Z][A-Z0-9]+-\d+)|\\?"key\\?"\s*:\s*\\?"([A-Z][A-Z0-9]+-\d+)`)
	// MCP tools that change a pull request.
	prWrite  = regexp.MustCompile(`(?i)update|merge|review|comment|edit|add|request|submit|create`)
	prObject = regexp.MustCompile(`(?i)pull[_-]?requests?`)
)

// Touches returns the PRs and tickets a tool call changed. Reads give
// nothing: a PR only viewed, a ticket only fetched. cwd is where the call
// ran, for commands that name no directory.
func Touches(tool string, input, response any, cwd string) []Touch {
	if tool == "Bash" {
		cmd, _ := field(input, "command")
		out := shellTouches(cmd, cwd)
		// What a command created is only in what it printed.
		for _, words := range commands(cmd) {
			switch {
			case len(words) >= 3 && words[0] == "gh" && words[1] == "pr" && words[2] == "create":
				if m := prURL.FindString(stringify(response)); m != "" {
					out = append(out, Touch{PRURL: m})
				}
			case len(words) >= 4 && words[0] == "acli" && words[1] == "jira" && words[2] == "workitem" && words[3] == "create":
				if k := newKey(response); k != "" {
					out = append(out, Touch{Ticket: k})
				}
			}
		}
		return out
	}
	name := tool
	if i := strings.LastIndex(name, "__"); i >= 0 {
		name = name[i+2:]
	}
	lower := strings.ToLower(name)
	var out []Touch
	isJira := strings.Contains(lower, "jira") || strings.Contains(lower, "issue")
	if isJira && strings.Contains(lower, "create") && !strings.Contains(lower, "comment") {
		if k := newKey(response); k != "" {
			out = append(out, Touch{Ticket: k})
		}
	} else if isJira && jiraWrite.MatchString(name) {
		for _, k := range []string{"issueIdOrKey", "issueKey", "issue_key", "key"} {
			if v, ok := field(input, k); ok && issueKey.MatchString(v) {
				out = append(out, Touch{Ticket: v})
				break
			}
		}
	}
	// "request" in pull_request is the object, not a verb.
	if strings.Contains(lower, "pull") && prWrite.MatchString(prObject.ReplaceAllString(name, "")) {
		owner, _ := field(input, "owner")
		repo, _ := field(input, "repo")
		n := intField(input, "pullNumber", "pull_number", "pull_request_number", "number")
		switch {
		case owner != "" && repo != "" && n > 0:
			out = append(out, Touch{Repo: owner + "/" + repo, Number: n})
		default:
			// A new PR's address comes back in the response.
			for _, s := range []string{stringify(response), stringify(input)} {
				if m := prURL.FindString(s); m != "" {
					out = append(out, Touch{PRURL: m})
					break
				}
			}
		}
	}
	return out
}

// newKey is the key of the issue a create call made, from its response.
func newKey(response any) string {
	m := createdKey.FindStringSubmatch(stringify(response))
	if m == nil {
		return ""
	}
	return m[1] + m[2]
}

func intField(v any, keys ...string) int {
	m, ok := v.(map[string]any)
	if !ok {
		return 0
	}
	for _, k := range keys {
		switch n := m[k].(type) {
		case float64:
			return int(n)
		case int:
			return n
		case string:
			if i, err := strconv.Atoi(strings.TrimPrefix(n, "#")); err == nil {
				return i
			}
		}
	}
	return 0
}

// shellTouches reads a shell command's gh pr writes, git pushes and acli
// issue changes, following `cd` and `git -C` for where each one runs.
func shellTouches(cmd, cwd string) []Touch {
	var out []Touch
	dir := cwd
	for _, words := range commands(cmd) {
		// Leading NAME=value assignments are environment, not the command.
		for len(words) > 0 && strings.Contains(words[0], "=") && !strings.HasPrefix(words[0], "-") {
			words = words[1:]
		}
		if len(words) == 0 {
			continue
		}
		switch words[0] {
		case "cd":
			if len(words) > 1 {
				dir = resolve(dir, words[1])
			}
		case "git":
			if t, ok := gitPush(words[1:], dir); ok {
				out = append(out, t)
			}
		case "gh":
			if t, ok := ghPR(words[1:], dir); ok {
				out = append(out, t)
			}
		case "acli":
			out = append(out, acliTickets(words[1:])...)
		}
	}
	return out
}

func resolve(base, dir string) string {
	if strings.HasPrefix(dir, "~/") {
		return dir // the daemon can't know the agent's HOME; leave it as given
	}
	if filepath.IsAbs(dir) || base == "" {
		return dir
	}
	return filepath.Join(base, dir)
}

// gitPush reads `git [-C dir] push [flags] [remote [refspec]]`.
func gitPush(args []string, dir string) (Touch, bool) {
	for len(args) >= 2 && args[0] == "-C" {
		dir = resolve(dir, args[1])
		args = args[2:]
	}
	if len(args) == 0 || args[0] != "push" {
		return Touch{}, false
	}
	var positional []string
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "-") {
			continue
		}
		positional = append(positional, a)
	}
	t := Touch{Push: true, Dir: dir}
	if len(positional) >= 2 {
		ref := strings.TrimPrefix(positional[1], "+")
		if i := strings.LastIndex(ref, ":"); i >= 0 {
			ref = ref[i+1:]
		}
		ref = strings.TrimPrefix(ref, "refs/heads/")
		if ref != "HEAD" {
			t.Branch = ref
		}
	}
	return t, true
}

// ghPR reads `gh pr <write> [pr] [-R owner/name]`.
func ghPR(args []string, dir string) (Touch, bool) {
	if len(args) < 2 || args[0] != "pr" || !prWrites[args[1]] {
		return Touch{}, false
	}
	t := Touch{Dir: dir}
	var target string
	rest := args[2:]
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		name, value, hasValue := strings.Cut(a, "=")
		switch {
		case name == "-R" || name == "--repo":
			if hasValue {
				t.Repo = value
			} else if i+1 < len(rest) {
				t.Repo = rest[i+1]
				i++
			}
		case ghValueFlags[name] && !hasValue:
			i++
		case strings.HasPrefix(a, "-"):
		case target == "":
			target = a
		}
	}
	t.Repo = strings.TrimPrefix(strings.TrimPrefix(t.Repo, "https://"), "github.com/")
	switch {
	case target == "":
	case number.MatchString(target):
		t.Number, _ = strconv.Atoi(strings.TrimPrefix(target, "#"))
	default:
		if _, _, u, ok := PullRequest(target); ok {
			t.PRURL = u
		} else {
			t.Branch = target
		}
	}
	return t, true
}

// acliTickets reads `acli jira workitem <write> ... --key KEY[,KEY]`.
func acliTickets(args []string) []Touch {
	if len(args) < 3 || args[0] != "jira" || args[1] != "workitem" || !acliWrites[args[2]] {
		return nil
	}
	var out []Touch
	seen := map[string]bool{}
	add := func(v string) {
		for _, k := range strings.Split(v, ",") {
			k = strings.TrimSpace(k)
			if issueKey.MatchString(k) && !seen[k] {
				seen[k] = true
				out = append(out, Touch{Ticket: k})
			}
		}
	}
	rest := args[3:]
	for i := 0; i < len(rest); i++ {
		name, value, hasValue := strings.Cut(rest[i], "=")
		switch {
		case name == "--key" || name == "-k":
			if hasValue {
				add(value)
			} else if i+1 < len(rest) {
				add(rest[i+1])
				i++
			}
		case strings.HasPrefix(rest[i], "-"):
			// Another flag; a value after it is that flag's, not a key, so
			// only exact keys are taken below.
		default:
			add(rest[i])
		}
	}
	return out
}

// commands splits a shell command line into its simple commands' words:
// at ;, &&, ||, | and newlines outside quotes, with quotes and backslash
// escapes removed. It is enough for reading what an agent ran, not a shell.
func commands(line string) [][]string {
	var (
		all   [][]string
		words []string
		cur   strings.Builder
		in    bool // cur holds a word, maybe empty ("")
		quote rune
	)
	endWord := func() {
		if in {
			words = append(words, cur.String())
			cur.Reset()
			in = false
		}
	}
	endCommand := func() {
		endWord()
		if len(words) > 0 {
			all = append(all, words)
		}
		words = nil
	}
	rs := []rune(line)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote != 0:
			switch {
			case r == quote:
				quote = 0
			case r == '\\' && quote == '"' && i+1 < len(rs):
				i++
				cur.WriteRune(rs[i])
			default:
				cur.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, in = r, true
		case r == '\\' && i+1 < len(rs):
			i++
			if rs[i] != '\n' {
				cur.WriteRune(rs[i])
				in = true
			}
		case r == ';' || r == '\n' || r == '|' || r == '&':
			endCommand()
			// && and || are one separator.
			if (r == '&' || r == '|') && i+1 < len(rs) && rs[i+1] == r {
				i++
			}
		case r == ' ' || r == '\t':
			endWord()
		default:
			cur.WriteRune(r)
			in = true
		}
	}
	endCommand()
	return all
}
