package daemon

import (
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
	api.UseEveryday:  {Results: true},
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

// plainFolder makes the folder a new work without repos runs in: one named
// for its summary inside root, made on demand, numbered when the name is
// taken (new-work, new-work-2).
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

// lasagnaFiles are the files Lasagna writes into a work's folder. A plain
// work's folder is the user's, so completing it takes only these away.
var lasagnaFiles = []string{"CLAUDE.md", work.HelpersNote, work.MovedNote, work.ReviewersNote, work.PairNote, noHelpers}

// removeFolder takes a work's folder away: all of it when Lasagna made it
// in its state, else only Lasagna's own files, and the folder if that
// leaves it empty.
func removeFolder(w api.Work) error {
	if w.Folder == "" {
		return nil
	}
	if !w.Plain {
		return os.RemoveAll(w.Folder)
	}
	for _, f := range lasagnaFiles {
		_ = os.Remove(filepath.Join(w.Folder, f))
	}
	_ = os.Remove(w.Folder)
	return nil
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
