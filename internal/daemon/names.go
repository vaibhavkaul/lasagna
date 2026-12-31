package daemon

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/work"
)

// Every agent of a workshop project has a first name, unique in the project,
// which the user and the agents call it by. The machine that keeps the
// project's plan gives the names; a joined machine's tasks have theirs from
// there. An agent reads its name and its team in its instruction file, and
// hears what changed since at the end of the next message it gets anyway.

// The names to give: short, easy to say and to tell apart when dictated, no
// common English words, and no models or tools.
var agentNames = [2][]string{
	strings.Fields(`Aisha Anjali Beatriz Bridget Bronwyn Camila Chloe Cosima Dagny Deborah Dolores Eleni
		Elspeth Esther Fatima Folake Freya Gabriela Galina Haruka Imogen Ines Ingrid Joanna Jocelyn Kavita
		Keiko Kerstin Lakshmi Leilani Lucia Miriam Monika Nadia Naomi Natasha Oksana Olga Paloma Parvati
		Rachel Rebecca Rosalind Sofia Soledad Sunniva Svetlana Tatiana Teresa Tomoko Ursula Violeta Vivian
		Wanjiru Winifred Yasmin Yolanda Yuki Zainab Zoya`),
	strings.Fields(`Adebayo Anders Bjorn Cedric Chidi Cormac Desmond Dmitri Duncan Eduardo Emeka Farouk
		Fergus Giorgos Gustavo Hassan Henrik Hiroshi Humphrey Ibrahim Ignacio Jamal Jerome Kenji Kwame Lars
		Lorenzo Magnus Mateo Mikhail Mustafa Neville Olumide Omar Patrick Philip Pierre Pradeep Quentin
		Rashid Ravi Rodrigo Sanjay Simon Soren Stefan Takumi Tariq Tendai Thabo Thomas Tobias Ulrich
		Umberto Vikram Vladimir Xavier Yannick Yusuf Zoltan`),
}

// pickName is a free name for a project, from the side with fewer in it.
// Which one differs between projects. Once all are taken they get numbers.
func pickName(project string, taken []string) string {
	free := func(n string) bool {
		return !slices.ContainsFunc(taken, func(t string) bool { return strings.EqualFold(t, n) })
	}
	order := func(n string) string { h := sha256.Sum256([]byte(project + "/" + n)); return string(h[:]) }
	used := [2]int{}
	for i, side := range agentNames {
		for _, n := range side {
			if !free(n) {
				used[i]++
			}
		}
	}
	first := int(order("")[0]) % 2
	if used[0] != used[1] {
		first = 0
		if used[1] < used[0] {
			first = 1
		}
	}
	for n := 1; ; n++ {
		for _, side := range []int{first, 1 - first} {
			best := ""
			for _, name := range agentNames[side] {
				if n > 1 {
					name = fmt.Sprintf("%s %d", name, n)
				}
				if free(name) && (best == "" || order(name) < order(best)) {
					best = name
				}
			}
			if best != "" {
				return best
			}
		}
	}
}

// teamOf is a project's named agents: its lead, its verifier, then its
// steps as added, with the ones taken off the plan last.
func teamOf(p api.Project, names []store.AgentName) []api.TeamMember {
	var out []api.TeamMember
	add := func(m api.TeamMember) {
		if i := slices.IndexFunc(names, func(n store.AgentName) bool { return n.Member == m.Key }); i >= 0 {
			m.Name = names[i].Name
			out = append(out, m)
		}
	}
	add(api.TeamMember{Key: api.MemberLead, Role: api.RoleLead, WorkID: p.ID})
	add(api.TeamMember{Key: api.MemberVerifier, Role: api.RoleVerifier, WorkID: p.Verifier})
	for _, t := range slices.Concat(p.Subtasks, p.Retired) {
		if !t.Linked {
			add(api.TeamMember{Key: t.Key, Role: api.RoleStep, Title: t.Title, WorkID: t.WorkID, Retired: t.Retired != 0})
		}
	}
	return out
}

