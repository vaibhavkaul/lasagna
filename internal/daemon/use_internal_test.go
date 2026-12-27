package daemon

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// A mode is a preset; a switch turned away from it makes it custom, and
// picking the mode again resets it. Unset is Developer, as today.
func TestUsePresetAndOverrides(t *testing.T) {
	var c setup.Config
	u := &c.Use
	if got := useOf(c); got.Mode != api.UseDeveloper || got.Custom || !got.Show.PRs || !got.Show.Repos || got.Ask != api.UseAskMode {
		t.Fatalf("unset = %+v, want Developer with everything shown, asking which", got)
	}
	if err := applyUse(&c, api.SetUse{Mode: api.UseEveryday}); err != nil {
		t.Fatal(err)
	}
	got := useOf(c)
	if got.Custom || got.Show != (api.UseShow{Results: true, Terminal: true}) || len(got.Kinds) != 4 || got.Ask != "" {
		t.Fatalf("everyday = %+v, want its preset and four kinds", got)
	}
	show := got.Show
	show.Changes = true
	if err := applyUse(&c, api.SetUse{Show: &show}); err != nil {
		t.Fatal(err)
	}
	if got = useOf(c); !got.Custom || !got.Show.Changes || len(u.Show) != 1 {
		t.Fatalf("after turning Changes on = %+v (stored %v), want custom with one change", got, u.Show)
	}
	if err := applyUse(&c, api.SetUse{Mode: api.UseEveryday}); err != nil {
		t.Fatal(err)
	}
	if got = useOf(c); got.Custom || got.Show.Changes {
		t.Fatalf("after reset = %+v, want the preset", got)
	}
	if err := applyUse(&c, api.SetUse{Mode: "gaming"}); err == nil {
		t.Fatal("an unknown mode was taken")
	}

	// Developer asks where the code lives until it has a folder that exists.
	if err := applyUse(&c, api.SetUse{Mode: api.UseDeveloper}); err != nil || useOf(c).Ask != api.UseAskCode {
		t.Fatalf("developer without a code folder: %v, %+v", err, useOf(c))
	}
	missing := filepath.Join(t.TempDir(), "nope")
	if err := applyUse(&c, api.SetUse{CodeFolder: &missing}); err == nil {
		t.Fatal("a folder that doesn't exist was taken")
	}
	code := t.TempDir()
	if err := applyUse(&c, api.SetUse{CodeFolder: &code}); err != nil || useOf(c).Ask != "" || c.Workdir != code {
		t.Fatalf("with a code folder: %v, %+v", err, useOf(c))
	}
}

func TestInvalidSettingsDoNotRedirectOutput(t *testing.T) {
	state := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	if err := os.WriteFile(setup.ConfigPath(state), []byte("workdir: ["), 0600); err != nil {
		t.Fatal(err)
	}
	s := &Server{StateDir: state}
	if _, err := s.newOutputFolder("test"); err == nil {
		t.Fatal("accepted invalid settings")
	}
	if _, err := os.Stat(filepath.Join(os.Getenv("HOME"), "Documents")); !os.IsNotExist(err) {
		t.Fatal("created unintended output")
	}
}
