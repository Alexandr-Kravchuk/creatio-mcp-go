package main

// The argument shapes of a tool clio lists in tools/list whose only parameter is the "args" record
// (McpToolErrorFilter.TryRefuseArguments): {"args": {...}} is what the tool publishes, and its fields are also
// accepted flat. A flat call is refused as a whole when one key is not a field of the record, or when two keys
// name the same field: running it would answer with defaults for what the caller meant to say. A tool outside
// tools/list has no such accommodation in clio; here it reads both shapes and checks the keys itself.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/cliocontract"
)

// McpArgumentShapeOutcome, by the names clio logs.
const (
	shapeWrappedFlat      = "WrappedFlat"
	shapeSynthesizedEmpty = "SynthesizedEmpty"
	shapeRefusedUnknown   = "RefusedUnknown"
	shapeRefusedAmbiguous = "RefusedAmbiguous"
)

// recoversUnknownArguments are clio's [McpRecoversUnknownArguments] tools: they answer an unknown key
// themselves.
var recoversUnknownArguments = map[string]bool{"get-tool-contract": true}

// argsRecords maps each tools/list tool whose only parameter is "args" to the fields of that record, in
// clio's order.
var argsRecords = sync.OnceValue(func() map[string][]string {
	records := map[string][]string{}
	for _, tool := range cliocontract.Load().ToolsList {
		var published struct {
			Properties map[string]struct {
				Properties json.RawMessage `json:"properties"`
			} `json:"properties"`
		}
		if json.Unmarshal(tool.InputSchema, &published) != nil || len(published.Properties) != 1 {
			continue
		}
		if record, ok := published.Properties["args"]; ok {
			records[tool.Name] = objectKeys(record.Properties)
		}
	}
	return records
})

// objectKeys are the members of a JSON object in the order they were written, each name once; nil for
// anything that is not an object.
func objectKeys(raw json.RawMessage) []string {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if opening, err := decoder.Token(); err != nil || opening != json.Delim('{') {
		return nil
	}
	var keys []string
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return keys
		}
		if key, ok := name.(string); ok && !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return keys
		}
	}
	return keys
}

// argumentShapeError checks the shape of a direct call and reports it on standard error, as clio does; nil
// lets the call through.
func argumentShapeError(tool string, raw json.RawMessage) error {
	fields, ok := argsRecords()[tool]
	if !ok {
		return nil
	}
	keys := objectKeys(raw)
	wrapped := slices.Contains(keys, "args")
	switch {
	case wrapped && len(keys) == 1:
		return nil
	case len(keys) == 0:
		if acceptsEmptyArguments[tool] {
			reportArgumentShape(tool, shapeSynthesizedEmpty, nil)
		}
		return nil
	case wrapped:
		reportArgumentShape(tool, shapeRefusedAmbiguous, keys)
		return ambiguousArgumentsError(tool, slices.DeleteFunc(slices.Clone(keys), func(key string) bool { return key == "args" }))
	}
	var unknown []string
	spellings := map[string][]string{}
	for _, key := range keys {
		field := slices.IndexFunc(fields, func(field string) bool { return strings.EqualFold(field, key) })
		if field < 0 {
			unknown = append(unknown, key)
			continue
		}
		spellings[fields[field]] = append(spellings[fields[field]], key)
	}
	for _, key := range keys {
		for _, same := range spellings {
			if len(same) > 1 && same[0] == key {
				reportArgumentShape(tool, shapeRefusedAmbiguous, keys)
				return fmt.Errorf("Tool '%s' received %s, which differ only in casing and name the same argument. "+
					"Argument names are matched case-insensitively, so exactly one of them may be sent. "+
					"Nothing ran: which value would win is not decided for you.", tool, quotedCallerKeys(same))
			}
		}
	}
	if len(unknown) > 0 && !recoversUnknownArguments[tool] {
		reportArgumentShape(tool, shapeRefusedUnknown, keys)
		return unknownArgumentsError(tool, fields, unknown)
	}
	reportArgumentShape(tool, shapeWrappedFlat, keys)
	return nil
}

func quotedCallerKeys(keys []string) string {
	quoted := make([]string, len(keys))
	for i, key := range keys {
		quoted[i] = `"` + describeCallerKey(key) + `"`
	}
	return joinCallerKeys(quoted)
}

// reportedShapes holds the tool and outcome pairs already reported: one line each per process, so that a
// frequent call shape does not fill the host's log.
var reportedShapes sync.Map

// shapeLog is standard error, the channel an MCP host captures; tests replace it.
var shapeLog io.Writer = os.Stderr

// reportArgumentShape writes clio's advisory line about a call that was not wrapped in "args". It carries the
// names of the arguments only, never their values.
func reportArgumentShape(tool, outcome string, keys []string) {
	if _, reported := reportedShapes.LoadOrStore([2]string{tool, outcome}, true); reported {
		return
	}
	level := "INF"
	if strings.HasPrefix(outcome, "Refused") {
		level = "WAR"
	}
	_, _ = fmt.Fprintf(shapeLog, "[%s] mcp-argument-shape: tool='%s' outcome=%s keys=[%s]\n", level, tool, outcome, quotedCallerKeys(keys))
}
