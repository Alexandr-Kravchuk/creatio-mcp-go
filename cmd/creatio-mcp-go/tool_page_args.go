package main

import (
	"errors"
	"fmt"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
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
