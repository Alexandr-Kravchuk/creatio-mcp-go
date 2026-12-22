package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// guardSession is a server without any environment and without CREATIO_* variables, as clio's e2e suite runs it.
func guardSession(t *testing.T) *mcp.ClientSession {
	t.Helper()
	clearCreatioVariables(t)
	return connectTestClient(t, newMCPServerWithHiddenTools(newEnvironments(filepath.Join(t.TempDir(), "appsettings.json")), defaultHiddenToolServices()),
		mcp.NewClient(&mcp.Implementation{Name: "guard-probe", Version: "test"}, nil))
}

func callText(t *testing.T, session *mcp.ClientSession, name string, args any) (*mcp.CallToolResult, string) {
	t.Helper()
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s %v: %v", name, args, err)
	}
	if len(result.Content) == 0 {
		t.Fatalf("%s %v: no content", name, args)
	}
	return result, result.Content[0].(*mcp.TextContent).Text
}

func TestToolsRefuseACallWithoutTheirArgsRecord(t *testing.T) {
	session := guardSession(t)
	for _, tool := range []string{"create-data-binding-db", "remove-data-binding-row-db", "upsert-data-binding-row-db", "get-schema-name-prefix", "list-apps"} {
		result, text := callText(t, session, "clio-run", map[string]any{"command": tool})
		if !result.IsError || text != "Error: tool '"+tool+"' failed: "+missingArgsMessage || result.StructuredContent != nil || result.Meta["clio-run"] == nil {
			t.Errorf("clio-run %s without args = %#v %q", tool, result, text)
		}
	}
	// A direct call: {} is no record either, a JSON null is no object, and a tool without a record just runs.
	if result, text := callText(t, session, "get-schema-name-prefix", map[string]any{}); !result.IsError || !strings.HasSuffix(text, missingArgsMessage) {
		t.Errorf("direct {} = %q", text)
	}
	if result, text := callText(t, session, "get-schema-name-prefix", map[string]any{"args": nil}); !result.IsError ||
		!strings.Contains(text, "argument 'args' for MCP tool 'get-schema-name-prefix' must be an object. Received a JSON null, and the argument is required.") {
		t.Errorf("direct args null = %q", text)
	}
	if result, text := callText(t, session, "clio-run", map[string]any{"command": "list-environments"}); result.IsError {
		t.Errorf("a tool without parameters needs no args: %q", text)
	}
}

// toolsWithoutArgsRecord is written by hand; a name clio renames must not stay in it unnoticed.
func TestToolsWithoutArgsRecordNamesNoServedToolThatPublishesOne(t *testing.T) {
	for name := range toolsWithoutArgsRecord {
		contract, ok := contractIn(name, formFull)
		if !ok {
			continue // a clio tool this server does not serve
		}
		var decoded struct {
			InputSchema struct {
				Required []string `json:"required"`
			} `json:"input-schema"`
		}
		encoded, _ := json.Marshal(contract)
		if err := json.Unmarshal(encoded, &decoded); err != nil {
			t.Fatal(err)
		}
		if contains(decoded.InputSchema.Required, "args") {
			t.Errorf("%s publishes a required args record", name)
		}
	}
}

func TestClioRunRefusesArgumentsOfAWrongKind(t *testing.T) {
	session := guardSession(t)
	cases := []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"command": "upsert-data-binding-row-db", "args": "invalid"}, "invalid-parameter-type: argument 'args' for MCP tool 'clio-run' must be a JSON object, not a JSON string."},
		{map[string]any{"command": "list-apps", "args": []any{1}}, "invalid-parameter-type: argument 'args' for MCP tool 'clio-run' must be an object. Received an incompatible JSON value."},
		{map[string]any{"command": 5}, "invalid-parameter-type: argument 'command' for MCP tool 'clio-run' must be a string. Received an incompatible JSON value."},
		{map[string]any{"args": map[string]any{"command": "list-apps", "args": "x"}}, "Error: 'args' for tool 'list-apps' must be a JSON object whose keys are the tool's argument names."},
	}
	for _, c := range cases {
		if result, text := callText(t, session, "clio-run", c.args); !result.IsError || !strings.HasPrefix(text, c.want) {
			t.Errorf("clio-run %v = %q, want %q", c.args, text, c.want)
		}
	}
}

