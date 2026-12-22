package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCompileCreatioRefusesAScopeItCannotHonour(t *testing.T) {
	fake := newPkgWriteFake(t, nil)
	session := pkgWriteSession(t, fake, nil)
	for want, args := range map[string]map[string]any{
		"Rename: 'packageName' -> 'package-name'. Nothing was compiled.":                                                              {"environment-name": "parity-env", "packageName": "UsrPkg"},
		"Rename: 'ProcessName' -> 'process-name'. Nothing was compiled.":                                                              {"environment-name": "parity-env", "ProcessName": "UsrProc"},
		"Unknown args: 'scope'. " + pkgWriteCompileHint + " Nothing was compiled.":                                                    {"environment-name": "parity-env", "scope": "all"},
		"`package-name` must contain exactly one package name. Comma-separated package lists are not supported by `compile-creatio`.": {"environment-name": "parity-env", "package-name": "A,B"},
		"`package-name` is empty. Pass the package name, or omit the argument for a full compilation.":                                {"environment-name": "parity-env", "package-name": " "},
		"`process-name` is empty. Pass the business process code, or omit the argument for a full compilation.":                       {"environment-name": "parity-env", "process-name": ""},
		"`process-name` is null. Pass a value, or omit both scope arguments for a full compilation. Nothing was compiled.":            {"environment-name": "parity-env", "process-name": nil},
		"Provide only one of `package-name` or `process-name`: `process-name` already compiles the package the process is in.":        {"environment-name": "parity-env", "package-name": "A", "process-name": "B"},
		"[EnvironmentResolutionException] " + missingTargetMessage:                                                                    {"package-name": "UsrPkg"},
	} {
		var answer creatio.CommandResult
		pkgWriteCall(t, session, "compile-creatio", args, &answer)
		if answer.ExitCode != 1 || len(answer.Messages) != 1 || answer.Messages[0].Value != want {
			t.Fatalf("%v = %+v", args, answer)
		}
	}
	typed := pkgWriteCall(t, session, "compile-creatio", map[string]any{"environment-name": "parity-env", "package-name": 3}, nil)
	if !typed.IsError || !strings.Contains(pkgWriteText(typed), "argument 'package-name' for MCP tool 'compile-creatio' must be a string") {
		t.Fatalf("typed = %s", pkgWriteText(typed))
	}
	pkgWriteAssertGated(t, session, "compile-creatio", map[string]any{"environment-name": "parity-env"})
	if calls := fake.recorded(); len(calls) != 0 {
		t.Fatalf("refusals must not reach Creatio: %q", calls)
	}
	var status struct {
		Status string `json:"status"`
	}
	pkgWriteCall(t, session, "compile-status", map[string]any{"environment-name": "parity-env"}, &status)
	if status.Status != "not-found" {
		t.Fatalf("a refusal must not be tracked: %+v", status)
	}
}

func TestCompileCreatioRecordsTheCompileAndAnswersInProgress(t *testing.T) {
	t.Setenv("CLIO_MCP_RESPONSE_DEADLINE_SECONDS", "0.3")
	release := make(chan struct{})
	fake := newPkgWriteFake(t, map[string]func(string) (int, string){
		"/SelectQuery": func(string) (int, string) { return 200, `{"success":true,"rows":[]}` },
		"/RebuildPackage": func(string) (int, string) {
			<-release
			return 200, `{"success":false,"buildResult":1,"errors":[{"errorNumber":"CS1","errorText":"bad","fileName":"A.cs","line":1,"column":1}]}`
		},
	})
	session := pkgWriteSession(t, fake, nil)
	var answer creatio.CommandResult
	pkgWriteCall(t, session, "compile-creatio", map[string]any{"environment-name": "parity-env", "package-name": "UsrPkg"}, &answer)
	if answer.ExitCode != 0 || answer.Messages[0].MessageType != "Info" ||
		!strings.HasPrefix(answer.Messages[0].Value, "Compilation for 'parity-env' (operation-id '") ||
		!strings.Contains(answer.Messages[0].Value, "was started and has not finished (MCP response deadline reached)") {
		t.Fatalf("in progress = %+v", answer)
	}
	assertCompileBusy(t, pkgWriteCall(t, session, "compile-creatio", map[string]any{"environment-name": "parity-env"}, nil))
	var status struct {
		Status      string   `json:"status"`
		PackageName string   `json:"package-name"`
		ExitCode    *int     `json:"exit-code"`
		Tail        []string `json:"message-tail"`
	}
	pkgWriteCall(t, session, "compile-status", map[string]any{"environment-name": "parity-env"}, &status)
	if status.Status != "running" || status.PackageName != "UsrPkg" {
		t.Fatalf("running status = %+v", status)
	}
	close(release)
	deadline := time.Now().Add(60 * time.Second)
	for status.Status == "running" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
		pkgWriteCall(t, session, "compile-status", map[string]any{"environment-name": "parity-env"}, &status)
	}
	if status.Status != "failed" || status.ExitCode == nil || *status.ExitCode != 1 || len(status.Tail) == 0 ||
		!strings.HasPrefix(status.Tail[len(status.Tail)-1], "Package compilation failed for 'UsrPkg' (build result 1).") {
		t.Fatalf("finished status = %+v", status)
	}
	if calls := fake.recorded(); !pkgWriteHasCall(calls, `POST /0/ServiceModel/WorkspaceExplorerService.svc/RebuildPackage { "packageName":"UsrPkg" }`) {
		t.Fatalf("calls = %q", calls)
	}
	pkgWriteCall(t, session, "compile-creatio", map[string]any{"environment-name": "missing-env"}, &answer)
	if answer.ExitCode != 1 || !strings.HasPrefix(answer.Messages[0].Value, "[EnvironmentResolutionException] Environment with key 'missing-env' not found.") {
		t.Fatalf("unknown = %+v", answer)
	}
}

