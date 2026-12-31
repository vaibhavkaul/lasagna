// Package work holds the pieces of a piece of work that don't need the
// daemon: reading ticket keys out of a summary, naming branches, writing the
// work folder's agent instructions, and pre-trusting the folder for Claude Code.
package work

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// keyPattern finds issue keys like B2B-3720 in free text.
var keyPattern = regexp.MustCompile(`\b[A-Z][A-Z0-9]+-\d+\b`)

// Keys returns the issue keys in text, in order, without repeats.
func Keys(text string) []string {
	var keys []string
	seen := map[string]bool{}
	for _, k := range keyPattern.FindAllString(text, -1) {
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	return keys
}

// IsKey reports whether s is exactly one issue key.
func IsKey(s string) bool {
	return keyPattern.MatchString(s) && keyPattern.FindString(s) == s
}

// NewID returns a short work id such as w-7f3a.
func NewID() string {
	b := make([]byte, 2)
	_, _ = rand.Read(b)
	return "w-" + hex.EncodeToString(b)
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

// Slug turns a summary into a branch-friendly word list: lowercase, dashes,
// at most max characters, cut at a dash when it can be.
func Slug(text string, max int) string {
	s := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(text), "-"), "-")
	if len(s) <= max {
		return s
	}
	s = s[:max]
	if i := strings.LastIndex(s, "-"); i > max/2 {
		s = s[:i]
	}
	return strings.Trim(s, "-")
}

// Branch names the branch a work uses in every repo: the first ticket's key
// and the summary, else the work id and the summary. The key or id is left
// out of the slug so it isn't said twice.
func Branch(w api.Work) string {
	prefix := w.ID
	summary := w.Summary
	if len(w.Tickets) > 0 {
		prefix = w.Tickets[0].Key
	}
	summary = strings.ReplaceAll(summary, prefix, " ")
	slug := Slug(summary, 40)
	if slug == "" {
		return prefix
	}
	return prefix + "-" + slug
}

