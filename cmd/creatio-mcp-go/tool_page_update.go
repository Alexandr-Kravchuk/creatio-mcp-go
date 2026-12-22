package main

import (
	"context"
	"slices"
	"strings"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// update-page: clio's PageUpdateTool. The body is checked first; then the .clio-pages baseline arms the
// conflict check, the command saves, and the baseline is refreshed from the post-save checksum.
func init() {
	registerTool(map[string]any{"name": "update-page"}, withPageArgNames(func(ctx context.Context, envs *environments, args map[string]any) (*mcp.CallToolResult, error) {
		input := pageToolArgs{tool: "update-page", args: args}
		on := func(name string, absent bool) bool {
			if value := input.flag(name); value != nil {
				return *value
			}
			return absent
		}
		request := creatio.PageUpdateRequest{SchemaName: input.text("schema-name"), Body: input.text("body"), BodyFile: input.text("body-file"),
			DryRun: on("dry-run", false), Resources: input.text("resources"), OptionalProperties: input.text("optional-properties"),
			Mode: input.text("mode"), TargetPackageUID: input.text("target-package-uid"), TargetSchemaUID: input.text("target-schema-uid"),
			Force: on("force", false), Validate: on("validate", true), ExpectedChecksum: strings.TrimSpace(input.text("checksum")),
			EnvironmentName: pageWriteArgText(args, "environment-name"), EnvironmentURI: pageWriteArgText(args, "uri"), NotifyDesignerPresence: true}
		outputDirectory, verify, includeOperations := input.text("output-directory"), on("verify", false), input.flag("include-operations")
		if input.err != nil {
			return nil, input.err
		}
		client, failure, err := envs.resolve("update-page", args, scopeDirect)
		if err != nil {
			return nil, err
		}
		response, err := updatePage(ctx, client, failure, &request, outputDirectory, verify, includeOperations)
		if err != nil {
			return nil, err
		}
		return structuredToolResult(response), nil
	}, "schema-name", "body", "body-file", "dry-run", "resources", "optional-properties", "mode", "target-package-uid", "target-schema-uid", "force", "validate", "checksum", "output-directory", "verify", "include-operations"), withAnnotations(toolAnnotations{ReadOnly: false, Destructive: true, Idempotent: false, OpenWorld: false}))
}

func updatePage(ctx context.Context, client *creatio.Client, failure error, request *creatio.PageUpdateRequest,
	outputDirectory string, verify bool, includeOperations *bool) (creatio.PageUpdateResponse, error) {
	preflight, err := creatio.PageUpdateCheck(ctx, creatio.PageWriteTarget{Client: client, Failure: failure}, request)
	if err != nil {
		return creatio.PageUpdateResponse{}, err
	}
	if preflight.Failure != nil {
		preflight.Failure.MarkDryRunFailure(request.DryRun, request.SchemaName)
		return *preflight.Failure, nil
	}
	// The baseline is armed before the environment is resolved, so its diagnostics survive an unusable environment.
	metaPath, refresh, baselineWarning := client.ArmPageBaseline(request, outputDirectory)
	var response creatio.PageUpdateResponse
	if failure != nil {
		response.Error = redacted(failure)
	} else {
		if err := client.InPageQueue(ctx, func() {
			response = client.UpdatePage(ctx, request)
			if response.Success && verify {
				client.VerifyPage(ctx, request.SchemaName, includeOperations, &response)
			}
		}); err != nil {
			return response, err
		}
	}
	creatio.AttachPageWriteDigest(request, &response)
	if response.ContentValidationFailure {
		response.Error = creatio.PageWithEscapeHatch(response.Error)
	}
	refreshWarning := ""
	if (refresh || request.ConditionalBaselineApplied()) && response.Success && !request.DryRun {
		refreshWarning = creatio.RefreshPageBaseline(metaPath, request, &response)
	}
	response.Warnings = slices.Concat(preflight.Warnings, response.Warnings, preflight.LintWarnings)
	for _, warning := range []string{creatio.PageBaselineWarning(baselineWarning, request, response.Success), refreshWarning} {
		if strings.TrimSpace(warning) != "" {
			response.Warnings = append(response.Warnings, warning)
		}
	}
	request.FinishPageWarnings(&response)
	response.MarkDryRunFailure(request.DryRun, request.SchemaName)
	return response, nil
}

// pageWriteArgText reads a string argument from the flat or wrapped arguments, or "" when absent.
func pageWriteArgText(args map[string]any, name string) string {
	if wrapped, ok := args["args"].(map[string]any); ok {
		if value, ok := wrapped[name].(string); ok {
			return value
		}
	}
	value, _ := args[name].(string)
	return value
}
