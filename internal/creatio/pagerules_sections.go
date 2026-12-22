package creatio

import (
	"iter"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

// What the page rules share: .NET's case-insensitive collections and text helpers, the marker sections of a
// web body, and the readers of a diff element.

// pageRuleSet is a HashSet<string>, or the keys of a Dictionary, in .NET's enumeration order: the order of
// insertion, each key in its first spelling. With ignoreCase it compares as StringComparer.OrdinalIgnoreCase,
// else as Ordinal. A nil set is null: it holds nothing.
type pageRuleSet struct {
	ignoreCase bool
	keys       []string
	index      map[string]int
}

// pageRuleFold is the upper-cased form OrdinalIgnoreCase compares. .NET leaves the dotless i and the long s
// alone, because their capitals are ASCII letters.
func pageRuleFold(text string) string {
	return strings.Map(func(r rune) rune {
		if r == 'ı' || r == 'ſ' {
			return r
		}
		return unicode.ToUpper(r)
	}, text)
}

func pageRuleEqualFold(left, right string) bool { return pageRuleFold(left) == pageRuleFold(right) }

func pageRulePrefixFold(text, prefix string) bool {
	return strings.HasPrefix(pageRuleFold(text), pageRuleFold(prefix))
}

func (k *pageRuleSet) form(key string) string {
	if k.ignoreCase {
		return pageRuleFold(key)
	}
	return key
}

func (k *pageRuleSet) find(key string) (int, bool) {
	if k == nil {
		return 0, false
	}
	position, ok := k.index[k.form(key)]
	return position, ok
}

func (k *pageRuleSet) has(key string) bool { _, ok := k.find(key); return ok }

func (k *pageRuleSet) len() int { return len(k.keys) }

// add returns the key's position and whether it is new.
func (k *pageRuleSet) add(key string) (int, bool) {
	if position, ok := k.find(key); ok {
		return position, false
	}
	if k.index == nil {
		k.index = map[string]int{}
	}
	k.index[k.form(key)] = len(k.keys)
	k.keys = append(k.keys, key)
	return len(k.keys) - 1, true
}

func newPageRuleSet(ignoreCase bool, keys ...string) *pageRuleSet {
	set := &pageRuleSet{ignoreCase: ignoreCase}
	for _, key := range keys {
		set.add(key)
	}
	return set
}

// pageRulePaths is the Dictionary<string, string>(OrdinalIgnoreCase) of attribute name -> modelConfig.path; no
// path in it is blank.
type pageRulePaths struct {
	pageRuleSet
	values []string
}

func newPageRulePaths() *pageRulePaths {
	return &pageRulePaths{pageRuleSet: pageRuleSet{ignoreCase: true}}
}

func (p *pageRulePaths) set(key, value string) {
	position, added := p.add(key)
	if added {
		p.values = append(p.values, value)
		return
	}
	p.values[position] = value
}

func (p *pageRulePaths) get(key string) (string, bool) {
	position, ok := p.find(key)
	if !ok {
		return "", false
	}
	return p.values[position], true
}

// ------------------------------------------------------------------------------------------------- text

// pageRuleBlank is string.IsNullOrWhiteSpace.
func pageRuleBlank(text string) bool { return strings.TrimSpace(text) == "" }

// pageRuleTruncate cuts a caller-supplied value to 60 UTF-16 units. A surrogate pair cut in half reaches the
// answer as U+FFFD, which is what .NET's JSON writer makes of a lone surrogate.
func pageRuleTruncate(value string) string {
	const limit = 60
	units := utf16.Encode([]rune(value))
	if len(units) <= limit {
		return value
	}
	return string(utf16.Decode(units[:limit])) + "…"
}

// pageRuleSanitize keeps a value from the body on one line and short: control characters become spaces.
func pageRuleSanitize(value string) string {
	return pageRuleTruncate(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, value))
}

// ----------------------------------------------------------------------------------------------- sections

const (
	pageRuleViewConfigDiff      = "SCHEMA_VIEW_CONFIG_DIFF"
	pageRuleDiff                = "SCHEMA_DIFF"
	pageRuleViewModelConfigDiff = "SCHEMA_VIEW_MODEL_CONFIG_DIFF"
	pageRuleViewModelConfig     = "SCHEMA_VIEW_MODEL_CONFIG"
	pageRuleModelConfigDiff     = "SCHEMA_MODEL_CONFIG_DIFF"
	pageRuleModelConfig         = "SCHEMA_MODEL_CONFIG"
	pageRuleValidators          = "SCHEMA_VALIDATORS"
	pageRuleConverters          = "SCHEMA_CONVERTERS"
	pageRuleHandlers            = "SCHEMA_HANDLERS"
	pageRuleDeps                = "SCHEMA_DEPS"
	pageRuleArguments           = "SCHEMA_ARGS"
)

