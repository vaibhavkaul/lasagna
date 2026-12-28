package daemon

import (
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/chat"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// Never load agent-supplied URLs here. Loopback links go through the work
// listener ownership check when the user opens them in the Mac app.
func artifactURL(workID, raw, title string) (api.ChatArtifact, bool) {
	if strings.ContainsAny(raw, "?#") {
		return api.ChatArtifact{}, false
	}
	u, _ := chat.LocalPreviewURL(raw)
	if u == nil {
		links := chat.ActivityLinks(raw)
		if len(links) != 1 {
			return api.ChatArtifact{}, false
		}
		u, _ = url.Parse(links[0])
	}
	if u == nil {
		return api.ChatArtifact{}, false
	}
	sum := sha256.Sum256([]byte(workID + "\x00url\x00" + u.String()))
	return api.ChatArtifact{ID: hex.EncodeToString(sum[:16]), Title: title, Name: u.Host, URL: u.String(), ContentType: "text/uri-list"}, true
}

func (s *Server) PresentArtifact(id string, req api.PresentArtifact) (api.ChatArtifact, error) {
	var meta api.ChatArtifact
	work, err := s.Store.Get(id)
	if err != nil {
		return meta, err
	}
	if work.Status == api.StatusCompleted {
		return meta, conflict("work is complete")
	}
	scope := newArtifactScope(work)
	meta, file, err := scope.presentation(req)
	if err != nil {
		return meta, err
	}
	if err := s.Store.PresentArtifact(work.ID, store.PresentedArtifact{ID: meta.ID, Path: file.path, URL: meta.URL, Title: meta.Title}); err != nil {
		return meta, err
	}
	if file.id != "" {
		saved, err := s.captureArtifactVersion(work, scope, file, meta.Title)
		if err == nil {
			return saved, nil
		}
		log.Printf("work %s: saving artifact %s: %v", work.ID, file.id, err)
		meta.SaveError = "Could not save a version of the live file."
	}
	return meta, nil
}

// Apply identical validation to live requests and replayed tool inputs.
func (s artifactScope) presentation(req api.PresentArtifact) (api.ChatArtifact, artifactFile, error) {
	var meta api.ChatArtifact
	var source artifactFile
	path, raw, title := strings.TrimSpace(req.Path), strings.TrimSpace(req.URL), strings.TrimSpace(req.Title)
	if (path == "") == (raw == "") {
		return meta, source, badRequest("provide exactly one file path or URL")
	}
	if len(title) > 256 || strings.IndexFunc(title, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) >= 0 {
		return meta, source, badRequest("use a short, single-line title")
	}
	if raw != "" {
		var ok bool
		meta, ok = artifactURL(s.workID, raw, title)
		if !ok {
			return meta, source, badRequest("use a public web link or local HTTP preview with a port, without credentials, query or fragment")
		}
	} else {
		ok := s.candidates(path, func(file artifactFile) bool {
			found, _, ok := file.read(false)
			if !ok {
				return false
			}
			meta, source = found, file
			meta.Title = title
			return true
		})
		if !ok {
			return meta, source, badRequest("use an existing file in this work or its output folder, up to 20 MB")
		}
	}
	return meta, source, nil
}

func (s *Server) presentArtifactHandler(w http.ResponseWriter, r *http.Request) {
	var req api.PresentArtifact
	if !decode(w, r, &req) {
		return
	}
	file, err := s.PresentArtifact(r.PathValue("id"), req)
	reply(w, http.StatusOK, file, err)
}
