package chat

import (
	"bytes"
	"encoding/json"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

const ArtifactPresentationTool = "mcp__lasagna__artifact_present"

// ArtifactPresentation reads private input fields from the presentation tool.
// The daemon checks the call outcome and validates the destination.
func ArtifactPresentation(tool string, raw json.RawMessage) *api.PresentArtifact {
	if tool != ArtifactPresentationTool || len(raw) > 32<<10 {
		return nil
	}
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '"' {
		var encoded string
		if json.Unmarshal(raw, &encoded) != nil {
			return nil
		}
		raw = json.RawMessage(encoded)
	}
	var presentation api.PresentArtifact
	if json.Unmarshal(raw, &presentation) != nil || presentation.Path == "" && presentation.URL == "" {
		return nil
	}
	return &presentation
}
