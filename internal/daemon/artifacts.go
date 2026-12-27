package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"

	"github.com/vaibhavkaul/lasagna/internal/agents/codex"
	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/attach"
	"github.com/vaibhavkaul/lasagna/internal/chat"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

const maxChatArtifacts = 8

var (
	artifactID = regexp.MustCompile(`^[a-f0-9]{32}$`)
	// The destination of an inline Markdown link or image (including a
	// destination in angle brackets). Network links are discarded below.
	artifactLink = regexp.MustCompile(`\[[^\]\r\n]{0,512}\]\((?:<([^<>\r\n]+)>|([^\s()<>]+))(?:[ \t]+(?:"[^"\r\n]*"|'[^'\r\n]*'))?[ \t]*\)`)
)

// artifactScope limits transcript references to this work's output and
// scratch files, or to the current Codex thread's own image store.
type artifactScope struct {
	workID string
	roots  []artifactRoot
}

type artifactRoot struct {
	dir       string
	imageOnly bool
	reserved  map[string]bool
}

type artifactFile struct {
	id, path, name string
	imageOnly      bool
}

func newArtifactScope(w api.Work) artifactScope {
	scope := artifactScope{workID: w.ID}
	reserved := map[string]bool{"attachments": true}
	for _, name := range lasagnaFiles(w) {
		reserved[strings.ToLower(name)] = true
	}
	for _, repo := range w.Repos {
		if rel, ok := artifactRelative(w.Folder, repo.Worktree); ok {
			first, _, _ := strings.Cut(rel, "/")
			reserved[strings.ToLower(first)] = true
		}
	}
	if w.Folder != "" {
		scope.roots = append(scope.roots, artifactRoot{dir: artifactPath(w.Folder), reserved: reserved})
	}
	if w.Output != "" && artifactPath(w.Output) != artifactPath(w.Folder) {
		scope.roots = append(scope.roots, artifactRoot{dir: artifactPath(w.Output)})
	}
	if w.Agent == "codex" {
		home, _ := os.UserHomeDir()
		if dir := codex.GeneratedImageDir(home, w.AgentSessionID); filepath.IsAbs(dir) {
			scope.roots = append(scope.roots, artifactRoot{dir: artifactPath(dir), imageOnly: true})
		}
	}
	return scope
}

// Darwin exposes these system directories at two absolute paths. Use the
// physical names so the descriptor walk can refuse all symlink components.
func artifactPath(path string) string {
	if runtime.GOOS == "darwin" && (strings.HasPrefix(path, "/var/") || strings.HasPrefix(path, "/tmp/")) {
		return "/private" + path
	}
	return path
}

func artifactRelative(dir, path string) (string, bool) {
	if !filepath.IsAbs(dir) || !filepath.IsAbs(path) {
		return "", false
	}
	rel, err := filepath.Rel(artifactPath(dir), artifactPath(path))
	return rel, err == nil && rel != "." && filepath.IsLocal(rel)
}

func artifactDestination(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host != "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" ||
		u.Fragment != "" || strings.HasPrefix(raw, "//") ||
		(u.Scheme != "" && u.Scheme != "sandbox" && u.Scheme != "file") {
		return ""
	}
	if u.Scheme != "" && !filepath.IsAbs(u.Path) {
		return ""
	}
	return u.Path
}

func (s artifactScope) candidates(path string, visit func(artifactFile) bool) bool {
	if len(path) > 4096 || !utf8.ValidString(path) || strings.ContainsAny(path, "\\:") ||
		strings.IndexFunc(path, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) >= 0 {
		return false
	}
	// Reject traversal before any path normalization, including paths
	// whose dot-dot would otherwise happen to resolve inside this work.
	for part := range strings.SplitSeq(path, "/") {
		if part == ".." {
			return false
		}
	}
	for _, root := range s.roots {
		if !filepath.IsAbs(root.dir) {
			continue
		}
		rel := filepath.Clean(path)
		if filepath.IsAbs(path) {
			var inside bool
			rel, inside = artifactRelative(root.dir, path)
			if !inside {
				continue
			}
		} else if root.imageOnly || rel == "." || !filepath.IsLocal(rel) {
			continue
		}
		first, _, _ := strings.Cut(rel, "/")
		if root.reserved[strings.ToLower(first)] {
			continue
		}
		hidden := false
		for part := range strings.SplitSeq(rel, "/") {
			hidden = hidden || strings.HasPrefix(part, ".")
		}
		name := attach.CleanName(rel)
		if hidden || name == "" {
			continue
		}
		full := filepath.Join(root.dir, rel)
		sum := sha256.Sum256([]byte(s.workID + "\x00" + full))
		file := artifactFile{id: hex.EncodeToString(sum[:16]), path: full, name: name, imageOnly: root.imageOnly}
		if visit(file) {
			return true
		}
	}
	return false
}

