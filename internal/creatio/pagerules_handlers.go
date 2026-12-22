package creatio

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/dlclark/regexp2"
)

// SchemaHandlerValidationService: the shape of each entry of SCHEMA_HANDLERS and the runtime APIs that do not
// exist. Its scanners step over comments and white space, and over regular expressions where noted.

const pageRuleHandlerHint = "Read get-guidance with name `page-schema-handlers` and reuse the canonical clio handler examples before rewriting this handler."

// pageRuleForbiddenAPI is one API of other platforms or of older versions; only the first match is reported.
type pageRuleForbiddenAPI struct {
	pattern *regexp2.Regexp
	message string
}

var pageRuleForbiddenAPIs = []pageRuleForbiddenAPI{
	{regexp2.MustCompile(`\brequest\s*\.\s*viewModel\b`, regexp2.None),
		"Do not use request.viewModel in SCHEMA_HANDLERS. " + pageRuleHandlerHint + " Use request.value for the triggering attribute and request.$context / await request.$context.set(...) for page-state reads and writes."},
	{regexp2.MustCompile(`\brequest\s*\.\s*\$context\s*\.\s*get\s*\(`, regexp2.None),
		"Do not use request.$context.get(...) in SCHEMA_HANDLERS. " + pageRuleHandlerHint + " Read page attributes through await request.$context[\"Attr\"]."},
	{regexp2.MustCompile(`\brequest\s*\.\s*sender\b`, regexp2.None),
		"Do not use request.sender in SCHEMA_HANDLERS. " + pageRuleHandlerHint + " Use the documented request runtime fields and request.$context instead."},
	{regexp2.MustCompile(`\.\s*\$get\s*\(`, regexp2.None),
		"Do not use .$get(...) in SCHEMA_HANDLERS. " + pageRuleHandlerHint + " Read page attributes through await request.$context[\"Attr\"]."},
	{regexp2.MustCompile(`\.\s*\$set\s*\(`, regexp2.None),
		"Do not use .$set(...) in SCHEMA_HANDLERS. " + pageRuleHandlerHint + " Write page attributes through await request.$context.set(\"Attr\", value)."},
}

func pageRuleHandlerStructure(body string) (result pageRuleResult) {
	section, ok := pageRuleSection(body, pageRuleHandlers)
	if !ok {
		return result
	}
	section = strings.TrimSpace(section)
	if !strings.HasPrefix(section, "[") || !strings.HasSuffix(section, "]") {
		result.fail("Invalid handler section in SCHEMA_HANDLERS: section must remain an array literal.")
		return result
	}
	if syntax := pageRuleJsSyntax("const __clioHandlers = " + section + ";"); !syntax.valid() {
		result.fail("Invalid handler section in SCHEMA_HANDLERS: " + strings.Join(syntax.Errors, "; "))
		return result
	}
	index := 1
	for entry := 0; ; entry++ {
		index = pageRuleNextEntry(section, index)
		if index >= len(section) || section[index] == ']' {
			return result
		}
		subject := "Handler entry at index " + strconv.Itoa(entry) + " in SCHEMA_HANDLERS "
		if section[index] != '{' {
			result.fail(subject + "must be an object literal.")
			return result
		}
		handler, next, ok := pageRuleBalancedObject(section, index)
		if !ok {
			result.fail(subject + "contains unbalanced JavaScript object syntax.")
			return result
		}
		if failure := pageRuleHandlerFailure(handler); failure != "" {
			result.fail(subject + failure)
		}
		index = next
	}
}

// pageRuleNextEntry skips white space, commas and comments.
func pageRuleNextEntry(text string, index int) int {
	for {
		after := pageRuleSkipTrivia(text, index)
		if pageRuleIs(text, after, ',') {
			after++
		}
		if after == index {
			return index
		}
		index = after
	}
}

