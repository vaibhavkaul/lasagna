package daemon

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"io"
	"net/http"
	"runtime"
	"strings"
	"unicode"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

const (
	maxControlScreenshot = 4 << 20
	maxControlDimension  = 16384
	maxControlText       = 4096
)

func decodeControl(w http.ResponseWriter, r *http.Request, limit int64, dest any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	if d.Decode(dest) != nil || !errors.Is(d.Decode(new(json.RawMessage)), io.EOF) {
		http.Error(w, "Invalid preview control request.", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) controlOpenHandler(w http.ResponseWriter, r *http.Request) {
	if runtime.GOOS != "darwin" {
		reply(w, 0, nil, errControlSession)
		return
	}
	var req api.ControlOpen
	if !decodeControl(w, r, 4096, &req) {
		return
	}
	if (req.Kind != "browser" && req.Kind != "desktop") ||
		len(req.Target) > 512 || strings.TrimSpace(req.Target) == "" || strings.ContainsFunc(req.Target, unicode.IsControl) {
		reply(w, 0, nil, badRequest("Select a local browser or desktop test window."))
		return
	}
	// The Mac app binds this opaque selection to the new grant and carries
	// out authorized steps within it. Target and kind are never sent to a lead.
	grant, err := s.openControl(r.Context(), r.PathValue("id"))
	reply(w, http.StatusOK, grant, err)
}

func (s *Server) controlPollHandler(w http.ResponseWriter, r *http.Request) {
	var req api.ControlGrant
	if !decodeControl(w, r, 1024, &req) {
		return
	}
	result, err := s.pollControl(r.Context(), r.PathValue("id"), req.Grant)
	reply(w, http.StatusOK, result, err)
}

func (s *Server) controlResultHandler(w http.ResponseWriter, r *http.Request) {
	var req api.ControlResult
	maxBody := int64(base64.StdEncoding.EncodedLen(maxControlScreenshot) + (128 << 10))
	if !decodeControl(w, r, maxBody, &req) {
		return
	}
	if err := validateControlObservation(req.ControlObservation); err != nil {
		reply(w, 0, nil, err)
		return
	}
	err := s.resultControl(r.Context(), r.PathValue("id"), req)
	reply(w, http.StatusOK, struct{}{}, err)
}

func (s *Server) controlCloseHandler(w http.ResponseWriter, r *http.Request) {
	var req api.ControlGrant
	if !decodeControl(w, r, 1024, &req) {
		return
	}
	err := s.closeControl(r.PathValue("id"), req.Grant)
	reply(w, http.StatusOK, struct{}{}, err)
}

func (s *Server) controlStepHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	launch := r.Header.Get(api.ControlLaunchHeader)
	if runtime.GOOS != "darwin" || isRemote(r.PathValue("id")) || launch == "" {
		reply(w, 0, nil, errControlSession)
		return
	}
	var req api.ControlAction
	if !decodeControl(w, r, 32<<10, &req) {
		return
	}
	if err := validateControlAction(req); err != nil {
		reply(w, 0, nil, err)
		return
	}
	id, ctx := r.PathValue("id"), r.Context()
	p, err := s.beginControlStep(ctx, id, launch, req)
	if err != nil {
		reply(w, 0, nil, err)
		return
	}
	result, err := s.waitControlStep(ctx, id, p)
	if ctx.Err() == nil {
		reply(w, http.StatusOK, result, err)
	}
}

func validateControlAction(a api.ControlAction) error {
	hasPoint := a.X != nil && a.Y != nil
	if (a.X != nil || a.Y != nil) && (!hasPoint ||
		*a.X < 0 || *a.X >= maxControlDimension || *a.Y < 0 || *a.Y >= maxControlDimension) {
		return badRequest("Use a pair of nonnegative viewport coordinates.")
	}
	switch a.Action {
	case "observe":
		if !hasPoint && a.Text == nil && a.Delta == nil {
			return nil
		}
	case "click":
		if hasPoint && a.Text == nil && a.Delta == nil {
			return nil
		}
	case "type":
		if hasPoint && a.Text != nil && a.Delta == nil && len(*a.Text) <= maxControlText &&
			!strings.ContainsFunc(*a.Text, unicode.IsControl) {
			return nil
		}
	case "scroll":
		if a.Text == nil && a.Delta != nil && *a.Delta != 0 && *a.Delta >= -maxControlDimension && *a.Delta <= maxControlDimension {
			return nil
		}
	}
	return badRequest("Use observe, click with x and y, type with x and y and single-line text, or scroll with a nonzero delta.")
}

func validateControlObservation(out api.ControlObservation) error {
	if strings.TrimSpace(out.Message) == "" || len(out.Message) > maxControlText || len(out.Targets) > 128 ||
		out.Width < 0 || out.Height < 0 || out.Width > maxControlDimension || out.Height > maxControlDimension ||
		(out.Width == 0) != (out.Height == 0) {
		return badRequest("Invalid preview observation.")
	}
	for _, target := range out.Targets {
		if strings.TrimSpace(target.Label) == "" || len(target.Label) > 512 ||
			target.X < 0 || target.Y < 0 || target.X >= out.Width || target.Y >= out.Height {
			return badRequest("Invalid preview observation target.")
		}
	}
	if len(out.Screenshot) != 0 {
		if len(out.Screenshot) > maxControlScreenshot {
			return badRequest("The preview screenshot is too large.")
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(out.Screenshot))
		if err != nil || cfg.Width > maxControlDimension || cfg.Height > maxControlDimension ||
			int64(cfg.Width)*int64(cfg.Height) > 16<<20 {
			return badRequest("Invalid preview screenshot.")
		}
	}
	return nil
}
