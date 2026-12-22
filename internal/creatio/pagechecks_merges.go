package creatio

import (
	"fmt"
	"slices"
)

type pageCheckSkipReason int

const (
	pageCheckPathNotFound pageCheckSkipReason = iota
	pageCheckTargetIsArray
	pageCheckValuesNotObject
	pageCheckSkipTargetNotObject
	pageCheckSkipTargetUnresolved
	pageCheckSkipValuesMissing
)

type pageCheckSkippedMerge struct {
	section   string
	operation *jnode
	reason    pageCheckSkipReason
}

func (m pageCheckSkippedMerge) breaksPage() bool { return m.reason >= pageCheckSkipTargetNotObject }

const (
	pageCheckMaxMerges    = 12
	pageCheckMaxMergeEcho = 200
)

// What a view model and a model hold before any schema of the hierarchy is applied.
const (
	pageCheckViewModelSeed = `{"attributes":{}}`
	pageCheckModelSeed     = `{"dataSources":{"PageParameters":{"type":"crt.PageParametersDataSource","config":{}}}}`
)

// pageRuleUnresolvedMerges is PageUnresolvedMergeDetector.Detect: the viewModelConfigDiff and modelConfigDiff
// merges the differ would skip (warnings) or throw on (errors), found by applying the inherited schemas and
// then the body. inherited returns the bodies from the page's nearest parent to its root; it runs only when
// the body has a merge that can miss its target, and its error is returned as it is.
func pageRuleUnresolvedMerges(body string, inherited func() ([]string, error)) (pageRuleResult, error) {
	var result pageRuleResult
	if pageCheckBlank(body) {
		return result, nil
	}
	candidate := pageCheckParseBody(body)
	if !pageCheckHasCheckableMerge(candidate.viewModelDiff) && !pageCheckHasCheckableMerge(candidate.modelDiff) {
		return result, nil
	}
	var bodies []string
	if inherited != nil {
		var err error
		if bodies, err = inherited(); err != nil {
			return result, err
		}
	}
	viewModel, _ := pageCheckParseObject(pageCheckViewModelSeed)
	model, _ := pageCheckParseObject(pageCheckModelSeed)
	viewModelDiffer, modelDiffer := &pageCheckDiffer{paths: true}, &pageCheckDiffer{paths: true}
	for _, layerBody := range slices.Backward(bodies) {
		if pageCheckBlank(layerBody) {
			continue
		}
		layer := pageCheckParseBody(layerBody)
		viewModel = viewModelDiffer.applyLayer(viewModel, layer.viewModelDiff, layer.viewModel)
		model = modelDiffer.applyLayer(model, layer.modelDiff, layer.model)
	}
	skipped, unchecked := pageCheckSkippedMerges(viewModelDiffer, viewModel, candidate.viewModelDiff, "viewModelConfigDiff")
	modelSkipped, modelUnchecked := pageCheckSkippedMerges(modelDiffer, model, candidate.modelDiff, "modelConfigDiff")
	skipped = append(skipped, modelSkipped...)
	result.Warnings = append(pageCheckDescribeMerges(skipped, false), append(unchecked, modelUnchecked...)...)
	result.Errors = pageCheckDescribeMerges(skipped, true)
	return result, nil
}

func pageCheckIsMerge(operation *jnode) bool {
	return pageCheckIs(pageCheckField(operation, "operation"), "merge")
}

// pageCheckHasCheckableMerge: a merge of an object into the root always finds its target.
func pageCheckHasCheckableMerge(diff *jnode) bool {
	return slices.ContainsFunc(pageCheckOperations(diff), func(operation *jnode) bool {
		path := operation.get("path")
		return pageCheckIsMerge(operation) && (!path.isArray() || len(path.items) > 0 || !operation.get("values").isObject())
	})
}

