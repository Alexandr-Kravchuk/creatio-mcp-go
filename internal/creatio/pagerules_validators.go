package creatio

import (
	"cmp"
	"iter"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/dlclark/regexp2"
)

// The rules about field validators and converters: where a validator is bound, what it is given, and the shape
// of the functions in SCHEMA_VALIDATORS and SCHEMA_CONVERTERS.

// ------------------------------------------------------------------------------------- validator bindings

// pageRuleBoundValidators yields the attributes whose "validators" is an object. An attribute that is no
// object itself makes clio throw, as reading a member of it does here.
func pageRuleBoundValidators(attributes *jdocElement) iter.Seq2[string, *jdocElement] {
	return func(yield func(string, *jdocElement) bool) {
		for _, attribute := range attributes.members {
			if validators, ok := pageRuleTyped(attribute.value, "validators", jdocObject); ok && !yield(attribute.name, validators) {
				return
			}
		}
	}
}

// pageRuleValidatorControlBindings: a validator fires only for a control bound to the attribute that declares
// it, not to another attribute of the same column.
func pageRuleValidatorControlBindings(body string) (result pageRuleResult) {
	validated := newPageRuleSet(true)
	for attributes := range pageRuleAttributeMaps(body) {
		for name, validators := range pageRuleBoundValidators(attributes) {
			if len(validators.members) > 0 {
				validated.add(name)
			}
		}
	}
	if validated.len() == 0 {
		return result
	}
	paths := pageRuleViewModelPaths(body)
	pageRuleWalkValidatedControls(pageRuleViewConfig(body), validated, paths, &result)
	return result
}

// pageRuleWalkValidatedControls is CheckValidatorControlBindings: nothing inside "values" is walked.
func pageRuleWalkValidatedControls(element *jdocElement, validated *pageRuleSet, paths *pageRulePaths, result *pageRuleResult) {
	switch element.kind() {
	case jdocArray:
		for _, item := range element.items {
			pageRuleWalkValidatedControls(item, validated, paths, result)
		}
	case jdocObject:
		target := element
		if values, ok := pageRuleTyped(element, "values", jdocObject); ok {
			target = values
		}
		if attribute, ok := pageRuleBinding(target); ok {
			name, named := pageRuleString(element, "name")
			if !named {
				name = attribute
			}
			if failure := pageRuleValidatedElsewhere(name, attribute, validated, paths); failure != "" {
				result.fail(failure)
			}
		}
		for _, member := range element.members {
			if member.name != "values" {
				pageRuleWalkValidatedControls(member.value, validated, paths, result)
			}
		}
	}
}

func pageRuleValidatedElsewhere(name, attribute string, validated *pageRuleSet, paths *pageRulePaths) string {
	if paths.has(attribute) {
		other := pageRuleSamePathAttributes(attribute, paths, validated)
		if other == "" {
			return ""
		}
		return "Control '" + name + "' binds to '$" + attribute + "' but validators are declared on attribute '" + other + "'. " +
			"Bind the control to '$" + other + "' or move the validators to '" + attribute + "' so the control and validators use the same declared view-model attribute."
	}
	for index, declared := range paths.keys {
		if !pageRuleEqualFold("$"+attribute, pageRuleExpectedBinding(paths.values[index])) {
			continue
		}
		if !validated.has(declared) {
			return ""
		}
		return "Control '" + name + "' binds to '$" + attribute + "' but attribute '" + declared + "' has validators. " +
			"Validators only fire on view-model attribute bindings — use '$" + declared + "' instead of '$" + attribute + "'."
	}
	return ""
}

// pageRuleValidatorBindingPlacement refuses "validators" on a field of the view config.
func pageRuleValidatorBindingPlacement(body string) (result pageRuleResult) {
	pageRuleWalkInlineValidators(pageRuleViewConfig(body), true, &result)
	return result
}

