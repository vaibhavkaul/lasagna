// Package worktree makes the git worktree a space works in, without touching
// the repo's main checkout.
package worktree

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ValidKey is what a space key (and so its branch) may look like.
var ValidKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ErrLocked means the repo encrypts files with git-crypt and its main
// checkout has not been unlocked, so a worktree would get ciphertext.
var ErrLocked = errors.New("uses git-crypt and its main checkout is locked; run `git-crypt unlock` there first")

// Bounds on one git command: a local one, and a fetch, which waits on the
// network.
const (
	gitTimeout   = 5 * time.Minute
	fetchTimeout = 2 * time.Minute
)

func git(dir string, args ...string) (string, error) {
	return gitWithin(gitTimeout, dir, args...)
}

// gitWithin runs git with a time limit and never asks for credentials: no
// one is at a terminal to answer.
func gitWithin(timeout time.Duration, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// Repo is a main checkout.
type Repo struct {
	Root      string // the checkout's top directory
	CommonDir string // its .git directory
	Name      string // the directory's name
}

// Open checks that dir is a repo's main checkout (not a worktree, not bare).
func Open(dir string) (Repo, error) {
	root, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Repo{}, fmt.Errorf("%s is not a git checkout: %w", dir, err)
	}
	common, err := git(root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return Repo{}, err
	}
	gitDir, err := git(root, "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return Repo{}, err
	}
	if gitDir != common {
		return Repo{}, fmt.Errorf("%s is a worktree; give the repo's main checkout", root)
	}
	return Repo{Root: root, CommonDir: common, Name: filepath.Base(root)}, nil
}

// UsesGitCrypt reports whether any tracked .gitattributes asks for git-crypt.
func (r Repo) UsesGitCrypt() bool {
	files, err := git(r.Root, "ls-files", "--", ".gitattributes", "*/.gitattributes")
	if err != nil || files == "" {
		return false
	}
	for _, f := range strings.Split(files, "\n") {
		fh, err := os.Open(filepath.Join(r.Root, f))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(fh)
		for sc.Scan() {
			if strings.Contains(sc.Text(), "filter=git-crypt") {
				fh.Close()
				return true
			}
		}
		fh.Close()
	}
	return false
}

// Unlocked reports whether git-crypt keys are in the repo's .git.
func (r Repo) Unlocked() bool {
	st, err := os.Stat(filepath.Join(r.CommonDir, "git-crypt"))
	return err == nil && st.IsDir()
}

// base is the commit a new branch starts from: origin's default branch,
// freshly fetched, else the main checkout's HEAD (a repo with no remote).
func (r Repo) base() string {
	if _, err := git(r.Root, "remote", "get-url", "origin"); err != nil {
		return "HEAD"
	}
	branch := ""
	if ref, err := git(r.Root, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		branch = strings.TrimPrefix(ref, "origin/")
	} else {
		for _, b := range []string{"main", "master"} {
			if _, err := git(r.Root, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+b); err == nil {
				branch = b
				break
			}
		}
	}
	if branch == "" {
		return "HEAD"
	}
	// Offline is fine: the worktree then starts from what was last fetched.
	_, _ = gitWithin(fetchTimeout, r.Root, "fetch", "--quiet", "--no-recurse-submodules", "origin", branch)
	return "refs/remotes/origin/" + branch
}

// Check reports why a worktree can't be made, before anything is created.
func (r Repo) Check() error {
	if r.UsesGitCrypt() && !r.Unlocked() {
		return fmt.Errorf("%s %w", r.Name, ErrLocked)
	}
	return nil
}

// Create makes the worktree for key at path on branch key, reusing the
// branch when it exists. It returns the branch.
func (r Repo) Create(key, path string) (string, error) {
	if err := r.Check(); err != nil {
		return "", err
	}
	return r.CreateLocked(key, path)
}

// CreateLocked is Create that lets a locked git-crypt repo through: its
// encrypted files stay encrypted until Decrypt. A repo just cloned for a
// work is made this way, before the user has sent its key.
func (r Repo) CreateLocked(key, path string) (string, error) {
	return r.create(key, path, nil)
}

// PrepareGitHub fetches before the daemon takes its work mutation lock.
// Pin the commit, so a concurrent fetch cannot change the work's base.
// A missing PR must never silently fall back to the default branch.
func (r Repo) PrepareGitHub(pull string) (func(string, string) (string, error), error) {
	if err := r.Check(); err != nil {
		return nil, err
	}
	var ref string
	if pull != "" {
		if !validPull.MatchString(pull) {
			return nil, fmt.Errorf("invalid pull request number")
		}
		ref = "refs/lasagna/pulls/" + pull
		if _, err := gitWithin(fetchTimeout, r.Root, "-c", "credential.https://github.com.helper=!gh auth git-credential", "fetch", "--no-recurse-submodules", "--no-tags", "origin", "+refs/pull/"+pull+"/head:"+ref); err != nil {
			return nil, fmt.Errorf("fetching pull request #%s: %w", pull, err)
		}
	} else {
		ref = r.base()
	}
	base, err := git(r.Root, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		refs, listErr := git(r.Root, "for-each-ref", "--count=1")
		if pull != "" || listErr != nil || refs != "" {
			return nil, fmt.Errorf("cannot determine base for %s: %w", r.Name, err)
		}
		base = "" // A newly created GitHub repo may have no commits yet.
	}
	return func(key, path string) (string, error) {
		if err := r.Check(); err != nil {
			return "", err
		}
		return r.create(key, path, &base)
	}, nil
}

