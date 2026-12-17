// Command lasagna runs a machine's daemon, which keeps each work's agent in
// a tmux session, and the commands that set it up and drive it. The Mac app
// and the web UI are its UIs.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/claudebin"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/config"
	"github.com/vaibhavkaul/lasagna/internal/daemon"
	"github.com/vaibhavkaul/lasagna/internal/hook"
	"github.com/vaibhavkaul/lasagna/internal/macapp"
	"github.com/vaibhavkaul/lasagna/internal/mcpserver"
	"github.com/vaibhavkaul/lasagna/internal/migrate"
	"github.com/vaibhavkaul/lasagna/internal/pidfile"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/stop"
	"github.com/vaibhavkaul/lasagna/internal/store"
	"github.com/vaibhavkaul/lasagna/internal/tmux"
	"github.com/vaibhavkaul/lasagna/internal/uninstall"
	"github.com/vaibhavkaul/lasagna/internal/update"
	"golang.org/x/term"
)

// version is set at release time with -ldflags "-X main.version=<tag>".
var version = "dev"

const usage = `lasagna

  lasagna                                  start the daemon if needed and open the Mac app, or on
                                           other systems print the web UI's link (runs setup first
                                           if this machine has none)
  lasagna setup [workdir] [--depth 2]      find the repos in a work dir, check this machine, write the config
  lasagna daemon [--addr 127.0.0.1:7433]   run this machine's daemon
  lasagna stop [--yes]                     end every agent, the daemon and the tmux server; works
                                           are kept, and opening one resumes its agent
  lasagna uninstall [--yes] [--keep-works] [--force]
                                           remove Lasagna from this machine; refuses while a work
                                           holds changes found nowhere else
  lasagna history [--json]                 completed works, most recent first
  lasagna box exec --work <id> -- <cmd>    run a heavy command on the work's build box (the guard does this for you)
  lasagna aws profiles|check|perms [--profile p] [--region r]
                                           what the AWS provider sees: your ~/.aws profiles, who one
                                           signs in as, and what it may do
  lasagna box cat [--work <id>] <path>     print a file from the work's build box (build output stays there)
  lasagna web [on|off|open]                the web UI: its links, on for other devices or not, open in Chrome
  lasagna theme [list|<name>]              the colour theme every Lasagna UI on this machine uses
  lasagna appearance [system|light|dark]   follow the system, or always light or dark
  lasagna node [ls|invite|remove <name>]   the machines joined to this one (the main)
  lasagna workflow [list|add "<sentence>"|on <name>|off <name>|rm <name>]
                                           your workflows: "when X happens to a work, do Y"
  lasagna teammate [list|show|add <login> [--repo r]...|refresh <login> [--since 24m]|rm <login>]
                                           review profiles: simulations of how the people you work
                                           with review and write code
  lasagna take <work> --as <login>         a review profile's take on a work's plan, changes or PR
                                           (also: lasagna prereview)
  lasagna join <host[:port]> <code> [--name N] | --leave
                                           join this machine to a main; it keeps a connection open
  lasagna app                              open the Mac app (~/Applications/Lasagna.app)
  lasagna update [--force] [--revert] [--json]
                                           install the latest release and restart the daemon on
                                           it; agents keep running. --revert goes back to the
                                           version the last update replaced

for scripts and agents (the UI does all of this for you):
  lasagna work new "<summary>" [--jira SPACE] [--command CMD] [--queue] [--plan] [--handoff-file F] [--parent ID] [--node NAME] [--pair LOGIN]
                                           start a piece of work; keys in the summary are linked,
                                           else --jira creates a ticket in that Jira space
  lasagna work list                        list the works
  lasagna work show [ID] [--json]          one work: tickets, repos, branches, PRs
  lasagna work summary "<text>" [--work ID]
  lasagna work add-repo <repo> [--work ID] add a worktree of a work dir repo to the work
  lasagna work link-ticket <KEY> [--work ID]
  lasagna work attach <image>... [--work ID]
                                           add screenshots to a work; its agent is told once idle
                                           (work new takes --attach <image>, more than once, and
                                           --plan to start the agent in plan mode, and --pair LOGIN
                                           to pair that person's review profile on it)
  lasagna work complete [ID] [--discard]   stop the agent, remove its worktrees, local branches and
                                           folder, and keep a record; refuses while it holds unsaved
                                           work unless --discard
  lasagna work end [ID] [--remove]         stop the agent; --remove is work complete
                                           (--work and ID default to $LASAGNA_WORK)

  lasagna machine ...                      cloud Lasagna machines: boxes and SSH hosts agents run on
                                           (lasagna machine help)

internal: hook, mcp, relay
`

