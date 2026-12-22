package creatio

import (
	"slices"
	"strings"

	"github.com/dlclark/regexp2"
)

// The field, column, handler-write and process-button rules of a web page body.

const (
	pageRuleResourcePrefix = "$Resources.Strings."

	pageRuleBindingClause = "the body must declare the control's binding attribute in viewModelConfigDiff with a " +
		"DS-bound modelConfig.path, or the control has no data source"
	pageRuleLabelClause = "the label must resolve — prefer the auto-provided form: set it to " +
		"$Resources.Strings.<bindingAttribute> (the control's own DS-bound attribute) and the platform " +
		"supplies the caption with no registration; pass the key via the 'resources' parameter only to " +
		"override the caption or for a non-DS-bound key. See the page-schema-resources guide for the full rule"
)

// ----------------------------------------------------------------------------------------------- columns

// pageRuleColumnBindings requires a bound attribute for every DataTable column whose code has an underscore.
func pageRuleColumnBindings(body string) (result pageRuleResult) {
	codes := pageRuleTableColumns(pageRuleViewConfig(body))
	if len(codes) == 0 {
		return result
	}
	bound := newPageRuleSet(true)
	for _, marker := range []string{pageRuleViewModelConfigDiff, pageRuleViewModelConfig} {
		pageRuleCollectBoundPaths(pageRuleSectionJSON(body, marker), bound)
	}
	for _, code := range codes {
		if path := strings.ReplaceAll(code, "_", "."); !bound.has(path) {
			result.fail("DataTable column '" + code + "' has no matching binding (expected path '" + path + "')")
		}
	}
	return result
}

// pageRuleTableColumns throws where clio does: on an operation that is no object, a name that is no string,
// and a column whose code is no string.
func pageRuleTableColumns(viewConfig *jdocElement) []string {
	if !viewConfig.isArray() {
		return nil
	}
	codes := []string{}
	for _, item := range viewConfig.items {
		name, ok := item.property("name")
		if !ok {
			continue
		}
		if text := name.getString(); text == nil || *text != "DataTable" {
			continue
		}
		values, ok := item.property("values")
		if !ok {
			continue
		}
		columns, ok := pageRuleTyped(values, "columns", jdocArray)
		if !ok {
			continue
		}
		for _, column := range columns.items {
			if code, ok := column.property("code"); ok {
				if text := code.getString(); text != nil && strings.Contains(*text, "_") {
					codes = append(codes, *text)
				}
			}
		}
	}
	return codes
}

// pageRuleCollectBoundPaths is CollectPathsFromElement: every modelConfig.path, at any depth.
func pageRuleCollectBoundPaths(element *jdocElement, paths *pageRuleSet) {
	switch element.kind() {
	case jdocObject:
		if modelConfig, ok := element.property("modelConfig"); ok {
			if path, ok := pageRuleTyped(modelConfig, "path", jdocString); ok {
				paths.add(path.text)
			}
		}
		for _, member := range element.members {
			pageRuleCollectBoundPaths(member.value, paths)
		}
	case jdocArray:
		for _, item := range element.items {
			pageRuleCollectBoundPaths(item, paths)
		}
	}
}

// ------------------------------------------------------------------------------------------------ fields

// pageRuleFieldContext is FieldValidationContext: what the field checks know about the page.
type pageRuleFieldContext struct {
	declared  *pageRuleSet // attributes the view model declares
	paths     *pageRulePaths
	resources *pageWriteResources // the resources argument; nil when the caller gave none
	persisted *pageRuleSet        // keys already stored on the schema; nil when nobody asked for them
	written   *pageRuleSet        // attributes the handlers write
}

// pageRuleStandardFieldBindings checks each standard field: its control against the attribute the handlers
// write, and its label against the resources.
func pageRuleStandardFieldBindings(body string, resources *pageWriteResources, persisted []string) (result pageRuleResult) {
	viewConfig := pageRuleViewConfig(body)
	if viewConfig == nil {
		return result
	}
	context := pageRuleFieldContext{paths: pageRuleViewModelPaths(body), declared: pageRuleDeclaredAttributes(body),
		written: pageRuleHandlerWrites(body), resources: resources, persisted: newPageRuleSet(false, persisted...)}
	pageRuleFields(viewConfig, &context, true, &result)
	return result
}