// pageRuleSection is PageSchemaSectionReader.TryRead: what stands between the first pair of the first marker
// that has one.
func pageRuleSection(body string, markers ...string) (string, bool) {
	for _, marker := range markers {
		token := "/**" + marker + "*/"
		_, rest, _ := strings.Cut(body, token)
		if content, _, closed := strings.Cut(rest, token); closed {
			return content, true
		}
	}
	return "", false
}

// pageRuleSectionJSON parses a marker section leniently; nil when the section is absent or is not JSON.
func pageRuleSectionJSON(body string, markers ...string) *jdocElement {
	content, _ := pageRuleSection(body, markers...)
	root, _ := jdocParse(content, jdocLenient)
	return root
}

// pageRuleViewConfig is the web body's viewConfigDiff, which older pages keep under SCHEMA_DIFF.
func pageRuleViewConfig(body string) *jdocElement {
	return pageRuleSectionJSON(body, pageRuleViewConfigDiff, pageRuleDiff)
}

// ----------------------------------------------------------------------------------------------- elements

// pageRuleTyped is "TryGetProperty(name) and its ValueKind is kind"; nil when it is not. Like every reader
// below it throws, as JsonElement does, when the element is not an object.
func pageRuleTyped(element *jdocElement, name string, kind jdocKind) (*jdocElement, bool) {
	if value, _ := element.property(name); value.kind() == kind {
		return value, true
	}
	return nil, false
}

// pageRuleString is TryGetStringProperty: a string member that is not blank.
func pageRuleString(element *jdocElement, name string) (string, bool) {
	value, ok := pageRuleTyped(element, name, jdocString)
	if !ok || pageRuleBlank(value.text) {
		return "", false
	}
	return value.text, true
}

// pageRuleObject is TryGetObjectProperty, the one reader that takes any owner.
func pageRuleObject(owner *jdocElement, name string) (*jdocElement, bool) {
	if !owner.isObject() {
		return nil, false
	}
	return pageRuleTyped(owner, name, jdocObject)
}

// pageRuleIsOperation compares the entry's operation without regard to case.
func pageRuleIsOperation(entry *jdocElement, operation string) bool {
	value, ok := pageRuleTyped(entry, "operation", jdocString)
	return ok && pageRuleEqualFold(value.text, operation)
}

// pageRuleBinding is TryGetBindingAttribute: the attribute a field's control (or, without one, its value) is
// bound to.
func pageRuleBinding(values *jdocElement) (string, bool) {
	expression, ok := pageRuleString(values, "control")
	if !ok {
		expression, _ = pageRuleString(values, "value")
	}
	if !strings.HasPrefix(expression, "$") || expression == "$" {
		return "", false
	}
	return expression[1:], true
}

// pageRuleFieldTypes are the standard field components, whose binding and label the rules check.
var pageRuleFieldTypes = newPageRuleSet(true, "crt.Input", "crt.NumberInput", "crt.Checkbox", "crt.DateTimePicker",
	"crt.ComboBox", "crt.RichTextEditor", "crt.PhoneInput", "crt.EmailInput", "crt.WebInput", "crt.ColorPicker",
	"crt.ImageInput", "crt.FileInput", "crt.EncryptedInput", "crt.Slider")

func pageRuleFieldType(element *jdocElement) (string, bool) {
	componentType, _ := pageRuleString(element, "type")
	return componentType, pageRuleFieldTypes.has(componentType)
}

// pageRuleFieldName is GetFieldName: the operation's name, else the one inside its values.
func pageRuleFieldName(wrapper, values *jdocElement) string {
	if name, ok := pageRuleString(wrapper, "name"); ok {
		return name
	}
	name, _ := pageRuleString(values, "name")
	return name
}

// pageRuleField is a standard field found in the view config.
type pageRuleField struct {
	values  *jdocElement
	display string // its name, or the component type when it has none
	wrapped bool   // the field stands in the operation's "values"
}

// pageRuleResolveField is TryResolveFieldComponent: the field an operation carries in "values", else the
// element itself.
func pageRuleResolveField(element *jdocElement) (pageRuleField, bool) {
	field := pageRuleField{values: element}
	componentType, ok := "", false
	if values, has := pageRuleTyped(element, "values", jdocObject); has {
		if componentType, ok = pageRuleFieldType(values); ok {
			field.values, field.wrapped = values, true
		}
	}
	if !ok {
		if componentType, ok = pageRuleFieldType(element); !ok {
			return pageRuleField{}, false
		}
	}
	if field.display = pageRuleFieldName(element, field.values); field.display == "" {
		field.display = componentType
	}
	return field, true
}