func (s artifactScope) file(path, id string) artifactFile {
	var file artifactFile
	s.candidates(path, func(candidate artifactFile) bool {
		if candidate.id != id {
			return false
		}
		file = candidate
		return true
	})
	return file
}

// openArtifact opens each component relative to its already-open directory.
// A link or directory swap cannot redirect the read outside the work.
func openArtifact(path string) (*os.File, int64, error) {
	dir, err := unix.Open("/", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = unix.Close(dir) }()
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for _, part := range parts[:len(parts)-1] {
		fd, err := unix.Openat(dir, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, 0, err
		}
		_ = unix.Close(dir)
		dir = fd
	}
	fd, err := unix.Openat(dir, parts[len(parts)-1], unix.O_RDONLY|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, 0, err
	}
	var stat unix.Stat_t
	err = unix.Fstat(fd, &stat)
	if err != nil || stat.Mode&unix.S_IFMT != unix.S_IFREG || stat.Nlink != 1 || stat.Size > attach.MaxSize {
		_ = unix.Close(fd)
		return nil, 0, os.ErrNotExist
	}
	return os.NewFile(uintptr(fd), "artifact"), stat.Size, nil
}

func (f artifactFile) read(bytes bool) (api.ChatArtifact, []byte, bool) {
	handle, size, err := openArtifact(f.path)
	if err != nil {
		return api.ChatArtifact{}, nil, false
	}
	defer handle.Close()
	limit := int64(512) // http.DetectContentType only needs this prefix
	if bytes {
		limit = attach.MaxSize + 1
	}
	data, err := io.ReadAll(io.LimitReader(handle, limit))
	if err != nil || len(data) > attach.MaxSize {
		return api.ChatArtifact{}, nil, false
	}
	ct := attach.ContentType(data)
	if f.imageOnly && ct == "application/octet-stream" {
		return api.ChatArtifact{}, nil, false
	}
	if bytes {
		size = int64(len(data))
	}
	return api.ChatArtifact{ID: f.id, Name: f.name, ContentType: ct, Size: size}, data, true
}

func visitArtifactLinks(markdown string, visit func(string) bool) {
	var fence byte
	for line := range strings.SplitSeq(markdown, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			if fence == 0 {
				fence = line[0]
			} else if fence == line[0] {
				fence = 0
			}
			continue
		}
		if fence != 0 {
			continue
		}
		for _, m := range artifactLink.FindAllStringSubmatch(line, -1) {
			target := m[1]
			if target == "" {
				target = m[2]
			}
			if dest := artifactDestination(target); dest != "" && visit(dest) {
				return
			}
		}
	}
}

func (s artifactScope) list(markdown, resultPath string) []api.ChatArtifact {
	var artifacts []api.ChatArtifact
	seen := make(map[string]bool)
	add := func(path string) bool {
		s.candidates(path, func(file artifactFile) bool {
			if !seen[file.id] {
				seen[file.id] = true
				if meta, _, ok := file.read(false); ok {
					artifacts = append(artifacts, meta)
					return true
				}
			}
			return false
		})
		return len(artifacts) >= maxChatArtifacts
	}
	if resultPath != "" {
		add(resultPath)
	}
	if markdown != "" {
		visitArtifactLinks(markdown, add)
	}
	return artifacts
}

