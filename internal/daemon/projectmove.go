package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// A project can have its subtasks built on a joined machine. The project's
// own task, its plan and the workshop stay here; each subtask's task is
// made here and moved there when it starts, and the ones being built move
// once their agent stops. The machine keeps the stages its agents set and
// says them with its works, which is how the room here follows them.

// moveRetry is how long a subtask that couldn't go to its machine waits
// for another try. The machine connecting tries at once.
const moveRetry = 5 * time.Minute

// task is a work here, or a joined machine's as last heard of.
func (s *Server) task(id string) (api.Work, error) {
	if !isRemote(id) {
		return s.Store.Get(id)
	}
	if w, ok := s.cachedRemote(id); ok {
		return w, nil
	}
	return api.Work{}, store.ErrNotFound
}

// tellTask sends a message to a task's agent, here or on a joined machine.
func (s *Server) tellTask(id, msg, source string) error {
	if !isRemote(id) {
		_, err := s.deliver(id, msg, source)
		return err
	}
	news, told := s.teamNews(id)
	_, err := s.askNodeAbout(id, http.MethodPost, "send", Send{Text: msg + news, Enter: true, Deliver: true, Source: source})
	if err == nil {
		told()
	}
	return err
}

// askNodeAbout makes an API call about a joined machine's work there:
// method /works/{id}/what.
func (s *Server) askNodeAbout(id, method, what string, body any) ([]byte, error) {
	name, local := splitRemote(id)
	n, _, err := s.nodeNamed(name)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res, err := s.callHTTP(ctx, n, api.NodeHTTP{Method: method, Path: "/works/" + local + "/" + what, ContentType: "application/json", Body: raw})
	if err != nil {
		return nil, err
	}
	if res.Status >= 300 {
		return nil, badRequest(strings.TrimSpace(string(res.Body)))
	}
	return res.Body, nil
}

// stageThere changes a joined machine's task on that machine, which keeps
// its stage, and says whether it is one of those: an older machine's
// tasks have their stage kept here.
func (s *Server) stageThere(id, what string, body any) (bool, error) {
	if !isRemote(id) {
		return false, nil
	}
	name, local := splitRemote(id)
	n, on, err := s.nodeNamed(name)
	if err != nil {
		return true, err
	}
	if !on {
		return true, badRequestf("%s is offline", name)
	}
	if !s.withLive(n).HasFeature(api.FeatureWorkshop) {
		return false, nil
	}
	out, err := s.askNodeAbout(id, http.MethodPut, what, body)
	if err != nil {
		return true, err
	}
	var there api.TaskStages
	if err := json.Unmarshal(out, &there); err != nil {
		return true, err
	}
	if st, ok := there.Stages[local]; ok && goodStage(&st) {
		if err := s.Store.PutStage(id, st); err != nil {
			return true, err
		}
		s.stagesChanged()
	}
	return true, nil
}

func goodStage(t *api.TaskStage) bool {
	return t != nil && slices.Contains(api.TaskStageOrder, t.Stage) && (t.Needs == "" || slices.Contains(api.NeedsKinds, t.Needs))
}

// worksForMain is this machine's works with their stages, as it tells its
// main.
func (s *Server) worksForMain() ([]api.Work, error) {
	s.hasMain.Store(true)
	works, err := s.Works()
	kept, _ := s.Store.TaskStages() // each machine sees for itself which rest
	stages := kept.Stages
	for i, w := range works {
		if st, ok := stages[w.ID]; ok {
			works[i].Workshop = &st
		}
	}
	return works, err
}

// mirrorStages keeps the stages a joined machine says its works are at.
func (s *Server) mirrorStages(n api.Node, works []api.Work) {
	kept, _ := s.Store.TaskStages()
	have := kept.Stages
	changed := false
	for _, w := range works {
		id := RemoteID(n.Name, w.ID)
		if !goodStage(w.Workshop) || reflect.DeepEqual(have[id], *w.Workshop) {
			continue
		}
		changed = s.Store.PutStage(id, *w.Workshop) == nil || changed
	}
	if changed {
		s.stagesChanged()
	}
}

