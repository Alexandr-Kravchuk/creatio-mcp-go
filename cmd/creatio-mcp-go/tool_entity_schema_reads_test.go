package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// entitySchemaReadStand answers the calls of the entity-schema reads for one package and one schema layer.
func entitySchemaReadStand(t *testing.T) *mcp.ClientSession {
	return dataWriteTestSession(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/SelectQuery") && strings.Contains(string(body), `"rootSchemaName":"SysPackage"`):
			io.WriteString(w, `{"success":true,"rows":[{"UId":"11111111-1111-1111-1111-111111111111","Name":"UsrParityPkg"}]}`)
		case strings.HasSuffix(r.URL.Path, "/SelectQuery"):
			io.WriteString(w, `<!DOCTYPE html><html><body>Server Error. secret-marker</body></html>`)
		case strings.HasSuffix(r.URL.Path, "/GetSchemaDesignItem"):
			io.WriteString(w, `{"success":true,"schema":{"uId":"22222222-2222-2222-2222-222222222222","name":"UsrParityThing","package":{"name":"UsrParityPkg"},
				"columns":[{"uId":"33333333-3333-3333-3333-333333333333","name":"UsrCode","type":1}],
				"inheritedColumns":[{"uId":"44444444-4444-4444-4444-444444444444","name":"Id","type":0,"requirementType":1}]}}`)
		default:
			t.Errorf("unexpected call %s", r.URL.Path)
			http.NotFound(w, r)
		}
	})
}

func TestEntitySchemaPropertiesReadsAPackageThroughEveryRoute(t *testing.T) {
	session := entitySchemaReadStand(t)
	args := map[string]any{"environment-name": "parity-stand", "schema-name": "UsrParityThing", "package-name": "UsrParityPkg"}
	for _, executor := range []string{"", "clio-run", "clio-run-destructive"} {
		result, answer := dataWriteTestCall(t, session, executor, "get-entity-schema-properties", args)
		if result.IsError || answer["package-name"] != "UsrParityPkg" || answer["own-column-count"] != float64(1) || len(answer["columns"].([]any)) != 2 {
			t.Fatalf("%q: %s", executor, dataWriteTestText(result))
		}
	}
	args["required-only"] = true
	result, answer := dataWriteTestCall(t, session, "", "get-entity-schema-properties", args)
	columns, _ := answer["columns"].([]any)
	if result.IsError || len(columns) != 1 || columns[0].(map[string]any)["name"] != "Id" || answer["own-column-count"] != float64(1) {
		t.Fatalf("required only: %s", dataWriteTestText(result))
	}
}

func TestEntitySchemaPropertiesRefusesArgumentsAsClioDoes(t *testing.T) {
	session := entitySchemaReadStand(t)
	for name, item := range map[string]struct {
		args map[string]any
		want string
	}{
		"package of a wrong type":  {map[string]any{"schema-name": "A", "package-name": 5}, "invalid-parameter-type: argument 'package-name'"},
		"required of a wrong type": {map[string]any{"schema-name": "A", "required-only": "yes"}, "invalid-parameter-type: argument 'required-only'"},
		"unknown argument":         {map[string]any{"schema-name": "A", "bogus": 1}, "bogus"},
		"alias":                    {map[string]any{"schema-name": "A", "environmentName": "P"}, "Rename: 'environmentName' -> 'environment-name'."},
		"unknown environment":      {map[string]any{"environment-name": "nowhere"}, "nowhere"},
		"no schema":                {map[string]any{"environment-name": "parity-stand", "package-name": "UsrParityPkg"}, "schema-name is required."},
	} {
		t.Run(name, func(t *testing.T) {
			result, _ := dataWriteTestCall(t, session, "clio-run", "get-entity-schema-properties", item.args)
			if text := dataWriteTestText(result); !result.IsError || !strings.Contains(text, item.want) {
				t.Fatalf("got %s, want %s", text, item.want)
			}
		})
	}
}

