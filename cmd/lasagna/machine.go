package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"golang.org/x/term"
)

const machineUsage = `usage: lasagna machine <command>
Cloud Lasagna machines: boxes at a provider, or hosts from ~/.ssh/config, that agents run on.

  ls                                   the cloud Lasagna machines and how far each got
  adoptable                            boxes in your providers' accounts that can become machines
  ssh-hosts                            hosts in ~/.ssh/config
  make <provider> <id> [--sleep N]     make a build box (or adopt another box) a Lasagna machine
  new <provider> [--name N] [--vcpu 2] [--memory 4] [--sleep N]
                                       make a new box as a Lasagna machine
  add-ssh <alias> [--fingerprint F]    a host from ~/.ssh/config as a Lasagna machine, once
                                       you confirm its host key's fingerprint
  status <name> [--json] [--wait]      its stages, connection and sign-ins (--wait: until it
                                       needs you or fails)
  resume <name>                        run its stages again from the first that isn't done
  signin <name> github|claude [--token-file F] [--api-key]
                                       start a sign-in on it: prints GitHub's code or Claude's link
  claude-code <name> <code>            the code Claude's sign-in page showed
  repos <name> [--git-crypt R]... [--env R:.env]... [repo...]
                                       clone repos there (none: skip the stage)
  claude-setup <name> [--list | --defaults | item...]
                                       copy parts of ~/.claude there (none: skip the stage)
  check <name>                         run the setup checks there
  fix <name> <check>                   run a failing check's fix there
  wake <name>                          start it and reconnect
  sleep <name> [--force]               stop it now (--force: even with a work running there)
  sleep-after <name> <minutes>         how long after its works go idle it sleeps
  destroy <name>                       sign it out, then delete it (an SSH host is only forgotten)
`

