package creatio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type SchemaTransferRequest struct {
	SchemaName, PackageName, ManagerName, Destination, Path string
	DryRun, AllowNewLayer                                   bool
}

// schemaTransferTimeout stands in for clio's Timeout.Infinite: importing a schema saves it on the site.
const schemaTransferTimeout = 10 * time.Minute

// schemaWriteTransferPost calls one ClioGate schema-transfer route. The body is read whatever the HTTP status, and
// contract is clio's class for it, which clio names when the answer is JSON of another kind.
func (c *Client) schemaWriteTransferPost(ctx context.Context, action, contract string, body map[string]any, fallback string) (*jnode, error) {
	raw, _ := json.Marshal(body)
	route := "rest/CreatioApiGateway/" + action
	response, err := c.serviceRequest(ctx, serviceCall{Route: route, Body: raw, Timeout: schemaTransferTimeout, Limit: schemaWriteResponseBytes})
	if err != nil {
		return nil, err
	}
	node, err := parseJNode(response.payload)
	var problem string
	switch {
	case err != nil:
		problem = schemaParserError(string(response.payload), " Path: $ |", err)
	case node.kind == jkNull:
		return nil, fmt.Errorf("%s returned an empty response.", c.serviceURL(route))
	case !node.isObject():
		position := 1
		if !node.isArray() {
			position = len(bytes.TrimSpace(response.payload))
		}
		problem = fmt.Sprintf("The JSON value could not be converted to Clio.Command.SchemaTransfer.%s. Path: $ | LineNumber: 0 | BytePositionInLine: %d.", contract, position)
	}
	if problem != "" {
		return nil, fmt.Errorf("%s did not return a JSON response (%s). Check that cliogate 2.0.0.46 or newer is installed on the environment.", c.serviceURL(route), problem)
	}
	if success := node.get("success"); success == nil || success.kind != jkBool || !success.flag {
		message := schemaTransferText(node.get("errorInfo"), "message")
		if strings.TrimSpace(message) == "" {
			message = fallback
		}
		return nil, errors.New(message)
	}
	return node, nil
}

func (c *Client) ExportSchema(ctx context.Context, input SchemaTransferRequest) CommandResult {
	name := strings.TrimSpace(input.SchemaName)
	if name == "" {
		return CommandFailure("Schema name cannot be empty.")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return CommandFailure(fmt.Sprintf("'%s' cannot be used as a schema name: it becomes the bundle folder name, so it must not contain a path separator, be a '.' or '..' segment, or carry a character that is invalid in a file name. Pass the plain schema name, and use --destination to choose where the bundle goes.", name))
	}
	anchor, err := pageOutputAnchor(input.Destination)
	if err != nil {
		return CommandFailure(err.Error())
	}
	directory := filepath.Join(anchor, name)
	if strings.TrimSpace(input.Destination) != "" {
		var problem string
		directory, problem = schemaGetResolveOutput(directory)
		if problem != "" {
			return CommandFailure(problem)
		}
	}
	messages := []LogMessage{{MessageType: "Info", Value: fmt.Sprintf("Exporting schema '%s'...", name)}}
	fail := func(err error) CommandResult {
		return CommandResult{ExitCode: 1, Messages: append(messages, LogMessage{MessageType: "Error", Value: err.Error()})}
	}
	nullable := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	node, err := c.schemaWriteTransferPost(ctx, "ExportSchema", "ExportSchemaGateResponse", map[string]any{"schemaName": name, "packageName": nullable(input.PackageName), "managerName": nullable(input.ManagerName)}, fmt.Sprintf("Could not export schema '%s'.", name))
	if err != nil {
		return fail(err)
	}
	data := schemaTransferText(node, "schemaData")
	if data == "" {
		return fail(fmt.Errorf("The environment reported success but returned no payload for schema '%s'.", name))
	}
	if _, err = os.Stat(directory); err == nil {
		return fail(fmt.Errorf("'%s' already exists. Choose another destination, or remove it first — export never overwrites an existing bundle.", directory))
	}
	if err = os.MkdirAll(filepath.Dir(directory), 0755); err != nil {
		return fail(err)
	}
	if err = os.Mkdir(directory, 0755); err != nil {
		return fail(err)
	}
	schema := node.get("schema")
	if err = os.WriteFile(filepath.Join(directory, "descriptor.json"), c.schemaTransferDescriptor(schema), 0600); err == nil {
		err = os.WriteFile(filepath.Join(directory, schemaTransferDataFile), []byte(data), 0600)
	}
	if err != nil {
		os.RemoveAll(directory)
		return fail(err)
	}
	// The payload is on disk and the export has succeeded: the views of it are only for a reader.
	if err = schemaTransferWriteProjections(directory, data); err != nil {
		messages = append(messages, LogMessage{MessageType: "Warning", Value: fmt.Sprintf("The bundle in '%s' was exported, but its human-readable projections could not be written: %s. The authoritative %s is intact and import-schema only reads that file.", directory, err, schemaTransferDataFile)})
	}
	messages = append(messages, LogMessage{MessageType: "Info", Value: fmt.Sprintf("Exported '%s' (uId=%s, manager=%s) from package '%s' to '%s'.", schemaTransferText(schema, "schemaName"), schemaTransferText(schema, "schemaUId"), schemaTransferText(schema, "managerName"), schemaTransferText(schema, "packageName"), directory)})
	return CommandResult{Messages: messages}
}

