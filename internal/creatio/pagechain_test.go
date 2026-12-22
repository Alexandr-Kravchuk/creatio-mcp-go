package creatio

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// The rules' verdicts are covered by the recorded answers of clio; these tests cover what the page tools read
// from Creatio for them, and what they do with the verdict.

const (
	pageSchemaRoute    = "/0/ServiceModel/ClientUnitSchemaDesignerService.svc/GetSchema"
	pageHierarchyRoute = "/0/ServiceModel/ClientUnitSchemaDesignerService.svc/GetParentSchemas"
	pageQueryRoute     = "/0/DataService/json/SyncReply/SelectQuery"
	pageProcessRoute   = "/0/DataService/json/SyncReply/ProcessSchemaRequest"
	pageRefusal        = `{"success":false,"errorInfo":{"message":"locked by admin"}}`
)

// pageRuleStand is the page stand with answers of its own per route, and a count of the calls.
type pageRuleStand struct {
	pageWriteStand
	answers map[string]string
	// onSave runs after a schema was saved.
	onSave func()
}

func newPageRuleStand(t *testing.T) (*pageRuleStand, PageWriteTarget) {
	t.Helper()
	t.Setenv("CLIO_HOME", t.TempDir())
	for variable, file := range map[string]string{"CLIO_COMPONENT_REGISTRY_LOCAL_FILE": "registry-web.json", "CLIO_MOBILE_COMPONENT_REGISTRY_LOCAL_FILE": "registry-mobile.json"} {
		path, err := filepath.Abs(filepath.Join("testdata", "pagerules", file))
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv(variable, path)
	}
	stand := &pageRuleStand{pageWriteStand{t: t, checksums: []string{""}, ownBody: pageWriteTestPage("[]")}, map[string]string{}, func() {}}
	server := groupCServer(t, func(path string, body map[string]any) (int, string) {
		if answer, ok := stand.answers[path]; ok {
			return http.StatusOK, answer
		}
		if path == pageQueryRoute && body["rootSchemaName"] == "VwProcessLib" {
			filters, _ := json.Marshal(body["filters"])
			if !strings.Contains(strings.ToLower(string(filters)), "usrproc") {
				return http.StatusOK, `{"success":true,"rows":[]}`
			}
			return http.StatusOK, `{"success":true,"rows":[{"Id":"aaaaaaaa-0000-0000-0000-000000000001","Name":"UsrProc","Caption":"Proc",` +
				`"VersionParentUId":"aaaaaaaa-0000-0000-0000-000000000001","IsActiveVersion":true}]}`
		}
		if columns, _ := json.Marshal(body["columns"]); path == pageQueryRoute && strings.Contains(string(columns), "PackageUId") {
			return http.StatusOK, `{"success":true,"rows":[{"UId":"own","Name":"UsrP","PackageUId":"design","PackageName":"Pkg","ParentSchemaName":"BlankPageTemplate"}]}`
		}
		// The version probe and the package details are optional: a page is read and saved without them.
		if strings.HasSuffix(path, "/GetApplicationInfo") || strings.HasSuffix(path, "/GetSysInfo") || strings.HasSuffix(path, "/GetPackageProperties") {
			return http.StatusNotFound, ""
		}
		if strings.HasSuffix(path, "/SaveSchema") {
			defer stand.onSave()
		}
		return stand.handle(path, body)
	})
	t.Cleanup(server.Close)
	return stand, PageWriteTarget{Client: newFormsTestClient(t, server.URL)}
}

// pageUpdateRun is what update-page does with a request: the gates, then the command.
func pageUpdateRun(t *testing.T, target PageWriteTarget, request PageUpdateRequest) PageUpdateResponse {
	t.Helper()
	request.SchemaName = "UsrP"
	preflight := mustCheckUpdate(t, target, &request)
	if preflight.Failure != nil {
		return *preflight.Failure
	}
	response := target.Client.UpdatePage(context.Background(), &request)
	response.Warnings = append(preflight.Warnings, response.Warnings...)
	request.FinishPageWarnings(&response)
	return response
}

