package work

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// trustKey is where Claude Code records that a folder's trust prompt was
// accepted: ~/.claude.json, projects.<path>.hasTrustDialogAccepted.
const trustKey = "hasTrustDialogAccepted"

// ClaudeConfigPath is ~/.claude.json.
func ClaudeConfigPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude.json")
}

// PreTrust marks folder as trusted in Claude Code's config file at path, so
// an agent started there doesn't stop at "Do you trust this folder?". Only
// that one entry changes: the rest of the file keeps its bytes. If the file
// changes while this runs (Claude Code writes it too), it starts over.
// Claude looks folders up by their real path, so a folder reached through a
// symlink (/tmp is /private/tmp on macOS) is trusted under both names.
func PreTrust(path, folder string) error {
	folders := []string{folder}
	if real, err := filepath.EvalSymlinks(folder); err == nil && real != folder {
		folders = append(folders, real)
	}
	err := rewrite(path, func(data []byte) ([]byte, bool, error) {
		out, changed := data, false
		for _, f := range folders {
			var c bool
			var err error
			out, c, err = WithTrust(out, f)
			if err != nil {
				return nil, false, err
			}
			changed = changed || c
		}
		return out, changed, nil
	})
	if errors.Is(err, errKeptChanging) {
		return fmt.Errorf("%s kept changing; could not pre-trust %s", path, folder)
	}
	return err
}