func (c *Client) ImportSchema(ctx context.Context, input SchemaTransferRequest) CommandResult {
	pkg := strings.TrimSpace(input.PackageName)
	if pkg == "" {
		return CommandFailure("Target package name cannot be empty.")
	}
	path := strings.TrimSpace(input.Path)
	if path == "" {
		return CommandFailure("A bundle path is required.")
	}
	bundle, err := readSchemaBundle(path)
	if err != nil {
		return CommandFailure(err.Error())
	}
	name := schemaTransferValue(bundle.name)
	if strings.TrimSpace(name) == "" {
		return CommandFailure("The bundle does not name a schema; it is not a bundle produced by 'clio export-schema'.")
	}
	response, err := c.schemaWriteTransferPost(ctx, "FindSchemaLayers", "FindSchemaLayersResponse", map[string]any{"schemaName": name, "managerName": bundle.manager}, fmt.Sprintf("Could not look up schema '%s'.", name))
	if err != nil {
		return CommandFailure(err.Error())
	}
	plan, err := schemaTransferPlan(bundle.schemaBundleIdentity, pkg, response.get("layers"), input.AllowNewLayer)
	if err != nil {
		return CommandFailure(err.Error())
	}
	result := NewCommandResult(0, "Info", plan)
	if input.DryRun {
		result.Messages = append(result.Messages, LogMessage{MessageType: "Info", Value: "Dry run: nothing was written."})
		return result
	}
	response, err = c.schemaWriteTransferPost(ctx, "ImportSchema", "ImportSchemaGateResponse", map[string]any{"schemaData": bundle.data, "packageName": pkg}, fmt.Sprintf("Could not import the schema into package '%s'.", pkg))
	if err != nil {
		result.ExitCode = 1
		result.Messages = append(result.Messages, LogMessage{MessageType: "Error", Value: err.Error()})
		return result
	}
	result.Messages = append(result.Messages, LogMessage{MessageType: "Info", Value: fmt.Sprintf("Imported schema '%s' (uId=%s) into package '%s'.", name, schemaTransferValue(bundle.uid), pkg)})
	if importer := schemaTransferText(response, "importResult"); strings.TrimSpace(importer) != "" {
		result.Messages = append(result.Messages, LogMessage{MessageType: "Info", Value: "Platform importer: " + importer})
	}
	result.Messages = append(result.Messages, LogMessage{MessageType: "Warning", Value: "The schema is saved but not built. Run 'clio compile-configuration' when it carries source code, and 'clio update-db-structure' when it changes the database structure."})
	return result
}

// SchemaTransferRequirement checks the minimum ClioGate version before command validation, as clio dispatch does;
// "" when it is met. A package list that could not be read is not a refusal: clio lets that failure propagate to
// its exit -1 envelope (measured against clio 8.1.0.142 with a closed port), so it is returned as err.
func (c *Client) SchemaTransferRequirement(ctx context.Context) (string, error) {
	version, found, err := c.lowestClioGateVersion(ctx)
	if err != nil {
		return "", err
	}
	if found && describeCompareVersions(version, "2.0.0.46") >= 0 {
		return "", nil
	}
	return "To use this command, you need to install the cliogate package version 2.0.0.46 or higher. Install or update the package in the target environment and retry.\nRun 'clio install-gate -e <environment>' (or call the install-gate MCP tool) to install/update cliogate.", nil
}