// ------------------------------------------------------------------------------------ attribute containers

// pageRuleIsAttributesPath is ShouldScanAsAttributesContainer: an operation without a path, or with the path
// ["attributes"], whose values are attributes.
func pageRuleIsAttributesPath(operation *jdocElement) bool {
	path, ok := operation.property("path")
	if !ok {
		return true
	}
	return len(path.items) == 1 && path.items[0].isString() && pageRuleEqualFold(path.items[0].text, "attributes")
}

// pageRuleDiffAttributes is TryGetDiffAttributesContainer: the attributes a viewModelConfigDiff operation
// declares, and whether they land where the runtime reads them. Only a root-path operation nests them itself.
func pageRuleDiffAttributes(operation *jdocElement) (container *jdocElement, nested bool) {
	if !operation.isObject() || pageRuleIsOperation(operation, "remove") {
		return nil, false
	}
	values, ok := pageRuleTyped(operation, "values", jdocObject)
	if !ok {
		return nil, false
	}
	path, hasPath := operation.property("path")
	if path.isArray() && len(path.items) == 0 {
		return pageRuleObject(values, "attributes")
	}
	if pageRuleIsAttributesPath(operation) {
		return values, hasPath
	}
	return nil, false
}

// pageRuleAttributeMaps yields the attribute containers of the two view-model sections, in the order the
// callers read them: the full config first, then the diff. The full config's "attributes" may be of any kind.
func pageRuleAttributeMaps(body string) iter.Seq[*jdocElement] {
	return func(yield func(*jdocElement) bool) {
		if root := pageRuleSectionJSON(body, pageRuleViewModelConfig); root.isObject() {
			if attributes, ok := root.property("attributes"); ok && !yield(attributes) {
				return
			}
		}
		if root := pageRuleSectionJSON(body, pageRuleViewModelConfigDiff); root.isArray() {
			for _, operation := range root.items {
				if container, _ := pageRuleDiffAttributes(operation); container != nil && !yield(container) {
					return
				}
			}
		}
	}
}

// pageRuleCollectPaths is CollectNamedModelPaths: every member, at any depth, whose modelConfig.path is set.
func pageRuleCollectPaths(element *jdocElement, paths *pageRulePaths) {
	switch element.kind() {
	case jdocObject:
		for _, member := range element.members {
			if member.value.isObject() {
				if modelConfig, ok := member.value.property("modelConfig"); ok {
					if path, ok := pageRuleString(modelConfig, "path"); ok {
						paths.set(member.name, path)
					}
				}
			}
			pageRuleCollectPaths(member.value, paths)
		}
	case jdocArray:
		for _, item := range element.items {
			pageRuleCollectPaths(item, paths)
		}
	}
}

// pageRuleViewModelPaths is CollectViewModelPaths: attribute name -> model path of a web body.
func pageRuleViewModelPaths(body string) *pageRulePaths {
	paths := newPageRulePaths()
	for _, marker := range []string{pageRuleViewModelConfigDiff, pageRuleViewModelConfig} {
		pageRuleCollectPaths(pageRuleSectionJSON(body, marker), paths)
	}
	return paths
}

// pageRuleExpectedBinding is BuildExpectedBinding: the binding the designer generates for a model path.
func pageRuleExpectedBinding(modelPath string) string {
	if _, column, _ := strings.Cut(modelPath, "."); pageRuleEqualFold(column, "Name") {
		return "$Name"
	}
	return "$" + strings.ReplaceAll(modelPath, ".", "_")
}

// pageRuleSamePathAttributes is TryFindAlternativeAttributesForSamePath: the candidates that share the bound
// attribute's model path, as the message shows them; "" when there are none.
func pageRuleSamePathAttributes(attribute string, paths *pageRulePaths, candidates *pageRuleSet) string {
	path, ok := paths.get(attribute)
	if !ok {
		return ""
	}
	matches := []string{}
	for _, candidate := range candidates.keys {
		candidatePath, _ := paths.get(candidate)
		if !pageRuleEqualFold(candidate, attribute) && pageRuleEqualFold(candidatePath, path) {
			matches = append(matches, candidate)
		}
	}
	slices.SortStableFunc(matches, func(left, right string) int {
		return strings.Compare(pageRuleFold(left), pageRuleFold(right))
	})
	switch len(matches) {
	case 0:
		return ""
	case 1:
		return matches[0]
	}
	return "one of: " + strings.Join(matches, ", ")
}

// ------------------------------------------------------------------------------------------ marker rules

