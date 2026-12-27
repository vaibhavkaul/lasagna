package daemon

import (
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
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/worktree"
)

// Repos come to a machine when a work first needs them there: a work
// moved to it, or its agent asking for a repo it lacks. The repo is cloned
// into the machine's code folder (Your Lasagna) with its own GitHub
// sign-in, its tools installed with mise, and registered. The main then
// offers to copy the repo's git-crypt key and .env files from its own
// checkout, as a question on the work; they go in the request body.

var (
	safeRepo = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
	envFile  = regexp.MustCompile(`^\.env[A-Za-z0-9._-]*$`)
	scpLike  = regexp.MustCompile(`^(?:ssh://)?git@([^:/]+)[:/](.+)$`)
)

const cloneTimeout = 10 * time.Minute

// httpsOrigin turns a git origin into an https URL a machine can clone
// with its gh sign-in (git@github.com:org/repo.git -> https://github.com/org/repo.git).
func httpsOrigin(origin string) string {
	if m := scpLike.FindStringSubmatch(origin); m != nil {
		return "https://" + m[1] + "/" + m[2]
	}
	return origin
}

// originOf is a checkout's origin remote, or "".
func originOf(path string) string {
	b, err := exec.Command("git", "-C", path, "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// repoFor is the repo name on this machine, cloned from origin into the
// code folder when this machine doesn't have it yet (cloned says so).
func (s *Server) repoFor(name, origin string) (setup.Repo, bool, error) {
	return s.repoForWithTools(name, origin, true)
}

func (s *Server) repoForWithTools(name, origin string, setupTools bool) (repo setup.Repo, cloned bool, err error) {
	if r, ok := s.config().Repo(name); ok {
		return r, false, nil
	}
	if !safeRepo.MatchString(name) || !workdirRepoName(name) {
		return setup.Repo{}, false, badRequestf("%q isn't a repo name Lasagna can clone", name)
	}
	if origin == "" {
		return setup.Repo{}, false, badRequestf("this machine has no %s repo, and Lasagna doesn't know where to clone it from", name)
	}
	code := s.config().Workdir
	if code == "" {
		return setup.Repo{}, false, badRequestf("%s needs the %s repo, but it has no code folder to clone it into: set Where your code lives in Your Lasagna on %s first", MachineName(), name, MachineName())
	}
	code, err = existingCodeFolder(code)
	if err != nil {
		return setup.Repo{}, false, err
	}
	dest := filepath.Join(code, name)
	err = os.Mkdir(dest, 0o755)
	switch {
	case errors.Is(err, os.ErrExist):
		if !workdirMainCheckout(dest) || !sameCloneOrigin(originOf(dest), origin) {
			return setup.Repo{}, false, badRequestf("%s is in the way of cloning %s there", dest, name)
		}
	case err != nil:
		return setup.Repo{}, false, fmt.Errorf("reserving the clone folder %s: %w", dest, err)
	default:
		url := origin
		var args []string
		if exec.Command("gh", "auth", "status").Run() == nil {
			if !setupTools && strings.HasPrefix(origin, "https://github.com/") {
				args = append(args, "-c", "credential.https://github.com.helper=!gh auth git-credential")
			}
			url = httpsOrigin(origin)
		}
		ctx, cancel := context.WithTimeout(context.Background(), cloneTimeout)
		defer cancel()
		args = append(args, "clone", "--quiet", "--", url, dest)
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			// Only remove the empty reservation. Git cleans up its own files.
			_ = os.Remove(dest)
			return setup.Repo{}, false, badRequestf("cloning %s on %s failed: %s. If it can't reach the repo, sign it in to GitHub (gh auth login)", name, MachineName(), tail(string(out), 3))
		}
		cloned = true
	}
	if setupTools {
		installTools(dest)
	}
	err = s.updateConfig(true, func(c *setup.Config) error {
		repo = learnRepo(c, dest)
		return nil
	})
	return repo, cloned, err
}

// sameCloneOrigin recognizes the SSH and HTTPS aliases used when cloning.
func sameCloneOrigin(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = httpsOrigin(a), httpsOrigin(b)
	if strings.HasPrefix(a, "https://") && strings.HasPrefix(b, "https://") {
		a, b = strings.TrimSuffix(a, ".git"), strings.TrimSuffix(b, ".git")
	}
	if strings.HasPrefix(a, "https://github.com/") && strings.HasPrefix(b, "https://github.com/") {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// installTools trusts a repo's mise config and installs the tools it
// names. A failure is left to the setup checks to show.
func installTools(dir string) {
	if _, err := exec.LookPath("mise"); err != nil {
		return
	}
	for _, f := range []string{"mise.toml", ".mise.toml", ".tool-versions"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), cloneTimeout)
			defer cancel()
			for _, args := range [][]string{{"trust", "--quiet"}, {"install", "--quiet"}} {
				cmd := exec.CommandContext(ctx, "mise", args...)
				cmd.Dir = dir
				_ = cmd.Run()
			}
			return
		}
	}
}

