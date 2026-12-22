package creatio

import (
	"slices"
	"strings"
	"unicode"
)

// The rules of a mobile page body, which is one JSON object: its root, its data bindings and its fields. The
// rules about single viewConfigDiff operations are in pagerules_mobileview.go.

var (
	pageRuleMobileDiffs   = []string{"viewConfigDiff", "viewModelConfigDiff", "modelConfigDiff"}
	pageRuleMobileConfigs = []string{"viewModelConfig", "modelConfig"}
	pageRuleMobileRefused = []struct{ name, message string }{
		{"validators", "Mobile pages do not support validators. Remove the 'validators' section."},
		{"converters", "Mobile pages do not support custom converters. Use only OOTB converter references in binding expressions."},
		{"handlers", "Mobile pages do not support handlers. Remove the 'handlers' section."},
	}
)

// pageRuleMobileProperties is DeclaredPropertyIndex: component type -> the names its catalog entry declares,
// both without regard to case. The nil index is Disabled: it declares everything.
type pageRuleMobileProperties map[string]*pageRuleSet

func (p pageRuleMobileProperties) declare(componentType string, names ...string) {
	p[pageRuleFold(componentType)] = newPageRuleSet(true, names...)
}

func (p pageRuleMobileProperties) declares(componentType, name string) bool {
	declared, known := p[pageRuleFold(componentType)]
	return !known || pageRuleBlank(componentType) || pageRuleBlank(name) || declared.has(name)
}

// pageRuleMobilePage is ValidateMobilePage: every mobile rule that needs no server, in clio's order. allowed
// are the types of the mobile catalog, webOnly the web types it lacks; resources is nil when the caller gave
// none.
func pageRuleMobilePage(body string, allowed, webOnly []string, declared pageRuleMobileProperties, resources *pageWriteResources) (result pageRuleResult) {
	for _, rule := range []func(string) pageRuleResult{
		pageRuleMobileBody,
		pageRuleMobileNoValidatorReferences,
		pageRuleMobileViewConfigDiffStructure,
		pageRuleMobileInsertTypePlacement,
		pageRuleMobileSingleScaffoldRoot,
		pageRuleMobileButtonSlotPlacement,
		pageRuleMobileMergeSlotAuthoring,
		func(body string) pageRuleResult { return pageRuleMobileComponentTypes(body, allowed, webOnly) },
		pageRuleMobileIndicatorWidgetProviding,
		func(body string) pageRuleResult { return pageRuleMobileFieldBindings(body, declared) },
		pageRuleMobileDataSourceAttributeTypes,
		pageRuleMobileInsertedFieldLabels,
		func(body string) pageRuleResult { return pageRuleMobileStandardFieldBindings(body, resources) },
		pageRuleMobileLocalizableTextLiterals,
	} {
		result.merge(rule(body))
	}
	return result
}

// ------------------------------------------------------------------------------------------------- root

// pageRuleMobileRoot is the body as an object; nil when it is not one, which only the body rules report.
func pageRuleMobileRoot(body string) *jdocElement {
	if root, _ := jdocParse(body, jdocOptions{}); root.isObject() {
		return root
	}
	return nil
}

// pageRuleMobileMember is a member of the root, nil when the body is no object or has no such member.
func pageRuleMobileMember(body, name string) *jdocElement {
	root := pageRuleMobileRoot(body)
	if root == nil {
		return nil
	}
	member, _ := root.property(name)
	return member
}

// pageRuleMobileBodyStructure is the floor update-page keeps even with validate=false.
func pageRuleMobileBodyStructure(body string) (result pageRuleResult) {
	if pageRuleBlank(body) {
		result.fail("Mobile page body is null or empty.")
		return result
	}
	root, err := jdocParse(body, jdocOptions{})
	if err != nil {
		result.fail("Mobile page body is not valid JSON: " + err.Error())
	} else if !root.isObject() {
		result.fail("Mobile page body must be a JSON object.")
	}
	return result
}

