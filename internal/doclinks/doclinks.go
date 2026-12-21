// Package doclinks finds the docs a work's agent publishes: Claude
// artifacts, Confluence pages and Google docs, in the tool calls its
// PostToolUse hook reports. A doc the agent only read is not recorded.
package doclinks

import (
	"bytes"
	"encoding/json"
	"net/url"
	"path"
	"regexp"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

// Found is one doc in a tool call.
type Found struct {
	URL   string
	Title string
	Kind  string
}

// scanLimit bounds how much of a tool call is searched.
const scanLimit = 256 << 10

var (
	artifactURL = regexp.MustCompile(`https://claude\.ai/(?:code/)?artifact/[A-Za-z0-9_-]+`)
	wikiURL     = regexp.MustCompile(`https://[A-Za-z0-9-]+\.atlassian\.net/wiki/[^\s"'<>\\` + "`" + `]+`)
	docURL      = regexp.MustCompile(`https://docs\.google\.com/(?:document|spreadsheets|presentation)/d/[A-Za-z0-9_-]+[^\s"'<>\\` + "`" + `]*`)
	// A pull request on GitHub, and a Jira issue's page.
	prURL      = regexp.MustCompile(`https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/(\d+)`)
	jiraBrowse = regexp.MustCompile(`^https://[A-Za-z0-9-]+\.atlassian\.net/browse/([A-Z][A-Z0-9]+-\d+)`)

	// Tools whose names say they change something remotely.
	writeName = regexp.MustCompile(`(?i)create|publish|update|write|edit|batch|save|post`)
	// Claude's own file tools write local files: a URL in a file's text is
	// not a doc the agent published.
	localTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true, "TodoWrite": true}
	// A shell command that creates or changes a Confluence page.
	wikiWrite = regexp.MustCompile(`(?s)\bcurl\b.*(?:-X|--request)\s*['"]?(?:POST|PUT)\b.*/wiki/(?:rest/api/content|api/v2/pages)|(?s)\bcurl\b.*/wiki/(?:rest/api/content|api/v2/pages).*(?:-X|--request)\s*['"]?(?:POST|PUT)\b`)
)

// Capture returns the docs a tool call published. Only calls that create,
// publish or update something count; reads, local file edits and other
// shell commands give nothing. The response is searched first, since that
// is where a new doc's address comes back; the input only when the
// response names none.
func Capture(tool string, input, response any) []Found {
	if !publishes(tool, input) {
		return nil
	}
	found := search(response)
	if len(found) == 0 {
		found = search(input)
	}
	if len(found) == 1 {
		if t := title(response); t != "" {
			found[0].Title = t
		} else if t := title(input); t != "" {
			found[0].Title = t
		} else if tool == "Artifact" {
			if p, ok := field(input, "file_path"); ok && p != "" {
				found[0].Title = strings.TrimSuffix(path.Base(p), path.Ext(p))
			}
		}
	}
	for i := range found {
		if found[i].Title == "" {
			found[i].Title = Title(found[i].URL)
		}
	}
	return found
}

// Generic says whether title is no real name for the doc at u: empty, or
// only what its address gives ("Claude artifact", "Confluence page").
func Generic(u, title string) bool {
	title = strings.TrimSpace(title)
	return title == "" || title == Title(u)
}

// Learn finds the names of docs in a read-only call's response, such as
// an artifact tool reading or listing artifacts: each object with a doc's
// url and a title. Nothing is added from them; they only name docs a work
// already has.
func Learn(tool string, input, response any) []Found {
	if publishes(tool, input) || localTools[tool] {
		return nil
	}
	var found []Found
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 8 {
			return
		}
		switch x := v.(type) {
		case string:
			t := strings.TrimSpace(x)
			if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
				var inner any
				if len(t) <= scanLimit && json.Unmarshal([]byte(t), &inner) == nil {
					walk(inner, depth+1)
				}
			}
		case []any:
			for _, e := range x {
				walk(e, depth+1)
			}
		case map[string]any:
			u, _ := x["url"].(string)
			t, _ := x["title"].(string)
			if Kind(u) != api.LinkOther && !Generic(u, t) {
				found = append(found, Found{URL: u, Title: strings.TrimSpace(t), Kind: Kind(u)})
			}
			for _, e := range x {
				walk(e, depth+1)
			}
		}
	}
	walk(response, 0)
	return found
}

