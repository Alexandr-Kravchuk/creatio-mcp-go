package main

import (
	"context"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sync-pages: clio's PageSyncTool. Pages that fail the offline checks are answered before the environment is
// resolved; an unusable environment fails only the pages still to be saved.
func init() {
	registerTool(map[string]any{"name": "sync-pages"}, func(ctx context.Context, envs *environments, args map[string]any) (*mcp.CallToolResult, error) {
		input := pageToolArgs{tool: "sync-pages", args: args}
		request := creatio.PageSyncRequest{EnvironmentName: pageWriteArgText(args, "environment-name")}
		validate, verify := input.flag("validate"), input.flag("verify")
		request.Validate, request.Verify = validate == nil || *validate, verify != nil && *verify
		request.OutputDirectory = input.text("output-directory")
		if request.Pages = input.pages(); input.err != nil {
			return nil, input.err
		}
		client, failure, err := envs.resolve("sync-pages", args, scopeName)
		if err != nil {
			return nil, err
		}
		results := creatio.PageSyncPrepass(request)
		if failure != nil {
			return structuredToolResult(creatio.PageSyncFillPending(results, request, redacted(failure))), nil
		}
		return structuredToolResult(client.SyncPages(ctx, request, results)), nil
	}, withAnnotations(toolAnnotations{ReadOnly: false, Destructive: true, Idempotent: false, OpenWorld: false}))
}
