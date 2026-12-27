package theme

import (
	"regexp"
	"testing"
)

var hex = regexp.MustCompile(`^#[0-9a-f]{6}([0-9a-f]{2})?$`)

// Every theme defines every token for both modes, in the owner's order,
// with a full terminal palette (Lasagna keeps each terminal's own).
func TestThemesAreComplete(t *testing.T) {
	want := []string{"Lasagna", "Solarized", "Dracula", "Gruvbox", "Monokai", "Terminal", "MS-DOS", "C64",
		"Windows 95", "Windows 3.1", "Workers Unite", "Comrade", "NyC", "High contrast"}
	if len(All()) != len(want) {
		t.Fatalf("%d themes", len(All()))
	}
	for i, th := range All() {
		if th.Name != want[i] {
			t.Errorf("theme %d is %q, want %q", i, th.Name, want[i])
		}
		for _, dark := range []bool{false, true} {
			m := th.For(dark)
			for _, k := range Tokens {
				if !hex.MatchString(m.Colors[k]) {
					t.Errorf("%s dark=%v %s = %q", th.ID, dark, k, m.Colors[k])
				}
			}
			if _, ok := m.Colors["title_bg"]; ok != (m.Colors["title_fg"] != "") {
				t.Errorf("%s dark=%v: a title bar needs both colours", th.ID, dark)
			}
			if len(m.Colors) > len(Tokens)+len(TitleTokens) {
				t.Errorf("%s dark=%v has unknown tokens", th.ID, dark)
			}
			if n := len(m.ANSI); (th.ID == Default && n != 0) || (th.ID != Default && n != 16) {
				t.Errorf("%s dark=%v has %d terminal colours", th.ID, dark, n)
			}
			for _, c := range m.ANSI {
				if !hex.MatchString(c) {
					t.Errorf("%s dark=%v terminal colour %q", th.ID, dark, c)
				}
			}
		}
	}
}

// Lasagna is exactly the app's look before themes.
func TestLasagnaIsTodaysLook(t *testing.T) {
	l, _ := Get("lasagna")
	for k, v := range map[string]string{"canvas": "#fcfcfc", "border": "#e4e4e7", "text2": "#3f3f46", "faint": "#a1a1aa",
		"hover": "#00000009", "selected": "#ffffff", "add_bg": "#04785717", "term_bg": "#ffffff"} {
		if l.Light.Colors[k] != v {
			t.Errorf("light %s = %s, want %s", k, l.Light.Colors[k], v)
		}
	}
	for k, v := range map[string]string{"canvas": "#000000", "border": "#ffffff14", "input": "#ffffff1f", "node": "#c4b5fd",
		"selected": "#ffffff12", "del_bg": "#f871711a", "term_bg": "#111113", "term_fg": "#e4e4e7"} {
		if l.Dark.Colors[k] != v {
			t.Errorf("dark %s = %s, want %s", k, l.Dark.Colors[k], v)
		}
	}
}

func TestGet(t *testing.T) {
	for in, id := range map[string]string{"win95": "win95", "Windows 95": "win95", "windows-3.1": "win31",
		"MS-DOS": "msdos", "high contrast": "high-contrast", "C64": "c64", "NyC": "nyc"} {
		if th, ok := Get(in); !ok || th.ID != id {
			t.Errorf("Get(%q) = %q %v", in, th.ID, ok)
		}
	}
	if Normalize("") != Default || Normalize("paisley") != Default || NormalizeMode("sepia") != ModeSystem {
		t.Error("unset or unknown values fall back")
	}
}
