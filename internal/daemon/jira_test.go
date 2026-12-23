package daemon_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/client"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// jiraVia sets how the test daemon reaches Jira.
func jiraVia(t *testing.T, c *client.Client, via string) {
	t.Helper()
	if err := setup.Save(stateDir[c.Base], setup.Config{Jira: setup.Jira{Via: via}}); err != nil {
		t.Fatal(err)
	}
}

// claudeArgs waits for the fake claude to record its arguments.
func claudeArgs(t *testing.T, c *client.Client) string {
	t.Helper()
	f := filepath.Join(stateDir[c.Base], "claude-args")
	for i := 0; i < 50; i++ {
		if b, _ := os.ReadFile(f); len(b) > 0 {
			return string(b)
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("claude never started")
	return ""
}

func createGuard(c *client.Client, id string) (api.GuardDecision, error) {
	return c.Guard(api.Guard{Work: id, Tool: "mcp__claude_ai_Atlassian_MCP__createJiraIssue",
		Input: map[string]any{"projectKey": "B2B", "summary": "x"}})
}

// Through Claude's Atlassian connector, a new work in a Jira space asks its
// agent to make the ticket, and Lasagna doesn't gate its Jira tools; acli
// is never asked to create it.
func TestConnectorNewWorkAsksTheAgentForItsTicket(t *testing.T) {
	c, _ := start(t)
	jiraVia(t, c, setup.JiraConnector)
	w, err := c.Create(api.CreateWork{Summary: "Tidy the logs", JiraSpace: "b2b", Command: "claude"})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Tickets) != 0 || w.TicketSpace != "B2B" {
		t.Fatalf("work = %+v", w)
	}
	if !strings.Contains(claudeArgs(t, c), "Create a Jira ticket for this work in B2B with your Atlassian tools") {
		t.Fatal("first prompt doesn't ask for the ticket")
	}
	if strings.Contains(calls(t, c), "workitem create") {
		t.Fatal("acli created the ticket")
	}
	for range 2 {
		if d, err := createGuard(c, w.ID); err != nil || d.Decision != "" {
			t.Fatalf("create = %+v, %v; want allowed", d, err)
		}
	}

	// The agent reports the ticket; the daemon keeps it as told, and when.
	w, err = c.LinkTicket(w.ID, api.LinkTicket{Key: "b2b-77", Title: "Tidy the logs", Status: "To Do"})
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Tickets) != 1 || w.Tickets[0].Key != "B2B-77" || w.Tickets[0].Status != "To Do" || w.Tickets[0].Checked == 0 {
		t.Fatalf("tickets = %+v", w.Tickets)
	}
	w, _ = c.LinkTicket(w.ID, api.LinkTicket{Key: "B2B-77", Status: "In Progress"})
	if len(w.Tickets) != 1 || w.Tickets[0].Status != "In Progress" || w.Tickets[0].Title != "Tidy the logs" {
		t.Fatalf("after a status report: %+v", w.Tickets)
	}
	// The poller leaves agent-reported tickets alone.
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(calls(t, c), "workitem search") {
		t.Fatal("the poller asked acli about tickets")
	}
}

// With no way to reach Jira, tickets can't be made, but keys still link.
func TestNoJira(t *testing.T) {
	c, _ := start(t)
	jiraVia(t, c, setup.JiraNone)
	if _, err := c.Create(api.CreateWork{Summary: "Tidy the logs", JiraSpace: "B2B", Command: "sh"}); err == nil ||
		!strings.Contains(err.Error(), "can't reach Jira") {
		t.Fatalf("new work in a space: err = %v", err)
	}
	w, err := c.Create(api.CreateWork{Summary: "B2B-5 Tidy the logs", Command: "sh"})
	if err != nil || len(w.Tickets) != 1 || w.Tickets[0].Key != "B2B-5" {
		t.Fatalf("work with a key = %+v, %v", w, err)
	}
}
