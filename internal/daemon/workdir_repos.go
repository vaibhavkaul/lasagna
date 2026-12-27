package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/work"
	"github.com/vaibhavkaul/lasagna/internal/worktree"
)

// workdirRepoName accepts a visible directory name, used as a single path
// component both in the code folder and in the work.
func workdirRepoName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name &&
		!strings.HasPrefix(name, ".") && name != "node_modules"
}

// withWorkdirRepos lists registered repos and visible immediate checkouts of
// the configured code folder. The extra entries are proposed names only.
func withWorkdirRepos(cfg setup.Config) setup.Config {
	if cfg.Workdir == "" {
		return cfg
	}
	dir, err := existingCodeFolder(cfg.Workdir)
	if err != nil {
		return cfg
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return cfg
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return cfg
	}
	cfg.Repos = slices.Clone(cfg.Repos)
	known := make(map[string]bool, len(cfg.Repos))
	for _, repo := range cfg.Repos {
		if path, err := filepath.EvalSymlinks(repo.Path); err == nil {
			known[path] = true
		}
	}
	for _, entry := range entries {
		if !entry.IsDir() || !workdirRepoName(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if known[path] || !workdirMainCheckout(path) {
			continue
		}
		learnRepo(&cfg, path)
	}
	return cfg
}

func workdirMainCheckout(path string) bool {
	checkout, err := os.Lstat(path)
	if err != nil || !checkout.IsDir() {
		return false
	}
	gitDir := filepath.Join(path, ".git")
	info, err := os.Lstat(gitDir)
	if err != nil || !info.IsDir() {
		return false
	}
	head, err := os.Lstat(filepath.Join(gitDir, "HEAD"))
	return err == nil && head.Mode().IsRegular()
}

func (s *Server) reposForWork(id string) ([]work.RepoRef, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return nil, err
	}
	cfg := s.config()
	if terminalAgent(w.Agent) {
		if w.Plain {
			return []work.RepoRef{}, nil
		}
		cfg = withWorkdirRepos(cfg)
	}
	return repoRefs(cfg), nil
}

// learnWorkdirRepo stores the named checkout offered by discovery. Keep
// name assignment under the config lock so a concurrent registration uses
// the same naming rules and cannot be overwritten.
func (s *Server) learnWorkdirRepo(name string) (repo setup.Repo, found bool, err error) {
	err = s.updateConfig(false, func(cfg *setup.Config) error {
		if repo, found = cfg.Repo(name); found {
			return errNoChange
		}
		repo, found = withWorkdirRepos(*cfg).Repo(name)
		if !found {
			return errNoChange
		}
		checkout, err := worktree.Open(repo.Path)
		if err != nil {
			return err
		}
		if checkout.Root != repo.Path || checkout.CommonDir != filepath.Join(repo.Path, ".git") {
			return badRequestf("%s is not a main checkout inside the code folder", name)
		}
		cfg.Repos = append(cfg.Repos, repo)
		return nil
	})
	if errors.Is(err, errNoChange) || errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return repo, found, err
}