func pageSyncRun(t *testing.T, target PageWriteTarget, pages ...PageSyncPageInput) []PageSyncPageResult {
	t.Helper()
	for index := range pages {
		pages[index].SchemaName = "UsrP"
	}
	return mustSyncBatch(t, target, PageSyncRequest{Pages: pages, Validate: true}).Save(context.Background()).Pages
}

func pageInput(label string) string {
	page := pageWriteTestPage(`[{"operation":"insert","name":"F","values":{"type":"crt.Input","label":"` + label +
		`","control":"$UsrName"},"parentName":"MainContainer","propertyName":"items","index":0}]`)
	return pageSectionWith(page, "SCHEMA_VIEW_MODEL_CONFIG_DIFF", `[{"operation":"merge","path":["attributes"],"values":{"UsrName":{}}}]`)
}

func pageSectionWith(body, marker, content string) string {
	quoted := "/**" + marker + "*/"
	return strings.Replace(body, quoted+"[]"+quoted, quoted+content+quoted, 1)
}

func warned(warnings []string, part string) bool {
	return strings.Contains(strings.Join(warnings, "\n"), part)
}

func TestPageLabelMayUseAKeyTheSchemaStores(t *testing.T) {
	stand, target := newPageRuleStand(t)
	stored, missing := pageInput("$Resources.Strings.Keep"), pageInput("$Resources.Strings.UsrNone")
	if response := pageUpdateRun(t, target, PageUpdateRequest{Body: stored, Validate: true}); !response.Success {
		t.Fatalf("update-page of a stored key: %#v", response)
	}
	if pages := pageSyncRun(t, target, PageSyncPageInput{Body: stored}); !pages[0].Success {
		t.Fatalf("sync-pages of a stored key: %#v", pages[0])
	}
	const refusal = "Validation failed: invalid form field bindings: "
	response := pageUpdateRun(t, target, PageUpdateRequest{Body: missing, Validate: true})
	if response.Success || !strings.HasPrefix(response.Error, refusal) || len(response.Warnings) != 0 {
		t.Fatalf("update-page of an unknown key: %#v", response)
	}
	const unread = "Persisted resource keys could not be read; the stricter resource-key verdict stands. locked by admin"
	stand.answers[pageSchemaRoute] = pageRefusal
	response = pageUpdateRun(t, target, PageUpdateRequest{Body: stored, Validate: true})
	if response.Success || !strings.HasPrefix(response.Error, refusal) || !warned(response.Warnings, unread) {
		t.Fatalf("update-page with unreadable keys: %#v", response)
	}
	pages := pageSyncRun(t, target, PageSyncPageInput{Body: stored})
	if pages[0].Success || !warned(pages[0].Validation.Warnings, unread) {
		t.Fatalf("sync-pages with unreadable keys: %#v", pages[0])
	}
}

func TestSyncPagesJudgesARepeatedSchemaAfterTheFirstSave(t *testing.T) {
	stand, target := newPageRuleStand(t)
	stores := func(keys ...string) {
		for index, key := range keys {
			keys[index] = `{"uId":"` + key + `","name":"` + key + `","values":[{"cultureName":"en-US","value":"v"}]}`
		}
		stand.answers[pageSchemaRoute] = `{"success":true,"schema":{"uId":"own","name":"UsrP","body":"","localizableStrings":[` + strings.Join(keys, ",") + `]}}`
	}
	// The first body needs a stored key, so the keys are read before its save; the second needs the key that
	// save registered.
	first, second := pageInput("$Resources.Strings.Keep"), pageInput("$Resources.Strings.UsrLabel")
	stores("Keep")
	stand.onSave = func() { stores("Keep", "UsrLabel") }
	pages := pageSyncRun(t, target, PageSyncPageInput{Body: first, Resources: `{"UsrLabel":"Label"}`}, PageSyncPageInput{Body: second})
	if !pages[0].Success || !pages[1].Success {
		t.Fatalf("pages %#v", pages)
	}
	stores("Keep")
	stand.onSave = func() {}
	pages = pageSyncRun(t, target, PageSyncPageInput{Body: first}, PageSyncPageInput{Body: second})
	if !pages[0].Success || pages[1].Success || !strings.HasPrefix(pages[1].Error, pageSyncFailurePrefix) {
		t.Fatalf("pages %#v", pages)
	}
}

