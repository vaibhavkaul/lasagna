// Package theme holds Lasagna's built-in colour themes, the one source of
// truth for the Mac app and the web UI. The daemon serves them
// resolved (every token, for light and dark) over GET /appearance; each UI
// applies the theme the machine's config names and keeps a copy of Lasagna
// to draw with when the daemon is old or out of reach.
package theme

import (
	"fmt"
	"strconv"
	"strings"
)

// Default is the theme a machine uses until it picks another: the app's
// own look.
const Default = "lasagna"

// Appearance modes: follow the system, or always light or dark.
const (
	ModeSystem = "system"
	ModeLight  = "light"
	ModeDark   = "dark"
)

// Modes are the appearance modes, in the order a picker shows them.
var Modes = []string{ModeSystem, ModeLight, ModeDark}

// Tokens are the colours every theme defines for both modes, named as the
// UIs name them (the web UI's CSS variables use dashes for underscores).
var Tokens = []string{
	"canvas", "sidebar", "card", "raised", "hover", "selected", "border", "input",
	"text", "text2", "muted", "faint", "primary", "on_primary",
	"warning", "success", "danger", "danger_surface", "merged", "node", "box",
	"add_bg", "del_bg", "sel_bg", "sel_fg",
	"term_bg", "term_fg", "term_cursor", "term_selection",
}

// TitleTokens are a title bar's colours, set only by themes that have one
// (title_bg2 only for a gradient, drawn left to right).
var TitleTokens = []string{"title_bg", "title_bg2", "title_fg"}

// Theme is one built-in theme.
type Theme struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// About says what it looks like, in a few words.
	About string `json:"about"`
	// Mono sets the whole UI in a monospaced font.
	Mono bool `json:"mono,omitempty"`
	// Font is a CSS font stack for the UI; the Mac app uses the first family
	// it has. Empty means the system font (or monospaced, with Mono).
	Font string `json:"font,omitempty"`
	// Square draws every corner square.
	Square bool `json:"square,omitempty"`
	// Bevel gives cards, buttons and the selected row raised 3D edges.
	Bevel bool `json:"bevel,omitempty"`
	Light Mode `json:"light"`
	Dark  Mode `json:"dark"`
}

// Mode is a theme's colours for light or dark.
type Mode struct {
	// Colors are every token in Tokens, and the title bar's when the theme
	// has one: "#rrggbb", or "#rrggbbaa" with alpha.
	Colors map[string]string `json:"colors"`
	// ANSI is the terminal's 16 colours, black to bright white. Empty keeps
	// each terminal's own palette, which is what Lasagna's theme does so its
	// terminals look as they always have.
	ANSI []string `json:"ansi"`
}

// For returns the theme's colours for one mode.
func (t Theme) For(dark bool) Mode {
	if dark {
		return t.Dark
	}
	return t.Light
}

// TerminalMode follows the terminal background, which may differ from the canvas.
func (m Mode) TerminalMode() string {
	if lum(m.Colors["term_bg"]) >= .5 {
		return ModeLight
	}
	return ModeDark
}

// All returns the themes, in the order a picker shows them.
func All() []Theme { return all }

// Get finds a theme by its id or name, ignoring case, spaces and
// punctuation: "win95", "Windows 95" and "windows-95" are the same.
func Get(name string) (Theme, bool) {
	k := key(name)
	for _, t := range all {
		if key(t.ID) == k || key(t.Name) == k {
			return t, true
		}
	}
	return Theme{}, false
}

// Normalize returns the id of the theme name names, or Default when it
// names none (an unset or unknown config value).
func Normalize(name string) string {
	if t, ok := Get(name); ok {
		return t.ID
	}
	return Default
}

// NormalizeMode returns mode when it is one of Modes, else ModeSystem.
func NormalizeMode(mode string) string {
	m := strings.ToLower(strings.TrimSpace(mode))
	for _, x := range Modes {
		if m == x {
			return m
		}
	}
	return ModeSystem
}