// pageRuleFields is ValidateFieldComponents. "values" of an operation already checked as a field is walked
// for nested fields only.
func pageRuleFields(element *jdocElement, context *pageRuleFieldContext, checkSelf bool, result *pageRuleResult) {
	switch element.kind() {
	case jdocObject:
		var field pageRuleField
		if checkSelf {
			var ok bool
			if field, ok = pageRuleResolveField(element); ok {
				pageRuleCheckField(field, context, result)
			}
		}
		for _, member := range element.members {
			pageRuleFields(member.value, context, !(field.wrapped && member.name == "values"), result)
		}
	case jdocArray:
		for _, item := range element.items {
			pageRuleFields(item, context, true, result)
		}
	}
}

var (
	pageRuleMacroPattern       = regexp2.MustCompile(`^#ResourceString\(([^)]+)\)#$`, regexp2.None)
	pageRuleCustomFieldPattern = regexp2.MustCompile(`^Usr[A-Za-z0-9_]*_(label|caption)$`, regexp2.IgnoreCase)
)

func pageRuleCheckField(field pageRuleField, context *pageRuleFieldContext, result *pageRuleResult) {
	attribute, ok := pageRuleBinding(field.values)
	if !ok {
		return
	}
	if context.declared.has(attribute) {
		if written := pageRuleSamePathAttributes(attribute, context.paths, context.written); written != "" {
			result.fail("Control '" + field.display + "' binds to '$" + attribute + "' but handlers write attribute '" + written +
				"' through $context.set(...). Bind the control to '$" + written + "' or move the handler writes to '" + attribute +
				"' so the control and handler use the same declared view-model attribute.")
		}
	}
	label, _ := pageRuleString(field.values, "label")
	if key, ok := pageRuleReactiveKey(label); ok && context.resources != nil {
		_, explicit := context.resources.lookup(key)
		if !explicit && !context.persisted.has(key) && !pageRuleAutoProvided(key, attribute, context.paths) {
			result.warn("Standard field '" + field.display + "' has label '" + label + "' but resource key '" + key +
				"' is neither auto-provided by a DS-bound attribute nor in the provided resources — the label will render blank. " +
				"Rule: " + pageRuleLabelClause + ".")
		}
	}
	pageRuleCheckCustomCaption(field, attribute, context, result)
}

// pageRuleCheckCustomCaption steers a field labelled with an own Usr..._label or Usr..._caption macro to the
// caption the platform provides.
func pageRuleCheckCustomCaption(field pageRuleField, attribute string, context *pageRuleFieldContext, result *pageRuleResult) {
	caption, ok := pageRuleString(field.values, "label")
	if !ok {
		if caption, ok = pageRuleString(field.values, "caption"); !ok {
			return
		}
	}
	macro, _ := pageRuleMacroPattern.FindStringMatch(caption)
	if macro == nil {
		return
	}
	key := macro.GroupByNumber(1).String()
	if custom, _ := pageRuleCustomFieldPattern.MatchString(key); !custom {
		return
	}
	preferred := "$Resources.Strings.<DS_ColumnName>"
	if pageRuleDataSourceBound(attribute, context.paths) {
		preferred = pageRuleResourcePrefix + attribute
	}
	if value, _ := context.resources.lookup(key); pageRuleBlank(value) {
		result.fail("Standard field '" + field.display + "' uses '" + caption + "' without an explicit resources entry. " +
			"Prefer auto-provided label '" + preferred + "' for data-bound fields.")
		return
	}
	result.warn("Standard field '" + field.display + "' uses custom resource key '" + key + "'. " +
		"Prefer auto-provided label '" + preferred + "' for data-bound fields.")
}

