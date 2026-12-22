package main

// The response deadline of the read tools (clio's McpReadResponseDeadline): a read that outlives it is
// abandoned, and the call answers with a structured creatio-timeout envelope that says a retry is safe,
// instead of leaving the agent waiting. Tools that write keep their own deadlines (operations.go).
//
// clio runs six of its reads in worker processes and bounds those with a separate budget
// (CLIO_MCP_WORKER_BUDGET_SECONDS, also 120 s) and envelope. There are no workers here, but the variable and
// the envelope are part of what a client sees: the call's requests are cancelled where clio kills the worker.

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/panics"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	readDeadlineVariable = "CLIO_MCP_READ_DEADLINE_SECONDS"
	workerBudgetVariable = "CLIO_MCP_WORKER_BUDGET_SECONDS"
	defaultReadDeadline  = 120 * time.Second
)

// workerBudgetTools are the reads clio runs in a worker process (McpWorkerCohort.ShippedNames): the worker
// budget bounds them, and the read deadline does not.
var workerBudgetTools = map[string]bool{"list-pages": true, "list-app-sections": true, "execute-esq": true, "odata-read": true,
	"compile-status": true, "restart-status": true}

// readDeadlineApplies is McpReadDeadlineGate.IsRetrySafe: the read tools, and the two that read Creatio but
// write local files, except the one that streams its progress.
func readDeadlineApplies(tool string) bool {
	annotations := annotationsOf(tool)
	return !annotations.Destructive && tool != "get-app-info" &&
		(annotations.ReadOnly || tool == "get-page" || tool == "get-theme")
}

// withReadDeadline runs a tool call, within the deadline when the tool has one.
func withReadDeadline(ctx context.Context, tool string,
	work func(context.Context) (*mcp.CallToolResult, error)) (*mcp.CallToolResult, error) {
	if !readDeadlineApplies(tool) {
		return work(ctx)
	}
	type outcome struct {
		result *mcp.CallToolResult
		err    error
		crash  *panics.Recovered
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan outcome, 1)
	panics.Go(func() {
		var finished outcome
		finished.crash = panics.Try(func() { finished.result, finished.err = work(workCtx) })
		done <- finished
	})
	deadline, expired := durationFromEnv(readDeadlineVariable, defaultReadDeadline), readTimeoutResult
	if workerBudgetTools[tool] {
		deadline, expired = durationUpTo(workerBudgetVariable, 3600, defaultReadDeadline), workerBudgetResult
	}
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	select {
	case finished := <-done:
		finished.crash.Repanic()
		return finished.result, finished.err
	case <-timer.C:
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return expired(tool, deadline), nil
}

// wholeSeconds is how clio prints a deadline: rounded, and at least 1.
func wholeSeconds(value time.Duration) int { return max(1, int(math.RoundToEven(value.Seconds()))) }

// workerBudgetResult is McpWorkerCallDispatcher.BudgetExpiredResult.
func workerBudgetResult(tool string, budget time.Duration) *mcp.CallToolResult {
	seconds := wholeSeconds(budget)
	text := fmt.Sprintf("MCP tool '%s' did not answer within its %ds worker budget (error-class=creatio-timeout), so clio "+
		"terminated the worker process that was running it. Nothing else in this environment was affected and the call is "+
		"safe to retry.", tool, seconds)
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		StructuredContent: map[string]any{
			"success": false, "error-class": "creatio-timeout", "worker-budget-expired": true,
			"tool": tool, "budget-seconds": seconds, "error": text,
			"retry-guidance": "The Creatio stand did not answer in time. Unlike the in-process deadline this replaces, the " +
				"work was terminated rather than abandoned, so no later call for this environment is affected: retry the same " +
				"call, or narrow it (smaller limit, tighter filter) and retry. Raise the budget with the " + workerBudgetVariable +
				" environment variable if the stand is legitimately slow.",
		},
	}
}

func readTimeoutResult(tool string, deadline time.Duration) *mcp.CallToolResult {
	seconds := wholeSeconds(deadline)
	text := fmt.Sprintf("MCP tool '%s' timed out after %ds (error-class=creatio-timeout). "+
		"It is read-only / non-destructive and safe to retry.", tool, seconds)
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
		StructuredContent: map[string]any{
			"success": false, "error-class": "creatio-timeout", "read-response-timed-out": true,
			"tool": tool, "deadline-seconds": seconds, "error": text,
			"retry-guidance": fmt.Sprintf("This read-only / retry-safe call did not complete within the %ds response deadline, so the "+
				"clio MCP server bounded the response rather than blocking indefinitely. The underlying read may still "+
				"be completing on a busy Creatio stand — this is NOT a failure of the operation. Wait briefly, then "+
				"retry the same call (or narrow it with a filter / smaller limit and retry). If the stand is "+
				"legitimately slow, raise the budget via the %s environment variable.", seconds, readDeadlineVariable),
		},
	}
}
