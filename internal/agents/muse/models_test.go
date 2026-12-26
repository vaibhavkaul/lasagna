package muse_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/agents"
	"github.com/vaibhavkaul/lasagna/internal/agents/muse"
)

func TestModelsUsesActiveFooterAndLocalCatalog(t *testing.T) {
	const screen = `
── Voice input (⌥ + v to start) ───────────────
❯ /goal pins a session objective with a progress bar
─────────────────────────────────────────────
  Muse Spark · high · ~/.lasagna/work/w-1234 · Auto-review


`
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	catalog := filepath.Join(data, "muse", "model-catalog")
	if err := os.MkdirAll(catalog, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(catalog, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("primary.json", `{"schema_version":3,"rows":[
		{"model_id":"muse-wonder-1.0","display_label":"Muse Wonder","visibility":"visible"},
		{"model_id":"muse-spark-1.3","display_label":"Muse Spark","visibility":"visible"},
		{"model_id":"muse-image-2.0","display_label":"Muse Image","visibility":"hidden"},
		{"model_id":"muse-spark-1.3","visibility":"visible"},
		{"model_id":"not a slug","visibility":"visible"},
		{"model_id":"muse-ember-1.1","visibility":"visible"}
	]}`)
	write("other.json", `{"schema_version":3,"rows":[{"model_id":"other-provider-1","visibility":"visible"}]}`)
	write("broken.json", `{"schema_version":3`)
	current, choices := muse.Models(t.TempDir(), screen)
	want := []agents.ModelChoice{
		{ID: "muse-wonder-1.0", Label: "Muse Wonder"},
		{ID: "muse-spark-1.3", Label: "Muse Spark"},
		{ID: "muse-ember-1.1", Label: "muse-ember-1.1"},
	}
	if current != "muse-spark-1.3" || !reflect.DeepEqual(choices, want) {
		t.Fatalf("Models = %q, %+v, want muse-spark-1.3, %+v", current, choices, want)
	}
	if active, choices := muse.Models(t.TempDir(), strings.Replace(screen, "Muse Spark", "echo", 1)); active != "echo" || len(choices) != 0 {
		t.Errorf("echo Models = %q, %+v", active, choices)
	}
	if active, choices := muse.Models(t.TempDir(), "some output\n  Muse Spark · high · ~/work · Auto-review"); active != "" || len(choices) != 0 {
		t.Errorf("missing composer rule Models = %q, %+v", active, choices)
	}
	write("ambiguous.json", `{"schema_version":3,"rows":[{"model_id":"ambiguous","display_label":"Muse Spark","visibility":"visible"}]}`)
	if active, choices := muse.Models(t.TempDir(), screen); active != "Muse Spark" || len(choices) != 0 {
		t.Errorf("conflicting catalogs Models = %q, %+v", active, choices)
	}
}

func TestMuseModelCommand(t *testing.T) {
	if got := muse.ModelCommand("muse-spark-1.3"); got != "/model muse-spark-1.3" {
		t.Errorf("ModelCommand = %q", got)
	}
	for _, id := range []string{"", "-flag", "two words", "model\n/quit", "model\x1b"} {
		if got := muse.ModelCommand(id); got != "" {
			t.Errorf("ModelCommand(%q) = %q", id, got)
		}
	}
}

func TestMuseReadyANSIPreservesDrafts(t *testing.T) {
	const gray = "\x1b[38;2;103;108;116m"
	const goal = "/goal pins a session objective with a progress bar"
	const fork = "/fork branches the conversation from the latest point"
	for _, tc := range []struct {
		name, prompt string
		want         bool
	}{
		{"blank", "\x1b[36m❯\x1b[0m", true},
		{"known gray goal hint", "\x1b[36m❯ \x1b[0m" + gray + goal + "\x1b[0m", true},
		{"known gray fork hint", "❯ " + gray + fork + "\x1b[0m", true},
		{"same text without style", "❯ " + goal, false},
		{"same text in draft color", "❯ \x1b[38;2;255;255;255m" + goal + "\x1b[0m", false},
		{"same text with gray reset before hint", "❯ " + gray + "\x1b[0m" + goal, false},
		{"gray arbitrary draft", "❯ " + gray + "example draft" + "\x1b[0m", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			screen := "── Voice input (⌥ + v to start) ─────────────\n" + tc.prompt + "\n─────────────────\n  muse-spark-1.3 · high · ~/work · Auto-review\n\x1b[0m\n"
			if got := muse.ChatReadyANSI(screen); got != tc.want {
				t.Errorf("ChatReadyANSI = %v, want %v", got, tc.want)
			}
		})
	}
}
