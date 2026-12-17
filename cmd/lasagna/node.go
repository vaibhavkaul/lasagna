package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

const nodeUsage = `usage: lasagna node [ls | invite [--name <name>] | remove <name>]
  lasagna node ls             the machines joined to this one
  lasagna node invite         a one-time command (10 minutes) to run on another machine to join it
                              under a new name
  lasagna node invite --name <name>
                              the same, for that machine only: it may take the place of a machine
                              of that name that has already joined (the same machine joining again)
  lasagna node remove <name>  forget a machine: its token stops working and it disconnects
`

// runNode manages the machines joined to this one, the main.
func runNode(args []string) error {
	sub := "ls"
	if len(args) > 0 {
		sub = args[0]
	}
	if sub == "-h" || sub == "--help" || sub == "help" {
		fmt.Print(nodeUsage)
		return nil
	}
	c, err := ensureDaemon()
	if err != nil {
		return err
	}
	switch sub {
	case "ls", "list":
		nodes, err := c.Nodes()
		if err != nil {
			return err
		}
		printNodes(nodes)
		return nil
	case "invite":
		fs := flag.NewFlagSet("node invite", flag.ContinueOnError)
		name := fs.String("name", "", "the machine the invite is for")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		inv, err := c.Invite(*name)
		if err != nil {
			return err
		}
		fmt.Println("On the other machine, once `lasagna setup` has run there, run:")
		fmt.Println()
		fmt.Println("  " + inv.Command)
		fmt.Println()
		fmt.Printf("The code works once, until %s.\n", time.Unix(inv.Expires, 0).Format("15:04"))
		if inv.Warning != "" {
			fmt.Println("Note:", inv.Warning)
		}
		return nil
	case "remove", "rm":
		if len(args) < 2 {
			return errors.New("usage: lasagna node remove <name>")
		}
		if err := c.RemoveNode(args[1]); err != nil {
			return err
		}
		fmt.Printf("Removed %s: it is disconnected and its token no longer works.\n", args[1])
		return nil
	}
	fmt.Print(nodeUsage)
	return fmt.Errorf("unknown node command %q", sub)
}

func printNodes(nodes []api.Node) {
	if len(nodes) == 0 {
		fmt.Println("No machines have joined this one. `lasagna node invite` starts one.")
		return
	}
	for _, n := range nodes {
		state := "offline"
		if n.Connected {
			state = "connected"
		}
		seen := ""
		if !n.Connected && n.LastSeen > 0 {
			seen = "  last seen " + time.Unix(n.LastSeen, 0).Format("Jan 2 15:04")
		}
		v := n.Version
		if v == "" {
			v = "-"
		}
		fmt.Printf("%-20s %-10s %-14s%s\n", n.Name, state, v, seen)
		if n.Warning != "" {
			fmt.Printf("%-20s warning: %s\n", "", n.Warning)
		}
		if len(n.Logins) > 0 {
			fmt.Printf("%-20s warning: %s (type /login in one of its agent panes, or log in on it)\n", "", strings.Join(n.Logins, ", "))
		}
	}
}

const joinUsage = `usage: lasagna join <main host[:port]> <code> [--name NAME]
       lasagna join             which machine this one joined, and whether it is connected
       lasagna join --leave     disconnect from it and forget it
Run ` + "`lasagna node invite`" + ` on the main machine for the code. A code of - is read from
stdin, so it doesn't show in the process list.
`

// runJoin joins this machine to a main: its daemon then keeps a connection
// open to the main's.
func runJoin(args []string) error {
	fs := flag.NewFlagSet("join", flag.ContinueOnError)
	name := fs.String("name", "", "what the main calls this machine (its host name otherwise)")
	leave := fs.Bool("leave", false, "disconnect from the main and forget it")
	socket := fs.String("socket", "", "a unix socket that reaches the main, tried before its address")
	fs.Usage = func() { fmt.Print(joinUsage) }
	// Flags may come after the address and code.
	var pos []string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return err
		}
		args = fs.Args()
		if len(args) > 0 {
			pos = append(pos, args[0])
			args = args[1:]
		}
	}
	c, err := ensureDaemon()
	if err != nil {
		return err
	}
	switch {
	case *leave:
		if err := c.LeaveMain(); err != nil {
			return err
		}
		fmt.Println("Left: this machine no longer connects to a main.")
		return nil
	case len(pos) == 0:
		st, err := c.Remote()
		if err != nil {
			return err
		}
		printRemote(st)
		return nil
	case len(pos) != 2:
		fmt.Print(joinUsage)
		return errors.New("give the main's address and the invite code")
	}
	code := pos[1]
	if code == "-" {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return fmt.Errorf("reading the invite from stdin: %w", err)
		}
		code = strings.TrimSpace(line)
	}
	st, err := c.JoinMain(api.JoinMain{Main: pos[0], Code: code, Name: *name, Socket: *socket})
	if err != nil {
		return err
	}
	// The connection comes up in the background; give it a moment.
	for i := 0; i < 20 && !st.Connected && st.Error == ""; i++ {
		time.Sleep(250 * time.Millisecond)
		if st, err = c.Remote(); err != nil {
			return err
		}
	}
	fmt.Printf("Joined %s as %s.\n", st.Main, st.Name)
	printRemote(st)
	return nil
}

func printRemote(st api.RemoteStatus) {
	switch {
	case st.Main == "":
		fmt.Println("This machine hasn't joined a main (`lasagna join <host> <code>`).")
	case st.Connected:
		fmt.Printf("main: %s, connected (as %s)\n", st.Main, st.Name)
	case st.Error != "":
		fmt.Printf("main: %s, not connected: %s\n", st.Main, st.Error)
	default:
		fmt.Printf("main: %s, connecting (as %s)\n", st.Main, st.Name)
	}
}
