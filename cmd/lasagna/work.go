package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/attach"
	"github.com/vaibhavkaul/lasagna/internal/client"
)

// workArgs splits a work subcommand's arguments into positional words and
// --flags, in any order. Flags in valued take the next word as their value.
func workArgs(args []string, valued ...string) (pos []string, flags map[string]string, err error) {
	flags = map[string]string{}
	takes := map[string]bool{}
	for _, v := range valued {
		takes[v] = true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "--") {
			pos = append(pos, a)
			continue
		}
		name, value, hasValue := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if takes[name] && !hasValue {
			if i+1 >= len(args) {
				return nil, nil, fmt.Errorf("--%s needs a value", name)
			}
			i++
			value = args[i]
		}
		if name == "attach" && flags[name] != "" {
			// --attach can be given more than once.
			value = flags[name] + "\x00" + value
		}
		flags[name] = value
	}
	return pos, flags, nil
}

// readImages reads image files for upload, checking each one first.
func readImages(paths []string) ([]client.Image, error) {
	var images []client.Image
	for _, p := range paths {
		if p == "" {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		if err := attach.Check(data); err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}
		images = append(images, client.Image{Name: filepath.Base(p), Data: data})
	}
	return images, nil
}

// workID is the work a command is about: --work, else $LASAGNA_WORK (set in
// every pane of a work's session).
func workID(flag string) (string, error) {
	if flag != "" {
		return flag, nil
	}
	if id := os.Getenv("LASAGNA_WORK"); id != "" {
		return id, nil
	}
	return "", errors.New("which work? pass --work ID (or run this inside a work)")
}

func runWork(args []string) error {
	if len(args) == 0 {
		fmt.Print(usage)
		return nil
	}
	c, err := client.Local()
	if err != nil {
		return err
	}
	sub, rest := args[0], args[1:]
	pos, flags, err := workArgs(rest, "jira", "agent", "command", "work", "attach", "handoff-file", "parent", "node", "pair", "by", "why")
	if err != nil {
		return err
	}
	switch sub {
	case "new":
		if len(pos) == 0 {
			return errors.New(`usage: lasagna work new "<summary>" [--agent ID] [--jira SPACE] [--node NAME] [--plan] [--pair LOGIN]`)
		}
		images, err := readImages(strings.Split(flags["attach"], "\x00"))
		if err != nil {
			return err
		}
		req := api.CreateWork{Summary: strings.Join(pos, " "), Agent: flags["agent"], JiraSpace: flags["jira"], Command: flags["command"], Node: flags["node"],
			Pair: flags["pair"]}
		// Queued, or spun off from another work (the one this runs in, by
		// default, when there's a handoff or --queue).
		_, req.Queue = flags["queue"]
		// --plan starts the agent in plan mode: a plan before any code.
		_, req.PlanMode = flags["plan"]
		if p := flags["handoff-file"]; p != "" {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			req.Handoff = string(b)
		}
		req.ParentID = flags["parent"]
		if req.ParentID == "" && (req.Queue || req.Handoff != "") {
			req.ParentID = os.Getenv("LASAGNA_WORK")
		}
		var w api.Work
		if req.Queue {
			w, err = c.Create(req)
		} else {
			w, err = client.CreateWithImages(c, req, images)
		}
		if err != nil {
			return err
		}
		if w, err = c.Get(w.ID); err != nil {
			return err
		}
		printWork(w)
	case "try":
		// For a project's agent whose session is older than project_try.
		if len(pos) != 1 {
			return errors.New(`usage: lasagna work try <file.json> [--work ID]
the file: {"apps": [{"name", "url", "sign_in"}], "includes": ["PR key"], "left_out": "what isn't in it and why",
  "checks": [{"key", "title", "how", "expect"}]}`)
		}
		id, err := workID(flags["work"])
		if err != nil {
			return err
		}
		b, err := os.ReadFile(pos[0])
		if err != nil {
			return err
		}
		var req api.SetTrial
		if err := json.Unmarshal(b, &req); err != nil {
			return fmt.Errorf("%s: %w", pos[0], err)
		}
		p, err := c.SetTrial(id, req)
		if err != nil {
			return err
		}
		fmt.Printf("The Verify tab shows %d apps and %d checks\n", len(p.Trial.Apps), len(p.Trial.Checks))
	case "retire", "unretire":
		// For a project's agent whose session is older than subtasks_retire.
		if len(pos) == 0 {
			return errors.New("usage: lasagna work " + sub + " <subtask key>... [--by KEY] [--why TEXT] [--work ID]")
		}
		id, err := workID(flags["work"])
		if err != nil {
			return err
		}
		p, err := c.RetireSubtasks(id, api.RetireSubtasks{Keys: pos, By: flags["by"], Why: flags["why"], Undo: sub == "unretire"})
		if err != nil {
			return err
		}
		fmt.Printf("%d subtasks on the plan, %d retired\n", len(p.Subtasks), len(p.Retired))
	case "attach":
		id, err := workID(flags["work"])
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return errors.New("usage: lasagna work attach <image>... [--work ID]")
		}
		images, err := readImages(pos)
		if err != nil {
			return err
		}
		for _, im := range images {
			a, err := c.AttachImage(id, im.Name, im.Data)
			if err != nil {
				return err
			}
			fmt.Printf("attached %s as %s\n", im.Name, a.Path)
		}
	case "list":
		works, err := c.List()
		if err != nil {
			return err
		}
		for _, w := range works {
			keys := make([]string, 0, len(w.Tickets))
			for _, t := range w.Tickets {
				keys = append(keys, t.Key)
			}
			fmt.Printf("%-8s %-11s %-40s %s\n", w.ID, w.Status, w.Summary, strings.Join(keys, ","))
		}
	case "show":
		id := flags["work"]
		if len(pos) > 0 {
			id = pos[0]
		}
		if id, err = workID(id); err != nil {
			return err
		}
		w, err := c.Get(id)
		if err != nil {
			return err
		}
		if _, ok := flags["json"]; ok {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			return enc.Encode(w)
		}
		printWork(w)
	case "summary":
		id, err := workID(flags["work"])
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return errors.New(`usage: lasagna work summary "<text>" [--work ID]`)
		}
		w, err := c.SetSummary(id, strings.Join(pos, " "))
		if err != nil {
			return err
		}
		printWork(w)
	case "add-repo":
		id, err := workID(flags["work"])
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return errors.New("usage: lasagna work add-repo <repo> [--work ID]")
		}
		w, err := c.AddRepo(id, pos[0])
		if err != nil {
			return err
		}
		for _, r := range w.Repos {
			if r.Name == pos[0] {
				fmt.Printf("%s is in this work at %s, on branch %s\n", r.Name, r.Worktree, r.Branch)
			}
		}
	case "link-ticket":
		id, err := workID(flags["work"])
		if err != nil {
			return err
		}
		if len(pos) != 1 {
			return errors.New("usage: lasagna work link-ticket <KEY> [--work ID]")
		}
		w, err := c.LinkTicket(id, api.LinkTicket{Key: pos[0]})
		if err != nil {
			return err
		}
		printWork(w)
	case "complete", "end":
		id := flags["work"]
		if len(pos) > 0 {
			id = pos[0]
		}
		if id, err = workID(id); err != nil {
			return err
		}
		_, remove := flags["remove"]
		_, discard := flags["discard"]
		if sub == "end" && !remove {
			return c.Delete(id, false)
		}
		w, err := c.Complete(id, discard)
		if err != nil {
			return err
		}
		fmt.Println("completed " + w.ID + ": " + w.Summary)
	default:
		return fmt.Errorf("unknown work command %q; see lasagna help", sub)
	}
	return nil
}