// UnTrustUnder removes the entries for dir and every folder under it from
// Claude Code's config file at path: the ones PreTrust added for Lasagna's
// own folders. It returns the folders it removed. Like PreTrust, it changes
// only those entries and starts over if Claude Code writes the file
// meanwhile.
func UnTrustUnder(path string, dirs ...string) ([]string, error) {
	var prefixes []string
	for _, d := range dirs {
		prefixes = append(prefixes, filepath.Clean(d))
		if real, err := filepath.EvalSymlinks(d); err == nil && real != d {
			prefixes = append(prefixes, filepath.Clean(real))
		}
	}
	var removed []string
	err := rewrite(path, func(data []byte) ([]byte, bool, error) {
		var r []string
		out, r, err := WithoutProjectsUnder(data, prefixes)
		removed = r
		return out, len(r) > 0, err
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if errors.Is(err, errKeptChanging) {
		return nil, fmt.Errorf("%s kept changing; could not remove Lasagna's entries", path)
	}
	return removed, err
}

var errKeptChanging = errors.New("file kept changing")

// rewriteMu keeps this process's rewrites one at a time: the daemon
// pre-trusts several works' folders at once, and two rewrites that read
// the same file would each drop the other's entry.
var rewriteMu sync.Mutex

// rewrite applies edit to the file at path and writes the result through a
// temporary file, unless the file changed while edit ran, in which case it
// starts over (Claude Code writes the file too).
func rewrite(path string, edit func([]byte) ([]byte, bool, error)) error {
	rewriteMu.Lock()
	defer rewriteMu.Unlock()
	for attempt := 0; attempt < 5; attempt++ {
		before, err := os.Stat(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		out, changed, err := edit(data)
		if err != nil || !changed {
			return err
		}
		mode := os.FileMode(0o600)
		if before != nil {
			mode = before.Mode().Perm()
		}
		tmp, err := writeTemp(path, out, mode)
		if err != nil {
			return err
		}
		now, err := os.Stat(path)
		same := (before == nil && errors.Is(err, os.ErrNotExist)) ||
			(before != nil && err == nil && now.Size() == before.Size() && now.ModTime().Equal(before.ModTime()))
		if !same {
			os.Remove(tmp)
			time.Sleep(20 * time.Millisecond)
			continue
		}
		if err := os.Rename(tmp, path); err != nil {
			os.Remove(tmp)
			return err
		}
		return nil
	}
	return errKeptChanging
}

// writeTemp writes data to a new temporary file next to path and returns
// its name.
func writeTemp(path string, data []byte, mode os.FileMode) (string, error) {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-lasagna-*.tmp")
	if err != nil {
		return "", err
	}
	err = f.Chmod(mode)
	if err == nil {
		_, err = f.Write(data)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// WithoutProjectsUnder returns data without the projects entries whose
// folder is one of prefixes or under one, changing no other bytes.
func WithoutProjectsUnder(data []byte, prefixes []string) ([]byte, []string, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return data, nil, nil
	}
	if !json.Valid(data) {
		return nil, nil, errors.New("Claude Code's config is not valid JSON; not touching it")
	}
	projects, ok := span(data, []string{"projects"})
	if !ok || data[projects.start] != '{' {
		return data, nil, nil
	}
	under := func(folder string) bool {
		for _, p := range prefixes {
			if folder == p || strings.HasPrefix(folder, p+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	out := data
	var removed []string
	// One member at a time, re-reading the object after each, so commas
	// and offsets are always those of the current bytes.
	for {
		projects, _ := span(out, []string{"projects"})
		members := objectMembers(out, projects.start)
		i := -1
		for j := len(members) - 1; j >= 0; j-- {
			if under(members[j].key) {
				i = j
				break
			}
		}
		if i < 0 {
			break
		}
		m := members[i]
		var from, to int
		switch {
		case i < len(members)-1: // up to the next member's key
			from, to = m.keyStart, members[i+1].keyStart
		case i > 0: // the last one: from the end of the member before it
			from, to = members[i-1].valueEnd, m.valueEnd
		default: // the only one
			from, to = m.keyStart, m.valueEnd
		}
		out = append(append([]byte{}, out[:from]...), out[to:]...)
		removed = append(removed, m.key)
	}
	if !json.Valid(out) {
		return nil, nil, errors.New("removing Lasagna's entries would break Claude Code's config; not touching it")
	}
	return out, removed, nil
}

type member struct {
	key                string
	keyStart, valueEnd int
}

// objectMembers lists the members of the object whose { is at open.
func objectMembers(data []byte, open int) []member {
	s := scanner{data: data, i: open + 1}
	var out []member
	for {
		s.space()
		if s.i >= len(s.data) || s.data[s.i] == '}' {
			return out
		}
		m := member{keyStart: s.i}
		s.skipString()
		_ = json.Unmarshal(s.data[m.keyStart:s.i], &m.key)
		s.space()
		s.i++ // ':'
		s.space()
		s.skipValue()
		m.valueEnd = s.i
		s.space()
		if s.i < len(s.data) && s.data[s.i] == ',' {
			s.i++
		}
		out = append(out, m)
	}
}

// WithTrust returns data with projects[folder].hasTrustDialogAccepted set to
// true, changing only the bytes it has to. changed is false when it already
// was true.
func WithTrust(data []byte, folder string) (out []byte, changed bool, err error) {
	if len(bytes.TrimSpace(data)) == 0 {
		b, _ := json.Marshal(map[string]any{"projects": map[string]any{folder: map[string]any{trustKey: true}}})
		return append(b, '\n'), true, nil
	}
	if !json.Valid(data) {
		return nil, false, errors.New("Claude Code's config is not valid JSON; not touching it")
	}
	root, ok := span(data, nil)
	if !ok || data[root.start] != '{' {
		return nil, false, errors.New("Claude Code's config is not a JSON object; not touching it")
	}
	folderJSON, _ := json.Marshal(folder)
	trustJSON, _ := json.Marshal(trustKey)

	projects, ok := span(data, []string{"projects"})
	if !ok {
		member := fmt.Sprintf(`"projects": {%s: {%s: true}}`, folderJSON, trustJSON)
		return insertMember(data, root.start+1, member), true, nil
	}
	if data[projects.start] != '{' {
		return nil, false, errors.New("projects in Claude Code's config is not an object; not touching it")
	}
	entry, ok := span(data, []string{"projects", folder})
	if !ok {
		member := fmt.Sprintf(`%s: {%s: true}`, folderJSON, trustJSON)
		return insertMember(data, projects.start+1, member), true, nil
	}
	if data[entry.start] != '{' {
		return nil, false, fmt.Errorf("the entry for %s in Claude Code's config is not an object; not touching it", folder)
	}
	flag, ok := span(data, []string{"projects", folder, trustKey})
	if !ok {
		return insertMember(data, entry.start+1, fmt.Sprintf(`%s: true`, trustJSON)), true, nil
	}
	if string(data[flag.start:flag.end]) == "true" {
		return data, false, nil
	}
	out = append(append(append([]byte{}, data[:flag.start]...), "true"...), data[flag.end:]...)
	return out, true, nil
}

// insertMember puts member just after the opening brace that ends at open,
// with a comma when the object already has members.
func insertMember(data []byte, open int, member string) []byte {
	rest := bytes.TrimLeft(data[open:], " \t\r\n")
	if len(rest) == 0 || rest[0] != '}' {
		member += ","
	}
	out := append([]byte{}, data[:open]...)
	out = append(out, member...)
	return append(out, data[open:]...)
}

type valueSpan struct{ start, end int }

// span finds the bytes of the value at path (object keys, outermost first)
// in a valid JSON document. An empty path is the whole document.
func span(data []byte, path []string) (valueSpan, bool) {
	s := scanner{data: data}
	s.space()
	return s.find(path)
}

type scanner struct {
	data []byte
	i    int
}

func (s *scanner) space() {
	for s.i < len(s.data) && (s.data[s.i] == ' ' || s.data[s.i] == '\t' || s.data[s.i] == '\n' || s.data[s.i] == '\r') {
		s.i++
	}
}

// find returns the span of the value at path, starting at the value under
// the cursor.
func (s *scanner) find(path []string) (valueSpan, bool) {
	start := s.i
	if len(path) == 0 {
		s.skipValue()
		return valueSpan{start, s.i}, true
	}
	if s.i >= len(s.data) || s.data[s.i] != '{' {
		return valueSpan{}, false
	}
	s.i++
	for {
		s.space()
		if s.i >= len(s.data) || s.data[s.i] == '}' {
			return valueSpan{}, false
		}
		keyStart := s.i
		s.skipString()
		var key string
		if json.Unmarshal(s.data[keyStart:s.i], &key) != nil {
			return valueSpan{}, false
		}
		s.space()
		s.i++ // ':'
		s.space()
		if key == path[0] {
			return s.find(path[1:])
		}
		s.skipValue()
		s.space()
		if s.i < len(s.data) && s.data[s.i] == ',' {
			s.i++
		}
	}
}

func (s *scanner) skipString() {
	s.i++ // opening quote
	for s.i < len(s.data) {
		switch s.data[s.i] {
		case '\\':
			s.i += 2
			continue
		case '"':
			s.i++
			return
		}
		s.i++
	}
}

// skipValue moves past one value: a string, an object or array (with
// everything in it), or a literal or number.
func (s *scanner) skipValue() {
	if s.i >= len(s.data) {
		return
	}
	switch s.data[s.i] {
	case '"':
		s.skipString()
	case '{', '[':
		depth := 0
		for s.i < len(s.data) {
			switch s.data[s.i] {
			case '"':
				s.skipString()
				continue
			case '{', '[':
				depth++
			case '}', ']':
				depth--
				if depth == 0 {
					s.i++
					return
				}
			}
			s.i++
		}
	default:
		for s.i < len(s.data) && !bytes.ContainsRune([]byte(",}] \t\r\n"), rune(s.data[s.i])) {
			s.i++
		}
	}
}
