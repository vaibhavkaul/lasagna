// Package boxsync runs a work's heavy commands on a build box: it decides
// which Bash commands go there, keeps the work's worktrees in sync with the
// box through Lasagna's own Mutagen daemon, and writes the ssh setup Mutagen
// and `lasagna box exec` use to reach it. No model runs on a box: Claude
// stays on the Mac, and only commands travel.
package boxsync

import (
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Heavy is what goes to a build box: builds, installs, tests and type
// checks. Each entry is a program, optionally with the subcommands that
// count (none listed: every use counts).
var Heavy = map[string][]string{
	"gradle":  nil,
	"gradlew": nil,
	"mvn":     nil,
	"mvnw":    nil,
	"npm":     {"install", "i", "ci", "test", "t", "run", "run-script", "build", "exec", "rebuild"},
	"pnpm":    {"install", "i", "add", "test", "t", "run", "build", "exec", "dlx", "rebuild"},
	"yarn":    {"", "install", "add", "test", "run", "build", "exec", "dlx"},
	"npx":     nil,
	"tsc":     nil,
	"jest":    nil,
	"vitest":  nil,
	"pytest":  nil,
	"go":      {"build", "test", "vet", "run", "generate"},
	"cargo":   {"build", "test", "check", "run", "clippy", "bench"},
	"make":    nil,
	"mise":    {"run", "exec", "install"},
	"tox":     nil,
	"nox":     nil,
	"bundle":  {"exec", "install"},
	"rspec":   nil,
	"rake":    nil,
	"bazel":   nil,
	"ctest":   nil,
	"cmake":   nil,
	"turbo":   nil,
	"nx":      nil,
	"ktlint":  nil,
	"detekt":  nil,
	"eslint":  nil,
	"poetry":  {"install", "run"},
	"uv":      {"run", "sync", "pip"},
	"python":  {"-m"},
	"python3": {"-m"},
	"bun":     {"install", "i", "add", "test", "run", "build", "x"},
	"bunx":    nil,
	"deno":    {"test", "run", "task", "compile", "install", "check", "bench"},
	"dotnet":  {"build", "test", "run", "restore", "publish", "pack"},
}

// Rules tune which commands count as heavy: Extra adds programs (every use
// counts), Off takes Lasagna's own ones out, and Docker says the box runs
// Docker, so docker commands go there too.
type Rules struct {
	Extra  []string
	Off    []string
	Docker bool
}

// DefaultNames is the programs in Heavy, sorted.
func DefaultNames() []string {
	names := make([]string, 0, len(Heavy))
	for n := range Heavy {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// MacOnlyNames is the programs in MacOnly, sorted.
func MacOnlyNames() []string {
	names := make([]string, 0, len(MacOnly))
	for n := range MacOnly {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// MacOnly runs only on this Mac: credentials, the Mac itself, or files
// outside the work. A line that uses one stays local whole.
var MacOnly = map[string]bool{
	"git": true, "gh": true, "open": true, "pbcopy": true, "pbpaste": true, "osascript": true,
	"brew": true, "aws": true, "gcloud": true, "az": true, "op": true, "security": true,
	"xcrun": true, "xcodebuild": true, "pod": true, "simctl": true, "docker": true,
	"ssh": true, "scp": true, "rsync": true, "curl": true, "wget": true, "lasagna": true,
	"claude": true, "codex": true, "agy": true, "brigade": true, "acli": true, "say": true,
	"snyk": true,
}

// dockerProgs need the Mac's Docker, unless the box has its own: then
// they run there, next to the builds that use them.
var dockerProgs = map[string]bool{"docker": true, "docker-compose": true}

// LocalEnv, set on a command (`LASAGNA_LOCAL=1 npm test`), keeps it on
// this Mac.
const LocalEnv = "LASAGNA_LOCAL"

// macTask matches a script that builds an iOS app or installs its pods.
var macTask = regexp.MustCompile(`(?i)(?:^|\s)(?:run[-:]ios|ios|pod-?install)(?:\s|$)`)

// lightModules are `python -m` modules that are no work at all.
var lightModules = map[string]bool{"json.tool": true, "http.server": true, "base64": true, "calendar": true, "zipfile": true, "tarfile": true, "webbrowser": true}

// Decision is where a command runs, and why when that's worth saying.
type Decision struct {
	Remote bool
	// Reason says why a command that looked heavy stays here.
	Reason string
	// Command is what to run on the box when it differs from the line
	// given: a `zsh -lc '…'` wrapper unwrapped, without the Mac's own
	// `eval "$(mise activate zsh)"`, since the box's shell has mise.
	Command string
}

// wrapper matches a line that is one shell running one quoted script:
// zsh -lc '…', bash -c "…", sh -c '…'.
var wrapper = regexp.MustCompile(`^(?:/bin/|/usr/bin/)?(?:zsh|bash|sh)\s+(?:-[a-zA-Z]+\s+)*-?[a-zA-Z]*c[a-zA-Z]*\s+(?:'([^']*)'|"((?:[^"\\]|\\.)*)")\s*$`)

// miseActivate is the Mac shell's mise setup, which the box doesn't need.
var miseActivate = regexp.MustCompile(`eval\s+"\$\((?:[^)]*/)?mise activate \w+\)"\s*(?:;|&&)?\s*`)

// unwrap returns the script inside a single `zsh -lc '…'` style wrapper,
// with the mise setup dropped, or the line itself.
func unwrap(line string) (string, bool) {
	m := wrapper.FindStringSubmatch(line)
	if m == nil {
		return line, false
	}
	inner := m[1]
	if inner == "" && m[2] != "" {
		inner = strings.NewReplacer(`\"`, `"`, `\\`, `\`).Replace(m[2])
	}
	inner = strings.TrimSpace(miseActivate.ReplaceAllString(inner, ""))
	if inner == "" {
		return line, false
	}
	return inner, true
}

// separators split a shell line into its simple commands.
var separators = regexp.MustCompile(`&&|\|\||;|\||&|\n`)

// RouteWith decides where command runs for a work whose builds go to a
// box. cwd is the agent's directory; worktrees are the work's own
// worktrees, the only places synced to the box; r holds the heavy commands
// (the repo's config build_box.heavy and the person's own) and whether the
// box runs Docker. A line goes to the box when it has a heavy command and
// nothing that needs this Mac.
func RouteWith(command, cwd string, worktrees []string, r Rules) Decision {
	docker := r.Docker
	line := strings.TrimSpace(command)
	if line == "" {
		return Decision{}
	}
	if strings.HasPrefix(line, LocalEnv+"=") {
		return Decision{}
	}
	if !Inside(cwd, worktrees) {
		return Decision{}
	}
	if inner, ok := unwrap(line); ok {
		d := RouteWith(inner, cwd, worktrees, r)
		if d.Remote && d.Command == "" {
			d.Command = inner
		}
		return d
	}
	heavy := false
	for _, part := range separators.Split(line, -1) {
		words := fields(part)
		if len(words) == 0 {
			continue
		}
		prog := filepath.Base(words[0])
		if docker && dockerProgs[prog] {
			heavy = true
			continue
		}
		if len(words) > 1 && macTask.MatchString(strings.Join(words[1:], " ")) {
			// Builds or installs for an iOS app: Xcode's side of it is here.
			return Decision{}
		}
		if MacOnly[prog] {
			if heavy || anyHeavy(line, r) {
				return Decision{Reason: "it also runs " + prog + ", which needs this Mac"}
			}
			return Decision{}
		}
		for _, w := range words[1:] {
			if outside(w, cwd, worktrees) {
				if heavy || anyHeavy(line, r) {
					return Decision{Reason: "it touches " + w + ", which is outside this work's worktrees and isn't on the box"}
				}
				return Decision{}
			}
		}
		if isHeavy(prog, words[1:], r) {
			heavy = true
		}
	}
	return Decision{Remote: heavy}
}

func anyHeavy(line string, r Rules) bool {
	for _, part := range separators.Split(line, -1) {
		words := fields(part)
		if len(words) > 0 && isHeavy(filepath.Base(words[0]), words[1:], r) {
			return true
		}
	}
	return false
}

func isHeavy(prog string, args []string, r Rules) bool {
	for _, e := range r.Extra {
		if prog == e {
			return true
		}
	}
	name := strings.TrimPrefix(prog, "./")
	for _, o := range r.Off {
		if name == o {
			return false
		}
	}
	subs, ok := Heavy[name]
	if !ok {
		return false
	}
	if subs == nil {
		return true
	}
	if len(args) > 1 && args[0] == "-m" && lightModules[args[1]] {
		return false
	}
	first := ""
	for _, a := range args {
		if !strings.HasPrefix(a, "-") || a == "-m" {
			first = a
			break
		}
	}
	for _, s := range subs {
		if s == first {
			return true
		}
	}
	return false
}

// runners start a tool they fetch or find, given after these subcommands
// (none: right after the program).
var runners = map[string][]string{
	"npx": nil, "bunx": nil, "npm": {"exec", "x"}, "pnpm": {"exec", "dlx"}, "yarn": {"exec", "dlx"},
	"bun": {"x"}, "mise": {"exec", "x"},
}

// macTool sees through a runner to a tool that needs this Mac, such as
// `npx -y snyk@latest code test`: it returns that tool's own words, or ws.
func macTool(ws []string) []string {
	subs, ok := runners[filepath.Base(ws[0])]
	rest := ws[1:]
	if !ok || subs != nil && (len(rest) == 0 || !slices.Contains(subs, rest[0])) {
		return ws
	}
	if subs != nil {
		rest = rest[1:]
	}
	if i := slices.Index(rest, "--"); i >= 0 {
		rest = rest[i+1:]
	}
	for len(rest) > 0 && strings.HasPrefix(rest[0], "-") {
		if (rest[0] == "-p" || rest[0] == "--package") && len(rest) > 1 {
			rest = rest[1:]
		}
		rest = rest[1:]
	}
	if len(rest) == 0 {
		return ws
	}
	tool, _, _ := strings.Cut(rest[0], "@")
	if inner := macTool(append([]string{tool}, rest[1:]...)); tool != "" && MacOnly[filepath.Base(inner[0])] {
		return inner
	}
	return ws
}

// fields splits a simple command into words, dropping leading VAR=value
// assignments and a leading cd's target (cd moves within the line, and
// the box has the same layout). Quotes are kept as typed: Route only reads
// program names and path-looking words.
func fields(part string) []string {
	ws := strings.Fields(part)
	for len(ws) > 0 && strings.Contains(ws[0], "=") && !strings.HasPrefix(ws[0], "-") && !strings.HasPrefix(ws[0], "/") {
		ws = ws[1:]
	}
	if len(ws) > 0 && (ws[0] == "cd" || ws[0] == "pushd") {
		return nil
	}
	if len(ws) > 0 && (ws[0] == "time" || ws[0] == "env" || ws[0] == "nice") {
		ws = ws[1:]
	}
	if len(ws) == 0 {
		return nil
	}
	return macTool(ws)
}

// Inside reports whether dir is in one of the worktrees.
func Inside(dir string, worktrees []string) bool {
	dir = filepath.Clean(dir)
	for _, w := range worktrees {
		w = filepath.Clean(w)
		if dir == w || strings.HasPrefix(dir, w+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// outside reports whether word is a path that leaves the work's worktrees:
// an absolute or home path not inside one, or a redirect target such as
// >/tmp/x.log.
func outside(word, cwd string, worktrees []string) bool {
	w := strings.Trim(word, `"'`)
	w = strings.TrimLeft(w, "<>&012")
	switch {
	case strings.HasPrefix(w, "~/"), w == "~":
		return true
	case strings.HasPrefix(w, "/"):
		if w == "/dev/null" || strings.HasPrefix(w, "/dev/") {
			return false
		}
		return !Inside(w, worktrees)
	case strings.HasPrefix(w, "../"):
		return !Inside(filepath.Join(cwd, w), worktrees)
	}
	return false
}

// Commands is each simple command of a shell line, as words, the way the
// router reads them: `zsh -lc '…'` style wrappers unwrapped (nested ones
// too), leading VAR=value, env, time and nice dropped, cd parts left out.
func Commands(line string) [][]string {
	line = strings.TrimSpace(line)
	if inner, ok := unwrap(line); ok {
		return Commands(inner)
	}
	var out [][]string
	for _, part := range separators.Split(line, -1) {
		part = strings.TrimSpace(part)
		if inner, ok := unwrap(part); ok {
			out = append(out, Commands(inner)...)
			continue
		}
		if ws := fields(part); len(ws) > 0 {
			out = append(out, ws)
		}
	}
	return out
}
