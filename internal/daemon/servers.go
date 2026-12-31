package daemon

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/doclinks"
	"github.com/vaibhavkaul/lasagna/internal/pidfile"
)

// Listen is a TCP port a process listens on, and the process's command.
type Listen struct {
	PID     int
	Port    int
	Command string
}

// PortFinder lists the TCP ports the given processes listen on.
type PortFinder func(pids []int) []Listen

// AddServer records something the work's agent runs at a web address, by
// name; the same address again renames it.
func (s *Server) AddServer(id string, req api.AddServer) ([]api.WorkServer, error) {
	raw := strings.TrimSpace(req.URL)
	if !isWebURL(raw) {
		return nil, badRequest("a server needs an http or https address")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = doclinks.Title(raw)
	}
	if _, err := s.Store.Get(id); err != nil {
		return nil, err
	}
	if err := s.Store.AddServer(id, doclinks.Normalize(raw), name, raw); err != nil {
		return nil, err
	}
	return s.Servers(id)
}

// RemoveServer forgets one of the work's servers, by its address or name.
func (s *Server) RemoveServer(id, key string) ([]api.WorkServer, error) {
	key = strings.TrimSpace(key)
	ok, err := s.Store.RemoveServer(id, doclinks.Normalize(key), key)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, badRequestf("this task has no server %q", key)
	}
	return s.Servers(id)
}

// Servers lists what a work runs at web addresses: those its agent named,
// then ports its processes listen on that none of those covers, each
// with whether it answers now.
func (s *Server) Servers(id string) ([]api.WorkServer, error) {
	return s.servers(id, false)
}

func (s *Server) servers(id string, details bool) ([]api.WorkServer, error) {
	w, err := s.Store.Get(id)
	if err != nil {
		return nil, err
	}
	out, err := s.Store.Servers(id)
	if err != nil {
		return nil, err
	}
	if out == nil {
		out = []api.WorkServer{}
	}
	if w.Status != api.StatusCompleted && w.Session != "" {
		find := s.FindPorts
		if find == nil {
			find = lsofPorts
		}
		listeners := find(s.sessionPIDs(w.Session))
		out = mergeServers(out, listeners, details)
	}
	var wg sync.WaitGroup
	for i := range out {
		wg.Add(1)
		go func(v *api.WorkServer) {
			defer wg.Done()
			v.Up = answers(v.URL)
		}(&out[i])
	}
	wg.Wait()
	return out, nil
}

// Match registered local URLs by port, keeping their names and paths.
// A public URL that happens to use the same port is a separate service.
func mergeServers(out []api.WorkServer, listeners []Listen, details bool) []api.WorkServer {
	covered := map[int]bool{}
	for _, v := range out {
		if p := localPort(v.URL); p > 0 {
			covered[p] = true
		}
	}
	byPort := map[int]int{}
	var metadata []workListener
	for _, l := range listeners {
		if details && l.PID > 0 {
			byPort[l.Port] = len(metadata)
			metadata = append(metadata, workListener{PID: l.PID, Name: l.Command})
		}
		if !covered[l.Port] {
			covered[l.Port] = true
			out = append(out, api.WorkServer{Name: l.Command, URL: "http://localhost:" + strconv.Itoa(l.Port), Detected: true})
		}
	}
	if len(metadata) > 0 {
		describeListeners(metadata)
		for i, server := range out {
			if j, ok := byPort[localPort(server.URL)]; ok {
				l := metadata[j]
				out[i].Command = l.Command
				if l.Command == "" {
					out[i].Command = l.Name
				}
				out[i].Folder = l.Folder
			}
		}
	}
	return out
}

// localPort is the port of an address on this machine, else 0.
func localPort(raw string) int {
	u, err := url.Parse(raw)
	if err != nil {
		return 0
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "0.0.0.0", "::1", "::":
	default:
		return 0
	}
	p, _ := strconv.Atoi(hostPort(u))
	return p
}

