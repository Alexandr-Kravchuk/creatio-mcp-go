package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/hosttools"
	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/panics"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	crashOfABrokenTool = "internal error: runtime error: index out of range [0] with length 0. This is a bug in the MCP server; " +
		"it ended this call only, and the server keeps running."
	crashAdviceForReads  = " The same call will most likely fail again."
	crashAdviceForWrites = " What the call changed before that is unknown: check it before you call the tool again."
)

func breakTool() {
	var rows []string
	_ = rows[len(rows)]
}

// crashSession serves two broken tools, one that reads and one that writes, and an environment whose client
// panics on every request, as it has no HTTP client.
func crashSession(t *testing.T) *mcp.ClientSession {
	t.Helper()
	clearCreatioVariables(t)
	return connectTestClient(t, newMCPServerWithHiddenTools(staticEnvironments(&creatio.Client{}), hiddenToolServices{
		findEmptyIISPort: func(context.Context) hosttools.PortDiscoveryResult {
			breakTool()
			return hosttools.PortDiscoveryResult{}
		},
		startCreatio: func(context.Context, string, func(float64, float64, string) error) (hosttools.StartResult, error) {
			breakTool()
			return hosttools.StartResult{}, nil
		},
	}), mcp.NewClient(&mcp.Implementation{Name: "crash-probe", Version: "test"}, nil))
}

func crashCall(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return result
}

func assertServerAnswers(t *testing.T, session *mcp.ClientSession) {
	t.Helper()
	if result := crashCall(t, session, "list-environments", map[string]any{}); result.IsError {
		t.Fatalf("the server does not answer after the crash: %q", pkgWriteText(result))
	}
}

func TestAPanicEndsOnlyItsCall(t *testing.T) {
	session := crashSession(t)
	run := func(command string, args map[string]any) map[string]any {
		return map[string]any{"command": command, "args": args}
	}
	for _, c := range []struct {
		name, tool string
		args       map[string]any
		want       string
	}{
		{"a read, on the goroutine of its deadline", "find-empty-iis-port", map[string]any{},
			"Error: tool 'find-empty-iis-port' failed: " + crashOfABrokenTool + crashAdviceForReads},
		{"a read through clio-run", "clio-run", run("find-empty-iis-port", map[string]any{}),
			"Error: tool 'find-empty-iis-port' failed: " + crashOfABrokenTool + crashAdviceForReads},
		{"a write, on the goroutine of the call", "clio-run-destructive", run("start-creatio", map[string]any{"environmentName": "dev"}),
			"Error: tool 'start-creatio' failed: " + crashOfABrokenTool + crashAdviceForWrites},
	} {
		t.Run(c.name, func(t *testing.T) {
			result := crashCall(t, session, c.tool, c.args)
			if text := pkgWriteText(result); !result.IsError || text != c.want {
				t.Fatalf("answer = %q", text)
			}
			assertServerAnswers(t, session)
		})
	}
}

// list-apps has a handler of its own, which only the outermost middleware guards.
func TestAPanicOutsideTheDispatcherEndsOnlyItsCall(t *testing.T) {
	session := crashSession(t)
	result := crashCall(t, session, "list-apps", map[string]any{})
	text := pkgWriteText(result)
	if !result.IsError || !strings.HasPrefix(text, "MCP tool 'list-apps' failed: internal error: runtime error: ") ||
		!strings.HasSuffix(text, crashAdviceForReads) || strings.Contains(text, ".go:") {
		t.Fatalf("answer = %q", text)
	}
	assertServerAnswers(t, session)
}

func TestAPanicInAnotherMethodIsAnInternalError(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "crash", Version: "test"}, knowledgeServerOptions())
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if method == "prompts/list" {
				breakTool()
			}
			return next(ctx, method, request)
		}
	})
	addCrashGuard(server)
	session := connectTestClient(t, server, mcp.NewClient(&mcp.Implementation{Name: "crash-probe", Version: "test"}, nil))
	if _, err := session.ListPrompts(context.Background(), nil); err == nil ||
		!strings.Contains(err.Error(), "internal error: runtime error: index out of range") {
		t.Fatalf("prompts/list = %v", err)
	}
	if _, err := session.ListTools(context.Background(), nil); err != nil {
		t.Fatalf("the server does not answer after the crash: %v", err)
	}
}

