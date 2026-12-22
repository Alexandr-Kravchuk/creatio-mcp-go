package creatio

import (
	"encoding/json"
	"testing"
)

// jsondoc.jsonl.gz holds what System.Text.Json says about broken and valid texts: {"text", "strict",
// "lenient"}, "ok" or JsonException.Message for JsonDocument's default options and for clio's marker options.
func TestJSONDocMatchesSystemTextJSON(t *testing.T) {
	checked, failed := 0, 0
	pageRuleLines(t, "jsondoc.jsonl.gz", func(line []byte) {
		var record struct{ Text, Strict, Lenient string }
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		for options, want := range map[jdocOptions]string{{}: record.Strict, jdocLenient: record.Lenient} {
			got := "ok"
			if _, err := jdocParse(record.Text, options); err != nil {
				got = err.Error()
			}
			checked++
			if got != want {
				if failed++; failed < 10 {
					t.Errorf("%q %+v:\n  go:   %s\n  .NET: %s", record.Text, options, got, want)
				}
			}
		}
	})
	if checked < 4000 {
		t.Errorf("only %d texts were checked", checked)
	}
}

func TestJSONDocElements(t *testing.T) {
	root, err := jdocParse(`{"a":1,"b":"x\u0041\n","a":[true,null,{}] }`, jdocOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if last, ok := root.property("a"); !ok || last.raw != `[true,null,{}]` || len(last.enumerateArray()) != 3 {
		t.Errorf("a repeated member must answer with its last value, got %+v", last)
	}
	if len(root.enumerateObject()) != 3 {
		t.Errorf("a repeated member must be enumerated each time, got %d members", len(root.members))
	}
	text, _ := root.property("b")
	if value := text.getString(); value == nil || *value != "xA\n" {
		t.Errorf("getString: %v", value)
	}
	err = pageRuleGuard(func() { text.enumerateArray() })
	if want := "The requested operation requires an element of type 'Array', but the target element has type 'String'."; err == nil || err.Error() != want {
		t.Errorf("got %v, want %s", err, want)
	}
}
