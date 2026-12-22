package main

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// tools.jsonl.gz holds what clio 8.1.0.142 answers to validate-page, update-page and sync-pages for the bodies of
// its own unit tests, alone and placed in the sections of a whole page. The environment is not registered, so an
// answer shows which rule spoke first and whether the body or the environment decided. Its error text is recorded
// as <environment>.
type pageGoldenRow struct {
	Body                   string
	Validate, Update, Sync any
}

const pageGoldenResources = `{"UsrTitle":"T","UsrName":"N"}`

var pageGoldenEnvironment = regexp.MustCompile(`Environment with key 'missing' not found\..*?before a restart\.`)

func TestPageToolsAnswerBodiesLikeClio(t *testing.T) {
	home, data := t.TempDir(), filepath.Join("..", "..", "internal", "creatio", "testdata", "pagerules")
	settings := `{"ActiveEnvironmentKey":"mock","Environments":{"mock":{"Uri":"http://127.0.0.1:9","Login":"l","Password":"p","IsNetCore":true}}}`
	if err := os.WriteFile(filepath.Join(home, "appsettings.json"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CLIO_HOME", home)
	for variable, file := range map[string]string{"CLIO_COMPONENT_REGISTRY_LOCAL_FILE": "registry-web.json", "CLIO_MOBILE_COMPONENT_REGISTRY_LOCAL_FILE": "registry-mobile.json"} {
		path, err := filepath.Abs(filepath.Join(data, file))
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv(variable, path)
	}
	envs := newEnvironments(filepath.Join(home, "appsettings.json"))
	rows := make(chan pageGoldenRow)
	var workers sync.WaitGroup
	for range runtime.GOMAXPROCS(0) {
		session := connectTestClient(t, newMCPServerWithHiddenTools(envs, defaultHiddenToolServices()),
			mcp.NewClient(&mcp.Implementation{Name: "golden", Version: "test"}, nil))
		directory := t.TempDir()
		workers.Add(1)
		go func() {
			defer workers.Done()
			answer := func(command string, args map[string]any) any {
				result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "clio-run", Arguments: map[string]any{"command": command, "args": args}})
				if err != nil {
					return err.Error()
				}
				text := result.Content[0].(*mcp.TextContent).Text
				var decoded any
				if json.Unmarshal([]byte(text), &decoded) != nil {
					decoded = map[string]any{"text": text}
				}
				return pageGoldenPlain(decoded)
			}
			missing := func(args map[string]any) map[string]any {
				args["environment-name"], args["output-directory"] = "missing", directory
				return args
			}
			for row := range rows {
				page := map[string]any{"schema-name": "UsrPage", "body": row.Body, "resources": pageGoldenResources}
				for _, tool := range []struct {
					name string
					args map[string]any
					want any
				}{
					{"validate-page", map[string]any{"body": row.Body, "resources": pageGoldenResources}, row.Validate},
					{"sync-pages", missing(map[string]any{"pages": []any{page}}), row.Sync},
					{"update-page", missing(map[string]any{"schema-name": "UsrPage", "body": row.Body, "resources": pageGoldenResources}), row.Update},
				} {
					got := answer(tool.name, tool.args)
					for attempt := 0; raceDetector && attempt < 5 && pageGoldenText(got) == `{"text":"[redacted]"}`; attempt++ {
						// The redaction gives up after a second and hides the whole text. It needs under 0.1 s for the
						// longest answer, but the race detector on a loaded machine can take longer.
						got = answer(tool.name, tool.args)
					}
					if !reflect.DeepEqual(got, tool.want) {
						t.Errorf("%s of %q\n got %s\nwant %s", tool.name, row.Body, pageGoldenText(got), pageGoldenText(tool.want))
					}
				}
			}
		}()
	}
	file, err := os.Open(filepath.Join(data, "tools.jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	unpacked, err := gzip.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	reader := bufio.NewScanner(unpacked)
	reader.Buffer(nil, 1<<24)
	for reader.Scan() {
		if count++; raceDetector && count%25 != 0 {
			continue // Every body takes minutes under the race detector.
		}
		var row pageGoldenRow
		if err := json.Unmarshal(reader.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		rows <- row
	}
	close(rows)
	workers.Wait()
	if err := reader.Err(); err != nil || count < 2000 {
		t.Fatalf("read %d recorded bodies: %v", count, err)
	}
}

// pageGoldenPlain replaces the text of the environment error.
func pageGoldenPlain(value any) any {
	switch value := value.(type) {
	case string:
		return pageGoldenEnvironment.ReplaceAllString(value, "<environment>")
	case []any:
		for index := range value {
			value[index] = pageGoldenPlain(value[index])
		}
	case map[string]any:
		for key := range value {
			value[key] = pageGoldenPlain(value[key])
		}
	}
	return value
}

func pageGoldenText(value any) string {
	text, _ := json.Marshal(value)
	return string(text)
}
