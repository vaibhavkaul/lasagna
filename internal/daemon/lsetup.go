package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudesetup"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
	"github.com/vaibhavkaul/lasagna/internal/worktree"
)

// The Repos, Claude setup and Check stages of a Lasagna machine. Repos are
// cloned from the Mac checkout's origin (over the box's own GitHub
// sign-in); a git-crypt key or a .env file goes along only when it's
// chosen, one by one. The Claude setup copies the items ticked from the
// Mac's ~/.claude. Check runs setup's checks on the box without a
// terminal.

var (
	safeRepo = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	envFile  = regexp.MustCompile(`^\.env[A-Za-z0-9._-]*$`)
	scpLike  = regexp.MustCompile(`^(?:ssh://)?git@([^:/]+)[:/](.+)$`)
)

// httpsOrigin turns a git origin into an https URL the box can clone with
// its gh sign-in (git@github.com:org/repo.git -> https://github.com/org/repo.git).
func httpsOrigin(origin string) string {
	if m := scpLike.FindStringSubmatch(origin); m != nil {
		return "https://" + m[1] + "/" + m[2]
	}
	return origin
}

// RepoOptions lists this Mac's repos for a machine's Repos stage.
func (s *Server) RepoOptions() []api.RepoOption {
	out := []api.RepoOption{}
	for _, r := range s.Repos() {
		o := api.RepoOption{Name: r.Name}
		if b, err := exec.Command("git", "-C", r.Path, "remote", "get-url", "origin").Output(); err == nil {
			o.Origin = strings.TrimSpace(string(b))
		}
		if repo, err := worktree.Open(r.Path); err == nil && repo.UsesGitCrypt() {
			o.GitCrypt, o.Unlocked = true, repo.Unlocked()
		}
		entries, _ := os.ReadDir(r.Path)
		for _, e := range entries {
			if e.Type().IsRegular() && envFile.MatchString(e.Name()) {
				o.EnvFiles = append(o.EnvFiles, e.Name())
			}
		}
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (s *Server) repoOptionsHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.RepoOptions())
}

// CloneRepos is the Repos stage: each chosen repo cloned (or left as it
// is when it's there), trusted with mise, unlocked with its git-crypt key
// when that was chosen, and given the .env files chosen. The box's Lasagna
// config is then refreshed so its works can use them. An empty list
// finishes the stage with none.
func (s *Server) CloneRepos(ctx context.Context, provider, id string, req api.MachineRepos) (api.MachineSetup, error) {
	p, _, err := s.findMachine(provider, id)
	if err != nil {
		return api.MachineSetup{}, err
	}
	if err := s.needConnected(id); err != nil {
		return api.MachineSetup{}, err
	}
	paths := map[string]string{}
	for _, r := range s.Repos() {
		paths[r.Name] = r.Path
	}
	for _, r := range req.Repos {
		if !safeRepo.MatchString(r.Name) || paths[r.Name] == "" {
			return api.MachineSetup{}, fmt.Errorf("no repo %q in this Mac's work dir", r.Name)
		}
		for _, f := range r.EnvFiles {
			if !envFile.MatchString(f) {
				return api.MachineSetup{}, fmt.Errorf("%q isn't a .env file", f)
			}
		}
	}
	if len(req.Repos) > 0 {
		if gh, _ := s.probeSignIn(ctx, p, id); !gh {
			return api.MachineSetup{}, errors.New("sign it in to GitHub first: the repos are cloned with its own sign-in")
		}
	}
	s.setStage(id, api.StageRepos, func(st *api.MachineStage) { st.State, st.Error = api.StageRunning, "" })
	var done []string
	for i, r := range req.Repos {
		s.setStage(id, api.StageRepos, func(st *api.MachineStage) {
			st.Step = fmt.Sprintf("%d/%d cloning %s", i+1, len(req.Repos), r.Name)
		})
		if err := s.cloneRepo(ctx, p, id, paths[r.Name], r); err != nil {
			return s.machineSetup(provider, id), s.failStage(id, api.StageRepos, fmt.Errorf("%s: %w", r.Name, err), "")
		}
		done = append(done, r.Name)
	}
	if len(done) > 0 {
		// The box's config lists the repos its works can use.
		_, _ = s.boxSSH(ctx, p, id, `lasagna setup "$HOME/`+cloud.MachineWorkdir+`" </dev/null >/dev/null 2>&1; true`, nil)
	}
	s.updateBox(id, func(r *boxRecord) { r.Machine.Repos = mergeNames(r.Machine.Repos, done) })
	s.setStage(id, api.StageRepos, func(st *api.MachineStage) {
		st.State, st.Step, st.Detail = api.StageDone, "", fmt.Sprintf("%d repos", len(done))
		if len(done) > 0 {
			st.Detail = strings.Join(done, ", ")
		}
	})
	s.kickMachine(id)
	return s.machineSetup(provider, id), nil
}