func pageRuleWalkInlineValidators(element *jdocElement, checkSelf bool, result *pageRuleResult) {
	switch element.kind() {
	case jdocArray:
		for _, item := range element.items {
			pageRuleWalkInlineValidators(item, true, result)
		}
	case jdocObject:
		var field pageRuleField
		if checkSelf {
			field, _ = pageRuleResolveField(element)
		}
		if field.values != nil {
			if _, inline := field.values.property("validators"); inline {
				hint := "Declare validators on the bound attribute in viewModelConfig/viewModelConfigDiff, not on the UI element."
				if attribute, ok := pageRuleBinding(field.values); ok {
					hint = "Declare validators on attribute '" + attribute + "' in viewModelConfig/viewModelConfigDiff and keep the control bound to '$" + attribute + "'."
				}
				result.fail("Control '" + field.display + "' declares 'validators' inside viewConfigDiff. Validators must be declared on the " +
					"view-model attribute in viewModelConfig/viewModelConfigDiff, not on the UI element. " + hint)
			}
		}
		for _, member := range element.members {
			pageRuleWalkInlineValidators(member.value, !(field.wrapped && member.name == "values"), result)
		}
	}
}

// pageRuleValidatorBindingShape checks that "validators" is a map of objects, each with a type.
func pageRuleValidatorBindingShape(body string) (result pageRuleResult) {
	for attributes := range pageRuleAttributeMaps(body) {
		for _, attribute := range attributes.members {
			if !attribute.value.isObject() {
				continue
			}
			validators, ok := attribute.value.property("validators")
			if !ok {
				continue
			}
			if !validators.isObject() {
				result.fail("Attribute '" + attribute.name + "' has 'validators' declared as " + pageRuleKindInWords(validators.kind()) +
					"; declare it as an object map keyed by validator name, e.g. \"validators\": { \"required\": { \"type\": \"usr.NotEmpty\" } }.")
				continue
			}
			for _, entry := range validators.members {
				if !entry.value.isObject() {
					result.fail("Attribute '" + attribute.name + "' validator '" + entry.name + "' is declared as " + pageRuleKindInWords(entry.value.kind()) +
						"; each named validator entry must be an object such as { \"type\": \"usr.NotEmpty\" }.")
				} else if _, typed := pageRuleString(entry.value, "type"); !typed {
					result.fail("Attribute '" + attribute.name + "' validator '" + entry.name + "' is missing a non-empty string 'type' property; " +
						"declare it as { \"type\": \"<ValidatorType>\" } pointing at a SCHEMA_VALIDATORS entry.")
				}
			}
		}
	}
	return result
}

func pageRuleKindInWords(kind jdocKind) string {
	switch kind {
	case jdocArray:
		return "an array"
	case jdocString:
		return "a string"
	case jdocNumber:
		return "a number"
	case jdocTrue, jdocFalse:
		return "a boolean"
	case jdocNull:
		return "null"
	}
	return "a non-object value"
}

// pageRuleValidatorParamResourceBindings: validator params are not reactive, so they take the macro form.
func pageRuleValidatorParamResourceBindings(body string) (result pageRuleResult) {
	for attributes := range pageRuleAttributeMaps(body) {
		for attribute, validators := range pageRuleBoundValidators(attributes) {
			for _, validator := range validators.members {
				params, ok := pageRuleTyped(validator.value, "params", jdocObject)
				if !ok {
					continue
				}
				for _, param := range params.members {
					if !param.value.isString() || !pageRulePrefixFold(param.value.text, pageRuleResourcePrefix) {
						continue
					}
					value := param.value.text
					result.fail("Validator '" + validator.name + "' param '" + param.name + "' on attribute '" + attribute + "' " +
						"uses reactive binding '" + value + "'. Validator params are not processed by the reactive engine — " +
						"use '#ResourceString(" + value[len(pageRuleResourcePrefix):] + ")#' instead.")
				}
			}
		}
	}
	return result
}

// ------------------------------------------------------------------------------------- validator contracts

// pageRuleContract is a validator type and the params it takes.
type pageRuleContract struct {
	validator string
	params    *pageRuleSet
}