func pageRuleMobileBody(body string) pageRuleResult {
	result := pageRuleMobileBodyStructure(body)
	if !result.valid() {
		return result
	}
	root := pageRuleMobileRoot(body)
	for _, refused := range pageRuleMobileRefused {
		if _, ok := root.property(refused.name); ok {
			result.fail(refused.message)
		}
	}
	expect := func(names []string, kind jdocKind, article string) {
		for _, name := range names {
			if value, ok := root.property(name); ok && value.kind() != kind {
				result.fail("'" + name + "' must be a JSON " + article + ", but got " + value.kind().String() + ".")
			}
		}
	}
	expect(pageRuleMobileDiffs, jdocArray, "array")
	expect(pageRuleMobileConfigs, jdocObject, "object")
	for _, member := range root.members {
		refused := slices.ContainsFunc(pageRuleMobileRefused, func(known struct{ name, message string }) bool { return known.name == member.name })
		if !refused && !slices.Contains(pageRuleMobileDiffs, member.name) && !slices.Contains(pageRuleMobileConfigs, member.name) {
			result.fail("Unknown root property '" + member.name + "'. Mobile page bodies may only contain: " +
				strings.Join(append(slices.Clone(pageRuleMobileDiffs), pageRuleMobileConfigs...), ", ") + ".")
		}
	}
	return result
}

// --------------------------------------------------------------------------------------------- attributes

// pageRuleMobileAttributeOperations calls visit with the values of the diff operations match accepts.
func pageRuleMobileAttributeOperations(root *jdocElement, diff string, match func(*jdocElement) bool, visit func(*jdocElement)) {
	section, ok := pageRuleTyped(root, diff, jdocArray)
	if !ok {
		return
	}
	for _, entry := range section.items {
		if entry.isObject() && match(entry) {
			if values, ok := pageRuleTyped(entry, "values", jdocObject); ok {
				visit(values)
			}
		}
	}
}

// pageRuleMobileConfigAttributes calls visit with the "attributes" object of a full config.
func pageRuleMobileConfigAttributes(root *jdocElement, config string, visit func(*jdocElement)) {
	if section, ok := pageRuleTyped(root, config, jdocObject); ok {
		if attributes, ok := pageRuleTyped(section, "attributes", jdocObject); ok {
			visit(attributes)
		}
	}
}

func pageRuleMobileNoValidatorReferences(body string) (result pageRuleResult) {
	root := pageRuleMobileRoot(body)
	if root == nil {
		return result
	}
	report := func(attributes *jdocElement) {
		for _, attribute := range attributes.members {
			if !attribute.value.isObject() {
				continue
			}
			if _, bound := attribute.value.property("validators"); bound {
				result.fail("Attribute '" + attribute.name + "' binds a 'validators' property. " +
					"Mobile pages do not support validator usages in any form (custom or OOTB). " +
					"Remove the validators binding and implement field-level validation via " +
					"entity-level business rules (create-entity-business-rules).")
			}
		}
	}
	pageRuleMobileAttributeOperations(root, "viewModelConfigDiff", pageRuleIsAttributesPath, report)
	pageRuleMobileConfigAttributes(root, "viewModelConfig", report)
	return result
}

// pageRuleMobileViewModelPaths is CollectMobileViewModelPaths: attribute name -> model path.
func pageRuleMobileViewModelPaths(body string) *pageRulePaths {
	paths := newPageRulePaths()
	root := pageRuleMobileRoot(body)
	if root == nil {
		return paths
	}
	collect := func(attributes *jdocElement) { pageRuleCollectPaths(attributes, paths) }
	for _, diff := range []string{"viewModelConfigDiff", "modelConfigDiff"} {
		pageRuleMobileAttributeOperations(root, diff, pageRuleIsAttributesPath, collect)
	}
	for _, config := range pageRuleMobileConfigs {
		pageRuleMobileConfigAttributes(root, config, collect)
	}
	return paths
}

