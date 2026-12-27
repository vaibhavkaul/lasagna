package chat

import (
	"encoding/json"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxActivityDetail = 1600

var (
	terminalEscape  = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\a\x1b]*(?:\a|\x1b\\))`)
	activityPrivate = regexp.MustCompile(`(?i)(?:\b(?:secret|private|internal|system)[_-](?:[a-z0-9_-]{2,})\b|\b(?:api[_ -]?key|password|passwd|credentials?|access[_ -]?token|refresh[_ -]?token|client[_ -]?secret|authorization|cookie|reasoning|system[_ -]?prompt|private[_ -]?key)\b|-----BEGIN |\b(?:bearer|basic)\s+[a-z0-9+/._=-]{4,}|\b(?:sk-[a-z0-9_-]{8,}|gh[pousr]_[a-z0-9_]{8,}|github_pat_[a-z0-9_]{8,}|xox[baprs]-[a-z0-9-]{8,}|AKIA[A-Z0-9]{16}|ASIA[A-Z0-9]{16})\b|\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,})`)
	credentialField = regexp.MustCompile(`(?i)(?:\b(?:secret|token|auth|key|session[_-]?id)['"]?\s*[:=]|--(?:secret|token|auth|key)(?:\s|=))`)
	opaqueValue     = regexp.MustCompile(`\b[A-Za-z0-9_/+\-=]{32,}\b`)
	localPath       = regexp.MustCompile(`(^|[\s='("])(?:~|/Users|/home|/root|/private|/var/folders)/[^\s"'<>),;]+`)
	activityURL     = regexp.MustCompile(`(?i)https?://[^\s<>"']+`)
	activityKey     = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,47}$`)
	sensitiveKey    = regexp.MustCompile(`(?i)(?:token|secret|password|passwd|credential|authorization|cookie|key|private|internal|system|instruction|reasoning|(?:^|[_-])env(?:$|[_-]))`)
)

// ActivityText sanitizes an explicitly selected public field as a plain-text
// excerpt. Callers must never pass an entire record or private model content.
func ActivityText(raw string) string {
	oversize := len(raw) > 32<<10
	if oversize {
		raw = raw[:32<<10]
		if end := strings.LastIndexByte(raw, '\n'); end >= 0 {
			raw = raw[:end]
		} else {
			return ""
		}
	}
	raw = terminalEscape.ReplaceAllString(raw, "")
	// Do not publish fragments of a multiline credential.
	if strings.Contains(raw, "-----BEGIN ") {
		return ""
	}
	var kept []string
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !utf8.ValidString(line) ||
			strings.ContainsAny(line, "\x1b\r") ||
			strings.IndexFunc(line, func(r rune) bool { return unicode.IsControl(r) && r != '\t' || unicode.Is(unicode.Bidi_Control, r) }) >= 0 {
			continue
		}
		if activityPrivate.MatchString(line) || credentialField.MatchString(line) || opaqueValue.MatchString(line) {
			continue
		}
		line = localPath.ReplaceAllString(line, "${1}[local path]")
		line = activityURL.ReplaceAllStringFunc(line, func(rawURL string) string {
			links := ActivityLinks(rawURL)
			if len(links) == 0 {
				if u, _ := LocalPreviewURL(rawURL); u != nil && !activityPrivate.MatchString(u.Path) && !opaqueValue.MatchString(u.Path) {
					return u.String()
				}
				return "[link omitted]"
			}
			return links[0]
		})
		kept = append(kept, line)
		if len(kept) == 24 {
			oversize = true
			break
		}
	}
	excerpt := MergeActivityDetail(strings.Join(kept, "\n"))
	if oversize && excerpt != "" && len(excerpt)+4 <= MaxActivityDetail {
		excerpt += "\n…"
	}
	return excerpt
}

// MergeActivityDetail combines display-only fields without duplicating an
// identical excerpt or exceeding the transcript budget.
func MergeActivityDetail(parts ...string) string {
	var kept []string
	seen := make(map[string]bool)
	for _, combined := range parts {
		for part := range strings.SplitSeq(combined, "\n\n") {
			if part != "" && !seen[part] {
				seen[part] = true
				kept = append(kept, part)
			}
		}
	}
	out := strings.Join(kept, "\n\n")
	if len(out) <= MaxActivityDetail {
		return out
	}
	end := MaxActivityDetail - len("…")
	for !utf8.RuneStart(out[end]) {
		end--
	}
	return out[:end] + "…"
}

// ActivitySection formats an optional field for a tool card.
func ActivitySection(label, content string) string {
	if content == "" {
		return ""
	}
	return label + "\n" + content
}

// ActivityPath keeps relative names and the basename of an external path.
func ActivityPath(raw string) string {
	if raw == "" || len(raw) > 4096 || strings.IndexFunc(raw, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return ""
	}
	path := filepath.Clean(raw)
	if filepath.IsAbs(path) || strings.HasPrefix(path, "../") || strings.HasPrefix(path, "~/") {
		path = filepath.Base(path)
	}
	if len(path) > 160 || path == "." || path == ".." || path == string(filepath.Separator) || ActivityText(path) != path {
		return ""
	}
	return path
}

// ActivityDiff previews changed lines from a textual diff. Abandon the
// preview if a changed line cannot safely be displayed.
func ActivityDiff(diff string) string {
	if len(diff) > 32<<10 {
		return ""
	}
	var changes []string
	inHunk := false
	for line := range strings.SplitSeq(diff, "\n") {
		if strings.HasPrefix(line, "@@ ") {
			inHunk = true
		}
		if !inHunk || (!strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "-")) {
			continue
		}
		if ActivityText(line) != strings.TrimSpace(line) {
			return ""
		}
		changes = append(changes, line)
	}
	return ActivityText(strings.Join(changes, "\n"))
}

// ActivityCommand reads the native string or argv form. Wrapped shell commands
// are shown as the script a user would recognize.
func ActivityCommand(raw json.RawMessage) string {
	var command string
	if json.Unmarshal(raw, &command) != nil {
		var argv []string
		if json.Unmarshal(raw, &argv) != nil || len(argv) == 0 {
			return ""
		}
		shell := argv[0][strings.LastIndexByte(argv[0], '/')+1:]
		if len(argv) == 3 && (shell == "sh" || shell == "bash" || shell == "zsh") &&
			(argv[1] == "-c" || argv[1] == "-lc" || argv[1] == "-cl") {
			command = argv[2]
		} else {
			command = strings.Join(argv, " ")
		}
	}
	// Omit a sensitive script in full, since separate lines can carry
	// arguments that only make sense together.
	if activityPrivate.MatchString(command) || credentialField.MatchString(command) || opaqueValue.MatchString(command) {
		return ""
	}
	return ActivityText(command)
}

// ActivityLinks returns credential-free HTTP(S) destinations. Query
// parameters and fragments can contain bearer links and account identifiers.
func ActivityLinks(rawLinks ...string) []string {
	var links []string
	seen := make(map[string]bool)
	for _, raw := range rawLinks {
		if len(links) == 8 {
			break
		}
		if len(raw) > 1024 {
			continue
		}
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Hostname() == "" || u.Opaque != "" ||
			(u.Scheme != "http" && u.Scheme != "https") ||
			activityPrivate.MatchString(raw) || activityPrivate.MatchString(u.Path) || credentialField.MatchString(raw) || opaqueValue.MatchString(u.Path) ||
			strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
			continue
		}
		host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		if !strings.Contains(host, ".") || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || net.ParseIP(host) != nil {
			continue
		}
		u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = "", "", "", false
		link := u.String()
		if !seen[link] {
			seen[link] = true
			links = append(links, link)
		}
	}
	return links
}

// LocalPreviewURL accepts only a literal loopback HTTP development address.
// Authentication material in URL queries or fragments is omitted.
func LocalPreviewURL(raw string) (*url.URL, int) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "http" || u.User != nil || u.Opaque != "" || len(raw) > 4096 ||
		strings.IndexFunc(u.Path, unicode.IsControl) >= 0 || strings.HasPrefix(u.Path, "//") ||
		strings.Contains(u.Path, "\\") {
		return nil, 0
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1024 || port > 65535 {
		return nil, 0
	}
	switch strings.ToLower(u.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		u.RawQuery, u.Fragment, u.RawFragment, u.ForceQuery = "", "", "", false
		return u, port
	default:
		return nil, 0
	}
}

// ActivityParameters shows small, recognizable argument fields. Other
// arguments are summarized by name, since schemas can mark arbitrary data as
// strings and nested objects often contain credentials or opaque metadata.
func ActivityParameters(raw json.RawMessage) string {
	var args map[string]json.RawMessage
	if len(raw) > 32<<10 || json.Unmarshal(raw, &args) != nil {
		return ""
	}
	var keys []string
	if args != nil && len(args) == 0 {
		return "None"
	}
	for name := range args {
		if activityKey.MatchString(name) && !sensitiveKey.MatchString(name) && !activityPrivate.MatchString(name) {
			keys = append(keys, name)
		}
	}
	sort.Strings(keys)
	var fields []string
	for _, name := range keys[:min(len(keys), 12)] {
		switch strings.ToLower(name) {
		case "path", "file_path", "filepath", "query", "pattern", "limit", "page", "name", "url", "format", "recursive":
			var value any
			if json.Unmarshal(args[name], &value) != nil {
				continue
			}
			switch value := value.(type) {
			case string:
				if text := ActivityText(value); text != "" && !strings.Contains(text, "\n") {
					fields = append(fields, name+": "+text)
				}
			case bool, float64:
				fields = append(fields, name+": "+string(args[name]))
			}
		default:
			fields = append(fields, name)
		}
	}
	return MergeActivityDetail(strings.Join(fields, "\n"))
}

// ActivityMCPResult previews recognized MCP text blocks and link resources.
// Embedded resources, binary data, transport errors and provider metadata
// are excluded.
func ActivityMCPResult(raw json.RawMessage) (string, []string) {
	var response struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
			URI  string `json:"uri"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return "", nil
	}
	var texts, links []string
	for _, part := range response.Content[:min(len(response.Content), 8)] {
		switch part.Type {
		case "text":
			text, targets := ActivityResultText(part.Text)
			texts = append(texts, text)
			links = append(links, targets...)
		case "resource_link":
			links = append(links, part.URI)
		}
	}
	return MergeActivityDetail(texts...), ActivityLinks(links...)
}

