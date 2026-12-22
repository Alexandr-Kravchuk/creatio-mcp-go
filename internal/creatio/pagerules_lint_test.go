package creatio

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

func init() {
	pageRuleMatrix["Syntax"] = func(body string) any {
		if result := pageRuleSyntax(body); !result.IsValid {
			return pageSyntaxFormatError(result)
		}
		return nil
	}
	pageRuleMatrix["Lint"] = func(body string) any {
		_, program := pageRuleSyntaxAndParse(body)
		return pageRuleLint(program)
	}
	pageRuleCalls["PageBodySyntaxValidator.Validate"] = func(args pageRuleArgs) any {
		result := pageRuleSyntax(args.text("body"))
		answer := map[string]any{"IsValid": result.IsValid, "Line": result.Line, "Column": result.Column, "Message": nil}
		if !result.IsValid {
			answer["Message"] = result.Message
		}
		return answer
	}
}

// The scripts and what clio 8.1.0.142 finds in them lie next to the parser, whose tests read them too.
func TestPageLintMatchesClioOnRecordedScripts(t *testing.T) {
	file, err := os.Open("../jsparser/testdata/clio.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	withFindings := 0
	lines := bufio.NewScanner(unzipped)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var recorded struct {
			Body    string            `json:"body"`
			Message string            `json:"message"`
			Lint    []pageLintFinding `json:"lint"`
		}
		if err := json.Unmarshal(lines.Bytes(), &recorded); err != nil {
			t.Fatal(err)
		}
		if len(recorded.Lint) > 0 {
			withFindings++
		}
		_, program := pageRuleSyntaxAndParse(recorded.Body)
		if got := pageRuleLint(program); len(got)+len(recorded.Lint) > 0 && !reflect.DeepEqual(got, recorded.Lint) {
			t.Errorf("%s\n got %v\nwant %v", recorded.Body, got, recorded.Lint)
		}
	}
	if err := lines.Err(); err != nil || withFindings == 0 {
		t.Fatalf("%d scripts with findings, error %v", withFindings, err)
	}
}

func pageLintRules(body string) string {
	_, program := pageRuleSyntaxAndParse(body)
	var rules []string
	for _, finding := range pageRuleLint(program) {
		rules = append(rules, finding.Rule)
	}
	return strings.Join(rules, " ")
}

func TestPageLintRefusesTooDeepBodies(t *testing.T) {
	nested := func(levels int) string { return strings.Repeat("{", levels) + strings.Repeat("}", levels) }
	if got := pageLintRules(nested(1000)); got != "" {
		t.Errorf("1000 levels: %s", got)
	}
	if got := pageLintRules(nested(1001)); got != pageLintBodyTooDeeplyNested {
		t.Errorf("1001 levels: %s", got)
	}
}

func TestPageSyntaxOfTooDeepBody(t *testing.T) {
	result, program := pageRuleSyntaxAndParse(strings.Repeat("[", 100_000))
	want := pageSyntaxResult{Line: 1, Column: 1, Message: "JavaScript body nesting depth exceeds the safe parser limit " +
		"(potential hostile input or LLM truncation artifact)."}
	if result != want || program != nil {
		t.Errorf("got %+v", result)
	}
}

func TestPageLintFormats(t *testing.T) {
	first := pageLintFinding{Rule: "rule-a", Severity: pageLintError, Line: 3, Column: 7, Message: "Text."}
	second := pageLintFinding{Rule: "rule-b", Severity: pageLintError, Line: 10, Column: 1, Message: "Other"}
	if got, want := pageLintFormatFinding(first), "line 3, column 7: rule-a — Text."; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	want := "Page body lint failed: line 3, column 7: rule-a — Text.; line 10, column 1: rule-b — Other. " +
		"The body was NOT sent to Creatio."
	if got := pageLintFormatErrors([]pageLintFinding{first, second}); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestPageJavaScriptRulesThrowLikeClio(t *testing.T) {
	cases := map[string]struct {
		call func()
		want pageRuleException
	}{
		"FormatErrors without errors": {func() { pageLintFormatErrors(nil) }, pageRuleException{"ArgumentException",
			"FormatErrors is only meaningful when at least one error finding is present. (Parameter 'errors')"}},
		"FormatError of a valid body": {func() { pageSyntaxFormatError(pageSyntaxResult{IsValid: true}) }, pageRuleException{
			"ArgumentException", "FormatError is only meaningful for invalid results. (Parameter 'result')"}},
		"huge number in a regular expression": {func() { pageRuleSyntax(`/\99999999999/`) }, pageRuleException{
			"OverflowException", "Value was either too large or too small for an Int32."}},
	}
	for name, test := range cases {
		func() {
			defer func() {
				if got := recover(); got != test.want {
					t.Errorf("%s: got %v", name, got)
				}
			}()
			test.call()
		}()
	}
}