// publishes decides whether a tool call can have made a doc.
func publishes(tool string, input any) bool {
	switch {
	case localTools[tool]:
		return false
	case tool == "Artifact":
		action, _ := field(input, "action")
		return action == "" || action == "publish"
	case tool == "Bash":
		cmd, _ := field(input, "command")
		return wikiWrite.MatchString(cmd)
	}
	// An MCP tool is named mcp__<server>__<action>: judge by the action, so
	// a server called "updates" doesn't make every tool a write.
	name := tool
	if i := strings.LastIndex(name, "__"); i >= 0 {
		name = name[i+2:]
	}
	return writeName.MatchString(name)
}

func field(v any, key string) (string, bool) {
	m, ok := v.(map[string]any)
	if !ok {
		return "", false
	}
	s, ok := m[key].(string)
	return s, ok
}

// stringify is v as JSON text, with & < > left as they are so URLs read
// whole, and capped at scanLimit.
func stringify(v any) string {
	if s, ok := v.(string); ok {
		return capped(s)
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return capped(b.String())
}

func capped(s string) string {
	if len(s) > scanLimit {
		return s[:scanLimit]
	}
	return s
}

// search finds the doc URLs in v, in order, without repeats. Confluence's
// API answers with the page's address in two parts (_links.base and
// _links.webui), which are joined.
func search(v any) []Found {
	var found []Found
	seen := map[string]bool{}
	add := func(u, kind string) {
		u = strings.TrimRight(u, ".,;:)]}")
		if strings.Contains(u, "/wiki/rest/") || strings.Contains(u, "/wiki/api/") {
			return // an API endpoint, not a page
		}
		if n := Normalize(u); !seen[n] {
			seen[n] = true
			found = append(found, Found{URL: u, Kind: kind})
		}
	}
	walkLinks(v, func(base, webui string) { add(strings.TrimRight(base, "/")+webui, api.LinkWiki) })
	text := stringify(v)
	for _, u := range artifactURL.FindAllString(text, -1) {
		add(u, api.LinkArtifact)
	}
	for _, u := range wikiURL.FindAllString(text, -1) {
		add(u, api.LinkWiki)
	}
	for _, u := range docURL.FindAllString(text, -1) {
		add(u, api.LinkDoc)
	}
	for _, u := range prURL.FindAllString(text, -1) {
		add(u, KindPR)
	}
	return found
}

// walkLinks calls fn for every Confluence {_links: {base, webui}} in v,
// including JSON held in strings (a shell command's stdout).
func walkLinks(v any, fn func(base, webui string)) {
	var walk func(v any, base string, depth int)
	walk = func(v any, base string, depth int) {
		if depth > 8 {
			return
		}
		switch x := v.(type) {
		case string:
			t := strings.TrimSpace(x)
			if depth < 8 && (strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[")) && len(t) <= scanLimit {
				var inner any
				if json.Unmarshal([]byte(t), &inner) == nil {
					walk(inner, base, depth+1)
				}
			}
		case []any:
			for _, e := range x {
				walk(e, base, depth+1)
			}
		case map[string]any:
			if l, ok := x["_links"].(map[string]any); ok {
				if b, ok := l["base"].(string); ok && b != "" {
					base = b
				}
				if w, ok := l["webui"].(string); ok && base != "" && strings.HasPrefix(w, "/") {
					fn(base, w)
				}
			}
			for k, e := range x {
				if k != "_links" {
					walk(e, base, depth+1)
				}
			}
		}
	}
	walk(v, "", 0)
}

// title finds an explicit title in v: a "title" field near the top, or in
// JSON held in a string.
func title(v any) string {
	var find func(v any, depth int) string
	find = func(v any, depth int) string {
		if depth > 4 {
			return ""
		}
		switch x := v.(type) {
		case map[string]any:
			if t, ok := x["title"].(string); ok && strings.TrimSpace(t) != "" {
				return strings.TrimSpace(t)
			}
			for _, e := range x {
				if t := find(e, depth+1); t != "" {
					return t
				}
			}
		case []any:
			if len(x) > 0 {
				return find(x[0], depth+1)
			}
		case string:
			t := strings.TrimSpace(x)
			if strings.HasPrefix(t, "{") {
				var inner any
				if json.Unmarshal([]byte(t), &inner) == nil {
					return find(inner, depth+1)
				}
			}
		}
		return ""
	}
	return find(v, 0)
}

// Kind says what kind of doc a URL is.
func Kind(u string) string {
	switch {
	case artifactURL.MatchString(u):
		return api.LinkArtifact
	case strings.Contains(u, ".atlassian.net/wiki/"):
		return api.LinkWiki
	case docURL.MatchString(u):
		return api.LinkDoc
	}
	return api.LinkOther
}

// Normalize is the form two URLs of the same doc share: no fragment, no
// trailing slash, and a lowercase scheme and host.
func Normalize(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return strings.TrimRight(strings.TrimSpace(u), "/")
	}
	p.Scheme, p.Host, p.Fragment = strings.ToLower(p.Scheme), strings.ToLower(p.Host), ""
	p.RawFragment = ""
	p.Path = strings.TrimRight(p.Path, "/")
	return p.String()
}

// Title names a doc from its URL: a Confluence page by the title in its
// address (/pages/<id>/<title>), any other link by its last path segment,
// and otherwise by what kind of doc it is.
func Title(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u
	}
	segs := strings.Split(strings.Trim(p.Path, "/"), "/")
	readable := func(s string) string {
		if t, err := url.PathUnescape(s); err == nil {
			s = t
		}
		return strings.TrimSpace(strings.ReplaceAll(s, "+", " "))
	}
	switch Kind(u) {
	case api.LinkArtifact:
		return "Claude artifact"
	case api.LinkWiki:
		for i, s := range segs {
			if s == "pages" && i+2 < len(segs) {
				if t := readable(segs[i+2]); t != "" {
					return t
				}
			}
		}
		return "Confluence page"
	case api.LinkDoc:
		switch {
		case strings.Contains(u, "/spreadsheets/"):
			return "Google Sheet"
		case strings.Contains(u, "/presentation/"):
			return "Google Slides"
		}
		return "Google Doc"
	}
	for i := len(segs) - 1; i >= 0; i-- {
		if t := readable(segs[i]); t != "" {
			return t
		}
	}
	if p.Host != "" {
		return p.Host
	}
	return u
}

// KindPR marks a Found that is a pull request rather than a doc: it goes
// to the work's PRs.
const KindPR = "pr"

// PullRequest reads a GitHub pull request's address: its repo (owner/name)
// and number, and the address in a standard form.
func PullRequest(u string) (repo string, number int, canonical string, ok bool) {
	m := prURL.FindStringSubmatch(strings.TrimSpace(u))
	if m == nil || !strings.HasPrefix(strings.TrimSpace(u), m[0]) {
		return "", 0, "", false
	}
	n := 0
	for _, c := range m[2] {
		n = n*10 + int(c-'0')
	}
	return m[1], n, "https://github.com/" + m[1] + "/pull/" + m[2], true
}

// JiraKey reads the issue key of a Jira issue's page (…/browse/KEY-1).
func JiraKey(u string) (string, bool) {
	m := jiraBrowse.FindStringSubmatch(strings.TrimSpace(u))
	if m == nil {
		return "", false
	}
	return m[1], true
}
