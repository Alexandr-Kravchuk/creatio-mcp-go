package creatio

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const (
	schemaPackageTestErrorPage = `<!DOCTYPE html><html><body>Server Error in '/' Application. secret-marker</body></html>`
	schemaPackageTestLoginPage = `<!DOCTYPE html><html><body><form action="/Login/NuiLogin.aspx">secret-marker</form></body></html>`
)

func schemaPackageTestLayer() map[string]any {
	text := func(value string) []any { return []any{map[string]any{"cultureName": "en-US", "value": value}} }
	return map[string]any{
		"uId": "22222222-2222-2222-2222-222222222222", "name": "UsrParityThing", "caption": text("Parity thing"),
		"package":      map[string]any{"uId": schemaWriteEntTestPackageUID, "name": "UsrParityPkg"},
		"parentSchema": map[string]any{"uId": "33333333-3333-3333-3333-333333333333", "name": "BaseEntity"},
		"extendParent": true, "isSSPAvailable": true, "useDenyRecordRights": true, "isTrackChangesInDB": true,
		"primaryColumn":        map[string]any{"uId": "66666666-6666-6666-6666-666666666666", "name": "Id"},
		"primaryDisplayColumn": map[string]any{"uId": "77777777-7777-7777-7777-777777777777", "name": "UsrZeta"},
		"indexes":              []any{map[string]any{"uId": "x"}, map[string]any{"uId": "y"}},
		"columns": []any{
			map[string]any{"uId": "77777777-7777-7777-7777-777777777777", "name": "UsrZeta", "type": 10, "caption": text("Zeta"), "requirementType": 1,
				"indexed": true, "referenceSchema": map[string]any{"uId": "55555555-5555-5555-5555-555555555555", "name": "Contact"}},
			map[string]any{"uId": "88888888-8888-8888-8888-888888888888", "name": "UsrAlpha", "type": 1},
		},
		"inheritedColumns": []any{
			map[string]any{"uId": "66666666-6666-6666-6666-666666666666", "name": "Id", "type": 0, "requirementType": 2},
			map[string]any{"uId": "99999999-9999-9999-9999-999999999999", "name": "CreatedOn", "type": 7},
		},
	}
}

func schemaPackageTestColumns(result EntitySchemaProperties) string {
	var names []string
	for _, column := range result.Columns {
		names = append(names, column.Source+":"+column.Name)
	}
	return strings.Join(names, ",")
}