func TestPageCaptionKeyBlocksASaveAndWarnsOnADryRun(t *testing.T) {
	stand, target := newPageRuleStand(t)
	body := pageWriteTestPage(strings.Replace(pageWriteLabel, "#ResourceString(UsrTitle)#", "$Resources.Strings.NoSuchKey", 1))
	response := pageUpdateRun(t, target, PageUpdateRequest{Body: body, Validate: true})
	if response.Success || !strings.HasPrefix(response.Error, pageCaptionFailurePrefix) || stand.saved != nil {
		t.Fatalf("save %#v", response)
	}
	const unregistered = "View node 'Label1' binds user-visible text property 'caption' to localizable key 'NoSuchKey'"
	for mode, warning := range map[string]string{"replace": unregistered, "append": pageCaptionFailurePrefix + unregistered} {
		response = pageUpdateRun(t, target, PageUpdateRequest{Body: body, Mode: mode, Validate: true, DryRun: true})
		if !response.Success || len(response.Warnings) == 0 || !strings.HasPrefix(response.Warnings[0], warning) {
			t.Fatalf("dry run of %s: %#v", mode, response)
		}
	}
	if response = pageUpdateRun(t, target, PageUpdateRequest{Body: body}); !response.Success || stand.saved == nil {
		t.Fatalf("validate=false %#v", response)
	}
}

func TestPageLintBlocksWithoutValidation(t *testing.T) {
	stand, target := newPageRuleStand(t)
	body := strings.Replace(pageWriteTestPage("[]"), "/**SCHEMA_CONVERTERS*/{}", `/**SCHEMA_CONVERTERS*/{"crt.Mine":function(value){return value;}}`, 1)
	response := pageUpdateRun(t, target, PageUpdateRequest{Body: body})
	if response.Success || !strings.HasPrefix(response.Error, "Page body lint failed: ") {
		t.Fatalf("update-page %#v", response)
	}
	batch := mustSyncBatch(t, target, PageSyncRequest{Pages: []PageSyncPageInput{{SchemaName: "UsrP", Body: body}}})
	if page := batch.Save(context.Background()).Pages[0]; page.Success || !strings.HasPrefix(page.Error, "Page body lint failed: ") || stand.saved != nil {
		t.Fatalf("sync-pages %#v", page)
	}
}

func TestPageRunProcessButtonsFollowTheSignature(t *testing.T) {
	stand, target := newPageRuleStand(t)
	metadata, _ := json.Marshal(`{"metaData":{"schema":{"parameters":[` +
		`{"name":"InCode","dataValueType":"8b3f29bb-ea14-4ce5-a5c5-293a929b6ba2","direction":0},` +
		`{"name":"OutCode","dataValueType":"8b3f29bb-ea14-4ce5-a5c5-293a929b6ba2","direction":1}]}}}`)
	signature := `{"success":true,"schema":{"metaData":` + string(metadata) + `,"resources":{}}}`
	button := func(process, parameter string) string {
		return pageWriteTestPage(`[{"operation":"insert","name":"Run","values":{"type":"crt.Button","caption":"$Resources.Strings.Keep","clicked":{` +
			`"request":"crt.RunBusinessProcessRequest","params":{"processName":"` + process + `","processRunType":"RegardlessOfThePage",` +
			`"processParameters":{"` + parameter + `":"1"}}}},"parentName":"MainContainer","propertyName":"items","index":0}]`)
	}
	for _, item := range []struct{ name, process, parameter, answer, failure, warning string }{
		{"a known code", "UsrProc", "InCode", signature, "", ""},
		{"an unknown code", "UsrProc", "Bad", signature, "run-process button 'Run' references parameter code(s) [Bad] that do not exist on process 'UsrProc'.", ""},
		{"an output code", "UsrProc", "OutCode", signature, "", "run-process button 'Run' maps a value to parameter 'OutCode' whose direction is 'Output'"},
		{"an unknown process", "UsrOther", "InCode", signature, "Run-process button references process 'UsrOther' which could not be uniquely resolved on the environment: ", ""},
		{"an unreadable signature", "UsrProc", "InCode", "{", "", "Run-process button parameter codes for process 'UsrProc' were not validated: "},
	} {
		stand.answers[pageProcessRoute] = item.answer
		request := PageUpdateRequest{SchemaName: "UsrP", Body: button(item.process, item.parameter), Validate: true}
		result := mustCheckUpdate(t, target, &request)
		failure := ""
		if result.Failure != nil {
			failure = result.Failure.Error
		}
		if !strings.HasPrefix(failure, item.failure) || (failure != "") != (item.failure != "") {
			t.Errorf("%s: failure %q", item.name, failure)
		}
		if !warned(result.Warnings, item.warning) || (len(result.Warnings) > 0) != (item.warning != "") {
			t.Errorf("%s: warnings %q", item.name, result.Warnings)
		}
	}
	request := PageUpdateRequest{SchemaName: "UsrP", Body: button("UsrProc", "InCode"), Resources: `{"Keep":"Run"}`, Validate: true}
	if result := mustCheckUpdate(t, PageWriteTarget{}, &request); len(result.Warnings) != 1 || result.Warnings[0] != pageRunProcessWithoutEnvironment {
		t.Fatalf("without an environment %#v", result)
	}
}

