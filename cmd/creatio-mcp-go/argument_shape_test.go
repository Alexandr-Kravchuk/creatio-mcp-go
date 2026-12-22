package main

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"
)

// The texts were compared with clio 8.1.0.142 for every tool in tools/list.
func TestAFlatCallWithAnUnknownKeyIsRefusedBeforeTheToolRuns(t *testing.T) {
	session := guardSession(t)
	for _, call := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"get-component-info", map[string]any{"component-name": "crt.Input"},
			`Tool 'get-component-info' received unknown argument(s) "component-name". Valid arguments: "component-type", "search", "composite", ` +
				`"schema-type", "environment-name", "version", "uri", "login", "password". Use those names, either flat at the top level or wrapped in "args" ` +
				`({"args": {...}}). Nothing ran: the call was refused rather than executed with default values.`},
		// A valid key next to it does not make the typo safe.
		{"get-app-info", map[string]any{"code": "X", "bad": 1}, `Tool 'get-app-info' received unknown argument(s) "bad". Valid arguments: "environment-name", "id", "code". `},
		{"list-packages", map[string]any{"environmentName": "x"}, `Tool 'list-packages' received unknown argument(s) "environmentName". `},
		{"find-app", map[string]any{"a\"b\nc" + strings.Repeat("y", 200): 1}, `Tool 'find-app' received unknown argument(s) "ab c` + strings.Repeat("y", 100)},
		{"find-app", map[string]any{"code": "a", "CODE": "b"}, `Tool 'find-app' received "CODE", "code", which differ only in casing and name the same argument. ` +
			`Argument names are matched case-insensitively, so exactly one of them may be sent. Nothing ran: which value would win is not decided for you.`},
		{"find-app", map[string]any{"args": map[string]any{}, "zzz": 1}, `Tool 'find-app' received an ambiguous argument shape: a "args" object AND top-level key(s) "zzz". `},
	} {
		if result, text := callText(t, session, call.tool, call.args); !result.IsError || !strings.HasPrefix(text, call.want) {
			t.Errorf("%s %v = %v %q", call.tool, call.args, result.IsError, text)
		}
	}
	// get-tool-contract answers an unknown key itself.
	if result, text := callText(t, session, "get-tool-contract", map[string]any{"tool": "list-apps"}); result.IsError || !strings.Contains(text, `Unknown args: 'tool'. Valid: tool-names`) {
		t.Errorf("get-tool-contract = %q", text)
	}
	// The rule is about tools/list tools: the others read both shapes and name an unknown key in their own envelope.
	if _, text := callText(t, session, "list-page-templates", map[string]any{"zzz": 1}); strings.Contains(text, "received unknown argument(s)") {
		t.Errorf("list-page-templates = %q", text)
	}
}

type syncBuffer struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (b *syncBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buffer.Write(data)
}

func TestTheArgumentShapeIsReportedOncePerToolAndOutcomeWithoutValues(t *testing.T) {
	log := &syncBuffer{}
	shapeLog = log
	reportedShapes.Clear()
	defer func() { shapeLog = &syncBuffer{} }()
	session := guardSession(t)
	flat := map[string]any{"environment-name": "not-registered"}
	callText(t, session, "list-apps", flat)
	callText(t, session, "list-apps", flat)
	callText(t, session, "list-packages", flat)
	callText(t, session, "list-packages", map[string]any{"zzz": "secret"})
	callText(t, session, "find-app", map[string]any{"args": flat})
	want := `[INF] mcp-argument-shape: tool='list-apps' outcome=WrappedFlat keys=["environment-name"]
[INF] mcp-argument-shape: tool='list-packages' outcome=WrappedFlat keys=["environment-name"]
[WAR] mcp-argument-shape: tool='list-packages' outcome=RefusedUnknown keys=["zzz"]
`
	if got := log.buffer.String(); got != want {
		t.Errorf("standard error:\n%s", got)
	}
}

func TestAReadThatOutlivesItsDeadlineAnswersThatARetryIsSafe(t *testing.T) {
	t.Setenv("CLIO_MCP_READ_DEADLINE_SECONDS", "0.2")
	session := standSession(t, slowStand(t, 1500*time.Millisecond, `{"success":true,"rows":[]}`), nil)
	args := map[string]any{"environment-name": "stub"}
	for name, call := range map[string]struct {
		tool, inner string
		args        map[string]any
	}{
		"direct":        {"list-packages", "list-packages", map[string]any{"args": args}},
		"through clio":  {"clio-run", "list-packages", map[string]any{"command": "list-packages", "args": args}},
		"own handler":   {"list-apps", "list-apps", map[string]any{"args": args}},
		"not in a list": {"list-page-templates", "list-page-templates", map[string]any{"args": args}},
	} {
		started := time.Now()
		result, text := callText(t, session, call.tool, call.args)
		answer, _ := result.StructuredContent.(map[string]any)
		if !result.IsError || answer["error-class"] != "creatio-timeout" || answer["read-response-timed-out"] != true || answer["tool"] != call.inner ||
			answer["retry-guidance"] == nil || answer["error"] != text ||
			text != "MCP tool '"+call.inner+"' timed out after 1s (error-class=creatio-timeout). It is read-only / non-destructive and safe to retry." {
			t.Errorf("%s: %v %q", name, answer, text)
		}
		if waited := time.Since(started); waited > time.Second {
			t.Errorf("%s: answered after %s", name, waited)
		}
	}
	for tool, bounded := range map[string]bool{"list-packages": true, "get-page": true, "get-app-info": false, "create-package": false, "odata-delete": false} {
		if readDeadlineApplies(tool) != bounded {
			t.Errorf("readDeadlineApplies(%s) = %v", tool, !bounded)
		}
	}
}

// clio's reads that run in a worker process have their own budget and envelope, and ignore the read deadline.
func TestAWorkerReadIsBoundedByTheWorkerBudgetOnly(t *testing.T) {
	t.Setenv("CLIO_MCP_READ_DEADLINE_SECONDS", "0.05")
	t.Setenv("CLIO_MCP_WORKER_BUDGET_SECONDS", "0.6")
	session := standSession(t, slowStand(t, 1500*time.Millisecond, `{"success":true,"rows":[]}`), nil)
	for tool, args := range map[string]map[string]any{
		"list-pages": {}, "list-app-sections": {"application-code": "UsrApp"}, "odata-read": {"entity": "Contact"},
		"execute-esq": {"query": map[string]any{"rootSchemaName": "Contact"}}, "compile-status": {},
	} {
		args["environment-name"] = "stub"
		started := time.Now()
		result, text := callText(t, session, "clio-run", map[string]any{"command": tool, "args": args})
		answer, _ := result.StructuredContent.(map[string]any)
		if !result.IsError || answer["worker-budget-expired"] != true || answer["read-response-timed-out"] != nil || answer["tool"] != tool ||
			answer["budget-seconds"] != 1.0 || answer["error-class"] != "creatio-timeout" || !strings.HasPrefix(text, "MCP tool '"+tool+"' did not answer within its 1s worker budget") {
			t.Errorf("%s: %v %q", tool, answer, text)
		}
		if waited := time.Since(started); waited < 500*time.Millisecond {
			t.Errorf("%s: the read deadline ended the call after %s", tool, waited)
		}
	}
}