// nameAgents names the agents of every project that have no name yet, and
// also the given member of a project, whose task is about to be made.
func (s *Server) nameAgents(project, member string) {
	if s.Store == nil {
		return
	}
	s.nameMu.Lock()
	ps, err := s.Store.Projects()
	all, nerr := s.Store.AgentNames()
	if err != nil || nerr != nil {
		s.nameMu.Unlock()
		return
	}
	var changed, named []string
	for id, p := range ps.Projects {
		taken, has := []string{}, map[string]bool{}
		for _, n := range all[id] {
			taken, has[n.Member] = append(taken, n.Name), true
		}
		steps := slices.Concat(p.Subtasks, p.Retired)
		slices.SortStableFunc(steps, func(a, b api.Subtask) int { return int(a.Created - b.Created) })
		want := []api.TeamMember{{Key: api.MemberLead, WorkID: id}}
		if p.Verifier != "" || id == project && member == api.MemberVerifier {
			want = append(want, api.TeamMember{Key: api.MemberVerifier, WorkID: p.Verifier})
		}
		for _, t := range steps {
			taken = append(taken, t.Key) // a name that is a step's key would mean either
			if !t.Linked && (t.WorkID != "" || id == project && member == t.Key) {
				want = append(want, api.TeamMember{Key: t.Key, WorkID: t.WorkID})
			}
		}
		was := len(named)
		for _, m := range want {
			if has[m.Key] {
				continue
			}
			name := pickName(id, taken)
			if err := s.Store.SetAgentName(id, m.Key, name); err != nil {
				debugf("project %s: %s couldn't be named: %v", id, m.Key, err)
				continue
			}
			taken, named = append(taken, name), append(named, m.WorkID)
		}
		if len(named) > was {
			changed = append(changed, id)
		}
	}
	s.nameMu.Unlock()
	for _, id := range changed {
		s.writeTeam(id)
	}
	for _, id := range named {
		s.republish(id)
	}
}

// NameAgents names the agents of projects from before agents had names.
func (s *Server) NameAgents() { s.nameAgents("", "") }

// republish sends the clients a task again.
func (s *Server) republish(id string) {
	if id == "" {
		return
	}
	if isRemote(id) {
		s.republishRemote(id)
	} else if w, err := s.Store.Get(id); err == nil {
		s.publish("updated", w)
	}
}

// writeTeam puts a project's team as it is now in the instruction file of
// each of its agents here. A running one isn't told by that.
func (s *Server) writeTeam(id string) {
	p := s.Projects().Projects[id]
	for _, m := range p.Team {
		if m.WorkID == "" || isRemote(m.WorkID) {
			continue
		}
		w, err := s.Store.Get(m.WorkID)
		if err != nil || w.Status == api.StatusCompleted {
			continue
		}
		if _, err := os.Stat(w.Folder); err != nil {
			continue
		}
		file, note := filepath.Join(w.Folder, work.TeamNote), teamNote(p, m.Key)
		if was, _ := os.ReadFile(file); string(was) != note {
			_ = os.WriteFile(file, []byte(note), 0o644)
			_ = work.WriteClaudeMD(w)
		}
		if w.Status == api.StatusQueued {
			s.toldTeam(p, m.Key) // it reads the file when it starts
		}
	}
}

// toldTeam records that an agent knows its project's names as they are.
func (s *Server) toldTeam(p api.Project, member string) {
	told := map[string]string{}
	for _, m := range p.Team {
		told[m.Key] = m.Name
	}
	_ = s.Store.SetNamesTold(p.ID, member, told)
}

// newMember is a project with a member named whose task is about to be made.
func (s *Server) newMember(project, member string) api.Project {
	s.nameAgents(project, member)
	return s.Projects().Projects[project]
}

const namesInside = "Names are only for inside Lasagna: never put one in a commit, a branch, a PR, a ticket, a comment, a document or anything else that leaves it."