func TestPageDataSourcesAreCheckedAgainstTheParentSchemas(t *testing.T) {
	stand, target := newPageRuleStand(t)
	body := pageSectionWith(pageWriteTestPage("[]"), "SCHEMA_VIEW_MODEL_CONFIG_DIFF",
		`[{"operation":"merge","path":["attributes"],"values":{"A":{"modelConfig":{"path":"PDS.Name"}}}}]`)
	dataSource := `[{"operation":"merge","path":[],"values":{"dataSources":{"PDS":{"type":"crt.EntityDataSource"}}}}]`
	const refusal = "Data source 'PDS' is referenced by attribute 'A'"
	// The page itself declares the source, but a replace write drops the page's own body.
	stand.ownBody = pageSectionWith(pageWriteTestPage("[]"), "SCHEMA_MODEL_CONFIG_DIFF", dataSource)
	if response := pageUpdateRun(t, target, PageUpdateRequest{Body: body, Validate: true}); response.Success || !strings.Contains(response.Error, refusal) || strings.Contains(response.Error, PageWriteEscapeHatchHint) {
		t.Fatalf("replace %#v", response)
	}
	if pages := pageSyncRun(t, target, PageSyncPageInput{Body: body}); pages[0].Success || !strings.Contains(pages[0].Error, refusal) || stand.saved != nil {
		t.Fatalf("sync-pages %#v", pages[0])
	}
	if response := pageUpdateRun(t, target, PageUpdateRequest{Body: body, Validate: true, Mode: "append"}); !response.Success {
		t.Fatalf("append %#v", response)
	}
}

func TestPageMergeThatChangesNothingIsReported(t *testing.T) {
	_, target := newPageRuleStand(t)
	body := pageSectionWith(pageWriteTestPage("[]"), "SCHEMA_VIEW_MODEL_CONFIG_DIFF", `[{"operation":"merge","path":["attributes","Nope"],"values":{"a":1}}]`)
	const lost = `viewModelConfigDiff merge at path ["attributes","Nope"] is not applied: `
	for _, dryRun := range []bool{false, true} {
		if response := pageUpdateRun(t, target, PageUpdateRequest{Body: body, Validate: true, DryRun: dryRun}); !response.Success || !warned(response.Warnings, lost) {
			t.Fatalf("dry run %t: %#v", dryRun, response)
		}
	}
}

func TestSyncPagesSaysWhenTheMobileBaseIsMissing(t *testing.T) {
	stand, target := newPageRuleStand(t)
	stand.answers[pageHierarchyRoute] = pageRefusal
	body := `{"viewConfigDiff":[],"viewModelConfigDiff":[{"operation":"merge","path":["attributes"],"values":{"UsrX":{}}}],"modelConfigDiff":[]}`
	page := pageSyncRun(t, target, PageSyncPageInput{Body: body})[0]
	want := "Failed to load hierarchy for 'UsrP': Failed to load page schema hierarchy: {" + pageWriteNewLine + `  "message": "locked by admin"` + pageWriteNewLine + "}"
	if page.Success || page.Error != want || page.Validation == nil || !warned(page.Validation.Warnings, "Mobile apply-oracle base for 'UsrP' could not be resolved") {
		t.Fatalf("page %#v %#v", page, page.Validation)
	}
}

