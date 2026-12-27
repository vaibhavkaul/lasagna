package daemon_test

import (
	"context"
	"testing"
	"time"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// The machine's look round-trips through the API and its config, and every
// client hears when it changes.
func TestAppearance(t *testing.T) {
	c, _, srv := startServer(t)
	a, err := c.Appearance()
	if err != nil {
		t.Fatal(err)
	}
	if a.Mode != "system" || a.Theme != "lasagna" || len(a.Themes) != 14 {
		t.Fatalf("default appearance: %s %s, %d themes", a.Mode, a.Theme, len(a.Themes))
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan api.Event, 16)
	go func() { _ = c.Events(ctx, func(ev api.Event) { events <- ev }) }()
	if ev := <-events; ev.Type != "snapshot" {
		t.Fatalf("first event %q", ev.Type)
	}

	if a, err = c.SetAppearance(api.SetAppearance{Theme: "Windows 95", Mode: "dark"}); err != nil {
		t.Fatal(err)
	}
	if a.Theme != "win95" || a.Mode != "dark" {
		t.Fatalf("after setting: %s %s", a.Mode, a.Theme)
	}
	select {
	case ev := <-events:
		if ev.Type != "appearance" || ev.Appearance == nil || ev.Appearance.Theme != "win95" || ev.Appearance.Mode != "dark" {
			t.Fatalf("event %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no appearance event")
	}
	cfg, err := setup.Load(srv.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Appearance.Theme != "win95" || cfg.Appearance.Mode != "dark" {
		t.Fatalf("config %+v", cfg.Appearance)
	}

	// Changing one leaves the other.
	if a, err = c.SetAppearance(api.SetAppearance{Mode: "light"}); err != nil || a.Theme != "win95" || a.Mode != "light" {
		t.Fatalf("mode only: %+v %v", a, err)
	}
	if _, err := c.SetAppearance(api.SetAppearance{Theme: "paisley"}); err == nil {
		t.Fatal("an unknown theme was taken")
	}
	if _, err := c.SetAppearance(api.SetAppearance{Mode: "sepia"}); err == nil {
		t.Fatal("an unknown mode was taken")
	}
}
