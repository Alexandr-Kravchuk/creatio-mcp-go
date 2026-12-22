package panics

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	saved, log := Log, &bytes.Buffer{}
	Log = log
	t.Cleanup(func() { Log = saved })
	return log
}

func brokenTool() {
	var rows []string
	_ = rows[len(rows)]
}

func TestTryStopsAPanicAndLogsItsStackOnce(t *testing.T) {
	log := captureLog(t)
	if crash := Try(func() {}); crash != nil || log.Len() != 0 {
		t.Fatalf("no panic = %v, log %q", crash, log)
	}
	crash := Try(brokenTool)
	if crash == nil || crash.Error() != "internal error: runtime error: index out of range [0] with length 0" {
		t.Fatalf("crash = %v", crash)
	}
	if !strings.HasPrefix(log.String(), "creatio-mcp-go: "+crash.Error()+"\n") || !strings.Contains(log.String(), "panics.brokenTool") {
		t.Fatalf("log = %q", log)
	}
	logged := log.Len()
	if again := Try(func() { crash.Repanic() }); again != crash || log.Len() != logged {
		t.Fatalf("raised again = %v, log grew by %d", again, log.Len()-logged)
	}
	(*Recovered)(nil).Repanic()
}

func TestARecoveredPanicIsRedacted(t *testing.T) {
	log := captureLog(t)
	crash := Try(func() { panic("cannot read https://stand.example/0 with password=replace-me") })
	for _, text := range []string{crash.Error(), log.String()} {
		if strings.Contains(text, "stand.example") || strings.Contains(text, "replace-me") {
			t.Errorf("not redacted: %q", text)
		}
	}
}

func TestGoRunsTheDeferredCallsOfAPanickingGoroutine(t *testing.T) {
	log := captureLog(t)
	done := make(chan struct{})
	Go(func() {
		defer func() { Try(brokenTool); close(done) }()
	})
	<-done
	if !strings.Contains(log.String(), "index out of range") {
		t.Fatalf("log = %q", log)
	}
	released := make(chan struct{})
	Go(func() {
		defer close(released)
		(&Recovered{text: "already logged"}).Repanic()
	})
	<-released // without the guard the test binary would end here
}

// A goroutine started with a plain go statement ends the server when it panics, whatever guards the call.
func TestEveryGoroutineStartsThroughGo(t *testing.T) {
	files := 0
	for _, root := range []string{"../../cmd", "../../internal"} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name := entry.Name()
			if entry.IsDir() && (name == "testdata" || name == "panics") {
				return filepath.SkipDir
			}
			if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			files++
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			ast.Inspect(file, func(node ast.Node) bool {
				if statement, ok := node.(*ast.GoStmt); ok {
					t.Errorf("%s: start this goroutine with panics.Go", set.Position(statement.Pos()))
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 100 {
		t.Fatalf("only %d files were checked", files)
	}
}
