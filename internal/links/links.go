// Package links reads and creates the things a work links to: Jira tickets
// through acli, and pull requests through gh. Both CLIs are found on PATH,
// which is how tests swap in stubs.
package links

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// ErrNotFound means Jira says a key doesn't exist (or isn't visible).
var ErrNotFound = errors.New("not found in Jira")

const timeout = 30 * time.Second

func run(dir, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errOut.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("%s is not installed", name)
		}
		return nil, fmt.Errorf("%s: %s", name, firstLine(msg, err.Error()))
	}
	// acli reports some failures on stdout with a ✗ and exit 0.
	if s := strings.TrimSpace(out.String()); strings.HasPrefix(s, "✗") {
		return nil, fmt.Errorf("%s: %s", name, firstLine(strings.TrimSpace(strings.TrimPrefix(s, "✗")), ""))
	}
	return out.Bytes(), nil
}

func firstLine(s, fallback string) string {
	if s == "" {
		return fallback
	}
	line, _, _ := strings.Cut(s, "\n")
	return strings.TrimSpace(strings.TrimPrefix(line, "Error:"))
}

var (
	siteMu sync.Mutex
	site   string
)

// browseURL is a ticket's page, on the site acli is logged in to.
func browseURL(key string) string {
	siteMu.Lock()
	defer siteMu.Unlock()
	if site == "" {
		out, err := run("", "acli", "jira", "auth", "status")
		if err != nil {
			return ""
		}
		if m := regexp.MustCompile(`Site:\s*(\S+)`).FindSubmatch(out); m != nil {
			site = string(m[1])
		}
	}
	if site == "" {
		return ""
	}
	return "https://" + site + "/browse/" + key
}

