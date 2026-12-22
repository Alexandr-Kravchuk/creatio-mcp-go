package creatio

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The golden data are clio 8.1.0.142's own answers, recorded on the bodies of clio's public unit tests:
//   - matrix.jsonl.gz: every body through every single-body rule. {"body", "answers": {"Class.Method": answer}};
//     a rule missing from answers found nothing (valid without warnings, null, [] or {}).
//   - calls.jsonl.gz: the calls clio's tests make, with all arguments. {"method", "args", "result"}.
//
// A file that ports rules registers them in an init function of its own _test.go file.
var (
	pageRuleMatrix = map[string]func(body string) any{}
	pageRuleCalls  = map[string]func(args pageRuleArgs) any{}
)

// pageRuleArgs are the named arguments of a recorded call.
type pageRuleArgs map[string]json.RawMessage

func (a pageRuleArgs) decode(name string, target any) {
	if raw, ok := a[name]; ok {
		if err := json.Unmarshal(raw, target); err != nil {
			panic(name + ": " + err.Error())
		}
	}
}

// optional is a string argument, nil for null.
func (a pageRuleArgs) optional(name string) (value *string) { a.decode(name, &value); return }

// text is a string argument, "" for null.
func (a pageRuleArgs) text(name string) (value string) { a.decode(name, &value); return }
func (a pageRuleArgs) flag(name string) (value bool)   { a.decode(name, &value); return }

// list is a collection of strings: nil for null, never nil otherwise. A Lazy<> is recorded as {"lazy": [...]}.
func (a pageRuleArgs) list(name string) []string {
	raw := bytes.TrimSpace(a[name])
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	value := []string{}
	if raw[0] == '{' {
		var lazy struct {
			Lazy []string `json:"lazy"`
		}
		a.decode(name, &lazy)
		return append(value, lazy.Lazy...)
	}
	a.decode(name, &value)
	return value
}

// stringMap is a dictionary of strings: nil for null.
func (a pageRuleArgs) stringMap(name string) (value map[string]string) {
	a.decode(name, &value)
	return
}

// pageRuleAnswer brings a rule's answer, or the exception it raised, to the recorded form.
func pageRuleAnswer(t *testing.T, run func() any) any {
	t.Helper()
	var answer any
	if err := pageRuleGuard(func() { answer = run() }); err != nil {
		exception := err.(pageRuleException)
		answer = map[string]any{"throws": exception.typeName + ": " + exception.message}
	}
	if result, ok := answer.(pageRuleResult); ok {
		answer = map[string]any{"IsValid": result.valid(), "Errors": append([]string{}, result.Errors...),
			"Warnings": append([]string{}, result.Warnings...), "ErrorKinds": append([]pageRuleKind{}, result.Kinds...)}
	}
	data, err := json.Marshal(answer)
	if err != nil {
		t.Fatal(err)
	}
	return pageRuleRecorded(t, data)
}

// pageRuleNewUID is the random uId of a string a rule adds.
var pageRuleNewUID = regexp.MustCompile(`\\"uId\\": \\"[0-9a-f-]{36}\\"`)

// pageRuleRecorded decodes an answer; "found nothing" becomes nil whatever its type is.
func pageRuleRecorded(t *testing.T, data []byte) any {
	t.Helper()
	var value any
	if err := json.Unmarshal(pageRuleNewUID.ReplaceAll(data, nil), &value); err != nil {
		t.Fatal(err)
	}
	return pageRuleSilent(value)
}

func pageRuleSilent(value any) any {
	empty := func(value any) bool { list, ok := value.([]any); return value == nil || ok && len(list) == 0 }
	switch typed := value.(type) {
	case map[string]any:
		if empty(typed["ErrorKinds"]) {
			delete(typed, "ErrorKinds")
		}
		if len(typed) == 0 || typed["IsValid"] == true && empty(typed["Errors"]) && empty(typed["Warnings"]) && len(typed) == 3 {
			return nil
		}
	case []any:
		for index := range typed {
			if _, ok := typed[index].(map[string]any); ok {
				typed[index] = pageRuleSilent(typed[index])
			}
		}
		if len(typed) == 0 || !slices.ContainsFunc(typed, func(item any) bool { return item != nil }) {
			return nil
		}
	case bool:
		if !typed {
			return nil
		}
	}
	return value
}

