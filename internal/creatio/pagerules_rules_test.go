package creatio

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The rules of SchemaValidationService, SchemaHandlerValidationService and ResourceStringHelper, registered for
// the comparison with clio's recorded answers.

// pageRuleBodyRules take nothing but the body.
var pageRuleBodyRules = map[string]func(body string) pageRuleResult{
	"ValidateAppendFragmentIsRecognizable":     pageRuleAppendFragmentIsRecognizable,
	"ValidateColumnBindings":                   pageRuleColumnBindings,
	"ValidateContextAccessAwait":               pageRuleContextAccessAwait,
	"ValidateConverterDeclarations":            pageRuleConverterDeclarations,
	"ValidateConverterFunctionShape":           pageRuleConverterFunctionShape,
	"ValidateCustomValidatorFactoryShape":      pageRuleCustomValidatorFactoryShape,
	"ValidateCustomValidatorParamCompleteness": pageRuleCustomValidatorParamCompleteness,
	"ValidateCustomValidatorReferences":        pageRuleCustomValidatorReferences,
	"ValidateHandlerStructure":                 pageRuleHandlerStructure,
	"ValidateJsSyntax":                         pageRuleJsSyntax,
	"ValidateLocalizableTextLiterals":          pageRuleLocalizableTextLiterals,
	"ValidateMarkerContent":                    pageRuleMarkerContent,
	"ValidateMarkerIntegrity":                  pageRuleMarkerIntegrity,
	"ValidateMobileBody":                       pageRuleMobileBody,
	"ValidateMobileBodyStructure":              pageRuleMobileBodyStructure,
	"ValidateMobileButtonSlotPlacement":        pageRuleMobileButtonSlotPlacement,
	"ValidateMobileDataSourceAttributeTypes":   pageRuleMobileDataSourceAttributeTypes,
	"ValidateMobileIndicatorWidgetProviding":   pageRuleMobileIndicatorWidgetProviding,
	"ValidateMobileInsertTypePlacement":        pageRuleMobileInsertTypePlacement,
	"ValidateMobileInsertedFieldLabels":        pageRuleMobileInsertedFieldLabels,
	"ValidateMobileLocalizableTextLiterals":    pageRuleMobileLocalizableTextLiterals,
	"ValidateMobileMergeSlotAuthoring":         pageRuleMobileMergeSlotAuthoring,
	"ValidateMobileNoValidatorReferences":      pageRuleMobileNoValidatorReferences,
	"ValidateMobileSingleScaffoldRoot":         pageRuleMobileSingleScaffoldRoot,
	"ValidateMobileViewConfigDiffStructure":    pageRuleMobileViewConfigDiffStructure,
	"ValidateRunProcessButtonStructure":        pageRuleRunProcessButtonStructure,
	"ValidateSchemaDepsCompleteness":           pageRuleSchemaDepsCompleteness,
	"ValidateStandardValidatorUsage":           pageRuleStandardValidatorUsage,
	"ValidateValidatorBindingPlacement":        pageRuleValidatorBindingPlacement,
	"ValidateValidatorBindingShape":            pageRuleValidatorBindingShape,
	"ValidateValidatorControlBindings":         pageRuleValidatorControlBindings,
	"ValidateValidatorDeclarations":            pageRuleValidatorDeclarations,
	"ValidateValidatorParamResourceBindings":   pageRuleValidatorParamResourceBindings,
}

const pageRuleService = "SchemaValidationService."