// Tickets fetches the title and status of keys in one search. A key Jira
// doesn't know is ErrNotFound.
func Tickets(keys []string) (map[string]api.Ticket, error) {
	out := map[string]api.Ticket{}
	if len(keys) == 0 {
		return out, nil
	}
	b, err := run("", "acli", "jira", "workitem", "search",
		"--jql", "key in ("+strings.Join(keys, ",")+")", "--fields", "key,summary,status", "--json")
	if err != nil {
		if strings.Contains(err.Error(), "does not exist") {
			return nil, fmt.Errorf("%s: %w", strings.Join(keys, ", "), ErrNotFound)
		}
		return nil, err
	}
	var items []struct {
		Key    string `json:"key"`
		Fields struct {
			Summary string `json:"summary"`
			Status  struct {
				Name string `json:"name"`
			} `json:"status"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(b, &items); err != nil {
		return nil, fmt.Errorf("reading acli's answer: %w", err)
	}
	for _, it := range items {
		out[it.Key] = api.Ticket{Key: it.Key, Title: it.Fields.Summary, Status: it.Fields.Status.Name, URL: browseURL(it.Key)}
	}
	for _, k := range keys {
		if _, ok := out[k]; !ok {
			return out, fmt.Errorf("%s: %w", k, ErrNotFound)
		}
	}
	return out, nil
}

// CreateTicket creates a ticket in a Jira space (project) and returns it.
func CreateTicket(space, issueType, summary, description string) (api.Ticket, error) {
	args := []string{"jira", "workitem", "create",
		"--project", space, "--type", issueType, "--summary", summary, "--json"}
	if strings.TrimSpace(description) != "" {
		args = append(args, "--description", description)
	}
	b, err := run("", "acli", args...)
	if err != nil {
		return api.Ticket{}, fmt.Errorf("creating a %s in %s: %w", issueType, space, err)
	}
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(b, &created); err != nil || created.Key == "" {
		return api.Ticket{}, fmt.Errorf("creating a %s in %s: no key in acli's answer: %s", issueType, space, strings.TrimSpace(string(b)))
	}
	return api.Ticket{Key: created.Key, How: api.TicketCreated, Title: summary, URL: browseURL(created.Key)}, nil
}

var githubRemote = regexp.MustCompile(`github\.com[:/]([^/]+/[^/]+?)(?:\.git)?/?$`)

// Repo returns owner/name for a checkout whose origin is on GitHub.
func Repo(checkout string) (string, error) {
	b, err := run(checkout, "git", "remote", "get-url", "origin")
	if err != nil {
		return "", err
	}
	m := githubRemote.FindStringSubmatch(strings.TrimSpace(string(b)))
	if m == nil {
		return "", fmt.Errorf("origin of %s is not on GitHub", checkout)
	}
	return m[1], nil
}

// approvalCheck matches checks like "Requires 2 approvals".
var approvalCheck = regexp.MustCompile(`(?i)\brequires? \d+ approv`)

// prJSON is what gh says about a pull request.
type prJSON struct {
	Number         int    `json:"number"`
	Title          string `json:"title"`
	State          string `json:"state"`
	IsDraft        bool   `json:"isDraft"`
	BaseRefName    string `json:"baseRefName"`
	HeadRefName    string `json:"headRefName"`
	HeadRefOid     string `json:"headRefOid"`
	URL            string `json:"url"`
	ReviewDecision string `json:"reviewDecision"`
	Checks         []struct {
		Status     string `json:"status"`
		Conclusion string `json:"conclusion"`
		State      string `json:"state"`
		Name       string `json:"name"`
		Context    string `json:"context"`
		Workflow   string `json:"workflowName"`
		Started    string `json:"startedAt"`
		Details    string `json:"detailsUrl"`
	} `json:"statusCheckRollup"`
	// Only counted: a workflow fires when there are more than last time.
	Comments []json.RawMessage `json:"comments"`
	Reviews  []json.RawMessage `json:"reviews"`
	// MERGEABLE, CONFLICTING, or UNKNOWN while GitHub works it out.
	Mergeable string `json:"mergeable"`
}

const prFields = "number,title,state,isDraft,url,reviewDecision,statusCheckRollup,comments,reviews,baseRefName,headRefName,headRefOid,mergeable"

// pr turns gh's answer into a PR, its checks summed up as passing,
// failing or pending. Only a check's latest run counts, and one that waits
// for people to approve is Review's to say.
func (it prJSON) pr() api.PR {
	ci := ""
	var failing []string
	latest := map[string]string{}
	for _, c := range it.Checks {
		if k := c.Workflow + "/" + c.Name + c.Context; runOrder(c.Details, c.Started) > latest[k] {
			latest[k] = runOrder(c.Details, c.Started)
		}
	}
	for _, c := range it.Checks {
		if runOrder(c.Details, c.Started) < latest[c.Workflow+"/"+c.Name+c.Context] || approvalCheck.MatchString(c.Name+c.Context) {
			continue
		}
		result := strings.ToUpper(c.Conclusion + c.State)
		switch {
		case strings.Contains(result, "FAIL") || strings.Contains(result, "ERROR") || result == "CANCELLED" || result == "TIMED_OUT":
			ci = "failing"
			if name := c.Name + c.Context; name != "" && len(failing) < 10 {
				failing = append(failing, name)
			}
		case ci != "failing" && (c.Status != "" && c.Status != "COMPLETED" || result == "PENDING" || result == "EXPECTED"):
			ci = "pending"
		case ci == "":
			ci = "passing"
		}
	}
	return api.PR{Number: it.Number, Title: it.Title, State: it.State, Draft: it.IsDraft,
		URL: it.URL, CI: ci, Review: it.ReviewDecision, Comments: len(it.Comments) + len(it.Reviews), Failing: failing,
		Base: it.BaseRefName, Head: it.HeadRefName, Commit: it.HeadRefOid, Conflict: it.Mergeable == "CONFLICTING" && it.State == "OPEN"}
}

var actionsRun = regexp.MustCompile(`/actions/runs/(\d+)`)

// runOrder sorts a check's runs. A GitHub Actions run is as new as its
// number: one run again keeps it, and judges the PR as it was back then.
func runOrder(details, started string) string {
	n := ""
	if m := actionsRun.FindStringSubmatch(details); m != nil {
		n = m[1]
	}
	return fmt.Sprintf("%020s %s", n, started)
}

// PRs lists the pull requests from branch in repo (owner/name).
func PRs(repo, branch string) ([]api.PR, error) {
	b, err := run("", "gh", "pr", "list", "--repo", repo, "--head", branch, "--state", "all",
		"--json", prFields, "--limit", "5")
	if err != nil {
		return nil, err
	}
	var items []prJSON
	if err := json.Unmarshal(b, &items); err != nil {
		return nil, fmt.Errorf("reading gh's answer: %w", err)
	}
	prs := []api.PR{}
	for _, it := range items {
		prs = append(prs, it.pr())
	}
	return prs, nil
}

// PR looks up one pull request by its address.
func PR(url string) (api.PR, error) {
	b, err := run("", "gh", "pr", "view", url, "--json", prFields)
	if err != nil {
		return api.PR{}, err
	}
	var it prJSON
	if err := json.Unmarshal(b, &it); err != nil {
		return api.PR{}, fmt.Errorf("reading gh's answer: %w", err)
	}
	p := it.pr()
	if p.URL == "" {
		p.URL = url
	}
	return p, nil
}

// RequestReviewer asks a GitHub user or team (org/team) to review a pull
// request.
func RequestReviewer(prURL, who string) error {
	_, err := run("", "gh", "pr", "edit", prURL, "--add-reviewer", who)
	return err
}

// MoveTicket moves a ticket to a status.
func MoveTicket(key, status string) error {
	_, err := run("", "acli", "jira", "workitem", "transition", "--key", key, "--status", status, "--yes")
	return err
}