func TestPackageSchemaPropertiesReadThePackageLayer(t *testing.T) {
	fake, client := newSchemaWriteEntFake(t)
	fake.schemas["UsrParityThing"] = schemaPackageTestLayer()
	request := EntitySchemaPropertiesRequest{PackageName: "usrparitypkg", SchemaName: "UsrParityThing"}
	result, err := client.GetEntitySchemaProperties(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	// Own columns first, then the inherited ones, both in the designer's order.
	if got := schemaPackageTestColumns(result); got != "own:UsrZeta,own:UsrAlpha,inherited:Id,inherited:CreatedOn" {
		t.Fatalf("columns %s", got)
	}
	zeta := result.Columns[0]
	if zeta.Type != "Lookup" || !zeta.Required || !zeta.Indexed || *zeta.Title != "Zeta" || *zeta.ReferenceSchemaName != "Contact" {
		t.Fatalf("own column %#v", zeta)
	}
	if result.PackageName != "UsrParityPkg" || *result.ParentSchemaName != "BaseEntity" || !result.ExtendParent || *result.PrimaryColumnName != "Id" ||
		*result.PrimaryDisplayColumnName != "UsrZeta" || result.OwnColumnCount != 2 || result.InheritedColumnCount != 2 {
		t.Fatalf("schema %#v", result)
	}
	// The merged view cannot tell these and answers null; the package layer can.
	if result.IndexesCount == nil || *result.IndexesCount != 2 || result.SSPAvailable == nil || !*result.SSPAvailable ||
		result.UseDenyRecordRights == nil || !*result.UseDenyRecordRights || result.UseLiveEditing == nil || *result.UseLiveEditing || result.UseRecordDeactivation == nil {
		t.Fatalf("layer-only fields %#v", result)
	}
	if want := []string{"Select:SysPackage", "GetSchemaDesignItem"}; !reflect.DeepEqual(fake.calls, want) {
		t.Fatalf("calls %v", fake.calls)
	}
	if body := fake.last("GetSchemaDesignItem"); body["packageUId"] != schemaWriteEntTestPackageUID || body["useFullHierarchy"] != false {
		t.Fatalf("designer request %v", body)
	}

	request.RequiredOnly = true
	required, err := client.GetEntitySchemaProperties(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if got := schemaPackageTestColumns(required); got != "own:UsrZeta,inherited:Id" || required.OwnColumnCount != 2 || required.InheritedColumnCount != 2 {
		t.Fatalf("required columns %s, counts %d/%d", got, required.OwnColumnCount, required.InheritedColumnCount)
	}
}

func TestPackageSchemaReadsExplainWhatTheDesignerAnswered(t *testing.T) {
	cases := []struct {
		name, body string
		want       []string
		refuse     []string
		diagnosed  bool
	}{
		{"server error page", schemaPackageTestErrorPage, []string{"Schema 'UsrParityThing' could not be opened in package 'UsrParityPkg'.",
			"These packages contribute 'UsrParityThing' and are not already dependencies of 'UsrParityPkg': UsrOwnerPkg.", "add-package-dependency", "answered with an HTML/XML page instead of JSON"}, []string{"invalid character"}, true},
		{"markup fragment", `<div>Request blocked. secret-marker</div>`, []string{"UsrOwnerPkg", "HTML/XML page instead of JSON"}, nil, true},
		{"no schema", `{"success":true,"schema":null}`, []string{"UsrOwnerPkg", "GetSchemaDesignItem returned no schema for 'UsrParityThing'."}, nil, true},
		{"sign-in page", schemaPackageTestLoginPage, []string{"GetSchemaDesignItem was answered with the Creatio sign-in response instead of JSON", "credentials"},
			[]string{"add-package-dependency", "could not be opened"}, false},
		{"empty", ``, []string{"GetSchemaDesignItem returned an empty response"}, []string{"could not be opened"}, false},
		{"null", `null`, []string{"GetSchemaDesignItem returned an empty response."}, []string{"GetSchemaDesignItem failed"}, false},
		{"not JSON", `oops`, []string{"Parser error: Unexpected character encountered while parsing value: o. Path '', line 0, position 0."}, nil, false},
		{"refusal", `{"success":false,"errorInfo":{"message":"Server says no."}}`, []string{"Server says no."}, []string{"could not be opened"}, false},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			fake, client := newSchemaWriteEntFake(t)
			fake.existing["UsrParityThing"] = "UsrOwnerPkg"
			fake.override["GetSchemaDesignItem"] = func(w http.ResponseWriter, _ []byte) bool { io.WriteString(w, item.body); return true }
			fake.override["GetPackageProperties"] = func(w http.ResponseWriter, _ []byte) bool {
				io.WriteString(w, `{"success":true,"package":{"uId":"`+schemaWriteEntTestPackageUID+`","name":"UsrParityPkg","dependsOnPackages":[]}}`)
				return true
			}
			_, schemaErr := client.GetEntitySchemaProperties(context.Background(), EntitySchemaPropertiesRequest{PackageName: "UsrParityPkg", SchemaName: "UsrParityThing"})
			_, columnErr := client.GetEntitySchemaColumnProperties(context.Background(), EntitySchemaColumnPropertiesRequest{PackageName: "UsrParityPkg", SchemaName: "UsrParityThing", ColumnName: "Id"})
			if schemaErr == nil || columnErr == nil || schemaErr.Error() != columnErr.Error() {
				t.Fatalf("both reads must fail alike:\n%v\n%v", schemaErr, columnErr)
			}
			for _, want := range item.want {
				if !strings.Contains(schemaErr.Error(), want) {
					t.Errorf("%q is not in %q", want, schemaErr)
				}
			}
			for _, refuse := range append(item.refuse, "secret-marker") {
				if strings.Contains(schemaErr.Error(), refuse) {
					t.Errorf("%q is in %q", refuse, schemaErr)
				}
			}
			if looked := fake.count("GetPackageProperties") > 0; looked != item.diagnosed {
				t.Errorf("dependency lookup = %v, calls %v", looked, fake.calls)
			}
		})
	}
	_, client := newSchemaWriteEntFake(t)
	if _, err := client.GetEntitySchemaProperties(context.Background(), EntitySchemaPropertiesRequest{PackageName: "Nope", SchemaName: "UsrParityThing"}); err == nil || err.Error() != "Package 'Nope' was not found." {
		t.Fatalf("missing package: %v", err)
	}
	if _, err := client.GetEntitySchemaProperties(context.Background(), EntitySchemaPropertiesRequest{PackageName: "UsrParityPkg", SchemaName: " "}); err == nil || err.Error() != "schema-name is required." {
		t.Fatalf("missing schema: %v", err)
	}
}

