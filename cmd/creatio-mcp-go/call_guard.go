package main

// What clio decides about a tools/call before the tool runs (McpToolErrorFilter, McpDurableCallToolHandler
// and ClioRunExecutor, measured against clio 8.1.0.142):
//
//   - a name that is no served tool answers clio's unknown-tool outcome with the nearest names, directly
//     (isError with structuredContent) and through clio-run (isError text); names match without regard to
//     case, and a renamed tool still answers to its old name;
//   - clio-run's own arguments must have the published JSON kinds;
//   - a tool that takes one "args" record is refused when the record is missing, instead of running with
//     default values.
//
// The outermost middleware also carries the session to the tools, for the log lines clio forwards to the
// client (notifications/message).

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/redact"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// missingArgsMessage is the .NET binder's text for a tool called without its "args" record.
const missingArgsMessage = "The arguments dictionary is missing a value for the required parameter 'args'. (Parameter 'arguments')"

// toolsWithoutArgsRecord are the clio tools whose C# method takes no "args" record: no parameter at all, or
// named scalar parameters that the tools here check themselves. Every other tool takes one required "args".
var toolsWithoutArgsRecord = map[string]bool{
	"StopAllCreatio": true, "stop-all-creatio": true, "assert-infrastructure": true, "check-settings-health": true,
	"find-empty-iis-port": true, "get-knowledge-feedback-policy": true, "get-telemetry-consent": true,
	"list-creatio-builds": true, "list-environments": true, "list-knowledge-sources": true,
	"show-passing-infrastructure": true, "withdraw-telemetry-consent": true,

	"clear-redis-db-by-credentials": true, "clear-redis-db-by-environment": true, "experimental": true,
	"get-fsm-mode": true, "link-from-repository-by-env-package-path": true, "link-from-repository-by-environment": true,
	"link-from-repository-unlocked": true, "pkg-to-db": true, "pkg-to-file-system": true, "restart-by-credentials": true,
	"restart-by-environment-name": true, "start-creatio": true, "stop-creatio": true, "get-identity-assertion": true,
	"get-identity-public-jwk": true, "check-auth-code-flow": true, "regenerate-identity-signing-key": true,

	"get-tool-contract": true, // its "args" is optional
}

// acceptsEmptyArguments are clio's [McpAcceptsEmptyArguments] tools: a direct call may send {}.
var acceptsEmptyArguments = map[string]bool{"list-apps": true, "get-request-info": true}

// renamedTools is clio's McpToolCompatibilityCatalog: an old name, in lower case, to the tool that replaced it.
var renamedTools = map[string]string{
	"restart-by-environmentname":   "restart-by-environment-name",
	"get-classic-migration-bundle": "get-classic-page-sources",
}

func isExecutor(name string) bool { return name == "clio-run" || name == "clio-run-destructive" }

// resolveToolName is the served tool a caller's name means, or "" when there is none.
func resolveToolName(requested string) string {
	name := strings.TrimSpace(requested)
	if canonical, ok := renamedTools[strings.ToLower(name)]; ok {
		name = canonical
	}
	if name = canonicalToolName(name); !isServedTool(name) {
		return ""
	}
	return name
}

// suggestTargets ranks the nearest names for a call that missed; clio never offers the executors themselves.
func suggestTargets(requested string) []string {
	candidates := []string{}
	for _, name := range servedToolNames() {
		if !isExecutor(name) {
			candidates = append(candidates, name)
		}
	}
	return suggestToolNames(requested, candidates)
}

// notRegisteredText is what clio says about a name that is no tool, after the opening word of the direct
// answer ("Unknown") or of clio-run's ("Error: unknown").
func notRegisteredText(opening, requested string, suggestions []string) string {
	hint := ""
	if len(suggestions) > 0 {
		hint = " Did you mean: " + strings.Join(suggestions, ", ") + "?"
	}
	return opening + " tool '" + requested + "'. It is not a registered clio MCP tool." + hint + " " + contractDiscoveryHint
}

type unknownToolPayload struct {
	Code          string   `json:"code"`
	CorrelationID string   `json:"correlation-id"`
	RequestedName string   `json:"requested-name"`
	Candidates    []string `json:"candidates"`
}

// unknownToolResult is McpDurableCallToolHandler.UnknownToolResult, the answer to a direct call.
func unknownToolResult(requested string) *mcp.CallToolResult {
	suggestions := []string{}
	if requested != "" {
		suggestions = suggestTargets(requested)
	}
	return &mcp.CallToolResult{IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: notRegisteredText("Unknown", requested, suggestions)}},
		StructuredContent: unknownToolPayload{Code: "unknown-tool", CorrelationID: newCorrelationID(),
			RequestedName: requested, Candidates: suggestions}}
}

// unknownTargetResult is ClioRunExecutor's answer to a command that is no tool.
func unknownTargetResult(requested string) *mcp.CallToolResult {
	return toolError(errors.New(notRegisteredText("Error: unknown", requested, suggestTargets(requested))))
}

// printableToolName strips control characters from a caller's tool name and caps its length before the name
// is repeated in an answer (McpDurableCallToolHandler.SanitizeName).
func printableToolName(raw string) string {
	const maxLength = 64
	var name []rune
	for _, character := range strings.TrimSpace(raw) {
		if !unicode.IsControl(character) && len(name) < maxLength {
			name = append(name, character)
		}
	}
	return string(name)
}