// applyLayer is PageBundleMergeHelpers.ApplyConfigLayer. An operation the differ rejects escapes: the check
// cannot tell what the page inherits.
func (d *pageCheckDiffer) applyLayer(current, diff, config *jnode) *jnode {
	if len(pageCheckArrayItems(diff)) == 0 {
		merged := pageCheckClone(current)
		if config.isObject() {
			newtonsoftMerge(merged, config)
		}
		return merged
	}
	applied, err := d.apply(current, diff, nil)
	if err != nil {
		panic(pageRuleException{"JsonDiffApplierException", err.Error()})
	}
	return applied
}

func pageCheckSkippedMerges(differ *pageCheckDiffer, current, diff *jnode, section string) (skipped []pageCheckSkippedMerge, unchecked []string) {
	if len(pageCheckArrayItems(diff)) == 0 {
		return nil, nil
	}
	report := &pageCheckReport{}
	if _, err := differ.apply(current, diff, report); err != nil {
		skipped = pageCheckSkippedOneByOne(differ, current, diff, section)
		if !slices.ContainsFunc(skipped, pageCheckSkippedMerge.breaksPage) {
			unchecked = []string{fmt.Sprintf("%s: an operation that is not a merge makes the Creatio differ throw (%s), so "+
				"the page may fail to build. This check covers merges only and does not name that operation; the merges "+
				"in this section were still checked.", section, pageCheckEcho(err.Error()))}
		}
	} else {
		skipped = pageCheckReported(report, section)
	}
	seen := len(skipped)
	for _, operation := range pageCheckOperations(diff) {
		values := operation.get("values")
		listed := func(merge pageCheckSkippedMerge) bool { return pageCheckEqual(merge.operation, operation) }
		if pageCheckIsMerge(operation) && !pageCheckIsNull(values) && !values.isObject() && !slices.ContainsFunc(skipped[:seen], listed) {
			skipped = append(skipped, pageCheckSkippedMerge{section, operation, pageCheckValuesNotObject})
		}
	}
	return skipped, unchecked
}

func pageCheckReported(report *pageCheckReport, section string) (skipped []pageCheckSkippedMerge) {
	for _, operation := range report.unresolved {
		skipped = append(skipped, pageCheckSkippedMerge{section, operation, pageCheckPathNotFound})
	}
	for _, operation := range report.arrayTargets {
		skipped = append(skipped, pageCheckSkippedMerge{section, operation, pageCheckTargetIsArray})
	}
	return skipped
}

// pageCheckSkippedOneByOne replays only the merges, each on the result of the ones before it, after the whole
// diff threw. A throw that does not come from the merge itself escapes.
func pageCheckSkippedOneByOne(differ *pageCheckDiffer, current, diff *jnode, section string) (skipped []pageCheckSkippedMerge) {
	reasons := map[pageCheckMergeFailure]pageCheckSkipReason{pageCheckValuesMissing: pageCheckSkipValuesMissing,
		pageCheckTargetUnresolved: pageCheckSkipTargetUnresolved, pageCheckTargetNotObject: pageCheckSkipTargetNotObject}
	for _, operation := range pageCheckOperations(diff) {
		if !pageCheckIsMerge(operation) {
			continue
		}
		single, report := newArray(), &pageCheckReport{}
		single.items = []*jnode{operation}
		applied, err := differ.apply(current, single, report)
		if fault, ok := err.(*pageCheckDiffFault); ok {
			reason, isMergeFailure := reasons[fault.failure]
			if !isMergeFailure {
				panic(pageRuleException{"JsonDiffApplierException", fault.message})
			}
			skipped = append(skipped, pageCheckSkippedMerge{section, operation, reason})
			continue
		}
		if applied.isObject() {
			current = applied
		}
		skipped = append(skipped, pageCheckReported(report, section)...)
	}
	return skipped
}