func TestPageCatalogVersionIsAskedForOnlyWhenARuleNeedsACatalog(t *testing.T) {
	_, target := newPageRuleStand(t)
	for body, needed := range map[string]bool{
		pageWriteTestPage("[]"): false,
		pageWriteTestPage(`[{"operation":"insert","name":"C","values":{"type":"crt.ChartWidget"}}]`):      true,
		pageWriteTestPage(`[{"operation":"insert","name":"C","values":{"type":"crt\u002eChartWidget"}}]`): true,
		`{"viewConfigDiff":[]}`: true,
	} {
		if pageNeedsCatalog(body) != needed {
			t.Errorf("%s: needed %t", body, !needed)
		}
	}
	if version := target.platformVersion(context.Background(), pageWriteTestPage("[]")); version != "" {
		t.Fatalf("version %q", version)
	}
}

func TestGetPageLeavesOutOperationsWithoutASlot(t *testing.T) {
	stand, target := newPageRuleStand(t)
	stand.ownBody = pageWriteTestPage(`[{"operation":"insert","name":"Lost","values":{"type":"crt.Label"},"parentName":"MainContainer"},` +
		`{"operation":"insert","name":"Kept","values":{"type":"crt.Label"},"parentName":"MainContainer","propertyName":"items"}]`)
	result := target.Client.GetPage(context.Background(), PageGetRequest{SchemaName: "UsrP"})
	if !result.Success || !warned(result.Warnings, "Lost") || !strings.Contains(string(result.bundle.stjJSON()), "Kept") {
		t.Fatalf("result %#v", result)
	}
	// Without a slotless operation the platform's refusal stands.
	stand.ownBody = pageSectionWith(pageWriteTestPage("[]"), "SCHEMA_VIEW_MODEL_CONFIG_DIFF", `[{"operation":"merge","path":[]}]`)
	result = target.Client.GetPage(context.Background(), PageGetRequest{SchemaName: "UsrP"})
	want := `Failed to resolve page bundle for 'UsrP': the schema chain contains an operation the platform itself would reject (Merge into "[]" has no "values": cannot convert undefined or null to object).`
	if result.Success || result.Error != want {
		t.Fatalf("result %#v", result)
	}
}

func TestPageBodiesAreReadLikeNewtonsoft(t *testing.T) {
	if _, err := parsePageBody(`{ "viewConfigDiff": [ {"operation": `); err == nil || err.Error() !=
		"Failed to parse mobile page body as JSON: Unexpected end of content while loading JObject. Path 'viewConfigDiff[0].operation', line 1, position 36." {
		t.Fatalf("error %v", err)
	}
	body := `{"viewConfigDiff":[{"operation":"insert",/* c */"name":'D',"values":{"at":"2026-01-02T03:04:05Z"}}]}`
	parsed, err := parsePageBody(body)
	if err != nil || string(parsed.viewConfigDiff.newtonsoftJSON()) != `[{"operation":"insert","name":"D","values":{"at":"2026-01-02T03:04:05Z"}}]` {
		t.Fatalf("parsed %s, %v", parsed.viewConfigDiff.newtonsoftJSON(), err)
	}
	if name := pageRuleReadDiff(pageWriteTestPage("[{name: A, parentName: '2026-01-02T03:04:05Z'}]")).items[0].get("parentName").str(); name != "01/02/2026 03:04:05" {
		t.Fatalf("a date is read as %q", name)
	}
	fragment := "/**SCHEMA_VIEW_CONFIG_DIFF*/{}/**SCHEMA_VIEW_CONFIG_DIFF*/"
	if _, err := pageWriteReadJSONArray(fragment, "SCHEMA_VIEW_CONFIG_DIFF"); err == nil || !strings.HasSuffix(err.Error(), "Current JsonReader item is not an array: StartObject. Path '', line 1, position 1.") {
		t.Fatalf("error %v", err)
	}
	// An operation whose values cannot be indexed leaves a save without a digest and get-page without an answer.
	odd := pageWriteTestPage(`[{"operation":"insert","name":"A","values":["x"]}]`)
	if digest := BuildPageWriteDigest(odd, false, true, nil, ""); digest != nil {
		t.Fatalf("digest %#v", digest)
	}
}