func main() {
	// Run by the Mac app, launchd or a login item, lasagna gets a bare PATH
	// (/usr/bin:/bin:/usr/sbin:/sbin). Add the usual tool folders, so the
	// daemon, update and their agents find tmux, claude and the rest.
	config.FillPath()
	// Commands that start things move the first builds' state into place
	// once. Commands run inside a session (hook, mcp) never do.
	if len(os.Args) < 2 || startsThings(os.Args[1]) {
		if err := migrateOnce(); err != nil {
			fmt.Fprintln(os.Stderr, "lasagna:", err)
			os.Exit(1)
		}
	}
	if len(os.Args) < 2 {
		if err := runDefault(); err != nil {
			fmt.Fprintln(os.Stderr, "lasagna:", err)
			os.Exit(1)
		}
		return
	}
	var err error
	switch os.Args[1] {
	case "setup":
		err = runSetup(os.Args[2:])
	case "version", "--version":
		fmt.Println("lasagna", version)
		return
	case "-h", "--help", "help":
		fmt.Print(usage)
		return
	case "daemon":
		err = runDaemon(os.Args[2:])
	case "work":
		err = runWork(os.Args[2:])
	case "uninstall":
		err = runUninstall(os.Args[2:])
	case "stop":
		err = runStop(os.Args[2:])
	case "hook":
		hook.Run(os.Args[2:])
		return
	case "history":
		err = runHistory(os.Args[2:])
	case "box":
		err = runBox(os.Args[2:])
	case "aws":
		err = runAWS(os.Args[2:])
	case "web":
		err = runWeb(os.Args[2:])
	case "update":
		err = runUpdate(os.Args[2:])
	case "app":
		err = macapp.Open()
	case "node":
		err = runNode(os.Args[2:])
	case "theme":
		err = runTheme(os.Args[2:])
	case "appearance":
		err = runAppearance(os.Args[2:])
	case "join":
		err = runJoin(os.Args[2:])
	case "workflow", "workflows":
		err = runWorkflow(os.Args[2:])
	case "teammate", "teammates":
		err = runTeammate(os.Args[2:])
	case "take", "prereview":
		err = runTake(os.Args[2:])
	case "mcp":
		err = mcpserver.Run(context.Background())
	case "relay":
		err = runRelay(os.Args[2:])
	case "machine", "machines":
		err = runMachine(os.Args[2:])
	default:
		fmt.Print(usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "lasagna:", err)
		os.Exit(1)
	}
}

