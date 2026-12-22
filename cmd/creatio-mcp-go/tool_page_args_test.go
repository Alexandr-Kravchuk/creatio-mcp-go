package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// clio 8.1.0.142 ignores argument names it does not know and names the argument whose value has another type.
func TestPageWriteToolsBindTheirArgumentsAsClioDoes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected Creatio call %s", r.URL.Path)
	}))
	defer server.Close()
	client, _ := creatio.NewClient(creatio.Config{BaseURL: server.URL, Login: "example", Password: "replace-me"})
	session := connectTestClient(t, newMCPServer(client), mcp.NewClient(&mcp.Implementation{Name: "page-args", Version: "test"}, nil))
	page := map[string]any{"schema-name": "UsrP", "body": "define(", "note": "ignored"}
	refusal := func(name, tool, kind string) string {
		return "invalid-parameter-type: argument '" + name + "' for MCP tool '" + tool + "' " + kind + " Received an incompatible JSON value."
	}
	const shape = "contains a value that does not match the documented shape."
	for _, tc := range []struct {
		tool  string
		args  map[string]any
		error bool
		want  string
	}{
		{"sync-pages", map[string]any{"pages": []any{page}, "skip-sampling": true}, false, `"schema-name":"UsrP","success":false`},
		{"update-page", map[string]any{"schema-name": "UsrP", "body": "", "skip-sampling": true}, false, "must provide page body content"},
		{"sync-pages", map[string]any{"pages": "x"}, true, refusal("pages", "sync-pages", "must be an array.")},
		{"sync-pages", map[string]any{"pages": []any{1}}, true, refusal("pages", "sync-pages", shape)},
		{"sync-pages", map[string]any{"pages": []any{map[string]any{"schema-name": "UsrP", "force": "true"}}}, true, refusal("pages", "sync-pages", shape)},
		{"sync-pages", map[string]any{}, true, "Value cannot be null. (Parameter 'source')"},
		{"sync-pages", map[string]any{"pages": []any{}, "verify": 1}, true, refusal("verify", "sync-pages", "must be a boolean.")},
		{"sync-pages", map[string]any{"pages": []any{}, "verify": nil}, false, `"success":false,"pages":[]`},
		{"update-page", map[string]any{"schema-name": 5}, true, refusal("schema-name", "update-page", "must be a string.")},
		{"update-page", map[string]any{"dry-run": "yes"}, true, refusal("dry-run", "update-page", "must be a boolean.")},
	} {
		result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "clio-run-destructive",
			Arguments: map[string]any{"command": tc.tool, "args": tc.args}})
		if err != nil {
			t.Fatal(err)
		}
		if text := result.Content[0].(*mcp.TextContent).Text; result.IsError != tc.error || !strings.Contains(text, tc.want) {
			t.Errorf("%s %v: isError=%t %s", tc.tool, tc.args, result.IsError, text)
		}
	}
}
