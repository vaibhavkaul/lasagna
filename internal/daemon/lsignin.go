package daemon

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/boxsync"
	"github.com/vaibhavkaul/lasagna/internal/cloud"
)

// Sign-ins made on a Lasagna machine, never copied from this Mac: GitHub's
// device code (gh prints it, and the URL, even without a terminal) and
// Claude's sign-in link, whose code the person pastes back and Lasagna
// writes to the waiting process over ssh. A token can be given instead. No
// secret is logged, kept on this Mac or sent back.

// signInTimeout is how long a device-code or link sign-in may wait for
// the person to finish it: GitHub's device codes last 15 minutes.
const signInTimeout = 15 * time.Minute

type signInFlow struct {
	mu    sync.Mutex
	view  api.SignIn
	cmd   *exec.Cmd
	stdin io.WriteCloser
	// out is what the process printed so far, for finding the code and the
	// URL (never logged: Claude's URL carries its sign-in state).
	out strings.Builder
}

type signInFlows struct {
	mu sync.Mutex
	by map[string]*signInFlow // id + "/" + tool
}

var signInStates sync.Map // *Server -> *signInFlows

func (s *Server) signInFlows() *signInFlows {
	v, _ := signInStates.LoadOrStore(s, &signInFlows{by: map[string]*signInFlow{}})
	return v.(*signInFlows)
}

func (s *Server) flow(id, tool string) *signInFlow {
	fs := s.signInFlows()
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.by[id+"/"+tool]
}

func (s *Server) setFlow(id, tool string, f *signInFlow) {
	fs := s.signInFlows()
	fs.mu.Lock()
	defer fs.mu.Unlock()
	if old := fs.by[id+"/"+tool]; old != nil && old.cmd != nil && old.cmd.Process != nil {
		_ = old.cmd.Process.Kill()
	}
	fs.by[id+"/"+tool] = f
}

// signInView is the stored sign-ins with any flow under way over them.
func (s *Server) signInView(id string, stored api.MachineSignIns) api.MachineSignIns {
	out := stored
	for tool, dst := range map[string]*api.SignIn{"github": &out.GitHub, "claude": &out.Claude} {
		if f := s.flow(id, tool); f != nil {
			f.mu.Lock()
			if f.view.State == api.SignInStarted || f.view.State == api.SignInFailed {
				*dst = f.view
			}
			f.mu.Unlock()
		}
		if dst.State == "" {
			dst.State = api.SignInNone
		}
	}
	return out
}

var (
	ghCode     = regexp.MustCompile(`one-time code: ([A-Z0-9]{4}-[A-Z0-9]{4})`)
	ghURL      = regexp.MustCompile(`https://github\.com/login/device\S*`)
	anyURL     = regexp.MustCompile(`https://[^\s"'<>\x1b]+`)
	ansiEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07`)
	tokenChars = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{8,1000}$`)
)

// claudeSignInURL is the first link in Claude's sign-in output that goes
// to Claude or Anthropic over https. The box writes that output, so a
// link anywhere else is never shown as the place to sign in.
func claudeSignInURL(text string) string {
	for _, raw := range anyURL.FindAllString(text, -1) {
		if signInHost(raw) {
			return raw
		}
	}
	return ""
}

// signInHost reports whether raw is an https link to a sign-in page Lasagna
// shows: GitHub's, or Claude's (claude.ai, claude.com, anthropic.com and
// their subdomains, such as console.anthropic.com).
func signInHost(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "github.com" {
		return true
	}
	for _, d := range []string{"claude.ai", "claude.com", "anthropic.com"} {
		if h == d || strings.HasSuffix(h, "."+d) {
			return true
		}
	}
	return false
}