func pageRuleHandlerFailure(handler string) string {
	request, _ := pageRuleStringLiteral(pageRuleHandlerMember(handler, "request"))
	if pageRuleBlank(request) {
		return "must declare a string 'request' property."
	}
	if !pageRulePrefixedName.MatchString(request) {
		return "declares 'request: \"" + request + "\"' which does not follow the required 'VendorPrefix.HandlerName' format. " +
			"Rename it to '<vendor>." + request + "' (for example 'usr." + request + "') — a malformed request type causes a Creatio runtime error: " +
			"\"Error when register " + request + ". Type property should have format \\\"VendorPrefix.HandlerTypeName\\\"\". " +
			"Call get-guidance with name 'page-schema-handlers' for the correct format."
	}
	expression := pageRuleHandlerMember(handler, "handler")
	if !pageRuleIsHandlerFunction(expression) {
		return "must declare a callable 'handler' property."
	}
	if message := pageRuleForbiddenHandlerAPI(expression); message != "" {
		return "uses an unsupported handler API. " + message
	}
	return ""
}

// pageRuleForbiddenHandlerAPI scans the code of a handler without its strings, comments and patterns.
func pageRuleForbiddenHandlerAPI(expression string) string {
	var code strings.Builder
	for index := 0; index < len(expression); {
		if after := pageRuleSkipNonCode(expression, index); after != index {
			code.WriteByte(' ')
			index = after
			continue
		}
		code.WriteByte(expression[index])
		index++
	}
	for _, forbidden := range pageRuleForbiddenAPIs {
		if found, _ := forbidden.pattern.MatchString(code.String()); found {
			return forbidden.message
		}
	}
	return ""
}

