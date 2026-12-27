package muse

import (
	"regexp"
	"strings"
)

// A single background job adds two rows between the bottom rule and
// the model footer. The highlighted dock owns the keyboard until deselected.
var taskRow = regexp.MustCompile(`^└ [◆◇◈] (.+?)  +running\s+(?:[0-9]+[hms]\s*)+$`)

func TaskDock(screen string) (name string, selected bool) {
	lines := strings.Split(strings.TrimRight(screen, " \t\r\n"), "\n")
	n := len(lines)
	if n < 6 || footerModel(lines[n-1]) == "" || !composerRule(strings.TrimSpace(lines[n-4])) || !composerHeader(strings.TrimSpace(lines[n-6])) {
		return "", false
	}
	match := taskRow.FindStringSubmatch(strings.TrimSpace(lines[n-2]))
	if match == nil {
		return "", false
	}
	switch strings.TrimSpace(lines[n-3]) {
	case "main · ↓ to select":
		return match[1], false
	case "main · Enter to view · x to stop":
		return match[1], true
	}
	return "", false
}

// Remove only a recognized inactive task dock. Keep the original ANSI
// prompt bytes for the separate placeholder/draft check.
func withoutTaskDock(screen, plain string) string {
	if name, selected := TaskDock(plain); name == "" || selected {
		return screen
	}
	lines := strings.Split(strings.TrimRight(screen, " \t\r\n"), "\n")
	n := len(lines)
	if n < 6 {
		return screen
	}
	lines[n-3] = lines[n-1]
	return strings.Join(lines[:n-2], "\n")
}