// hostPort is a URL's port, or its scheme's.
func hostPort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// answers is whether something accepts a connection at the address now.
func answers(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort(u.Hostname(), hostPort(u)), 400*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// trySession ends the name of the session a verifier runs its app in.
const trySession = "-try"

// sessionPIDs are the processes of a work's tmux session, and of the one
// its app runs in: their panes'
// and all their descendants.
func (s *Server) sessionPIDs(session string) []int {
	out, err := s.Tmux.Run("list-panes", "-s", "-t", "="+session, "-F", "#{pane_pid}")
	if err != nil {
		return nil
	}
	if app, err := s.Tmux.Run("list-panes", "-s", "-t", "="+session+trySession, "-F", "#{pane_pid}"); err == nil {
		out += "\n" + app
	}
	seen := map[int]bool{}
	var pids []int
	for _, f := range strings.Fields(out) {
		if p, err := strconv.Atoi(f); err == nil && !seen[p] {
			seen[p] = true
			pids = append(pids, p)
		}
	}
	if len(pids) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ps, err := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil
	}
	return servicePIDs(pids, ps)
}

// Agent CLIs can listen on loopback for their own use. Traverse them to
// find development servers they launch, but never auto-forward the agent
// itself or treat its socket as a work preview.
func servicePIDs(pids []int, out []byte) []int {
	seen := make(map[int]bool, len(pids))
	for _, pid := range pids {
		seen[pid] = true
	}
	allowed := make(map[int]bool)
	children := map[int][]int{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil || pid <= 0 {
			continue
		}
		children[ppid] = append(children[ppid], pid)
		cmd := strings.ToLower(filepath.Base(strings.Join(f[2:], " ")))
		switch cmd {
		case "codex", "claude", "muse", "agy", "lasagna":
			continue
		}
		allowed[pid] = !strings.HasPrefix(cmd, "muse-bin-")
	}
	var services []int
	for i := 0; i < len(pids); i++ {
		if allowed[pids[i]] {
			services = append(services, pids[i])
		}
		for _, c := range children[pids[i]] {
			if !seen[c] {
				seen[c] = true
				pids = append(pids, c)
			}
		}
	}
	return services
}

// lsofPorts asks lsof which TCP ports the processes listen on. Without
// lsof it finds none.
func lsofPorts(pids []int) []Listen {
	return parseLsof(lsofTCP(pids, "-Fpcn"))
}

// lsofTCP limits the listing to the supplied processes and TCP listeners.
func lsofTCP(pids []int, fields string) []byte {
	if len(pids) == 0 {
		return nil
	}
	list := make([]string, len(pids))
	for i, p := range pids {
		list[i] = strconv.Itoa(p)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-iTCP", "-sTCP:LISTEN", "-p", strings.Join(list, ","), fields).Output()
	return out
}

// workListener describes a loopback listener owned by a work's processes.
type workListener struct {
	URL      string `json:"url"`
	Name     string `json:"name"`
	Up       bool   `json:"up"`
	Detected bool   `json:"detected"`
	PID      int    `json:"pid"`
	Command  string `json:"command,omitempty"`
	Folder   string `json:"folder,omitempty"`
}

// parseWorkListeners accepts only explicit loopback bindings from the work's
// processes. Wildcard bindings are intentionally excluded.
func parseWorkListeners(out []byte, pids []int) []workListener {
	allowed := make(map[int]bool, len(pids))
	for _, pid := range pids {
		if pid > 0 {
			allowed[pid] = true
		}
	}
	found := []workListener{}
	seen := map[int]bool{}
	pid, command := 0, ""
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
			command = ""
		case 'c':
			command = line[1:]
		case 'n':
			if !allowed[pid] {
				continue
			}
			host, port, err := net.SplitHostPort(line[1:])
			if err != nil || (host != "127.0.0.1" && host != "::1") {
				continue
			}
			p, err := strconv.Atoi(port)
			if err != nil || p < 1024 || p > 65535 || seen[p] {
				continue
			}
			seen[p] = true
			found = append(found, workListener{
				URL:  "http://" + net.JoinHostPort(host, strconv.Itoa(p)),
				Name: command, Up: true, Detected: true, PID: pid,
			})
		}
	}
	sort.Slice(found, func(i, j int) bool {
		a, _ := url.Parse(found[i].URL)
		b, _ := url.Parse(found[j].URL)
		ap, _ := strconv.Atoi(a.Port())
		bp, _ := strconv.Atoi(b.Port())
		return ap < bp
	})
	return found
}

