package daemon

import (
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
	"github.com/vaibhavkaul/lasagna/internal/voice"
)

// Voice is the machine's speech-to-text (package voice): the daemon owns
// it so every UI shares one setup and one warm whisper-server. Changes go
// out as "voice" events.

var voices sync.Map // *Server -> *voice.Manager

// maxAudio caps a transcription's audio: a few minutes of 16 kHz WAV.
const maxAudio = 25 << 20

func (s *Server) voice() *voice.Manager {
	if m, ok := voices.Load(s); ok {
		return m.(*voice.Manager)
	}
	m := &voice.Manager{
		Dir:    filepath.Join(s.StateDir, "voice"),
		Engine: func() string { return s.config().Voice.Engine },
		Chosen: func() string { return s.config().Voice.Model },
		SetChosen: func(name string) error {
			return s.updateConfig(true, func(cfg *setup.Config) error {
				cfg.Voice.Model = name
				return nil
			})
		},
		Changed: func(v api.Voice) { s.emit(api.Event{Type: "voice", Voice: &v}) },
		Idle:    func() time.Duration { return time.Duration(s.config().Voice.IdleMinutes) * time.Minute },
	}
	got, _ := voices.LoadOrStore(s, m)
	return got.(*voice.Manager)
}

// StartVoice stops a whisper-server an earlier daemon left running and,
// when voice is set up, loads the chosen model in the background.
func (s *Server) StartVoice() {
	s.voice().StopStale()
	s.voice().Warm()
}

func (s *Server) voiceRoutes(mux *http.ServeMux, guard func(http.HandlerFunc) http.HandlerFunc) {
	mux.HandleFunc("GET /voice", guard(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, s.voice().Status())
	}))
	mux.HandleFunc("POST /voice/setup", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.VoiceChoice
		if !decode(w, r, &req) {
			return
		}
		if req.Model == "" {
			req.Model = voice.DefaultModel
		}
		err := s.voice().Setup(req.Model)
		reply(w, http.StatusOK, s.voice().Status(), voiceErr(err))
	}))
	// A mic opened: load the model while the person talks.
	mux.HandleFunc("POST /voice/warm", guard(func(w http.ResponseWriter, r *http.Request) {
		s.voice().Warm()
		reply(w, http.StatusAccepted, nil, nil)
	}))
	mux.HandleFunc("PUT /voice/model", guard(func(w http.ResponseWriter, r *http.Request) {
		var req api.VoiceChoice
		if !decode(w, r, &req) {
			return
		}
		err := s.voice().Choose(req.Model)
		reply(w, http.StatusOK, s.voice().Status(), voiceErr(err))
	}))
	mux.HandleFunc("DELETE /voice/models/{name}", guard(func(w http.ResponseWriter, r *http.Request) {
		err := s.voice().Remove(r.PathValue("name"))
		reply(w, http.StatusOK, s.voice().Status(), voiceErr(err))
	}))
	mux.HandleFunc("POST /voice/transcribe", guard(func(w http.ResponseWriter, r *http.Request) {
		audio, err := io.ReadAll(io.LimitReader(r.Body, maxAudio+1))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if len(audio) > maxAudio {
			http.Error(w, "the recording is too long", http.StatusRequestEntityTooLarge)
			return
		}
		start := time.Now()
		text, err := s.voice().Transcribe(r.Context(), audio, s.voicePrompt(r.URL.Query().Get("work")))
		reply(w, http.StatusOK, api.Transcript{Text: text, TookMS: time.Since(start).Milliseconds()}, voiceErr(err))
	}))
}

// voicePrompt is Whisper's prompt for a work: the words it's likely to
// hear, from the work's summary, repos, branches and area.
func (s *Server) voicePrompt(id string) string {
	if id == "" {
		return ""
	}
	wk, err := s.Store.Get(id)
	if err != nil {
		return ""
	}
	words := []string{wk.Summary}
	for _, r := range wk.Repos {
		words = append(words, r.Name, r.Branch)
	}
	areas := s.Areas()
	if p, ok := areas.Places[id]; ok {
		for _, a := range areas.Areas {
			if a.ID == p.Area {
				words = append(words, a.Name)
			}
		}
	}
	return voice.Prompt(words...)
}

// voiceErr gives voice's errors their status.
func voiceErr(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, voice.ErrUnknownModel), errors.Is(err, voice.ErrBadAudio):
		return &statusErr{http.StatusBadRequest, err}
	case errors.Is(err, voice.ErrBusy), errors.Is(err, voice.ErrNotSetUp):
		return &statusErr{http.StatusConflict, err}
	}
	return err
}