func runDaemon(args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ExitOnError)
	addr := fs.String("addr", config.Addr(), "address to listen on ($LASAGNA_ADDR)")
	_ = fs.Parse(args)

	home := config.Home()
	token, err := config.EnsureToken(home)
	if err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	db, err := store.Open(config.DBPath(home))
	if err != nil {
		return err
	}
	defer db.Close()
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	if err := config.WriteAddr(home, ln.Addr().String()); err != nil {
		return err
	}
	sock := config.HookSocket(home)
	_ = os.Remove(sock)
	local, err := net.Listen("unix", sock)
	if err != nil {
		return err
	}
	_ = os.Chmod(sock, 0o600)
	// For `lasagna uninstall`, which stops exactly this process.
	_ = pidfile.Write(config.PIDPath(home), os.Getpid())
	srv := &daemon.Server{
		Tmux:       tmux.Tmux{Socket: config.Socket()},
		Token:      token,
		Store:      db,
		StateDir:   home,
		Exe:        exe,
		HookSocket: sock,
		Version:    version,
		Addr:       ln.Addr().String(),
		// The agent runs `lasagna work ...`, so this binary goes first on PATH.
		PaneEnv: []string{"LASAGNA_HOME=" + home, "LASAGNA_SOCKET=" + config.Socket(),
			"PATH=" + filepath.Dir(exe) + string(os.PathListSeparator) + os.Getenv("PATH")},
		// Where work folders are pre-trusted: Claude Code's ~/.claude.json
		// unless a test points it elsewhere.
		ClaudeConfig: os.Getenv("LASAGNA_CLAUDE_CONFIG"),
	}
	// Agents launch Claude Code by its absolute path, found now (quickly)
	// and checked fully in the background, then every so often.
	finder := claudebin.New()
	claudebin.Set(finder.Resolve())
	srv.ClaudeCheck = finder.Check
	go srv.KeepClaude(context.Background())
	// Sessions an older version made still hold the panes of the terminal
	// UI it ran beside each agent: close them, leaving the agents.
	if n, err := update.CloseOldPanes(srv.Tmux); err != nil {
		fmt.Fprintln(os.Stderr, "lasagna: closing old panes:", err)
	} else if n > 0 {
		fmt.Printf("closed %d pane%s left by the old terminal UI\n", n, plural(n))
	}
	// A daemon that stopped while a web viewer fitted a window left it
	// sized by hand.
	srv.ResetWindowSizes()
	// Keep cloud build boxes' running-time meters current in the background.
	go srv.MeterBoxes(context.Background())
	// Where cloud machines' tunnels and relays end: joining and
	// connecting only, over TLS.
	if err := srv.ListenNodes(); err != nil {
		fmt.Fprintln(os.Stderr, "lasagna:", err, "(cloud machines can't connect)")
	}
	// Cloud Lasagna machines: their way back here, and sleeping and waking.
	go srv.KeepMachines(context.Background())
	go srv.Watch(context.Background())
	// Messages for agents that were still on their way when the daemon
	// stopped, and approvals still waiting for the user.
	srv.ResumeDeliveries()
	srv.ResumeApprovals()
	go srv.CheckUpdates(context.Background())
	go srv.WatchBrigade(context.Background())
	go srv.Poll(context.Background())
	go srv.KeepTeammates(context.Background())
	// The web UI for other devices, when it was on before this start.
	go srv.RestoreWeb(context.Background())
	// The main this machine joined, if any.
	srv.RestoreRemote()
	go func() { _ = daemon.NewHTTPServer(srv.LocalHandler()).Serve(local) }()
	fmt.Printf("lasagna daemon on http://%s (socket %s, token in %s)\n", ln.Addr(), config.Socket(), filepath.Join(home, "token"))
	return daemon.NewHTTPServer(srv.Handler()).Serve(ln)
}

