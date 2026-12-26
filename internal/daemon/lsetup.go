package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
)

// The Check stage of a Lasagna machine: setup's checks run on the box
// without a terminal. Repos aren't chosen up front: each is cloned there
// when a work first needs it.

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
	wasDone := rec.Machine.stage(api.StageCheck).State == api.StageDone
	s.setStage(id, api.StageCheck, func(st *api.MachineStage) {
		st.State, st.Step, st.Error = api.StageRunning, "running the setup checks", ""
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := cloud.LasagnaBin + " setup --checks-json --cloud"
	switch rec.Machine.agent() {
	case "codex":
		cmd += " --agent codex"
	case "muse":
		cmd += " --agent muse"
	}
	out, err := s.boxSSH(ctx, p, id, cmd, nil)
	if err != nil {
		if wasDone {
			// Couldn't reach the box this time: the last result stands.
			s.setStage(id, api.StageCheck, func(st *api.MachineStage) { st.Step = "" })
			return nil
		}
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
