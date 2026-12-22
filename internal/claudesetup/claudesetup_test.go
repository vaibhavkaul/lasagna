package claudesetup

import (
	"encoding/json"
	"testing"
)

// A machine's Claude Code skips its first run: onboarding done, this Mac's
// theme (dark when it has none), and what the machine already has kept.
func TestSkipOnboarding(t *testing.T) {
	got := map[string]any{}
	out, err := SkipOnboarding([]byte(`{"userID":"u1","theme":"light"}`), []byte(`{"theme":"dark-daltonized","lastOnboardingVersion":"2.1.0"}`))
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(out, &got)
	if got["hasCompletedOnboarding"] != true || got["theme"] != "light" || got["lastOnboardingVersion"] != "2.1.0" || got["userID"] != "u1" {
		t.Errorf("kept and copied: %v", got)
	}
	out, _ = SkipOnboarding(nil, []byte(`{}`))
	got = map[string]any{}
	_ = json.Unmarshal(out, &got)
	if got["theme"] != "dark" || got["hasCompletedOnboarding"] != true {
		t.Errorf("fresh machine: %v", got)
	}
}