// pageRuleMobileAttributes is CollectMobileViewModelAttributes: the declared names, those of a collection's
// items included, because a list's cells are bound to them.
func pageRuleMobileAttributes(root *jdocElement) *pageRuleSet {
	names := newPageRuleSet(true)
	var add func(attributes *jdocElement)
	add = func(attributes *jdocElement) {
		for _, attribute := range attributes.members {
			names.add(attribute.name)
			items, _ := pageRuleObject(attribute.value, "viewModelConfig")
			if nested, ok := pageRuleObject(items, "attributes"); ok {
				add(nested)
			}
		}
	}
	pageRuleMobileAttributeOperations(root, "viewModelConfigDiff", func(operation *jdocElement) bool {
		return pageRuleIsAttributesPath(operation) || pageRuleIsNestedAttributesPath(operation)
	}, add)
	pageRuleMobileConfigAttributes(root, "viewModelConfig", add)
	return names
}

// pageRuleIsNestedAttributesPath is TargetsNestedAttributesMap: ["attributes", ..., "viewModelConfig",
// "attributes"], all strings.
func pageRuleIsNestedAttributesPath(operation *jdocElement) bool {
	path, ok := pageRuleTyped(operation, "path", jdocArray)
	if !ok || slices.ContainsFunc(path.items, func(segment *jdocElement) bool { return !segment.isString() }) {
		return false
	}
	last := len(path.items) - 1
	return last > 0 && pageRuleEqualFold(path.items[0].text, "attributes") &&
		pageRuleEqualFold(path.items[last-1].text, "viewModelConfig") && pageRuleEqualFold(path.items[last].text, "attributes")
}

// pageRuleMobileFieldBindings: an attribute the view is bound to must be declared, once the page declares any.
func pageRuleMobileFieldBindings(body string, declared pageRuleMobileProperties) (result pageRuleResult) {
	root := pageRuleMobileRoot(body)
	if root == nil {
		return result
	}
	attributes := pageRuleMobileAttributes(root)
	if attributes.len() == 0 {
		return result
	}
	bindings := newPageRuleSet(true)
	if viewConfig, ok := pageRuleTyped(root, "viewConfigDiff", jdocArray); ok {
		for _, entry := range viewConfig.items {
			if !entry.isObject() {
				continue
			}
			values, ok := entry.property("values")
			if !ok {
				values = entry
			}
			if values.isObject() {
				pageRuleCollectMobileBindings(values, declared, bindings)
			}
		}
	}
	for _, binding := range bindings.keys {
		if !attributes.has(binding) {
			result.fail("viewConfigDiff binds to '$" + binding + "' but no matching attribute is declared in viewModelConfigDiff/viewModelConfig.")
		}
	}
	return result
}

// pageRuleCollectMobileBindings reads the properties the runtime reads: those the catalog declares for the
// type, "control" always, and every one when the element has no type, as a merge usually has none.
func pageRuleCollectMobileBindings(values *jdocElement, declared pageRuleMobileProperties, bindings *pageRuleSet) {
	componentType, typed := pageRuleTyped(values, "type", jdocString)
	var collect func(value *jdocElement)
	collect = func(value *jdocElement) {
		switch value.kind() {
		case jdocString:
			if attribute, ok := pageRuleMobileBinding(value.text); ok {
				bindings.add(attribute)
			}
		case jdocObject:
			for _, member := range value.members {
				collect(member.value)
			}
		}
	}
	for _, member := range values.members {
		if !typed || pageRuleEqualFold(member.name, "control") || declared.declares(componentType.text, member.name) {
			collect(member.value)
		}
	}
}

// pageRuleMobileBinding is TryNormalizeDollarBinding: "$Name | converter" is bound to Name; a resource string
// is no attribute.
func pageRuleMobileBinding(text string) (string, bool) {
	attribute, ok := strings.CutPrefix(text, "$")
	if !ok || attribute == "" {
		return "", false
	}
	if pipe := strings.IndexByte(attribute, '|'); pipe > 0 {
		attribute = strings.TrimRightFunc(attribute[:pipe], unicode.IsSpace)
	}
	return attribute, !strings.HasPrefix(attribute, "Resources.")
}