func mergeNames(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range append(a, b...) {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	sort.Strings(out)
	return out
}

func (s *Server) cloneRepo(ctx context.Context, p cloud.Provider, id, path string, r api.MachineRepo) error {
	b, err := exec.Command("git", "-C", path, "remote", "get-url", "origin").Output()
	origin := strings.TrimSpace(string(b))
	if err != nil || origin == "" {
		return errors.New("its checkout on this Mac has no origin to clone from")
	}
	dir := `"$HOME/` + cloud.MachineWorkdir + `/` + r.Name + `"`
	clone := `mkdir -p "$HOME/` + cloud.MachineWorkdir + `" && if [ -d ` + dir + `/.git ]; then echo present; else git clone -q ` +
		shellQuote(httpsOrigin(origin)) + ` ` + dir + `; fi && cd ` + dir +
		` && { [ -f mise.toml ] || [ -f .mise.toml ] || [ -f .tool-versions ]; } && mise trust -q >/dev/null 2>&1; true`
	if out, err := s.boxSSH(ctx, p, id, clone, nil); err != nil {
		return fmt.Errorf("git clone failed: %s", tail(out, 4))
	}
	if r.GitCryptKey {
		key, err := exportGitCryptKey(path)
		if err != nil {
			return err
		}
		unlock := `umask 077 && mkdir -p "$HOME/.lasagna/keys" && k="$HOME/.lasagna/keys/` + r.Name + `.key" && cat > "$k" && ` +
			`cd ` + dir + ` && { git-crypt unlock "$k"; rc=$?; rm -f "$k"; exit $rc; }`
		if out, err := s.boxSSH(ctx, p, id, unlock, bytes.NewReader(key)); err != nil {
			return fmt.Errorf("git-crypt unlock failed: %s", tail(out, 4))
		}
	}
	for _, f := range r.EnvFiles {
		body, err := os.ReadFile(filepath.Join(path, f))
		if err != nil {
			return err
		}
		if _, err := s.boxSSH(ctx, p, id, `umask 077 && cat > `+dir+`/`+f, bytes.NewReader(body)); err != nil {
			return fmt.Errorf("copying %s failed", f)
		}
	}
	return nil
}

// exportGitCryptKey reads a repo's git-crypt key on this Mac, through a
// file only this user can read, removed at once.
func exportGitCryptKey(path string) ([]byte, error) {
	dir, err := os.MkdirTemp("", "lasagna-key-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	f := filepath.Join(dir, "key")
	cmd := exec.Command("git-crypt", "export-key", f)
	cmd.Dir = path
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("git-crypt export-key: %s", strings.TrimSpace(string(out)))
	}
	return os.ReadFile(f)
}

func (s *Server) machineReposHandler(w http.ResponseWriter, r *http.Request) {
	var req api.MachineRepos
	if err := decode(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out, err := s.CloneRepos(r.Context(), r.PathValue("provider"), r.PathValue("id"), req)
	reply(w, http.StatusOK, out, err)
}

// ---- Claude setup ----

func (s *Server) claudeHome() claudesetup.Home {
	home, _ := os.UserHomeDir()
	return claudesetup.Home(home)
}

func (s *Server) claudeInventoryHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, claudesetup.Inventory(s.claudeHome()))
}

