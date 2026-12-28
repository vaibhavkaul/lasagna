package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/store"
)

const (
	controlTestWork   = "test-work"
	controlTestLaunch = "active-launch"
)

func controlTestServer(t *testing.T) *Server {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Store: db, Token: "mac-token", StateDir: t.TempDir()}
	t.Cleanup(func() {
		s.control.revoke(controlTestWork)
		db.Close()
	})
	if _, err := db.Insert(api.Work{ID: controlTestWork, Agent: "claude", AgentSessionID: "current-conversation",
		Session: controlTestWork, Status: api.StatusIdle}); err != nil {
		t.Fatal(err)
	}
	if err := db.BeginAgentLaunch(controlTestWork, controlTestLaunch); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestControlGrantScopesAndDeliversOneStep(t *testing.T) {
	s := controlTestServer(t)
	ctx := t.Context()
	const id = controlTestWork
	open, err := s.openControl(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.pollControl(ctx, "other-work", open.Grant); !errors.Is(err, errControlClosed) {
		t.Fatalf("wrong work poll error = %v", err)
	}
	action := api.ControlAction{Action: "observe"}
	if _, err := s.beginControlStep(ctx, id, "old-launch", action); !errors.Is(err, errControlSession) {
		t.Fatalf("wrong launch error = %v", err)
	}
	p, err := s.beginControlStep(ctx, id, controlTestLaunch, action)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.beginControlStep(ctx, id, controlTestLaunch, action); errStatus(err) != http.StatusConflict {
		t.Fatalf("concurrent step error = %v", err)
	}
	poll, err := s.pollControl(ctx, id, open.Grant)
	if err != nil || poll.Step == nil || poll.Step.ID != p.step.ID || poll.Step.Action != "observe" {
		t.Fatalf("poll = %+v, %v", poll.Step, err)
	}
	result := api.ControlResult{ControlGrant: open, ID: "wrong-step",
		ControlObservation: api.ControlObservation{ControlView: api.ControlView{Message: "Observed"}}}
	if err := s.resultControl(ctx, id, result); errStatus(err) != http.StatusConflict {
		t.Fatalf("stale step result error = %v", err)
	}
	result.ID = p.step.ID
	if err := s.resultControl(ctx, id, result); err != nil {
		t.Fatal(err)
	}
	got, err := s.waitControlStep(ctx, id, p)
	if err != nil || got.Message != "Observed" {
		t.Fatalf("answer = %+v, %v", got, err)
	}
	if err := s.resultControl(ctx, id, result); errStatus(err) != http.StatusConflict {
		t.Fatalf("replayed result error = %v", err)
	}
	if err := s.closeControl(id, open.Grant); err != nil {
		t.Fatal(err)
	}
	if _, err := s.beginControlStep(ctx, id, controlTestLaunch, action); !errors.Is(err, errControlClosed) {
		t.Fatalf("closed grant error = %v", err)
	}
}

func TestControlRevokesPendingSteps(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		apply func(*testing.T, *Server, api.ControlGrant, *pendingControlStep)
		want  error
	}{
		{"closed", func(t *testing.T, s *Server, g api.ControlGrant, _ *pendingControlStep) {
			if err := s.closeControl(controlTestWork, g.Grant); err != nil {
				t.Fatal(err)
			}
		}, errControlClosed},
		{"replaced", func(t *testing.T, s *Server, _ api.ControlGrant, _ *pendingControlStep) {
			if _, err := s.openControl(t.Context(), controlTestWork); err != nil {
				t.Fatal(err)
			}
		}, errControlClosed},
		{"stale heartbeat", func(_ *testing.T, s *Server, _ api.ControlGrant, _ *pendingControlStep) {
			s.control.mu.Lock()
			g := s.control.grants[controlTestWork]
			g.heartbeat = time.Now().Add(-controlHeartbeat)
			s.control.mu.Unlock()
			s.control.expire(controlTestWork, g)
		}, errControlClosed},
		{"expired grant", func(t *testing.T, s *Server, g api.ControlGrant, _ *pendingControlStep) {
			s.control.mu.Lock()
			s.control.grants[controlTestWork].expires = time.Now()
			s.control.mu.Unlock()
			if _, err := s.pollControl(t.Context(), controlTestWork, g.Grant); !errors.Is(err, errControlClosed) {
				t.Fatalf("expired grant poll error = %v", err)
			}
		}, errControlClosed},
		{"timeout", func(_ *testing.T, _ *Server, _ api.ControlGrant, p *pendingControlStep) {
			p.deadline = time.Now()
		}, errControlTimeout},
		{"new launch", func(t *testing.T, s *Server, g api.ControlGrant, _ *pendingControlStep) {
			if err := s.Store.BeginAgentLaunch(controlTestWork, "new-launch"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.pollControl(t.Context(), controlTestWork, g.Grant); !errors.Is(err, errControlSession) {
				t.Fatalf("replaced session poll error = %v", err)
			}
		}, errControlSession},
		{"new conversation", func(t *testing.T, s *Server, g api.ControlGrant, _ *pendingControlStep) {
			if changed, err := s.Store.RecordLead(controlTestWork, "claude", controlTestLaunch, "new-conversation", true); !changed || err != nil {
				t.Fatalf("record lead = %t, %v", changed, err)
			}
			if _, err := s.pollControl(t.Context(), controlTestWork, g.Grant); !errors.Is(err, errControlSession) {
				t.Fatalf("replaced conversation poll error = %v", err)
			}
		}, errControlSession},
		{"ended", func(t *testing.T, s *Server, g api.ControlGrant, _ *pendingControlStep) {
			if _, err := s.Store.SetStatus(controlTestWork, api.StatusEnded, ""); err != nil {
				t.Fatal(err)
			}
			if _, err := s.pollControl(t.Context(), controlTestWork, g.Grant); !errors.Is(err, errControlSession) {
				t.Fatalf("ended work poll error = %v", err)
			}
		}, errControlSession},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			s := controlTestServer(t)
			ctx := t.Context()
			g, err := s.openControl(ctx, controlTestWork)
			if err != nil {
				t.Fatal(err)
			}
			p, err := s.beginControlStep(ctx, controlTestWork, controlTestLaunch, api.ControlAction{Action: "observe"})
			if err != nil {
				t.Fatal(err)
			}
			scenario.apply(t, s, g, p)
			select {
			case <-p.done:
			default:
				if scenario.name != "timeout" {
					t.Fatal("pending step survived revocation")
				}
			}
			if _, err := s.waitControlStep(ctx, controlTestWork, p); !errors.Is(err, scenario.want) {
				t.Fatalf("pending step error = %v, want %v", err, scenario.want)
			}
		})
	}
}

