package codex

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/vaibhavkaul/lasagna/internal/agents"
)

var modelSlug = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,127}$`)

// Models reads the current model from the live TUI and lists the visible
// models in Codex's local cache. A missing cache leaves the choices empty.
func Models(home, screen string) (current string, choices []agents.ModelChoice) {
	displayed := modelInFooter(screen)
	current = displayed
	displayKey := modelLabelKey(displayed)
	var labelMatch string
	var exact, ambiguous bool
	seen := make(map[string]bool)
	for _, model := range cachedModels(codexStateDir(home)) {
		if !modelSlug.MatchString(model.Slug) {
			continue
		}
		if displayed != "" {
			if strings.EqualFold(displayed, model.Slug) {
				current = model.Slug
				exact = true
			} else if displayKey == modelLabelKey(model.Label) || displayKey == modelLabelKey(model.Slug) {
				if labelMatch != "" && labelMatch != model.Slug {
					ambiguous = true
				}
				labelMatch = model.Slug
			}
		}
		if model.Visibility != "list" || seen[model.Slug] {
			continue
		}
		seen[model.Slug] = true
		label := strings.TrimSpace(model.Label)
		if label == "" {
			label = model.Slug
		}
		choices = append(choices, agents.ModelChoice{ID: model.Slug, Label: label})
	}
	if !exact && !ambiguous && labelMatch != "" {
		current = labelMatch
	}
	return current, choices
}

func modelLabelKey(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(value), "-"))
}

type cachedModel struct {
	Slug       string `json:"slug"`
	Label      string `json:"display_name"`
	Visibility string `json:"visibility"`
}

func cachedModels(dir string) []cachedModel {
	if dir == "" {
		return nil
	}
	f, err := os.Open(filepath.Join(dir, "models_cache.json"))
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 8<<20))
	if err != nil {
		return nil
	}
	var cache struct {
		Models []cachedModel `json:"models"`
	}
	if json.Unmarshal(data, &cache) != nil {
		return nil
	}
	return cache.Models
}

func modelInFooter(screen string) string {
	lines := strings.Split(strings.TrimRight(screen, "\r\n \t"), "\n")
	last := len(lines) - 1
	if composerFooter.MatchString(strings.TrimSpace(lines[last])) {
		last--
	}
	if last < 3 || !composerRule(lines[last-1]) {
		return ""
	}
	model, location, ok := strings.Cut(strings.TrimSpace(lines[last]), " · ")
	if !ok || (!strings.HasPrefix(location, "/") && !strings.HasPrefix(location, "~/") && location != "~" && !strings.HasPrefix(location, "~ · ")) {
		return ""
	}
	model = strings.TrimSpace(model)
	i := strings.LastIndexByte(model, ' ')
	if i < 0 {
		return ""
	}
	name := strings.TrimSpace(model[:i])
	switch model[i+1:] {
	case "default", "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent":
	default:
		return ""
	}
	if !modelSlug.MatchString(modelLabelKey(name)) {
		return ""
	}
	for i := last - 2; i > 0 && !composerRule(lines[i]); i-- {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "›") && composerRule(lines[i-1]) {
			return name
		}
	}
	return ""
}

// ModelCommand selects the model for the current TUI session. With no
// reasoning override, Codex applies the selected model's default effort.
func ModelCommand(id string) string {
	if !modelSlug.MatchString(id) {
		return ""
	}
	return "/model " + id
}
