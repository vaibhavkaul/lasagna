package codex

import (
	"strings"
	"testing"
)

func TestBorderlessComposer(t *testing.T) {
	const prompt = "\x1b[1m›\x1b[0m \x1b[2mAsk Codex to do anything\x1b[0m"
	const screen = "\n\n" + prompt + "\n\n" +
		"  Fixture model medium · /tmp/work · Test work\n" +
		"  ← for agents · ? for shortcuts     ⚠ 1 warning · f2 to view\n"
	if !ChatReadyANSI(screen) || !MessageReadyANSI(screen, 2) {
		t.Fatal("borderless composer with the painted placeholder should be ready")
	}
	if MessageReadyANSI(screen, 1) {
		t.Fatal("composer accepted input with the cursor on the wrong row")
	}
	working := "• Working (1s • esc to interrupt)\n" + screen
	if InterruptReadyANSI(screen, 2) || !InterruptReadyANSI(working, 3) || InterruptReadyANSI(working, 2) || InterruptReadyANSI(strings.Replace(working, "Ask Codex", "Draft", 1), 3) {
		t.Fatal("interrupt must require an active turn and empty composer")
	}
	if ChatReadyANSI(working) || !MessageReadyANSI(working, 3) {
		t.Fatal("working composer should permit follow-ups only")
	}
	for _, check := range []struct {
		name, screen string
	}{
		{"draft matching the hint", strings.Replace(screen, "\x1b[2m", "", 1)},
		{"draft alongside the hint", strings.Replace(screen, "Ask Codex", "Draft Ask Codex", 1)},
		{"approval", "Would you like to run this command?\n" + screen},
		{"missing status", strings.Replace(screen, " · /tmp/work · Test work", "", 1)},
	} {
		t.Run(check.name, func(t *testing.T) {
			if ChatReadyANSI(check.screen) {
				t.Fatal("unsafe composer accepted")
			}
		})
	}
}
