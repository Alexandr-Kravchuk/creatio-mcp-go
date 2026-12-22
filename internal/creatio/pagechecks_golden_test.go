package creatio

import (
	"encoding/json"
	"strings"
)

// Each check under its C# name, together with the ones that were ported before the golden data existed.
func init() {
	single := map[string]func(body string) any{
		"MobileDiffApplyValidator.NeedsResolvedBase": func(body string) any { return pageRuleMobileDiffNeedsBase(body) },
		"PageInertOperationDetector.Detect":          func(body string) any { return pageCheckGoldenList(pageRuleInertOperations(body)) },
		"PageParentNameValidation.ReadDiff":          pageCheckGoldenReadDiff,
		"RunProcessButtonConfigReader.Read":          func(body string) any { return pageCheckGoldenList(pageRuleRunProcessConfigs(body)) },
	}
	for name, run := range single {
		pageRuleMatrix[name] = run
		pageRuleCalls[name] = func(args pageRuleArgs) any { return run(args.text("body")) }
	}
	pageRuleMatrix["PagePlacementSlotValidation.Validate"] = func(body string) any { return pageRulePlacementSlots(body) }
	pageRuleMatrix["MobileDiffApplyValidator.Validate/2"] = func(body string) any { return pageRuleMobileDiffApply(body, nil) }
	pageRuleMatrix["MobileDiffApplyValidator.Validate/3"] = pageRuleMatrix["MobileDiffApplyValidator.Validate/2"]
	pageRuleCalls["MobileDiffApplyValidator.Validate"] = func(args pageRuleArgs) any {
		return pageRuleMobileDiffApply(args.text("body"), pageCheckGoldenBase(args))
	}
	pageRuleCalls["PageDataSourceReferenceValidator.NeedsResolvedBase"] = func(args pageRuleArgs) any {
		return pageRuleDataSourcesNeedBase(args.text("body"))
	}
	pageRuleCalls["PageDataSourceReferenceValidator.Validate"] = pageCheckGoldenDataSources
	pageRuleCalls["PageInsertDowngradeDetector.Detect"] = func(args pageRuleArgs) any {
		return pageCheckGoldenList(pageRuleInsertDowngrades(args.text("priorBody"), args.text("finalBody")))
	}
	pageRuleCalls["PagePlacementSlotValidation.Find"] = pageCheckGoldenPlacements
	pageRuleCalls["PageUnresolvedMergeDetector.Detect"] = pageCheckGoldenMerges
	pageRuleCalls["RunProcessButtonSignatureValidator.Validate"] = pageCheckGoldenSignature
	pageRuleCalls["SchemaValidationService.ValidateChartWidgetConfig"] = pageCheckGoldenCharts
	pageRuleMatrix["PageParentNameValidation.Validate/2"] = func(body string) any { return pageRuleParentNames(body, nil) }
	pageRuleCalls["PageParentNameValidation.Validate"] = func(args pageRuleArgs) any {
		return pageRuleParentNames(args.text("body"), args.list("inheritedNames"))
	}
	pageRuleCalls["PageParentNameValidation.Diagnostic"] = func(args pageRuleArgs) any {
		return pageParentDiagnostic(args.optional("child"), args.text("parent"), args.list("known"))
	}
	pageRuleCalls["PageParentNameValidation.Names"] = func(args pageRuleArgs) any {
		tree, err := parseJNode([]byte(args.text("tree")))
		if err != nil {
			panic(err)
		}
		names := newPageParentSet()
		pageParentNames(tree, names)
		return names.values()
	}
	pageRuleCalls["PageWriteDigest.TryBuild"] = pageCheckGoldenDigest
	pageRuleCalls["PageBodyMerger.Merge"] = func(args pageRuleArgs) any {
		merged, _, message, _ := pageWriteMergeBodies(args.text("currentBody"), args.text("incomingBody"))
		if message != "" {
			panic(pageRuleException{"InvalidOperationException", message})
		}
		return pageCheckGoldenLines(merged)
	}
	pageRuleCalls["PageBodyMerger.AdoptSchemaHeader"] = func(args pageRuleArgs) any {
		return pageWriteAdoptSchemaHeader(args.text("scaffoldBody"), args.text("incomingBody"))
	}
	pageRuleCalls["PageBodyMerger.UsesUnsupportedFullConfigForm"] = func(args pageRuleArgs) any {
		full, _ := pageWriteUsesFullConfig(args.text("body"), false)
		return full
	}
}

