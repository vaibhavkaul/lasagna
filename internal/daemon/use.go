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
	api.UseWorkshop:  {Results: true, Repos: true, Changes: true, PRs: true, Branches: true, Terminal: true},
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
	api.UseWorkshop:  {},
}

// codeMode reports whether a mode works in code, like Developer: its save
// location follows the code folder, and it asks for one.
func codeMode(m string) bool { return m == api.UseDeveloper || m == api.UseWorkshop }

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

// The save location follows the code folder in Developer mode unless
// explicitly overridden. This is separate from the agent's scratch space.
func defaultUseFolder(cfg setup.Config) string {
	if code := expandHome(cfg.Workdir); codeMode(useMode(cfg.Use.Mode)) && code != "" {
		return filepath.Clean(code)
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Documents", "Lasagna")
}

// useOf is the setting as the apps see it: the mode's preset with the
// user's changes on it, and the code folder.
func useOf(cfg setup.Config) api.Use {
	u := cfg.Use
	mode := useMode(u.Mode)
	show := usePresets[mode]
	custom := false
	for k, p := range showKeys(&show) {
		if v, ok := u.Show[k]; ok && v != *p {
			*p, custom = v, true
		}
	}
	folder := expandHome(u.Folder)
	if folder == "" {
		folder = defaultUseFolder(cfg)
	}
	out := api.Use{Mode: mode, Show: show, Custom: custom, Folder: folder, FolderOverride: u.Folder != "", Kinds: useKinds[mode], CodeFolder: cfg.Workdir}
	if cfg.Workdir == "" {
		out.CodeSuggest = suggestCodeFolder()
	}
	if codeMode(mode) && cfg.Workdir == "" {
		out.Ask = api.UseAskCode
		if u.Mode == "" {
			out.Ask = api.UseAskMode
		}
	}
	return out
}

// applyUse changes the setting as req says. A mode resets the switches to
// its preset; switches are kept as their differences from the preset.
func applyUse(cfg *setup.Config, req api.SetUse) error {
	u := &cfg.Use
	if req.CodeFolder != nil {
		f := expandHome(strings.TrimSpace(*req.CodeFolder))
		if f != "" {
			if !filepath.IsAbs(f) {
				return badRequestf("the folder %q needs a full path", f)
			}
			if st, err := os.Stat(f); err != nil || !st.IsDir() {
				return badRequestf("there is no folder at %s", f)
			}
			f = filepath.Clean(f)
		}
		cfg.Workdir = f
	}
	if req.Mode != "" {
		if _, ok := usePresets[req.Mode]; !ok {
			return badRequestf("unknown mode %q: everyday, developer or workshop", req.Mode)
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
		f := expandHome(strings.TrimSpace(*req.Folder))
		if f != "" && !filepath.IsAbs(f) {
			return badRequestf("the folder %q needs a full path", f)
		}
		if f != "" {
			f = filepath.Clean(f)
		}
		u.Folder = f
	}
	return nil
}

// suggestCodeFolder is the first usual code folder that exists, or "".
func suggestCodeFolder() string {
	home, _ := os.UserHomeDir()
	for _, d := range []string{"code", "src", "Developer", "Projects"} {
		if st, err := os.Stat(filepath.Join(home, d)); err == nil && st.IsDir() {
			return filepath.Join(home, d)
		}
	}
	return ""
}

// expandHome turns a leading ~ into the home folder.
func expandHome(f string) string {
	home, _ := os.UserHomeDir()
	if f == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(f, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return f
}

// Use is GET /use.
func (s *Server) Use() api.Use { return useOf(s.config()) }

// SetUse changes Your Lasagna and tells every client.
func (s *Server) SetUse(req api.SetUse) (api.Use, error) {
	if err := s.updateConfig(true, func(cfg *setup.Config) error { return applyUse(cfg, req) }); err != nil {
		return api.Use{}, err
	}
	u := s.Use()
	s.emit(api.Event{Type: "use", Use: &u})
	return u, nil
}

// newOutputFolder uses the work's configured destination for its first save.
// A code folder selected in settings must still exist. Users can create a new
// folder by entering an explicit output override.
func (s *Server) newOutputFolder(summary string) (string, error) {
	cfg, err := setup.Load(s.StateDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("could not read the configured output location: %w", err)
	}
	root := useOf(cfg).Folder
	if cfg.Use.Folder == "" && codeMode(useMode(cfg.Use.Mode)) && cfg.Workdir != "" {
		var err error
		root, err = existingCodeFolder(cfg.Workdir)
		if err != nil {
			return "", err
		}
	}
	if !filepath.IsAbs(root) {
		return "", badRequestf("the output folder %q needs a full path", root)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	scratch, err := filepath.EvalSymlinks(filepath.Join(s.StateDir, "work"))
	if err != nil {
		return "", err
	}
	if rel, err := filepath.Rel(scratch, dir); err == nil && filepath.IsLocal(rel) {
		return "", badRequestf("the output folder %s is inside Lasagna's scratch space; choose another folder in Settings", root)
	}
	return plainFolder(root, summary)
}

// existingCodeFolder validates a configured path at the point of use.
func existingCodeFolder(setting string) (string, error) {
	dir := expandHome(setting)
	if !filepath.IsAbs(dir) {
		return "", badRequestf("the code folder %q needs a full path", dir)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("opening the code folder %s: %w", dir, err)
	}
	if !info.IsDir() {
		return "", badRequestf("the code folder %s is not a directory", dir)
	}
	return filepath.Clean(dir), nil
}

// plainFolder makes a folder named for summary inside root, numbered when
// the name is taken (new-work, new-work-2).
func plainFolder(root, summary string) (string, error) {
	name := work.Slug(summary, 40)
	if name == "" {
		name = work.Slug(work.BlankSummary, 40)
	}
	// Reserve a fresh directory even if a repo, symlink or another process
	// takes this name between requests.
	dir := filepath.Join(root, name)
	for i := 2; ; i++ {
		err := os.Mkdir(dir, 0755)
		if !os.IsExist(err) {
			return dir, err
		}
		dir = filepath.Join(root, fmt.Sprintf("%s-%d", name, i))
	}
}

// OutputFolder is a work's output folder: where it saves what the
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
	dir, err := s.newOutputFolder(name)
	if err == nil {
		err = s.Store.SetOutput(id, dir)
	}
	s.changing.Unlock()
	if err != nil {
		return api.Work{}, err
	}
	return s.changed(id)
}

// lasagnaFiles are the files Lasagna writes into this work's folder.
func lasagnaFiles(w api.Work) []string {
	return []string{work.InstructionsFile(w), work.HelpersNote, work.MovedNote, work.ReviewersNote, work.PairNote, noHelpers}
}

func (s *Server) isScratchFolder(folder string) bool {
	rel, err := filepath.Rel(filepath.Join(s.StateDir, "work"), folder)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

// removeFolder takes a work's folder away. Only folders in Lasagna's own
// state go whole; any other (a repo-less work's from before output folders,
// which is also its output folder) keeps everything but Lasagna's own
// files. An output folder is never touched.
func (s *Server) removeFolder(w api.Work) error {
	if w.Folder == "" {
		return nil
	}
	if s.isScratchFolder(w.Folder) {
		if err := s.setAside(w.Folder); err != nil {
			return os.RemoveAll(w.Folder)
		}
		return nil
	}
	for _, f := range lasagnaFiles(w) {
		_ = os.Remove(filepath.Join(w.Folder, f))
	}
	_ = os.Remove(w.Folder)
	return nil
}

// projectDotfile reports which hidden files can be kept like ordinary
// project output. Unknown hidden files may hold credentials.
func projectDotfile(entry os.DirEntry) bool {
	if !entry.Type().IsRegular() {
		return false
	}
	switch entry.Name() {
	case ".editorconfig", ".gitattributes", ".gitignore":
		return true
	}
	return false
}

// checkScratchDotfiles keeps private files in the open work until the user
// can move them. Agent support directories can be removed if they only
// contain the expected generated files.
func (s *Server) checkScratchDotfiles(w api.Work) error {
	if !s.isScratchFolder(w.Folder) {
		return nil
	}
	entries, err := os.ReadDir(w.Folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, ".") || projectDotfile(entry) ||
			(name == ".DS_Store" && entry.Type().IsRegular()) {
			continue
		}
		path := filepath.Join(w.Folder, name)
		if entry.IsDir() {
			var files []string
			switch {
			case w.Agent == "codex" && name == ".codex", w.Agent == "muse" && name == ".muse":
				files = []string{"hooks.json"}
			case w.Agent == "agy" && name == ".agents":
				files = []string{"hooks.json", "mcp_config.json", "rules/lasagna-mcp.md"}
			}
			if len(files) > 0 {
				if err := checkAgentSupportDir(path, files); err != nil {
					return err
				}
				continue
			}
		}
		return privateScratchFile(path)
	}
	return nil
}

func checkAgentSupportDir(dir string, files []string) error {
	return filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		for _, file := range files {
			full := filepath.Join(dir, file)
			if (entry.IsDir() && path == filepath.Dir(full)) ||
				(entry.Type().IsRegular() && path == full) {
				return nil
			}
		}
		return privateScratchFile(path)
	})
}

func privateScratchFile(path string) error {
	return badRequestf("move or remove the private scratch item at %s before completing this task", path)
}

// userFile is one of a work's files the user may keep: where it is,
// and the name it has, or will have, in the work's output folder.
type userFile struct {
	api.OutputFile
	path    string
	scratch bool
}

// userFiles lists what is the user's in a work: its output folder,
// then whatever in its scratch folder Lasagna didn't write (attachments
// one by one), each named as it will be in the output folder.
func (s *Server) userFiles(w api.Work) []userFile {
	var files []userFile
	taken := map[string]bool{}
	add := func(dir string, e os.DirEntry, scratch bool) {
		info, err := e.Info()
		if err != nil {
			return
		}
		name := e.Name()
		ext := filepath.Ext(name)
		for i := 2; taken[name]; i++ {
			name = fmt.Sprintf("%s %d%s", strings.TrimSuffix(e.Name(), ext), i, ext)
		}
		taken[name] = true
		f := userFile{OutputFile: api.OutputFile{Name: name, Size: info.Size(), Modified: info.ModTime().Unix(), Dir: e.IsDir()}, path: filepath.Join(dir, e.Name()), scratch: scratch}
		if f.Dir {
			f.Size = 0
			_ = filepath.WalkDir(f.path, func(_ string, d os.DirEntry, err error) error {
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
	own := map[string]bool{}
	for _, f := range lasagnaFiles(w) {
		own[f] = true
	}
	for _, r := range w.Repos {
		own[filepath.Base(r.Worktree)] = true
	}
	if w.Output != "" {
		entries, _ := os.ReadDir(w.Output)
		for _, e := range entries {
			if w.Output != w.Folder || !own[e.Name()] {
				add(w.Output, e, false)
			}
		}
	}
	if w.Folder == "" || w.Folder == w.Output {
		return files
	}
	entries, _ := os.ReadDir(w.Folder)
	for _, e := range entries {
		switch {
		case own[e.Name()] || (strings.HasPrefix(e.Name(), ".") && !projectDotfile(e)):
		case e.Name() == "attachments" && e.IsDir():
			dir := filepath.Join(w.Folder, "attachments")
			inner, _ := os.ReadDir(dir)
			for _, a := range inner {
				add(dir, a, true)
			}
		default:
			add(w.Folder, e, true)
		}
	}
	return files
}

// OutputFiles lists what completing a work keeps unless the user
// picks some for the Trash.
func (s *Server) OutputFiles(id string) ([]api.OutputFile, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return nil, err
	}
	files := []api.OutputFile{}
	for _, f := range s.userFiles(w) {
		files = append(files, f.OutputFile)
	}
	return files, nil
}

// keepFiles settles a work's files as it completes: the ones named in
// trash go to the Trash, and the rest of its scratch folder's move into its
// output folder, made now if it has none, so nothing of the user's goes
// with the work. A file that can't be trashed is kept. err stops the
// completion; trashErr only reports.
func (s *Server) keepFiles(w *api.Work, trash []string) (trashErr, err error) {
	files := s.userFiles(*w)
	picked := map[string]bool{}
	for _, name := range trash {
		picked[name] = true
	}
	var errs []error
	for _, f := range files {
		if picked[f.Name] {
			delete(picked, f.Name)
			terr := toTrash(f.path, f.Name)
			if terr == nil {
				continue
			}
			errs = append(errs, terr)
		}
		if !f.scratch {
			continue
		}
		if w.Output == "" {
			dir, err := s.newOutputFolder(w.Summary)
			if err != nil {
				return nil, err
			}
			if err := s.Store.SetOutput(w.ID, dir); err != nil {
				return nil, err
			}
			w.Output = dir
		}
		dest := filepath.Join(w.Output, f.Name)
		if _, err := os.Lstat(dest); err == nil {
			return nil, fmt.Errorf("keeping %s: a file already exists at %s", f.Name, dest)
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("keeping %s: %w", f.Name, err)
		}
		if err := os.Rename(f.path, dest); err != nil {
			return nil, fmt.Errorf("keeping %s: %w", f.Name, err)
		}
	}
	for name := range picked {
		errs = append(errs, fmt.Errorf("%q is not one of the task's files", name))
	}
	if w.Output != "" && w.Output != w.Folder {
		_ = os.Remove(w.Output) // only if empty
	}
	return errors.Join(errs...), nil
}

// toTrash moves path to the user's Trash (~/.Trash) as name, where it can
// be put back; a name already in the Trash gets a number.
func toTrash(path, name string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	trash := filepath.Join(home, ".Trash")
	if err := os.MkdirAll(trash, 0o700); err != nil {
		return err
	}
	ext := filepath.Ext(name)
	to := filepath.Join(trash, name)
	for i := 2; ; i++ {
		if _, err := os.Lstat(to); err != nil {
			break // free, or unreadable: let Rename say which
		}
		to = filepath.Join(trash, fmt.Sprintf("%s %d%s", strings.TrimSuffix(name, ext), i, ext))
	}
	return os.Rename(path, to)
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
