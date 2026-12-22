package main

// The response deadline of the read tools (clio's McpReadResponseDeadline): a read that outlives it is
// abandoned, and the call answers with a structured creatio-timeout envelope that says a retry is safe,
// instead of leaving the agent waiting. Tools that write keep their own deadlines (operations.go).
//
// clio bounds the reads it runs in worker processes with a separate budget (CLIO_MCP_WORKER_BUDGET_SECONDS,
// also 120 s) and says that the worker was terminated. There are no workers here, so every read answers with
// this envelope.

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	readDeadlineVariable = "CLIO_MCP_READ_DEADLINE_SECONDS"
	defaultReadDeadline  = 120 * time.Second
)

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
	}
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan outcome, 1)
	go func() {
		result, err := work(workCtx)
		done <- outcome{result, err}
	}()
	deadline := durationFromEnv(readDeadlineVariable, defaultReadDeadline)
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	select {
	case finished := <-done:
		return finished.result, finished.err
	case <-timer.C:
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return readTimeoutResult(tool, deadline), nil
}

func readTimeoutResult(tool string, deadline time.Duration) *mcp.CallToolResult {
	seconds := max(1, int(math.RoundToEven(deadline.Seconds())))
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