// clio binds command and args only: any other member next to them is ignored, in both call shapes.
func TestClioRunIgnoresMembersNextToItsArguments(t *testing.T) {
	session := guardSession(t)
	inner := map[string]any{"command": "list-environments", "args": map[string]any{}}
	for _, args := range []map[string]any{
		{"command": "list-environments", "args": map[string]any{}, "environment-name": "dev", "reason": 5},
		{"args": inner, "reason": "why"},
		{"args": map[string]any{"command": "list-environments", "args": nil}},
	} {
		if result, text := callText(t, session, "clio-run", args); result.IsError {
			t.Errorf("clio-run %v = %q", args, text)
		}
	}
	// The names match by exact spelling, so this call carries no command.
	if result, text := callText(t, session, "clio-run", map[string]any{"Command": "list-environments"}); !result.IsError ||
		!strings.HasPrefix(text, "Error: 'command' is required") {
		t.Errorf("Command = %q", text)
	}
}

func TestUnknownToolNamesAreAnsweredWithTheNearestTools(t *testing.T) {
	session := guardSession(t)
	result, text := callText(t, session, "clio-run", map[string]any{"command": "set-sys-setting", "args": map[string]any{}})
	if !result.IsError || !strings.HasPrefix(text, "Error: unknown tool 'set-sys-setting'. It is not a registered clio MCP tool. Did you mean: update-sys-setting, ") ||
		!strings.HasSuffix(text, "? "+contractDiscoveryHint) || result.Meta["clio-run"] != nil {
		t.Errorf("clio-run set-sys-setting = %q", text)
	}
	// The refused name is quoted once: a caller reads the rest as names it may call.
	if strings.Count(text, "set-sys-setting") != 1 {
		t.Errorf("the unknown name is repeated: %q", text)
	}
	if _, text := callText(t, session, "clio-run", map[string]any{"command": "clio-ru", "args": map[string]any{}}); strings.Contains(text, "clio-run") {
		t.Errorf("the executor is no target of itself: %q", text)
	}

	result, text = callText(t, session, "odata-reed\u0007", map[string]any{})
	structured, _ := json.Marshal(result.StructuredContent)
	var payload unknownToolPayload
	if err := json.Unmarshal(structured, &payload); err != nil {
		t.Fatal(err)
	}
	if !result.IsError || !strings.HasPrefix(text, "Unknown tool 'odata-reed'. It is not a registered clio MCP tool. Did you mean: odata-read") ||
		payload.Code != "unknown-tool" || payload.RequestedName != "odata-reed" || payload.CorrelationID == "" ||
		len(payload.Candidates) == 0 || payload.Candidates[0] != "odata-read" {
		t.Errorf("direct unknown tool = %q %s", text, structured)
	}
}

func TestRenamedAndDifferentlyCasedToolNamesReachTheTool(t *testing.T) {
	session := guardSession(t)
	result, text := callText(t, session, "restart-by-environmentName", map[string]any{"environmentName": "nope"})
	var refusal map[string]any
	_ = json.Unmarshal([]byte(text), &refusal)
	encoded, _ := json.Marshal(result.StructuredContent)
	if !result.IsError || !strings.Contains(string(encoded), `"requested-name":"restart-by-environmentName"`) ||
		!strings.Contains(string(encoded), `"canonical-name":"restart-by-environment-name"`) {
		t.Errorf("direct old name = %q %s", text, encoded)
	}
	result, _ = callText(t, session, "clio-run", map[string]any{"command": "LIST-Environments"})
	if result.IsError || result.Meta["clio-run"] == nil {
		t.Errorf("clio-run LIST-Environments = %#v", result)
	}
	for _, tool := range []string{"get-tool-contract", "list-apps"} { // clio-run dispatches the resident tools too
		result, text := callText(t, session, "clio-run", map[string]any{"command": tool, "args": map[string]any{"environment-name": "nope"}})
		if strings.Contains(text, "unknown tool") || result.Meta["clio-run"] == nil {
			t.Errorf("clio-run %s = %q", tool, text)
		}
	}
}

