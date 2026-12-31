package daemon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/reposcan"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// With "every task gets its own box" on, a task's first heavy command makes
// its build box, and heavy commands never run on this Mac instead: while
// there's no box the command is refused, its agent is told when the box is
// ready, and a box that can't be made stops the task for the user, who can
// still pick This Mac for it.

// ownBoxes says every task builds on a box of its own here.
func (s *Server) ownBoxes(cfg setup.Config) bool {
	return cfg.BuildBox.EveryTask && cfg.Workshop.BoxBudget() > 0 && (s.projectBox != nil || s.provider(boxProvider(cfg)) != nil)
}

func boxProvider(cfg setup.Config) string { return cmp.Or(cfg.Workshop.BoxProvider, "daytona") }

// keepsOffMac says a work's heavy commands may not run on this Mac.
func (s *Server) keepsOffMac(w api.Work, cfg setup.Config) bool {
	return !w.BuildsHere && !terminalAgent(w.Agent) && s.ownBoxes(cfg)
}

// makeBox makes a build box for a work and has the work build on it. It
// returns its id and name once the provider has accepted it; waitBox waits for its tools.
func (s *Server) makeBox(workID string, repos []string) (id, name string, _ error) {
	cfg, _ := setup.Load(s.StateDir)
	budget := cfg.Workshop.BoxBudget()
	if budget <= 0 {
		return "", "", errors.New("boxes for subtasks are turned off")
	}
	if spent := s.boxSpentToday(time.Now()); spent >= budget {
		return "", "", fmt.Errorf("today's box budget ($%.0f) is spent", budget)
	}
	provider := boxProvider(cfg)
	if s.projectBox == nil && s.provider(provider) == nil {
		return "", "", errors.New("add a " + provider + " key in Settings > Providers to give it a box")
	}
	scan, err := s.scanTask(workID, repos)
	if err != nil {
		return "", "", err
	}
	name = "ws-" + workID
	// The last box's name may not be free yet.
	if n := s.boxesMade(workID); n > 0 {
		name += fmt.Sprintf("-%d", n+1)
	}
	req := api.NewMachine{Provider: provider, Name: name, Repos: repos, Needs: scan.Needs,
		VCPU: max(scan.VCPU, 2), MemoryGiB: max(scan.MemoryGiB, 4), AutoStopMinutes: 30}
	mk := s.projectBox
	if mk == nil {
		mk = s.NewMachine
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	box, err := mk(ctx, req)
	cancel()
	if err != nil {
		return "", "", fmt.Errorf("the box couldn't be made (%w)", err)
	}
	_ = s.Store.AddProjectBox(store.ProjectBox{BoxID: box.ID, Provider: provider, WorkID: workID,
		PerHour: box.PricePerHour, Created: time.Now().Unix()})
	b := &api.BuildBox{Provider: provider, ID: box.ID, Name: req.Name, Docker: api.WantsDocker(scan.Needs)}
	if !cfg.BuildBox.EveryTask {
		b.Fallback = api.FallbackLocal
	}
	if _, err := s.setBuildBox(workID, b); err != nil {
		s.deleteSubtaskBox(provider, box.ID)
		return "", "", err
	}
	return box.ID, req.Name, nil
}

// scanTask reads what a task's repos need, from its own worktrees: the main
// checkout may be behind, or its branch may change the tools.
func (s *Server) scanTask(workID string, repos []string) (api.ScanResult, error) {
	w, err := s.Store.Get(workID)
	if err != nil {
		return s.Scan(repos)
	}
	var paths []string
	for _, r := range w.Repos {
		if _, err := os.Stat(r.Worktree); err == nil && slices.Contains(repos, r.Name) {
			paths = append(paths, r.Worktree)
		}
	}
	if len(paths) != len(repos) {
		return s.Scan(repos)
	}
	return reposcan.Scan(paths), nil
}

func (s *Server) boxesMade(workID string) (n int) {
	boxes, _ := s.Store.ProjectBoxes(0)
	for _, b := range boxes {
		if b.WorkID == workID {
			n++
		}
	}
	return n
}

// boxSettling says a box Lasagna made is still getting its tools.
func (s *Server) boxSettling(id string) bool {
	r, ok := s.boxRecord(id)
	return ok && (r.Phase == api.PhaseCreating || r.Phase == api.PhaseInstalling)
}

// waitBox waits until a new box has its tools. The box going away (its task
// was retired, or the user destroyed it) is an error too.
func (s *Server) waitBox(id string) error {
	for end := time.Now().Add(bootTimeout + installTimeout); s.boxSettling(id); time.Sleep(pollEvery) {
		if time.Now().After(end) {
			return errors.New("its box took too long to set up")
		}
	}
	r, ok := s.boxRecord(id)
	switch {
	case !ok && s.projectBox == nil:
		return errBoxDropped
	case ok && r.Phase == api.PhaseFailed:
		return fmt.Errorf("its box couldn't be set up (%s)", r.Error)
	}
	return nil
}

var errBoxDropped = errors.New("its box was deleted while it was set up")

// startOwnBox makes a work's own box in the background, unless one is on
// its way already.
func (s *Server) startOwnBox(id string) {
	if _, busy := s.boxing.LoadOrStore(id, true); busy {
		return
	}
	go func() {
		defer s.boxing.Delete(id)
		w, err := s.Store.Get(id)
		if err != nil || w.Status == api.StatusCompleted {
			return
		}
		if b := w.BuildBox; b != nil {
			// Left half set up when the daemon stopped, or its setup failed.
			s.deleteSubtaskBox(b.Provider, b.ID)
			_, _ = s.setBuildBox(id, nil)
		}
		var repos []string
		for _, r := range w.Repos {
			repos = append(repos, r.Name)
		}
		box, _, err := s.makeBox(id, repos)
		if err == nil {
			err = s.waitBox(box)
		}
		if errors.Is(err, errBoxDropped) {
			return
		}
		if err != nil {
			s.holdForBox(id, err.Error())
			return
		}
		s.boxReady(id, "This task's build box is ready. Run your heavy commands again: they go there by themselves.")
	}()
}

const noBox = "Its builds have no box: "

// holdForBox stops a work for the user because it has no box to build on.
func (s *Server) holdForBox(id, why string) {
	was, again := s.boxHeld.Swap(id, why)
	st, staged := s.TaskStages().Stages[id]
	reason := noBox + why + ". Lasagna keeps trying. To build it here instead, set its Builds to This Mac."
	switch {
	case staged && (st.Needs == "" || strings.HasPrefix(st.Reason, noBox)):
		if st.Reason != reason {
			_, _ = s.NeedYou(id, api.SetNeeds{Kind: api.NeedsBlocked, Reason: reason})
		}
	case !again || was != why:
		s.notice(api.Notice{Work: id, Title: "No build box", Body: reason})
	}
}

// boxReady takes back what holdForBox asked of the user, and tells a work's
// agent it can build again if it was refused.
func (s *Server) boxReady(id, msg string) {
	s.boxHeld.Delete(id)
	if strings.HasPrefix(s.TaskStages().Stages[id].Reason, noBox) {
		_, _ = s.NeedYou(id, api.SetNeeds{})
	}
	if _, asked := s.boxAsked.LoadAndDelete(id); asked {
		s.tell(id, msg, api.DeliveryUnblocked)
	}
}

// retryHeld has another go at the boxes that couldn't be made, and lets go
// of works that may build here after all.
func (s *Server) retryHeld() {
	for id, st := range s.TaskStages().Stages {
		if why, ok := strings.CutPrefix(st.Reason, noBox); ok && !isRemote(id) {
			// Held before the daemon restarted.
			if _, known := s.boxHeld.LoadOrStore(id, strings.Split(why, ". Lasagna keeps")[0]); !known {
				s.boxAsked.Store(id, true)
			}
		}
	}
	cfg, _ := setup.Load(s.StateDir)
	s.boxHeld.Range(func(k, _ any) bool {
		w, err := s.Store.Get(k.(string))
		switch {
		case err != nil || w.Status == api.StatusCompleted:
			s.boxHeld.Delete(k)
		case s.keepsOffMac(w, cfg):
			s.startOwnBox(w.ID)
		default:
			s.boxReady(w.ID, "This task builds on this Mac now. Run what you need again.")
		}
		return true
	})
}

// ownBox is the box Lasagna made for a work that no subtask of a project
// keeps track of, if it has one.
func (s *Server) ownBox(id string) (store.ProjectBox, bool) {
	boxes, _ := s.Store.ProjectBoxes(time.Now().Unix() + 1)
	for _, b := range boxes {
		if b.WorkID == id && b.Deleted == 0 && !s.subtaskHas(b.BoxID) {
			return b, true
		}
	}
	return store.ProjectBox{}, false
}

func (s *Server) subtaskHas(boxID string) bool {
	for _, p := range s.Projects().Projects {
		for _, t := range p.Subtasks {
			if t.BoxID == boxID {
				return true
			}
		}
	}
	return false
}

// dropOwnBox deletes the box Lasagna made for a work.
func (s *Server) dropOwnBox(id string) {
	if b, ok := s.ownBox(id); ok {
		s.deleteSubtaskBox(b.Provider, b.BoxID)
		_, _ = s.setBuildBox(id, nil)
	}
}

// sweepOwnBoxes deletes the boxes of works that are over, or built and
// quiet for long enough that the box stopped itself. One that builds again
// gets a new box.
func (s *Server) sweepOwnBoxes() {
	s.retryHeld()
	boxes, _ := s.Store.ProjectBoxes(time.Now().Unix() + 1)
	stages := s.TaskStages()
	for _, b := range boxes {
		if _, busy := s.boxing.Load(b.WorkID); b.Deleted != 0 || busy {
			continue
		}
		if _, ok := s.boxRecord(b.BoxID); !ok && s.projectBox == nil {
			// Deleted by hand: it no longer costs anything.
			_ = s.Store.EndProjectBox(b.BoxID, time.Now().Unix())
			continue
		}
		w, err := s.Store.Get(b.WorkID)
		over := errors.Is(err, store.ErrNotFound) || err == nil && w.Status == api.StatusCompleted
		st := stages.Stages[b.WorkID].Stage
		built := (st == api.TaskTesting || st == api.TaskDone) && s.boxMeter(b.BoxID).RunStart == 0
		if (over || built) && !s.subtaskHas(b.BoxID) {
			s.deleteSubtaskBox(b.Provider, b.BoxID)
			if !over {
				_, _ = s.setBuildBox(b.WorkID, nil)
			}
		}
	}
}

// offMac decides a heavy command of a work whose builds stay off this Mac
// and that has no box ready: make the box, and say when to try again.
func (s *Server) offMac(w api.Work) (api.GuardDecision, bool) {
	_, making := s.boxing.Load(w.ID)
	if b := w.BuildBox; b != nil {
		rec, _ := s.boxRecord(b.ID)
		own, ok := s.ownBox(w.ID)
		// A box you picked is used as it is, as before.
		mine := ok && own.BoxID == b.ID
		if !making && !(mine && (s.boxSettling(b.ID) || rec.Phase == api.PhaseFailed)) {
			return api.GuardDecision{}, false
		}
	}
	s.boxAsked.Store(w.ID, true)
	if why, held := s.boxHeld.Load(w.ID); held && !making {
		s.startOwnBox(w.ID)
		return deny("Heavy commands run on this task's own build box, not on this Mac, and there is none: %s. Lasagna has told the user and keeps trying. Do what you can without it, or end your turn: you're told when the box is ready. Don't try to run it another way.", why), true
	}
	s.startOwnBox(w.ID)
	return deny("Heavy commands run on this task's own build box, not on this Mac. Lasagna is making the box now, which takes a few minutes. Carry on with something else, or end your turn: you're told when it's ready, then run this again. Don't try to run it another way."), true
}

func deny(f string, a ...any) api.GuardDecision {
	return api.GuardDecision{Decision: "deny", Reason: fmt.Sprintf(f, a...)}
}

// startsDocker matches a docker command that does real work, worth making
// a box for; looking at containers isn't.
var startsDocker = regexp.MustCompile(`\bdocker(?:-compose|\s+compose)?\s(?:[^&|;]*\s)?(?:up|run|build|buildx|start|create|pull)\b`)

// buildsForMac says a worktree holds an iOS or Mac app, whose own build has
// to run here.
func buildsForMac(worktrees []string) bool {
	for _, w := range worktrees {
		for _, p := range []string{"ios/Podfile", "Podfile", "Package.swift", "*.xcodeproj", "*/Package.swift", "*/*.xcodeproj"} {
			if m, _ := filepath.Glob(filepath.Join(w, p)); len(m) > 0 {
				return true
			}
		}
	}
	return false
}

// localPrefix is the LASAGNA_LOCAL=1 at the start of a line.
var localPrefix = regexp.MustCompile(`^\s*` + boxsync.LocalEnv + `=\S*\s+`)

// strict tightens where a heavy line goes for a work whose builds stay off
// this Mac: one that would have stayed here is refused, with what to do.
func (s *Server) strict(d boxsync.Decision, cfg setup.Config, cwd, cmd string, worktrees []string, r boxsync.Rules) api.GuardDecision {
	if d.Reason != "" {
		msg := "Heavy commands run on this task's build box, not on this Mac, and this line can't go there: " + d.Reason + ". Split it so the heavy part is its own command, using only paths inside this task's worktrees."
		if buildsForMac(worktrees) {
			msg += " If it's part of an iOS or Mac app build, which has to run here, put " + boxsync.LocalEnv + "=1 in front."
		}
		return deny("%s", msg)
	}
	if repo, _, ok := s.checkoutOf(cfg, cwd); ok && boxsync.RouteWith(cmd, cwd, []string{repo.Path}, r).Remote {
		return deny("Heavy commands run on this task's build box, not on this Mac, and only its own worktrees are there. Run it from this task's worktree of %s instead of the shared checkout (repo_add gives you one).", repo.Name)
	}
	return api.GuardDecision{}
}

// intoWorktree splits `cd <worktree> && rest` typed from outside it (or
// with the full path, which the box doesn't have): the cd stays here and
// the rest runs in the same place on the box.
func intoWorktree(cmd, cwd string, worktrees []string) (head, rest, dir string) {
	m := leadCd.FindStringSubmatchIndex(cmd)
	if m == nil {
		return "", cmd, cwd
	}
	to := unquote(cmd[m[2]:m[3]])
	dir = abs(to, cwd)
	if boxsync.Inside(dir, worktrees) && (filepath.IsAbs(to) || strings.HasPrefix(to, "~/") || !boxsync.Inside(cwd, worktrees)) {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return strings.TrimSpace(cmd[:m[1]]) + " ", strings.TrimSpace(cmd[m[1]:]), dir
		}
	}
	return "", cmd, cwd
}
