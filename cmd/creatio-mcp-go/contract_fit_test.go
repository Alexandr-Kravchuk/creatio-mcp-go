package main

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/cliocontract"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The fitting decides by clio's own byte counts, so the size of every contract must be the one clio recorded.
func TestContractSizesMatchClio(t *testing.T) {
	inventory := cliocontract.Load()
	for name, short := range inventory.ShortContracts {
		var recorded struct {
			FullBytes int `json:"full-contract-bytes"`
		}
		if err := json.Unmarshal(short, &recorded); err != nil || recorded.FullBytes == 0 {
			t.Fatalf("%s: no recorded size (%v)", name, err)
		}
		if size := contractSize(decodeContract(inventory.Contracts[name])); size != recorded.FullBytes {
			t.Errorf("%s: size = %d, clio recorded %d", name, size, recorded.FullBytes)
		}
	}
}

func lookupContracts(t *testing.T, args map[string]any) (string, []map[string]any) {
	t.Helper()
	session := connectTestClient(t, newMCPServerWithHiddenTools(nil, defaultHiddenToolServices()),
		mcp.NewClient(&mcp.Implementation{Name: "fit-probe", Version: "test"}, nil))
	result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "get-tool-contract", Arguments: map[string]any{"args": args}})
	if err != nil || result.IsError {
		t.Fatalf("get-tool-contract = %#v, %v", result, err)
	}
	text := result.Content[0].(*mcp.TextContent).Text
	var answer struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal([]byte(text), &answer); err != nil {
		t.Fatal(err)
	}
	return text, answer.Tools
}

func TestSeveralContractsFitClioReplyBudget(t *testing.T) {
	names := []string{"create-business-process", "modify-business-process", "describe-business-process", "validate-process-graph",
		"list-user-tasks", "modify-business-process-as-new-version", "set-active-business-process-version"}
	text, tools := lookupContracts(t, map[string]any{"tool-names": names})
	var got []string
	short, shared := 0, 0
	for _, tool := range tools {
		got = append(got, tool["name"].(string))
		if tool["detail"] == "short" {
			short++
		}
		if errorContract, _ := tool["error-contract"].(map[string]any); errorContract["same-as"] != nil {
			shared++
			if codes, ok := errorContract["codes"].([]any); !ok || len(codes) != 0 || !slices.Contains(names, errorContract["same-as"].(string)) {
				t.Errorf("%s: shared error codes = %v", tool["name"], errorContract)
			}
		}
	}
	if !reflect.DeepEqual(got, names) {
		t.Fatalf("tools = %v, want %v", got, names)
	}
	// Even all short these seven take 18815 bytes, in clio too; its e2e suite allows 19000.
	if len(text) > 19000 || short != len(names) || shared == 0 {
		t.Fatalf("reply = %d bytes with %d short contracts and %d shared error lists", len(text), short, shared)
	}
	// Two that do not fit together: the larger one is cut, the smaller stays complete.
	if text, tools := lookupContracts(t, map[string]any{"tool-names": []string{"create-app", "create-business-process"}}); len(text) > inlineReplyBudgetBytes ||
		tools[0]["detail"] != nil || tools[1]["detail"] != "short" {
		t.Fatalf("create-app with create-business-process = %d bytes, details %v and %v", len(text), tools[0]["detail"], tools[1]["detail"])
	}
	// detail=full is the caller's own choice and is never cut.
	if text, _ := lookupContracts(t, map[string]any{"tool-names": names, "detail": "full"}); len(text) <= inlineReplyBudgetBytes {
		t.Fatalf("detail=full was cut to %d bytes", len(text))
	}
}

func TestContractsThatFitStayComplete(t *testing.T) {
	_, tools := lookupContracts(t, map[string]any{"tool-names": []string{"list-packages", "list-environments"}})
	inventory := cliocontract.Load()
	for _, tool := range tools {
		var want map[string]any
		_ = json.Unmarshal(inventory.Contracts[tool["name"].(string)], &want)
		if !reflect.DeepEqual(tool, want) {
			t.Errorf("%s differs from clio's complete contract", tool["name"])
		}
	}
}