// pageRuleHandlerMember is TryGetTopLevelPropertyValueExpression: the expression of a member of a handler
// object, "" when there is none. The value of a method starts at its name (or at "async"), of a quoted method
// at its parameters.
func pageRuleHandlerMember(object, name string) string {
	depth := 0
	for index := 0; index < len(object); {
		if after := pageRuleSkipTrivia(object, index); after != index {
			index = after
			continue
		}
		if depth == 1 {
			if key, value, ok := pageRuleHandlerKey(object, index); ok && key == name {
				return pageRuleHandlerValue(object, value)
			}
		}
		switch char := object[index]; {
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
	return ""
}

// pageRuleHandlerKey is TryReadPropertyName: the member's name at index and where its value starts.
func pageRuleHandlerKey(text string, index int) (key string, value int, ok bool) {
	if pageRuleIsQuote(text[index]) {
		end, _ := pageRuleQuoteEnd(text, index)
		if parameters := pageRuleSkipSpace(text, end+1); pageRuleIsMethodTail(text, parameters) {
			return text[index+1 : end], parameters, true
		}
		return pageRuleQuotedMemberName(text, index)
	}
	if name, ok := pageRuleMethodName(text, index); ok {
		return name, index, true
	}
	return pageRuleMemberName(text, index)
}

// pageRuleMethodName is TryReadMethodShorthandHeader: `name(...) {` or `async name(...) {` at index.
func pageRuleMethodName(text string, index int) (string, bool) {
	end := pageRuleIdentifierEnd(text, index)
	name, next := text[index:end], pageRuleSkipSpace(text, end)
	if name == "async" {
		end = pageRuleIdentifierEnd(text, next)
		name, next = text[next:end], pageRuleSkipSpace(text, end)
	}
	return name, pageRuleIsMethodTail(text, next)
}

// pageRuleIsMethodTail is TryReadMethodShorthandContinuation: a balanced parameter list and a brace behind it.
func pageRuleIsMethodTail(text string, index int) bool {
	if !pageRuleIs(text, index, '(') {
		return false
	}
	var nesting pageRuleNesting
	for index < len(text) {
		if after := pageRuleSkipNonCode(text, index); after != index {
			index = after
			continue
		}
		nesting.track(text[index])
		index++
		if text[index-1] == ')' && nesting.top() {
			return pageRuleIs(text, pageRuleSkipSpace(text, index), '{')
		}
	}
	return false
}

// pageRuleHandlerValue is TryReadTopLevelValueExpression: up to the comma or brace that ends the member. A
// quote or a slash inside a regular expression is read as code here.
func pageRuleHandlerValue(text string, index int) string {
	var nesting pageRuleNesting
	start := pageRuleSkipSpace(text, index)
	index = start
	for index < len(text) {
		if after := pageRuleSkipTrivia(text, index); after != index {
			index = after
			continue
		}
		char := text[index]
		if pageRuleIsQuote(char) {
			index = pageRuleSkipString(text, index)
			continue
		}
		if nesting.top() && (char == '}' || char == ',') {
			break
		}
		nesting.track(char)
		index++
	}
	return strings.TrimRightFunc(text[start:index], unicode.IsSpace)
}

// pageRuleStringLiteral returns what stands between the quotes of a string literal, or of a template without
// parts. The characters between them are not checked, so 'a' + 'b' passes as one literal.
func pageRuleStringLiteral(expression string) (string, bool) {
	trimmed := strings.TrimSpace(expression)
	if len(trimmed) < 2 || !pageRuleIsQuote(trimmed[0]) || trimmed[len(trimmed)-1] != trimmed[0] ||
		trimmed[0] == '`' && strings.Contains(trimmed, "${") {
		return "", false
	}
	return trimmed[1 : len(trimmed)-1], true
}

// pageRuleIsHandlerFunction is IsCallableHandlerExpression.
func pageRuleIsHandlerFunction(expression string) bool {
	if _, literal := pageRuleStringLiteral(expression); literal || expression == "" {
		return false
	}
	trimmed := strings.TrimSpace(strings.TrimPrefix(expression, "async "))
	return strings.HasPrefix(trimmed, "function") || pageRuleIsMethodExpression(trimmed) || pageRuleHasHandlerArrow(trimmed)
}

func pageRuleIsMethodExpression(expression string) bool {
	if pageRuleIsQuote(expression[0]) {
		end, _ := pageRuleQuoteEnd(expression, 0)
		return pageRuleIsMethodTail(expression, pageRuleSkipSpace(expression, end+1))
	}
	if !pageRuleIdentifierAt(expression, 0) {
		return false
	}
	_, ok := pageRuleMethodName(expression, 0)
	return ok
}

// pageRuleHasHandlerArrow is ContainsTopLevelArrowToken; unlike FindFirstTopLevelArrow it skips comments and
// regular expressions.
func pageRuleHasHandlerArrow(expression string) bool {
	var nesting pageRuleNesting
	for index := 0; index < len(expression); {
		if after := pageRuleSkipNonCode(expression, index); after != index {
			index = after
			continue
		}
		if nesting.top() && strings.HasPrefix(expression[index:], "=>") {
			return true
		}
		nesting.track(expression[index])
		index++
	}
	return false
}

// pageRuleSkipTrivia is the index after the white space or the comment at index; index itself when neither
// stands there.
func pageRuleSkipTrivia(text string, index int) int {
	if after := pageRuleSkipSpace(text, index); after != index {
		return after
	}
	after, _ := pageRuleSkipComment(text, index)
	return after
}

// pageRuleSkipNonCode is the index after the white space, comment, regular expression or string at index.
func pageRuleSkipNonCode(text string, index int) int {
	if after := pageRuleSkipTrivia(text, index); after != index {
		return after
	}
	if text[index] == '/' {
		return pageRuleSkipRegex(text, index)
	}
	if pageRuleIsQuote(text[index]) {
		return pageRuleSkipString(text, index)
	}
	return index
}

// pageRuleSkipRegex is TrySkipRegexLiteral for a slash that opens no comment. It starts a pattern at the
// beginning of the text and after an operator or an opening bracket; after a word it is a division, so
// "return /x/" is read as code.
func pageRuleSkipRegex(text string, index int) int {
	before := strings.TrimRightFunc(text[:index], unicode.IsSpace)
	if before != "" && !strings.ContainsRune("([{,:;=!?&|^~+-*%<>", rune(before[len(before)-1])) {
		return index
	}
	class := false
	for index++; index < len(text); index++ {
		switch text[index] {
		case '\\':
			index++
		case '[':
			class = true
		case ']':
			class = false
		case '/':
			if !class {
				return pageRuleIdentifierEnd(text, index+1)
			}
		}
	}
	return len(text)
}