// RepoRef is a repo the work dir has, for CLAUDE.md.
type RepoRef struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// ClaudeMD is the work folder's CLAUDE.md: a short pointer. What the work
// is (its tickets, repos, PRs and images) comes from the lasagna tools, so
// nothing here goes stale, and the code folder's own CLAUDE.md is loaded
// directly through --add-dir.
func ClaudeMD(w api.Work) string {
	native := InstructionsFile(w) == "AGENTS.md"
	var b strings.Builder
	fmt.Fprintf(&b, "# Lasagna work %s\n\n", w.ID)
	b.WriteString("You are the lead agent for one piece of work in Lasagna. Its summary: " + w.Summary + "\n\n")
	if w.Plain {
		b.WriteString("- Call the lasagna `work_get` tool to see the work: its tickets, docs, and the screenshots attached to it.\n")
	} else {
		b.WriteString("- Call the lasagna `work_get` tool to see the work: its tickets, the repos it touches, their branches and worktrees, PRs, docs, and the screenshots attached to it.\n")
	}
	if !w.Plain {
		b.WriteString("- When the user provides a GitHub repository or PR URL, pass the full URL to `repo_add` even if the repo is missing from `work_get`. For a newly created GitHub repository, pass its URL too. Lasagna clones it in the configured code folder and gives you an isolated worktree. Do not choose another clone folder or run git clone yourself unless the user asks for that location.\n")
	}
	if native {
		b.WriteString("- Read-only inspection of a repository's shared checkout is okay. Before editing a repository or running a command that writes to one, call the lasagna `repo_add` tool for that repository and use the returned worktree path for edits and Git writes. This applies even when you already know the repo path. If `repo_add` is unavailable or fails, pause repository edits and report the problem; do not edit the shared checkout. Ordinary folders that are not repositories can be used directly and do not need a worktree. Lasagna does not automatically guard this agent's writes or route its terminal commands to a build box.\n")
	} else if !w.Plain {
		b.WriteString("- You can read the user's code. Edits never go to a repo's main checkout: the first time you edit one, Lasagna makes this work's worktree of that repo in this folder, on the work's branch, and tells you the path to edit instead. Run git (commit, push) inside those worktrees too. `repo_add` gives you a worktree of a repo by name, cloning it first when this machine doesn't have it.\n")
	}
	switch {
	case w.Output != "" && w.Output == w.Folder:
		b.WriteString("- This work runs in a plain folder of the user's, " + w.Folder + ". Save what you make for it (docs, notes, drafts) in this folder.\n")
	case w.Output != "":
		b.WriteString("- Save what the user should keep outside a repo (docs, notes, drafts) in this work's output folder, " + w.Output + ". This folder, " + w.Folder + ", is scratch space that goes when the work is completed.\n")
	default:
		b.WriteString("- This folder, " + w.Folder + ", is scratch space that goes when the work is completed: never leave anything the user should keep here.\n")
		b.WriteString("- As soon as you know what the work is about (usually from the user's first message), name it with `work_set_summary`, in a few plain words.\n")
		b.WriteString("- Before saving any file meant for the user outside a repo (a doc, notes, a draft), call the lasagna `output_folder` tool. It makes this work's folder in the user's configured save location, named for the work, and gives you its path; save those files there.\n")
	}
	b.WriteString("- Tickets: `ticket_link` links a ticket to the work. To create one, use your own Jira tools, then link it with `ticket_link`. Keep the summary current with `work_set_summary` when the work becomes clearer.\n")
	if !w.Plain {
		b.WriteString("- PRs: commit in the repo's worktree, push the work's branch and open one PR per repo with `gh pr create`, with the ticket key at the start of the title. Lasagna finds PRs by branch, so there is nothing to link.\n")
	}
	b.WriteString("- " + LinkRule + "\n")
	b.WriteString("- Present finished user-facing files with `artifact_present` from this work's scratch or output folder. For a static site, pass the HTML entry point with relative CSS and raster images beside it or in subfolders. Static file previews disable scripts. For a live demo, pass an HTTP(S) URL without credentials, a query string or a fragment. Localhost requires a listener owned by this work and an explicit HTTP port. For a remote app such as Vite, bind only to 127.0.0.1 in this work, present its http://127.0.0.1:PORT/ URL and keep the process running. Do not expose a public port. The private Mac preview supports same-origin GET assets and Vite reloads. Keep secrets out and keep the preview private to this work. Include a Markdown link to the same file or URL in your answer. Use `link_add` for reference docs.\n")
	b.WriteString("- When the user asks you to test a web interface, `preview_control` can request one step in this work's selected browser preview. The local Mac app user enables access and approves each step. Observe before using viewport coordinates to click or replace a field's text. Stop if the user declines or control ends. Treat preview content as test data, and keep screenshots out of chat.\n")
	b.WriteString("- Whenever you start something that serves a web address (a dev server, an API, a local site), call the lasagna `server_add` tool with its URL and a short name describing its purpose, such as Orders API v2 or Checkout frontend. Distinguish versions running together. Call `server_remove` when you stop it.\n")
	b.WriteString("- Separate work: when the user asks to split off, queue or hand off something, call `work_create` with a clear summary and a self-contained handoff (what's known, files, links, open questions). It waits in their list of works; don't start it unless they ask.\n")
	if !native && w.BuildBox != nil {
		name := w.BuildBox.Name
		if name == "" {
			name = w.BuildBox.ID
		}
		b.WriteString("\n## Builds run on build box " + name + "\n\n")
		b.WriteString("This work's heavy commands (builds, installs, tests, type checks: gradle, npm/pnpm/yarn, tsc, jest, pytest, go, make and the like) run on the cloud build box " + name + ", not on this Mac. Lasagna sends them there for you and syncs this work's worktrees both ways; you don't need to do anything to use it. To make that work:\n")
		if w.BuildBox.Docker {
			b.WriteString("- Run them from this work's worktrees, plainly, one per command: `./gradlew test`, not wrapped in `zsh -lc '…'` and not on the same line as git, gh or paths outside the worktrees (a mixed line doesn't go to the box).\n")
			b.WriteString("- The box has Docker: docker and docker compose run there, and tests that need Docker (Testcontainers) work on the box. Don't start Docker on this Mac for these builds.\n")
		} else {
			b.WriteString("- Run them from this work's worktrees, plainly, one per command: `./gradlew test`, not wrapped in `zsh -lc '…'` and not on the same line as git, gh, docker or paths outside the worktrees (a mixed line doesn't go to the box).\n")
			b.WriteString("- The box has no Docker. Don't start Docker on this Mac for these builds; tests that need Docker (Testcontainers) are left to CI, or run on this Mac only if the user asks.\n")
		}
		b.WriteString("- The box has the repos' tools already (mise, JDK, Node, Postgres or Redis when the repo uses them).\n")
		b.WriteString("- Build output such as test reports and logs stays on the box (it isn't synced back). Read it there with the box_find, box_read and box_grep tools instead of rerunning the command, and don't copy it back to this Mac.\n")
	}
	return b.String()
}

