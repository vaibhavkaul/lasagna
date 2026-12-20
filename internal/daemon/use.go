package daemon

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// Settings > Your Lasagna switches the apps between ways of using them:
// Everyday work (research, docs, tickets, answers) or Developer. A mode is
// a preset of what the apps show; each switch can be turned away from it.
// It changes only what is shown and how new works start: running works
// keep going and nothing is removed.

// usePresets are each mode's switches.
var usePresets = map[string]api.UseShow{
	api.UseEveryday:  {Results: true, Terminal: true},
	api.UseDeveloper: {Results: true, Repos: true, Changes: true, PRs: true, Branches: true, Terminal: true},
}

// useKinds are the kinds of work New work suggests in each mode.
var useKinds = map[string][]api.WorkKind{
	api.UseEveryday: {
		{Label: "Research", Prompt: "Research "},
		{Label: "Write a doc", Prompt: "Write a doc about "},
		{Label: "Answer a question", Prompt: "Answer this question: "},
		{Label: "Draft tickets", Prompt: "Draft tickets for "},
	},
	api.UseDeveloper: {},
}

// showKeys are the switches by their names in the config.
func showKeys(s *api.UseShow) map[string]*bool {
	return map[string]*bool{"results": &s.Results, "repos": &s.Repos, "changes": &s.Changes,
		"prs": &s.PRs, "branches": &s.Branches, "terminal": &s.Terminal}
}

// useMode is the config's mode, Developer when unset or unknown, so an
// install from before the setting keeps today's apps.
func useMode(m string) string {
	if _, ok := usePresets[m]; ok {
		return m
	}
	return api.UseDeveloper
}

// defaultUseFolder is where works without repos start unless the user
// picked somewhere else.
func defaultUseFolder() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Documents", "Lasagna")
}

// useOf is the setting as the apps see it: the mode's preset with the
// user's changes on it.
func useOf(u setup.Use) api.Use {
	mode := useMode(u.Mode)
	show := usePresets[mode]
	custom := false
	for k, p := range showKeys(&show) {
		if v, ok := u.Show[k]; ok && v != *p {
			*p, custom = v, true
		}
	}
	folder := u.Folder
	if folder == "" {
		folder = defaultUseFolder()
	}
	return api.Use{Mode: mode, Show: show, Custom: custom, Folder: folder, Kinds: useKinds[mode]}
}

// applyUse changes the setting as req says. A mode resets the switches to
// its preset; switches are kept as their differences from the preset.
func applyUse(u *setup.Use, req api.SetUse) error {
	if req.Mode != "" {
		if _, ok := usePresets[req.Mode]; !ok {
			return badRequestf("unknown mode %q: everyday or developer", req.Mode)
		}
		u.Mode, u.Show = req.Mode, nil
	}
	if req.Show != nil {
		want, preset := *req.Show, usePresets[useMode(u.Mode)]
		pre := showKeys(&preset)
		u.Show = nil
		for k, p := range showKeys(&want) {
			if *p != *pre[k] {
				if u.Show == nil {
					u.Show = map[string]bool{}
				}
				u.Show[k] = *p
			}
		}
	}
	if req.Folder != nil {
		f := strings.TrimSpace(*req.Folder)
		if rest, ok := strings.CutPrefix(f, "~/"); ok {
			home, _ := os.UserHomeDir()
			f = filepath.Join(home, rest)
		}
		if f != "" && !filepath.IsAbs(f) {
			return badRequestf("the folder %q needs a full path", f)
		}
		if f == defaultUseFolder() {
			f = ""
		}
		u.Folder = f
	}
	return nil
}

// Use is GET /use.
func (s *Server) Use() api.Use { return useOf(s.config().Use) }

// SetUse changes Your Lasagna and tells every client.
func (s *Server) SetUse(req api.SetUse) (api.Use, error) {
	if err := s.updateConfig(true, func(cfg *setup.Config) error { return applyUse(&cfg.Use, req) }); err != nil {
		return api.Use{}, err
	}
	u := s.Use()
	s.emit(api.Event{Type: "use", Use: &u})
	return u, nil
}

// plainFolder makes a folder named for summary inside root, numbered when
// the name is taken (new-work, new-work-2).
func plainFolder(root, summary string) (string, error) {
	name := work.Slug(summary, 40)
	if name == "" {
		name = work.Slug(work.BlankSummary, 40)
	}
	dir := filepath.Join(root, name)
	for i := 2; ; i++ {
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			break
		}
		dir = filepath.Join(root, fmt.Sprintf("%s-%d", name, i))
	}
	return dir, os.MkdirAll(dir, 0o755)
}