func init() {
	for name, rule := range pageRuleBodyRules {
		pageRuleMatrix[pageRuleService+name] = func(body string) any { return rule(body) }
		pageRuleCalls[pageRuleService+name] = func(args pageRuleArgs) any { return rule(args.body()) }
	}
	pageRuleMatrix["SchemaHandlerValidationService.Validate"] = func(body string) any { return pageRuleHandlerStructure(body) }
	for name, list := range map[string]func(body string) any{
		pageRuleService + "CollectViewModelPaths":               func(body string) any { return pageRulePathMap(pageRuleViewModelPaths(body)) },
		pageRuleService + "CollectMobileViewModelPaths":         func(body string) any { return pageRulePathMap(pageRuleMobileViewModelPaths(body)) },
		pageRuleService + "FindLocalizableTextViolations":       func(body string) any { return pageRuleFindLocalizableTextViolations(body) },
		pageRuleService + "FindMobileLocalizableTextViolations": func(body string) any { return pageRuleFindMobileLocalizableTextViolations(body) },
		"ResourceStringHelper.ExtractKeys":                      func(body string) any { return pageWriteOrderedBodyKeys(body) },
	} {
		pageRuleMatrix[name] = list
		pageRuleCalls[name] = func(args pageRuleArgs) any { return list(args.body()) }
	}
	// The rules with more arguments: the matrix has clio's answers without them.
	for name, rule := range map[string]func(args pageRuleArgs) any{
		"ValidateStandardFieldBindings/3": func(args pageRuleArgs) any {
			return pageRuleStandardFieldBindings(args.body(), args.resources(), args.list("persistedResourceKeys"))
		},
		"ValidateInsertedFieldSelfConsistency/3": func(args pageRuleArgs) any {
			return pageRuleInsertedFieldSelfConsistency(args.body(), args.resources(), args.list("persistedResourceKeys"))
		},
		"ValidateFieldLabelResources/3": func(args pageRuleArgs) any {
			standard, inserted := pageRuleFieldLabelResources(args.body(), args.resources(), args.provider("persistedResourceKeysProvider"))
			return []any{pageRuleResultMap(standard), pageRuleResultMap(inserted)}
		},
		"ValidateInsertedWidgetCaptionResources/3": func(args pageRuleArgs) any {
			return pageRuleInsertedWidgetCaptionResources(args.body(), args.resources(), args.provider("persistedResourceKeysProvider"))
		},
		"ValidateInsertedWidgetCaptionResourcesGrouped/2": func(args pageRuleArgs) any {
			return pageRuleInsertedWidgetCaptionResourcesGrouped(args.body(), args.resources())
		},
		"ValidateInsertedWidgetCaptionsRegistered/3": func(args pageRuleArgs) any {
			return pageRuleInsertedWidgetCaptionsRegistered(args.body(), args.list("registeredNames"), args.list("dsBoundKeys"))
		},
		"ValidateMobileStandardFieldBindings/2": func(args pageRuleArgs) any {
			return pageRuleMobileStandardFieldBindings(args.body(), args.resources())
		},
		"ValidateMobileFieldBindings": func(args pageRuleArgs) any {
			return pageRuleMobileFieldBindings(args.body(), args.declaredInputs())
		},
	} {
		pageRuleMatrix[pageRuleService+name] = func(body string) any {
			text, _ := json.Marshal(body)
			return rule(pageRuleArgs{"body": text})
		}
		pageRuleCalls[pageRuleService+pageRuleMethod(name)] = rule
	}
	pageRuleCalls[pageRuleService+"ValidateMobileComponentTypes"] = func(args pageRuleArgs) any {
		return pageRuleMobileComponentTypes(args.body(), args.list("allowedMobileTypes"), args.list("webOnlyTypes"))
	}
	pageRuleCalls[pageRuleService+"ValidateMobilePage"] = func(args pageRuleArgs) any {
		result := pageRuleMobilePage(args.body(), args.list("allowedMobileTypes"), args.list("webOnlyTypes"), args.declaredInputs(), args.resources())
		return [][]string{append([]string{}, result.Errors...), append([]string{}, result.Warnings...)}
	}
	pageRuleCalls[pageRuleService+"BuildExpectedBinding"] = func(args pageRuleArgs) any { return pageRuleExpectedBinding(args.text("modelPath")) }
	pageRuleCalls[pageRuleService+"TryParseResources"] = func(args pageRuleArgs) any {
		_, failure := pageRuleParseResources(args.text("resources"))
		return failure == ""
	}
	pageRuleCalls["ResourceStringHelper.WillResolve"] = func(args pageRuleArgs) any {
		return pageRuleWillResolve(args.text("key"), args.resourcesFrom("resources"), newPageRuleSet(true, args.list("dsBoundKeys")...))
	}
	pageRuleCalls["ResourceStringHelper.GetExistingKeys"] = func(args pageRuleArgs) any {
		return pageRuleExistingKeys(args.node("localizableStrings"))
	}
}

