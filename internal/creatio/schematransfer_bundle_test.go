package creatio

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

const (
	transferUID  = "22222222-2222-2222-2222-222222222222"
	transferGood = `{"Name":"UsrThing","UId":"` + transferUID + `","ManagerName":"EntitySchemaManager"}`
)

// transferPlatformPayload is what Terrasoft.Core's SchemaExporter.FormatExportedSchema returns: indented JSON with a
// line break put before every \n, so before the ones inside the MetaData string too.
func transferPlatformPayload(t *testing.T, metadata string) string {
	t.Helper()
	text, err := json.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	payload := "{\r\n  \"UId\": \"" + transferUID + "\",\r\n  \"ManagerName\": \"EntitySchemaManager\",\r\n  \"Name\": \"UsrThing\",\r\n  \"MetaData\": " + string(text) +
		",\r\n  \"LocalizableValues\": [{\"Culture\": \"en-US\", \"Value\": \"Thing\"}, {\"Culture\": \"uk-UA\", \"Value\": \"Річ\\nдруга\"}, {\"Culture\": \"EN-us\", \"Value\": \"x\"}],\r\n  \"Properties\": []\r\n}"
	return strings.ReplaceAll(payload, `\n`, "\r\n\\n")
}

// transferCreatio answers the three ClioGate routes; the site already owns UsrThing in package Custom.
type transferCreatio struct {
	client   *Client
	data     string            // schemaData of ExportSchema
	answers  map[string]string // an answer that replaces the usual one, by route name
	status   int
	imported []string // schemaData of every ImportSchema
	managers []any    // managerName of every FindSchemaLayers
}