func TestADirectReadOfAnUnlistedToolNamesTheExecutor(t *testing.T) {
	session := guardSession(t)
	result, _ := callText(t, session, "list-package-files", map[string]any{"args": map[string]any{}})
	last := result.Content[len(result.Content)-1].(*mcp.TextContent).Text
	dispatch, _ := result.Meta["durable-invocation"].(map[string]any)
	if len(result.Content) != 2 || !strings.HasPrefix(last, "[clio] Executed 'list-package-files' directly; it is not advertised in tools/list. Prefer") ||
		dispatch["requested-name"] != "list-package-files" || dispatch["dispatched-tool"] != "list-package-files" ||
		dispatch["via-alias"] != false || dispatch["destructive"] != false || dispatch["correlation-id"] == "" {
		t.Errorf("advisory = %q, _meta = %#v", last, result.Meta)
	}
	result, _ = callText(t, session, "clio-run", map[string]any{"command": "list-package-files", "args": map[string]any{}})
	if len(result.Content) != 1 || result.Meta["durable-invocation"] != nil {
		t.Errorf("an executor call needs no advisory: %#v", result)
	}
}

func TestListPagesRefusesOldArgumentNames(t *testing.T) {
	session := guardSession(t)
	for _, call := range []*mcp.CallToolParams{
		{Name: "list-pages", Arguments: map[string]any{"args": map[string]any{"app-code": "UsrApp", "environment-name": "nope"}}},
		{Name: "clio-run", Arguments: map[string]any{"command": "list-pages", "args": map[string]any{"app-code": "UsrApp", "environment-name": "nope"}}},
	} {
		result, err := session.CallTool(context.Background(), call)
		if err != nil {
			t.Fatal(err)
		}
		var answer map[string]any
		if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &answer); err != nil {
			t.Fatalf("%s: the refusal is no JSON: %v", call.Name, err)
		}
		want := map[string]any{"success": false, "count": float64(0), "total": float64(0), "truncated": false, "error": "Rename: 'app-code' -> 'code'"}
		if result.IsError || !reflect.DeepEqual(answer, want) {
			t.Errorf("list-pages app-code via %s = %v, want %v", call.Name, answer, want)
		}
	}
	if result, text := callText(t, session, "list-pages", map[string]any{"app-code": "UsrApp"}); !result.IsError || !strings.Contains(text, "app-code") {
		t.Errorf("flat app-code = %q", text)
	}
	both := map[string]any{"args": map[string]any{"package-name": "A", "code": "B"}}
	if _, text := callText(t, session, "list-pages", both); !strings.Contains(text, "Provide either package-name or code, not both.") {
		t.Errorf("package-name with code = %q", text)
	}
	if result, text := callText(t, session, "list-pages", map[string]any{"args": map[string]any{"limit": "many"}}); !result.IsError || !strings.Contains(text, "'limit'") {
		t.Errorf("limit of a wrong kind = %q", text)
	}
}

// slowStand answers the login at once and every read after delay.
func slowStand(t *testing.T, delay time.Duration, answer string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/AuthService.svc/Login") {
			_, _ = w.Write([]byte(`{"Code":0}`))
			return
		}
		time.Sleep(delay)
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func standSession(t *testing.T, url string, options *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	clearCreatioVariables(t)
	path := filepath.Join(t.TempDir(), "appsettings.json")
	writeSettings(t, path, "stub", map[string]map[string]any{"stub": {"Uri": url, "Login": "example-user", "Password": "replace-me", "IsNetCore": true}})
	return connectTestClient(t, newMCPServerWithHiddenTools(newEnvironments(path), defaultHiddenToolServices()),
		mcp.NewClient(&mcp.Implementation{Name: "stand-probe", Version: "test"}, options))
}