// pageRuleContracts is BuildValidatorParameterContracts: the platform's validators and the ones the page
// declares, by the folded type name. A page can redefine a platform type.
func pageRuleContracts(validators string) map[string]*pageRuleSet {
	contracts := map[string]*pageRuleSet{}
	for validator, params := range map[string][]string{"crt.Required": nil, "crt.EmptyOrWhiteSpace": nil, "crt.MinLength": {"minLength"},
		"crt.MaxLength": {"maxLength"}, "crt.Min": {"min"}, "crt.Max": {"max"}} {
		contracts[pageRuleFold(validator)] = newPageRuleSet(true, params...)
	}
	for _, contract := range pageRuleCustomContracts(validators) {
		contracts[pageRuleFold(contract.validator)] = contract.params
	}
	return contracts
}

func pageRuleStandardValidatorUsage(body string) (result pageRuleResult) {
	section, _ := pageRuleSection(body, pageRuleValidators)
	contracts := pageRuleContracts(section)
	for attributes := range pageRuleAttributeMaps(body) {
		for attribute, validators := range pageRuleBoundValidators(attributes) {
			for _, validator := range validators.members {
				if failure := pageRuleContractFailure(attribute, validator.value, contracts); failure != "" {
					result.fail(failure)
				}
			}
		}
	}
	for _, contract := range pageRuleCustomContracts(section) {
		if strings.Contains(pageRuleFold(contract.validator), "MAXLENGTH") {
			result.fail("Custom validator '" + contract.validator + "' re-implements the built-in 'crt.MaxLength'. " +
				"Replace it with a 'crt.MaxLength' binding in viewModelConfig/viewModelConfigDiff: " +
				"{\"type\": \"crt.MaxLength\", \"params\": {\"maxLength\": <N>}}. " + pageRuleValidatorShapeDoc)
		}
	}
	return result
}

const pageRuleValidatorShapeDoc = "Read docs://mcp/guides/page-schema-validators for the canonical validator shape."

// pageRuleContractFailure compares one validator binding with the contract of its type. Every platform
// validator also takes "message".
func pageRuleContractFailure(attribute string, validator *jdocElement, contracts map[string]*pageRuleSet) string {
	if !validator.isObject() {
		return ""
	}
	validatorType, _ := pageRuleString(validator, "type")
	allowed := contracts[pageRuleFold(validatorType)]
	if allowed == nil {
		return ""
	}
	subject, expected := "Validator '"+validatorType+"' on attribute '"+attribute+"' ", "["+strings.Join(allowed.keys, ", ")+"]"
	params, ok := pageRuleTyped(validator, "params", jdocObject)
	if !ok {
		if allowed.len() == 0 {
			return ""
		}
		return subject + "must declare params object with " + expected + "."
	}
	standard := pageRulePrefixFold(validatorType, "crt.")
	unknown := []string{}
	for _, param := range params.members {
		if !allowed.has(param.name) && !(standard && pageRuleEqualFold(param.name, "message")) {
			unknown = append(unknown, param.name)
		}
	}
	switch {
	case len(unknown) > 0:
		return subject + "uses unsupported params [" + strings.Join(unknown, ", ") + "]. Allowed params: " + expected + "."
	case allowed.len() > 0 && len(params.members) == 0:
		return subject + "must use params " + expected + "."
	}
	return ""
}

// ------------------------------------------------------------------------------------ validator references

// pageRuleReferenceCheck is the state of ValidateCustomValidatorReferences.
type pageRuleReferenceCheck struct {
	declared, reported *pageRuleSet
	result             pageRuleResult
}

// pageRuleCustomValidatorReferences: a custom validator type an attribute uses must be declared on the page.
// The targeted operations of the diff (a path into one attribute) are read after the attribute containers.
func pageRuleCustomValidatorReferences(body string) pageRuleResult {
	section, _ := pageRuleSection(body, pageRuleValidators)
	check := pageRuleReferenceCheck{declared: newPageRuleSet(false), reported: newPageRuleSet(false)}
	for _, entry := range pageRuleObjectEntries(section) {
		check.declared.add(entry.key)
	}
	for attributes := range pageRuleAttributeMaps(body) {
		for attribute, validators := range pageRuleBoundValidators(attributes) {
			check.all(attribute, validators)
		}
	}
	if diff := pageRuleSectionJSON(body, pageRuleViewModelConfigDiff); diff.isArray() {
		for _, operation := range diff.items {
			check.targeted(operation)
		}
	}
	return check.result
}