// OutputFolder is a plain work's output folder: where it saves what the
// user keeps. The first call makes it in Your Lasagna's folder, named for
// the work (name, else its summary); a work with no name yet needs name,
// which then names the work too. Later calls return the same folder.
func (s *Server) OutputFolder(id string, req api.OutputFolder) (api.Work, error) {
	s.changing.Lock()
	w, err := s.Store.Get(id)
	if err != nil {
		s.changing.Unlock()
		return api.Work{}, err
	}
	if w.Output != "" {
		s.changing.Unlock()
		return w, nil
	}
	if !w.Plain {
		s.changing.Unlock()
		return api.Work{}, badRequest("only works without repos have an output folder: save into the repo's worktree")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" && w.Summary == work.BlankSummary {
		s.changing.Unlock()
		return api.Work{}, badRequest("this work has no name yet: pass name, a few words saying what it is")
	}
	if name == "" {
		name = w.Summary
	} else if w.Summary == work.BlankSummary {
		if err := s.Store.SetSummary(id, name); err != nil {
			s.changing.Unlock()
			return api.Work{}, err
		}
	}
	dir, err := plainFolder(s.Use().Folder, name)
	if err == nil {
		err = s.Store.SetOutput(id, dir)
	}
	s.changing.Unlock()
	if err != nil {
		return api.Work{}, err
	}
	return s.changed(id)
}

// lasagnaFiles are the files Lasagna writes into a work's folder.
var lasagnaFiles = []string{"CLAUDE.md", work.HelpersNote, work.MovedNote, work.ReviewersNote, work.PairNote, noHelpers}

// removeFolder takes a work's folder away. Only folders in Lasagna's own
// state go whole; any other (a plain work's from before output folders,
// which is also its output folder) keeps everything but Lasagna's own
// files. An output folder is never touched.
func (s *Server) removeFolder(w api.Work) error {
	if w.Folder == "" {
		return nil
	}
	if rel, err := filepath.Rel(filepath.Join(s.StateDir, "work"), w.Folder); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		return os.RemoveAll(w.Folder)
	}
	for _, f := range lasagnaFiles {
		_ = os.Remove(filepath.Join(w.Folder, f))
	}
	_ = os.Remove(w.Folder)
	return nil
}

// OutputFiles lists a work's output folder, by name: what completing it
// keeps unless the user picks some for the Trash.
func (s *Server) OutputFiles(id string) ([]api.OutputFile, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return nil, err
	}
	files := []api.OutputFile{}
	if w.Output == "" {
		return files, nil
	}
	entries, err := os.ReadDir(w.Output)
	if os.IsNotExist(err) {
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		f := api.OutputFile{Name: e.Name(), Size: info.Size(), Modified: info.ModTime().Unix(), Dir: e.IsDir()}
		if f.Dir {
			f.Size = 0
			_ = filepath.WalkDir(filepath.Join(w.Output, e.Name()), func(_ string, d os.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					if i, err := d.Info(); err == nil {
						f.Size += i.Size()
					}
				}
				return nil
			})
		}
		files = append(files, f)
	}
	return files, nil
}

// trashOutput moves the named entries of an output folder to the user's
// Trash (~/.Trash), where they can be put back, never deleting them; a
// name already in the Trash gets a number. The folder goes too if that
// leaves it empty.
func trashOutput(dir string, names []string) error {
	if dir == "" {
		return badRequest("this work has no output folder")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	trash := filepath.Join(home, ".Trash")
	if err := os.MkdirAll(trash, 0o700); err != nil {
		return err
	}
	var errs []error
	for _, name := range names {
		if name == "" || name == "." || name == ".." || filepath.Base(name) != name {
			errs = append(errs, fmt.Errorf("%q is not a file of the output folder", name))
			continue
		}
		ext := filepath.Ext(name)
		to := filepath.Join(trash, name)
		for i := 2; ; i++ {
			if _, err := os.Lstat(to); err != nil {
				break // free, or unreadable: let Rename say which
			}
			to = filepath.Join(trash, fmt.Sprintf("%s %d%s", strings.TrimSuffix(name, ext), i, ext))
		}
		if err := os.Rename(filepath.Join(dir, name), to); err != nil {
			errs = append(errs, err)
		}
	}
	_ = os.Remove(dir)
	return errors.Join(errs...)
}

func (s *Server) outputFilesHandler(w http.ResponseWriter, r *http.Request) {
	files, err := s.OutputFiles(r.PathValue("id"))
	reply(w, http.StatusOK, files, err)
}

func (s *Server) outputHandler(w http.ResponseWriter, r *http.Request) {
	var req api.OutputFolder
	if !decode(w, r, &req) {
		return
	}
	wk, err := s.OutputFolder(r.PathValue("id"), req)
	reply(w, http.StatusOK, wk, err)
}

func (s *Server) useHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.Use())
}

func (s *Server) setUseHandler(w http.ResponseWriter, r *http.Request) {
	var req api.SetUse
	if !decode(w, r, &req) {
		return
	}
	u, err := s.SetUse(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, u)
}
