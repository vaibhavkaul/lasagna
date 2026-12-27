package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func TestArtifactPresentedVersion(t *testing.T) {
	artifact := api.ChatArtifact{ID: "abc", Revision: 3, Title: "private", Name: "file.html", Size: 42}
	text, err := json.MarshalIndent(artifact, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	envelope := func(text string, isError bool) json.RawMessage {
		raw, err := json.Marshal(map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": isError})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	want := api.ChatArtifact{ID: "abc", Revision: 3}
	got := ArtifactPresentedVersion(ArtifactPresentationTool, envelope(string(text), false))
	if got == nil || *got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for _, tc := range []struct {
		name, tool string
		raw        json.RawMessage
	}{
		{"other tool", "mcp__other__artifact_present", envelope(string(text), false)},
		{"error", ArtifactPresentationTool, envelope(string(text), true)},
		{"missing id", ArtifactPresentationTool, envelope(`{"revision":1}`, false)},
		{"missing revision", ArtifactPresentationTool, envelope(`{"id":"abc"}`, false)},
		{"negative revision", ArtifactPresentationTool, envelope(`{"id":"abc","revision":-1}`, false)},
		{"url", ArtifactPresentationTool, envelope(`{"id":"abc","revision":1,"url":"https://example.org"}`, false)},
		{"invalid text", ArtifactPresentationTool, envelope("not JSON", false)},
		{"oversize", ArtifactPresentationTool, envelope(string(text)+strings.Repeat(" ", 32<<10), false)},
		{"wrong block", ArtifactPresentationTool, json.RawMessage(`{"content":[{"type":"resource","text":"{}"}]}`)},
		{"multiple blocks", ArtifactPresentationTool, json.RawMessage(`{"content":[{"type":"text","text":"{}"},{"type":"text","text":"{}"}]}`)},
		{"bare artifact", ArtifactPresentationTool, text},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ArtifactPresentedVersion(tc.tool, tc.raw); got != nil {
				t.Fatalf("unexpected %+v", got)
			}
		})
	}
	encoded, _ := json.Marshal(string(text))
	for _, raw := range []json.RawMessage{encoded, json.RawMessage(`[{"type":"text","text":` + string(encoded) + `}]`)} {
		if got := claudeArtifactPresentedVersion(ArtifactPresentationTool, raw); got == nil || *got != want {
			t.Fatalf("Claude result %s: %+v", raw, got)
		}
	}
}
