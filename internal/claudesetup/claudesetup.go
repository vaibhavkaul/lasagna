// Package claudesetup gets a Lasagna machine's Claude Code past its first
// run, so agents there start straight away.
package claudesetup

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// onboardingKeys are what Claude Code's first run asks for (the theme, then
// a trust screen of its own) and records in ~/.claude.json.
var onboardingKeys = []string{"theme", "lastOnboardingVersion"}

// SkipOnboarding marks a machine's ~/.claude.json as past Claude Code's
// first run, so agents there start straight away: hasCompletedOnboarding,
// and the theme and onboarding version from mac (this Mac's ~/.claude.json),
// dark when this Mac has no theme. Keys the machine already has are kept.
func SkipOnboarding(current, mac []byte) ([]byte, error) {
	cur := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(current)) > 0 {
		if err := json.Unmarshal(current, &cur); err != nil {
			return nil, fmt.Errorf("the machine's .claude.json isn't JSON: %w", err)
		}
	}
	from := map[string]json.RawMessage{}
	_ = json.Unmarshal(mac, &from)
	if _, ok := from["theme"]; !ok {
		from["theme"] = json.RawMessage(`"dark"`)
	}
	cur["hasCompletedOnboarding"] = json.RawMessage("true")
	for _, k := range onboardingKeys {
		if _, have := cur[k]; !have && from[k] != nil {
			cur[k] = from[k]
		}
	}
	return json.MarshalIndent(cur, "", "  ")
}