// A compile that ends with a panic must not stay running in compile-status, nor keep the environment reserved.
func TestACompileThatPanicsIsRecordedAsFailed(t *testing.T) {
	saved := compileOperations
	compileOperations = newOperationStore("succeeded", "failed", true)
	t.Cleanup(func() { compileOperations = saved })
	session := crashSession(t)
	for range 2 {
		result := crashCall(t, session, "clio-run-destructive", map[string]any{"command": "compile-creatio", "args": map[string]any{}})
		if text := pkgWriteText(result); !result.IsError || !strings.HasPrefix(text, "Error: tool 'compile-creatio' failed: internal error: ") ||
			!strings.HasSuffix(text, crashAdviceForWrites) {
			t.Fatalf("compile = %q", text)
		}
		var status struct {
			Status   string   `json:"status"`
			ExitCode *int     `json:"exit-code"`
			Tail     []string `json:"message-tail"`
		}
		pkgWriteCall(t, session, "compile-status", map[string]any{}, &status)
		if status.Status != "failed" || status.ExitCode == nil || *status.ExitCode != 1 || len(status.Tail) != 1 ||
			!strings.Contains(status.Tail[0], "It may still be running on the environment") {
			t.Fatalf("status = %+v", status)
		}
	}
}

// Whether the request went out is unknown then, so the record must not say "requestfailed": that means that no
// restart happened and that one more try is safe.
func TestARestartThatPanicsIsNotLeftRunning(t *testing.T) {
	saved := restartOperations
	restartOperations = newOperationStore("ready", "timedout", false)
	t.Cleanup(func() { restartOperations = saved })
	target := pkgWriteRestartTarget{tool: "restart-by-environment-name", environmentName: "dev", tenantKey: "tenant", waitTimeout: 1,
		resolve: func() (*creatio.Client, *creatio.CommandResult) { return &creatio.Client{}, nil }}
	if crash := panics.Try(func() { _, _ = pkgWriteRestart(context.Background(), target, true) }); crash == nil {
		t.Fatal("the panic of the restart did not reach the call")
	}
	if record, ok := restartOperations.lookup("tenant", ""); !ok || record.Status != "timedout" || record.ExitCode == nil || *record.ExitCode != 1 {
		t.Fatalf("record = %+v", record)
	}
}

func TestFailIfRunningLeavesAFinishedRecordAlone(t *testing.T) {
	store := newOperationStore("ready", "timedout", false)
	operation := store.begin("tenant", "dev", operationDetails{})
	store.finish(operation.ID, 0, nil)
	store.failIfRunning(operation.ID, "")
	store.failIfRunning("no such record", "")
	if record, _ := store.lookup("tenant", operation.ID); record.Status != "ready" {
		t.Fatalf("a finished record was changed: %+v", record)
	}
}

// The guard itself must hold for any name a caller sends.
func TestCrashErrorTakesAnyToolName(t *testing.T) {
	crash := panics.Try(breakTool)
	for _, name := range []string{"", "no-such-tool", "clio-run"} {
		if text := crashError(name, crash).Error(); !strings.HasPrefix(text, crashOfABrokenTool) {
			t.Errorf("%q = %q", name, text)
		}
	}
}

// Past the response deadline nobody waits for the work: its panic must end nothing but the work.
func TestAPanicAfterTheResponseDeadline(t *testing.T) {
	release, ended := make(chan struct{}), make(chan struct{})
	_, finished, err := runDetachedOperation(context.Background(), "probe", 10*time.Millisecond, func(context.Context, func(string)) struct{} {
		defer close(ended)
		<-release
		breakTool()
		return struct{}{}
	})
	if finished || err != nil {
		t.Fatalf("finished = %t, err = %v", finished, err)
	}
	close(release)
	<-ended
	time.Sleep(50 * time.Millisecond) // an unguarded panic would end the test binary here
}

func TestAReadThatPanicsAfterItsDeadline(t *testing.T) {
	t.Setenv(readDeadlineVariable, "0.01")
	release, ended := make(chan struct{}), make(chan struct{})
	result, err := withReadDeadline(context.Background(), "find-empty-iis-port", func(context.Context) (*mcp.CallToolResult, error) {
		defer close(ended)
		<-release
		breakTool()
		return nil, nil
	})
	if err != nil || result == nil || !result.IsError || !strings.Contains(pkgWriteText(result), "timed out") {
		t.Fatalf("answer = %+v, %v", result, err)
	}
	close(release)
	<-ended
	time.Sleep(50 * time.Millisecond)
}