var validPull = regexp.MustCompile(`^[1-9][0-9]{0,9}$`)

func (r Repo) create(key, path string, prepared *string) (string, error) {
	if !ValidKey.MatchString(key) {
		return "", fmt.Errorf("invalid key %q", key)
	}
	if _, err := os.Lstat(path); err == nil {
		return "", fmt.Errorf("%s already exists", path)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	args := []string{"worktree", "add"}
	crypt := r.Unlocked()
	if crypt {
		// git-crypt reads its key from the worktree's own git dir, so the files
		// are checked out only after the key has been copied there.
		args = append(args, "--no-checkout")
	}
	if _, err := git(r.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+key); err == nil {
		args = append(args, path, key)
	} else if prepared == nil {
		args = append(args, "-b", key, path, r.base())
	} else if *prepared == "" {
		args = append(args, "--orphan", "-b", key, path)
	} else {
		args = append(args, "--no-track", "-b", key, path, *prepared)
	}
	if _, err := git(r.Root, args...); err != nil {
		return "", err
	}
	if crypt {
		wtGitDir, err := git(path, "rev-parse", "--path-format=absolute", "--git-dir")
		if err == nil {
			err = exec.Command("cp", "-R", filepath.Join(r.CommonDir, "git-crypt"), filepath.Join(wtGitDir, "git-crypt")).Run()
		}
		if err == nil {
			_, err = git(path, "reset", "--hard", "--quiet", "HEAD")
		}
		if err != nil {
			_, _ = git(r.Root, "worktree", "remove", "--force", path)
			return "", fmt.Errorf("checking out with git-crypt: %w", err)
		}
	}
	return key, nil
}

// Decrypt gives a worktree made while the repo was locked the key the
// repo has now, and checks its still encrypted files out again, decrypted.
// Files changed since are left as they are.
func (r Repo) Decrypt(path string) error {
	if !r.Unlocked() {
		return fmt.Errorf("%s %w", r.Name, ErrLocked)
	}
	wtGitDir, err := git(path, "rev-parse", "--path-format=absolute", "--git-dir")
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(wtGitDir, "git-crypt")); err != nil {
		if err := exec.Command("cp", "-R", filepath.Join(r.CommonDir, "git-crypt"), filepath.Join(wtGitDir, "git-crypt")).Run(); err != nil {
			return err
		}
	}
	list, err := git(path, "ls-files", "-z")
	if err != nil {
		return err
	}
	var encrypted []string
	for _, f := range strings.Split(list, "\x00") {
		if f == "" {
			continue
		}
		b := make([]byte, 10)
		fh, err := os.Open(filepath.Join(path, f))
		if err != nil {
			continue
		}
		n, _ := fh.Read(b)
		fh.Close()
		if string(b[:n]) == "\x00GITCRYPT\x00" {
			encrypted = append(encrypted, f)
		}
	}
	if len(encrypted) == 0 {
		return nil
	}
	_, err = git(path, append([]string{"checkout", "--"}, encrypted...)...)
	return err
}

// FetchBranch brings branch from origin into a local branch of the same
// name, for a work moved from another machine, which pushed it. A local
// branch already there is moved forward to it; one that has commits origin
// doesn't is refused rather than overwritten.
func (r Repo) FetchBranch(branch string) error {
	if !ValidKey.MatchString(branch) {
		return fmt.Errorf("invalid branch %q", branch)
	}
	if _, err := git(r.Root, "remote", "get-url", "origin"); err != nil {
		return fmt.Errorf("%s has no origin remote to fetch %s from", r.Name, branch)
	}
	if _, err := gitWithin(fetchTimeout, r.Root, "fetch", "--quiet", "--no-recurse-submodules", "origin", "refs/heads/"+branch+":refs/remotes/origin/"+branch); err != nil {
		return fmt.Errorf("fetching %s in %s: %w", branch, r.Name, err)
	}
	remote := "refs/remotes/origin/" + branch
	if _, err := git(r.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
		_, err := git(r.Root, "branch", "--track", branch, remote)
		return err
	}
	if _, err := git(r.Root, "merge-base", "--is-ancestor", "refs/heads/"+branch, remote); err != nil {
		return fmt.Errorf("%s here already has a branch %s with commits that aren't on origin; push or delete it first", r.Name, branch)
	}
	_, err := git(r.Root, "update-ref", "refs/heads/"+branch, remote)
	return err
}