func TestFindEntitySchemaNamesAnAnswerThatIsNotJSON(t *testing.T) {
	for name, item := range map[string]struct{ body, want string }{
		"error page":                 {schemaPackageTestErrorPage, "SelectQuery returned an HTML page instead of JSON. URL: "},
		"xml with a byte-order mark": {"\uFEFF<?xml version=\"1.0\"?><p>secret-marker</p>", "SelectQuery returned an HTML page instead of JSON. URL: "},
		"empty":                      {"", "SelectQuery returned an empty response"},
		"null":                       {"null", "SelectQuery returned an empty response"},
		"text":                       {"oops", "Parser error: 'o' is an invalid start of a value. Path: $ | LineNumber: 0 | BytePositionInLine: 0.. Response preview: oops"},
		"array":                      {"[1]", "Parser error: The JSON value could not be converted to the expected response."},
		"refusal":                    {`{"success":false,"errorInfo":{"message":"Server says no."}}`, "SelectQuery failed: Server says no."},
		"no details":                 {`{"success":false}`, `SelectQuery failed: `},
	} {
		t.Run(name, func(t *testing.T) {
			fake, client := newSchemaWriteEntFake(t)
			fake.override["Select:SysSchema"] = func(w http.ResponseWriter, _ []byte) bool { io.WriteString(w, item.body); return true }
			_, err := client.FindEntitySchemas(context.Background(), EntitySchemaSearchRequest{SchemaName: "UsrParityThing"})
			if err == nil || !strings.Contains(err.Error(), item.want) {
				t.Fatalf("got %v, want %q", err, item.want)
			}
			for _, refuse := range []string{"secret-marker", "Go value", "invalid character"} {
				if strings.Contains(err.Error(), refuse) {
					t.Fatalf("%q is in %q", refuse, err)
				}
			}
		})
	}
}

// The package lookup before every designer read or write names a broken answer the same way.
func TestPackageLookupNamesAnAnswerThatIsNotJSON(t *testing.T) {
	for body, want := range map[string]string{
		schemaPackageTestErrorPage: "SelectQuery returned an HTML page instead of JSON. URL: ",
		"":                         "SelectQuery returned an empty response",
	} {
		fake, client := newSchemaWriteEntFake(t)
		fake.override["Select:SysPackage"] = func(w http.ResponseWriter, _ []byte) bool { io.WriteString(w, body); return true }
		_, err := client.GetEntitySchemaProperties(context.Background(), EntitySchemaPropertiesRequest{PackageName: "UsrParityPkg", SchemaName: "UsrParityThing"})
		if err == nil || !strings.HasPrefix(err.Error(), want) || strings.Contains(err.Error(), "secret-marker") {
			t.Errorf("%.20q: got %v, want %q", body, err, want)
		}
		if fake.count("GetSchemaDesignItem") != 0 {
			t.Errorf("calls %v", fake.calls)
		}
	}
}

// Without a package both property tools read the runtime schema, and clio's reader reports the serializer's text.
func TestMergedSchemaReadsWordAnAnswerThatIsNotJSON(t *testing.T) {
	const start = " LineNumber: 0 | BytePositionInLine: 0."
	for _, item := range []struct {
		body   string
		status int
		want   string
	}{
		{schemaPackageTestErrorPage, 200, "'<' is an invalid start of a value." + start},
		{schemaPackageTestErrorPage, 500, "'<' is an invalid start of a value." + start},
		{"", 200, "The input does not contain any JSON tokens. Expected the input to start with a valid JSON token, when isFinalBlock is true." + start},
		{"\n  oops", 200, "'o' is an invalid start of a value. LineNumber: 1 | BytePositionInLine: 2."},
		{`{"success":false,"errorInfo":{"message":"Server says no."}}`, 500, "Server says no."},
		{`{"success":true,"schema":null}`, 200, "Runtime schema 'UsrParityThing' was not returned by Creatio."},
	} {
		fake, client := newSchemaWriteEntFake(t)
		fake.override["RuntimeEntitySchemaRequest"] = func(w http.ResponseWriter, _ []byte) bool {
			w.WriteHeader(item.status)
			io.WriteString(w, item.body)
			return true
		}
		_, schemaErr := client.GetEntitySchemaProperties(context.Background(), EntitySchemaPropertiesRequest{SchemaName: "UsrParityThing"})
		_, columnErr := client.GetEntitySchemaColumnProperties(context.Background(), EntitySchemaColumnPropertiesRequest{SchemaName: "UsrParityThing", ColumnName: "Id"})
		if schemaErr == nil || schemaErr.Error() != item.want || columnErr == nil || columnErr.Error() != item.want {
			t.Errorf("HTTP %d %q:\n%v\n%v\nwant %s", item.status, item.body, schemaErr, columnErr, item.want)
		}
	}
}