func runMachine(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(machineUsage)
		return nil
	}
	c, err := ensureDaemon()
	if err != nil {
		return err
	}
	sub, rest := args[0], args[1:]
	switch sub {
	case "ls", "list":
		return machineList(c)
	case "adoptable":
		boxes, err := c.AdoptableBoxes()
		if err != nil {
			return err
		}
		for _, b := range boxes {
			kind := "not Lasagna's"
			if b.Lasagna {
				kind = b.Role + " box"
			}
			note := ""
			if b.Ephemeral {
				note = "  (ephemeral: can't be adopted)"
			}
			fmt.Printf("%-10s %-38s %-22s %-9s %d vCPU %d GiB  %s  $%.2f/h%s\n", b.Provider, b.ID, b.Name, b.State, b.VCPU, b.MemoryGiB, kind, b.PricePerHour, note)
		}
		return nil
	case "ssh-hosts":
		hosts, err := c.SSHHosts()
		if err != nil {
			return err
		}
		for _, h := range hosts {
			added := ""
			if h.Added {
				added = "  (a Lasagna machine)"
			}
			fmt.Printf("%-20s %s@%s:%d%s\n", h.Alias, h.User, h.Host, h.Port, added)
		}
		return nil
	case "make":
		fs := flag.NewFlagSet("make", flag.ContinueOnError)
		sleep := fs.Int("sleep", 0, "minutes after its works go idle before it sleeps")
		pos, err := parseMixed(fs, rest)
		if err != nil || len(pos) != 2 {
			return errors.New("usage: lasagna machine make <provider> <id> [--sleep N]")
		}
		ms, err := c.MakeMachine(api.MakeMachine{Provider: pos[0], ID: pos[1], SleepMinutes: *sleep})
		return printSetup(ms, err)
	case "new":
		fs := flag.NewFlagSet("new", flag.ContinueOnError)
		name := fs.String("name", "", "its name")
		vcpu := fs.Int("vcpu", 2, "vCPUs")
		mem := fs.Int("memory", 4, "memory in GiB")
		sleep := fs.Int("sleep", 0, "minutes after its works go idle before it sleeps")
		pos, err := parseMixed(fs, rest)
		if err != nil || len(pos) != 1 {
			return errors.New("usage: lasagna machine new <provider> [--name N] [--vcpu 2] [--memory 4]")
		}
		ms, err := c.MakeMachine(api.MakeMachine{Provider: pos[0], SleepMinutes: *sleep,
			New: &api.NewMachine{Name: *name, VCPU: *vcpu, MemoryGiB: *mem}})
		return printSetup(ms, err)
	case "add-ssh":
		fs := flag.NewFlagSet("add-ssh", flag.ContinueOnError)
		fp := fs.String("fingerprint", "", "the host key's SHA256 fingerprint, checked beforehand (instead of asking)")
		pos, err := parseMixed(fs, rest)
		if err != nil || len(pos) != 1 {
			return errors.New("usage: lasagna machine add-ssh <alias> [--fingerprint SHA256:...]")
		}
		key, err := confirmHostKey(c, pos[0], *fp)
		if err != nil {
			return err
		}
		ms, err := c.MakeMachine(api.MakeMachine{Provider: "ssh", Alias: pos[0], HostKey: key})
		return printSetup(ms, err)
	}
	if len(rest) == 0 {
		fmt.Print(machineUsage)
		return fmt.Errorf("which machine? lasagna machine %s <name>", sub)
	}
	who := rest[0]
	provider, id, err := findMachine(c, who)
	if err != nil {
		return err
	}
	rest = rest[1:]
	switch sub {
	case "status":
		fs := flag.NewFlagSet("status", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "as JSON")
		wait := fs.Bool("wait", false, "until it needs you, fails or is ready")
		if _, err := parseMixed(fs, rest); err != nil {
			return err
		}
		for {
			ms, err := c.MachineSetup(provider, id)
			if err != nil {
				return err
			}
			if !*wait || settled(ms) {
				if *asJSON {
					return json.NewEncoder(os.Stdout).Encode(ms)
				}
				return printSetup(ms, nil)
			}
			time.Sleep(3 * time.Second)
		}
	case "resume":
		return printSetup(c.ResumeMachine(provider, id))
	case "signin":
		fs := flag.NewFlagSet("signin", flag.ContinueOnError)
		tokenFile := fs.String("token-file", "", "sign in with the token in this file instead")
		apiKey := fs.Bool("api-key", false, "with --token-file for claude: it's an ANTHROPIC_API_KEY")
		pos, err := parseMixed(fs, rest)
		if err != nil || len(pos) != 1 {
			return errors.New("usage: lasagna machine signin <name> github|claude [--token-file F] [--api-key]")
		}
		req := api.StartSignIn{}
		if *tokenFile != "" {
			b, err := os.ReadFile(*tokenFile)
			if err != nil {
				return err
			}
			req.Token = strings.TrimSpace(string(b))
			if *apiKey {
				req.TokenKind = "api_key"
			}
		}
		si, err := c.StartSignIn(provider, id, pos[0], req)
		if err != nil {
			return err
		}
		switch {
		case si.Code != "":
			fmt.Printf("Enter %s at %s\n", si.Code, si.URL)
		case si.URL != "":
			fmt.Printf("Open %s, sign in, then run: lasagna machine claude-code %s <code>\n", si.URL, who)
		default:
			fmt.Printf("%s: %s %s\n", pos[0], si.State, si.Account)
		}
		return nil
	case "claude-code":
		if len(rest) != 1 {
			return errors.New("usage: lasagna machine claude-code <name> <code>")
		}
		si, err := c.SendClaudeCode(provider, id, rest[0])
		if err != nil {
			return err
		}
		fmt.Printf("claude: %s %s\n", si.State, si.Account)
		return nil
	case "repos":
		fs := flag.NewFlagSet("repos", flag.ContinueOnError)
		var crypt, envs multi
		fs.Var(&crypt, "git-crypt", "copy this repo's git-crypt key and unlock it there (repeat)")
		fs.Var(&envs, "env", "copy repo:.env-file there (repeat)")
		names, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		req := api.MachineRepos{Repos: []api.MachineRepo{}}
		for _, n := range names {
			r := api.MachineRepo{Name: n}
			for _, x := range crypt {
				r.GitCryptKey = r.GitCryptKey || x == n
			}
			for _, e := range envs {
				if repo, file, ok := strings.Cut(e, ":"); ok && repo == n {
					r.EnvFiles = append(r.EnvFiles, file)
				}
			}
			req.Repos = append(req.Repos, r)
		}
		return printSetup(c.CloneRepos(provider, id, req))
	case "claude-setup":
		fs := flag.NewFlagSet("claude-setup", flag.ContinueOnError)
		list := fs.Bool("list", false, "only list what could be copied")
		defaults := fs.Bool("defaults", false, "copy the items ticked by default")
		items, err := parseMixed(fs, rest)
		if err != nil {
			return err
		}
		if *list || *defaults {
			inv, err := c.ClaudeInventory()
			if err != nil {
				return err
			}
			if *list {
				for _, it := range inv.Items {
					tick := " "
					if it.Default {
						tick = "x"
					}
					fmt.Printf("[%s] %-40s %s\n", tick, it.ID, it.Detail)
				}
				return nil
			}
			for _, it := range inv.Items {
				if it.Default {
					items = append(items, it.ID)
				}
			}
		}
		return printSetup(c.CopyClaude(provider, id, items))
	case "check":
		return printSetup(c.CheckMachine(provider, id))
	case "fix":
		if len(rest) != 1 {
			return errors.New("usage: lasagna machine fix <name> <check>")
		}
		return printSetup(c.FixMachineCheck(provider, id, rest[0]))
	case "wake":
		return printSetup(c.WakeMachine(provider, id))
	case "sleep":
		force := len(rest) == 1 && rest[0] == "--force"
		return printSetup(c.SleepMachineNow(provider, id, force))
	case "sleep-after":
		var n int
		if len(rest) != 1 {
			return errors.New("usage: lasagna machine sleep-after <name> <minutes>")
		}
		if _, err := fmt.Sscan(rest[0], &n); err != nil {
			return err
		}
		return printSetup(c.SetMachineSleep(provider, id, n))
	case "destroy":
		if err := c.CloudMachine(provider, id, "delete"); err != nil {
			return err
		}
		fmt.Println("Signed out and deleting.")
		return nil
	}
	fmt.Print(machineUsage)
	return fmt.Errorf("unknown machine command %q", sub)
}

