package creatio

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const pageCheckTestWebRegistry = `{
	"components": [
		{"componentType": "crt.ChartWidget", "references": {"typeDefinitions": {"Own": {"fields": {}}, "Shared": {"fields": {"own": {}}}}}},
		{"componentType": "crt.WebOnly"},
		{"componentType": "crt.button"}
	],
	"references": {"typeDefinitions": {"Global": {}, "Shared": {"fields": {"global": {}}}}}
}`

const pageCheckTestMobileRegistry = `{
	"components": [
		{"componentType": "crt.Button", "properties": {"color": {"type": "string"}}, "inputs": {"caption": {}}, "outputs": {"clicked": {}}},
		{"componentType": "crt.Bare"}
	],
	"references": {"baseInputs": {"visible": {}}}
}`

func pageCheckTestRegistries(t *testing.T, version, web, mobile string) *componentInfoTestCDN {
	return componentInfoNewTestCDN(t, map[string]string{
		"/api/mcp/" + version + "/ComponentRegistry.json":       web,
		"/api/mcp/" + version + "/MobileComponentRegistry.json": mobile,
	})
}

func pageCheckTestOffline(cdn *componentInfoTestCDN) {
	for _, file := range []string{"ComponentRegistry.json", "MobileComponentRegistry.json"} {
		cdn.set("/api/mcp/latest/"+file, http.StatusInternalServerError)
	}
}

func TestPageCheckChartTypesOverlayTheSharedDefinitions(t *testing.T) {
	pageCheckTestRegistries(t, "8.3.3", pageCheckTestWebRegistry, "")
	types, err := pageRuleChartTypeDefinitions(context.Background(), "8.3.3.1234")
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(types)); !slices.Equal(got, []string{"Global", "Own", "Shared"}) {
		t.Errorf("types = %v", got)
	}
	fields, _ := types["Shared"].property("fields")
	if _, ok := fields.property("own"); !ok {
		t.Error("the chart's own definition must win over the shared one")
	}
}

// ComponentRegistryUnavailableException is the only failure clio's chart check swallows.
func TestPageCheckChartTypesWithoutARegistry(t *testing.T) {
	cdn := pageCheckTestRegistries(t, "latest", "{}", "")
	if _, err := pageRuleChartTypeDefinitions(context.Background(), "not a version"); err == nil {
		t.Error("a registry that cannot be parsed must be reported")
	}
	t.Setenv("CLIO_HOME", t.TempDir())
	pageCheckTestOffline(cdn)
	types, err := pageRuleChartTypeDefinitions(context.Background(), "")
	if types != nil || err != nil {
		t.Errorf("offline = %v, %v; clio skips the check", types, err)
	}
}