func (s *Server) chatArtifacts(w api.Work, items []api.ChatItem) []api.ChatItem {
	scope := newArtifactScope(w)
	// A presentation's MCP response identifies the exact revision for
	// this turn. Trust only the work's stored metadata, never transcript
	// fields for the path, type or size. Load the bounded list at most once.
	versions := sync.OnceValue(func() []store.ArtifactVersion {
		vs, _ := s.Store.WorkArtifactVersions(w.ID)
		return vs
	})
	var enriched []api.ChatItem
	for i, item := range items {
		if item.Kind == api.ChatAssistant && strings.Contains(item.Markdown, "](") {
			item.Artifacts = scope.list(item.Markdown, "")
		}
		var calls []api.ChatCall
		for j, call := range item.Calls {
			// Surface successful presentations beside the tool group, even
			// when the group is collapsed or the reply has not arrived yet.
			if in := call.Presentation; in != nil && call.OK && !call.Running && len(item.Artifacts) < maxChatArtifacts {
				if ref := call.PresentedVersion; ref != nil && in.URL == "" {
					if scope.file(strings.TrimSpace(in.Path), ref.ID).id != "" {
						for _, v := range versions() {
							if v.ID == ref.ID && v.Revision == ref.Revision {
								item.Artifacts = append(item.Artifacts, savedArtifact(v))
								break
							}
						}
					}
				} else if meta, _, err := scope.presentation(*in); err == nil {
					item.Artifacts = append(item.Artifacts, meta)
				}
			}
			if call.ArtifactPath == "" {
				continue
			}
			if artifacts := scope.list("", call.ArtifactPath); len(artifacts) != 0 {
				if calls == nil {
					calls = slices.Clone(item.Calls)
				}
				calls[j].Artifacts = artifacts
			}
		}
		if calls != nil {
			item.Calls = calls
		}
		if item.Artifacts != nil || calls != nil {
			if enriched == nil {
				enriched = slices.Clone(items)
			}
			enriched[i] = chat.Capped(item)
		}
	}
	if enriched != nil {
		return enriched
	}
	return items
}

// In addition to explicit presentations, only look up files referenced in
// this work's transcript. Never turn the index into a directory listing.
func visitArtifactPaths(items []api.ChatItem, visit func(string) bool) {
	for i := len(items) - 1; i >= 0; i-- {
		item := items[i]
		for _, call := range item.Calls {
			if in := call.Presentation; in != nil && call.OK && !call.Running && in.URL == "" && in.Path != "" && visit(strings.TrimSpace(in.Path)) {
				return
			}
			if call.ArtifactPath != "" && visit(call.ArtifactPath) {
				return
			}
		}
		if item.Kind == api.ChatAssistant && strings.Contains(item.Markdown, "](") {
			stop := false
			visitArtifactLinks(item.Markdown, func(path string) bool {
				stop = visit(path)
				return stop
			})
			if stop {
				return
			}
		}
	}
}

type artifactIndex struct {
	Artifacts []api.ChatArtifact `json:"artifacts"`
	Truncated bool               `json:"truncated"`
}

func (s artifactScope) index(items []api.ChatItem, presented []store.PresentedArtifact, saved []store.ArtifactVersion) artifactIndex {
	result := artifactIndex{Artifacts: []api.ChatArtifact{}}
	// Bound both successful results and file lookups (including broken links).
	readable := make(map[string]bool)
	latest := make(map[string]store.ArtifactVersion, len(saved))
	for _, version := range saved {
		latest[version.ID] = version
	}
	offer := func(path, id, title string) {
		var meta api.ChatArtifact
		version, saved := latest[id]
		if file := s.file(path, id); file.id != "" {
			var ok bool
			meta, _, ok = file.read(false)
			readable[id] = ok
		}
		if meta.ID == "" {
			if !saved {
				return
			}
			meta = savedArtifact(version)
			meta.SavedOnly = true
		}
		meta.Title = title
		if saved {
			setArtifactVersion(&meta, version)
			delete(latest, id)
		}
		result.Artifacts = append(result.Artifacts, meta)
	}
	for _, entry := range presented {
		if entry.URL != "" {
			if meta, ok := artifactURL(s.workID, entry.URL, entry.Title); ok && meta.ID == entry.ID {
				result.Artifacts = append(result.Artifacts, meta)
			}
			continue
		}
		offer(entry.Path, entry.ID, entry.Title)
	}
	for _, version := range saved {
		if _, pending := latest[version.ID]; pending {
			offer(version.Path, version.ID, version.Title)
		}
	}
	visitArtifactPaths(items, func(path string) bool {
		s.candidates(path, func(file artifactFile) bool {
			if ok, seen := readable[file.id]; seen {
				return ok
			}
			if len(readable) >= 512 {
				result.Truncated = true
				return true
			}
			meta, _, ok := file.read(false)
			readable[file.id] = ok
			if ok {
				if len(result.Artifacts) >= 100 {
					result.Truncated = true
				} else {
					result.Artifacts = append(result.Artifacts, meta)
				}
			}
			return ok
		})
		return result.Truncated
	})
	return result
}