// pageRuleReactiveKey is TryGetReactiveResourceKey: the key of "$Resources.Strings.<key>".
func pageRuleReactiveKey(expression string) (string, bool) {
	key, ok := strings.CutPrefix(expression, pageRuleResourcePrefix)
	return key, ok && !pageRuleBlank(key)
}

func pageRuleDataSourceBound(attribute string, paths *pageRulePaths) bool {
	path, _ := paths.get(attribute)
	return strings.Contains(path, ".")
}

// pageRuleAutoProvided: the platform supplies a caption only for the control's own data-source attribute.
func pageRuleAutoProvided(key, attribute string, paths *pageRulePaths) bool {
	return key == attribute && pageRuleDataSourceBound(attribute, paths)
}

func pageRuleDeclaredAttributes(body string) *pageRuleSet {
	declared := newPageRuleSet(true)
	for attributes := range pageRuleAttributeMaps(body) {
		for _, attribute := range attributes.enumerateObject() {
			declared.add(attribute.name)
		}
	}
	return declared
}

var pageRuleContextSetPattern = regexp2.MustCompile(
	`(?:request\.\$context|\$context)\.set\s*\(\s*["'](?<name>[A-Za-z_][A-Za-z0-9_]*)["']`, regexp2.Singleline)

// pageRuleHandlerWrites is CollectAttributesWrittenByHandlers.
func pageRuleHandlerWrites(body string) *pageRuleSet {
	written := newPageRuleSet(true)
	handlers, _ := pageRuleSection(body, pageRuleHandlers)
	if !strings.Contains(handlers, "$context") {
		return written
	}
	for match, _ := pageRuleContextSetPattern.FindStringMatch(handlers); match != nil; match, _ = pageRuleContextSetPattern.FindNextMatch(match) {
		written.add(match.GroupByName("name").String())
	}
	return written
}

// --------------------------------------------------------------------------------------- inserted fields

// pageRuleFieldLabelResources is ValidateFieldLabelResources. The keys stored on the schema cost a request, so
// persistedKeys (nil when the caller has none) runs only for a label nothing else resolves, and not when the
// standard-field verdict already refuses the body.
func pageRuleFieldLabelResources(body string, resources *pageWriteResources, persistedKeys func() []string) (standard, inserted pageRuleResult) {
	standard = pageRuleStandardFieldBindings(body, resources, nil)
	inserted = pageRuleInsertedFieldSelfConsistency(body, resources, nil)
	if !standard.valid() || !inserted.has(pageRuleUnresolvedLabel) || persistedKeys == nil {
		return standard, inserted
	}
	persisted := persistedKeys()
	return pageRuleStandardFieldBindings(body, resources, persisted), pageRuleInsertedFieldSelfConsistency(body, resources, persisted)
}

// pageRuleInsertedFieldSelfConsistency checks each inserted standard field: the body itself must declare the
// attribute it is bound to, and its label must resolve.
func pageRuleInsertedFieldSelfConsistency(body string, resources *pageWriteResources, persisted []string) (result pageRuleResult) {
	viewConfig := pageRuleViewConfig(body)
	if viewConfig == nil {
		return result
	}
	context := pageRuleFieldContext{declared: pageRuleDeclaredAttributes(body), resources: resources, persisted: newPageRuleSet(false, persisted...)}
	nested := pageRuleNestedAttributes(body)
	context.paths = pageRuleViewModelPaths(body)
	for _, entry := range viewConfig.items {
		if !entry.isObject() || !pageRuleIsOperation(entry, "insert") {
			continue
		}
		values, ok := pageRuleTyped(entry, "values", jdocObject)
		if !ok {
			continue
		}
		componentType, ok := pageRuleFieldType(values)
		if !ok {
			continue
		}
		attribute, ok := pageRuleBinding(values)
		if !ok {
			continue
		}
		display := pageRuleFieldName(entry, values)
		if display == "" {
			display = componentType
		}
		if !nested.has(attribute) {
			result.fail(pageRuleUndeclaredBinding(display, componentType, attribute, &context))
		}
		pageRuleCheckInsertedLabel(values, display, attribute, &context, &result)
	}
	return result
}