func TestControlCancellationClearsPendingRequest(t *testing.T) {
	s := controlTestServer(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	g, err := s.openControl(ctx, controlTestWork)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.beginControlStep(ctx, controlTestWork, controlTestLaunch, api.ControlAction{Action: "observe"})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, err := s.waitControlStep(ctx, controlTestWork, p); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled step error = %v", err)
	}
	got, err := s.pollControl(t.Context(), controlTestWork, g.Grant)
	if err != nil || got.Step != nil {
		t.Fatalf("poll after cancellation = %+v, %v", got, err)
	}
	if _, err := s.beginControlStep(t.Context(), controlTestWork, controlTestLaunch, api.ControlAction{Action: "observe"}); err != nil {
		t.Fatal(err)
	}
}

func TestControlHTTPDisconnectClearsPendingRequest(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("Mac preview control requires Darwin")
	}
	s := controlTestServer(t)
	server := httptest.NewServer(s.LocalHandler())
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	g, err := s.openControl(ctx, controlTestWork)
	if err != nil {
		t.Fatal(err)
	}
	agentCtx, disconnect := context.WithCancel(ctx)
	defer disconnect()
	request, err := http.NewRequestWithContext(agentCtx, http.MethodPost, server.URL+"/works/"+controlTestWork+"/control/step", strings.NewReader(`{"action":"observe"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set(api.ControlLaunchHeader, controlTestLaunch)
	finished := make(chan error, 1)
	go func() {
		response, err := server.Client().Do(request)
		if err == nil {
			response.Body.Close()
		}
		finished <- err
	}()

	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	pollUntil := func(hasStep bool) {
		t.Helper()
		for {
			poll, err := s.pollControl(ctx, controlTestWork, g.Grant)
			if err != nil {
				t.Fatal(err)
			}
			if (poll.Step != nil) == hasStep {
				return
			}
			select {
			case <-tick.C:
			case <-ctx.Done():
				t.Fatalf("pending step visible = %t, want %t", poll.Step != nil, hasStep)
			}
		}
	}
	pollUntil(true)
	disconnect()
	if err := <-finished; !errors.Is(err, context.Canceled) {
		t.Fatalf("agent request error = %v", err)
	}
	pollUntil(false)
}

func TestControlHTTPRestrictsMacAndSocketRoutes(t *testing.T) {
	s := controlTestServer(t)
	const prefix = "/works/" + controlTestWork + "/control/"
	check := func(h http.Handler, addr, authorization, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1"+path, bytes.NewBufferString(body))
		req.RemoteAddr = addr
		req.Header.Set("Authorization", authorization)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s from %s = %d %q, want %d", path, addr, rec.Code, rec.Body.String(), status)
		}
		return rec
	}
	local, server := s.LocalHandler(), s.Handler()
	const (
		open     = `{"kind":"browser","target":"preview"}`
		loopback = "127.0.0.1:4321"
		bearer   = "Bearer mac-token"
	)
	check(local, loopback, bearer, prefix+"open", open, http.StatusNotFound)
	check(server, loopback, bearer, prefix+"step", `{"action":"observe"}`, http.StatusNotFound)
	check(server, loopback, "", prefix+"open?token=mac-token", open, http.StatusForbidden)
	check(server, "192.0.2.1:4321", bearer, prefix+"open", open, http.StatusForbidden)
	check(server, loopback, bearer, "/works/some-node:"+controlTestWork+"/control/open", open, http.StatusForbidden)
	check(local, "@", "", prefix+"step", `{"action":"observe"}`, http.StatusForbidden)
	if runtime.GOOS != "darwin" {
		check(server, loopback, bearer, prefix+"open", open, http.StatusForbidden)
		return
	}
	rec := check(server, loopback, bearer, prefix+"open", open, http.StatusOK)
	var g api.ControlGrant
	if err := json.NewDecoder(rec.Body).Decode(&g); err != nil || g.Grant == "" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("open grant failed: %v", err)
	}
	pending, err := s.beginControlStep(t.Context(), controlTestWork, controlTestLaunch, api.ControlAction{Action: "observe"})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{
		`{"kind":"desktop","target":"preview"}`,
		`{"kind":"other","target":"preview"}`,
		`{"kind":"","target":"preview"}`,
		`{"target":"preview"}`,
	} {
		check(server, loopback, bearer, prefix+"open", body, http.StatusBadRequest)
		poll, err := s.pollControl(t.Context(), controlTestWork, g.Grant)
		if err != nil || poll.Step == nil || poll.Step.ID != pending.step.ID {
			t.Fatalf("poll after rejecting %s = %+v, %v", body, poll.Step, err)
		}
	}
}

func TestControlResultRejectsScreenshotForMutation(t *testing.T) {
	s := controlTestServer(t)
	ctx := t.Context()
	g, err := s.openControl(ctx, controlTestWork)
	if err != nil {
		t.Fatal(err)
	}
	var zero int
	empty := ""
	action := api.ControlAction{Action: "type", X: &zero, Y: &zero, Text: &empty}
	if err := validateControlAction(action); err != nil {
		t.Fatal(err)
	}
	p, err := s.beginControlStep(ctx, controlTestWork, controlTestLaunch, action)
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewGray(image.Rect(0, 0, 16, 16))); err != nil {
		t.Fatal(err)
	}
	observed := api.ControlObservation{ControlView: api.ControlView{Message: "Entered text"}, Screenshot: data.Bytes()}
	if err := validateControlObservation(observed); err != nil {
		t.Fatal(err)
	}
	result := api.ControlResult{ControlGrant: g, ID: p.step.ID, ControlObservation: observed}
	if err := s.resultControl(ctx, controlTestWork, result); errStatus(err) != http.StatusBadRequest {
		t.Fatalf("screenshot on type error = %v", err)
	}
}
