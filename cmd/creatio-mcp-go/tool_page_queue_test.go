package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/creatio"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const pageQueueBody = `define("UsrP", /**SCHEMA_DEPS*/[]/**SCHEMA_DEPS*/, function/**SCHEMA_ARGS*/()/**SCHEMA_ARGS*/ {
	return {
		viewConfigDiff: /**SCHEMA_VIEW_CONFIG_DIFF*/[]/**SCHEMA_VIEW_CONFIG_DIFF*/,
		viewModelConfigDiff: /**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/,
		modelConfigDiff: /**SCHEMA_MODEL_CONFIG_DIFF*/[]/**SCHEMA_MODEL_CONFIG_DIFF*/,
		handlers: /**SCHEMA_HANDLERS*/[]/**SCHEMA_HANDLERS*/,
		converters: /**SCHEMA_CONVERTERS*/{}/**SCHEMA_CONVERTERS*/,
		validators: /**SCHEMA_VALIDATORS*/{}/**SCHEMA_VALIDATORS*/
	};
});`

// pageQueueSite is a Creatio whose page UsrP belongs to another package than the design package: the first save
// creates a replacing schema there. A save takes effect only when a second one has arrived or a moment has passed,
// so two calls that run side by side both choose their schema before either is saved.
type pageQueueSite struct {
	sync.Mutex
	replacing []string
	arrived   chan struct{}
}

func (s *pageQueueSite) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body struct {
		UID       string `json:"uId"`
		SchemaUID string `json:"schemaUId"`
	}
	_ = json.Unmarshal(raw, &body)
	page, _ := json.Marshal(pageQueueBody)
	layer := func(uid, pkg string) string {
		return `{"uId":"` + uid + `","name":"UsrP","schemaType":9,"package":{"uId":"` + pkg + `","name":"P"},"body":` + string(page) + `,"localizableStrings":[]}`
	}
	answer := `{"success":true}`
	if strings.HasSuffix(r.URL.Path, "/SaveSchema") {
		s.arrived <- struct{}{}
		for deadline := time.Now().Add(300 * time.Millisecond); len(s.arrived) < 2 && time.Now().Before(deadline); {
			time.Sleep(5 * time.Millisecond)
		}
	}
	s.Lock()
	defer s.Unlock()
	switch path := r.URL.Path; {
	case strings.HasSuffix(path, "/Login"):
		answer = `{"Code":0}`
	case strings.HasSuffix(path, "/SelectQuery"):
		uid := "base"
		if strings.Contains(string(raw), "SysPackage.UId") {
			uid = ""
		}
		if len(s.replacing) > 0 {
			uid = s.replacing[0]
		}
		answer = `{"success":true,"rows":[{"UId":"` + uid + `","Checksum":"c"}]}`
		if uid == "" {
			answer = `{"success":true,"rows":[]}`
		}
	case strings.HasSuffix(path, "/GetDesignPackageUId"):
		answer = `{"success":true,"uId":"design"}`
	case strings.HasSuffix(path, "/GetParentSchemas"):
		layers := []string{layer("base", "other")}
		if len(s.replacing) > 0 {
			layers = append([]string{layer(s.replacing[0], "design")}, layers...)
		}
		answer = `{"success":true,"values":[` + strings.Join(layers, ",") + `]}`
	case strings.HasSuffix(path, "/GetSchema"):
		answer = `{"success":true,"schema":` + layer(body.SchemaUID, "design") + `}`
	case strings.HasSuffix(path, "/SaveSchema"):
		known := false
		for _, uid := range s.replacing {
			known = known || uid == body.UID
		}
		if !known {
			s.replacing = append(s.replacing, body.UID)
		}
	}
	_, _ = w.Write([]byte(answer))
}

// Two saves at once must not leave two replacing schemas of one page in the design package: Creatio then saves to
// one and reads the other.
func TestPageSavesAtOnceCreateOneReplacingSchema(t *testing.T) {
	save := map[string]any{"schema-name": "UsrP", "body": pageQueueBody, "force": true}
	calls := map[string]map[string]any{
		"update-page": save,
		"sync-pages":  {"pages": []any{save}},
	}
	for _, pair := range [][2]string{{"update-page", "update-page"}, {"sync-pages", "sync-pages"}, {"update-page", "sync-pages"}} {
		t.Run(pair[0]+" and "+pair[1], func(t *testing.T) {
			site := &pageQueueSite{arrived: make(chan struct{}, 9)}
			server := httptest.NewServer(site)
			defer server.Close()
			client, _ := creatio.NewClient(creatio.Config{BaseURL: server.URL, Login: "example", Password: "replace-me"})
			session := connectTestClient(t, newMCPServer(client), mcp.NewClient(&mcp.Implementation{Name: "page-queue-probe", Version: "test"}, nil))
			t.Chdir(t.TempDir())
			var wait sync.WaitGroup
			answers := make([]string, 2)
			for index, tool := range pair {
				wait.Add(1)
				go func() {
					defer wait.Done()
					result, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "clio-run", Arguments: map[string]any{"command": tool, "args": calls[tool]}})
					if err != nil {
						t.Error(err)
						return
					}
					answers[index] = result.Content[0].(*mcp.TextContent).Text
				}()
			}
			wait.Wait()
			if len(site.replacing) != 1 || len(site.arrived) != 2 {
				t.Errorf("%d saves left %d replacing schemas, want 2 saves and one schema\n%s", len(site.arrived), len(site.replacing), strings.Join(answers, "\n"))
			}
		})
	}
}