// Describe only processes that actually own a work listener. Keep arguments
// and absolute paths on the node. Missing metadata must never block a forward.
func describeListeners(list []workListener) {
	if len(list) == 0 {
		return
	}
	commands := map[int]string{}
	var ids []string
	for _, l := range list {
		if _, ok := commands[l.PID]; !ok {
			ids = append(ids, strconv.Itoa(l.PID))
			raw, _ := pidfile.Command(l.PID)
			commands[l.PID] = listenerCommand(raw)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-p", strings.Join(ids, ","), "-d", "cwd", "-Fpn").Output()
	home, _ := os.UserHomeDir()
	folders := listenerFolders(out, home)
	for i, l := range list {
		list[i].Command = commands[l.PID]
		list[i].Folder = folders[l.PID]
	}
}

func listenerFolders(out []byte, home string) map[int]string {
	folders := map[int]string{}
	var pid int
	for line := range strings.SplitSeq(string(out), "\n") {
		if s, ok := strings.CutPrefix(line, "p"); ok {
			pid, _ = strconv.Atoi(s)
		}
		if dir, ok := strings.CutPrefix(line, "n"); ok && pid > 0 && filepath.IsAbs(dir) {
			base := filepath.Base(dir)
			if dir != home && base != "/" && !strings.HasPrefix(base, ".") && len(base) <= 80 && !strings.ContainsAny(base, "\\\r\t") {
				folders[pid] = base
			}
		}
	}
	return folders
}

func (s *Server) listenersHandler(w http.ResponseWriter, r *http.Request) {
	work, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		reply(w, http.StatusOK, nil, err)
		return
	}
	list := []workListener{}
	if work.Status != api.StatusEnded && work.Status != api.StatusQueued && work.Status != api.StatusCompleted && work.Session != "" {
		pids := s.sessionPIDs(work.Session)
		list = parseWorkListeners(lsofTCP(pids, "-Fpcn"), pids)
		describeListeners(list)
	}
	reply(w, http.StatusOK, list, nil)
}

// parseLsof reads lsof -F p,c,n output: a process's command, then the
// addresses it listens on.
func parseLsof(out []byte) []Listen {
	var found []Listen
	seen := map[int]bool{}
	pid, command := 0, ""
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
			command = ""
		case 'c':
			command = line[1:]
		case 'n':
			i := strings.LastIndex(line, ":")
			if i < 0 {
				continue
			}
			p, err := strconv.Atoi(line[i+1:])
			if err != nil || seen[p] {
				continue
			}
			seen[p] = true
			found = append(found, Listen{PID: pid, Port: p, Command: command})
		}
	}
	sort.Slice(found, func(i, j int) bool { return found[i].Port < found[j].Port })
	return found
}

func (s *Server) serversHandler(w http.ResponseWriter, r *http.Request) {
	list, err := s.servers(r.PathValue("id"), r.URL.Query().Get("details") == "1")
	reply(w, http.StatusOK, list, err)
}

func (s *Server) addServerHandler(w http.ResponseWriter, r *http.Request) {
	var req api.AddServer
	if !decode(w, r, &req) {
		return
	}
	list, err := s.AddServer(r.PathValue("id"), req)
	reply(w, http.StatusOK, list, err)
}

func (s *Server) removeServerHandler(w http.ResponseWriter, r *http.Request) {
	list, err := s.RemoveServer(r.PathValue("id"), r.URL.Query().Get("key"))
	reply(w, http.StatusOK, list, err)
}
