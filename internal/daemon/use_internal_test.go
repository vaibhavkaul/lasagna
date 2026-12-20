package daemon

import (
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
	"github.com/vaibhavkaul/lasagna/internal/setup"
)

// A mode is a preset; a switch turned away from it makes it custom, and
// picking the mode again resets it. Unset is Developer, as today.
func TestUsePresetAndOverrides(t *testing.T) {
	var u setup.Use
	if got := useOf(u); got.Mode != api.UseDeveloper || got.Custom || !got.Show.PRs || !got.Show.Repos {
		t.Fatalf("unset = %+v, want Developer with everything shown", got)
	}
	if err := applyUse(&u, api.SetUse{Mode: api.UseEveryday}); err != nil {
		t.Fatal(err)
	}
	got := useOf(u)
	if got.Custom || got.Show != (api.UseShow{Results: true, Terminal: true}) || len(got.Kinds) != 4 {
		t.Fatalf("everyday = %+v, want its preset and four kinds", got)
	}
	show := got.Show
	show.Changes = true
	if err := applyUse(&u, api.SetUse{Show: &show}); err != nil {
		t.Fatal(err)
	}
	if got = useOf(u); !got.Custom || !got.Show.Changes || len(u.Show) != 1 {
		t.Fatalf("after turning Changes on = %+v (stored %v), want custom with one change", got, u.Show)
	}
	if err := applyUse(&u, api.SetUse{Mode: api.UseEveryday}); err != nil {
		t.Fatal(err)
	}
	if got = useOf(u); got.Custom || got.Show.Changes {
		t.Fatalf("after reset = %+v, want the preset", got)
	}
	if err := applyUse(&u, api.SetUse{Mode: "gaming"}); err == nil {
		t.Fatal("an unknown mode was taken")
	}
}