func (c *pageRuleReferenceCheck) all(attribute string, validators *jdocElement) {
	for _, validator := range validators.members {
		c.one(attribute, validator.value)
	}
}

func (c *pageRuleReferenceCheck) one(attribute string, validator *jdocElement) {
	validatorType, ok := pageRuleString(validator, "type")
	if !ok || pageRulePrefixFold(validatorType, "crt.") || c.declared.has(validatorType) {
		return
	}
	if _, added := c.reported.add(attribute + "\x00" + validatorType); added {
		c.result.fail("Attribute '" + attribute + "' references custom validator type '" + validatorType + "', " +
			"but the final page body does not declare that key in SCHEMA_VALIDATORS.")
	}
}

// targeted reads an operation whose path leads to an attribute, to its validators or to one validator.
func (c *pageRuleReferenceCheck) targeted(operation *jdocElement) {
	if !operation.isObject() || pageRuleIsOperation(operation, "remove") {
		return
	}
	path, ok := pageRuleTyped(operation, "path", jdocArray)
	if !ok || len(path.items) < 2 || len(path.items) > 4 || !path.items[0].isString() ||
		!pageRuleEqualFold(path.items[0].text, "attributes") || !path.items[1].isString() {
		return
	}
	values, ok := pageRuleTyped(operation, "values", jdocObject)
	if !ok {
		return
	}
	attribute := path.items[1].text
	if len(path.items) == 2 {
		if validators, ok := pageRuleTyped(values, "validators", jdocObject); ok {
			c.all(attribute, validators)
		}
		return
	}
	if !path.items[2].isString() || !pageRuleEqualFold(path.items[2].text, "validators") {
		return
	}
	if len(path.items) == 3 {
		c.all(attribute, values)
	} else if path.items[3].isString() {
		c.one(attribute, values)
	}
}

// -------------------------------------------------------------------------------------- custom validators

var (
	pageRuleCustomValidatorPattern = regexp.MustCompile(`"(usr\.[^"]+)"` + pageRuleSpaces + `*:` + pageRuleSpaces + `*\{`)
	pageRuleParamsPattern          = regexp.MustCompile(`(?s)(?:"params"|params)` + pageRuleSpaces + `*:` + pageRuleSpaces + `*\[(.*?)\]`)
	pageRuleParamNamePattern       = regexp.MustCompile(`(?:"name"|name)` + pageRuleSpaces + `*:` + pageRuleSpaces + `*"([^"]+)"`)
	pageRuleReturnsFunctionPattern = regexp2.MustCompile(
		`return\s+(?:async\s+)?function\b|return\s+(?:async\s+)?\([^)]*\)\s*=>|return\s+(?:async\s+)?[A-Za-z_$][\w$]*\s*=>`, regexp2.None)
)

// pageRuleCustomContracts is ExtractCustomValidatorContracts: every "usr.X": {...} in the section, wherever it
// stands, with the names in its params array.
func pageRuleCustomContracts(section string) []pageRuleContract {
	contracts := []pageRuleContract{}
	seen := newPageRuleSet(true)
	for _, match := range pageRuleCustomValidatorPattern.FindAllStringSubmatch(section, -1) {
		if _, added := seen.add(match[1]); !added {
			continue
		}
		entry := pageRuleValidatorEntry(section, match[1])
		if entry == "" {
			continue
		}
		params := newPageRuleSet(true)
		if declared := pageRuleParamsPattern.FindStringSubmatch(entry); declared != nil {
			for _, name := range pageRuleParamNamePattern.FindAllStringSubmatch(declared[1], -1) {
				if !pageRuleBlank(name[1]) {
					params.add(name[1])
				}
			}
		}
		contracts = append(contracts, pageRuleContract{match[1], params})
	}
	return contracts
}