func (s *Server) artifactListHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	work, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	presented, err := s.Store.PresentedArtifacts(work.ID)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	saved, err := s.Store.LatestArtifactVersions(work.ID)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	items, err := s.artifactChat(work)
	if err != nil && len(presented) == 0 && len(saved) == 0 {
		http.NotFound(w, r)
		return
	}
	reply(w, http.StatusOK, newArtifactScope(work).index(items, presented, saved), nil)
}

func (s *Server) artifactFileHandler(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("artifact")
	if !artifactID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	work, err := s.Store.Get(r.PathValue("id"))
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	scope := newArtifactScope(work)
	file, _, err := s.liveArtifact(work, scope, id)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	meta, data, ok := file.read(true)
	if !ok {
		http.NotFound(w, r)
		return
	}
	// A separate route makes an old daemon fail closed. Even the sanitized
	// document is only served as a download on the authenticated origin.
	if strings.HasSuffix(r.URL.Path, "/static") {
		if !file.isHTML() || len(data) > maxArtifactHTMLInput || !utf8.Valid(data) {
			http.Error(w, "Static preview unavailable", http.StatusUnsupportedMediaType)
			return
		}
		preview, err := renderArtifactHTML(scope, file, data)
		if err != nil {
			http.Error(w, "Could not prepare static preview", http.StatusUnprocessableEntity)
			return
		}
		serveArtifact(w, meta.Name, preview, true)
		return
	}
	serveArtifact(w, meta.Name, data, r.URL.Query().Get("download") == "1")
}

// liveArtifact locates an authorized file. Every returned path still has to
// pass the descriptor-based read before serving or saving bytes.
func (s *Server) liveArtifact(work api.Work, scope artifactScope, id string) (artifactFile, string, error) {
	presented, err := s.Store.PresentedArtifacts(work.ID)
	if err != nil {
		return artifactFile{}, "", err
	}
	for _, entry := range presented {
		if entry.ID == id && entry.Path != "" {
			if file := scope.file(entry.Path, id); file.id != "" {
				return file, entry.Title, nil
			}
		}
	}
	versions, err := s.Store.ArtifactVersions(work.ID, id)
	if err != nil {
		return artifactFile{}, "", err
	}
	if len(versions) > 0 {
		latest := versions[0]
		if file := scope.file(latest.Path, id); file.id != "" {
			return file, latest.Title, nil
		}
	}
	var file artifactFile
	if items, err := s.artifactChat(work); err == nil {
		visitArtifactPaths(items, func(path string) bool {
			file = scope.file(path, id)
			return file.id != ""
		})
	}
	if file.id == "" {
		return file, "", errArtifactSource
	}
	return file, "", nil
}

func (s *Server) artifactChat(w api.Work) ([]api.ChatItem, error) {
	if hasNativeChat(w.Agent) {
		l := s.chatLog(w.ID)
		l.mu.Lock()
		defer l.mu.Unlock()
		if l.native == nil {
			l.native = &nativeLog{}
		}
		if err := s.readNative(w, l); err != nil {
			return nil, err
		}
		return slices.Clone(l.native.items), nil
	}
	if terminalAgent(w.Agent) {
		return nil, nil
	}
	changed, all, fresh, err := s.readChat(w)
	if err == nil && len(changed) > 0 && !fresh {
		s.emit(api.Event{Type: "chat", ID: w.ID, Items: s.chatArtifacts(w, s.markRoutes(w.ID, changed))})
	}
	return all, err
}

func serveArtifact(w http.ResponseWriter, name string, data []byte, download bool) {
	h := w.Header()
	ct := attach.ContentType(data)
	h.Set("Content-Type", ct)
	h.Set("Content-Length", strconv.Itoa(len(data)))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "private, no-store")
	name = strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, name)
	name = attach.CleanName(name)
	if name == "" {
		name = "artifact"
	}
	disposition := "attachment"
	if !download && strings.HasPrefix(ct, "image/") {
		disposition = "inline"
	}
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": name}))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