// nodeSubtasks follows the subtasks built on a machine that just listed
// its works: ones whose agent stopped may move, and ones completed there,
// which it no longer lists, are done.
func (s *Server) nodeSubtasks(n api.Node, listed []api.Work) {
	any := false
	for _, p := range s.Projects().Projects {
		for _, t := range p.Subtasks {
			name, local := splitRemote(t.WorkID)
			if t.Linked || !isRemote(t.WorkID) || name != n.Name {
				continue
			}
			any = true
			if i := slices.IndexFunc(listed, func(w api.Work) bool { return w.ID == t.WorkID }); i >= 0 && listed[i].StatusDetail == api.StuckDetail {
				if _, told := s.stuckTold.LoadOrStore(t.WorkID, true); !told {
					s.tellStuck(t.WorkID)
				}
			} else {
				s.stuckTold.Delete(t.WorkID)
			}
			if t.Stage == api.TaskDone || slices.ContainsFunc(listed, func(w api.Work) bool { return w.ID == t.WorkID }) {
				continue
			}
			go func() {
				// The list may be older than the task: ask.
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				var w api.Work
				if body, err := s.Call(ctx, n.ID, "work.get", map[string]string{"id": local}); err != nil ||
					json.Unmarshal(body, &w) != nil || w.Status != api.StatusCompleted {
					return
				}
				if s.Store.SetStage(t.WorkID, api.TaskDone, time.Now().Unix()) == nil {
					s.stagesChanged()
				}
			}()
		}
	}
	if any {
		go s.advanceProjects()
	}
}

// followMove carries what this machine keeps about a task over to what it
// became on another machine: its area and priority, its place on the
// board, and the project it is a subtask of.
func (s *Server) followMove(from, to string) {
	s.placeLike(to, from)
	stages := s.TaskStages().Stages
	if st, ok := stages[from]; ok {
		if _, there := stages[to]; !there {
			_ = s.Store.PutStage(to, st)
		}
		_ = s.Store.ForgetStage(from)
	}
	_ = s.Store.FollowWork(from, to)
	s.republish(to)
	s.projectsChanged()
	s.stagesChanged()
}

// SetProjectMachine picks where a project's subtasks are built: this
// machine (its name, or "") or a joined one. The ones being built move
// there once their agent stops; ones ready to try or done stay.
func (s *Server) SetProjectMachine(projectID, machine string) (api.Project, error) {
	if _, err := s.workshopProject(projectID); err != nil {
		return api.Project{}, err
	}
	side, err := s.moveSideFor(machine)
	if err != nil {
		return api.Project{}, err
	}
	name := ""
	if side.node != nil {
		if !side.node.HasFeature(api.FeatureWorkshop) {
			return api.Project{}, badRequestf("%s runs an older Lasagna without the workshop; update it first", side.name)
		}
		name = side.name
	}
	p, ok := s.Projects().Projects[projectID]
	if !ok {
		return p, badRequest("this project has no plan yet")
	}
	if err := s.Store.SetProjectMachine(projectID, name); err != nil {
		return p, err
	}
	s.moves.retry()
	for _, t := range p.Subtasks {
		if t.Linked || t.Proposed || t.WorkID == "" {
			continue
		}
		at := ""
		if isRemote(t.WorkID) {
			at, _ = splitRemote(t.WorkID)
		}
		w, err := s.task(t.WorkID)
		started := err == nil && w.Status != api.StatusCompleted && (w.Status != api.StatusQueued || at != "")
		if at == name || !started || t.Ready || allMerged(w) {
			if t.MoveTo != "" {
				_ = s.Store.SetSubtaskMove(projectID, t.Key, "", "")
			}
			continue
		}
		_ = s.Store.SetSubtaskMove(projectID, t.Key, side.name, "Moves to "+side.name+" when its agent stops")
	}
	go s.advanceProjects()
	return s.projectsChanged().Projects[projectID], nil
}

// moveHolds keeps two moves of one subtask apart: the tasks being moved or
// started elsewhere, and when ones that couldn't go are tried again.
type moveHolds struct {
	mu    sync.Mutex
	busy  map[string]bool
	after map[string]time.Time
}

// retry lets the subtasks that couldn't go try again now.
func (h *moveHolds) retry() {
	h.mu.Lock()
	h.after = nil
	h.mu.Unlock()
}

func (h *moveHolds) take(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.busy[id] || time.Now().Before(h.after[id]) {
		return false
	}
	if h.busy == nil {
		h.busy = map[string]bool{}
	}
	h.busy[id] = true
	return true
}