// CopyClaude is the Claude setup stage: the chosen items from this Mac's
// ~/.claude copied to the machine (files unpacked into its ~/.claude,
// permissions and hooks merged into its settings.json, MCP servers into
// its ~/.claude.json) and the chosen plugins reinstalled from their
// marketplaces. Nothing else goes; an empty list finishes the stage.
func (s *Server) CopyClaude(ctx context.Context, provider, id string, req api.CopyClaude) (api.MachineSetup, error) {
	p, _, err := s.findMachine(provider, id)
	if err != nil {
		return api.MachineSetup{}, err
	}
	if err := s.needConnected(id); err != nil {
		return api.MachineSetup{}, err
	}
	c, err := claudesetup.Build(s.claudeHome(), req.Items)
	if err != nil {
		return api.MachineSetup{}, err
	}
	fail := func(err error) (api.MachineSetup, error) {
		return s.machineSetup(provider, id), s.failStage(id, api.StageClaude, err, "")
	}
	s.setStage(id, api.StageClaude, func(st *api.MachineStage) { st.State, st.Error, st.Step = api.StageRunning, "", "copying files" })
	if len(c.Files) > 0 {
		if out, err := s.boxSSH(ctx, p, id, `mkdir -p "$HOME/.claude" && tar -xzf - -C "$HOME/.claude"`, bytes.NewReader(c.Files)); err != nil {
			return fail(fmt.Errorf("unpacking the files failed: %s", tail(out, 3)))
		}
	}
	if len(c.Settings) > 0 {
		s.setStage(id, api.StageClaude, func(st *api.MachineStage) { st.Step = "merging settings.json" })
		if err := s.mergeRemoteJSON(ctx, p, id, `$HOME/.claude/settings.json`, func(cur []byte) ([]byte, error) {
			return claudesetup.MergeSettings(cur, c.Settings)
		}); err != nil {
			return fail(err)
		}
	}
	if len(c.MCP) > 0 {
		s.setStage(id, api.StageClaude, func(st *api.MachineStage) { st.Step = "adding MCP servers" })
		if err := s.mergeRemoteJSON(ctx, p, id, `$HOME/.claude.json`, func(cur []byte) ([]byte, error) {
			return claudesetup.MergeMCP(cur, c.MCP)
		}); err != nil {
			return fail(err)
		}
	}
	for i, pl := range c.Plugins {
		s.setStage(id, api.StageClaude, func(st *api.MachineStage) {
			st.Step = fmt.Sprintf("%d/%d installing plugin %s", i+1, len(c.Plugins), pl.Name)
		})
		if pl.Source == "" {
			continue
		}
		cmd := `claude plugin marketplace add ` + shellQuote(pl.Source) + ` >/dev/null 2>&1; claude plugin install ` +
			shellQuote(pl.Name+"@"+pl.Marketplace) + ` </dev/null`
		if out, err := s.boxSSH(ctx, p, id, cmd, nil); err != nil {
			return fail(fmt.Errorf("installing plugin %s failed: %s", pl.Name, tail(out, 3)))
		}
	}
	s.updateBox(id, func(r *boxRecord) { r.Machine.Claude = mergeNames(r.Machine.Claude, c.Names) })
	s.setStage(id, api.StageClaude, func(st *api.MachineStage) {
		st.State, st.Step, st.Detail = api.StageDone, "", fmt.Sprintf("%d items", len(c.Names))
	})
	s.kickMachine(id)
	return s.machineSetup(provider, id), nil
}

// mergeRemoteJSON reads a JSON file on the box, changes it here, and
// writes it back whole (readable by the box's user only).
func (s *Server) mergeRemoteJSON(ctx context.Context, p cloud.Provider, id, path string, f func([]byte) ([]byte, error)) error {
	cur, err := s.boxSSH(ctx, p, id, `cat "`+path+`" 2>/dev/null; true`, nil)
	if err != nil {
		return err
	}
	next, err := f([]byte(cur))
	if err != nil {
		return err
	}
	_, err = s.boxSSH(ctx, p, id, `umask 077 && mkdir -p "$(dirname "`+path+`")" && cat > "`+path+`.new" && mv "`+path+`.new" "`+path+`"`, bytes.NewReader(next))
	return err
}

