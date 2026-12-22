package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/hosttools"
	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/redact"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// buildID is stamped at link time with -ldflags "-X main.buildID=...". It exists so a replacement
// experiment can prove WHICH build answered: a resident process and a freshly launched one can be
// asked separately and compared.
var buildID = "unstamped"

// serverVersion reports the release tag a published build is stamped with, or "dev" for a local build.
func serverVersion() string {
	if buildID == "unstamped" {
		return "dev"
	}
	return buildID
}

func main() {
	listJSON := flag.Bool("list-apps-json", false, "write list-apps-compatible JSON to stdout and exit")
	version := flag.Bool("version", false, "print this build's identity and exit")
	resident := flag.Bool("resident", false, "print this build's identity, then stay alive until killed")
	writeProbe := flag.Bool("write-probe", false, "run the write-truthfulness probe and print JSON outcomes")
	flag.Parse()
	if *version {
		fmt.Println(buildID)
		return
	}
	if *resident {
		// Deliberately no Creatio connection: this mode exists only to hold the executable open while
		// something tries to overwrite it on disk.
		fmt.Println(buildID)
		os.Stdout.Sync()
		// NOT select{}: the Go runtime detects that every goroutine is asleep and panics with
		// "all goroutines are asleep - deadlock!", so the process dies immediately and the experiment
		// then measures an overwrite that nothing was holding. Sleep keeps the image mapped for real.
		time.Sleep(30 * time.Minute)
		return
	}
	envs := newEnvironments(creatio.ClioSettingsPath())
	if *writeProbe || *listJSON {
		// The one-shot modes act on the default target: CREATIO_* when set, otherwise clio's active environment.
		client, err := envs.client("", creatio.ConnectionOverrides{})
		if err != nil {
			fatal(err)
		}
		if *writeProbe {
			runWriteProbe(client)
			return
		}
		apps, err := client.ListApps(context.Background())
		if err != nil {
			fatal(err)
		}
		if err := json.NewEncoder(os.Stdout).Encode(apps); err != nil {
			fatal(fmt.Errorf("write JSON: %w", err))
		}
		return
	}
	server := newMCPServerWithHiddenTools(envs, defaultHiddenToolServices())
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		fatal(err)
	}
}

// newMCPServer serves every call that names no environment with one client; tests use it.
func newMCPServer(client *creatio.Client) *mcp.Server {
	return newMCPServerWithHiddenTools(staticEnvironments(client), defaultHiddenToolServices())
}

type hiddenToolServices struct {
	findEmptyIISPort func(context.Context) hosttools.PortDiscoveryResult
	startCreatio     func(context.Context, string, func(float64, float64, string) error) (hosttools.StartResult, error)
}

func defaultHiddenToolServices() hiddenToolServices {
	return hiddenToolServices{
		findEmptyIISPort: func(ctx context.Context) hosttools.PortDiscoveryResult {
			return hosttools.FindEmptyIISPort(ctx, nil)
		},
		startCreatio: func(ctx context.Context, environment string, progress func(float64, float64, string) error) (hosttools.StartResult, error) {
			return hosttools.StartCreatio(ctx, hosttools.StartOptions{EnvironmentName: environment, Progress: progress})
		},
	}
}

