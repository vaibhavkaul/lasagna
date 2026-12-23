package doclinks

import (
	"reflect"
	"testing"
)

// Writes to PRs and tickets are touches; reads are not.
func TestTouches(t *testing.T) {
	bash := func(cmd string) map[string]any { return map[string]any{"command": cmd} }
	for _, tc := range []struct {
		name  string
		tool  string
		input map[string]any
		resp  any
		want  []Touch
	}{
		{"merge by number and repo", "Bash", bash("gh pr merge 123 -R o/r --squash"), nil,
			[]Touch{{Repo: "o/r", Number: 123, Dir: "/w"}}},
		{"comment by address", "Bash", bash(`gh pr comment https://github.com/o/r/pull/9 --body "fixed, thanks"`), nil,
			[]Touch{{PRURL: "https://github.com/o/r/pull/9", Dir: "/w"}}},
		{"edit the current branch's PR after cd", "Bash", bash("cd tb && gh pr edit --title 'B2B-1 Faster login'"), nil,
			[]Touch{{Dir: "/w/tb"}}},
		{"push with git -C", "Bash", bash("git -C /work/w-1/tb push -u origin B2B-1-login"), nil,
			[]Touch{{Push: true, Branch: "B2B-1-login", Dir: "/work/w-1/tb"}}},
		{"push HEAD after a commit", "Bash", bash("git add -A && git commit -m 'x' && git push origin HEAD"), nil,
			[]Touch{{Push: true, Dir: "/w"}}},
		{"pr create prints the new PR", "Bash", bash("gh pr create --fill"), map[string]any{"stdout": "https://github.com/o/r/pull/12\n"},
			[]Touch{{PRURL: "https://github.com/o/r/pull/12"}}},
		{"pr view is a read", "Bash", bash("gh pr view 123 --json state"), nil, nil},
		{"acli transition", "Bash", bash("acli jira workitem transition --key B2B-1 --status Done"), nil,
			[]Touch{{Ticket: "B2B-1"}}},
		{"acli comment, keys comma separated", "Bash", bash(`acli jira workitem comment create --key "B2B-1,B2B-2" --body "PR is up"`), nil,
			[]Touch{{Ticket: "B2B-1"}, {Ticket: "B2B-2"}}},
		{"acli view is a read", "Bash", bash("acli jira workitem view B2B-1"), nil, nil},
		{"Jira MCP edit", "mcp__claude_ai_Atlassian_MCP__editJiraIssue", map[string]any{"issueIdOrKey": "PLAT-5882"}, nil,
			[]Touch{{Ticket: "PLAT-5882"}}},
		{"Jira MCP create", "mcp__claude_ai_Atlassian_MCP__createJiraIssue", map[string]any{"projectKey": "B2B"},
			[]any{map[string]any{"type": "text", "text": `{"id":"1","key":"B2B-77"}`}}, []Touch{{Ticket: "B2B-77"}}},
		{"Jira MCP read", "mcp__claude_ai_Atlassian_MCP__getJiraIssue", map[string]any{"issueIdOrKey": "PLAT-5882"}, nil, nil},
		{"GitHub MCP merge", "mcp__github__merge_pull_request", map[string]any{"owner": "o", "repo": "r", "pullNumber": float64(7)}, nil,
			[]Touch{{Repo: "o/r", Number: 7}}},
		{"GitHub MCP read", "mcp__github__get_pull_request", map[string]any{"owner": "o", "repo": "r", "pullNumber": float64(7)}, nil, nil},
	} {
		got := Touches(tc.tool, tc.input, tc.resp, "/w")
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: got %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