type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// parseMixed parses flags that may come before or after the positional
// arguments.
func parseMixed(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

// findMachine resolves a Lasagna machine by name or id.
// findMachine finds a machine by name or id. A box made moments ago may
// not be in the provider's listing yet (Daytona's lags a few seconds), so
// a miss is retried for a short while.
func findMachine(c *client.Client, name string) (provider, id string, err error) {
	for try := 0; ; try++ {
		list, err := c.Machines()
		if err != nil {
			return "", "", err
		}
		for _, m := range list {
			if m.Cloud != nil && m.Cloud.Role == api.RoleMachine && (m.Name == name || m.Cloud.ID == name) {
				return m.Cloud.Provider, m.Cloud.ID, nil
			}
		}
		if try >= findRetries {
			return "", "", fmt.Errorf("no cloud Lasagna machine called %s (lasagna machine ls)", name)
		}
		time.Sleep(2 * time.Second)
	}
}

// findRetries is how many more times findMachine looks, 2s apart.
const findRetries = 10

func settled(ms api.MachineSetup) bool {
	for _, st := range ms.Stages {
		switch st.State {
		case api.StageFailed, api.StageWaiting:
			return true
		case api.StageRunning, api.StagePending:
			return false
		}
	}
	return true
}

func machineList(c *client.Client) error {
	list, err := c.Machines()
	if err != nil {
		return err
	}
	n := 0
	for _, m := range list {
		if m.Cloud == nil || m.Cloud.Role != api.RoleMachine {
			continue
		}
		n++
		state := m.Cloud.State
		if m.Cloud.Asleep {
			state = "asleep"
		}
		next := "ready"
		if ms := m.Cloud.Machine; ms != nil {
			for _, st := range ms.Stages {
				if st.State != api.StageDone {
					next = st.Name + " " + st.State
					break
				}
			}
		}
		price := ""
		if m.Cloud.PricePerHour > 0 {
			price = fmt.Sprintf("$%.2f/h", m.Cloud.PricePerHour)
		}
		fmt.Printf("%-22s %-8s %-9s online=%-5v %-24s %s\n", m.Name, m.Cloud.Provider, state, m.Online, next, price)
	}
	if n == 0 {
		fmt.Println("No cloud Lasagna machines. `lasagna machine make`, `new` or `add-ssh` makes one.")
	}
	return nil
}

func printSetup(ms api.MachineSetup, err error) error {
	if err != nil {
		return err
	}
	fmt.Printf("%s (%s %s)", ms.Name, ms.Provider, ms.ID)
	switch {
	case ms.Asleep:
		fmt.Print("  asleep")
	case ms.Connected:
		fmt.Print("  connected")
	}
	if ms.Transport != "" {
		up := "down"
		if ms.TransportUp {
			up = "up"
		}
		fmt.Printf("  via %s (%s)", ms.Transport, up)
	}
	fmt.Println()
	for _, st := range ms.Stages {
		line := fmt.Sprintf("  %-8s %-8s", st.Name, st.State)
		if st.Step != "" {
			line += "  " + st.Step
		} else if st.Detail != "" {
			line += "  " + st.Detail
		}
		if st.Error != "" {
			line += "  error: " + st.Error
		}
		fmt.Println(line)
		if st.LogTail != "" && st.State == api.StageFailed {
			for _, l := range strings.Split(st.LogTail, "\n") {
				fmt.Println("      " + l)
			}
		}
	}
	fmt.Printf("  github: %s %s   claude: %s %s\n", ms.SignIn.GitHub.State, ms.SignIn.GitHub.Account, ms.SignIn.Claude.State, ms.SignIn.Claude.Account)
	if ms.SignIn.GitHub.Code != "" {
		fmt.Printf("  GitHub: enter %s at %s\n", ms.SignIn.GitHub.Code, ms.SignIn.GitHub.URL)
	}
	if ms.TransportError != "" && !ms.TransportUp {
		fmt.Println("  transport: " + ms.TransportError)
	}
	for _, c := range ms.Checks {
		if !c.OK {
			opt := ""
			if c.Optional {
				opt = " (optional)"
			}
			fmt.Printf("  check %s%s: %s\n      fix: %s\n", c.Name, opt, c.Detail, c.Fix)
		}
	}
	return nil
}

// confirmHostKey shows the key an SSH host presents and returns it once
// the person says it's the host's (or it matches --fingerprint).
func confirmHostKey(c *client.Client, alias, want string) (string, error) {
	k, err := c.SSHHostKey(alias)
	if err != nil {
		return "", err
	}
	fmt.Printf("%s shows a %s host key:\n  %s\n", alias, k.Type, k.Fingerprint)
	switch {
	case k.Changed:
		fmt.Println("This isn't the key Lasagna pinned for it before: the host's identity changed.")
	case k.Pinned:
		fmt.Println("Lasagna already pins this key for it.")
	}
	if want != "" {
		if want != k.Fingerprint {
			return "", fmt.Errorf("the host's key is %s, not %s: not added", k.Fingerprint, want)
		}
		return k.Key, nil
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New("not at a terminal: check the fingerprint on the host (ssh-keygen -lf /etc/ssh/ssh_host_*_key.pub) and pass it with --fingerprint")
	}
	fmt.Print("Is this the host's key? Check it on the host with ssh-keygen -lf /etc/ssh/ssh_host_*_key.pub. [y/N] ")
	var answer string
	_, _ = fmt.Scanln(&answer)
	if !strings.HasPrefix(strings.ToLower(answer), "y") {
		return "", errors.New("not added")
	}
	return k.Key, nil
}