func TestSchemaSignInPageNeedsTheSignInRoute(t *testing.T) {
	for body, want := range map[string]bool{
		schemaPackageTestLoginPage: true,
		"\uFEFF<html><script>require([\"Bootstrap.Login\"])</script></html>":    true,
		"<html><body>The login service failed, please sign in.</body></html>":   false,
		"<html>" + strings.Repeat(" ", 4096) + `<a href="/Login/x"></a></html>`: false,
		`{"path":"/Login/NuiLogin.aspx"}`:                                       false,
	} {
		if got := schemaSignInPage([]byte(body)); got != want {
			t.Errorf("%.60q = %v", body, got)
		}
	}
}

func schemaSyncSeedTestArgs(t *testing.T, operations ...any) SchemaSyncArgs {
	t.Helper()
	args, err := ParseSchemaSyncArgs(map[string]any{"package-name": "UsrParityPkg", "operations": operations})
	if err != nil {
		t.Fatal(err)
	}
	return args
}

func schemaSyncSeedTestFake(t *testing.T) (*schemaWriteEntFake, *Client) {
	fake, client := newSchemaWriteEntFake(t)
	fake.schemas["UsrParityThing"] = schemaPackageTestLayer()
	fake.schemas["UsrParityThing"]["columns"] = []any{map[string]any{"uId": "88888888-8888-8888-8888-888888888888", "name": "UsrAlpha", "type": 1}}
	fake.override["Select:UsrParityThing"] = func(w http.ResponseWriter, _ []byte) bool {
		io.WriteString(w, `{"success":true,"rows":[]}`)
		return true
	}
	fake.override["GetIsFileDesignMode"] = func(w http.ResponseWriter, _ []byte) bool {
		io.WriteString(w, `{"success":true,"value":false}`)
		return true
	}
	return fake, client
}

func TestSchemaSyncSeedDataInsertsAndBindsTheRows(t *testing.T) {
	fake, client := schemaSyncSeedTestFake(t)
	response := SchemaSync(context.Background(), client, "", schemaSyncSeedTestArgs(t,
		map[string]any{"type": "seed-data", "schema-name": "UsrParityThing", "seed-rows": []any{
			map[string]any{"values": map[string]any{"Name": "New"}}, map[string]any{"values": map[string]any{"Name": "Done"}}}}), nil, nil)
	encoded, _ := json.Marshal(response)
	if !response.Success || len(response.Results) != 1 || response.Results[0].Type != "seed-data" || response.Results[0].Status != "completed" {
		t.Fatalf("%s", encoded)
	}
	messages := *response.Results[0].Messages
	if len(messages) != 3 || !strings.HasPrefix(messages[0].Value, "Created row: ") || !strings.HasSuffix(messages[0].Value, "(Name=New)") ||
		!strings.HasSuffix(messages[1].Value, "(Name=Done)") || messages[2].Value != "Done" {
		t.Fatalf("messages %#v", messages)
	}
	if fake.count("InsertQuery") != 2 {
		t.Fatalf("calls %v", fake.calls)
	}
	if bound := fake.last("SaveSchemaData"); bound["entitySchemaName"] != "UsrParityThing" || len(bound["boundRecordIds"].([]any)) != 2 {
		t.Fatalf("binding %v", bound)
	}
}

// A lost answer to an insert may hide a committed row, so the seed is tried once even when the failure looks
// transient; the resume plan carries the operation instead.
func TestSchemaSyncSeedDataIsNotRepeatedAfterATransientFailure(t *testing.T) {
	fake, client := schemaSyncSeedTestFake(t)
	fake.override["InsertQuery"] = func(w http.ResponseWriter, _ []byte) bool {
		io.WriteString(w, `{"success":false,"errorInfo":{"message":"The operation has timed out."}}`)
		return true
	}
	response := SchemaSync(context.Background(), client, "", schemaSyncSeedTestArgs(t,
		map[string]any{"type": "seed-data", "schema-name": "UsrParityThing", "seed-rows": []any{map[string]any{"values": map[string]any{"Name": "New"}}}},
		map[string]any{"type": "update-entity", "schema-name": "UsrParityThing", "columns": []any{map[string]any{"name": "UsrAlpha", "type": "Text"}}}), nil, nil)
	result := response.Results[0]
	if response.Success || len(response.Results) != 1 || result.Status != "failed" || result.Attempts != nil || result.Error == nil ||
		!strings.HasPrefix(*result.Error, "seed-data failed with exit code 1: ") || !strings.Contains(*result.Error, "The operation has timed out.") {
		encoded, _ := json.Marshal(response)
		t.Fatalf("%s", encoded)
	}
	if fake.count("InsertQuery") != 1 || fake.count("SaveSchemaData") != 0 {
		t.Fatalf("calls %v", fake.calls)
	}
	if plan := response.ResumePlan; plan == nil || len(plan.Operations) != 2 || plan.FailedOperation.OperationIndex != 0 {
		t.Fatalf("resume plan %#v", plan)
	}
}
