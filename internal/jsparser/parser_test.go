package jsparser

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
)

// recordedAnswer is a line of testdata/clio.jsonl.gz: a script and what clio 8.1.0.142 answers. A script
// without a message is valid. The column counts from 1, as clio prints it.
type recordedAnswer struct {
	Body    string `json:"body"`
	Line    int    `json:"line"`
	Column  int    `json:"column"`
	Message string `json:"message"`
}

func readRecordedAnswers(t *testing.T) []recordedAnswer {
	t.Helper()
	file, err := os.Open("testdata/clio.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unzipped, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	var answers []recordedAnswer
	lines := bufio.NewScanner(unzipped)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var answer recordedAnswer
		if err := json.Unmarshal(lines.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		answers = append(answers, answer)
	}
	if err := lines.Err(); err != nil || len(answers) == 0 {
		t.Fatalf("%d answers read, error %v", len(answers), err)
	}
	return answers
}

func TestParseScriptAnswersLikeClio(t *testing.T) {
	for _, want := range readRecordedAnswers(t) {
		got := recordedAnswer{Body: want.Body}
		if _, err := ParseScript(want.Body); err != nil {
			got.Line, got.Column, got.Message = err.Line, err.Column+1, err.Description
		}
		if got != want {
			t.Errorf("%q\n got %d:%d %s\nwant %d:%d %s", want.Body, got.Line, got.Column, got.Message, want.Line, want.Column, want.Message)
		}
	}
}

func parse(t *testing.T, source string) *Program {
	t.Helper()
	program, err := ParseScript(source)
	if err != nil {
		t.Fatalf("%q: %v", source, err)
	}
	return program
}

// walk calls visit for a node and everything in it, in the order of EachChild.
func walk(node *Node, visit func(*Node)) {
	visit(node)
	node.EachChild(func(child *Node) bool {
		walk(child, visit)
		return true
	})
}

func TestNodePlacesCountUTF16Units(t *testing.T) {
	program := parse(t, "a;\r\n/* 😀\n*/ x = '😀' + call(b);")
	statement := program.Root.Statements()[1]
	call := statement.Expression().Right().Right()
	if call.Kind != KindCall || program.NodeText(call) != "call(b)" {
		t.Fatalf("got %v %q", call.Kind, program.NodeText(call))
	}
	if call.From != (Position{3, 14}) || call.To != (Position{3, 21}) {
		t.Errorf("the call stands at %v to %v", call.From, call.To)
	}
	if call.Start != 24 || call.End != 31 {
		t.Errorf("the call takes %d to %d", call.Start, call.End)
	}
	if got := program.NodeText(statement); got != "x = '😀' + call(b);" {
		t.Errorf("the statement is %q", got)
	}
}

func TestLiteralsHoldTheirMeaning(t *testing.T) {
	cases := map[string]string{
		`'a\x41\u0042\u{1F600}\n\'"'`: "aAB\U0001F600\n'\"",
		`'\101\400\0\8\q'`:            "A 0\x008q",
		"'a\\\r\nb\\\nc'":             "abc",
		`'use\x20strict'`:             "use strict",
		"true":                        "true",
		"`a\r\nb\rc\\\nd\\t\\u0041$`": "a\nb\ncd\tA$",
	}
	for source, want := range cases {
		node := parse(t, "("+source+")").Root.Statements()[0].Expression()
		if node.Kind == KindTemplate {
			node = node.Quasis()[0]
		}
		if node.Value != want {
			t.Errorf("%s: got %q, want %q", source, node.Value, want)
		}
	}
}

func TestSyntaxErrorHasTheIndexOfItsPlace(t *testing.T) {
	_, err := ParseScript("'😀';\n  1 = 2")
	if err == nil {
		t.Fatal("no error")
	}
	want := SyntaxError{Line: 2, Column: 2, Index: 8, Description: "Invalid left-hand side in assignment"}
	if *err != want {
		t.Errorf("got %+v, want %+v", *err, want)
	}
}

// The order is the one of Acornima's ChildNodes, which decides the order of clio's findings.
func TestEachChildFollowsAcornimaOrder(t *testing.T) {
	cases := map[string]string{
		"do a; while (b)":                                 "a b",
		"for (a; b; c) d":                                 "a b c d",
		"for (a of b) c":                                  "a b c",
		"if (a) b; else c":                                "a b c",
		"a ? b : c":                                       "a b c",
		"({a, b: c, [d]: e, ...f})":                       "a b c d e f",
		"({a, b: c = d, ...e} = f)":                       "a b c d e f",
		"[a, , b = c] = d":                                "a b c d",
		"try {a} catch (b) {c} finally {d}":               "a b c d",
		"switch (a) {case b: c; default: d}":              "a b c d",
		"function a(b, c = d) {e}":                        "a b c d e",
		"class a extends b {c = d; [e]() {f} static {g}}": "a b c d e f g",
		"a`${b}${c}`":                                     "a b c",
		"new a(b, ...c)":                                  "a b c",
		"a?.b[c](d)":                                      "a b c d",
		"a: while (b) c":                                  "a b c",
		"async (a) => b":                                  "a b",
		"import(a, b)":                                    "a b",
		"var a = b, c = d":                                "a b c d",
	}
	for source, want := range cases {
		var names []string
		walk(parse(t, source).Root, func(node *Node) {
			if node.Kind == KindIdentifier {
				names = append(names, node.Name)
			}
		})
		if got := strings.Join(names, " "); got != want {
			t.Errorf("%s: got %q, want %q", source, got, want)
		}
	}
}

func TestEachChildStopsWhenTold(t *testing.T) {
	seen := 0
	parse(t, "a; b; c").Root.EachChild(func(*Node) bool { seen++; return seen < 2 })
	if seen != 2 {
		t.Errorf("visited %d children", seen)
	}
}

func TestChildrenLieInsideTheirParent(t *testing.T) {
	for _, answer := range readRecordedAnswers(t) {
		program, err := ParseScript(answer.Body)
		if err != nil {
			continue
		}
		walk(program.Root, func(node *Node) {
			node.EachChild(func(child *Node) bool {
				if child.Start < node.Start || child.End > node.End || child.End < child.Start {
					t.Errorf("%q: kind %d takes %d to %d, its child of kind %d %d to %d", answer.Body,
						node.Kind, node.Start, node.End, child.Kind, child.Start, child.End)
				}
				return true
			})
		})
	}
}

func TestDeepNestingIsRefusedAndDoesNotCrash(t *testing.T) {
	const levels = 1_000_000
	for name, source := range map[string]string{
		"parentheses":  strings.Repeat("(", levels),
		"blocks":       strings.Repeat("{", levels),
		"functions":    strings.Repeat("(function(){", levels),
		"arrows":       strings.Repeat("()=>", levels),
		"operators":    strings.Repeat("!", levels),
		"templates":    strings.Repeat("`${", levels),
		"conditions":   strings.Repeat("if(a)", levels),
		"patterns":     "var " + strings.Repeat("[", levels),
		"regular sets": "/" + strings.Repeat("[", levels) + strings.Repeat("]", levels) + "/v",
	} {
		if _, err := ParseScript(source); err == nil || err.Cause != CauseTooDeep {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if _, err := ParseScript(strings.Repeat("(", 5000) + "a" + strings.Repeat(")", 5000)); err != nil {
		t.Errorf("5000 parentheses: %v", err)
	}
}

// Every block passes its var names outwards. Copying them into all outer scopes took gigabytes here.
func TestVarInNestedBlocksStaysCheap(t *testing.T) {
	const levels = 11_000
	source := strings.Repeat("{var a;", levels) + strings.Repeat("}", levels)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if _, err := ParseScript(source); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if used := (after.TotalAlloc - before.TotalAlloc) >> 20; used > 300 {
		t.Errorf("parsing %d bytes allocated %d MB", len(source), used)
	}
}

// Acornima does not catch the overflow of a reference number, so it is told apart from a syntax error.
func TestHugeRegExpReferenceOverflows(t *testing.T) {
	_, err := ParseScript(`/\2147483648/`)
	if err == nil || err.Cause != CauseOverflow || err.Description != "Value was either too large or too small for an Int32." {
		t.Errorf("got %+v", err)
	}
}

func BenchmarkParseScript(b *testing.B) {
	const handler = "{ request: 'crt.X', handler: async (request, next) => { const a = await request.$context.Name;\n" +
		"if (a) { request.$context.Title = `${a} x`; } return next?.handle(request); } },\n"
	source := fmt.Sprintf("define('X', [], function() { return { handlers: [%s] }; });", strings.Repeat(handler, 300<<10/len(handler)))
	b.SetBytes(int64(len(source)))
	for b.Loop() {
		if _, err := ParseScript(source); err != nil {
			b.Fatal(err)
		}
	}
}
