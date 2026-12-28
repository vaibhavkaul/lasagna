package daemon

import (
	"bytes"
	"image/png"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

// Only the user's Save action persists pixels. The transient observations
// delivered over MCP never enter the artifact catalog.
func (s *Server) previewCaptureHandler(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("artifact")
	revision, err := strconv.Atoi(r.URL.Query().Get("revision"))
	if !artifactID.MatchString(id) || err != nil || revision < 0 || r.Header.Get("Content-Type") != "image/png" {
		http.Error(w, "invalid screenshot request", http.StatusBadRequest)
		return
	}
	work, err := s.Store.Get(r.PathValue("id"))
	if err != nil || work.Status == api.StatusCompleted {
		http.NotFound(w, r)
		return
	}
	var name string
	version := "Live"
	if revision == 0 {
		file, _, err := s.liveArtifact(work, newArtifactScope(work), id)
		if err == nil && file.isHTML() {
			if _, _, ok := file.read(false); ok {
				name = file.name
			}
		}
	} else {
		versions, err := s.Store.ArtifactVersions(work.ID, id)
		if err != nil {
			reply(w, 0, nil, err)
			return
		}
		for _, v := range versions {
			if v.Revision == revision {
				name = v.Name
				version = "Version " + strconv.Itoa(revision)
				break
			}
		}
	}
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".html" && ext != ".htm" {
		http.NotFound(w, r)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxControlScreenshot))
	if err != nil {
		http.Error(w, "screenshot too large", http.StatusRequestEntityTooLarge)
		return
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || int64(cfg.Width)*int64(cfg.Height) > 16<<20 {
		http.Error(w, "invalid screenshot", http.StatusBadRequest)
		return
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		http.Error(w, "invalid screenshot", http.StatusBadRequest)
		return
	}
	v, err := s.Store.SaveArtifactVersion(work.ID, store.ArtifactVersion{
		ID: randomHex(16), Name: "preview-" + id + "-" + strconv.Itoa(revision) + ".png",
		Title: name + " · " + version + " · Screenshot", ContentType: "image/png",
		SourceSession: work.AgentSessionID,
	}, data, nil)
	meta := savedArtifact(v)
	meta.SavedOnly = true
	reply(w, http.StatusCreated, meta, err)
}