func TestApplicationReadsReportProgressWhileTheyRun(t *testing.T) {
	t.Setenv("CLIO_MCP_HEARTBEAT_INTERVAL_SECONDS", "0.05")
	url := slowStand(t, 400*time.Millisecond, `{"success":true,"rows":[]}`)
	for tool, key := range map[string]string{"get-app-info": "code", "list-app-sections": "application-code"} {
		beats := make(chan string, 100)
		session := standSession(t, url, &mcp.ClientOptions{ProgressNotificationHandler: func(_ context.Context, request *mcp.ProgressNotificationClientRequest) {
			beats <- request.Params.Message
		}})
		params := &mcp.CallToolParams{Meta: mcp.Meta{"progressToken": "token-1"}, Name: "clio-run",
			Arguments: map[string]any{"command": tool, "args": map[string]any{key: "UsrApp", "environment-name": "stub"}}}
		if _, err := session.CallTool(context.Background(), params); err != nil {
			t.Fatal(err)
		}
		select {
		case message := <-beats:
			if !strings.Contains(message, tool) {
				t.Errorf("%s: progress message = %q", tool, message)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: no progress notification while the call ran", tool)
		}
	}
}

func TestAFailedSettingCallForwardsItsCorrelationID(t *testing.T) {
	logs := make(chan *mcp.LoggingMessageParams, 10)
	session := standSession(t, slowStand(t, 0, `<!DOCTYPE html><html><body>Login</body></html>`),
		&mcp.ClientOptions{LoggingMessageHandler: func(_ context.Context, request *mcp.LoggingMessageRequest) { logs <- request.Params }})
	read := map[string]any{"code": "Maintainer"}
	write := map[string]any{"code": "UsrProbe", "name": "Probe", "value-type-name": "Text", "value": "x"}
	for _, call := range []struct {
		tool, environment string
		args              map[string]any
		category          string
	}{
		{"get-schema-name-prefix", "stub", nil, "ProviderFailure"},
		{"get-sys-setting", "stub", read, "ProviderFailure"},
		{"list-sys-settings", "stub", nil, "ProviderFailure"},
		{"create-sys-setting", "stub", write, "Authentication"},
		{"update-sys-setting", "stub", write, "ProviderFailure"},
		{"get-sys-setting", "missing", read, "Configuration"},
		{"list-sys-settings", "missing", nil, "Configuration"},
		{"create-sys-setting", "missing", write, "Configuration"},
		{"update-sys-setting", "missing", write, "Configuration"},
	} {
		args := map[string]any{"environment-name": call.environment}
		for key, value := range call.args {
			args[key] = value
		}
		executor := "clio-run"
		if requiresConfirmation(call.tool) && annotationsOf(call.tool).Destructive {
			executor = "clio-run-destructive"
		}
		_, text := callText(t, session, executor, map[string]any{"command": call.tool, "args": args})
		var answer map[string]any
		if err := json.Unmarshal([]byte(text), &answer); err != nil {
			t.Fatalf("%s: %v in %q", call.tool, err, text)
		}
		id, _ := answer["correlation-id"].(string)
		if answer["success"] != false || answer["error-category"] != call.category || len(id) != 12 {
			t.Errorf("%s on %s = %v", call.tool, call.environment, answer)
			continue
		}
		if value, present := answer["value"]; present && value == nil {
			t.Errorf("%s on %s sent a null value", call.tool, call.environment)
		}
		select {
		case line := <-logs:
			if data, _ := line.Data.(string); line.Level != "error" || line.Logger != "clio.tool."+id || !strings.HasSuffix(data, "(correlation-id: "+id+")") {
				t.Errorf("%s: forwarded line = %#v", call.tool, line)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s: the failure's log line was not forwarded", call.tool)
		}
	}
	if len(logs) != 0 {
		t.Errorf("%d more lines than failures", len(logs))
	}
}