// pageCheckGoldenLines brings the host's line breaks to those of the recording.
func pageCheckGoldenLines(text string) string {
	return strings.ReplaceAll(text, pageWriteNewLine, "\n")
}

func pageCheckGoldenReadDiff(body string) any {
	return pageCheckGoldenLines(pageCheckIndented(pageRuleReadDiff(body)))
}

// pageCheckGoldenList is a list clio answers with, which is empty rather than null.
func pageCheckGoldenList[T any](values []T) any { return append([]T{}, values...) }

// pageCheckGoldenBase reads a recorded Lazy<> pair of base configs; nil is the missing delegate.
func pageCheckGoldenBase(args pageRuleArgs) func() pageCheckBase {
	var recorded *struct {
		Lazy [2]*string `json:"lazy"`
	}
	args.decode("resolveTemplateBase", &recorded)
	if recorded == nil {
		return nil
	}
	return func() pageCheckBase {
		return pageCheckBase{pageCheckOr(recorded.Lazy[0]), pageCheckOr(recorded.Lazy[1])}
	}
}

func pageCheckGoldenDataSources(args pageRuleArgs) any {
	var recorded *struct {
		Lazy *string `json:"lazy"`
	}
	args.decode("resolveTemplateModelConfig", &recorded)
	if recorded == nil {
		return pageRuleDataSourceReferences(args.text("body"), nil)
	}
	return pageRuleDataSourceReferences(args.text("body"), func() string { return pageCheckOr(recorded.Lazy) })
}

func pageCheckGoldenMerges(args pageRuleArgs) any {
	var recorded *struct {
		Lazy []struct{ Body string } `json:"lazy"`
	}
	args.decode("readInheritedSchemas", &recorded)
	result, err := pageRuleUnresolvedMerges(args.text("body"), func() (bodies []string, err error) {
		if recorded != nil {
			for _, schema := range recorded.Lazy {
				bodies = append(bodies, schema.Body)
			}
		}
		return bodies, nil
	})
	if err != nil {
		panic(err)
	}
	return map[string]any{"Errors": pageCheckGoldenList(result.Errors), "Warnings": pageCheckGoldenList(result.Warnings)}
}

func pageCheckGoldenSignature(args pageRuleArgs) any {
	var button pageCheckProcessButton
	var parameters []ProcessSignatureParameter
	args.decode("config", &button)
	args.decode("parameters", &parameters)
	message, warnings := pageRuleRunProcessSignature(button, parameters)
	answer := map[string]any{"Error": nil, "Warnings": pageCheckGoldenList(warnings)}
	if message != "" {
		answer["Error"] = message
	}
	return answer
}

func pageCheckGoldenCharts(args pageRuleArgs) any {
	var recorded map[string]json.RawMessage
	args.decode("typeDefinitions", &recorded)
	types := map[string]*jdocElement{}
	for name, raw := range recorded {
		definition, err := jdocParse(string(raw), jdocLenient)
		if err != nil {
			panic(err)
		}
		types[name] = definition
	}
	return pageRuleChartWidgets(args.text("jsBody"), types)
}

func pageCheckGoldenPlacements(args pageRuleArgs) any {
	var text string
	args.decode("viewConfigDiff", &text)
	diff, err := pageCheckParseAny(text)
	if err != nil {
		panic(err)
	}
	return pageCheckGoldenList(pageRuleFindSlotlessPlacements(diff))
}

func pageCheckGoldenDigest(args pageRuleArgs) any {
	var projection *struct {
		IncomingOperationCount int
		ViewConfigDiffApplied  bool
	}
	args.decode("appendProjection", &projection)
	var applied *PageAppendProjection
	if projection != nil {
		applied = &PageAppendProjection{IncomingOperationCount: projection.IncomingOperationCount, ViewConfigDiffApplied: projection.ViewConfigDiffApplied}
	}
	digest := BuildPageWriteDigest(args.text("body"), args.flag("appendMode"), args.flag("validationRan"), applied, args.text("checksum"))
	if digest == nil {
		return nil
	}
	answer := map[string]any{"Validation": digest.Validation, "Basis": digest.Basis, "Components": digest.Components,
		"OtherSections": nil, "Checksum": nil, "ComponentsOmitted": digest.ComponentsOmitted}
	if digest.OtherSections != nil {
		answer["OtherSections"] = digest.OtherSections.counts
	}
	if digest.Checksum != "" {
		answer["Checksum"] = digest.Checksum
	}
	return answer
}
