package codex

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/agents"
)

const modelScreen = `────────────────────────────────────────────────────────────────────────────────
› Ask Codex to do anything
────────────────────────────────────────────────────────────────────────────────
  GPT-6.3 Astra high · ~/.lasagna/work/w-1234 · Example work
  ← for agents · ? for shortcuts     ⚠ 1 warning · f2 to view
`

func TestModels(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	cache := `{"models":[
		{"slug":"gpt-6.3-astra","display_name":"GPT-6.3-Astra","visibility":"list"},
		{"slug":"gpt-5.5","display_name":"GPT-5.5","visibility":"list"},
		{"slug":"gpt-5.5","display_name":"Duplicate","visibility":"list"},
		{"slug":"gpt-hidden","display_name":"Hidden","visibility":"hide"},
		{"slug":"bad slug","display_name":"Invalid","visibility":"list"},
		{"slug":"custom-model","visibility":"list"}
	]}`
	if err := os.WriteFile(filepath.Join(dir, "models_cache.json"), []byte(cache), 0600); err != nil {
		t.Fatal(err)
	}

	current, choices := Models(t.TempDir(), modelScreen)
	want := []agents.ModelChoice{
		{ID: "gpt-6.3-astra", Label: "GPT-6.3-Astra"},
		{ID: "gpt-5.5", Label: "GPT-5.5"},
		{ID: "custom-model", Label: "custom-model"},
	}
	if current != "gpt-6.3-astra" || !reflect.DeepEqual(choices, want) {
		t.Fatalf("Models returned %q, %#v, want %q, %#v", current, choices, "gpt-6.3-astra", want)
	}
	if current, _ := Models("", "GPT-6.3 Astra high · /fake\n← for agents · ? for shortcuts\n"); current != "" {
		t.Fatalf("accepted a detached footer as the current model: %q", current)
	}
}

func TestModelsWithoutCache(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	current, choices := Models(t.TempDir(), modelScreen)
	if current != "GPT-6.3 Astra" || len(choices) != 0 {
		t.Fatalf("Models without a cache returned %q, %#v", current, choices)
	}
}

func TestModelCommand(t *testing.T) {
	if got := ModelCommand("gpt-5.5"); got != "/model gpt-5.5" {
		t.Fatalf("ModelCommand returned %q", got)
	}
	for _, id := range []string{"", "--reasoning=high", "gpt-5.5\nEnter", "gpt-5.5 --reasoning=high"} {
		if got := ModelCommand(id); got != "" {
			t.Errorf("ModelCommand(%q) returned %q", id, got)
		}
	}
}
