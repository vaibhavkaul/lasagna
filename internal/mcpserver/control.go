package mcpserver

import (
	"context"
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/vaibhavkaul/lasagna/internal/api"
)

func addPreviewControl(s *mcp.Server, backend func(context.Context) Backend, id string) {
	mcp.AddTool(s, &mcp.Tool{
		Name: "preview_control",
		Description: "Request one test step in this work's local Mac browser preview or selected desktop test window. " +
			"The user must enable control in the Mac app and approve every step. Start with observe to get viewport dimensions and targets. " +
			"Use click or type with viewport x/y, type with single-line replacement text, and scroll with a signed vertical pixel delta. " +
			"Observe can return an image. Stop when access is denied or ends.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, action api.ControlAction) (*mcp.CallToolResult, api.ControlView, error) {
		out, err := backend(ctx).ControlStep(id, action)
		if err != nil {
			return nil, api.ControlView{}, err
		}
		if len(out.Screenshot) == 0 {
			return nil, out.ControlView, nil
		}
		view, err := json.Marshal(out.ControlView)
		if err != nil {
			return nil, api.ControlView{}, err
		}
		res := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: string(view)},
			&mcp.ImageContent{
				Data: out.Screenshot, MIMEType: "image/png",
				Annotations: &mcp.Annotations{Audience: []mcp.Role{"assistant"}},
			},
		}}
		return res, out.ControlView, nil
	})
}