func printWork(w api.Work) {
	fmt.Printf("%s  %s\n  status: %s\n  folder: %s\n", w.ID, w.Summary, w.Status, w.Folder)
	for _, t := range w.Tickets {
		line := "  ticket: " + t.Key
		if t.Status != "" {
			line += " [" + t.Status + "]"
		}
		if t.Title != "" {
			line += " " + t.Title
		}
		fmt.Println(line)
	}
	for _, a := range w.Attachments {
		fmt.Printf("  image:  %s\n", a.Path)
	}
	for _, r := range w.Repos {
		fmt.Printf("  repo:   %s  branch %s\n", r.Name, r.Branch)
		for _, p := range r.PRs {
			fmt.Printf("          PR #%d %s %s %s\n", p.Number, p.State, p.CI, p.URL)
		}
	}
	if w.Error != "" {
		fmt.Printf("  note:   %s\n", w.Error)
	}
}

// runHistory lists completed works, most recent first.
func runHistory(args []string) error {
	c, err := client.Local()
	if err != nil {
		return err
	}
	works, err := c.History()
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "--json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(works)
	}
	if len(works) == 0 {
		fmt.Println("No completed works yet.")
	}
	for _, w := range works {
		fmt.Println(historyLine(w))
	}
	return nil
}

// historyLine is one completed work: when, the summary, its tickets and PRs.
func historyLine(w api.Work) string {
	line := time.Unix(w.Completed, 0).Format("2006-01-02") + "  " + w.Summary
	var refs []string
	for _, t := range w.Tickets {
		refs = append(refs, t.Key)
	}
	for _, r := range w.Repos {
		for _, p := range r.PRs {
			refs = append(refs, fmt.Sprintf("%s#%d %s", r.Name, p.Number, strings.ToLower(p.State)))
		}
	}
	for _, p := range w.LinkedPRs {
		name := p.Repo[strings.LastIndex(p.Repo, "/")+1:]
		refs = append(refs, fmt.Sprintf("%s#%d %s", name, p.Number, strings.ToLower(p.State)))
	}
	if len(refs) > 0 {
		line += "  (" + strings.Join(refs, ", ") + ")"
	}
	return line
}