func assertCompileBusy(t *testing.T, refused *mcp.CallToolResult) {
	t.Helper()
	envelope, _ := refused.StructuredContent.(map[string]any)
	if text := pkgWriteText(refused); !refused.IsError || envelope["error-class"] != "clio-configuration-build-in-progress" ||
		envelope["configuration-build-in-progress"] != true || envelope["tool"] != "compile-creatio" || envelope["error"] != text ||
		!strings.HasPrefix(text, "'compile-creatio' was not started: THIS clio process is already running a configuration build for 'parity-env', ") {
		t.Fatalf("second compile = %q %#v", text, refused.StructuredContent)
	}
}

// A client that stops waiting (notifications/cancelled) ends its call, not the compile Creatio is running: the
// compile is recorded with its result, and the environment is free for the next one.
func TestCompileCreatioGoesOnWhenTheClientStopsWaiting(t *testing.T) {
	for _, c := range []struct {
		name, route, answer, status string
		exitCode                    int
		args                        map[string]any
	}{
		{"succeeds", "/Rebuild", `{"success":true,"buildResult":0}`, "succeeded", 0, map[string]any{"environment-name": "parity-env"}},
		{"fails", "/RebuildPackage", `{"success":false,"buildResult":1,"errors":[]}`, "failed", 1,
			map[string]any{"environment-name": "parity-env", "package-name": "UsrPkg"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			started, release := make(chan struct{}, 2), make(chan struct{})
			fake := newPkgWriteFake(t, map[string]func(string) (int, string){
				"/SelectQuery": func(string) (int, string) { return 200, `{"success":true,"rows":[]}` },
				c.route: func(string) (int, string) {
					started <- struct{}{}
					<-release
					return 200, c.answer
				},
			})
			session := pkgWriteSession(t, fake, nil)
			ctx, stopWaiting := context.WithCancel(context.Background())
			ended := make(chan error, 1)
			go func() {
				_, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "clio-run", Arguments: map[string]any{"command": "compile-creatio", "args": c.args}})
				ended <- err
			}()
			<-started
			stopWaiting()
			if err := <-ended; err == nil {
				t.Fatal("the abandoned call must not be answered")
			}
			// The cancellation reaches the server on its own: give a wrongly forwarded one time to end the compile.
			time.Sleep(200 * time.Millisecond)
			var status struct {
				Status      string   `json:"status"`
				OperationID string   `json:"operation-id"`
				ExitCode    *int     `json:"exit-code"`
				Tail        []string `json:"message-tail"`
			}
			read := func() {
				pkgWriteCall(t, session, "compile-status", map[string]any{"environment-name": "parity-env"}, &status)
			}
			read()
			operation := status.OperationID
			if status.Status != "running" || operation == "" {
				t.Fatalf("after the client gave up = %+v", status)
			}
			assertCompileBusy(t, pkgWriteCall(t, session, "compile-creatio", map[string]any{"environment-name": "parity-env"}, nil))
			close(release)
			for deadline := time.Now().Add(20 * time.Second); status.Status == "running" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				read()
			}
			if status.Status != c.status || status.OperationID != operation || status.ExitCode == nil || *status.ExitCode != c.exitCode || len(status.Tail) == 0 {
				t.Fatalf("finished = %+v", status)
			}
			var next creatio.CommandResult
			if again := pkgWriteCall(t, session, "compile-creatio", c.args, &next); again.IsError || next.ExitCode != c.exitCode {
				t.Fatalf("the next compile = %q", pkgWriteText(again))
			}
		})
	}
}

func pkgWriteHasCall(calls []string, want string) bool {
	for _, call := range calls {
		if call == want {
			return true
		}
	}
	return false
}