// signInCommands are what runs on the box for each flow.
const (
	ghDevice = `GH_BROWSER=true BROWSER=true gh auth login --web --git-protocol https -h github.com`
	ghToken  = `gh auth login --with-token -h github.com --git-protocol https && gh auth setup-git -h github.com`
	// claudeWeb is claude's sign-in: without a terminal it prints its link
	// and reads the code from stdin ("Paste code here if prompted >").
	claudeWeb = `BROWSER=true claude auth login`
	// claudeEnv writes the token line from stdin into the daemon's
	// environment file, replacing any earlier one.
	claudeEnv = `umask 077 && f="` + cloud.MachineEnvFile + `" && mkdir -p "$(dirname "$f")" && touch "$f" && ` +
		`grep -v -e '^CLAUDE_CODE_OAUTH_TOKEN=' -e '^ANTHROPIC_API_KEY=' "$f" > "$f.new"; cat >> "$f.new" && mv "$f.new" "$f"`
	// tmuxEnv sets the NAME=value line from stdin in the agents' tmux
	// server's global environment, when it runs. The value never goes on a
	// command line, where any user of the box could read it: the shell's
	// own printf writes the command to a file only this user can read, and
	// tmux reads it from there. (A token is only tokenChars, so it can't
	// end the quotes.)
	tmuxEnv = `umask 077; IFS= read -r line; f="$(mktemp)" || exit 0
printf "set-environment -g %s '%s'\n" "${line%%=*}" "${line#*=}" > "$f"
tmux -L lasagna list-sessions >/dev/null 2>&1 && tmux -L lasagna source-file "$f" 2>/dev/null; rm -f "$f"; true`
	// signInProbe prints whether gh and claude are signed in, and as whom.
	// claude auth status says signed in for any token in the environment,
	// good or not, so a token is also tried on a call that needs it (the
	// models list, which costs nothing): CLAUDE_CHECK is its HTTP status.
	// The token goes to curl on stdin, never on a command line.
	signInProbe = `if gh auth status -h github.com >/dev/null 2>&1; then echo "GH:yes:$(gh api user -q .login 2>/dev/null)"; else echo GH:no; fi
( set -a; [ -f "` + cloud.MachineEnvFile + `" ] && . "` + cloud.MachineEnvFile + `"; set +a; printf 'CLAUDE:'; claude auth status --json 2>/dev/null | tr -d '\n'; echo
check() { printf 'CLAUDE_CHECK:'; curl -s -o /dev/null -w '%{http_code}' -m 20 -H @- -H 'anthropic-version: 2023-06-01' https://api.anthropic.com/v1/models 2>/dev/null; echo; }
if [ -n "$CLAUDE_CODE_OAUTH_TOKEN" ]; then printf 'Authorization: Bearer %s\nanthropic-beta: oauth-2025-04-20\n' "$CLAUDE_CODE_OAUTH_TOKEN" | check
elif [ -n "$ANTHROPIC_API_KEY" ]; then printf 'x-api-key: %s\n' "$ANTHROPIC_API_KEY" | check; fi )`
)

// tokenRefused is what a machine's Claude sign-in says when its token
// was turned down.
const tokenRefused = "Claude turned down the token: sign in again, or paste a new one"

// readSignInProbe reads signInProbe's output: the GitHub and Claude
// sign-ins as the box has them. A token Claude's API refuses (401) is
// failed, not signed in.
func readSignInProbe(out string) (gh, claude api.SignIn) {
	var ghUser string
	var cl struct {
		LoggedIn bool   `json:"loggedIn"`
		Email    string `json:"email"`
	}
	ghOK, refused := false, false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "GH:yes"):
			ghOK, ghUser = true, strings.TrimPrefix(strings.TrimPrefix(line, "GH:yes"), ":")
		case strings.HasPrefix(line, "CLAUDE_CHECK:"):
			refused = strings.TrimPrefix(line, "CLAUDE_CHECK:") == "401"
		case strings.HasPrefix(line, "CLAUDE:"):
			_ = json.Unmarshal([]byte(strings.TrimPrefix(line, "CLAUDE:")), &cl)
		}
	}
	state := func(ok bool) string {
		if ok {
			return api.SignInDone
		}
		return api.SignInNone
	}
	gh = api.SignIn{State: state(ghOK), Account: strings.TrimSpace(ghUser)}
	claude = api.SignIn{State: state(cl.LoggedIn), Account: cl.Email}
	if cl.LoggedIn && refused {
		claude = api.SignIn{State: api.SignInFailed, Via: "token", Error: tokenRefused}
	}
	return gh, claude
}