// ensureDaemon starts a daemon in the background when none answers.
func ensureDaemon() (*client.Client, error) {
	if c, err := client.Local(); err == nil && c.Health() == nil {
		return c, nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	home := config.Home()
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	log, err := os.OpenFile(filepath.Join(home, "daemon.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "daemon")
	cmd.Stdout, cmd.Stderr = log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	for i := 0; i < 50; i++ {
		time.Sleep(100 * time.Millisecond)
		if c, err := client.Local(); err == nil && c.Health() == nil {
			return c, nil
		}
	}
	return nil, fmt.Errorf("daemon did not start; see %s", filepath.Join(home, "daemon.log"))
}

// openUI starts the daemon if needed and opens a UI on it: the Mac app on
// macOS, else (or when the app can't open) the web UI's link to open.
func openUI() error {
	c, err := ensureDaemon()
	if err != nil {
		return err
	}
	if runtime.GOOS == "darwin" && !macapp.Skipped() {
		err := macapp.Open()
		if err == nil {
			return nil
		}
		fmt.Fprintln(os.Stderr, "lasagna:", err)
	}
	st, err := c.WebStatus()
	if err != nil {
		return err
	}
	fmt.Println("Lasagna is running. Open the web UI:", st.URLLocal)
	fmt.Println("The link holds the daemon's token: keep it to your own devices.")
	return nil
}

// runDefault is a bare `lasagna`: setup on a machine without a config (in
// the current directory as the work dir), then a UI.
func runDefault() error {
	if _, err := setup.Load(config.Home()); errors.Is(err, os.ErrNotExist) {
		fmt.Println("No Lasagna config yet: setting up with this directory as the work dir.")
		if err := runSetup(nil); err != nil {
			return err
		}
		fmt.Println()
	}
	return openUI()
}

func runSetup(args []string) error {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	depth := fs.Int("depth", 2, "how many directory levels to look for repos")
	checksJSON := fs.Bool("checks-json", false, "only run the checks, for the config's work dir, and print them as JSON (nothing is written)")
	cloud := fs.Bool("cloud", false, "with --checks-json: this is a cloud Lasagna machine (Mutagen and Jira are optional)")
	_ = fs.Parse(args)
	dir := fs.Arg(0)
	if *checksJSON {
		return printChecks(dir, *depth, *cloud)
	}
	if dir == "" {
		dir, _ = os.Getwd()
	}
	tty := term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
	_, err := setup.Run(setup.Options{
		Workdir: dir, Depth: *depth, Home: config.Home(),
		In: os.Stdin, Out: os.Stdout, Interactive: tty,
	})
	return err
}

// printChecks runs setup's checks headless, as a Lasagna machine's Check
// stage does over ssh, and prints them as JSON.
func printChecks(dir string, depth int, cloud bool) error {
	if dir == "" {
		cfg, err := setup.Load(config.Home())
		if err != nil {
			return errors.New("no work dir: give one, or run `lasagna setup` first")
		}
		dir = cfg.Workdir
	}
	repos, err := setup.Discover(dir, depth)
	if err != nil {
		return err
	}
	checks := setup.ChecksWith(setup.Exec, repos, setup.CheckOptions{Cloud: cloud})
	out := make([]api.MachineCheck, 0, len(checks))
	for _, c := range checks {
		out = append(out, api.MachineCheck{Name: c.Name, OK: c.OK, Optional: c.Optional, Detail: c.Detail, Fix: c.Fix})
	}
	return json.NewEncoder(os.Stdout).Encode(out)
}

// startsThings is true for the commands a person runs to set up or start
// Lasagna, as opposed to those run inside a work's session.
func startsThings(cmd string) bool {
	switch cmd {
	case "setup", "daemon", "work", "uninstall":
		return true
	}
	return false
}

// migrateOnce moves ~/.lasagna-spike to ~/.lasagna, unless $LASAGNA_HOME
// chose another state directory.
func migrateOnce() error {
	if config.HomeFromEnv() {
		return nil
	}
	_, err := migrate.Run(migrate.Options{}, os.Stdout)
	return err
}

func runStop(args []string) error {
	fs := flag.NewFlagSet("stop", flag.ExitOnError)
	yes := fs.Bool("yes", false, "don't ask before stopping")
	_ = fs.Parse(args)
	plan := stop.Prepare(config.Home(), config.Socket(), func() ([]api.Work, error) {
		c, err := client.Local()
		if err != nil {
			return nil, err
		}
		return c.List()
	})
	plan.Describe(os.Stdout)
	if !plan.Running() {
		return nil
	}
	if !*yes {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("not at a terminal: run with --yes to confirm")
		}
		fmt.Print("Stop it all? [y/N] ")
		var answer string
		_, _ = fmt.Scanln(&answer)
		if !strings.HasPrefix(strings.ToLower(answer), "y") {
			fmt.Println("Nothing stopped.")
			return nil
		}
	}
	return stop.Run(plan, os.Stdout)
}

func runUninstall(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
	yes := fs.Bool("yes", false, "don't ask before removing")
	keep := fs.Bool("keep-works", false, "leave the work folders, their worktrees and branches")
	force := fs.Bool("force", false, "remove works even when they hold changes found nowhere else")
	_ = fs.Parse(args)
	plan, err := uninstall.Prepare(uninstall.Options{KeepWorks: *keep, Force: *force})
	if err != nil {
		return err
	}
	plan.Describe(os.Stdout)
	if len(plan.Unsafe) > 0 && !*force {
		return uninstall.Run(plan, os.Stdout) // refuses, naming them
	}
	if !*yes {
		if !term.IsTerminal(int(os.Stdin.Fd())) {
			return errors.New("not at a terminal: run with --yes to confirm")
		}
		fmt.Print("Remove all of this? [y/N] ")
		var answer string
		_, _ = fmt.Scanln(&answer)
		if !strings.HasPrefix(strings.ToLower(answer), "y") {
			fmt.Println("Nothing removed.")
			return nil
		}
	}
	return uninstall.Run(plan, os.Stdout)
}