// pageRuleValidatorEntry is ExtractValidatorBody: the text from the first occurrence of the quoted type to
// the brace that closes its object. Strings are skipped, comments are not.
func pageRuleValidatorEntry(section, validator string) string {
	start := strings.Index(section, `"`+validator+`"`)
	if start < 0 {
		return ""
	}
	after := start + len(validator) + 2
	brace := strings.IndexByte(section[after:], '{')
	if brace < 0 {
		return ""
	}
	depth := 0
	for index := after + brace; index < len(section); index++ {
		switch char := section[index]; {
		case pageRuleIsQuote(char):
			index = pageRuleSkipString(section, index) - 1
		case char == '{':
			depth++
		case char == '}':
			if depth--; depth == 0 {
				return section[start : index+1]
			}
		}
	}
	return ""
}

func pageRuleCustomValidatorParamCompleteness(body string) (result pageRuleResult) {
	section, _ := pageRuleSection(body, pageRuleValidators)
	for _, contract := range pageRuleCustomContracts(section) {
		if failure := pageRuleParamFailure(pageRuleValidatorEntry(section, contract.validator), contract); failure != "" {
			result.fail(failure)
		}
	}
	return result
}

// pageRuleParamFailure: the error a validator returns must be an object whose members all come from params,
// with "message" among them. clio's text for a missing message doubles the braces; that is kept.
func pageRuleParamFailure(entry string, contract pageRuleContract) string {
	validator, key := contract.validator, `"`+regexp.QuoteMeta(contract.validator)+`"`+pageRuleSpaces+`*:`+pageRuleSpaces+`*`
	primitive := regexp.MustCompile(`\{` + pageRuleSpaces + `*` + key + `(?:true|false|` + pageRuleDigits + `[` + pageRuleDigits + `.]*|"[^"]*")` + pageRuleSpaces + `*\}`)
	if primitive.MatchString(entry) {
		return "Validator '" + validator + "' returns a primitive error value instead of an error object. " +
			"Replace with { \"" + validator + "\": { message: config.message } }, " +
			"add {\"name\": \"message\"} to params, and use \"#ResourceString(KeyName)#\" for the message binding in viewModelConfig. " +
			pageRuleValidatorShapeDoc
	}
	if !contract.params.has("message") {
		return "Validator '" + validator + "' does not declare a 'message' param. " +
			"Every custom validator must include {{\"name\": \"message\"}} in its params array so the error message is visible to the user. " +
			"Pass the value via config.message and use \"#ResourceString(KeyName)#\" for the message binding in viewModelConfig. " +
			pageRuleValidatorShapeDoc
	}
	returned := regexp.MustCompile(`return` + pageRuleSpaces + `*\{` + pageRuleSpaces + `*` + key + `\{`).FindStringIndex(entry)
	if returned == nil {
		return ""
	}
	object, _, _ := pageRuleBalancedObject(entry, returned[1]-1)
	undeclared := slices.DeleteFunc(pageRuleMemberNames(object), contract.params.has)
	if len(undeclared) == 0 {
		return ""
	}
	slices.SortStableFunc(undeclared, pageRuleCompareCulture)
	return "Validator '" + validator + "' returns error properties [" + strings.Join(undeclared, ", ") + "] " +
		"that are not declared in its params array. " +
		"Add {name: \"" + undeclared[0] + "\"} (and any others) to params and pass the value via config." + undeclared[0] + ". " +
		pageRuleValidatorShapeDoc
}

// pageRuleMemberNames is ExtractTopLevelObjectPropertyNames. Strings are skipped, comments are not. A quoted
// key counts only when a colon follows it.
func pageRuleMemberNames(object string) []string {
	names := newPageRuleSet(true)
	depth := 0
	for index := 0; index < len(object); {
		char := object[index]
		if depth == 1 {
			if name, after, ok := pageRuleMemberName(object, index); ok {
				names.add(name)
				index = after
				continue
			}
		}
		switch {
		case pageRuleIsQuote(char):
			index = pageRuleSkipString(object, index)
			continue
		case char == '{':
			depth++
		case char == '}':
			depth--
		}
		index++
	}
	return slices.Clone(names.keys)
}

