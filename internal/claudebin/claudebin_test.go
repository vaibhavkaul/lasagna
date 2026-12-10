package claudebin

import (
	"strings"
	"testing"
)

// fake is a machine's claudes: each path that exists, where it really
// points, which are quarantined, and what --version prints.
type fake struct {
	exists      map[string]bool
	real        map[string]string
	quarantined map[string]bool
	shell       string
	t           *testing.T
}

func (m fake) finder(pathEnv string) Finder {
	return Finder{
		Home:       "/Users/sam",
		PathEnv:    pathEnv,
		Executable: func(p string) bool { return m.exists[p] },
		LoginShell: func() string { return m.shell },
		RealPath: func(p string) string {
			if r, ok := m.real[p]; ok {
				return r
			}
			return p
		},
		RunVersion: func(p string) string {
			if m.quarantined[m.real[p]] {
				m.t.Fatalf("ran quarantined %s, which may never return", p)
			}
			return "1.0.0 (Claude Code)"
		},
		Quarantined: func(p string) bool { return m.quarantined[p] },
	}
}

// The native install wins, then the daemon's PATH in order, then the
// login shell's answer.
func TestResolveOrder(t *testing.T) {
	native := "/Users/sam/.local/bin/claude"
	m := fake{t: t, exists: map[string]bool{native: true, "/opt/homebrew/bin/claude": true, "/usr/local/bin/claude": true, "/Users/sam/bin/claude": true},
		shell: "/Users/sam/bin/claude"}
	path := "/usr/bin:/opt/homebrew/bin:/usr/local/bin"
	for _, step := range []struct {
		drop, want string
	}{
		{"", native},
		{native, "/opt/homebrew/bin/claude"},
		{"/opt/homebrew/bin/claude", "/usr/local/bin/claude"},
		{"/usr/local/bin/claude", "/Users/sam/bin/claude"},
		{"/Users/sam/bin/claude", ""},
	} {
		delete(m.exists, step.drop)
		if got := m.finder(path).Resolve(); got != step.want {
			t.Fatalf("without %s: resolved %q, want %q", step.drop, got, step.want)
		}
	}
}

// Two installs with different versions are reported with how to remove
// the Homebrew one; a quarantined claude is reported with the xattr fix,
// and isn't run to read its version.
func TestCheckFindsDuplicateAndQuarantine(t *testing.T) {
	native, brew := "/Users/sam/.local/bin/claude", "/opt/homebrew/bin/claude"
	cask := "/opt/homebrew/Caskroom/claude-code/2.0.14/claude"
	m := fake{t: t,
		exists:      map[string]bool{native: true, brew: true},
		real:        map[string]string{native: "/Users/sam/.local/share/claude/versions/2.1.341", brew: cask},
		quarantined: map[string]bool{cask: true},
	}
	in := m.finder("/opt/homebrew/bin:/usr/bin").Check()
	if in.Path != native || in.Version != "2.1.341" {
		t.Fatalf("uses %s %s, want the native 2.1.341", in.Path, in.Version)
	}
	if len(in.Issues) != 1 || !strings.Contains(in.Issues[0].Problem, brew+" (2.0.14)") ||
		!strings.Contains(in.Issues[0].Fix, "brew uninstall --cask claude-code") {
		t.Fatalf("issues = %+v, want the duplicate cask with brew's uninstall", in.Issues)
	}

	// Only the quarantined cask: it's used, and flagged.
	delete(m.exists, native)
	in = m.finder("/opt/homebrew/bin:/usr/bin").Check()
	if in.Path != brew || len(in.Issues) != 1 ||
		in.Issues[0].Fix != "xattr -d com.apple.quarantine "+cask {
		t.Fatalf("got %+v, want %s flagged with the xattr fix", in, brew)
	}

	// The same version twice is fine.
	m.exists[native] = true
	m.quarantined = nil
	m.real[brew] = "/opt/claude/versions/2.1.341"
	if in = m.finder("/opt/homebrew/bin").Check(); len(in.Issues) != 0 {
		t.Fatalf("same version twice: issues %+v, want none", in.Issues)
	}
}
