package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudesetup"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
)

// The Claude setup and Check stages of a Lasagna machine. The Claude
// setup copies the items ticked from the Mac's ~/.claude. Check runs
// setup's checks on the box without a terminal. Repos aren't chosen up
// front: each is cloned there when a work first needs it.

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
	s.updateMachine(id, func(m *machineRecord) { m.Claude = mergeNames(m.Claude, c.Names) })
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
	if !decode(w, r, &req) {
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
		return badRequest(rec.Provider + " isn't set up")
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
	s.updateMachine(id, func(m *machineRecord) { m.Checks = checks })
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
		return api.MachineSetup{}, badRequestf("no failing check %q with a fix to run", name)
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
	if !decode(w, r, &req) {
		return
	}
	out, err := s.FixCheck(r.Context(), r.PathValue("provider"), r.PathValue("id"), req.Name)
	reply(w, http.StatusOK, out, err)
}