func newMCPServerWithHiddenTools(envs *environments, hostTools hiddenToolServices) *mcp.Server {
	server := mcp.NewServer(&mcp.Implementation{Name: "creatio-mcp-go", Version: serverVersion()}, knowledgeServerOptions())
	addKnowledgeHandlers(server)
	// tools/list carries clio's resident tools that this server implements, with clio's description, input
	// schema and annotations (internal/cliocontract). The schemas wrap the arguments in "args"; every tool
	// also accepts them flat. Other tools stay out of tools/list: they are callable by name and through
	// clio-run, and get-tool-contract describes them.
	for _, tool := range residentTools() {
		switch tool.Name {
		case "list-apps":
			server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				args, err := decodeCallArgs(req.Params.Arguments)
				wrapped := isWrapped(args)
				if err == nil {
					args, err = unwrapArgs("list-apps", args)
				}
				if err != nil {
					return toolError(err), nil
				}
				name, err := listAppsEnvironment(args, wrapped)
				if err != nil {
					return toolError(err), nil
				}
				client, err := envs.client(name, creatio.ConnectionOverrides{})
				if err != nil {
					return structuredToolResult(creatio.AppListResponse{Error: redacted(err)}), nil
				}
				response := client.ListAppsResponse(withClioLogin(ctx, "list-apps"))
				// clio's list-apps redacts every failure it reports.
				response.Error = redact.Text(response.Error)
				return structuredToolResult(response), nil
			})
		case "list-environments":
			server.AddTool(tool, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return envs.listEnvironments(), nil
			})
		case "clio-run", "clio-run-destructive":
			// One executor under two names, as in clio: both run any tool (write_safety.go).
			server.AddTool(tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				input, err := clioRunInput(req.Params.Arguments)
				if err != nil {
					return toolError(err), nil
				}
				command, args, err := clioRunTarget(input)
				if err != nil {
					return toolError(err), nil
				}
				// clio's clio-run dispatcher reports a failed inner tool with this prefix.
				return callHiddenTool(ctx, envs, hostTools, command, args,
					progressReporter(ctx, req.Session, req.Params.GetProgressToken()), true, "Error: tool '"+command+"' failed: "), nil
			})
		case "get-tool-contract":
			server.AddTool(tool, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				args, err := decodeCallArgs(req.Params.Arguments)
				if err != nil {
					return toolError(err), nil
				}
				result, err := getToolContract(args, legacyContractClient(req.Session))
				if err != nil {
					return toolError(err), nil
				}
				return result, nil
			})
		default:
			server.AddTool(tool, residentHandler(envs, hostTools))
		}
	}
	order := residentOrder()
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, request mcp.Request) (mcp.Result, error) {
			if method == "tools/list" {
				result, err := next(ctx, method, request)
				if err == nil {
					orderToolsList(result, order)
				}
				return result, err
			}
			if method != "tools/call" {
				return next(ctx, method, request)
			}
			call, ok := request.(*mcp.ServerRequest[*mcp.CallToolParamsRaw])
			if !ok || call.Params == nil || !isHiddenTool(call.Params.Name) {
				return next(ctx, method, request)
			}
			args, err := decodeCallArgs(call.Params.Arguments)
			if err != nil {
				return toolError(err), nil
			}
			return callHiddenTool(ctx, envs, hostTools, call.Params.Name, args,
				progressReporter(ctx, call.Session, call.Params.GetProgressToken()), false, "MCP tool '"+call.Params.Name+"' failed: "), nil
		}
	})
	addCallGuards(server)
	return server
}

