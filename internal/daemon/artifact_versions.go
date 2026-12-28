package daemon

import (
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

var errArtifactSource = &statusErr{http.StatusNotFound, errors.New("artifact file unavailable")}

func (f artifactFile) isHTML() bool {
	ext := strings.ToLower(filepath.Ext(f.name))
	return !f.imageOnly && (ext == ".html" || ext == ".htm")
}

func setArtifactVersion(meta *api.ChatArtifact, version store.ArtifactVersion) {
	meta.Revision = version.Revision
	meta.SavedAt = version.SavedAt
	meta.SourceSession = version.SourceSession
}

func savedArtifact(version store.ArtifactVersion) api.ChatArtifact {
	meta := api.ChatArtifact{ID: version.ID, Title: version.Title, Name: version.Name, ContentType: version.ContentType, Size: version.Size}
	setArtifactVersion(&meta, version)
	return meta
}

func (s *Server) captureArtifactVersion(work api.Work, scope artifactScope, file artifactFile, title string) (api.ChatArtifact, error) {
	meta, data, ok := file.read(true)
	if !ok {
		return meta, errArtifactSource
	}
	var preview []byte
	if file.isHTML() {
		var err error
		preview, err = renderArtifactHTML(scope, file, data)
		if err != nil {
			return meta, &statusErr{http.StatusUnprocessableEntity, err}
		}
	}
	version, err := s.Store.SaveArtifactVersion(work.ID, store.ArtifactVersion{
		ID: meta.ID, Path: file.path, Name: meta.Name, Title: title, ContentType: meta.ContentType, SourceSession: work.AgentSessionID,
	}, data, preview)
	if err != nil {
		return meta, err
	}
	meta.Title = title
	setArtifactVersion(&meta, version)
	return meta, nil
}

func (s *Server) artifactVersionsHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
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
	versions, err := s.Store.ArtifactVersions(work.ID, id)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result := make([]api.ChatArtifact, 0, len(versions))
	if len(versions) > 0 {
		file := newArtifactScope(work).file(versions[0].Path, id)
		live := false
		if file.id != "" {
			_, _, live = file.read(false)
		}
		for _, version := range versions {
			meta := savedArtifact(version)
			meta.SavedOnly = !live
			result = append(result, meta)
		}
	}
	reply(w, http.StatusOK, struct {
		Versions []api.ChatArtifact `json:"versions"`
	}{result}, nil)
}

func artifactRevision(r *http.Request) (string, int, bool) {
	id, raw := r.PathValue("artifact"), r.PathValue("revision")
	revision, err := strconv.Atoi(raw)
	return id, revision, artifactID.MatchString(id) && err == nil && revision > 0 && strconv.Itoa(revision) == raw
}

func (s *Server) artifactVersionHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, revision, ok := artifactRevision(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	static := strings.HasSuffix(r.URL.Path, "/static")
	name, data, err := s.Store.ArtifactVersionBytes(r.PathValue("id"), id, revision, static)
	if errors.Is(err, store.ErrNoArtifactVersion) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	if static && data == nil {
		http.Error(w, "Static preview unavailable", http.StatusUnsupportedMediaType)
		return
	}
	serveArtifact(w, name, data, static || r.URL.Query().Get("download") == "1")
}

func (s *Server) saveArtifactVersionHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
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
	file, title, err := s.liveArtifact(work, scope, id)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	meta, err := s.captureArtifactVersion(work, scope, file, title)
	reply(w, http.StatusOK, meta, err)
}

func (s *Server) deleteArtifactVersionHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, revision, ok := artifactRevision(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	err := s.Store.DeleteArtifactVersion(r.PathValue("id"), id, revision)
	if errors.Is(err, store.ErrNoArtifactVersion) {
		http.NotFound(w, r)
		return
	}
	reply(w, http.StatusNoContent, nil, err)
}