func (s *Server) machineClaudeHandler(w http.ResponseWriter, r *http.Request) {
	var req api.CopyClaude
	if err := decode(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out, err := s.CopyClaude(r.Context(), r.PathValue("provider"), r.PathValue("id"), req)
	reply(w, http.StatusOK, out, err)
}

// ---- Check ----

// machineCheck is the Check stage: setup's checks run on the box, with
// Mutagen and Jira optional there. A failing check that isn't optional
// leaves the stage failed with its fixes.
func (s *Server) machineCheck(id string) error {
	rec, _ := s.boxRecord(id)
	p := s.machineProvider(rec.Provider)
	if p == nil {
		return errors.New(rec.Provider + " isn't set up")
	}
	s.setStage(id, api.StageCheck, func(st *api.MachineStage) {
		st.State, st.Step, st.Error = api.StageRunning, "running the setup checks", ""
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := s.boxSSH(ctx, p, id, cloud.LasagnaBin+" setup --checks-json --cloud", nil)
	if err != nil {
		return s.failStage(id, api.StageCheck, errors.New("the checks didn't run"), tail(out, 10))
	}
	var checks []api.MachineCheck
	if err := json.Unmarshal([]byte(lastLine(out)), &checks); err != nil {
		return s.failStage(id, api.StageCheck, errors.New("the checks' answer wasn't JSON"), tail(out, 10))
	}
	s.updateBox(id, func(r *boxRecord) { r.Machine.Checks = checks })
	var failing, optional []string
	for _, c := range checks {
		switch {
		case c.OK:
		case c.Optional:
			optional = append(optional, c.Name)
		default:
			failing = append(failing, c.Name)
		}
	}
	if len(failing) > 0 {
		return s.failStage(id, api.StageCheck, fmt.Errorf("to fix: %s", strings.Join(failing, ", ")), "")
	}
	s.setStage(id, api.StageCheck, func(st *api.MachineStage) {
		st.State, st.Step, st.Detail = api.StageDone, "", "ready for work"
		if len(optional) > 0 {
			st.Detail += " (optional: " + strings.Join(optional, ", ") + ")"
		}
	})
	return nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

func (s *Server) machineCheckHandler(w http.ResponseWriter, r *http.Request) {
	provider, id := r.PathValue("provider"), r.PathValue("id")
	if _, _, err := s.findMachine(provider, id); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if err := s.needConnected(id); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	_ = s.machineCheck(id)
	writeJSON(w, http.StatusOK, s.machineSetup(provider, id))
}

// FixCheck runs a failing check's fix on the machine (as the last check
// run reported it: apt on Linux), then runs the checks again.
func (s *Server) FixCheck(ctx context.Context, provider, id, name string) (api.MachineSetup, error) {
	p, rec, err := s.findMachine(provider, id)
	if err != nil {
		return api.MachineSetup{}, err
	}
	var fix string
	for _, c := range rec.Machine.Checks {
		if c.Name == name && !c.OK {
			fix = c.Fix
		}
	}
	if fix == "" {
		return api.MachineSetup{}, fmt.Errorf("no failing check %q with a fix to run", name)
	}
	if strings.HasPrefix(fix, "sudo ") {
		fix = `if [ "$(id -u)" = 0 ]; then ` + strings.TrimPrefix(fix, "sudo ") + `; else ` + strings.Replace(fix, "sudo ", "sudo -n ", 1) + `; fi`
	}
	out, err := s.boxSSH(ctx, p, id, "export DEBIAN_FRONTEND=noninteractive; "+fix+" </dev/null", nil)
	_ = s.machineCheck(id)
	if err != nil {
		return s.machineSetup(provider, id), fmt.Errorf("the fix failed: %s", tail(out, 5))
	}
	return s.machineSetup(provider, id), nil
}

func (s *Server) machineFixHandler(w http.ResponseWriter, r *http.Request) {
	var req api.FixCheck
	if err := decode(r, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out, err := s.FixCheck(r.Context(), r.PathValue("provider"), r.PathValue("id"), req.Name)
	reply(w, http.StatusOK, out, err)
}