func pageCheckDescribeMerges(skipped []pageCheckSkippedMerge, errors bool) []string {
	seen := map[string]bool{}
	var findings []string
	unlisted := 0
	for _, merge := range skipped {
		if merge.breaksPage() != errors {
			continue
		}
		name := pageCheckOr(pageCheckField(merge.operation, "name"))
		target := "name:" + name
		if path := merge.operation.get("path"); path.isArray() {
			target = pageCheckText(path)
		}
		key := fmt.Sprintf("%s|%d|%s", merge.section, merge.reason, target)
		if seen[key] {
			continue
		}
		seen[key] = true
		if len(findings) == pageCheckMaxMerges {
			unlisted++
			continue
		}
		findings = append(findings, merge.describe(name))
	}
	if unlisted > 0 {
		findings = append(findings, fmt.Sprintf("%d more viewModelConfigDiff/modelConfigDiff merge(s) have the same kind of problem; they are not listed here.", unlisted))
	}
	return findings
}

var pageCheckMergeTexts = map[pageCheckSkipReason]string{
	pageCheckSkipTargetNotObject: " breaks the page: the value at that path is a single value, not an " +
		"object, and the Creatio runtime throws when it sets the merged keys on it, so the page fails to " +
		`build. Merge into the object that holds it instead, with the new value inside "values".`,
	pageCheckSkipTargetUnresolved: " breaks the page: its first path segment matches an element by " +
		"its _id, but the rest of the path does not exist under that element, and the Creatio runtime throws " +
		"when it merges into the missing value, so the page fails to build. Fix the path, or merge into an " +
		`existing parent with the new key inside "values".`,
	pageCheckSkipValuesMissing: ` breaks the page: it has no "values" object, and the Creatio ` +
		`runtime throws when it reads the keys of a missing or null "values", so the page fails to build. ` +
		`Give the merge a "values" object, or remove the operation.`,
	pageCheckTargetIsArray: " is not applied: the value at that path is an array, and the Creatio " +
		"differ sets the merged keys on the array, where they are lost. Merge into the object that holds the " +
		`array instead, with the new array inside "values".`,
	pageCheckValuesNotObject: ` is not applied as written: its "values" is not an object. A ` +
		`merge's "values" must be an object whose keys are merged into the target.`,
	pageCheckPathNotFound: " is not applied: that path does not exist in the config built from the parent schemas and this " +
		"body's earlier merges, and the Creatio differ skips a merge whose path does not resolve, so the operation " +
		"stays in the body but changes nothing. To add a new key, merge into its existing parent and put the key " +
		`inside "values" (for example path ["dataSources"] with values {"NewDS": {...}}, or path [] with the ` +
		"whole branch); to change a nested value, make sure every segment of the path already exists.",
}

func (m pageCheckSkippedMerge) describe(name string) string {
	path := m.operation.get("path")
	shown := pageCheckEcho(name)
	if path.isArray() {
		return fmt.Sprintf("%s merge at path %s", m.section, pageCheckEcho(pageCheckText(path))) + pageCheckMergeTexts[m.reason]
	}
	if m.reason != pageCheckPathNotFound {
		return fmt.Sprintf("%s merge named '%s'", m.section, shown) + pageCheckMergeTexts[m.reason]
	}
	target := fmt.Sprintf("named '%s'", shown)
	if name == "" {
		target = "with no name"
	}
	return fmt.Sprintf(`%s merge %s is not applied: it has no "path" and its name matches no element, so the `+
		"Creatio differ has nothing to merge into. Use path [] to merge at the config root, or the path of an existing parent.", m.section, target)
}

func pageCheckEcho(text string) string {
	short, cut := pageCheckShorten(text, pageCheckMaxMergeEcho)
	if cut {
		return short + "..."
	}
	return short
}

// pageCheckEqual is JToken.DeepEquals: the order of an object's properties does not matter, the type of a
// value does.
func pageCheckEqual(left, right *jnode) bool {
	if left == nil || right == nil || left.kind != right.kind {
		return left == right
	}
	switch left.kind {
	case jkObject:
		return len(left.keys) == len(right.keys) && !slices.ContainsFunc(left.keys, func(key string) bool {
			return !pageCheckEqual(left.props[key], right.props[key])
		})
	case jkArray, pageCheckConstructor:
		return left.text == right.text && slices.EqualFunc(left.items, right.items, pageCheckEqual)
	}
	return left.text == right.text && left.flag == right.flag
}