// listAppsEnvironment reads list-apps' only argument. As in clio, other keys are refused in the flat
// shape and ignored inside the "args" wrapper, where clio's binder drops them.
func listAppsEnvironment(args map[string]any, wrapped bool) (string, error) {
	var unknown []string
	for key := range args {
		if !strings.EqualFold(key, "environment-name") {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) > 0 && !wrapped {
		return "", unknownArgumentsError("list-apps", []string{"environment-name"}, unknown)
	}
	for key, value := range args {
		if !strings.EqualFold(key, "environment-name") {
			continue
		}
		switch typed := value.(type) {
		case nil:
		case string:
			return typed, nil
		default:
			return "", fmt.Errorf("invalid-parameter-type: argument '%s' for MCP tool 'list-apps' must be a string. Received an incompatible JSON value.", key)
		}
	}
	return "", nil
}

// clioRunInput reads clio-run's {"command", "args"}, also in the wrapped shape
// {"args": {"command", "args"}} that clio's description promises.
func clioRunInput(raw json.RawMessage) (clioRunArgs, error) {
	args, err := decodeCallArgs(raw)
	if err != nil {
		return clioRunArgs{}, err
	}
	if inner, ok := args["args"].(map[string]any); ok && len(args) == 1 {
		if _, wrapped := inner["command"]; wrapped {
			args = inner
			if _, nested := inner["args"]; !nested {
				// The flat wrapped shape {"args": {"command": "x", ...target arguments}}.
				rest := map[string]any{}
				for key, value := range inner {
					if key != "command" {
						rest[key] = value
					}
				}
				args = map[string]any{"command": inner["command"], "args": rest}
			}
		}
	}
	var input clioRunArgs
	if err := decodeStrictArgs(clioRunMembers(args), &input); err != nil {
		return clioRunArgs{}, fmt.Errorf("decode clio-run arguments: %w", err)
	}
	return input, nil
}

func isHiddenTool(name string) bool {
	_, ok := toolContract(name)
	return ok
}

func progressReporter(ctx context.Context, session *mcp.ServerSession, token any) func(float64, float64, string) error {
	if token == nil || session == nil {
		return nil
	}
	return func(progress, total float64, message string) error {
		return session.NotifyProgress(ctx, &mcp.ProgressNotificationParams{
			ProgressToken: token, Progress: progress, Total: total, Message: message,
		})
	}
}

func invokeHiddenTool(ctx context.Context, envs *environments, hostTools hiddenToolServices, name string, args map[string]any,
	progress func(float64, float64, string) error) (*mcp.CallToolResult, error) {
	ctx = withProgress(ctx, progress)
	switch name {
	case "get-sql-schema":
		// clio 8.1.0.142's SqlSchemaGetArgs: schema-name plus SchemaGetBaseArgs' output-file.
		var input struct {
			SchemaName string `json:"schema-name"`
			OutputFile string `json:"output-file"`
		}
		if err := decodeStrictArgs(withoutEnvironmentArgs(args, scopeDirect), &input); err != nil {
			return nil, fmt.Errorf("decode get-sql-schema arguments: %w", err)
		}
		client, failure, err := envs.resolve(name, args, scopeDirect)
		if err != nil {
			return nil, err
		}
		if failure != nil {
			return structuredToolResult(creatio.SQLSchemaResult{Error: redacted(failure)}), nil
		}
		return structuredToolResult(client.GetSQLSchemaTo(ctx, input.SchemaName, input.OutputFile)), nil
	case "get-package-file":
		var input struct {
			PackageName string `json:"package-name"`
			FilePath    string `json:"file-path"`
		}
		if err := decodeStrictArgs(withoutEnvironmentArgs(args, scopeDirect), &input); err != nil {
			return nil, fmt.Errorf("decode get-package-file arguments: %w", err)
		}
		// clio checks both arguments before it resolves the environment.
		if strings.TrimSpace(input.PackageName) == "" {
			return structuredToolResult(creatio.PackageFileResult{Error: "package-name is required and cannot be empty."}), nil
		}
		if strings.TrimSpace(input.FilePath) == "" {
			return structuredToolResult(creatio.PackageFileResult{Error: "file-path is required and cannot be empty."}), nil
		}
		client, failure, err := envs.resolve(name, args, scopeDirect)
		if err != nil {
			return nil, err
		}
		if failure != nil {
			return structuredToolResult(creatio.PackageFileResult{Error: redacted(failure)}), nil
		}
		return structuredToolResult(client.GetPackageFile(ctx, input.PackageName, input.FilePath)), nil
	case "list-package-files":
		var input struct {
			PackageName string `json:"package-name"`
		}
		if err := decodeStrictArgs(withoutEnvironmentArgs(args, scopeDirect), &input); err != nil {
			return nil, fmt.Errorf("decode list-package-files arguments: %w", err)
		}
		// clio checks the package before it resolves the environment.
		if strings.TrimSpace(input.PackageName) == "" {
			return structuredToolResult(creatio.PackageFilesResult{Files: []string{}, Error: "package-name is required and cannot be empty."}), nil
		}
		client, failure, err := envs.resolve(name, args, scopeDirect)
		if err != nil {
			return nil, err
		}
		if failure != nil {
			return structuredToolResult(creatio.PackageFilesResult{Files: []string{}, Error: redacted(failure)}), nil
		}
		return structuredToolResult(client.ListPackageFiles(ctx, input.PackageName)), nil
	case "list-packages":
		var input struct {
			Filter string `json:"filter,omitempty"`
			Limit  *int   `json:"limit,omitempty"`
			Offset int    `json:"offset,omitempty"`
		}
		if err := decodeStrictArgs(withoutEnvironmentArgs(args, scopeName), &input); err != nil {
			return nil, fmt.Errorf("decode list-packages arguments: %w", err)
		}
		client, err := envs.target(name, args, scopeName)
		if err != nil {
			return nil, errors.New(redacted(err))
		}
		result, err := client.ListPackages(ctx, creatio.PackageListRequest{
			Filter: input.Filter, Limit: input.Limit, Offset: input.Offset,
		})
		if err != nil {
			return nil, err
		}
		return structuredToolResult(result), nil
	case "list-app-sections":
		var input struct {
			ApplicationCode string `json:"application-code"`
		}
		if err := decodeStrictArgs(withoutEnvironmentArgs(args, scopeName), &input); err != nil {
			return nil, fmt.Errorf("decode list-app-sections arguments: %w", err)
		}
		// clio checks the application code before it resolves the environment.
		if strings.TrimSpace(input.ApplicationCode) == "" {
			return structuredToolResult(creatio.AppSectionsResult{Error: "application-code is required."}), nil
		}
		client, failure, err := envs.resolve(name, args, scopeName)
		if err != nil {
			return nil, err
		}
		if failure != nil {
			return structuredToolResult(creatio.AppSectionsResult{Error: redacted(failure)}), nil
		}
		// clio's ApplicationSectionGetListTool redacts every failure it reports.
		result := client.ListAppSections(ctx, input.ApplicationCode)
		result.Error = redact.Text(result.Error)
		return structuredToolResult(result), nil
	case "list-pages":
		var input struct {
			PackageName   string `json:"package-name,omitempty"`
			Code          string `json:"code,omitempty"`
			SearchPattern string `json:"search-pattern,omitempty"`
			Limit         *int   `json:"limit,omitempty"`
			UID           string `json:"uid,omitempty"`
		}
		if err := decodeStrictArgs(withoutEnvironmentArgs(args, scopeDirect), &input); err != nil {
			return nil, fmt.Errorf("decode list-pages arguments: %w", err)
		}
		client, failure, err := envs.resolve(name, args, scopeDirect)
		if err != nil {
			return nil, err
		}
		if failure != nil {
			return structuredToolResult(creatio.PageListResult{Error: redacted(failure)}), nil
		}
		return structuredToolResult(client.ListPages(ctx, creatio.PageListRequest{
			PackageName: input.PackageName, ApplicationCode: input.Code,
			SearchPattern: input.SearchPattern, Limit: input.Limit, UID: input.UID,
		})), nil
	case "odata-read":
		// clio 8.1.0.142's ODataReadTool, shared with odata-read-to-file (tool_odata_read142.go).
		return odataReadAnswer(ctx, envs, args)
	case "find-empty-iis-port":
		var input struct{}
		// The port scan is local; clio ignores an environment selector here, and so does this server.
		if err := decodeStrictArgs(withoutEnvironmentArgs(args, scopeName), &input); err != nil {
			return nil, fmt.Errorf("decode find-empty-iis-port arguments: %w", err)
		}
		return structuredToolResult(hostTools.findEmptyIISPort(ctx)), nil
	case "execute-esq":
		// clio 8.1.0.142's ExecuteEsqTool.Run, shared with execute-esq-to-file (tool_esq142.go).
		bound, err := clioBind(name, args, envs.requireEnvironment(esqMembers))
		if err != nil {
			return nil, err
		}
		response, err := esqRun(ctx, envs, name, bound, creatio.ESQMaxResponseBytes, true)
		if err != nil {
			return nil, err
		}
		return toFileResult(response), nil
	case "get-entity-schema-properties":
		var input struct {
			SchemaName   string `json:"schema-name"`
			PackageName  string `json:"package-name,omitempty"`
			RequiredOnly bool   `json:"required-only,omitempty"`
		}
		if err := decodeStrictArgs(withoutEnvironmentArgs(args, scopeName), &input); err != nil {
			return nil, fmt.Errorf("decode get-entity-schema-properties arguments: %w", err)
		}
		if strings.TrimSpace(input.PackageName) != "" {
			return nil, errors.New("package-name reads are not implemented; this probe supports only the merged runtime schema view")
		}
		client, err := envs.target(name, args, scopeName)
		if err != nil {
			return nil, errors.New(redacted(err))
		}
		result, err := client.GetEntitySchemaProperties(ctx, creatio.EntitySchemaPropertiesRequest{
			SchemaName: input.SchemaName, RequiredOnly: input.RequiredOnly,
		})
		if err != nil {
			return nil, err
		}
		return structuredToolResult(result), nil
	case "start-creatio":
		var input struct {
			EnvironmentName string `json:"environmentName"`
		}
		if err := decodeStrictArgs(args, &input); err != nil {
			return nil, fmt.Errorf("decode start-creatio arguments: %w", err)
		}
		if _, present := args["environmentName"]; !present {
			// clio binds the flat parameter environmentName; without it the call is refused before the tool runs.
			return nil, errors.New("The arguments dictionary is missing a value for the required parameter 'environmentName'. (Parameter 'arguments')")
		}
		if strings.TrimSpace(input.EnvironmentName) == "" {
			return resolverFailureEnvelope(&environmentError{message: missingTargetMessage}), nil
		}
		result, err := hostTools.startCreatio(ctx, input.EnvironmentName, progress)
		if err != nil {
			return nil, err
		}
		return structuredToolResult(result), nil
	case "list-environments":
		return envs.listEnvironments(), nil
	default:
		if tool, ok := registeredTools[name]; ok {
			return tool.invoke(ctx, envs, args)
		}
		return nil, fmt.Errorf("unknown tool %q; discover supported names with get-tool-contract", name)
	}
}

func structuredToolResult(value any) *mcp.CallToolResult {
	encoded, err := json.Marshal(value)
	if err != nil {
		return toolError(fmt.Errorf("encode structured tool result: %w", err))
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: string(encoded)}},
		StructuredContent: value,
	}
}