// pageRuleMethod is the name without the number of parameters the matrix adds.
func pageRuleMethod(name string) string {
	if index := len(name) - 2; name[index] == '/' {
		return name[:index]
	}
	return name
}

// body is the page body, which clio's methods call body or jsBody.
func (a pageRuleArgs) body() string { return a.text("body") + a.text("jsBody") }

func (a pageRuleArgs) resources() *pageWriteResources { return a.resourcesFrom("explicitResources") }

// resourcesFrom keeps the order of the recorded dictionary.
func (a pageRuleArgs) resourcesFrom(name string) *pageWriteResources {
	resources, failure := pageRuleParseResources(string(a[name]))
	if resources == nil && failure != pageRuleBadResources && failure != "" {
		panic(failure)
	}
	return resources // null is no object, so it comes back as nil
}

// provider is the lazy list of the keys stored on the schema: nil when clio got none.
func (a pageRuleArgs) provider(name string) func() []string {
	keys := a.list(name)
	if keys == nil {
		return nil
	}
	return func() []string { return keys }
}

func (a pageRuleArgs) node(name string) *jnode {
	text := a.optional(name)
	if text == nil {
		return nil
	}
	node, err := parseJNode([]byte(*text))
	if err != nil {
		panic(err)
	}
	return node
}

func (a pageRuleArgs) declaredInputs() pageRuleMobileProperties {
	var recorded struct {
		Enabled bool
		ByType  map[string][]string
	}
	a.decode("declaredInputs", &recorded)
	if !recorded.Enabled {
		return nil
	}
	declared := pageRuleMobileProperties{}
	for componentType, names := range recorded.ByType {
		declared.declare(componentType, names...)
	}
	return declared
}

func pageRuleResultMap(result pageRuleResult) map[string]any {
	return map[string]any{"IsValid": result.valid(), "Errors": append([]string{}, result.Errors...),
		"Warnings": append([]string{}, result.Warnings...), "ErrorKinds": append([]pageRuleKind{}, result.Kinds...)}
}

func pageRulePathMap(paths *pageRulePaths) map[string]string {
	values := map[string]string{}
	for index, name := range paths.keys {
		values[name] = paths.values[index]
	}
	return values
}