func pageRuleLines(t *testing.T, name string, read func(line []byte)) {
	t.Helper()
	file, err := os.Open(filepath.Join("testdata", "pagerules", name))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(unzipped)
	scanner.Buffer(nil, 1<<22)
	for scanner.Scan() {
		read(scanner.Bytes())
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
}

func pageRuleShorten(value any) string {
	data, _ := json.Marshal(value)
	text := string(data)
	if len(text) > 1500 {
		text = strings.ToValidUTF8(text[:1500], "") + "…"
	}
	return text
}

// pageRuleReport fails the subtest of one rule with its first few differences.
func pageRuleReport(t *testing.T, failures map[string][]string, checked map[string]int) {
	t.Helper()
	for name := range checked {
		t.Run(name, func(t *testing.T) {
			if found := failures[name]; len(found) > 0 {
				t.Errorf("%d of %d answers differ from clio; the first ones:\n%s", len(found), checked[name],
					strings.Join(found[:min(len(found), 4)], "\n"))
			}
		})
	}
}

func TestPageRulesMatchClioOnEveryBody(t *testing.T) {
	failures, checked, missing := map[string][]string{}, map[string]int{}, map[string]bool{}
	pageRuleLines(t, "matrix.jsonl.gz", func(line []byte) {
		var record struct {
			Body    string                     `json:"body"`
			Answers map[string]json.RawMessage `json:"answers"`
		}
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		for name := range record.Answers {
			if pageRuleMatrix[name] == nil {
				missing[name] = true
			}
		}
		for name, rule := range pageRuleMatrix {
			var want any
			if raw, ok := record.Answers[name]; ok {
				want = pageRuleRecorded(t, raw)
			}
			got := pageRuleAnswer(t, func() any { return rule(record.Body) })
			checked[name]++
			if !reflect.DeepEqual(got, want) {
				failures[name] = append(failures[name], "body: "+pageRuleShorten(record.Body)+"\n  go:   "+pageRuleShorten(got)+"\n  clio: "+pageRuleShorten(want))
			}
		}
	})
	pageRuleReport(t, failures, checked)
	pageRuleMissing(t, missing)
}

func TestPageRulesMatchClioOnRecordedCalls(t *testing.T) {
	failures, checked, missing := map[string][]string{}, map[string]int{}, map[string]bool{}
	pageRuleLines(t, "calls.jsonl.gz", func(line []byte) {
		var record struct {
			Method string          `json:"method"`
			Args   pageRuleArgs    `json:"args"`
			Result json.RawMessage `json:"result"`
		}
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		rule := pageRuleCalls[record.Method]
		if rule == nil {
			missing[record.Method] = true
			return
		}
		want := pageRuleRecorded(t, record.Result)
		got := pageRuleAnswer(t, func() any { return rule(record.Args) })
		checked[record.Method]++
		if !reflect.DeepEqual(got, want) {
			failures[record.Method] = append(failures[record.Method], "args: "+pageRuleShorten(record.Args)+"\n  go:   "+pageRuleShorten(got)+"\n  clio: "+pageRuleShorten(want))
		}
	})
	pageRuleReport(t, failures, checked)
	pageRuleMissing(t, missing)
}

// pageRuleMissing fails when clio's answers hold a rule nothing here compares.
func pageRuleMissing(t *testing.T, missing map[string]bool) {
	t.Helper()
	if len(missing) > 0 {
		t.Errorf("recorded rules without a Go port: %s", strings.Join(slices.Sorted(maps.Keys(missing)), ", "))
	}
}