func newTransferCreatio(t *testing.T) *transferCreatio {
	t.Helper()
	site := &transferCreatio{answers: map[string]string{}, status: http.StatusOK}
	layer := `{"packageName":"Custom","schemaName":"UsrThing","schemaUId":"` + transferUID + `","managerName":"EntitySchemaManager"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		if name == "Login" {
			io.WriteString(w, `{"Code":0}`)
			return
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		switch name {
		case "FindSchemaLayers":
			site.managers = append(site.managers, body["managerName"])
		case "ImportSchema":
			site.imported = append(site.imported, body["schemaData"].(string))
		}
		if answer, replaced := site.answers[name]; replaced {
			w.WriteHeader(site.status)
			io.WriteString(w, answer)
			return
		}
		switch name {
		case "ExportSchema":
			data, _ := json.Marshal(site.data)
			io.WriteString(w, `{"success":true,"schema":`+layer+`,"schemaData":`+string(data)+`}`)
		case "FindSchemaLayers":
			io.WriteString(w, `{"success":true,"layers":[`+layer+`]}`)
		default:
			io.WriteString(w, `{"success":true}`)
		}
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{BaseURL: server.URL, Login: "example", Password: "replace-me"})
	if err != nil {
		t.Fatal(err)
	}
	site.client = client
	return site
}

func transferTexts(result CommandResult) string {
	var texts []string
	for _, message := range result.Messages {
		texts = append(texts, message.Value)
	}
	return strings.Join(texts, "\n")
}

// A bundle that export-schema has just written goes back into its package. It used to be refused as one that "does
// not name a schema", because the platform's payload holds raw line breaks inside its strings.
func TestSchemaTransferImportsWhatItExported(t *testing.T) {
	const unsupported = "This Creatio version exposes neither overload."
	for name, metadata := range map[string]string{
		"RawLineBreaks": "{\n  \"MetaData\": {\n    \"A2\": 1.0\n  }\n}",
		// \\n becomes a backslash before a line break: no parser reads that payload, so descriptor.json names the schema.
		"BrokenEscape": `{"Body":"a\nb"}`,
	} {
		t.Run(name, func(t *testing.T) {
			site := newTransferCreatio(t)
			site.data = transferPlatformPayload(t, metadata)
			destination := t.TempDir()
			if result := site.client.ExportSchema(context.Background(), SchemaTransferRequest{SchemaName: "UsrThing", Destination: destination}); result.ExitCode != 0 {
				t.Fatal(transferTexts(result))
			}
			request := SchemaTransferRequest{Path: filepath.Join(destination, "UsrThing"), PackageName: "Custom"}
			result := site.client.ImportSchema(context.Background(), request)
			if text := transferTexts(result); result.ExitCode != 0 || !strings.HasPrefix(text, "Plan: REPLACE schema 'UsrThing' in package 'Custom'.\nImported schema 'UsrThing' (uId="+transferUID+") into package 'Custom'.") {
				t.Fatal(text)
			}
			if len(site.imported) != 1 || site.imported[0] != site.data {
				t.Fatalf("the payload was changed: %q", site.imported)
			}
			site.answers["ImportSchema"] = `{"success":false,"errorInfo":{"message":"` + unsupported + `"}}`
			result = site.client.ImportSchema(context.Background(), request)
			if text := transferTexts(result); result.ExitCode != 1 || text != "Plan: REPLACE schema 'UsrThing' in package 'Custom'.\n"+unsupported {
				t.Fatal(text)
			}
		})
	}
}

// The files of a bundle, byte for byte as clio 8.1.0.142 writes them for the same answer.
func TestSchemaTransferWritesTheBundleFilesOfClio(t *testing.T) {
	site := newTransferCreatio(t)
	site.data = transferPlatformPayload(t, "{\n  \"A2\": 1.0,\n  \"A3\": 1e20,\n  \"A4\": []\n}")
	destination := t.TempDir()
	if result := site.client.ExportSchema(context.Background(), SchemaTransferRequest{SchemaName: "UsrThing", Destination: destination}); result.ExitCode != 0 || len(result.Messages) != 2 {
		t.Fatal(transferTexts(result))
	}
	for file, want := range map[string]string{
		"schema-data.json": site.data,
		"descriptor.json": "{\n  \"schemaName\": \"UsrThing\",\n  \"schemaUId\": \"" + transferUID + "\",\n  \"caption\": null,\n  \"managerName\": \"EntitySchemaManager\",\n" +
			"  \"sourcePackageName\": \"Custom\",\n  \"sourceEnvironmentUrl\": \"" + site.client.config.BaseURL + "\",\n  \"exportedOnUtc\": \"NOW\",\n  \"clioVersion\": \"8.1.0.142\"\n}",
		"metadata.json":                 "{\n  \"A2\": 1.0,\n  \"A3\": 1E+20,\n  \"A4\": []\n}",
		"properties.json":               "[]",
		"resources/resource.en-US.json": "[\n  {\n    \"Culture\": \"en-US\",\n    \"Value\": \"Thing\"\n  },\n  {\n    \"Culture\": \"EN-us\",\n    \"Value\": \"x\"\n  }\n]",
		"resources/resource.uk-UA.json": "[\n  {\n    \"Culture\": \"uk-UA\",\n    \"Value\": \"Річ\\r\\n\\nдруга\"\n  }\n]",
	} {
		raw, err := os.ReadFile(filepath.Join(destination, "UsrThing", filepath.FromSlash(file)))
		if err != nil {
			t.Error(err)
			continue
		}
		got := regexp.MustCompile(`\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,7})?Z`).ReplaceAllString(string(raw), "NOW")
		if runtime.GOOS == "windows" && file != "schema-data.json" {
			got = strings.ReplaceAll(got, "\r\n", "\n")
		}
		if got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", file, got, want)
		}
	}
}

// Which schema a bundle names, measured against clio 8.1.0.142.
func TestSchemaTransferReadsTheIdentityOfABundle(t *testing.T) {
	const (
		descriptor = `{"schemaName":"UsrThing","schemaUId":"` + transferUID + `","managerName":"EntitySchemaManager","exportedOnUtc":"2026-12-22T13:00:00.1234567Z"}`
		unnamed    = "The bundle does not name a schema; it is not a bundle produced by 'clio export-schema'."
		replace    = "Plan: REPLACE schema 'UsrThing' in package 'Custom'."
	)
	with := func(member string) string { return strings.TrimSuffix(transferGood, "}") + "," + member + "}" }
	named := func(name string) string { return strings.Replace(transferGood, `"UsrThing"`, name, 1) }
	for name, test := range map[string]struct{ data, descriptor, want string }{
		"payload alone":                {transferGood, "", replace},
		"byte-order mark":              {"\uFEFF" + transferGood, "\uFEFF" + descriptor, replace},
		"comments and single quotes":   {"/* a */ {Name: 'UsrThing', // b\n'UId': '" + transferUID + "',} // c", "", replace},
		"raw control characters":       {with("\"A\":\"\t\r\n\""), "", replace},
		"escapes":                      {with(`"A":"\ud83d\ude00 \ud83d \u0041\/\'"`), "", replace},
		"64 levels":                    {with(`"A":` + strings.Repeat("[", 63) + strings.Repeat("]", 63)), "", replace},
		"65 levels":                    {with(`"A":` + strings.Repeat("[", 64) + strings.Repeat("]", 64)), "", unnamed},
		"bad escape":                   {with(`"A":"\x"`), "", unnamed},
		"bad escape and a descriptor":  {with(`"A":"\x"`), descriptor, replace},
		"truncated":                    {strings.TrimSuffix(transferGood, "}"), "", unnamed},
		"truncated and a descriptor":   {strings.TrimSuffix(transferGood, "}"), descriptor, replace},
		"text after the object":        {transferGood + " x", "", unnamed},
		"an array and a descriptor":    {"[1]", descriptor, replace},
		"an object as the name":        {named("{}"), "", unnamed},
		"an object and a descriptor":   {named("{}"), descriptor, replace},
		"a null name and a descriptor": {named("null"), descriptor, replace},
		"an empty name is not absent":  {named(`""`), descriptor, unnamed},
		"uid in braces":                {strings.Replace(transferGood, transferUID, "{"+transferUID+"}", 1), descriptor, replace},
		"no uid":                       {`{"Name":"UsrThing"}`, "", "Package 'Custom' already owns a schema named 'UsrThing', but this bundle carries no uId"},
		"another uid":                  {strings.Replace(transferGood, transferUID, strings.ReplaceAll(transferUID, "2", "3"), 1), "", "Package 'Custom' already owns a schema named 'UsrThing', but it is not the one in this bundle"},
		"descriptor of another schema": {transferGood, strings.Replace(descriptor, "UsrThing", "UsrOther", 1), "The descriptor.json of this bundle describes a different schema"},
		"damaged descriptor":           {transferGood, "{", replace},
		"descriptor with an object":    {transferGood, `{"schemaName":{}}`, replace},
		"descriptor with a number":     {transferGood, `{"schemaName":5}`, replace},
		"descriptor with a bad date":   {transferGood, `{"schemaName":"UsrOther","exportedOnUtc":"x"}`, replace},
		"blank":                        {" \r\n", descriptor, "' is empty."},
	} {
		t.Run(name, func(t *testing.T) {
			site := newTransferCreatio(t)
			directory := t.TempDir()
			os.WriteFile(filepath.Join(directory, "schema-data.json"), []byte(test.data), 0600)
			if test.descriptor != "" {
				os.WriteFile(filepath.Join(directory, "descriptor.json"), []byte(test.descriptor), 0600)
			}
			for _, path := range []string{directory, filepath.Join(directory, "schema-data.json")} {
				result := site.client.ImportSchema(context.Background(), SchemaTransferRequest{Path: path, PackageName: "Custom"})
				if text := transferTexts(result); !strings.Contains(text, test.want) || (result.ExitCode == 0) != (test.want == replace) {
					t.Fatal(text)
				}
			}
			for _, data := range site.imported {
				if data != strings.TrimPrefix(test.data, "\uFEFF") {
					t.Errorf("imported %q", data)
				}
			}
		})
	}
}

// managerName narrows the lookup: "" from the payload is sent as it is, an absent one as null.
func TestSchemaTransferSendsTheManagerOfTheBundle(t *testing.T) {
	site := newTransferCreatio(t)
	for _, data := range []string{`{"Name":"UsrThing","ManagerName":""}`, `{"Name":"UsrThing"}`} {
		path := filepath.Join(t.TempDir(), "schema-data.json")
		os.WriteFile(path, []byte(data), 0600)
		site.client.ImportSchema(context.Background(), SchemaTransferRequest{Path: path, PackageName: "Custom", DryRun: true})
	}
	if len(site.managers) != 2 || site.managers[0] != "" || site.managers[1] != nil {
		t.Fatalf("%#v", site.managers)
	}
}

// An answer of a ClioGate route that is not the expected JSON, worded as clio does whatever the HTTP status.
func TestSchemaTransferWordsAnUnreadableGateAnswer(t *testing.T) {
	const route, gate = "/0/rest/CreatioApiGateway/ImportSchema", " Check that cliogate 2.0.0.46 or newer is installed on the environment."
	for name, test := range map[string]struct {
		body, want string
		status     int
	}{
		"page":    {"<html>secret-marker</html>", " did not return a JSON response ('<' is an invalid start of a value. Path: $ | LineNumber: 0 | BytePositionInLine: 0.)." + gate, 200},
		"500":     {"<html>secret-marker</html>", " did not return a JSON response ('<' is an invalid start of a value. Path: $ | LineNumber: 0 | BytePositionInLine: 0.)." + gate, 500},
		"array":   {"[1]", " did not return a JSON response (The JSON value could not be converted to Clio.Command.SchemaTransfer.ImportSchemaGateResponse. Path: $ | LineNumber: 0 | BytePositionInLine: 1.)." + gate, 200},
		"null":    {"null", " returned an empty response.", 200},
		"refused": {`{"success":false,"errorInfo":{"message":"locked"}}`, "locked", 500},
		"silent":  {`{"success":false}`, "Could not import the schema into package 'Custom'.", 200},
		"objects": {`{"success":false,"errorInfo":{"message":{}}}`, "Could not import the schema into package 'Custom'.", 200},
	} {
		t.Run(name, func(t *testing.T) {
			site := newTransferCreatio(t)
			site.answers["ImportSchema"], site.status = test.body, test.status
			path := filepath.Join(t.TempDir(), "schema-data.json")
			os.WriteFile(path, []byte(transferGood), 0600)
			result := site.client.ImportSchema(context.Background(), SchemaTransferRequest{Path: path, PackageName: "Custom"})
			want := test.want
			if strings.HasPrefix(want, " ") {
				want = site.client.config.BaseURL + route + want
			}
			if text := transferTexts(result); result.ExitCode != 1 || text != "Plan: REPLACE schema 'UsrThing' in package 'Custom'.\n"+want {
				t.Fatalf("%s\nwant %s", text, want)
			}
		})
	}
}
