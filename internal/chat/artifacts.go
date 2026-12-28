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

// ArtifactPresentedVersion reads the single text block returned by the
// presentation tool. Only the version reference is retained for the daemon.
func ArtifactPresentedVersion(tool string, raw json.RawMessage) *api.ChatArtifact {
	if tool != ArtifactPresentationTool || len(raw) == 0 || len(raw) > 32<<10 {
		return nil
	}
	var result struct {
		IsError bool `json:"isError"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &result) != nil || result.IsError || len(result.Content) != 1 || result.Content[0].Type != "text" {
		return nil
	}
	return ArtifactVersionText(result.Content[0].Text)
}

// ArtifactVersionText reads a possible revision reference from a raw task
// result. It is usable only after joining a successful artifact_present call.
func ArtifactVersionText(text string) *api.ChatArtifact {
	if len(text) > 32<<10 {
		return nil
	}
	var artifact struct {
		ID       string `json:"id"`
		URL      string `json:"url"`
		Revision int    `json:"revision"`
	}
	if json.Unmarshal([]byte(text), &artifact) != nil || artifact.ID == "" || artifact.URL != "" || artifact.Revision <= 0 {
		return nil
	}
	return &api.ChatArtifact{ID: artifact.ID, Revision: artifact.Revision}
}

// Claude records a tool result as a string or a list of content blocks,
// without the MCP response envelope.
func claudeArtifactPresentedVersion(tool string, raw json.RawMessage) *api.ChatArtifact {
	if tool != ArtifactPresentationTool || len(raw) == 0 || len(raw) > 32<<10 {
		return nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return ArtifactVersionText(text)
	}
	return ArtifactPresentedVersion(tool, append(append(json.RawMessage(`{"content":`), raw...), '}'))
}