// pageRuleMobileDataSourceAttributeTypes: a path through a lookup needs the attribute's type, or the designer
// cannot resolve it.
func pageRuleMobileDataSourceAttributeTypes(body string) (result pageRuleResult) {
	root, _ := jdocParse(body, jdocOptions{})
	if root == nil {
		return result
	}
	var scan func(element *jdocElement)
	scan = func(element *jdocElement) {
		for _, member := range element.members {
			if pageRuleEqualFold(member.name, "attributes") {
				for _, attribute := range member.value.members {
					if path, ok := pageRuleRelatedPath(attribute.value); ok {
						result.fail("\"" + attribute.name + "\" has a related path \"" + path + "\" but no \"type\" (expected \"ForwardReference\" " +
							"or other valid related-column type). The binding may resolve to nothing in Mobile Designer " +
							"(\"Item with the path … not found\").")
					}
				}
			}
			scan(member.value)
		}
		for _, item := range element.items {
			scan(item)
		}
	}
	scan(root)
	return result
}

func pageRuleRelatedPath(attribute *jdocElement) (string, bool) {
	if !attribute.isObject() {
		return "", false
	}
	path, ok := pageRuleTyped(attribute, "path", jdocString)
	if !ok || !strings.Contains(path.text, ".") {
		return "", false
	}
	_, typed := attribute.property("type")
	return path.text, !typed
}

// ------------------------------------------------------------------------------------------------ fields

// pageRuleMobileEntryType is GetMobileEntryType: the type inside "values", else the operation's own.
func pageRuleMobileEntryType(entry *jdocElement) (string, bool) {
	if values, ok := pageRuleTyped(entry, "values", jdocObject); ok {
		if componentType, ok := pageRuleTyped(values, "type", jdocString); ok {
			return componentType.text, true
		}
	}
	if componentType, ok := pageRuleTyped(entry, "type", jdocString); ok {
		return componentType.text, true
	}
	return "", false
}

// pageRuleMobileInsertedFieldLabels: a mobile field shows a caption only when it has a label.
func pageRuleMobileInsertedFieldLabels(body string) (result pageRuleResult) {
	viewConfig := pageRuleMobileMember(body, "viewConfigDiff")
	if !viewConfig.isArray() {
		return result
	}
	for _, entry := range viewConfig.items {
		if !entry.isObject() || !pageRuleIsOperation(entry, "insert") {
			continue
		}
		componentType, _ := pageRuleMobileEntryType(entry)
		if !pageRuleFieldTypes.has(componentType) {
			continue
		}
		values, ok := pageRuleTyped(entry, "values", jdocObject)
		if !ok {
			values = entry
		}
		if _, labelled := pageRuleString(values, "label"); labelled {
			continue
		}
		if position, _ := pageRuleString(values, "labelPosition"); pageRuleEqualFold(position, "hidden") {
			continue
		}
		name := pageRuleFieldName(entry, values)
		if name == "" {
			name = "(unnamed)"
		}
		result.fail("Field '" + name + "' (type " + componentType + ") is inserted without a 'label'. Mobile fields render their " +
			"caption only via 'label' — set values.label (e.g. \"$Resources.Strings." + name + "\").")
	}
	return result
}

// pageRuleMobileStandardFieldBindings runs the web page's field checks; a mobile page has no handlers.
func pageRuleMobileStandardFieldBindings(body string, resources *pageWriteResources) (result pageRuleResult) {
	root := pageRuleMobileRoot(body)
	if root == nil {
		return result
	}
	viewConfig, ok := root.property("viewConfigDiff")
	if !ok {
		return result
	}
	context := pageRuleFieldContext{paths: pageRuleMobileViewModelPaths(body), declared: pageRuleMobileAttributes(root),
		written: newPageRuleSet(true), resources: resources}
	pageRuleFields(viewConfig, &context, true, &result)
	return result
}

func pageRuleMobileLocalizableTextLiterals(body string) pageRuleResult {
	return pageRuleScanText(pageRuleMobileMember(body, "viewConfigDiff")).result
}

func pageRuleFindMobileLocalizableTextViolations(body string) []pageRuleTextViolation {
	return pageRuleScanText(pageRuleMobileMember(body, "viewConfigDiff")).violations
}
