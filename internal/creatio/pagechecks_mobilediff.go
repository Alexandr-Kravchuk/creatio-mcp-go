package creatio

import "fmt"

// pageCheckBase is the merged config of the page a body is written over, as JSON text; "" when it could not
// be read. Text, because clio reads it back with a parser that turns date-like strings into dates.
type pageCheckBase struct{ ViewModel, Model string }

// pageRuleMobileDiffApply is MobileDiffApplyValidator.Validate: errors for the diffs of a mobile body the
// Creatio differ would throw on. resolveBase runs once at most, when a path diff has operations and the body
// carries no base config of its own; nil means there is no page to read.
func pageRuleMobileDiffApply(body string, resolveBase func() pageCheckBase) pageRuleResult {
	var result pageRuleResult
	if pageCheckBlank(body) {
		return result
	}
	page, err := pageCheckParseObject(body)
	if err != nil {
		return result
	}
	if operations := page.get("viewConfigDiff"); len(pageCheckArrayItems(operations)) > 0 {
		if fault := pageCheckTryApply(&pageCheckDiffer{}, newArray(), operations); fault != nil {
			result.fail(fmt.Sprintf("'viewConfigDiff' cannot be applied by the Creatio differ: %s. "+
				"Every operation must carry the parameters the applier requires for its own operation kind "+
				"(a merge needs values), and every insert's parentName/propertyName must resolve to a slot the parent declares.", fault.message))
		}
	}
	var base *pageCheckBase
	template := func() pageCheckBase {
		if base == nil {
			base = &pageCheckBase{}
			if resolveBase != nil {
				*base = resolveBase()
			}
		}
		return *base
	}
	pageCheckApplyPathDiff(page, "viewModelConfigDiff", "viewModelConfig", func() string { return template().ViewModel }, &result)
	pageCheckApplyPathDiff(page, "modelConfigDiff", "modelConfig", func() string { return template().Model }, &result)
	return result
}

// pageRuleMobileDiffNeedsBase is MobileDiffApplyValidator.NeedsResolvedBase.
func pageRuleMobileDiffNeedsBase(body string) bool {
	if pageCheckBlank(body) {
		return false
	}
	page, err := pageCheckParseObject(body)
	needs := func(diff, base string) bool {
		return len(pageCheckArrayItems(page.get(diff))) > 0 && !page.get(base).isObject()
	}
	return err == nil && (needs("viewModelConfigDiff", "viewModelConfig") || needs("modelConfigDiff", "modelConfig"))
}

// pageCheckTryApply returns only what the differ rejects; every other exception is ignored, as in clio.
func pageCheckTryApply(differ *pageCheckDiffer, base, operations *jnode) (fault *pageCheckDiffFault) {
	_ = pageRuleGuard(func() {
		_, err := differ.apply(base, operations, nil)
		fault, _ = err.(*pageCheckDiffFault)
	})
	return fault
}

func pageCheckApplyPathDiff(page *jnode, diffName, baseName string, template func() string, result *pageRuleResult) {
	operations := page.get(diffName)
	if len(pageCheckArrayItems(operations)) == 0 {
		return
	}
	base := page.get(baseName)
	if !base.isObject() {
		if base, _ = pageCheckParseAny(template()); !base.isObject() {
			base = pageCheckSeedBase(operations)
		}
	}
	// A merge that fails is left alone: without the real base its target cannot be judged.
	if fault := pageCheckTryApply(&pageCheckDiffer{paths: true}, base, operations); fault != nil && fault.failure == pageCheckNotAMergeFailure {
		result.fail(fmt.Sprintf("'%s' cannot be applied by the Creatio differ: %s.", diffName, fault.message))
	}
}

// pageCheckSeedBase is SeedBaseForInserts: a base in which the path of every insert ends in an empty array.
func pageCheckSeedBase(operations *jnode) *jnode {
	base := newObject()
	for _, operation := range operations.items {
		path := operation.get("path")
		if !operation.isObject() || !pageCheckIsWord(pageCheckOr(pageCheckField(operation, "operation")), "insert") || len(pageCheckArrayItems(path)) == 0 {
			continue
		}
		last := len(path.items) - 1
		parent := pageCheckSeedParent(base, path.items[:last])
		if parent == nil {
			continue
		}
		if leaf := pageCheckValue(path.items[last]); leaf != nil && parent.get(*leaf) == nil {
			parent.set(*leaf, newArray())
		}
	}
	return base
}

func pageCheckSeedParent(base *jnode, segments []*jnode) *jnode {
	for _, segment := range segments {
		key := pageCheckValue(segment)
		if key == nil {
			return nil
		}
		if base.get(*key) == nil {
			base.set(*key, newObject())
		}
		if base = base.get(*key); !base.isObject() {
			return nil
		}
	}
	return base
}