// pageRuleMemberName reads `name:` or `"name":` at index and returns the index after the colon.
func pageRuleMemberName(text string, index int) (name string, after int, ok bool) {
	if pageRuleIsQuote(text[index]) {
		return pageRuleQuotedMemberName(text, index)
	}
	if !pageRuleIdentifierAt(text, index) {
		return "", index, false
	}
	end := pageRuleIdentifierEnd(text, index)
	colon := pageRuleSkipSpace(text, end)
	return text[index:end], colon + 1, pageRuleIs(text, colon, ':')
}

// pageRuleQuotedMemberName is TryReadQuotedPropertyName.
func pageRuleQuotedMemberName(text string, index int) (name string, after int, ok bool) {
	end, _ := pageRuleQuoteEnd(text, index)
	colon := pageRuleSkipSpace(text, end+1)
	name = text[index+1 : end]
	return name, colon + 1, pageRuleIs(text, colon, ':') && !pageRuleBlank(name)
}

// pageRuleCompareCulture orders names as .NET's default, culture-sensitive comparer does: white space, then
// punctuation, digits and letters without regard to case (names that differ only in case are one name here).
// It is exact for ASCII. Other letters follow by code point, so é comes after z where clio puts it after e.
func pageRuleCompareCulture(left, right string) int {
	const punctuation = "_-,;:!?.'\"()[]{}@*/\\&#%`^+<=>|~$"
	rank := func(r rune) int {
		if unicode.IsSpace(r) {
			return 0
		}
		if position := strings.IndexRune(punctuation, r); position >= 0 {
			return 1 + position
		}
		return 1000 + int(unicode.ToLower(r))
	}
	return slices.CompareFunc([]rune(left), []rune(right), func(a, b rune) int { return cmp.Compare(rank(a), rank(b)) })
}

// ------------------------------------------------------------------------------------- function shapes

const pageRuleFactoryHint = "Call get-guidance with name 'page-schema-validators' for the canonical factory shape."

// pageRuleOwnFunctions yields the usable entries of a function section: clio leaves names without a prefix to
// the declaration rules, and "crt." names belong to the platform.
func pageRuleOwnFunctions(body, marker string) iter.Seq2[string, pageRuleObjectEntry] {
	return func(yield func(string, pageRuleObjectEntry) bool) {
		section, _ := pageRuleSection(body, marker)
		section = strings.TrimSpace(section)
		for _, entry := range pageRuleObjectEntries(section) {
			if strings.Contains(entry.key, ".") && !pageRulePrefixFold(entry.key, "crt.") && !yield(section, entry) {
				return
			}
		}
	}
}

func pageRuleConverterFunctionShape(body string) (result pageRuleResult) {
	for _, entry := range pageRuleOwnFunctions(body, pageRuleConverters) {
		if !pageRuleIsCallable(entry.value) {
			result.fail("Converter '" + entry.key + "' must be a function value but the assigned expression is not callable. " +
				"Each entry in SCHEMA_CONVERTERS must be a function expression that takes the bound attribute value and returns the transformed display value. " +
				"Call get-guidance with name 'page-schema-converters' for the canonical converter shape.")
		}
	}
	return result
}

func pageRuleCustomValidatorFactoryShape(body string) (result pageRuleResult) {
	for section, entry := range pageRuleOwnFunctions(body, pageRuleValidators) {
		if failure := pageRuleFactoryFailure(pageRuleValidatorEntry(section, entry.key), entry.key); failure != "" {
			result.fail(failure)
		}
	}
	return result
}

// pageRuleMisleadingKeys are names authors give the validator function; the platform reads only "validator".
var pageRuleMisleadingKeys = []string{"validate", "validateFn", "validation", "validatorFn", "fn", "check", "rule", "test", "isValid"}

