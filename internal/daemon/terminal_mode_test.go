package daemon

import (
	"net/url"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

func TestForwardTerminalMode(t *testing.T) {
	s := &Server{StateDir: t.TempDir()}
	for _, mode := range []string{"light", "dark"} {
		if err := setup.Save(s.StateDir, setup.Config{Appearance: setup.Appearance{Theme: "nyc", Mode: mode}}); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{"/works", "/works/w-12/start", "/works/w-12/resume"} {
			req := api.NodeHTTP{Method: "POST", Path: path, Query: "fresh=1&terminal_mode=unknown"}
			s.forwardTerminalMode(&req)
			q, err := url.ParseQuery(req.Query)
			if err != nil || q.Get("fresh") != "1" || q.Get("terminal_mode") != mode {
				t.Fatalf("%s: %s, %v", path, req.Query, err)
			}
		}
	}
	req := api.NodeHTTP{Method: "POST", Path: "/works/w-12/send"}
	s.forwardTerminalMode(&req)
	if req.Query != "" {
		t.Fatal(req.Query)
	}
}
