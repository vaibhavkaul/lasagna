package daemon

import (
	"regexp"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Only a GitHub address can request a new clone. Never pass an arbitrary
// URL, a local path or a URL's query/fragment through to Git.
var githubCheckout = regexp.MustCompile(`^(?i:https://github\.com)/([A-Za-z0-9][A-Za-z0-9-]{0,38})/([A-Za-z0-9_][A-Za-z0-9_.-]{0,103})(?:/pull/([1-9][0-9]{0,9})(?:/(?:changes|files|commits|checks))?)?/?(?:[?#][^[:space:]]*)?$`)

type githubTarget struct{ name, origin, pull string }

func githubAddress(raw string) (githubTarget, bool) {
	m := githubCheckout.FindStringSubmatch(raw)
	if m == nil || strings.HasSuffix(m[1], "-") {
		return githubTarget{}, false
	}
	name := strings.TrimSuffix(m[2], ".git")
	if !safeRepo.MatchString(name) || !workdirRepoName(name) || strings.HasSuffix(name, ".") {
		return githubTarget{}, false
	}
	return githubTarget{name, "https://github.com/" + m[1] + "/" + name + ".git", m[3]}, true
}

// Older agents may send just the short name. Only resolve it when the
// work itself supplies an unambiguous GitHub address for that exact name.
func githubForWork(w api.Work, input string) (githubTarget, error) {
	if target, ok := githubAddress(input); ok {
		return target, nil
	}
	if strings.ContainsAny(input, "/\\") {
		return githubTarget{}, badRequest("Use a local repo name or the full https://github.com/owner/repo or pull request URL.")
	}
	var match githubTarget
	// Include GitHub URLs wrapped as Markdown links, including [PR](url).
	candidates := strings.Fields(strings.ReplaceAll(w.Summary, "](", "] "))
	for _, p := range w.LinkedPRs {
		candidates = append(candidates, p.URL)
	}
	for _, word := range candidates {
		t, ok := githubAddress(strings.Trim(word, "<>()[]\",;.!"))
		if !ok || !strings.EqualFold(t.name, input) {
			continue
		}
		if match.origin != "" && (!strings.EqualFold(match.origin, t.origin) || (match.pull != "" && t.pull != "" && match.pull != t.pull)) {
			return githubTarget{}, badRequestf("Multiple GitHub links match %q. Pass the full URL to repo_add.", input)
		}
		if match.origin == "" || t.pull != "" {
			match = t
		}
	}
	return match, nil
}

func (t githubTarget) verify(path string) error {
	if t.origin == "" {
		return nil
	}
	if !workdirMainCheckout(path) || !sameCloneOrigin(originOf(path), t.origin) {
		return badRequestf("The checkout for %q does not match %s. No worktree was changed.", t.name, t.origin)
	}
	return nil
}