// ActivityResultText interprets JSON results as structured data and selects
// a small display projection. MCP servers also return ordinary text.
func ActivityResultText(raw string) (string, []string) {
	if len(raw) > 32<<10 {
		return "", nil
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	switch trimmed[0] {
	case '{':
		type target struct {
			Title string `json:"title"`
			Name  string `json:"name"`
			URL   string `json:"url"`
			URI   string `json:"uri"`
		}
		var result struct {
			Summary   string   `json:"summary"`
			Title     string   `json:"title"`
			Status    string   `json:"status"`
			Count     *int     `json:"count"`
			Links     []target `json:"links"`
			Results   []target `json:"results"`
			Artifacts []target `json:"artifacts"`
		}
		if json.Unmarshal([]byte(trimmed), &result) != nil {
			return "Structured result", nil
		}
		var links, fields []string
		for _, value := range []string{result.Title, result.Summary, result.Status} {
			if text := ActivityText(value); text != "" {
				fields = append(fields, text)
			}
		}
		if result.Count != nil {
			fields = append(fields, "Count: "+strconv.Itoa(*result.Count))
		}
		for _, targets := range [][]target{result.Links, result.Results, result.Artifacts} {
			for _, target := range targets[:min(len(targets), 8)] {
				links = append(links, target.URL, target.URI)
				if len(ActivityLinks(target.URL, target.URI)) > 0 {
					if title := ActivityText(target.Title + " " + target.Name); title != "" {
						fields = append(fields, title)
					}
				}
			}
		}
		if len(fields) == 0 {
			fields = append(fields, "Structured result")
		}
		return MergeActivityDetail(strings.Join(fields, "\n")), ActivityLinks(links...)
	case '[':
		var result []json.RawMessage
		if json.Unmarshal([]byte(trimmed), &result) != nil {
			return "Structured result", nil
		}
		return "Results: " + strconv.Itoa(len(result)), nil
	default:
		return ActivityText(raw), nil
	}
}

// ActivityFilePreview treats a new text file as added lines. Do not preview
// deleted content, dotfiles, or a partial excerpt of a sensitive change.
func ActivityFilePreview(path, content string) string {
	if path == "" || len(content) == 0 || len(content) > 16<<10 ||
		strings.HasPrefix(filepath.Base(path), ".") || sensitiveKey.MatchString(path) ||
		strings.ContainsAny(content, "\x00\r") {
		return ""
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".txt", ".md", ".go", ".swift", ".rs", ".py", ".js", ".ts", ".jsx", ".tsx", ".css", ".html":
	default:
		return ""
	}
	lines := strings.Split(strings.TrimSuffix(content, "\n"), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) != "" && ActivityText(l) != strings.TrimSpace(l) {
			return ""
		}
		lines[i] = "+" + l
	}
	return ActivityText(strings.Join(lines, "\n"))
}