// StartSignIn starts a sign-in on a machine: tool is "github" or
// "claude". Without a token it starts the device-code or link flow and
// returns once the code or link is there.
func (s *Server) StartSignIn(ctx context.Context, provider, id, tool string, req api.StartSignIn) (api.SignIn, error) {
	p, _, err := s.findMachine(provider, id)
	if err != nil {
		return api.SignIn{}, err
	}
	if err := s.needConnected(id); err != nil {
		return api.SignIn{}, err
	}
	token := strings.TrimSpace(req.Token)
	req.Token = ""
	if token != "" {
		return s.tokenSignIn(ctx, p, id, tool, token, req.TokenKind)
	}
	var command string
	switch tool {
	case "github":
		command = ghDevice
	case "claude":
		command = claudeWeb
	default:
		return api.SignIn{}, errors.New("sign in to github or claude")
	}
	if err := s.refreshSSH(ctx, p, id); err != nil {
		return api.SignIn{}, err
	}
	f := &signInFlow{view: api.SignIn{State: api.SignInStarted, Via: map[string]string{"github": "device", "claude": "web"}[tool]}}
	// The flow outlives this request (the person finishes it in a
	// browser), but not signInTimeout: one nobody finishes is stopped.
	flowCtx, stop := context.WithTimeout(context.Background(), signInTimeout)
	cmd := exec.CommandContext(flowCtx, sshProgram, sshArgs(boxsync.ConfigPath(s.StateDir), boxsync.Alias(id), machineEnv+command)...)
	cmd.WaitDelay = 5 * time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		stop()
		return api.SignIn{}, err
	}
	pr, pw := io.Pipe()
	cmd.Stdout, cmd.Stderr = pw, pw
	f.cmd, f.stdin = cmd, stdin
	if err := cmd.Start(); err != nil {
		stop()
		return api.SignIn{}, err
	}
	s.setFlow(id, tool, f)
	s.setStage(id, api.StageSignIn, func(st *api.MachineStage) {
		st.State, st.Step = api.StageWaiting, "signing in to "+map[string]string{"github": "GitHub", "claude": "Claude"}[tool]
	})
	found := make(chan struct{})
	var once sync.Once
	go func() {
		rd := bufio.NewReader(pr)
		buf := make([]byte, 4096)
		for {
			n, err := rd.Read(buf)
			if n > 0 {
				f.mu.Lock()
				f.out.Write(buf[:n])
				text := ansiEscape.ReplaceAllString(f.out.String(), "")
				ready := false
				switch tool {
				case "github":
					if m := ghCode.FindStringSubmatch(text); m != nil && f.view.Code == "" {
						f.view.Code = m[1]
						f.view.URL = cmp.Or(ghURL.FindString(text), "https://github.com/login/device")
						// gh waits for Enter before "opening" the browser.
						_, _ = io.WriteString(f.stdin, "\n")
					}
					ready = f.view.Code != ""
				case "claude":
					if u := claudeSignInURL(text); u != "" && f.view.URL == "" {
						f.view.URL = u
					}
					ready = f.view.URL != ""
				}
				f.mu.Unlock()
				if ready {
					once.Do(func() { close(found) })
				}
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		err := cmd.Wait()
		stop()
		_ = pw.Close()
		s.endSignIn(p, id, tool, f, err)
		once.Do(func() { close(found) })
	}()
	select {
	case <-found:
	case <-time.After(45 * time.Second):
	case <-ctx.Done():
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.view.State == api.SignInStarted && f.view.Code == "" && f.view.URL == "" {
		return f.view, errors.New("the sign-in didn't print a code or link in time; try again, or use a token")
	}
	return f.view, nil
}

// endSignIn records how a flow ended and looks again at what's signed in.
func (s *Server) endSignIn(p cloud.Provider, id, tool string, f *signInFlow, err error) {
	f.mu.Lock()
	if err != nil {
		f.view.State = api.SignInFailed
		f.view.Error = "the sign-in ended without finishing (" + err.Error() + ")"
	} else {
		f.view.State = api.SignInDone
	}
	f.view.Code, f.view.URL = "", ""
	f.stdin = nil
	f.mu.Unlock()
	if err == nil && tool == "github" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		_, _ = s.boxSSH(ctx, p, id, "gh auth setup-git -h github.com", nil)
		cancel()
	}
	s.probeSignIn(context.Background(), p, id)
	s.kickMachine(id)
}

// SendClaudeCode writes the code Claude's sign-in page showed to the
// waiting `claude auth login` on the box, and waits for it to finish.
func (s *Server) SendClaudeCode(ctx context.Context, provider, id, code string) (api.SignIn, error) {
	if _, _, err := s.findMachine(provider, id); err != nil {
		return api.SignIn{}, err
	}
	code = strings.TrimSpace(code)
	if code == "" || strings.ContainsAny(code, "\n\r") {
		return api.SignIn{}, errors.New("paste the code Claude showed")
	}
	f := s.flow(id, "claude")
	if f == nil {
		return api.SignIn{}, errors.New("no Claude sign-in is waiting: start one first")
	}
	f.mu.Lock()
	w := f.stdin
	f.mu.Unlock()
	if w == nil {
		return api.SignIn{}, errors.New("that sign-in already ended: start a new one")
	}
	if _, err := io.WriteString(w, code+"\n"); err != nil {
		return api.SignIn{}, err
	}
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		st := f.view
		f.mu.Unlock()
		if st.State != api.SignInStarted {
			if st.State == api.SignInFailed {
				return st, errors.New(st.Error)
			}
			rec, _ := s.boxRecord(id)
			return rec.machine().SignIn.Claude, nil
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return api.SignIn{}, errors.New("Claude didn't finish signing in within 90s")
}

// tokenSignIn signs a machine in with a token: gh reads it on stdin;
// Claude's goes in the box daemon's environment file, and the daemon
// restarts to read it.
func (s *Server) tokenSignIn(ctx context.Context, p cloud.Provider, id, tool, token, kind string) (api.SignIn, error) {
	if !tokenChars.MatchString(token) {
		return api.SignIn{}, errors.New("that doesn't look like a token")
	}
	switch tool {
	case "github":
		if _, err := s.boxSSH(ctx, p, id, ghToken, strings.NewReader(token+"\n")); err != nil {
			return api.SignIn{}, errors.New("gh didn't take the token")
		}
	case "claude":
		name := "CLAUDE_CODE_OAUTH_TOKEN"
		if kind == "api_key" {
			name = "ANTHROPIC_API_KEY"
		}
		if _, err := s.boxSSH(ctx, p, id, claudeEnv, strings.NewReader(name+"="+token+"\n")); err != nil {
			return api.SignIn{}, errors.New("couldn't write the token on the box")
		}
		// The tmux server keeps the environment it started with: new
		// agents get the token from it too.
		_, _ = s.boxSSH(ctx, p, id, tmuxEnv, strings.NewReader(name+"="+token+"\n"))
		if out, err := s.boxSSH(ctx, p, id, cloud.DaemonScript(true), nil); err != nil {
			return api.SignIn{}, fmt.Errorf("the box's daemon didn't restart with the token: %s", tail(out, 5))
		}
		go s.restartIdleAgents(id)
	default:
		return api.SignIn{}, errors.New("sign in to github or claude")
	}
	s.setFlow(id, tool, nil)
	s.probeSignIn(ctx, p, id)
	rec, _ := s.boxRecord(id)
	s.kickMachine(id)
	v := rec.machine().SignIn.GitHub
	if tool == "claude" {
		v = rec.machine().SignIn.Claude
	}
	v.Via = "token"
	if v.State == api.SignInFailed {
		return v, errors.New(v.Error)
	}
	return v, nil
}

// probeSignIn asks the box what's signed in and keeps it. ok is false
// when the box couldn't be asked: what was known stays.
func (s *Server) probeSignIn(ctx context.Context, p cloud.Provider, id string) (gh, claude, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := s.boxSSH(ctx, p, id, signInProbe, nil)
	if err != nil {
		return false, false, false
	}
	ghIn, clIn := readSignInProbe(out)
	s.updateMachine(id, func(m *machineRecord) {
		m.SignIn.GitHub, m.SignIn.Claude = ghIn, clIn
	})
	return ghIn.State == api.SignInDone, clIn.State == api.SignInDone, true
}

// machineSignedIn is the Sign in stage: done once the box is signed in to
// both, else waiting on the person. A probe that couldn't reach the box
// says nothing: a stage done before stays done, and one that wasn't shows
// as still checking rather than signed out.
func (s *Server) machineSignedIn(id string) bool {
	rec, _ := s.boxRecord(id)
	p := s.machineProvider(rec.Provider)
	if p == nil {
		return false
	}
	gh, claude, ok := s.probeSignIn(context.Background(), p, id)
	if !ok {
		if rec.Machine.stage(api.StageSignIn).State == api.StageDone {
			return true
		}
		s.setStage(id, api.StageSignIn, func(st *api.MachineStage) {
			st.State, st.Step = api.StageRunning, "checking the sign-ins"
		})
		return false
	}
	if gh && claude {
		s.setStage(id, api.StageSignIn, func(st *api.MachineStage) {
			r, _ := s.boxRecord(id)
			st.State, st.Step = api.StageDone, ""
			st.Detail = strings.Trim("GitHub "+r.Machine.SignIn.GitHub.Account+", Claude "+r.Machine.SignIn.Claude.Account, " ,")
		})
		return true
	}
	var missing []string
	if !gh {
		missing = append(missing, "GitHub")
	}
	if !claude {
		missing = append(missing, "Claude")
	}
	s.setStage(id, api.StageSignIn, func(st *api.MachineStage) {
		st.State, st.Step = api.StageWaiting, "sign in to "+strings.Join(missing, " and ")
	})
	return false
}

// ---- handlers ----

func (s *Server) signInStatusHandler(w http.ResponseWriter, r *http.Request) {
	provider, id := r.PathValue("provider"), r.PathValue("id")
	p, rec, err := s.findMachine(provider, id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	if r.URL.Query().Get("probe") == "1" && s.needConnected(id) == nil {
		s.probeSignIn(r.Context(), p, id)
		rec, _ = s.boxRecord(id)
	}
	writeJSON(w, http.StatusOK, s.signInView(id, rec.machine().SignIn))
}

func (s *Server) signInHandler(tool string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req api.StartSignIn
		if !decodeOptional(w, r, &req) {
			return
		}
		out, err := s.StartSignIn(r.Context(), r.PathValue("provider"), r.PathValue("id"), tool, req)
		req.Token = ""
		reply(w, http.StatusOK, out, err)
	}
}

func (s *Server) claudeCodeHandler(w http.ResponseWriter, r *http.Request) {
	var req api.SignInCode
	if !decode(w, r, &req) {
		return
	}
	out, err := s.SendClaudeCode(r.Context(), r.PathValue("provider"), r.PathValue("id"), req.Code)
	req.Code = ""
	reply(w, http.StatusOK, out, err)
}

// restartIdleAgents starts again, after a Claude token sign-in, the agents
// on a machine that aren't in the middle of something (idle, or stuck
// starting at Claude's login): their processes kept the old environment.
// Each carries on its conversation, as resuming an ended work does.
func (s *Server) restartIdleAgents(id string) {
	rec, ok := s.boxRecord(id)
	if !ok || !rec.isMachine() {
		return
	}
	p := s.machineProvider(rec.Provider)
	n, on, err := s.nodeNamed(rec.Machine.Name)
	if p == nil || err != nil || !on {
		return
	}
	var restart []api.Work
	for _, w := range s.lastNodeWorks(rec.Machine.Name) {
		if w.Status == api.StatusIdle || w.Status == api.StatusStarting {
			restart = append(restart, w)
		}
	}
	if len(restart) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var kill []string
	for _, w := range restart {
		_, local := splitRemote(w.ID)
		kill = append(kill, "tmux -L lasagna kill-session -t "+shellQuote("="+local)+" 2>/dev/null")
	}
	_, _ = s.boxSSH(ctx, p, id, strings.Join(kill, "; ")+"; true", nil)
	time.Sleep(resumeSettle / 2)
	for _, w := range restart {
		_, local := splitRemote(w.ID)
		for try := 0; try < 5; try++ {
			res, err := s.callHTTP(ctx, n, api.NodeHTTP{Method: http.MethodPost, Path: "/works/" + local + "/resume"})
			if err == nil && res.Status < 300 {
				break
			}
			time.Sleep(2 * time.Second)
		}
	}
}