// pageRuleNestedAttributes are the attributes declared where the runtime reads them. Unlike the declared
// ones their names compare with regard to case.
func pageRuleNestedAttributes(body string) *pageRuleSet {
	nested := newPageRuleSet(false)
	add := func(container *jdocElement) {
		for _, attribute := range container.enumerateObject() {
			nested.add(attribute.name)
		}
	}
	if config := pageRuleSectionJSON(body, pageRuleViewModelConfig); config.isObject() {
		if attributes, ok := config.property("attributes"); ok {
			add(attributes)
		}
	}
	if diff := pageRuleSectionJSON(body, pageRuleViewModelConfigDiff); diff.isArray() {
		for _, operation := range diff.items {
			if container, isNested := pageRuleDiffAttributes(operation); isNested {
				add(container)
			}
		}
	}
	return nested
}

func pageRuleUndeclaredBinding(display, componentType, attribute string, context *pageRuleFieldContext) string {
	entry := `{"operation":"merge","path":[],"values":{"attributes":{"` + attribute + `":{"modelConfig":{"path":"<DataSource>.<Column>"}}}}}`
	if !context.declared.has(attribute) {
		return "inserted field controls: field '" + display + "' (type '" + componentType + "') has an undeclared attribute binding — " +
			"the body does not declare attribute '" + attribute + "' in viewModelConfigDiff. " +
			"The control will have no data source. Add a viewModelConfigDiff entry such as " +
			entry + " so the control binds to the entity column. " +
			"Use operation 'merge' in viewConfigDiff only when the component itself is introduced by a parent schema. " +
			"If this page's own body introduces the component, keep its complete 'insert' operation " +
			"and edit its values; include the attribute declaration in the submitted viewModelConfigDiff, " +
			"even when it is already in the stored body. Append replaces a matching insert as a whole. " +
			"A separate 'merge' beside an own-body insert can be inert and does not patch that insert. " +
			"Rule: " + pageRuleBindingClause + "."
	}
	hint := ""
	if path, ok := context.paths.get(attribute); ok && strings.Contains(path, ".") {
		if expected := pageRuleExpectedBinding(path); expected != "$"+attribute {
			hint = " The expected datasource binding for '" + path + "' is '" + expected + "'."
		}
	}
	return "inserted field controls: field '" + display + "' (type '" + componentType + "') binds to '$" + attribute + "' " +
		"which is declared in viewModelConfigDiff without the required nesting. " +
		"The attribute must be nested under values.attributes with \"path\":[] so the platform places it at " +
		"viewModelConfig.attributes." + attribute + " (required for runtime data binding). " +
		"The current flat form puts the attribute at viewModelConfig." + attribute + " which the runtime ignores — " +
		"the control will render but read and write no data." + hint + " Use: " + entry + "."
}

func pageRuleCheckInsertedLabel(values *jdocElement, display, attribute string, context *pageRuleFieldContext, result *pageRuleResult) {
	label, _ := pageRuleString(values, "label")
	key, ok := pageRuleReactiveKey(label)
	if !ok {
		return
	}
	if _, explicit := context.resources.lookup(key); explicit || context.persisted.has(key) || pageRuleAutoProvided(key, attribute, context.paths) {
		return
	}
	suggestion := "Give the control's binding attribute a DS-bound modelConfig.path and point the label at it via '$Resources.Strings.<bindingAttribute>' so the platform auto-provides the caption"
	if pageRuleDataSourceBound(attribute, context.paths) {
		suggestion = "Set the label to '$Resources.Strings." + attribute + "' (the control's DS-bound binding attribute) so the platform auto-provides the caption from the entity column it points to"
	}
	result.failKind(pageRuleUnresolvedLabel, "Inserted field '"+display+"' has label '$Resources.Strings."+key+"' but resource '"+key+"' "+
		"is neither auto-provided by a DS-bound attribute nor registered in the 'resources' parameter. "+
		"The label will render blank. "+suggestion+"; or register it by passing {\""+key+"\": \"<Display name>\"} in 'resources'.")
}