var (
	pageRuleRequiredMarkers = []string{pageRuleDeps, pageRuleArguments, pageRuleViewConfigDiff, pageRuleHandlers,
		pageRuleConverters, pageRuleValidators}
	pageRuleAlternateMarkers = [][2]string{{pageRuleViewModelConfigDiff, pageRuleViewModelConfig},
		{pageRuleModelConfigDiff, pageRuleModelConfig}}
	pageRuleRecognizedMarkers = []string{pageRuleViewConfigDiff, pageRuleViewModelConfigDiff, pageRuleModelConfigDiff,
		pageRuleHandlers, pageRuleConverters, pageRuleValidators, pageRuleViewModelConfig, pageRuleModelConfig}
	pageRuleJSONMarkers = []string{pageRuleViewConfigDiff, pageRuleDiff, pageRuleViewModelConfigDiff,
		pageRuleModelConfigDiff, pageRuleDeps, pageRuleViewModelConfig, pageRuleModelConfig}
)

const pageRuleNoBody = "JS body is null or empty."

func pageRuleHasSection(body, marker string) bool { _, ok := pageRuleSection(body, marker); return ok }

func pageRuleMarkerIntegrity(body string) (result pageRuleResult) {
	if body == "" {
		result.fail(pageRuleNoBody)
		return result
	}
	for _, marker := range pageRuleRequiredMarkers {
		if !pageRuleHasSection(body, marker) {
			result.fail(marker)
		}
	}
	for _, pair := range pageRuleAlternateMarkers {
		if !pageRuleHasSection(body, pair[0]) && !pageRuleHasSection(body, pair[1]) {
			result.fail(pair[0] + " or " + pair[1])
		}
	}
	return result
}

// pageRuleAppendFragmentIsRecognizable refuses an append body without a single section: every section would
// read as empty and the merge would drop the fragment while reporting success.
func pageRuleAppendFragmentIsRecognizable(body string) (result pageRuleResult) {
	if body == "" {
		result.fail(pageRuleNoBody)
		return result
	}
	if !slices.ContainsFunc(pageRuleRecognizedMarkers, func(marker string) bool { return pageRuleHasSection(body, marker) }) {
		result.fail("an append body is a FRAGMENT of a page body, not a bare list of operations, so it must carry at " +
			"least one section marker pair - for example " +
			"/**SCHEMA_VIEW_CONFIG_DIFF*/[ ... ]/**SCHEMA_VIEW_CONFIG_DIFF*/. Without one, every section reads " +
			"as empty and the merge would silently discard everything you sent. Recognized sections: " +
			strings.Join(pageRuleRecognizedMarkers, ", "))
	}
	return result
}

// pageRuleMarkerContent stops at the first section that is not JSON; the JavaScript sections are all checked.
func pageRuleMarkerContent(body string) (result pageRuleResult) {
	if body == "" {
		result.fail(pageRuleNoBody)
		return result
	}
	for _, marker := range pageRuleJSONMarkers {
		if content, ok := pageRuleSection(body, marker); ok {
			if _, err := jdocParse(content, jdocLenient); err != nil {
				result.fail("Invalid JSON in " + marker + ": " + err.Error())
				return result
			}
		}
	}
	for _, marker := range []string{pageRuleConverters, pageRuleValidators} {
		content, ok := pageRuleSection(body, marker)
		if !ok {
			continue
		}
		content = strings.TrimSpace(content)
		if !strings.HasPrefix(content, "{") || !strings.HasSuffix(content, "}") {
			result.fail("Invalid JavaScript object section in " + marker + ": section must remain an object literal.")
			continue
		}
		if syntax := pageRuleJsSyntax("const __clioSection = " + content + ";"); !syntax.valid() {
			result.fail("Invalid JavaScript object section in " + marker + ": " + strings.Join(syntax.Errors, "; "))
		}
	}
	result.merge(pageRuleHandlerStructure(body))
	return result
}

// pageRuleJsSyntax is ValidateJsSyntax: brackets, strings, templates and comments, not a parse.
func pageRuleJsSyntax(body string) (result pageRuleResult) {
	if body == "" {
		result.fail(pageRuleNoBody)
	} else if failure := pageValidateBracketSyntax(body); failure != "" {
		result.fail(failure)
	}
	return result
}

// ----------------------------------------------------------------------------------------------- patterns

// .NET's \s, \d and \w know Unicode; Go's do not. These are the classes to write inside a Go pattern.
const (
	pageRuleSpaces = `[\s\v\x{85}\p{Z}]`
	pageRuleDigits = `\p{Nd}`
)

// pageRulePrefixedName is VendorPrefixedNamePattern. .NET's $ also matches before a final line feed.
var pageRulePrefixedName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\.[A-Za-z_][A-Za-z0-9_]*\n?$`)