// pageRuleFactoryFailure is ValidateSingleCustomValidatorShape: "validator" must be a function that returns the
// function that checks the control.
func pageRuleFactoryFailure(entry, validator string) string {
	brace := strings.IndexByte(entry, '{')
	if brace < 0 {
		return ""
	}
	subject := "Validator '" + validator + "' "
	members := pageRuleObjectEntries(entry[brace:])
	find := func(match func(string) bool) int {
		return slices.IndexFunc(members, func(member pageRuleObjectEntry) bool { return match(member.key) })
	}
	position := find(func(key string) bool { return key == "validator" })
	if position < 0 {
		if alias := find(func(key string) bool { return slices.Contains(pageRuleMisleadingKeys, key) }); alias >= 0 {
			key := members[alias].key
			return subject + "uses key '" + key + "' instead of 'validator'. " +
				"The Creatio runtime looks up the 'validator' key on each entry in SCHEMA_VALIDATORS and ignores any other key, so this validator never executes. " +
				"Rename '" + key + "' to 'validator' and structure its value as a factory: an outer function that returns the inner validator function. " + pageRuleFactoryHint
		}
		return subject + "is missing the required 'validator' key. " +
			"Each entry in SCHEMA_VALIDATORS must declare 'validator' as a factory function that returns the inner validator. " + pageRuleFactoryHint
	}
	expression := members[position].value
	switch {
	case pageRuleBlank(expression):
		return subject + "has a 'validator' key, but its value could not be parsed as a JavaScript expression. " + pageRuleFactoryHint
	case !pageRuleIsCallable(expression):
		return subject + "has a 'validator' key whose value is not a function. " +
			"It must be a factory function — an outer function that returns an inner validator function. " + pageRuleFactoryHint
	case !pageRuleIsFactory(expression):
		return subject + "uses a flat 'validator' function instead of the required factory shape. " +
			"The outer function must return another function (the actual validator that receives a control). " +
			"Wrap the existing logic so the outer function takes only the config parameter and returns an inner function that performs the check via control.value. " + pageRuleFactoryHint
	}
	return ""
}

// pageRuleIsFactory is LooksLikeFactoryShape for a callable expression: a function body that returns a function,
// or an arrow whose result is one.
func pageRuleIsFactory(expression string) bool {
	returnsFunction := func(code string) bool {
		found, _ := pageRuleReturnsFunctionPattern.MatchString(pageRuleStripped(code))
		return found
	}
	trimmed := pageRuleTrimAsync(expression)
	if strings.HasPrefix(trimmed, "function") || pageRuleIsMethodValue(trimmed) {
		return returnsFunction(trimmed)
	}
	code := strings.TrimSpace(trimmed[pageRuleTopLevelArrow(trimmed)+2:])
	if strings.HasPrefix(code, "{") {
		return returnsFunction(code)
	}
	code = pageRuleTrimAsync(code)
	return strings.HasPrefix(code, "function") || pageRuleTopLevelArrow(code) >= 0
}

// -------------------------------------------------------------------------------------- declared names

func pageRuleConverterDeclarations(body string) pageRuleResult {
	return pageRulePrefixedDeclarations(body, pageRuleConverters, "Converter", "page-schema-converters")
}

func pageRuleValidatorDeclarations(body string) pageRuleResult {
	return pageRulePrefixedDeclarations(body, pageRuleValidators, "Validator", "page-schema-validators")
}

// pageRulePrefixedDeclarations: the platform refuses to register a type whose name is not "Vendor.Name".
func pageRulePrefixedDeclarations(body, marker, element, guidance string) (result pageRuleResult) {
	section, _ := pageRuleSection(body, marker)
	for _, entry := range pageRuleObjectEntries(strings.TrimSpace(section)) {
		if key := entry.key; !pageRulePrefixedName.MatchString(key) {
			result.fail(element + " '" + key + "' in " + marker + " does not follow the required 'VendorPrefix." + element + "Name' format. " +
				"Rename it to '<vendor>." + key + "' (for example 'usr." + key + "') — a malformed key causes a Creatio runtime error: " +
				"\"Error when register " + key + ". Type property should have format \\\"VendorPrefix." + element + "TypeName\\\"\". " +
				"Call get-guidance with name '" + guidance + "' for the correct format.")
		}
	}
	return result
}