// ------------------------------------------------------------------------------------------ dependencies

var pageRuleSdkPattern = regexp2.MustCompile(`\bsdk\s*[.\[]`, regexp2.None)

// pageRuleSchemaDepsCompleteness warns when handlers or converters use "sdk." and SCHEMA_DEPS lacks its module.
func pageRuleSchemaDepsCompleteness(body string) (result pageRuleResult) {
	if !pageRuleMentionsSdk(body) {
		return result
	}
	if deps, ok := pageRuleSection(body, pageRuleDeps); ok && !strings.Contains(deps, "@creatio-devkit/common") {
		result.warn("Handlers or converters reference 'sdk.' but SCHEMA_DEPS does not include '@creatio-devkit/common'. " +
			"Add it to SCHEMA_DEPS and declare a matching parameter (e.g. 'sdk') in SCHEMA_ARGS. " +
			"Call get-guidance with name 'page-schema-creatio-devkit-common' for the correct pattern.")
	}
	return result
}

// pageRuleMentionsSdk reads the converters only on a page that has handlers, as clio does.
func pageRuleMentionsSdk(body string) bool {
	for _, section := range []struct{ marker, empty string }{{pageRuleHandlers, "[]"}, {pageRuleConverters, "{}"}} {
		content, _ := pageRuleSection(body, section.marker)
		if trimmed := strings.TrimSpace(content); trimmed == "" || trimmed == section.empty {
			return false
		}
		if used, _ := pageRuleSdkPattern.MatchString(content); used {
			return true
		}
	}
	return false
}

// ------------------------------------------------------------------------------------------ context reads

var pageRuleContextReadPattern = regexp2.MustCompile(
	`(?<await>\bawait\s+)?(?:request\s*\.\s*)?\$context\s*\[\s*(?<quote>["'])(?<name>[^"']+)\k<quote>\s*\]`, regexp2.None)

// pageRuleContextAccessAwait warns once per attribute that is read through $context["..."] without await.
func pageRuleContextAccessAwait(body string) (result pageRuleResult) {
	if !strings.Contains(body, "$context") {
		return result
	}
	text := []rune(body)
	reported := newPageRuleSet(false)
	for match, _ := pageRuleContextReadPattern.FindRunesMatch(text); match != nil; match, _ = pageRuleContextReadPattern.FindNextMatch(match) {
		if len(match.GroupByName("await").Captures) > 0 || pageRuleIsAssigned(text[match.Index+match.Length:]) {
			continue
		}
		name := match.GroupByName("name").String()
		if _, added := reported.add(name); !added {
			continue
		}
		result.warn(`Page body reads '$context["` + name + `"]' without 'await'. Reactive context attribute reads ` +
			"are asynchronous and return a Promise; an un-awaited read yields a Promise object — always truthy and " +
			"never nullish — which silently breaks '??' fallbacks, comparisons, and arguments built from it. " +
			`Change it to 'await $context["` + name + `"]' (e.g. 'const x = arg ?? (await $context["` + name + `"]) ?? fallback;'). ` +
			"Call get-guidance with name 'page-schema-handlers' for the read/write contract.")
	}
	return result
}

// pageRuleIsAssigned: the read is followed by a plain "=", so it is a write; "==" and "=>" are reads.
func pageRuleIsAssigned(rest []rune) bool {
	next := slices.IndexFunc(rest, func(r rune) bool { return !dotnetIsWhiteSpace(r) })
	if next < 0 || rest[next] != '=' {
		return false
	}
	return next+1 == len(rest) || rest[next+1] != '=' && rest[next+1] != '>'
}

// --------------------------------------------------------------------------------------- process buttons

const pageRuleRunProcessRequest = "crt.RunBusinessProcessRequest"