func TestFindEntitySchemaReportsAnHTMLAnswerWithoutThePageOrTheAddress(t *testing.T) {
	result, _ := dataWriteTestCall(t, entitySchemaReadStand(t), "", "find-entity-schema", map[string]any{"environment-name": "parity-stand", "schema-name": "UsrParityThing"})
	text := dataWriteTestText(result)
	if !result.IsError || !strings.Contains(text, "SelectQuery returned an HTML page instead of JSON. URL: [redacted-uri]") {
		t.Fatal(text)
	}
	for _, refuse := range []string{"secret-marker", "127.0.0.1", "invalid character", "is an invalid start of a value"} {
		if strings.Contains(text, refuse) {
			t.Errorf("%q is in %q", refuse, text)
		}
	}
}

// clio refuses these calls while it binds the arguments, before the tool runs.
func TestClioRunRefusesArgsThatAreNotAnObject(t *testing.T) {
	session := entitySchemaReadStand(t)
	const missing = "failed: The arguments dictionary is missing a value for the required parameter 'args'. (Parameter 'arguments')"
	for _, item := range []struct{ name, executor, arguments, want string }{
		{"no args", "clio-run", `{"command":"sync-schemas"}`, "Error: tool 'sync-schemas' " + missing},
		{"null args", "clio-run-destructive", `{"command":"sync-schemas","args":null}`, "Error: tool 'sync-schemas' " + missing},
		{"no args for a read", "clio-run", `{"command":"get-entity-schema-properties"}`, "Error: tool 'get-entity-schema-properties' " + missing},
		{"string", "clio-run", `{"command":"sync-schemas","args":"{}"}`, "invalid-parameter-type: argument 'args' for MCP tool 'clio-run' must be a JSON object, not a JSON string."},
		{"string through the other executor", "clio-run-destructive", `{"command":"sync-schemas","args":"x"}`, "invalid-parameter-type: argument 'args' for MCP tool 'clio-run-destructive' must be a JSON object, not a JSON string."},
		{"number", "clio-run", `{"command":"sync-schemas","args":123}`, "invalid-parameter-type: argument 'args' for MCP tool 'clio-run' must be an object. Received an incompatible JSON value."},
		{"array", "clio-run", `{"command":"sync-schemas","args":[]}`, "invalid-parameter-type: argument 'args' for MCP tool 'clio-run' must be an object. Received an incompatible JSON value."},
		{"command of a wrong type", "clio-run", `{"command":5}`, "invalid-parameter-type: argument 'command' for MCP tool 'clio-run' must be a string"},
		{"wrong args before a missing command", "clio-run", `{"args":123}`, "invalid-parameter-type: argument 'args' for MCP tool 'clio-run' must be an object."},
	} {
		t.Run(item.name, func(t *testing.T) {
			result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: item.executor, Arguments: json.RawMessage(item.arguments)})
			if err != nil {
				t.Fatal(err)
			}
			if text := dataWriteTestText(result); !result.IsError || !strings.HasPrefix(text, item.want) {
				t.Fatalf("got  %s\nwant %s", text, item.want)
			}
		})
	}
	// An empty object is a call the tool itself answers: a structured refusal, not a binding error.
	result, answer := dataWriteTestCall(t, session, "clio-run", "sync-schemas", map[string]any{})
	if result.IsError || answer["success"] != false {
		t.Fatalf("empty args: %s", dataWriteTestText(result))
	}
	// The wrapped shape still works.
	wrapped, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "clio-run", Arguments: map[string]any{"args": map[string]any{
		"command": "get-entity-schema-properties", "args": map[string]any{"environment-name": "parity-stand", "schema-name": "UsrParityThing", "package-name": "UsrParityPkg"}}}})
	if err != nil || wrapped.IsError {
		t.Fatalf("wrapped: %#v %v", wrapped, err)
	}
}
