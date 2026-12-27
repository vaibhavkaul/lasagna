package muse_test

import (
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/agents/muse"
)

func TestComposerVoiceAndCollapsedOutputWithDimmedHint(t *testing.T) {
	const hint = "Start a message with ! to run a shell command yourself"
	const screen = "\x1b[2m── \x1b[0mVoice input (⌥ + v to start) · ctrl+o to expand\x1b[2m ──────\n" +
		"\x1b[0m❯ \x1b[2m" + hint + "\x1b[0m\n" +
		"\x1b[2m──────────────────────────────────────────\n" +
		"\x1b[0m  fixture · high · /tmp/work · Auto-review\n"
	active := "◆ Running command — running (3s · esc to interrupt)\n└ (ctrl+alt+b to send to background)\n\n" + screen
	if muse.InterruptReadyANSI(screen) || !muse.InterruptReadyANSI(active) || muse.InterruptReadyANSI(strings.Replace(active, hint, "draft", 1)) {
		t.Fatal("unsafe interrupt affordance")
	}
	if !muse.ChatReadyANSI(screen) {
		t.Fatal("expected the dimmed shell hint to be ready")
	}
	for _, check := range []struct {
		name, screen string
	}{
		{"draft matching the hint", strings.Replace(screen, "❯ \x1b[2m", "❯ ", 1)},
		{"unknown hint", strings.Replace(screen, hint, "fixture draft", 1)},
		{"confirmation", screen + "Press Enter to confirm\n"},
		{"working", "Working (esc to interrupt)\n" + screen},
	} {
		t.Run(check.name, func(t *testing.T) {
			if muse.ChatReadyANSI(check.screen) {
				t.Fatal("unsafe composer accepted")
			}
		})
	}
}

func TestLinuxPaletteHintAfterToolUse(t *testing.T) {
	const hint = "Start a message with ! to run a shell command yourself"
	const gray = "\x1b[38;5;242m"
	const idle = "\x1b[2m" + gray + "── \x1b[0m" + gray + "ctrl+o to expand\x1b[2m ──────────\n" +
		"\x1b[0m\x1b[38;5;214m❯ " + gray + hint + "\x1b[39m\n" +
		"\x1b[2m" + gray + "─────────────────────\n" +
		"\x1b[0m" + gray + "  \x1b[38;5;75mmuse-wonder-1.0\x1b[38;5;246m · max · ~/work · Auto-review\x1b[39m\n\n"
	if !muse.ChatReadyANSI(idle) {
		t.Fatal("empty 256-color Muse composer blocked")
	}
	for _, screen := range []string{
		strings.Replace(idle, hint, "actual draft", 1),
		strings.Replace(idle, gray+hint, hint, 1),
		strings.Replace(idle, gray+hint, "\x1b[38;5;252m"+hint, 1),
		strings.Replace(idle, hint, hint+"\x1b[0m more", 1),
		"◆ Working (esc to interrupt)\n" + idle,
	} {
		if muse.ChatReadyANSI(screen) {
			t.Fatal("accepted input over a draft or active command")
		}
	}
}