// ValidMode reports whether mode is one of Modes.
func ValidMode(mode string) bool {
	for _, x := range Modes {
		if strings.ToLower(strings.TrimSpace(mode)) == x {
			return true
		}
	}
	return false
}

func key(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// spec is a theme as written below: the preview's thirteen base colours per
// mode, its title bar and selection, a terminal palette, and any token
// that shouldn't be derived.
type spec struct {
	id, name, about     string
	mono, square, bevel bool
	font                string
	light, dark         side
}

// side is one mode of a spec. base is, in order: canvas, sidebar, card,
// raised, border, text, muted, primary, success, warning, danger, box and
// the terminal's background.
type side struct {
	base [13]string
	// title is the title bar: background, its gradient's end (or ""), and
	// text. Empty means no title bar of its own.
	title [3]string
	// selBG and selFG are the selected row; empty derives them.
	selBG, selFG string
	// termFG is the terminal's text; empty is the theme's text.
	termFG string
	ansi   []string
	// set overrides derived tokens.
	set map[string]string
}

// resolve fills in every token from a side's base colours.
func (s side) resolve(dark bool) Mode {
	b := s.base
	c := map[string]string{
		"canvas": b[0], "sidebar": b[1], "card": b[2], "raised": b[3], "border": b[4],
		"text": b[5], "muted": b[6], "primary": b[7], "success": b[8], "warning": b[9],
		"danger": b[10], "box": b[11], "term_bg": b[12],
	}
	c["text2"] = mix(b[5], b[6], 0.3)
	c["faint"] = mix(b[6], b[0], 0.38)
	c["input"] = mix(b[4], b[5], 0.15)
	if lum(b[7]) > 0.6 {
		c["on_primary"] = "#111111"
	} else {
		c["on_primary"] = "#ffffff"
	}
	purple := "#7c3aed"
	if len(s.ansi) == 16 {
		purple = s.ansi[5]
		if dark {
			purple = s.ansi[13]
		}
	}
	c["merged"], c["node"] = purple, purple
	if dark {
		c["hover"] = "#ffffff0a"
		c["selected"] = "#ffffff12"
		c["danger_surface"] = mix(b[2], b[10], 0.22)
		c["add_bg"] = alpha(b[8], 0x1a)
		c["del_bg"] = alpha(b[10], 0x1a)
	} else {
		c["hover"] = "#00000009"
		c["selected"] = b[2]
		c["danger_surface"] = mix(b[2], b[10], 0.1)
		c["add_bg"] = alpha(b[8], 0x17)
		c["del_bg"] = alpha(b[10], 0x14)
	}
	c["sel_bg"], c["sel_fg"] = c["selected"], b[5]
	if s.selBG != "" {
		c["sel_bg"], c["sel_fg"] = s.selBG, s.selFG
	}
	c["term_fg"] = b[5]
	if s.termFG != "" {
		c["term_fg"] = s.termFG
	}
	c["term_selection"] = alpha(b[7], 0x4d)
	if s.title[0] != "" {
		c["title_bg"], c["title_fg"] = s.title[0], s.title[2]
		if s.title[1] != "" {
			c["title_bg2"] = s.title[1]
		}
	}
	for k, v := range s.set {
		c[k] = v
	}
	c["term_cursor"] = c["term_fg"]
	if v, ok := s.set["term_cursor"]; ok {
		c["term_cursor"] = v
	}
	return Mode{Colors: c, ANSI: append([]string{}, s.ansi...)}
}

func (s spec) theme() Theme {
	return Theme{ID: s.id, Name: s.name, About: s.about, Mono: s.mono, Font: s.font, Square: s.square,
		Bevel: s.bevel, Light: s.light.resolve(false), Dark: s.dark.resolve(true)}
}

func rgb(h string) (r, g, b, a int) {
	h = strings.TrimPrefix(h, "#")
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil {
		panic("theme: bad colour " + h)
	}
	if len(h) == 8 {
		return int(v >> 24), int(v >> 16 & 255), int(v >> 8 & 255), int(v & 255)
	}
	return int(v >> 16), int(v >> 8 & 255), int(v & 255), 255
}

// mix is a, moved t of the way to b.
func mix(a, b string, t float64) string {
	ar, ag, ab, _ := rgb(a)
	br, bg, bb, _ := rgb(b)
	f := func(x, y int) int { return int(float64(x) + (float64(y)-float64(x))*t + 0.5) }
	return fmt.Sprintf("#%02x%02x%02x", f(ar, br), f(ag, bg), f(ab, bb))
}

func alpha(h string, a int) string {
	r, g, b, _ := rgb(h)
	return fmt.Sprintf("#%02x%02x%02x%02x", r, g, b, a)
}

// lum is a colour's perceived brightness, 0 to 1.
func lum(h string) float64 {
	r, g, b, _ := rgb(h)
	return (0.299*float64(r) + 0.587*float64(g) + 0.114*float64(b)) / 255
}

// cga is the PC's 16 colours, for the DOS and Windows themes' terminals.
var cga = []string{
	"#000000", "#aa0000", "#00aa00", "#aa5500", "#0000aa", "#aa00aa", "#00aaaa", "#aaaaaa",
	"#555555", "#ff5555", "#55ff55", "#ffff55", "#5555ff", "#ff55ff", "#55ffff", "#ffffff",
}

// posterANSI is Workers Unite's terminal: red, gold and cream on black.
var posterANSI = []string{
	"#0e0b0b", "#e0182d", "#7fbf5a", "#ffcc33", "#6d8fd1", "#d14a8b", "#5fb3b3", "#f2e6d0",
	"#6b5a50", "#ff4d4d", "#a0e07a", "#ffd700", "#8fb0ff", "#ff7ab8", "#80d6d6", "#ffffff",
}

// redANSI is Comrade's terminal: every colour a shade of red or rose.
var redANSI = []string{
	"#000000", "#e10600", "#f5dada", "#ff3b30", "#c25b5b", "#ff4d4d", "#ff8080", "#f5dada",
	"#5c0000", "#ff1a1a", "#ffffff", "#ff6b60", "#e08080", "#ff8080", "#ffb3b3", "#ffffff",
}

// light16 makes a light terminal palette whose bright colours are the
// normal ones, so every colour a program picks reads on the light
// background.
func light16(black, red, green, yellow, blue, magenta, cyan, white, grey, bg string) []string {
	return []string{black, red, green, yellow, blue, magenta, cyan, white, grey, red, green, yellow, blue, magenta, cyan, bg}
}

var all = func() []Theme {
	out := make([]Theme, len(specs))
	for i, s := range specs {
		out[i] = s.theme()
	}
	return out
}()

var specs = []spec{
	{id: "lasagna", name: "Lasagna", about: "The app's own look: zinc greys, one blue",
		light: side{
			base: [13]string{"#fcfcfc", "#f7f7f8", "#ffffff", "#f1f1f3", "#e4e4e7", "#18181b", "#71717a", "#2f5bd8", "#047857", "#b45309", "#b91c1c", "#0f766e", "#ffffff"},
			set: map[string]string{"input": "#d4d4d8", "text2": "#3f3f46", "faint": "#a1a1aa", "danger_surface": "#fef2f2",
				"merged": "#7c3aed", "node": "#7c3aed", "term_fg": "#18181b"},
		},
		dark: side{
			base: [13]string{"#000000", "#0e0e10", "#111113", "#1a1a1d", "#ffffff14", "#f4f4f5", "#9f9fa7", "#3b6cf6", "#34d399", "#fbbf24", "#f87171", "#2dd4bf", "#111113"},
			set: map[string]string{"input": "#ffffff1f", "text2": "#d4d4d8", "faint": "#63636b", "danger_surface": "#3b1214",
				"merged": "#a78bfa", "node": "#c4b5fd", "term_fg": "#e4e4e7"},
		},
	},
	{id: "solarized", name: "Solarized", about: "Low-contrast warm classic",
		light: side{
			base: [13]string{"#fdf6e3", "#eee8d5", "#fdf6e3", "#eee8d5", "#ddd6c1", "#073642", "#657b83", "#268bd2", "#859900", "#b58900", "#dc322f", "#2aa198", "#f5efdc"},
			ansi: light16("#073642", "#dc322f", "#859900", "#b58900", "#268bd2", "#d33682", "#2aa198", "#eee8d5", "#657b83", "#fdf6e3"),
		},
		dark: side{
			base: [13]string{"#002b36", "#00252f", "#073642", "#0a4150", "#12505f", "#eee8d5", "#839496", "#268bd2", "#859900", "#b58900", "#dc322f", "#2aa198", "#00212a"},
			ansi: []string{"#073642", "#dc322f", "#859900", "#b58900", "#268bd2", "#d33682", "#2aa198", "#eee8d5",
				"#657b83", "#ef5f4c", "#a4b928", "#d2a621", "#4aa3e6", "#e0619a", "#3fc3b6", "#fdf6e3"},
		},
	},
	{id: "dracula", name: "Dracula", about: "Purple night, pale parchment by day",
		light: side{
			base: [13]string{"#fffbeb", "#f5f1de", "#ffffff", "#efe9d2", "#e0dcc7", "#1f1f1f", "#635d97", "#644ac9", "#14710a", "#846e15", "#cb3a2a", "#036a96", "#f8f4e3"},
			ansi: light16("#1f1f1f", "#cb3a2a", "#14710a", "#846e15", "#644ac9", "#a3144d", "#036a96", "#e0dcc7", "#635d97", "#fffbeb"),
		},
		dark: side{
			base: [13]string{"#282a36", "#21222c", "#2c2e3b", "#343746", "#44475a", "#f8f8f2", "#a4acd0", "#bd93f9", "#50fa7b", "#f1fa8c", "#ff5555", "#8be9fd", "#1e1f29"},
			ansi: []string{"#21222c", "#ff5555", "#50fa7b", "#f1fa8c", "#bd93f9", "#ff79c6", "#8be9fd", "#f8f8f2",
				"#6272a4", "#ff6e6e", "#69ff94", "#ffffa5", "#d6acff", "#ff92df", "#a4ffff", "#ffffff"},
		},
	},
	{id: "gruvbox", name: "Gruvbox", about: "Retro, earthy, high warmth",
		light: side{
			base: [13]string{"#fbf1c7", "#f2e5bc", "#f9f5d7", "#ebdbb2", "#d5c4a1", "#3c3836", "#7c6f64", "#076678", "#79740e", "#b57614", "#9d0006", "#427b58", "#f2e5bc"},
			ansi: light16("#3c3836", "#9d0006", "#79740e", "#b57614", "#076678", "#8f3f71", "#427b58", "#d5c4a1", "#7c6f64", "#fbf1c7"),
		},
		dark: side{
			base: [13]string{"#282828", "#1d2021", "#32302f", "#3c3836", "#504945", "#ebdbb2", "#a89984", "#83a598", "#b8bb26", "#fabd2f", "#fb4934", "#8ec07c", "#1d2021"},
			ansi: []string{"#282828", "#cc241d", "#98971a", "#d79921", "#458588", "#b16286", "#689d6a", "#a89984",
				"#928374", "#fb4934", "#b8bb26", "#fabd2f", "#83a598", "#d3869b", "#8ec07c", "#ebdbb2"},
		},
	},
	{id: "monokai", name: "Monokai", about: "The classic code editor scheme",
		light: side{
			base: [13]string{"#fdf9f3", "#f3efe7", "#ffffff", "#ece6da", "#d9d2c3", "#272822", "#75715e", "#2a8fb0", "#5c8a00", "#a8870a", "#d01b5d", "#0f8b8d", "#f3efe7"},
			ansi: light16("#272822", "#d01b5d", "#5c8a00", "#a8870a", "#2a8fb0", "#7c4dd6", "#0f8b8d", "#d9d2c3", "#75715e", "#fdf9f3"),
		},
		dark: side{
			base: [13]string{"#272822", "#1e1f1c", "#2d2e27", "#3e3d32", "#49483e", "#f8f8f2", "#a59f85", "#66d9ef", "#a6e22e", "#e6db74", "#f92672", "#a1efe4", "#1e1f1c"},
			ansi: []string{"#272822", "#f92672", "#a6e22e", "#f4bf75", "#66d9ef", "#ae81ff", "#a1efe4", "#f8f8f2",
				"#75715e", "#ff4f8b", "#bef264", "#e6db74", "#8ae4f5", "#c4a3ff", "#c0f5ee", "#f9f8f5"},
		},
	},
	{id: "terminal", name: "Terminal", about: "Green phosphor, monospace", mono: true,
		light: side{
			base: [13]string{"#f2f7ec", "#e7f0de", "#fbfdf8", "#dfeccf", "#b9d4a5", "#0b3d0b", "#3f6b3f", "#1a7f2a", "#1a7f2a", "#7a6a00", "#b3261e", "#0f766e", "#e9f2e1"},
			ansi: light16("#0b3d0b", "#b3261e", "#1a7f2a", "#7a6a00", "#136b4f", "#5b6b1a", "#0f766e", "#b9d4a5", "#3f6b3f", "#f2f7ec"),
		},
		dark: side{
			base: [13]string{"#000000", "#020802", "#041004", "#0a1f0a", "#1a4d1a", "#33ff66", "#1fa344", "#33ff66", "#66ff66", "#ccff33", "#ff5533", "#00e5a0", "#000000"},
			ansi: []string{"#000000", "#ff5533", "#33ff66", "#ccff33", "#33ccaa", "#99ee77", "#00e5a0", "#2bd457",
				"#1fa344", "#ff7755", "#66ff66", "#e0ff66", "#55eecc", "#bbff99", "#33ffbb", "#33ff66"},
		},
	},
	{id: "msdos", name: "MS-DOS", about: "Blue screen, square corners", mono: true, square: true,
		light: side{
			base: [13]string{"#aaaaaa", "#c0c0c0", "#d4d4d4", "#e4e4e4", "#000000", "#000000", "#333366", "#0000aa", "#006600", "#805500", "#aa0000", "#007a7a", "#e8e8e8"},
			ansi: light16("#000000", "#aa0000", "#006600", "#805500", "#0000aa", "#880088", "#007a7a", "#aaaaaa", "#555555", "#ffffff"),
		},
		dark: side{
			base:   [13]string{"#0000aa", "#000088", "#0000aa", "#00aaaa", "#55ffff", "#ffffff", "#aaaaaa", "#ffff55", "#55ff55", "#ffff55", "#ff5555", "#55ffff", "#000000"},
			termFG: "#aaaaaa", ansi: cga,
			// Selection is the DOS highlight: cyan with black text.
			selBG: "#00aaaa", selFG: "#000000",
		},
	},
	{id: "c64", name: "C64", about: "Light blue on blue, READY.", mono: true, square: true,
		light: side{
			base: [13]string{"#d8d4ff", "#c8c2f5", "#e8e6ff", "#b8b0ee", "#7869c4", "#2a1f6b", "#4a3f99", "#40318d", "#3f7a2a", "#7a6a10", "#9f2a20", "#2f7f88", "#c8c2f5"},
			ansi: light16("#2a1f6b", "#9f2a20", "#3f7a2a", "#7a6a10", "#40318d", "#7a2a7f", "#2f7f88", "#b8b0ee", "#4a3f99", "#e8e6ff"),
		},
		dark: side{
			base: [13]string{"#40318d", "#352879", "#40318d", "#5a4bb0", "#7869c4", "#c6c0ff", "#958be0", "#ffffff", "#a2e88f", "#e9e07a", "#ff8f80", "#7fd8e0", "#352879"},
			ansi: []string{"#000000", "#ff8f80", "#a2e88f", "#e9e07a", "#c6c0ff", "#d58cd8", "#7fd8e0", "#c6c0ff",
				"#958be0", "#ffaaa0", "#c0ffb0", "#ffff99", "#ffffff", "#eeaaf0", "#aaf0f5", "#ffffff"},
		},
	},
	{id: "win95", name: "Windows 95", about: "Grey chrome, bevels, navy title bar", square: true, bevel: true,
		font: `Tahoma,Verdana,"MS Sans Serif",sans-serif`,
		light: side{
			base:  [13]string{"#ffffff", "#c0c0c0", "#c0c0c0", "#dfdfdf", "#808080", "#000000", "#404040", "#000080", "#008000", "#808000", "#c00000", "#008080", "#000000"},
			title: [3]string{"#000080", "#1084d0", "#ffffff"}, selBG: "#000080", selFG: "#ffffff", termFG: "#c0c0c0", ansi: cga,
		},
		dark: side{
			base:  [13]string{"#1f1f1f", "#3a3a3a", "#454545", "#5a5a5a", "#202020", "#f0f0f0", "#b8b8b8", "#7f9cff", "#5fd35f", "#e6d35a", "#ff6b6b", "#40c0c0", "#000000"},
			title: [3]string{"#000080", "#1084d0", "#ffffff"}, selBG: "#000080", selFG: "#ffffff", termFG: "#c0c0c0", ansi: cga,
		},
	},
	{id: "win31", name: "Windows 3.1", about: "Flat white, navy captions; charcoal at night", square: true,
		font: "Arial,Helvetica,sans-serif",
		light: side{
			base:  [13]string{"#ffffff", "#ffffff", "#ffffff", "#c0c0c0", "#000000", "#000000", "#555555", "#000080", "#008000", "#808000", "#c00000", "#008080", "#000000"},
			title: [3]string{"#000080", "", "#ffffff"}, selBG: "#000080", selFG: "#ffffff", termFG: "#c0c0c0", ansi: cga,
		},
		dark: side{
			base:  [13]string{"#000000", "#202020", "#101010", "#404040", "#808080", "#ffffff", "#c0c0c0", "#c0c0c0", "#55ff55", "#ffff55", "#ff5555", "#55ffff", "#000000"},
			title: [3]string{"#404040", "", "#ffffff"}, selBG: "#808080", selFG: "#000000", termFG: "#c0c0c0", ansi: cga,
		},
	},
	{id: "workers-unite", name: "Workers Unite", about: "Poster red, black and gold", square: true,
		font: `Futura,"Avenir Next Condensed","Arial Narrow",sans-serif`,
		light: side{
			base:  [13]string{"#f4ecdc", "#e9dfca", "#fbf6ea", "#e3d6bb", "#2a2420", "#141414", "#5c5048", "#c8102e", "#3f6b2a", "#9a6f00", "#8b0000", "#a87c00", "#141414"},
			title: [3]string{"#c8102e", "", "#ffd700"}, selBG: "#141414", selFG: "#ffd700", termFG: "#f4ecdc", ansi: posterANSI,
		},
		dark: side{
			base:  [13]string{"#0e0b0b", "#170f0f", "#1c1414", "#2a1a1a", "#4a1f1f", "#f2e6d0", "#b3a089", "#e0182d", "#7fbf5a", "#ffcc33", "#ff4d4d", "#ffd700", "#0a0707"},
			title: [3]string{"#b00d22", "", "#ffd700"}, selBG: "#c8102e", selFG: "#ffd700", termFG: "#f2e6d0", ansi: posterANSI,
		},
	},
	{id: "comrade", name: "Comrade", about: "Red and black, nothing else", square: true,
		light: side{
			base:  [13]string{"#ffffff", "#ffe5e5", "#ffffff", "#ffd6d6", "#000000", "#000000", "#5c0000", "#c8102e", "#000000", "#c8102e", "#8b0000", "#c8102e", "#000000"},
			title: [3]string{"#000000", "", "#e10600"}, selBG: "#000000", selFG: "#ff4d4d", termFG: "#ff4d4d", ansi: redANSI,
		},
		dark: side{
			base:  [13]string{"#000000", "#0d0000", "#140000", "#2a0000", "#5c0000", "#f5dada", "#c25b5b", "#e10600", "#f5dada", "#ff3b30", "#ff1a1a", "#ff4d4d", "#000000"},
			title: [3]string{"#c00000", "", "#000000"}, selBG: "#c00000", selFG: "#000000", termFG: "#ff4d4d", ansi: redANSI,
		},
	},
	{id: "nyc", name: "NyC", about: "Newsprint, taxi yellow and red ink",
		light: side{
			base:  [13]string{"#fcfbf7", "#f0e9d8", "#fffdf7", "#e8dfca", "#b3a58b", "#121210", "#594e40", "#b82314", "#32613e", "#795200", "#a61e14", "#225e69", "#f7f0df"},
			title: [3]string{"#ffdd14", "", "#121210"}, selBG: "#ffdd14", selFG: "#121210",
			set: map[string]string{"faint": "#655848", "selected": "#ffdd14", "term_selection": "#ffdd1480"},
			ansi: []string{"#121210", "#b82314", "#32613e", "#795200", "#244c88", "#773b63", "#225e69", "#514639",
				"#655848", "#a61e14", "#31613b", "#6c4900", "#245291", "#803c67", "#245c66", "#3d342c"},
		},
		dark: side{
			base:  [13]string{"#181711", "#211e17", "#28231a", "#342d22", "#655842", "#fcf2da", "#c9bca5", "#ffdd14", "#9ed59b", "#ffd27c", "#ff8875", "#92d5d3", "#14130f"},
			title: [3]string{"#ffdd14", "", "#121210"}, selBG: "#ffdd14", selFG: "#121210",
			set: map[string]string{"faint": "#ac9f89", "selected": "#4a3d24", "term_selection": "#ffdd1440"},
			ansi: []string{"#211e17", "#ff8875", "#9ed59b", "#ffdd14", "#a6c5ff", "#eda7cc", "#92d5d3", "#f1e4cb",
				"#ac9f89", "#ffa18d", "#bce7b5", "#ffe771", "#c1d7ff", "#ffbfde", "#b2ece8", "#fff9e9"},
		},
	},
	{id: "high-contrast", name: "High contrast", about: "Maximum legibility",
		light: side{
			base: [13]string{"#ffffff", "#f2f2f2", "#ffffff", "#e8e8e8", "#000000", "#000000", "#2b2b2b", "#0040c0", "#006400", "#7a4100", "#b00000", "#005f5f", "#ffffff"},
			ansi: light16("#000000", "#b00000", "#006400", "#7a4100", "#0040c0", "#8b008b", "#005f5f", "#e8e8e8", "#2b2b2b", "#ffffff"),
			// The selected row is the primary colour, not a faint tint.
			selBG: "#0040c0", selFG: "#ffffff",
		},
		dark: side{
			base: [13]string{"#000000", "#000000", "#0a0a0a", "#1c1c1c", "#ffffff", "#ffffff", "#e0e0e0", "#6aa8ff", "#3dff8a", "#ffd23d", "#ff6b6b", "#3df5e0", "#000000"},
			ansi: []string{"#000000", "#ff6b6b", "#3dff8a", "#ffd23d", "#6aa8ff", "#ff8cff", "#3df5e0", "#e0e0e0",
				"#bdbdbd", "#ff8080", "#66ff9f", "#ffe066", "#8cbcff", "#ffa8ff", "#66fff0", "#ffffff"},
			selBG: "#ffffff", selFG: "#000000",
		},
	},
}