// teamNote is what an agent's instruction file says of its name and team.
func teamNote(p api.Project, member string) string {
	me := memberOf(p, member)
	if me.Name == "" {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## Your name and your team\n\nYou are %s. Every agent of this project has a name, and the user calls you all by it:\n\n", introduce(me))
	for _, m := range p.Team {
		if !m.Retired {
			b.WriteString("- " + introduce(m) + "\n")
		}
	}
	b.WriteString("\nCall each other by name, also when you talk to the user.")
	if me.Role != api.RoleStep {
		b.WriteString(" The project tools take a name wherever they take a step's key, and `subtasks_list` has the team as it is now.")
	}
	b.WriteString(" When somebody joins or gets another name, Lasagna says so at the end of the next message you get. " + namesInside + "\n")
	return b.String()
}

// introduce is an agent with what it does.
func introduce(m api.TeamMember) string {
	if m.Role == api.RoleStep {
		return m.Name + ", on step " + m.Key + " (" + m.Title + ")"
	}
	return m.Name + ", the " + m.Role
}

// teamNews is what an agent hasn't heard of its project's names, to go at
// the end of a message, and what to call once it has it.
func (s *Server) teamNews(id string) (string, func()) {
	none := func() {}
	if s.Store == nil {
		return "", none
	}
	p, me, ok := s.agentOf(id)
	if !ok {
		return "", none
	}
	all, err := s.Store.AgentNames()
	if err != nil {
		return "", none
	}
	names := all[p.ID]
	told := names[slices.IndexFunc(names, func(n store.AgentName) bool { return n.Member == me.Key })].Told
	var news []string
	for _, m := range p.Team {
		was, known := told[m.Key]
		switch {
		case m.Key == me.Key && was != m.Name:
			news = append([]string{"You are now called " + m.Name + "."}, news...)
		case m.Retired || was == m.Name:
		case known:
			news = append(news, was+" is now called "+m.Name+" ("+m.Key+").")
		default:
			news = append(news, "On your team: "+introduce(m)+".")
		}
	}
	if len(news) == 0 {
		return "", none
	}
	if told == nil {
		news[0] = "The agents of this project have names now, which the user and the others call them by. You are " + introduce(me) + "."
		news = append(news, "Call each other by name, also when you talk to the user.", namesInside)
	}
	text := "\n\n(From Lasagna, nothing to do: " + strings.Join(news, " ") + ")"
	return strings.NewReplacer("("+api.MemberLead+")", "(the "+api.RoleLead+")", "("+api.MemberVerifier+")", "(the "+api.RoleVerifier+")").Replace(text),
		func() { s.toldTeam(p, me.Key) }
}

// agentOf is the project a task's agent is on, and what it is there.
func (s *Server) agentOf(id string) (api.Project, api.TeamMember, bool) {
	if names, err := s.Store.WorkNames(); err != nil || names[id] == "" {
		return api.Project{}, api.TeamMember{}, false
	}
	for _, p := range s.Projects().Projects {
		for _, m := range p.Team {
			if m.WorkID == id {
				return p, m, true
			}
		}
	}
	return api.Project{}, api.TeamMember{}, false
}

func memberOf(p api.Project, member string) api.TeamMember {
	if i := slices.IndexFunc(p.Team, func(m api.TeamMember) bool { return m.Key == member }); i >= 0 {
		return p.Team[i]
	}
	return api.TeamMember{}
}

// titled is a member by name with what it is, or only that when it has no
// name: "Maya, the project's lead".
func titled(p api.Project, member, role string) string {
	if n := memberOf(p, member).Name; n != "" {
		return n + ", " + role
	}
	return role
}

func fromLead(p api.Project) string {
	return "From " + titled(p, api.MemberLead, "the project's lead") + ": "
}

func fromVerifier(p api.Project) string {
	return "From " + titled(p, api.MemberVerifier, "the verifier") + ": "
}

// leadName is the lead as the user is told of it.
func leadName(p api.Project) string {
	if n := memberOf(p, api.MemberLead).Name; n != "" {
		return n
	}
	return "the lead"
}

// stepName is a step with its agent's name: "Maya (s1)".
func stepName(p api.Project, key string) string {
	if n := memberOf(p, key).Name; n != "" {
		return n + " (" + key + ")"
	}
	return key
}

// findMember is who an agent means by a key or a name.
func findMember(p api.Project, who string) (string, error) {
	who = strings.TrimSpace(who)
	if who == "lead" || who == "verifier" && p.Verifier != "" {
		return "@" + who, nil
	}
	var found []string
	for _, t := range slices.Concat(p.Subtasks, p.Retired) {
		if t.Key == who {
			found = append(found, t.Key)
		}
	}
	for _, m := range p.Team {
		if strings.EqualFold(m.Name, who) && !slices.Contains(found, m.Key) {
			found = append(found, m.Key)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		var team []string
		for _, m := range p.Team {
			team = append(team, introduce(m))
		}
		return "", badRequestf("nobody on this project goes by %q, and no step has that key. The team: %s", who, strings.Join(team, "; "))
	}
	return "", badRequestf("%q could be step %s or %s: use the step's name or the other's key", who, found[0], introduce(memberOf(p, found[1])))
}

// findStep is findMember for a step.
func findStep(p api.Project, who string) (string, error) {
	key, err := findMember(p, who)
	if err == nil && strings.HasPrefix(key, "@") {
		return "", badRequestf("%s has no step on the plan", cmp.Or(memberOf(p, key).Name, "the "+strings.TrimPrefix(key, "@")))
	}
	return key, err
}

var goodName = regexp.MustCompile(`^\pL[\pL\pM' -]{0,23}$`)

// RenameAgent is the user giving an agent of a project another name.
func (s *Server) RenameAgent(id, name string) (api.Work, error) {
	name = strings.Join(strings.Fields(name), " ")
	s.nameMu.Lock()
	p, me, ok := s.agentOf(id)
	if !ok {
		s.nameMu.Unlock()
		if !isRemote(id) {
			return api.Work{}, badRequest("only the agents of a project have names")
		}
		// Its project may be that machine's own.
		raw, err := s.askNodeAbout(id, http.MethodPut, "agent-name", api.RenameAgent{Name: name})
		if err != nil {
			return api.Work{}, err
		}
		var w api.Work
		if err := json.Unmarshal(raw, &w); err != nil {
			return w, err
		}
		node, _ := splitRemote(id)
		return s.overlayRemote(asRemote(node, w)), nil
	}
	err := func() error {
		defer s.nameMu.Unlock()
		if !goodName.MatchString(name) {
			return badRequest("a name is up to 24 letters")
		}
		for _, no := range []string{"lead", "verifier", "user", "you", "lasagna"} {
			if strings.EqualFold(name, no) {
				return badRequestf("%s would be mixed up with something else: pick another name", name)
			}
		}
		for _, m := range p.Team {
			if m.Key != me.Key && strings.EqualFold(m.Name, name) {
				return badRequestf("%s is already on this project: pick another name", introduce(m))
			}
		}
		if slices.ContainsFunc(slices.Concat(p.Subtasks, p.Retired), func(t api.Subtask) bool { return strings.EqualFold(t.Key, name) }) {
			return badRequestf("%s is a step's key: pick another name", name)
		}
		return s.Store.SetAgentName(p.ID, me.Key, name)
	}()
	if err != nil {
		return api.Work{}, err
	}
	if !isRemote(id) {
		// One that hasn't started is still to read its hand-off.
		if w, err := s.Store.Get(id); err == nil && w.Status == api.StatusQueued {
			if rest, ok := strings.CutPrefix(w.Handoff, "You are "+me.Name+", "); ok {
				_ = s.Store.SetWorkHandoff(id, "You are "+name+", "+rest)
			}
		}
	}
	s.writeTeam(p.ID)
	s.projectsChanged()
	s.republish(id)
	if !isRemote(id) {
		return s.Get(id)
	}
	if w, ok := s.remoteWork(context.Background(), id); ok {
		return w, nil
	}
	return api.Work{}, store.ErrNotFound
}

func (s *Server) renameAgentHandler(w http.ResponseWriter, r *http.Request) {
	var req api.RenameAgent
	if !decode(w, r, &req) {
		return
	}
	out, err := s.RenameAgent(r.PathValue("id"), req.Name)
	reply(w, http.StatusOK, out, err)
}