func decodeStrictArgs(args map[string]any, target any) error {
	encoded, err := json.Marshal(args)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

// clioRunArgs are clio-run's arguments; both are optional in clio, which recovers a command sent inside args.
type clioRunArgs struct {
	Command string         `json:"command,omitempty"`
	Args    map[string]any `json:"args,omitempty"`
}

// hiddenToolContracts names the hidden tools dispatched by invokeHiddenTool. get-tool-contract answers with
// clio 8.1.0.142's own contract from internal/cliocontract, which carries every one of them
// (TestHiddenToolContractsAreServedFromClioInventory); an entry here is only a fallback for an inventory that
// lacks the tool. odata-read's entry is the name alone: its hand-written schema still described the
// pre-8.1.0.142 orderBy argument, which clio no longer has (tool_odata_read142.go serves the 8.1.0.142 one).
var hiddenToolContracts = map[string]map[string]any{
	"odata-read": {"name": "odata-read"},
	"get-package-file": {
		"name":        "get-package-file",
		"description": "Read one package-relative file and the generated package project file through ClioGate 2.0.0.47 or newer. Paths must be relative and stay inside the package Files directory.",
		"inputSchema": map[string]any{"type": "object", "required": []string{"package-name", "file-path"}, "properties": map[string]any{
			"package-name": map[string]string{"type": "string"},
			"file-path":    map[string]string{"type": "string"},
		}},
	},
	"get-sql-schema": {
		"name":        "get-sql-schema",
		"description": "Read one uniquely named SQL script schema and its body through the native SqlScriptSchemaDesignerService. With output-file the body is written to that file and left out of the response.",
		"inputSchema": map[string]any{"type": "object", "required": []string{"schema-name"}, "properties": map[string]any{
			"schema-name": map[string]string{"type": "string"},
			"output-file": map[string]string{"type": "string"},
		}},
	},
	"list-package-files": {
		"name":        "list-package-files",
		"description": "List package-relative files materialized by Creatio through ClioGate 2.0.0.47 or newer.",
		"inputSchema": map[string]any{"type": "object", "required": []string{"package-name"}, "properties": map[string]any{
			"package-name": map[string]string{"type": "string"},
		}},
	},
	"list-packages": {
		"name":        "list-packages",
		"description": "List packages from the target Creatio environment. Filters by case-insensitive package-name substring, then pages the sorted result.",
		"inputSchema": map[string]any{
			"type": "object", "properties": map[string]any{
				"filter": map[string]string{"type": "string"},
				"limit":  map[string]any{"type": "integer", "minimum": 0, "default": 50},
				"offset": map[string]any{"type": "integer", "minimum": 0, "default": 0},
			},
		},
	},
	"list-app-sections": {
		"name":        "list-app-sections",
		"description": "List sections of an installed application by its code on the target Creatio environment.",
		"inputSchema": map[string]any{"type": "object", "required": []string{"application-code"}, "properties": map[string]any{
			"application-code": map[string]string{"type": "string"},
		}},
	},
	"list-pages": {
		"name":        "list-pages",
		"description": "List Freedom UI pages by package, application code, schema-name substring and/or UId. Application code resolves through Creatio's ApplicationPackagesService.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{
			"package-name":   map[string]string{"type": "string"},
			"code":           map[string]string{"type": "string"},
			"search-pattern": map[string]string{"type": "string"},
			"limit":          map[string]any{"type": "integer", "minimum": 0, "default": 50},
			"uid":            map[string]string{"type": "string"},
		}},
	},
	"execute-esq": {
		"name":        "execute-esq",
		"description": "Run a raw Creatio DataService SelectQuery against the target Creatio environment. Query is forwarded without translation, including filters, relation paths, ordering and paging. Responses are capped at 200000 UTF-8 bytes.",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"query"},
			"properties": map[string]any{
				"query":   map[string]string{"type": "object", "description": "Raw SelectQuery JSON; include rootSchemaName and any columns, filters, orders, rowCount and rowsOffset."},
				"timeout": map[string]any{"type": "integer", "minimum": 1000, "maximum": 120000, "default": 30000},
			},
		},
	},
	"get-entity-schema-properties": {
		"name":        "get-entity-schema-properties",
		"description": "Read the merged runtime entity-schema metadata from Creatio. This prototype does not implement package-scoped designer reads; target is the target Creatio environment.",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"schema-name"},
			"properties": map[string]any{
				"schema-name":   map[string]string{"type": "string"},
				"required-only": map[string]any{"type": "boolean", "default": false},
			},
		},
	},
	"find-empty-iis-port": {
		"name":        "find-empty-iis-port",
		"description": "Find the first free port in the default IIS deployment range. Windows only; reads IIS bindings and active TCP endpoints.",
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
	},
	"start-creatio": {
		"name":        "start-creatio",
		"description": "Start a registered local Creatio environment through IIS on Windows or dotnet on other platforms. This changes local process/server state.",
		"inputSchema": map[string]any{
			"type":       "object",
			"required":   []string{"environmentName"},
			"properties": map[string]any{"environmentName": map[string]string{"type": "string", "description": "Target registered Clio environment name."}},
		},
	},
}

