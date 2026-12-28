package daemon

import (
	"bufio"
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

// GitHub, Codex and Muse print a device code on the machine. Claude prints
// a browser link and reads the code from the browser over SSH. GitHub and
// Claude also accept tokens. Provider credentials are kept on the machine.

// signInTimeout is how long a device-code or link sign-in may wait for
// the person to finish it: GitHub's device codes last 15 minutes.
const signInTimeout = 15 * time.Minute

type signInFlow struct {
	mu    sync.Mutex
	view  api.SignIn
	cmd   *exec.Cmd
	stdin io.WriteCloser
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

// signInView shows GitHub and installed agents, with their
// pending flows overlaid on the stored sign-ins.
func (s *Server) signInView(id, agent string, stored api.MachineSignIns, installed ...string) api.MachineSignIns {
	out := api.MachineSignIns{GitHub: stored.GitHub, Claude: api.SignIn{State: api.SignInNone}}
	visible := map[string]*api.SignIn{"github": &out.GitHub}
	for _, tool := range append([]string{agent}, installed...) {
		dst := agentSignIn(&out, tool)
		*dst = stored.Agent(tool)
		visible[tool] = dst
	}
	for tool, dst := range visible {
		if f := s.flow(id, tool); f != nil {
			f.mu.Lock()
			if f.view.State == api.SignInStarted || (f.view.State == api.SignInFailed && dst.State != api.SignInDone) {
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

func agentSignIn(ins *api.MachineSignIns, agent string) *api.SignIn {
	switch agent {
	case "codex":
		return &ins.Codex
	case "muse":
		return &ins.Muse
	default:
		return &ins.Claude
	}
}

var (
	ghCode     = regexp.MustCompile(`one-time code: ([A-Z0-9]{4}-[A-Z0-9]{4})`)
	codexCode  = regexp.MustCompile(`(?im)^\s*2\. enter this one-time code[^\r\n]*\r?\n[ \t]*([A-Z0-9]{4,8}-[A-Z0-9]{4,8})[ \t]*\r?\n`)
	museCode   = regexp.MustCompile(`(?im)^\s*(?:confirm this code matches|enter this code):[ \t]*\r?\n[ \t]*([A-Z0-9]{4}-[A-Z0-9]{4})[ \t]*\r?\n`)
	anyURL     = regexp.MustCompile(`https://[^\s"'<>\x1b]+`)
	ansiEscape = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07`)
	tokenChars = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]{8,1000}$`)
)

func readSignInPrompt(tool, output string) (code, link string) {
	output = ansiEscape.ReplaceAllString(output, "")
	var codeMatch []string
	switch tool {
	case "github":
		if match := ghCode.FindStringSubmatch(output); match != nil {
			return match[1], "https://github.com/login/device"
		}
	case "claude":
		return "", claudeSignInURL(output)
	case "codex":
		codeMatch = codexCode.FindStringSubmatch(output)
	case "muse":
		codeMatch = museCode.FindStringSubmatch(output)
	}
	if codeMatch != nil {
		for _, raw := range anyURL.FindAllString(output, -1) {
			if deviceSignInURL(tool, raw, codeMatch[1]) {
				return codeMatch[1], raw
			}
		}
	}
	return "", ""
}

// signInURL accepts HTTPS links without credentials or a port.
func signInURL(raw string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || !strings.EqualFold(u.Host, u.Hostname()) {
		return nil
	}
	return u
}

// claudeSignInURL finds the first link to Claude or Anthropic.
func claudeSignInURL(output string) string {
	for _, raw := range anyURL.FindAllString(output, -1) {
		u := signInURL(raw)
		if u == nil {
			continue
		}
		host := strings.ToLower(u.Host)
		for _, domain := range []string{"claude.ai", "claude.com", "anthropic.com"} {
			if host == domain || strings.HasSuffix(host, "."+domain) {
				return raw
			}
		}
	}
	return ""
}

// deviceSignInURL validates the exact verification endpoints. Muse can put
// the displayed device code in its link so the person only has to confirm it.
func deviceSignInURL(tool, raw, code string) bool {
	u := signInURL(raw)
	if u == nil || strings.Contains(raw, "#") {
		return false
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	switch tool {
	case "codex":
		return strings.EqualFold(u.Host, "auth.openai.com") && path == "/codex/device" && u.RawQuery == ""
	case "muse":
		if !strings.EqualFold(u.Host, "auth.meta.com") || path != "/oauth/device" {
			return false
		}
		if u.RawQuery == "" {
			return true
		}
		query, err := url.ParseQuery(u.RawQuery)
		codes := query["code"]
		return err == nil && len(query) == 1 && len(codes) == 1 && codes[0] == code
	}
	return false
}

// signInCommands are what runs on the box for each flow.
const (
	ghDevice = `GH_BROWSER=true BROWSER=true gh auth login --web --git-protocol https -h github.com`
	ghToken  = `gh auth login --with-token -h github.com --git-protocol https && gh auth setup-git -h github.com`
	// claudeWeb is claude's sign-in: without a terminal it prints its link
	// and reads the code from stdin ("Paste code here if prompted >").
	claudeWeb   = `BROWSER=true claude auth login`
	codexDevice = `NO_COLOR=1 BROWSER=true codex login --device-auth`
	museDevice  = `NO_COLOR=1 BROWSER=true MUSE_NO_AUTO_UPDATE=1 muse login`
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
	ghSignInProbe = `if gh auth status -h github.com >/dev/null 2>&1; then echo "GH:yes:$(gh api user -q .login 2>/dev/null)"; else echo GH:no; fi`
	// Claude reports every token as signed in. Check it on the models
	// endpoint, which makes no model call, passing the token over stdin.
	claudeSignInProbe = `( set -a; [ -f "` + cloud.MachineEnvFile + `" ] && . "` + cloud.MachineEnvFile + `"; set +a; printf 'CLAUDE:'; claude auth status --json 2>/dev/null | tr -d '\n'; echo
check() { printf 'CLAUDE_CHECK:'; curl -s -o /dev/null -w '%{http_code}' -m 20 -H @- -H 'anthropic-version: 2023-06-01' https://api.anthropic.com/v1/models 2>/dev/null; echo; }
if [ -n "$CLAUDE_CODE_OAUTH_TOKEN" ]; then printf 'Authorization: Bearer %s\nanthropic-beta: oauth-2025-04-20\n' "$CLAUDE_CODE_OAUTH_TOKEN" | check
elif [ -n "$ANTHROPIC_API_KEY" ]; then printf 'x-api-key: %s\n' "$ANTHROPIC_API_KEY" | check; fi )`
	codexSignInProbe = `if result=$(codex login status 2>&1); then echo CODEX:yes
else
	case "$result" in
		*"Not logged in") echo CODEX:no ;;
	esac
fi`
	// Muse's usage command checks account access without making a model
	// call. Only its explicit sign-in error confirms a signed-out account.
	museSignInProbe = `if result=$(MUSE_NO_AUTO_UPDATE=1 muse usage --json 2>&1); then echo MUSE:yes
else
	case "$result" in
		*"not logged in: run "*"muse login"*"first"*) echo MUSE:no ;;
	esac
fi`
)

// tokenRefused is what a machine's Claude sign-in says when its token
// was turned down.
const tokenRefused = "Claude turned down the token: sign in again, or paste a new one"

// readSignInProbe reads the GitHub and Claude sign-ins as the box has
// them. A token Claude's API refuses (401) makes the sign-in fail.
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

// StartSignIn signs in to GitHub or to the selected agent on the machine.
func (s *Server) StartSignIn(ctx context.Context, provider, id, tool string, req api.StartSignIn) (api.SignIn, error) {
	p, rec, err := s.findMachine(provider, id)
	if err != nil {
		return api.SignIn{}, err
	}
	agent := rec.Machine.agent()
	if tool != "github" && !rec.Machine.hasAgent(tool) {
		return api.SignIn{}, badRequest("sign in to GitHub or " + api.MachineAgentName(agent))
	}
	token := strings.TrimSpace(req.Token)
	req.Token = ""
	if (token != "" || req.TokenKind != "") && tool != "github" && tool != "claude" {
		return api.SignIn{}, badRequest(api.MachineAgentName(tool) + " uses browser sign-in")
	}
	if err := s.needConnected(id); err != nil {
		return api.SignIn{}, err
	}
	if token != "" {
		return s.tokenSignIn(ctx, p, id, tool, token, req.TokenKind)
	}
	var command string
	via, name := "device", api.MachineAgentName(tool)
	switch tool {
	case "github":
		command, name = ghDevice, "GitHub"
	case "claude":
		command, via = claudeWeb, "web"
	case "codex":
		command = codexDevice
	case "muse":
		command = museDevice
	default:
		return api.SignIn{}, badRequest("unknown sign-in tool")
	}
	if err := s.refreshSSH(ctx, p, id); err != nil {
		return api.SignIn{}, err
	}
	f := &signInFlow{view: api.SignIn{State: api.SignInStarted, Via: via}}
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
	if tool == "github" || tool == agent {
		s.setStage(id, api.StageSignIn, func(st *api.MachineStage) {
			st.State, st.Step = api.StageWaiting, "signing in to "+name
		})
	}
	found := make(chan struct{})
	var once sync.Once
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		rd := bufio.NewReader(pr)
		buf := make([]byte, 4096)
		var output string
		for {
			n, err := rd.Read(buf)
			if n > 0 {
				f.mu.Lock()
				var ready bool
				if f.view.URL == "" {
					// Keep a bounded window of output to find the prompt.
					output += string(buf[:n])
					const promptWindow = 16 * 1024
					if len(output) > promptWindow {
						output = output[len(output)-promptWindow:]
					}
					code, link := readSignInPrompt(tool, output)
					if link != "" {
						f.view.Code, f.view.URL = code, link
						output = ""
						ready = true
					}
				}
				f.mu.Unlock()
				if ready {
					if tool == "github" {
						// gh waits for Enter before opening the browser.
						_, _ = io.WriteString(stdin, "\n")
					}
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
		<-drained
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
		msg := "the sign-in didn't print a code or link in time. Try again"
		if tool == "github" || tool == "claude" {
			msg += " or use a token"
		}
		return f.view, errors.New(msg)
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
	if rec, ok := s.boxRecord(id); ok && rec.isMachine() && (tool == "github" || tool == rec.Machine.agent()) {
		s.kickMachine(id)
	}
}

// SendClaudeCode writes the code Claude's sign-in page showed to the
// waiting `claude auth login` on the box, and waits for it to finish.
func (s *Server) SendClaudeCode(ctx context.Context, provider, id, code string) (api.SignIn, error) {
	_, rec, err := s.findMachine(provider, id)
	if err != nil {
		return api.SignIn{}, err
	}
	if !rec.Machine.hasAgent("claude") {
		return api.SignIn{}, badRequest("this machine is set up for " + api.MachineAgentName(rec.Machine.agent()))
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
		return api.SignIn{}, badRequest("tokens are supported for GitHub and Claude")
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

// deviceSignInState returns an empty state when the CLI gave no definitive
// answer, so transient errors do not erase the last observed sign-in.
func deviceSignInState(out, tool string) string {
	prefix := strings.ToUpper(tool) + ":"
	for _, line := range strings.Split(out, "\n") {
		switch strings.TrimSpace(line) {
		case prefix + "yes":
			return api.SignInDone
		case prefix + "no":
			return api.SignInNone
		}
	}
	return ""
}

// probeSignIn asks the box about GitHub and its selected agent. A failed
// SSH command or inconclusive agent status makes ok false.
func (s *Server) probeSignIn(ctx context.Context, p cloud.Provider, id string) (gh, agentOK, ok bool) {
	rec, ok := s.boxRecord(id)
	if !ok || !rec.isMachine() {
		return false, false, false
	}
	agent := rec.Machine.agent()
	probes := []string{ghSignInProbe}
	for _, a := range []string{"claude", "muse", "codex"} {
		if rec.Machine.hasAgent(a) {
			probes = append(probes, map[string]string{"claude": claudeSignInProbe, "muse": museSignInProbe, "codex": codexSignInProbe}[a])
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := s.boxSSH(ctx, p, id, strings.Join(probes, "\n"), nil)
	if err != nil {
		return false, false, false
	}
	ghIn, cl := readSignInProbe(out)
	states := map[string]api.SignIn{
		"claude": cl,
		"codex":  {State: deviceSignInState(out, "codex")},
		"muse":   {State: deviceSignInState(out, "muse")},
	}
	var nodeID, nodeName string
	updated := s.updateMachine(id, func(m *machineRecord) {
		m.SignIn.GitHub = ghIn
		nodeID, nodeName = m.NodeID, m.Name
		for a, state := range states {
			if rec.Machine.hasAgent(a) && m.hasAgent(a) && state.State != "" {
				*agentSignIn(&m.SignIn, a) = state
			}
		}
	})
	gh = ghIn.State == api.SignInDone
	if gh && updated {
		if nodeID == "" && s.Store != nil {
			// Older machine records may only know the joined node's name.
			if n, err := s.Store.FindNode(nodeName); err == nil && n.Name == nodeName {
				nodeID = n.ID
			}
		}
		if nodeID != "" {
			s.clearNodeGitHubWarning(nodeID)
		}
	}
	return gh, states[agent].State == api.SignInDone, states[agent].State != ""
}

// machineSignedIn is the Sign in stage: done once the box is signed in to
// GitHub and its agent. An inconclusive probe preserves a completed stage.
// During first setup, a failed Codex or Muse check exposes the Retry action.
func (s *Server) machineSignedIn(id string) bool {
	rec, exists := s.boxRecord(id)
	if !exists || !rec.isMachine() {
		return false
	}
	p := s.machineProvider(rec.Provider)
	if p == nil {
		return false
	}
	agent := rec.Machine.agent()
	name := api.MachineAgentName(agent)
	gh, agentOK, ok := s.probeSignIn(context.Background(), p, id)
	if !ok {
		if rec.Machine.stage(api.StageSignIn).State == api.StageDone {
			return true
		}
		if agent != "claude" {
			_ = s.failStage(id, api.StageSignIn, errors.New("couldn't verify sign-in to GitHub and "+name), "")
		} else {
			s.setStage(id, api.StageSignIn, func(st *api.MachineStage) {
				st.State, st.Step = api.StageRunning, "checking the sign-ins"
			})
		}
		return false
	}
	if gh && agentOK {
		s.setStage(id, api.StageSignIn, func(st *api.MachineStage) {
			r, _ := s.boxRecord(id)
			st.State, st.Step = api.StageDone, ""
			signIns := r.machine().SignIn
			github := strings.TrimSpace("GitHub " + signIns.GitHub.Account)
			signedInAgent := strings.TrimSpace(name + " " + signIns.Agent(agent).Account)
			st.Detail = github + ", " + signedInAgent
		})
		return true
	}
	var missing []string
	if !gh {
		missing = append(missing, "GitHub")
	}
	if !agentOK {
		missing = append(missing, name)
	}
	s.setStage(id, api.StageSignIn, func(st *api.MachineStage) {
		st.State, st.Step, st.Detail = api.StageWaiting, "sign in to "+strings.Join(missing, " and "), ""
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
	m := rec.machine()
	writeJSON(w, http.StatusOK, s.signInView(id, m.agent(), m.SignIn, m.InstalledAgents...))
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