// clioRunShapeError refuses clio-run arguments of a wrong JSON kind with clio's texts; nil lets the call
// through. The inner "args" of the wrapped shape {"args": {"command", "args"}} has a text of its own.
func clioRunShapeError(executor string, raw json.RawMessage) error {
	args, err := decodeCallArgs(raw)
	if err != nil {
		return nil // the handler reports arguments that are no JSON object
	}
	command, isString := args["command"].(string)
	if args["command"] != nil && !isString {
		return dataWriteKindBindingError(executor, "command", "a string")
	}
	if _, err := unwrapArgs(executor, map[string]any{"args": args["args"]}); err != nil {
		return err
	}
	inner, _ := args["args"].(map[string]any)
	if strings.TrimSpace(command) != "" || inner == nil {
		return nil
	}
	target, _ := inner["command"].(string)
	if inner["args"] == nil || resolveToolName(target) == "" || isExecutor(resolveToolName(target)) {
		return nil
	}
	if _, ok := inner["args"].(map[string]any); !ok {
		return fmt.Errorf("Error: 'args' for tool '%s' must be a JSON object whose keys are the tool's argument names.", strings.TrimSpace(target))
	}
	return nil
}

// missingArgs refuses a call of a tool that takes one "args" record when the caller sent none; through an
// executor even an empty call needs "args": {}. While CREATIO_* variables name the only target a call needs
// no argument to reach it, so such a call keeps running, as it does for a missing environment-name.
func missingArgs(envs *environments, name string, args map[string]any, viaExecutor bool) error {
	if toolsWithoutArgsRecord[name] || envs.hasDefaultTarget() {
		return nil
	}
	if value, sent := args["args"]; sent && value == nil && len(args) == 1 && !viaExecutor {
		return errors.New("invalid-parameter-type: argument 'args' for MCP tool '" + name +
			"' must be an object. Received a JSON null, and the argument is required.")
	}
	if args == nil && viaExecutor || len(args) == 0 && !viaExecutor && !acceptsEmptyArguments[name] {
		return errors.New(missingArgsMessage)
	}
	return nil
}

// callInfo is what the outermost middleware knows about a tools/call and a tool may need.
type callInfo struct {
	session   *mcp.ServerSession
	requested string // the name the caller used, which may be an old one
}

type callInfoKey struct{}

func callInfoFrom(ctx context.Context) callInfo {
	info, _ := ctx.Value(callInfoKey{}).(callInfo)
	return info
}

// addCallGuards registers the outermost middleware; newServer calls it after every other one.
func addCallGuards(server *mcp.Server) {
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			switch method {
			case "initialize":
				result, err := next(ctx, method, request)
				if session, ok := request.GetSession().(*mcp.ServerSession); ok && err == nil {
					// clio forwards its log lines from the start of the session. The Go SDK sends none until the
					// client sets a level, so the session starts at the lowest one; logging/setLevel still raises it.
					_, _ = next(ctx, "logging/setLevel", &mcp.ServerRequest[*mcp.SetLoggingLevelParams]{
						Session: session, Params: &mcp.SetLoggingLevelParams{Level: "debug"}})
				}
				return result, err
			case "tools/call":
				call, ok := request.(*mcp.ServerRequest[*mcp.CallToolParamsRaw])
				if !ok || call.Params == nil {
					break
				}
				requested := printableToolName(call.Params.Name)
				name := resolveToolName(requested)
				if name == "" {
					return unknownToolResult(requested), nil
				}
				if isExecutor(name) {
					if err := clioRunShapeError(name, call.Params.Arguments); err != nil {
						return toolError(err), nil
					}
				} else if err := argumentShapeError(name, call.Params.Arguments); err != nil {
					return toolError(err), nil
				}
				ctx = context.WithValue(ctx, callInfoKey{}, callInfo{session: call.Session, requested: requested})
				if name != call.Params.Name {
					params := *call.Params
					params.Name = name
					request = &mcp.ServerRequest[*mcp.CallToolParamsRaw]{Session: call.Session, Params: &params, Extra: call.Extra}
				}
				if name == "list-apps" {
					// Its direct call has a handler of its own (main.go); the others get their deadline in callHiddenTool.
					var answer mcp.Result
					result, err := withReadDeadline(ctx, name, func(ctx context.Context) (*mcp.CallToolResult, error) {
						result, err := next(ctx, method, request)
						called, _ := result.(*mcp.CallToolResult)
						return called, err
					})
					if result != nil {
						answer = result
					}
					return answer, err
				}
			}
			return next(ctx, method, request)
		}
	})
}

// forwardFailure sends a classified failure's log line to the client the way clio's McpLogNotifier does: the
// logger names the correlation-id the failure envelope tells the caller to quote. Without a line nothing is sent.
func forwardFailure(ctx context.Context, correlationID, line string) {
	session := callInfoFrom(ctx).session
	if session == nil || correlationID == "" || line == "" {
		return
	}
	_ = session.Log(ctx, &mcp.LoggingMessageParams{Level: "error", Logger: "clio.tool." + correlationID, Data: redact.Text(line)})
}
