package main

// clio fits a get-tool-contract reply into 18 KB (ToolContractShortForm.Fit): it first carries identical error
// codes once ("same-as"), then replaces the largest contracts by their short form until the reply fits. Which
// contracts are cut depends on clio's own serialized sizes, so clioJSONSize counts bytes as System.Text.Json
// writes the C# records: null members included, everything outside plain ASCII escaped. The sizes are checked
// against the full-contract-bytes clio recorded for every contract (TestContractSizesMatchClio).

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/cliocontract"
)

// inlineReplyBudgetBytes is ToolContractShortForm.InlineReplyBudgetBytes.
const inlineReplyBudgetBytes = 18 * 1024

// clioRecord describes a C# record of the contract: its members that System.Text.Json writes even when they
// are null (the recorded answers omit them) and the records inside it.
type clioRecord struct {
	members []string
	nested  map[string]*clioRecord
}

var (
	contractField     = &clioRecord{members: []string{"name", "type", "description"}}
	contractFlow      = &clioRecord{members: []string{"tools", "notes"}}
	contractValidator = &clioRecord{members: []string{"name", "code", "field", "fields", "context", "required"}}
	contractRecord    = &clioRecord{
		members: []string{"name", "description", "input-schema", "output-contract", "error-contract", "aliases", "defaults",
			"examples", "preferred-flow", "fallback-flow", "deprecations", "anti-patterns", "preconditions"},
		nested: map[string]*clioRecord{
			"input-schema": {members: []string{"required", "properties", "any-of", "validators"},
				nested: map[string]*clioRecord{"properties": contractField, "validators": contractValidator}},
			"output-contract": {members: []string{"kind", "success-field", "failure-signals", "fields"},
				nested: map[string]*clioRecord{"fields": contractField}},
			"error-contract": {members: []string{"codes"},
				nested: map[string]*clioRecord{"codes": {members: []string{"code", "message"}}}},
			"aliases":        {members: []string{"scope", "canonical-name", "alias", "status", "message"}},
			"defaults":       {members: []string{"name", "value", "reason"}},
			"examples":       {members: []string{"summary", "arguments"}},
			"preferred-flow": contractFlow, "fallback-flow": contractFlow,
			"deprecations":  {members: []string{"message", "replacement-tools"}},
			"anti-patterns": {members: []string{"pattern", "why"}},
		},
	}
	missRecord = &clioRecord{members: []string{"name", "error"}, nested: map[string]*clioRecord{
		"error": {members: []string{"code", "message", "suggestions", "field-errors"}}}}
	replyRecord = &clioRecord{members: []string{"success", "tools", "error", "index"},
		nested: map[string]*clioRecord{"tools": contractRecord, "not-found": missRecord}}
)

// clioJSONSize is the length of value as System.Text.Json serializes it with its default options. record
// describes value, or the elements of value when it is an array; nil is a plain JSON value.
func clioJSONSize(value any, record *clioRecord) int {
	switch typed := value.(type) {
	case nil:
		return len("null")
	case bool:
		if typed {
			return len("true")
		}
		return len("false")
	case string:
		return clioStringSize(typed)
	case json.Number:
		return len(typed)
	case []any:
		size := len("[]") + max(0, len(typed)-1)
		for _, item := range typed {
			size += clioJSONSize(item, record)
		}
		return size
	case map[string]any:
		size, count := len("{}"), len(typed)
		for key, item := range typed {
			var nested *clioRecord
			if record != nil {
				nested = record.nested[key]
			}
			size += clioStringSize(key) + len(":") + clioJSONSize(item, nested)
		}
		if record != nil {
			for _, member := range record.members {
				if _, present := typed[member]; !present {
					size += clioStringSize(member) + len(":null")
					count++
				}
			}
		}
		return size + max(0, count-1)
	}
	return 0
}

// clioStringSize is the length of a JSON string under JavaScriptEncoder.Default: \uXXXX for every UTF-16 unit
// outside ASCII and for the characters HTML treats specially.
func clioStringSize(text string) int {
	const escaped = len(`\u0000`)
	size := len(`""`)
	for _, character := range text {
		switch {
		case strings.ContainsRune("\\\b\t\n\f\r", character):
			size += 2
		case character > 0xFFFF:
			size += 2 * escaped
		case character < 0x20 || character >= 0x7F || strings.ContainsRune("\"&'+<>`", character):
			size += escaped
		default:
			size++
		}
	}
	return size
}

