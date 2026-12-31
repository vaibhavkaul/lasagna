package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/attach"
)

// A project's verifier runs on the project's machine, while its plan and
// how its phases went stay on the main. What the verifier reads and says of
// the project goes to the main as the "project.verify" request, its
// pictures with it.

// maxPictures is how much a phase's pictures may hold together, to fit in
// one message to the main (nodeReadLimit, as base64).
const maxPictures = 40 << 20

// verifiedPictures is the folder, in the project's own, where the pictures
// of every run are kept, each under a name made from what it holds.
const verifiedPictures = "verifier-pictures"

// onMain serves a verifier's call about its project: here, or on the main
// when the project is there.
func (s *Server) onMain(what string, here http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if s.Store == nil || s.config().Remote.Main == "" || s.verifies(id) != id || !s.Store.IsVerifier(id) {
			here(w, r)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		ask := api.VerifyAsk{ID: id, What: what}
		if len(body) > 0 {
			ask.Body = body
		}
		if what == "tested" {
			if ask.Body, ask.Pictures, err = s.withPictures(id, body); err != nil {
				reply(w, 0, nil, err)
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), moveTimeout)
		defer cancel()
		raw, err := s.askMain(ctx, "project.verify", ask)
		if err != nil {
			reply(w, 0, nil, badRequest(err.Error()))
			return
		}
		writeJSON(w, http.StatusOK, raw)
	}
}

// withPictures is a PhaseTested with the pictures it names, read from the
// verifier's folder.
func (s *Server) withPictures(id string, body []byte) (json.RawMessage, map[string][]byte, error) {
	var req api.PhaseTested
	if err := json.Unmarshal(body, &req); err != nil {
		return nil, nil, badRequest(err.Error())
	}
	w, err := s.Store.Get(id)
	if err != nil {
		return nil, nil, err
	}
	pictures, total := map[string][]byte{}, 0
	for i := range req.Results {
		r := &req.Results[i]
		if r.Proof, err = proof(w.Folder, r.Proof); err != nil {
			return nil, nil, err
		}
		for _, path := range r.Proof {
			if _, ok := pictures[path]; ok {
				continue
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, nil, err
			}
			if total += len(data); total > maxPictures {
				return nil, nil, badRequest("the pictures are over 40 MB together: save smaller ones")
			}
			pictures[path] = data
		}
	}
	out, err := json.Marshal(req)
	return out, pictures, err
}

// nodeVerifies is a call of a verifier on a joined machine, on the main. It
// reaches only the project that work verifies.
func (s *Server) nodeVerifies(n api.Node, body json.RawMessage) (api.Project, error) {
	var ask api.VerifyAsk
	if err := json.Unmarshal(body, &ask); err != nil {
		return api.Project{}, err
	}
	id := RemoteID(n.Name, ask.ID)
	lead := s.verifies(id)
	if ask.ID == "" || isRemote(ask.ID) || lead == id {
		return api.Project{}, errors.New("this task doesn't verify a project")
	}
	switch ask.What {
	case "project":
		return s.projectFor(id), nil
	case "trial":
		return askedOf(ask, func(req api.SetTrial) (api.Project, error) { return s.SetTrial(id, req) })
	case "checks":
		return askedOf(ask, func(req api.SetPhaseChecks) (api.Project, error) { return s.SetPhaseChecks(id, req) })
	case "message":
		return askedOf(ask, func(req api.MessageSubtask) (api.Project, error) { return s.MessageSubtask(id, req) })
	case "tested":
		return askedOf(ask, func(req api.PhaseTested) (api.Project, error) {
			if err := s.keepPictures(lead, &req, ask.Pictures); err != nil {
				return api.Project{}, err
			}
			return s.PhaseTested(id, req)
		})
	}
	return api.Project{}, errors.New("unknown call " + ask.What)
}

func askedOf[T any](ask api.VerifyAsk, do func(T) (api.Project, error)) (api.Project, error) {
	var req T
	if err := json.Unmarshal(ask.Body, &req); err != nil {
		return api.Project{}, err
	}
	return do(req)
}

// keepPictures saves the pictures a verifier elsewhere sent in the
// project's folder, and names them there. The names are this machine's own.
func (s *Server) keepPictures(lead string, req *api.PhaseTested, pictures map[string][]byte) error {
	w, err := s.Store.Get(lead)
	if err != nil {
		return err
	}
	for i := range req.Results {
		r := &req.Results[i]
		for j, path := range r.Proof {
			data, ok := pictures[path]
			ext, image := attach.Sniff(data)
			if !ok || !image || ext == ".pdf" {
				return badRequestf("%s isn't a picture", filepath.Base(strings.ReplaceAll(path, "\\", "/")))
			}
			if r.Proof[j], err = keepPicture(w.Folder, data, path, ext); err != nil {
				return err
			}
		}
	}
	return nil
}