// ---- the main offers a cloned repo's secrets ----

// secretsAction is what an ApprovalSecrets copies, and where.
type secretsAction struct {
	Node     string   `json:"node"`
	Repo     string   `json:"repo"`
	GitCrypt bool     `json:"git_crypt,omitempty"`
	Env      []string `json:"env,omitempty"`
}

// repoSecretsHere is what this machine's checkout of repo could send: its
// git-crypt key (when unlocked) and the .env files at its top.
func (s *Server) repoSecretsHere(repo string) (path string, gitCrypt bool, env []string) {
	r, ok := s.config().Repo(repo)
	if !ok {
		return "", false, nil
	}
	if wt, err := worktree.Open(r.Path); err == nil && wt.UsesGitCrypt() && wt.Unlocked() {
		gitCrypt = true
	}
	entries, _ := os.ReadDir(r.Path)
	for _, e := range entries {
		if e.Type().IsRegular() && envFile.MatchString(e.Name()) {
			env = append(env, e.Name())
		}
	}
	sort.Strings(env)
	return r.Path, gitCrypt, env
}

// offerSecrets asks the user, on the work (the main's id for it), whether
// to copy each cloned repo's secrets from here to the joined machine node.
// A repo with nothing to copy isn't asked about.
func (s *Server) offerSecrets(workID, node string, repos []string) {
	for _, repo := range repos {
		_, gitCrypt, env := s.repoSecretsHere(repo)
		var what []string
		what = append(what, env...)
		if gitCrypt {
			what = append(what, "git-crypt key")
		}
		if len(what) == 0 {
			continue
		}
		list := strings.Join(what, " and ")
		a := api.Approval{Work: workID, Kind: api.ApprovalSecrets, Repo: repo, Machine: node,
			Summary: fmt.Sprintf("Copy %s's %s from %s to %s", repo, list, MachineName(), node),
			Detail:  fmt.Sprintf("needs your OK: copy %s's secrets to %s", repo, node)}
		_, _ = s.hold(a, approvalAction{Secrets: &secretsAction{Node: node, Repo: repo, GitCrypt: gitCrypt, Env: env}})
	}
}

// carryOutSecrets copies a repo's secrets once the user says yes, and
// tells the work's agent either way.
func (s *Server) carryOutSecrets(a api.Approval, act secretsAction, approve bool) {
	a.Decided = time.Now().Unix()
	if !approve {
		a.State, a.Outcome = api.ApprovalDeclined, "not copied"
		s.finished(a)
		_ = s.tellWork(a.Work, fmt.Sprintf("The user chose not to copy %s's secrets to this machine. Files it encrypts with git-crypt stay encrypted, and it has no .env.", act.Repo), api.DeliveryApproval, a.ID)
		return
	}
	err := s.sendSecrets(a.Work, act)
	a.State, a.Outcome = api.ApprovalApproved, "copied"
	msg := fmt.Sprintf("The user copied %s's secrets to this machine: its .env files and git-crypt key are in place.", act.Repo)
	if err != nil {
		a.State, a.Outcome = api.ApprovalFailed, "couldn't copy them: "+err.Error()
		msg = fmt.Sprintf("Copying %s's secrets to this machine failed: %v. Tell the user.", act.Repo, err)
	}
	s.finished(a)
	_ = s.tellWork(a.Work, msg, api.DeliveryApproval, a.ID)
}