// clioFailure prefixes a tool failure the way clio does. Argument-binding refusals carry no prefix in clio,
// because they are raised before the tool runs.
func clioFailure(prefix string, err error) error {
	if strings.HasPrefix(err.Error(), "invalid-parameter-type:") {
		return err
	}
	// Redacted as clio's McpToolErrorFilter and clio-run catch blocks redact a raised failure. A request that got
	// no answer is reported by its innermost exception, the SocketException or the cancelled operation, as clio's filter reports it.
	text := err.Error()
	if innermost, ok := creatio.InnermostExceptionText(err); ok {
		text = innermost
	}
	return errors.New(prefix + redact.Text(text))
}

func toolError(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}, IsError: true}
}

func fatal(err error) { fmt.Fprintln(os.Stderr, "creatio-mcp-go:", err); os.Exit(1) }

// runWriteProbe exercises two writes: one that should succeed and is cleaned up, and one that must be
// REFUSED. The refusal is the point — the vendor path can report a refused operation as an empty
// success, and this probe records exactly what is reported instead.
func runWriteProbe(client *creatio.Client) {
	ctx := context.Background()
	results := map[string]any{}

	name := "creatio-mcp-go probe " + time.Now().UTC().Format("20060102T150405Z")
	inserted, err := client.Insert(ctx, "Contact", map[string]any{"Name": name})
	results["insertShouldSucceed"] = inserted
	if err != nil {
		results["insertError"] = err.Error()
	}

	if inserted.Succeeded && inserted.RecordID != "" {
		deleted, err := client.Delete(ctx, "Contact", inserted.RecordID)
		results["deleteCleanup"] = deleted
		if err != nil {
			results["deleteError"] = err.Error()
		}
	}

	// Two different refusals, because they exercise different server behaviour:
	// (a) a schema-level error, which arrives as HTTP 500 with a body;
	// (b) a restricted schema, which is the case that can arrive as HTTP 200 with success:false —
	//     the shape the vendor provider turns into an empty success.
	refused, err := client.Insert(ctx, "Contact", map[string]any{"ThisColumnDoesNotExist": "x"})
	results["refusalBadColumn"] = refused
	if err != nil {
		results["refusalBadColumnError"] = err.Error()
	}
	restricted, err := client.Insert(ctx, "SysSchema", map[string]any{"Name": "probe"})
	results["refusalRestrictedSchema"] = restricted
	if err != nil {
		results["refusalRestrictedError"] = err.Error()
	}

	// A refusal is loud when the client did not claim success AND classified the failure AND kept the
	// server's own words. Requiring one specific class was too narrow: the server refuses in more than
	// one way, and every way must stay loud.
	loud := func(o creatio.WriteOutcome) bool {
		return !o.Succeeded && o.FailureClass != "" && o.FailureDetail != ""
	}
	results["bothRefusalsLoud"] = loud(refused) && loud(restricted)
	results["neitherReportedAsEmptySuccess"] = !refused.Succeeded && !restricted.Succeeded

	_ = json.NewEncoder(os.Stdout).Encode(results)
}
