package muse

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/agents"
)

var modelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]*$`)

func museDataDirectory(home string) string {
	if data := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return filepath.Join(data, "muse")
	}
	if !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, ".local", "share", "muse")
}

func footerModel(footer string) string {
	parts := strings.Split(strings.TrimSpace(footer), " · ")
	if len(parts) < 3 || parts[0] == "" || parts[len(parts)-1] == "" {
		return ""
	}
	workspace := parts[len(parts)-2]
	if !strings.HasPrefix(workspace, "/") && !strings.HasPrefix(workspace, "~/") && workspace != "~" {
		return ""
	}
	return parts[0]
}

type catalogRow struct {
	ID         string `json:"model_id"`
	Label      string `json:"display_label"`
	Visibility string `json:"visibility"`
}

// Models returns the active model from the Muse footer and the selectable
// entries in its cached catalog. Without a matching catalog the footer still
// identifies the current model. The catalog on disk can lag the provider.
func Models(home, screen string) (current string, choices []agents.ModelChoice) {
	// The real footer sits below the composer's closing rule. This rule also
	// remains visible when the input contains a draft.
	screen = withoutTaskDock(screen, screen)
	previous, footer, found := trimLastLine(strings.TrimRight(screen, " \t\r\n"))
	if !found || !composerRule(strings.TrimSpace(previous)) {
		return "", nil
	}
	current = footerModel(footer)
	dir := museDataDirectory(home)
	if current == "" || dir == "" {
		return current, nil
	}
	dir = filepath.Join(dir, "model-catalog")
	files, err := os.ReadDir(dir)
	if err != nil {
		return current, nil
	}
	active := ""
	for _, file := range files {
		if !file.Type().IsRegular() || filepath.Ext(file.Name()) != ".json" {
			continue
		}
		rows := readModelCatalog(filepath.Join(dir, file.Name()))
		match, entries := modelChoices(current, rows)
		if match == "" {
			continue
		}
		// The footer has no provider/profile ID. Avoid offering models from
		// another catalog if more than one contains the active label or ID.
		if active != "" {
			return current, nil
		}
		active, choices = match, entries
	}
	if active != "" {
		current = active
	}
	return current, choices
}

func trimLastLine(screen string) (previous, last string, found bool) {
	end := strings.LastIndexByte(screen, '\n')
	if end < 0 {
		return "", "", false
	}
	start := strings.LastIndexByte(screen[:end], '\n') + 1
	return screen[start:end], screen[end+1:], true
}

func readModelCatalog(path string) []catalogRow {
	var catalog struct {
		Version int          `json:"schema_version"`
		Rows    []catalogRow `json:"rows"`
	}
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &catalog) != nil || catalog.Version != 3 {
		return nil
	}
	return catalog.Rows
}

func modelChoices(current string, rows []catalogRow) (string, []agents.ModelChoice) {
	match := ""
	var entries []agents.ModelChoice
	seen := map[string]bool{}
	for _, row := range rows {
		if !modelID.MatchString(row.ID) {
			continue
		}
		if row.ID == current || row.Label == current {
			if match != "" && match != row.ID {
				return "", nil
			}
			match = row.ID
		}
		if row.Visibility != "visible" || seen[row.ID] {
			continue
		}
		label := row.Label
		if label == "" {
			label = row.ID
		}
		seen[row.ID] = true
		entries = append(entries, agents.ModelChoice{ID: row.ID, Label: label})
	}
	return match, entries
}

// ModelCommand uses Muse's native slash command to select a model without
// starting a model turn. Only plain catalog identifiers are accepted.
func ModelCommand(id string) string {
	if !modelID.MatchString(id) {
		return ""
	}
	return "/model " + id
}
