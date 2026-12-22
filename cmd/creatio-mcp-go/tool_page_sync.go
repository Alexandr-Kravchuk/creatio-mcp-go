package main

import (
	"context"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sync-pages: clio's PageSyncTool. Pages that fail the body checks are answered before the environment is
// needed; an unusable environment fails only the pages still to be saved.
func init() {
	registerTool(map[string]any{"name": "sync-pages"}, withPageArgNames(func(ctx context.Context, envs *environments, args map[string]any) (*mcp.CallToolResult, error) {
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
		batch, err := creatio.NewPageSyncBatch(ctx, creatio.PageWriteTarget{Client: client, Failure: failure}, request)
		if err != nil {
			return nil, err
		}
		if failure != nil {
			return structuredToolResult(batch.Fail(redacted(failure))), nil
		}
		return structuredToolResult(batch.Save(ctx)), nil
	}, "pages", "validate", "verify", "output-directory"), withAnnotations(toolAnnotations{ReadOnly: false, Destructive: true, Idempotent: false, OpenWorld: false}))
}