// decodeContract reads a contract for measuring and editing; numbers keep their spelling.
func decodeContract(contract any) map[string]any {
	encoded, err := json.Marshal(contract)
	if err != nil {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.UseNumber()
	var decoded map[string]any
	if decoder.Decode(&decoded) != nil {
		return nil
	}
	return decoded
}

func contractSize(contract map[string]any) int { return clioJSONSize(contract, contractRecord) }

// fitContracts is ToolContractShortForm.Fit over the complete contracts of the found tools, in the asked
// order. missing are the names of the same lookup that are no tools: they take part of the budget.
func fitContracts(contracts []any, missing []any) []any {
	fitted := make([]map[string]any, len(contracts))
	for i, contract := range contracts {
		fitted[i] = decodeContract(contract)
	}
	total := replySize(fitted, missing)
	if total <= inlineReplyBudgetBytes {
		return contracts
	}
	// Lossless before lossy: identical error codes are carried once before any text is cut.
	shareErrorCodes(fitted)
	total = replySize(fitted, missing)
	sizes, done := make([]int, len(fitted)), make([]bool, len(fitted))
	for i, contract := range fitted {
		sizes[i] = contractSize(contract)
	}
	for total > inlineReplyBudgetBytes {
		largest := -1
		for i := range fitted {
			if !done[i] && (largest < 0 || sizes[i] > sizes[largest]) {
				largest = i
			}
		}
		if largest < 0 {
			break // everything is short already; a lookup of that many tools cannot fit
		}
		done[largest] = true
		short, ok := shortenContract(fitted[largest], sizes[largest])
		if !ok {
			continue
		}
		// A contract with nothing to cut would only gain the short-form markers.
		if size := contractSize(short); size < sizes[largest] {
			fitted[largest] = short
			total += size - sizes[largest]
			sizes[largest] = size
		}
	}
	answer := make([]any, len(fitted))
	for i, contract := range fitted {
		answer[i] = orderedContract(contract)
	}
	return answer
}

// orderedContract writes a contract's members in clio's order, the name first.
type orderedContract map[string]any

func (c orderedContract) MarshalJSON() ([]byte, error) {
	var out bytes.Buffer
	separator := byte('{')
	for _, member := range append(contractRecord.members[:len(contractRecord.members):len(contractRecord.members)], "detail", "full-contract-bytes") {
		value, present := c[member]
		if !present {
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		out.WriteByte(separator)
		separator = ','
		out.WriteString(`"` + member + `":`)
		out.Write(encoded)
	}
	out.WriteByte('}')
	return out.Bytes(), nil
}

// replySize is the size of the whole answer, ToolContractGetResponse.
func replySize(contracts []map[string]any, missing []any) int {
	tools := make([]any, len(contracts))
	for i, contract := range contracts {
		tools[i] = contract
	}
	reply := map[string]any{"success": true, "tools": tools}
	if len(missing) > 0 {
		reply["not-found"] = decodeContract(map[string]any{"misses": missing})["misses"]
	}
	return clioJSONSize(reply, replyRecord)
}

// shareErrorCodes leaves each distinct list of error codes on the first contract that carries it and points
// the others at that contract.
func shareErrorCodes(contracts []map[string]any) {
	first := map[string]string{}
	for _, contract := range contracts {
		errorContract, _ := contract["error-contract"].(map[string]any)
		codes, _ := errorContract["codes"].([]any)
		if len(codes) == 0 || errorContract["same-as"] != nil {
			continue
		}
		key, err := json.Marshal(codes)
		if err != nil {
			continue
		}
		if owner, seen := first[string(key)]; seen {
			contract["error-contract"] = map[string]any{"codes": []any{}, "same-as": owner}
			continue
		}
		first[string(key)], _ = contract["name"].(string)
	}
}

// shortenContract is the short form clio recorded for the contract, with the error codes the reply left on it
// and the size it had before it was cut.
func shortenContract(contract map[string]any, fullBytes int) (map[string]any, bool) {
	name, _ := contract["name"].(string)
	recorded, ok := cliocontract.Load().ShortContracts[name]
	if !ok {
		return nil, false
	}
	short := decodeContract(recorded)
	if errorContract, present := contract["error-contract"]; present {
		short["error-contract"] = errorContract
	}
	short["full-contract-bytes"] = json.Number(strconv.Itoa(fullBytes))
	return short, true
}