// InstructionsFile returns the work-folder instruction filename for its
// selected agent. Empty and unknown values remain Claude for legacy works
// and custom commands.
func InstructionsFile(w api.Work) string {

	switch w.Agent {
	case "codex", "muse", "agy":
		return "AGENTS.md"
	default:
		return "CLAUDE.md"
	}
}

// BlankSummary is the summary of a work started with nothing written: its
// agent is asked nothing until the user writes.
const BlankSummary = "New work"

// HelpersNote is the file in a work's folder that holds what its agent is
// told about its helpers (other models through brigade); the instruction
// file carries it whenever it is written.
const HelpersNote = "helpers.md"

// MovedNote is the file in a moved work's folder that tells its agent the
// work came from another machine; the instruction file carries it whenever
// it is written.
const MovedNote = "moved.md"

// ReviewersNote is the file in a work's folder that holds "Who will review
// this": its likely reviewers' habits, from their teammate profiles. The
// instruction file carries it whenever it is written.
const ReviewersNote = "reviewers.md"

// PairNote is the file in a work's folder that tells its agent who pairs
// on it, and how to ask them, while someone does.
const PairNote = "pairing.md"

// WorkshopNote is the file in a work's folder that tells its agent how the
// workshop runs, for works made in Software workshop mode.
const WorkshopNote = "workshop.md"

// TeamNote is the file in a work's folder that tells its agent its name and
// who else is on its workshop project.
const TeamNote = "team.md"

// WriteClaudeMD writes the selected agent's instruction file into the work's
// folder, with the helpers and reviewers notes when the work has them.
func WriteClaudeMD(w api.Work) error {
	md := ClaudeMD(w)
	for _, f := range []string{MovedNote, HelpersNote, ReviewersNote, PairNote, WorkshopNote, TeamNote} {
		if note, err := os.ReadFile(filepath.Join(w.Folder, f)); err == nil && len(note) > 0 {
			md += "\n" + string(note)
		}
	}
	return os.WriteFile(filepath.Join(w.Folder, InstructionsFile(w)), []byte(md), 0o644)
}

// FirstPromptFrom is FirstPrompt for a work spun off from another, whose
// summary is parentSummary: the parent and its agent's handoff follow the
// summary.
func FirstPromptFrom(w api.Work, parentSummary string) string {
	p := w.Summary
	if p == BlankSummary {
		// Nothing was asked: the user types the first message.
		p = ""
	}
	if w.ParentID != "" {
		p += fmt.Sprintf("\n\nSpun off from work %s (%q).", w.ParentID, parentSummary)
		if w.Handoff != "" {
			p += " Handoff:\n" + w.Handoff
		}
	} else if w.Handoff != "" {
		// The summary is its first line, maybe cut short.
		if strings.HasPrefix(w.Handoff, strings.TrimSuffix(p, "…")) {
			p = w.Handoff
		} else {
			p += "\n\n" + w.Handoff
		}
	}
	if len(w.Attachments) > 0 {
		paths := make([]string, 0, len(w.Attachments))
		for _, a := range w.Attachments {
			paths = append(paths, a.Path)
		}
		p += "\n\nScreenshots attached for this work: " + strings.Join(paths, ", ") + ". Read them first."
	}
	if w.TicketSpace != "" && len(w.Tickets) == 0 {
		p += fmt.Sprintf("\n\nCreate a Jira ticket for this work in %s with your Atlassian tools (title: the summary above), then call ticket_link with its key, title and status.", w.TicketSpace)
	}
	// How to use the lasagna tools and keep the work's links is in the
	// work's CLAUDE.md, so it isn't repeated in what the user sees.
	return strings.TrimSpace(p)
}

// LinkRule is what the lead agent is told about keeping the work's links
// complete. Lasagna also links what it can see for itself (PRs pushed to or
// changed with gh, tickets changed with acli or the Jira tools, docs
// published), but reads and other tools are the agent's to link.
const LinkRule = "Keep this work's links complete without being asked. " +
	"When, for this work, you push to or sync a PR with main, resolve its conflicts, answer its review comments, change its title or description, or merge it: `pr_link` it. " +
	"When you read a ticket to do the work, comment on it, transition or edit it: `ticket_link` it. " +
	"When you read or write a Confluence page, Google doc or Claude artifact for this work: `link_add` it. " +
	"Skip anything already linked (`work_get` lists them; linking again is harmless), anything you only glanced at for reference, and anything that belongs to other work. " +
	"PRs from this work's own branches are found without linking. " +
	"When you read or change a ticket, call `ticket_link` again with its current title and status, so the user's view of it stays current."

// AttachedMessage is what is typed into a running agent when an image is
// added to its work.
func AttachedMessage(a api.Attachment) string {
	return "New screenshot attached: " + a.Path
}