func (h *moveHolds) release(id string, again bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.busy, id)
	if !again {
		if h.after == nil {
			h.after = map[string]time.Time{}
		}
		h.after[id] = time.Now().Add(moveRetry)
	}
}

// going runs f, which takes a subtask's task to another machine, once at a
// time, and not again for a while after it says it failed. f gets the task
// as its machine has it now.
func (s *Server) going(project string, t api.Subtask, f func(w api.Work) bool) {
	if !s.moves.take(t.WorkID) {
		return
	}
	go func() {
		// The pass that asked may have read the project before the last
		// move ended.
		if !slices.ContainsFunc(s.Projects().Projects[project].Subtasks, func(now api.Subtask) bool {
			return now.WorkID == t.WorkID && now.MoveTo == t.MoveTo
		}) {
			s.moves.release(t.WorkID, true)
			return
		}
		w, err := s.task(t.WorkID)
		if err == nil && isRemote(t.WorkID) {
			if now, ok := s.remoteWorkRaw(context.Background(), t.WorkID); ok {
				w = now
			}
		}
		again := err == nil && f(w)
		s.moves.release(t.WorkID, again)
		if again {
			s.advanceProjects()
		}
	}()
}

// moveSubtask moves a subtask being built to t.MoveTo if its agent has
// stopped. One that waits for the user moves after their answer.
func (s *Server) moveSubtask(p api.Project, t api.Subtask, w api.Work, st api.TaskStage) {
	if ready, _ := s.turnOver(w.ID); !ready || st.Needs != "" {
		return
	}
	s.going(p.ID, t, func(w api.Work) bool {
		if t.BoxID != "" {
			s.dropSubtaskBox(p.ID, t)
		} else {
			s.dropOwnBox(t.WorkID)
		}
		moved, err := s.Move(w.ID, t.MoveTo, false)
		if moved.ID == "" {
			note := "Couldn't move to " + t.MoveTo + ": " + err.Error()
			if strings.Contains(err.Error(), "has uncommitted changes") {
				note = "Moves to " + t.MoveTo + " once its changes are committed"
				if note != t.Note {
					_ = s.tellTask(w.ID, "The user is moving this task to "+t.MoveTo+". Commit everything you want to keep on your branch now, then stop: a fresh agent carries on there from the branch.", api.DeliveryProject)
				}
			}
			_ = s.Store.SetSubtaskMove(p.ID, t.Key, t.MoveTo, note)
			s.projectsChanged()
			// Committing ends in another turn: try again when it stops.
			return strings.Contains(note, "are committed") && note != t.Note
		}
		_ = s.Store.SetSubtaskMove(p.ID, t.Key, "", "")
		if !isRemote(moved.ID) && w.Status != api.StatusQueued {
			// Coming back here leaves it to be started; the user just asked.
			if _, err := s.Start(moved.ID); err != nil {
				_ = s.Store.SetSubtaskNote(p.ID, t.Key, "Couldn't start: "+err.Error())
			}
		}
		s.projectsChanged()
		return true
	})
}

// startThere starts a subtask on its project's machine, making it there
// first.
func (s *Server) startThere(p api.Project, t api.Subtask) {
	s.going(p.ID, t, func(w api.Work) bool {
		failed := func(err error) bool {
			_ = s.Store.SetSubtaskNote(p.ID, t.Key, fmt.Sprintf("Waits for %s: %v", p.Machine, err))
			s.projectsChanged()
			return false
		}
		if w.Status != api.StatusQueued {
			return false // started already; the list said otherwise
		}
		id := w.ID
		if !isRemote(id) {
			if now := s.buildsOnNow(p, t); now != "" {
				head, _, _ := strings.Cut(w.Handoff, buildsOnHeading)
				_ = s.Store.SetWorkHandoff(id, head+now)
			}
			moved, err := s.Move(id, p.Machine, false)
			if moved.ID == "" {
				return failed(err)
			}
			id = moved.ID
		}
		if _, err := s.askNodeAbout(id, http.MethodPost, "start", struct{}{}); err != nil {
			return failed(err)
		}
		_, _ = s.StageTask(id, api.TaskPlanning)
		_ = s.Store.SetSubtaskNote(p.ID, t.Key, "")
		s.projectsChanged()
		return true
	})
}