// Three things clio's own tests do not show, recorded for built.jsonl.gz only: the order of the collected paths,
// how often a rule asks for the keys stored on the schema, and what TryParseResources returns beside its verdict.
func init() {
	ordered := func(paths *pageRulePaths) any {
		pairs := [][2]string{}
		for index, name := range paths.keys {
			pairs = append(pairs, [2]string{name, paths.values[index]})
		}
		return pairs
	}
	pageRuleCalls["ordered.CollectViewModelPaths"] = func(args pageRuleArgs) any { return ordered(pageRuleViewModelPaths(args.body())) }
	pageRuleCalls["ordered.CollectMobileViewModelPaths"] = func(args pageRuleArgs) any { return ordered(pageRuleMobileViewModelPaths(args.body())) }
	asked := func(rule func(args pageRuleArgs, persistedKeys func() []string)) func(pageRuleArgs) any {
		return func(args pageRuleArgs) any {
			calls, persistedKeys := 0, args.provider("persistedResourceKeysProvider")
			if stored := persistedKeys; stored != nil {
				persistedKeys = func() []string { calls++; return stored() }
			}
			_ = pageRuleGuard(func() { rule(args, persistedKeys) }) // the count holds even when the rule throws
			return calls
		}
	}
	pageRuleCalls["asked.ValidateFieldLabelResources"] = asked(func(args pageRuleArgs, persistedKeys func() []string) {
		pageRuleFieldLabelResources(args.body(), args.resources(), persistedKeys)
	})
	pageRuleCalls["asked.ValidateInsertedWidgetCaptionResources"] = asked(func(args pageRuleArgs, persistedKeys func() []string) {
		pageRuleInsertedWidgetCaptionResources(args.body(), args.resources(), persistedKeys)
	})
	pageRuleCalls["parsed.TryParseResources"] = func(args pageRuleArgs) any {
		resources, failure := pageRuleParseResources(args.text("resources"))
		if resources == nil {
			return []any{nil, failure}
		}
		pairs := [][2]string{}
		for _, key := range resources.keys {
			pairs = append(pairs, [2]string{key, resources.values[key]})
		}
		return []any{pairs, failure}
	}
}

// TestPageRulesMatchClioOnBuiltPages compares the branches clio's own tests leave out. built.jsonl.gz has the
// format of calls.jsonl.gz: clio 8.1.0.142's answers on small invented pages, each kept because a wrong condition
// in the port, or a message nothing else shows, changes its answer.
func TestPageRulesMatchClioOnBuiltPages(t *testing.T) {
	failures, checked := map[string][]string{}, map[string]int{}
	pageRuleLines(t, "built.jsonl.gz", func(line []byte) {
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
			if record.Method != "ResourceStringHelper.CleanAndMerge" {
				t.Fatalf("no port of %s", record.Method)
			}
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
}

// TestPageRulesMergeResourcesAsClio compares CleanAndMerge without the random uId of a new entry.
func TestPageRulesMergeResourcesAsClio(t *testing.T) {
	for _, file := range []string{"calls.jsonl.gz", "built.jsonl.gz"} {
		checked := 0
		pageRuleLines(t, file, func(line []byte) {
			var record struct {
				Method string          `json:"method"`
				Args   pageRuleArgs    `json:"args"`
				Result json.RawMessage `json:"result"`
			}
			if err := json.Unmarshal(line, &record); err != nil {
				t.Fatal(err)
			}
			if record.Method == "ResourceStringHelper.CleanAndMerge" {
				checked++
				pageRuleCompareMerge(t, record.Args, record.Result)
			}
		})
		if checked == 0 {
			t.Errorf("%s holds no call of CleanAndMerge", file)
		}
	}
}

func pageRuleCompareMerge(t *testing.T, args pageRuleArgs, recorded json.RawMessage) {
	t.Helper()
	var merged string
	var names []string
	if err := json.Unmarshal(recorded, &[]any{&merged, &names}); err != nil {
		t.Fatal(err)
	}
	want, err := parseJNode([]byte(merged))
	if err != nil {
		t.Fatal(err)
	}
	bound := map[string]bool{}
	for _, key := range args.list("dsBoundKeys") {
		bound[strings.ToLower(key)] = true
	}
	got, registered := pageWriteCleanAndMerge(args.node("localizableStrings"), args.resourcesFrom("resources"), args.list("bodyKeys"), bound)
	if left, right := pageRuleWithoutIDs(got), pageRuleWithoutIDs(want); left != right || !slices.Equal(registered, names) {
		t.Errorf("args %s\n  go:   %s %q\n  clio: %s %q", pageRuleShorten(args), left, registered, right, names)
	}
}

func pageRuleWithoutIDs(entries *jnode) string {
	for _, entry := range entries.items {
		if entry.get("uId") != nil {
			entry.set("uId", newString("masked"))
		}
	}
	return newtonsoftIndented(entries)
}
