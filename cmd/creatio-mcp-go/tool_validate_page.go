package main

import (
	"context"
	"fmt"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func init() {
	registerTool(map[string]any{
		"name": "validate-page",
		"description": "Validates a Freedom UI page body without saving and without calling Creatio, with the rules of clio's validate-page. " +
			"Web bodies: section markers, JavaScript syntax and the designer-safety lint, field and column bindings, handlers, converters, " +
			"validators, chart widgets, run-process buttons, insert/move propertyName slots and parent references (known-containers). " +
			"Mobile bodies: disallowed constructs, component types, diff application, slot placement and widget configuration. A data-source " +
			"binding the body leaves undeclared only warns here; update-page and sync-pages check it. Accepts an inline body or a local " +
			"get-page files.bodyFile via body-file; inline wins. Run it before update-page.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"body":      map[string]string{"type": "string", "description": "Inline page body; takes precedence over body-file."},
			"body-file": map[string]string{"type": "string", "description": "Absolute local path, normally get-page files.bodyFile."},
			"resources": map[string]string{"type": "string", "description": "Optional JSON object string of resource key to text; it must be an object of strings."},
			"version":   map[string]string{"type": "string", "description": "Target platform version for chart and mobile validation; prefer resolvedTargetVersion from get-component-info. An omitted or unavailable version uses the latest catalog."},
			"known-containers": map[string]any{"type": "array", "items": map[string]string{"type": "string"},
				"description": "Inherited element names from the page bundle. Omitted: unresolved parents warn because template context is unknown. Supplied (including []): unresolved parents fail."},
		}},
	}, withPageArgNames(func(ctx context.Context, _ *environments, args map[string]any) (*mcp.CallToolResult, error) {
		// clio ignores unknown keys for this tool. It never calls Creatio, so an environment selector is
		// ignored too, as in clio.
		var input creatio.PageValidateRequest
		var err error
		if input.Body, err = optionalStringArg(args, "validate-page", "body"); err != nil {
			return nil, err
		}
		if input.BodyFile, err = optionalStringArg(args, "validate-page", "body-file"); err != nil {
			return nil, err
		}
		if input.Resources, err = optionalStringArg(args, "validate-page", "resources"); err != nil {
			return nil, err
		}
		if input.Version, err = optionalStringArg(args, "validate-page", "version"); err != nil {
			return nil, err
		}
		// clio 8.1.0.142's binder refusals for known-containers. JSON null is the argument left out; a null item
		// is dropped (clio keeps it in its set, where it can match no parent name).
		if value, ok := args["known-containers"]; ok && value != nil {
			items, isArray := value.([]any)
			if !isArray {
				return nil, fmt.Errorf("invalid-parameter-type: argument 'known-containers' for MCP tool 'validate-page' must be an array. Received an incompatible JSON value.")
			}
			input.KnownContainers = []string{}
			for _, item := range items {
				text, isText := item.(string)
				if !isText && item != nil {
					return nil, fmt.Errorf("invalid-parameter-type: argument 'known-containers' for MCP tool 'validate-page' contains a value that does not match the documented shape. Received an incompatible JSON value.")
				}
				if isText {
					input.KnownContainers = append(input.KnownContainers, text)
				}
			}
		}
		result, err := creatio.ValidatePage(ctx, input)
		if err != nil {
			return nil, err
		}
		return structuredToolResult(result), nil
	}, "body", "body-file", "resources", "version", "known-containers"))
}