// sendSecrets reads the secrets here and sends them to the machine the
// work is on, in the request body.
func (s *Server) sendSecrets(workID string, act secretsAction) error {
	path, _, _ := s.repoSecretsHere(act.Repo)
	if path == "" {
		return fmt.Errorf("%s has no %s repo any more", MachineName(), act.Repo)
	}
	body := api.RepoSecrets{Repo: act.Repo, Env: map[string]string{}}
	if act.GitCrypt {
		key, err := exportGitCryptKey(path)
		if err != nil {
			return err
		}
		body.GitCryptKey = key
	}
	for _, f := range act.Env {
		b, err := os.ReadFile(filepath.Join(path, f))
		if err != nil {
			return err
		}
		body.Env[f] = string(b)
	}
	_, err := s.nodeAPI(context.Background(), workID, http.MethodPost, "/works/{id}/repo-secrets", "", body)
	return err
}

// exportGitCryptKey reads a repo's git-crypt key here, through a file
// only this user can read, removed at once.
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

// ---- a joined machine takes them ----

// TakeSecrets puts a repo's secrets from the main in place for the work:
// the key unlocks the main checkout and decrypts the work's worktree of
// it; the .env files go in both.
func (s *Server) TakeSecrets(id string, req api.RepoSecrets) error {
	w, err := s.Store.Get(id)
	if err != nil {
		return err
	}
	r, ok := s.config().Repo(req.Repo)
	if !ok {
		return badRequestf("this machine has no %s repo", req.Repo)
	}
	dirs := []string{r.Path}
	for _, wr := range w.Repos {
		if wr.Name == req.Repo && wr.Worktree != "" {
			dirs = append(dirs, wr.Worktree)
		}
	}
	for name := range req.Env {
		if !envFile.MatchString(name) {
			return badRequestf("%q isn't a .env file", name)
		}
	}
	if len(req.GitCryptKey) > 0 {
		if err := unlockWith(r.Path, req.GitCryptKey); err != nil {
			return err
		}
		repo, err := worktree.Open(r.Path)
		if err != nil {
			return err
		}
		for _, d := range dirs[1:] {
			if err := repo.Decrypt(d); err != nil {
				return fmt.Errorf("decrypting %s: %w", d, err)
			}
		}
	}
	for name, body := range req.Env {
		for _, d := range dirs {
			if err := os.WriteFile(filepath.Join(d, name), []byte(body), 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}

// unlockWith unlocks a checkout with a git-crypt key, through a file only
// this user can read, removed at once.
func unlockWith(path string, key []byte) error {
	dir, err := os.MkdirTemp("", "lasagna-key-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	f := filepath.Join(dir, "key")
	if err := os.WriteFile(f, key, 0o600); err != nil {
		return err
	}
	cmd := exec.Command("git-crypt", "unlock", f)
	cmd.Dir = path
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git-crypt unlock: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (s *Server) repoSecretsHandler(w http.ResponseWriter, r *http.Request) {
	var req api.RepoSecrets
	if !decode(w, r, &req) {
		return
	}
	reply(w, http.StatusOK, map[string]bool{"ok": true}, s.TakeSecrets(r.PathValue("id"), req))
}

// ---- a joined machine's agent wants a repo it lacks ----

// originFromMain asks the main where it clones repo from.
func (s *Server) originFromMain(repo string) string {
	if s.config().Remote.Main == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), moveTimeout)
	defer cancel()
	raw, err := s.askMain(ctx, "repo.origin", api.RepoOrigin{Name: repo})
	var out api.RepoOrigin
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return ""
	}
	return out.Origin
}

// clonedForWork tells the main a repo was cloned here for a work, so it
// can offer the repo's secrets.
func (s *Server) clonedForWork(workID, repo string) {
	if s.config().Remote.Main == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), moveTimeout)
		defer cancel()
		_, _ = s.askMain(ctx, "repo.cloned", api.RepoCloned{Work: workID, Repo: repo})
	}()
}

// nodeAsksRepo answers a joined machine's "repo.origin" and "repo.cloned".
func (s *Server) nodeAsksRepo(n api.Node, method string, body json.RawMessage) (any, error) {
	switch method {
	case "repo.origin":
		var req api.RepoOrigin
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		if r, ok := s.config().Repo(req.Name); ok {
			req.Origin = originOf(r.Path)
		}
		return req, nil
	case "repo.cloned":
		var req api.RepoCloned
		if err := json.Unmarshal(body, &req); err != nil {
			return nil, err
		}
		if req.Work == "" || isRemote(req.Work) {
			return nil, fmt.Errorf("which work?")
		}
		s.offerSecrets(RemoteID(n.Name, req.Work), n.Name, []string{req.Repo})
		return map[string]bool{"ok": true}, nil
	}
	return nil, fmt.Errorf("unknown method %s", method)
}
