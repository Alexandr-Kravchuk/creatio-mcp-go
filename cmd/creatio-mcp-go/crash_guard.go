package main

// A bug in one tool must not end the server, as an exception in a clio tool ends only its call. A panic in a tool
// is answered as a failure the tool raised (callHiddenTool); a panic anywhere else in the handling of a message
// is answered by the middleware here. Work on other goroutines hands its panic over (internal/panics).

import (
	"context"
	"errors"
	"strings"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/panics"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// jsonRPCInternalError is JSON-RPC's code for a failure of the server itself.
const jsonRPCInternalError = -32603

// crashError is what a caller reads about a call that ended with a panic: what is known about its effects, and
// that the server still works.
func crashError(tool string, crash *panics.Recovered) error {
	advice := " The same call will most likely fail again."
	if !annotationsOf(tool).ReadOnly {
		advice = " What the call changed before that is unknown: check it before you call the tool again."
	}
	return errors.New(strings.TrimSuffix(crash.Error(), ".") + ". This is a bug in the MCP server; it ended this call only, and the server " +
		"keeps running." + advice)
}

// addCrashGuard registers the outermost middleware; newMCPServerWithHiddenTools calls it last.
func addCrashGuard(server *mcp.Server) {
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (result mcp.Result, err error) {
			crash := panics.Try(func() { result, err = next(ctx, method, request) })
			if crash == nil {
				return result, err
			}
			if call, ok := request.(*mcp.ServerRequest[*mcp.CallToolParamsRaw]); ok && call.Params != nil {
				tool := printableToolName(call.Params.Name)
				return toolError(clioFailure("MCP tool '"+tool+"' failed: ", crashError(tool, crash))), nil
			}
			return nil, knowledgeWireError(jsonRPCInternalError, crash.Error())
		}
	})
}