// Unpushed fetches origin's copy of branch and returns how many commits
// the local branch has that it doesn't, with the one-line log of the
// newest (at most max). When origin has no such branch yet, commits on any
// of origin's branches count as pushed. No local branch: 0.
func (r Repo) Unpushed(branch string, max int) (int, []string, error) {
	if !ValidKey.MatchString(branch) {
		return 0, nil, fmt.Errorf("invalid branch %q", branch)
	}
	if _, err := git(r.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err != nil {
		return 0, nil, nil
	}
	if _, err := git(r.Root, "remote", "get-url", "origin"); err != nil {
		return 0, nil, fmt.Errorf("%s has no origin remote to fetch %s from", r.Name, branch)
	}
	not := []string{"refs/remotes/origin/" + branch}
	if _, err := gitWithin(fetchTimeout, r.Root, "fetch", "--quiet", "--no-recurse-submodules", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch); err != nil {
		if !strings.Contains(err.Error(), "couldn't find remote ref") {
			return 0, nil, fmt.Errorf("fetching %s in %s: %w", branch, r.Name, err)
		}
		not = []string{"--remotes=origin"}
	}
	n, err := git(r.Root, append([]string{"rev-list", "--count", "refs/heads/" + branch, "--not"}, not...)...)
	if err != nil {
		return 0, nil, err
	}
	count := 0
	fmt.Sscan(n, &count)
	if count == 0 {
		return 0, nil, nil
	}
	out, err := git(r.Root, append([]string{"log", "--oneline", "--no-decorate", fmt.Sprintf("--max-count=%d", max), "refs/heads/" + branch, "--not"}, not...)...)
	if err != nil {
		return 0, nil, err
	}
	return count, strings.Split(out, "\n"), nil
}

// CheckedOut is the worktree (or the main checkout) that has branch
// checked out, or "".
func (r Repo) CheckedOut(branch string) string {
	out, err := git(r.Root, "worktree", "list", "--porcelain")
	if err != nil {
		return ""
	}
	path := ""
	for _, l := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(l, "worktree "); ok {
			path = p
		} else if l == "branch refs/heads/"+branch {
			return path
		}
	}
	return ""
}

// ReplaceBranch keeps branch's tip on a new local branch,
// lasagna/backup/<branch>-<YYYYMMDD-HHMMSS>, then points branch at
// origin's copy of it (fetched by Unpushed). It returns the backup's name.
// Nothing is pushed.
func (r Repo) ReplaceBranch(branch string, now time.Time) (string, error) {
	tip, err := git(r.Root, "rev-parse", "--verify", "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	remote, err := git(r.Root, "rev-parse", "--verify", "refs/remotes/origin/"+branch)
	if err != nil {
		return "", fmt.Errorf("origin has no branch %s in %s to replace it with", branch, r.Name)
	}
	base := "lasagna/backup/" + branch + "-" + now.Format("20060102-150405")
	backup := base
	for i := 2; ; i++ {
		if _, err := git(r.Root, "rev-parse", "--verify", "--quiet", "refs/heads/"+backup); err != nil {
			break
		}
		backup = fmt.Sprintf("%s-%d", base, i)
	}
	// Created only if new, at the old tip; the branch moves only if it is
	// still at that tip.
	if _, err := git(r.Root, "update-ref", "refs/heads/"+backup, tip, ""); err != nil {
		return "", fmt.Errorf("keeping %s of %s: %w", branch, r.Name, err)
	}
	if _, err := git(r.Root, "update-ref", "refs/heads/"+branch, remote, tip); err != nil {
		return "", fmt.Errorf("replacing %s of %s (its old tip is on %s): %w", branch, r.Name, backup, err)
	}
	return backup, nil
}

// Remove deletes the worktree (the branch stays).
func (r Repo) Remove(path string) error {
	_, err := git(r.Root, "worktree", "remove", "--force", path)
	return err
}

// Unsaved says why removing a work's worktree of a repo would lose work,
// or "" when it wouldn't: uncommitted changes in the worktree, or commits
// on its branch that no remote and no other local branch has. A branch
// that is pushed, or merged into another branch, loses nothing. main is the
// repo's main checkout.
func Unsaved(main, path, branch string) string {
	if path != "" {
		if _, err := os.Stat(path); err == nil {
			out, err := git(path, "status", "--porcelain")
			if err != nil {
				// Not a checkout git can read (its link to the repo is
				// broken): what's in it can't be checked, so it isn't clean.
				return "isn't a git checkout Lasagna can check any more, so its files can't be checked"
			}
			if strings.TrimSpace(out) != "" {
				return "uncommitted changes"
			}
		}
	}
	if out, err := git(main, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch); err != nil || strings.TrimSpace(out) == "" {
		return "" // no branch, nothing on it to lose
	}
	refs, _ := git(main, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes")
	args := []string{"rev-list", "--count", "refs/heads/" + branch, "--not"}
	for _, ref := range strings.Fields(refs) {
		if ref != "refs/heads/"+branch {
			args = append(args, ref)
		}
	}
	if n, err := git(main, args...); err == nil && strings.TrimSpace(n) != "0" {
		return strings.TrimSpace(n) + " commit(s) not pushed or on any other branch"
	}
	return ""
}