// pageRuleRunProcessButton is what this rule needs of clio's RunProcessButtonConfig.
type pageRuleRunProcessButton struct{ name, process, runType, recordParameter string }

// pageRuleRunProcessButtonStructure checks the parameters a run-process button cannot do without. Leaving one
// out raises no error at run time: the process just runs without its record.
func pageRuleRunProcessButtonStructure(body string) (result pageRuleResult) {
	for _, button := range pageRuleRunProcessButtons(body) {
		label := "a crt.RunBusinessProcessRequest button"
		if !pageRuleBlank(button.name) {
			label = "run-process button '" + pageRuleSanitize(button.name) + "'"
		}
		if pageRuleBlank(button.process) {
			result.fail(label + " is missing the required 'processName' (the process schema code). " +
				"Resolve it with get-process-signature and set params.processName.")
		}
		switch {
		case pageRuleBlank(button.runType):
			result.fail(label + " is missing the required 'processRunType' " +
				"('RegardlessOfThePage', 'ForTheSelectedPage', or 'ForTheSelectedRecords'). " +
				"Without it the process does not run against the intended record context.")
		case button.runType == "ForTheSelectedPage":
			if pageRuleBlank(button.recordParameter) {
				result.fail(label + " runs 'ForTheSelectedPage' but is missing the required " +
					"'recordIdProcessParameterName' (the process parameter CODE that receives the current " +
					"record). Resolve the process's input parameter with get-process-signature and set " +
					"params.recordIdProcessParameterName, so the current record is passed into the process.")
			}
		case button.runType != "RegardlessOfThePage" && button.runType != "ForTheSelectedRecords":
			result.fail(label + " has an unknown 'processRunType' '" + pageRuleSanitize(button.runType) + "'. " +
				"It must be exactly one of 'RegardlessOfThePage', 'ForTheSelectedPage', 'ForTheSelectedRecords' " +
				"(case-sensitive — the platform matches the value exactly, so a mis-cased run type silently " +
				"runs the process without the intended record context).")
		}
	}
	return result
}

// pageRuleRunProcessButtons is RunProcessButtonConfigReader.Read without the parameter codes. It reads a
// mobile body too, which is JSON as a whole.
func pageRuleRunProcessButtons(body string) []pageRuleRunProcessButton {
	if !strings.Contains(body, pageRuleRunProcessRequest) {
		return nil
	}
	var viewConfig *jdocElement
	if pageWriteIsMobileBody(body) {
		if root, _ := jdocParse(body, jdocLenient); root.isObject() {
			viewConfig, _ = root.property("viewConfigDiff")
		}
	} else {
		viewConfig = pageRuleSectionJSON(body, pageRuleViewConfigDiff)
	}
	buttons := []pageRuleRunProcessButton{}
	pageRuleWalkRunProcess(viewConfig, "", &buttons)
	return buttons
}

func pageRuleWalkRunProcess(element *jdocElement, owner string, buttons *[]pageRuleRunProcessButton) {
	switch element.kind() {
	case jdocArray:
		for _, item := range element.items {
			pageRuleWalkRunProcess(item, owner, buttons)
		}
	case jdocObject:
		if name, ok := pageRuleTyped(element, "name", jdocString); ok {
			componentType, isTyped := pageRuleTyped(element, "type", jdocString)
			if _, isOperation := element.property("values"); isOperation || isTyped && componentType.text == "crt.Button" {
				owner = name.text
			}
		}
		if request, ok := pageRuleTyped(element, "request", jdocString); ok && request.text == pageRuleRunProcessRequest {
			button := pageRuleRunProcessButton{name: owner}
			if params, ok := pageRuleTyped(element, "params", jdocObject); ok {
				button.process, _ = pageRuleString(params, "processName")
				button.runType, _ = pageRuleString(params, "processRunType")
				button.recordParameter, _ = pageRuleString(params, "recordIdProcessParameterName")
			}
			*buttons = append(*buttons, button)
		}
		for _, member := range element.members {
			pageRuleWalkRunProcess(member.value, owner, buttons)
		}
	}
}
