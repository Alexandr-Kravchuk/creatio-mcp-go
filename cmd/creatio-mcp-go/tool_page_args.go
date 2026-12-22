package main

import (
	"context"
	"maps"
	"slices"
	"strings"

	"errors"
	"fmt"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// pageToolArgs reads the arguments of the page write tools as clio's binder does: an unknown key is ignored,
// null is an absent value, and a value of another JSON type is refused. err keeps the first refusal.
type pageToolArgs struct {
	tool string
	args map[string]any
	err  error
}

func (a *pageToolArgs) text(name string) string {
	text, err := optionalStringArg(a.args, a.tool, name)
	if err != nil && a.err == nil {
		a.err = err
	}
	return text
}

// flag returns nil for an absent value, so the caller applies clio's own default.
func (a *pageToolArgs) flag(name string) *bool {
	switch value := a.args[name].(type) {
	case nil:
	case bool:
		return &value
	default:
		if a.err == nil {
			a.err = fmt.Errorf("invalid-parameter-type: argument '%s' for MCP tool '%s' must be a boolean. Received an incompatible JSON value.", name, a.tool)
		}
	}
	return nil
}

// pages binds sync-pages' list. Without the list clio's tool fails on a null sequence, not on binding.
func (a *pageToolArgs) pages() []creatio.PageSyncPageInput {
	const name = "pages"
	fail := func(err error) []creatio.PageSyncPageInput {
		if a.err == nil {
			a.err = err
		}
		return nil
	}
	var items []any
	switch value := a.args[name].(type) {
	case nil:
		return fail(errors.New("Value cannot be null. (Parameter 'source')"))
	case []any:
		items = value
	default:
		return fail(fmt.Errorf("invalid-parameter-type: argument '%s' for MCP tool '%s' must be an array. Received an incompatible JSON value.", name, a.tool))
	}
	pages := make([]creatio.PageSyncPageInput, 0, len(items))
	for _, item := range items {
		object, ok := item.(map[string]any)
		if !ok {
			return fail(processTaskShapeError(a.tool, name))
		}
		object, _ = pageArgNames(object, "schema-name", "body", "resources", "optional-properties", "force", "checksum")
		fields := pageToolArgs{tool: a.tool, args: object}
		page := creatio.PageSyncPageInput{SchemaName: fields.text("schema-name"), Body: fields.text("body"), Resources: fields.text("resources"),
			OptionalProperties: fields.text("optional-properties"), Force: fields.flag("force"), Checksum: fields.text("checksum")}
		if fields.err != nil {
			return fail(processTaskShapeError(a.tool, name))
		}
		pages = append(pages, page)
	}
	return pages
}

type pageToolHandler = func(context.Context, *environments, map[string]any) (*mcp.CallToolResult, error)

// withPageArgNames gives the handler the arguments under their documented names. clio's binder does not look at
// the letter case of a name, so "Dry-Run" must not be dropped as unknown and end in a real save. A refusal
// names the argument as the caller wrote it.
func withPageArgNames(handler pageToolHandler, names ...string) pageToolHandler {
	names = append(names, environmentArgs(scopeDirect)...)
	return func(ctx context.Context, envs *environments, args map[string]any) (*mcp.CallToolResult, error) {
		bound, written := pageArgNames(args, names...)
		result, err := handler(ctx, envs, bound)
		if err != nil {
			for name, original := range written {
				if text := strings.Replace(err.Error(), "argument '"+name+"' for MCP tool", "argument '"+original+"' for MCP tool", 1); text != err.Error() {
					return result, errors.New(text)
				}
			}
		}
		return result, err
	}
}

// pageArgNames renames the keys that differ from a name only in letter case. written holds the caller's
// spelling of each renamed one. The exact name wins over other spellings of it, and the first of those in
// alphabetical order over the rest: a Go map does not keep the order in which clio lets the last one win.
func pageArgNames(args map[string]any, names ...string) (bound map[string]any, written map[string]string) {
	bound, written = maps.Clone(args), map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(args)) {
		for _, name := range names {
			if key == name || !strings.EqualFold(key, name) {
				continue
			}
			delete(bound, key)
			if _, taken := bound[name]; !taken {
				bound[name], written[name] = args[key], key
			}
		}
	}
	return bound, written
}