func TestPageCheckMobileCatalogs(t *testing.T) {
	pageCheckTestRegistries(t, "latest", pageCheckTestWebRegistry, pageCheckTestMobileRegistry)
	got, err := pageRuleMobileCatalogs(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	want := pageCheckMobileCatalogs{Allowed: []string{"crt.Bare", "crt.Button"}, WebOnly: []string{"crt.ChartWidget", "crt.WebOnly"},
		Declared: map[string][]string{"crt.Button": {"color", "caption", "clicked", "visible"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestPageCheckMobileCatalogsFailWithoutARegistry(t *testing.T) {
	cdn := pageCheckTestRegistries(t, "latest", pageCheckTestWebRegistry, pageCheckTestMobileRegistry)
	pageCheckTestOffline(cdn)
	_, err := pageRuleMobileCatalogs(context.Background(), "")
	var unavailable componentInfoUnavailableError
	if !errors.As(err, &unavailable) || unavailable.localVariable != componentInfoMobileFlavor.localVariable {
		t.Errorf("got %v, want the mobile registry's error first", err)
	}
}

const pageCheckTestMobileBody = `{"viewModelConfigDiff":[{"operation":"insert","path":["none"],"propertyName":"A","values":{"modelConfig":{"path":"PDS.Id"}}}]}`

func TestPageCheckMobilePageReadsTheBaseOnce(t *testing.T) {
	reads := 0
	result := pageRuleMobilePageChecks(pageCheckTestMobileBody, pageRuleResult{Warnings: []string{"static"}}, func() pageCheckBase {
		reads++
		return pageCheckBase{ViewModel: `{"attributes":{}}`, Model: `{}`}
	})
	if reads != 1 || len(result.Errors) != 2 || !slices.Equal(result.Warnings, []string{"static"}) {
		t.Fatalf("%d reads, %+v", reads, result)
	}
	for index, start := range []string{"'viewModelConfigDiff' cannot be applied by the Creatio differ: ", "Data source 'PDS' is referenced by attribute 'A'"} {
		if !strings.HasPrefix(result.Errors[index], start) {
			t.Errorf("error %d = %s", index, result.Errors[index])
		}
	}
}

func TestPageCheckMobilePageStopsAtAStaticError(t *testing.T) {
	verdict := pageRuleResult{Errors: []string{"static"}}
	result := pageRuleMobilePageChecks(pageCheckTestMobileBody, verdict, func() pageCheckBase {
		t.Error("the page must not be read")
		return pageCheckBase{}
	})
	if !reflect.DeepEqual(result, verdict) {
		t.Errorf("got %+v", result)
	}
}

func TestPageCheckMobilePageWithoutAPage(t *testing.T) {
	result := pageRuleMobilePageChecks(pageCheckTestMobileBody, pageRuleResult{}, nil)
	if len(result.Errors) != 0 || len(result.Warnings) != 1 || !strings.Contains(result.Warnings[0], "no inherited modelConfig is available here") {
		t.Errorf("got %+v", result)
	}
}

func TestPageCheckMergedConfig(t *testing.T) {
	const degraded = "the mobile apply oracle falls back to the insert-path-seeded base and the data-source check reports that it did not run."
	found := pageCheckPageRead{Found: true, Config: pageCheckBase{ViewModel: "{}", Model: `{"a":1}`}}
	for _, test := range []struct {
		name, mode string
		page       pageCheckPageRead
		err        error
		excluded   bool
		want       pageCheckBase
		warnings   []string
	}{
		{"replace", "", found, nil, true, found.Config, nil},
		{"append", "Append", found, nil, false, found.Config, nil},
		{"no bundle", "replace", pageCheckPageRead{}, nil, true, pageCheckBase{}, []string{"Validation base for 'UsrPage' could not be resolved (no bundle returned); " + degraded}},
		{"not found", "", pageCheckPageRead{Reason: "Page 'UsrPage' not found"}, nil, true, pageCheckBase{}, []string{"Validation base for 'UsrPage' could not be resolved (Page 'UsrPage' not found); " + degraded}},
		{"denied", "", pageCheckPageRead{}, errors.New("UNAUTHORIZED"), true, pageCheckBase{}, []string{"Validation base for 'UsrPage' could not be resolved: ACCESS DENIED (UNAUTHORIZED) — check the environment credentials/permissions; " + degraded}},
		{"failed", "", pageCheckPageRead{}, errors.New("timed out, password=secret"), true, pageCheckBase{}, []string{"Validation base for 'UsrPage' failed to resolve: timed out, password=[redacted]; " + degraded}},
		{"cancelled", "", pageCheckPageRead{}, context.Canceled, true, pageCheckBase{}, nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			var warnings []string
			got := pageRuleMergedConfig("UsrPage", test.mode, func(excludeOwnBody bool) (pageCheckPageRead, error) {
				if excludeOwnBody != test.excluded {
					t.Errorf("excludeOwnBody = %v", excludeOwnBody)
				}
				return test.page, test.err
			}, func(message string) { warnings = append(warnings, message) })
			if got != test.want || !slices.Equal(warnings, test.warnings) {
				t.Errorf("got %+v and %q", got, warnings)
			}
		})
	}
	unread := func(bool) (pageCheckPageRead, error) { return found, errors.New("no page") }
	if got := pageRuleMergedConfig("UsrPage", "", unread, nil); got != (pageCheckBase{}) {
		t.Errorf("a failed read without a log resolves to %+v", got)
	}
	if got := pageRuleMergedConfig(" ", "", func(bool) (pageCheckPageRead, error) { t.Error("read"); return found, nil }, nil); got != (pageCheckBase{}) {
		t.Errorf("a blank name resolves to %+v", got)
	}
}

func TestPageCheckSlotlessPlacementTexts(t *testing.T) {
	diff, _ := pageCheckParseArray(`[{"operation":"insert","name":"New","parentName":"Main"},{"operation":"move","name":"Old","parentName":"Main","nameTo":"Other"}]`)
	placements := pageRuleFindSlotlessPlacements(diff)
	if len(placements) != 2 {
		t.Fatalf("found %+v", placements)
	}
	want := `Schema 'UsrPage' (package 'Custom') viewConfigDiff[1] (move 'Old') names parentName 'Main' but no propertyName. The Creatio differ rejects such an operation ` +
		`("Item "Other" is not a container for other items"), so the page cannot render; get-page resolved the bundle WITHOUT it. Fix the operation in that schema's body ` +
		`(add the parent's slot, e.g. "propertyName": "items", or remove the operation) and save it with update-page.`
	if got := placements[1].describeSkipped("UsrPage", "Custom"); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	source, _ := pageCheckParseArray(`[{"name":"Main","items":[]}]`)
	_, err := (&pageCheckDiffer{}).apply(source, diff, nil)
	if err == nil || !placements[0].isRejectionOf(err.Error()) || placements[1].isRejectionOf(err.Error()) {
		t.Errorf("the differ's own error is %v", err)
	}
}
