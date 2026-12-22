package creatio

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// The character scanners clio reads handlers, converters and validators with (JsParserHelper and its copies in
// the two validation services). They are not a JavaScript parser, and what each of them skips differs: some
// step over comments, some over regular expressions, some over neither. The verdicts depend on that, so every
// scanner here states what it skips. Indexes are bytes; every character the scanners stop at is ASCII.

// pageRuleRuneAt reads the character at index, U+FFFD at the end of the text. .NET sees a character outside
// the basic plane as two surrogates, which are no letters; U+FFFD stands for them.
func pageRuleRuneAt(text string, index int) (rune, int) {
	r, width := utf8.DecodeRuneInString(text[index:])
	if r > 0xFFFF {
		r = utf8.RuneError
	}
	return r, width
}

func pageRuleIdentifierStart(r rune) bool { return unicode.IsLetter(r) || r == '_' || r == '$' }
func pageRuleIdentifierPart(r rune) bool {
	return pageRuleIdentifierStart(r) || unicode.Is(unicode.Nd, r)
}

func pageRuleIdentifierAt(text string, index int) bool {
	r, _ := pageRuleRuneAt(text, index)
	return pageRuleIdentifierStart(r)
}

// pageRuleIdentifierEnd is the end of the identifier characters from index on.
func pageRuleIdentifierEnd(text string, index int) int {
	for {
		r, width := pageRuleRuneAt(text, index)
		if !pageRuleIdentifierPart(r) {
			return index
		}
		index += width
	}
}

func pageRuleSkipSpace(text string, index int) int {
	if index >= len(text) {
		return index
	}
	return len(text) - len(strings.TrimLeftFunc(text[index:], unicode.IsSpace))
}

// pageRuleIs reports whether the character at index is the given one.
func pageRuleIs(text string, index int, char byte) bool {
	return index < len(text) && text[index] == char
}

func pageRuleIsQuote(char byte) bool { return char == '"' || char == '\'' || char == '`' }

// pageRuleQuoteEnd is the index of the quote that closes the string opened at start, or the end of the text
// and false. A template is read as a plain string: its ${...} parts are not entered.
func pageRuleQuoteEnd(text string, start int) (int, bool) {
	for index := start + 1; index < len(text); index++ {
		switch text[index] {
		case '\\':
			index++
		case text[start]:
			return index, true
		}
	}
	return len(text), false
}

// pageRuleSkipString is the index after the string opened at start; an unclosed one takes the rest.
func pageRuleSkipString(text string, start int) int {
	end, closed := pageRuleQuoteEnd(text, start)
	if closed {
		end++
	}
	return end
}

// pageRuleSkipComment is TrySkipComment; an unclosed block comment takes the rest.
func pageRuleSkipComment(text string, index int) (int, bool) {
	if index+1 >= len(text) || text[index] != '/' {
		return index, false
	}
	rest := text[index+2:]
	switch text[index+1] {
	case '/':
		if end := strings.IndexAny(rest, "\r\n"); end >= 0 {
			return index + 2 + end, true
		}
		return len(text), true
	case '*':
		if end := strings.Index(rest, "*/"); end >= 0 {
			return index + 2 + end + 2, true
		}
		return len(text), true
	}
	return index, false
}

// pageRuleNesting counts open brackets. A closing one without a partner makes a count negative, and then
// nothing after it is at the top level again until the counts happen to meet zero: clio never resets them.
type pageRuleNesting struct{ brace, bracket, paren int }

func (n *pageRuleNesting) top() bool { return *n == pageRuleNesting{} }

func (n *pageRuleNesting) track(char byte) {
	switch char {
	case '{':
		n.brace++
	case '}':
		n.brace--
	case '[':
		n.bracket++
	case ']':
		n.bracket--
	case '(':
		n.paren++
	case ')':
		n.paren--
	}
}

// pageRuleBalancedObject is TryExtractBalancedJavaScriptObject: the object literal opened at start and the
// index after it. Strings and comments are skipped.
func pageRuleBalancedObject(text string, start int) (object string, next int, ok bool) {
	depth := 0
	for index := start; index < len(text); {
		if after, skipped := pageRuleSkipComment(text, index); skipped {
			index = after
			continue
		}
		switch char := text[index]; {
		case pageRuleIsQuote(char):
			index = pageRuleSkipString(text, index)
			continue
		case char == '{':
			depth++
		case char == '}':
			if depth--; depth == 0 {
				return text[start : index+1], index + 1, true
			}
		}
		index++
	}
	return "", start, false
}

// pageRuleStripped is StripStringsAndComments: strings and comments become spaces.
func pageRuleStripped(text string) string {
	var out strings.Builder
	for index := 0; index < len(text); {
		if after, skipped := pageRuleSkipComment(text, index); skipped {
			out.WriteString(strings.Repeat(" ", after-index))
			index = after
			continue
		}
		if pageRuleIsQuote(text[index]) {
			after := pageRuleSkipString(text, index)
			out.WriteString(strings.Repeat(" ", after-index))
			index = after
			continue
		}
		out.WriteByte(text[index])
		index++
	}
	return out.String()
}

// pageRuleTopLevelArrow is FindFirstTopLevelArrow: the first => outside brackets and strings, or -1. Comments
// are read as code.
func pageRuleTopLevelArrow(text string) int {
	var nesting pageRuleNesting
	for index := 0; index < len(text); {
		if pageRuleIsQuote(text[index]) {
			index = pageRuleSkipString(text, index)
			continue
		}
		if nesting.top() && strings.HasPrefix(text[index:], "=>") {
			return index
		}
		nesting.track(text[index])
		index++
	}
	return -1
}

// pageRuleObjectEntry is one member of an object literal; a method's value starts at its parameter list.
type pageRuleObjectEntry struct{ key, value string }

// pageRuleObjectEntries is EnumerateTopLevelObjectEntries over a text that starts with '{'.
func pageRuleObjectEntries(object string) []pageRuleObjectEntry {
	if !strings.HasPrefix(object, "{") {
		return nil
	}
	entries := []pageRuleObjectEntry{}
	depth := 0
	for index := 0; index < len(object); {
		if after, skipped := pageRuleSkipComment(object, index); skipped {
			index = after
			continue
		}
		if depth == 1 {
			if key, start, end, ok := pageRuleDeclaration(object, index); ok {
				value := strings.TrimSpace(strings.TrimRight(object[start:end], ","))
				entries = append(entries, pageRuleObjectEntry{key, value})
				index = end
				continue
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
	return entries
}

// pageRuleDeclaration is TryReadDeclarationEntry: `key: value` or `key(...) {...}` at index.
func pageRuleDeclaration(text string, index int) (key string, start, end int, ok bool) {
	after := index
	switch {
	case text[index] == '"' || text[index] == '\'':
		quote, _ := pageRuleQuoteEnd(text, index)
		key, after = text[index+1:quote], quote+1
	case pageRuleIdentifierAt(text, index):
		after = pageRuleIdentifierEnd(text, index)
		key = text[index:after]
	default:
		return "", 0, 0, false
	}
	start = pageRuleSkipSpace(text, after)
	switch {
	case pageRuleIs(text, start, ':'):
		start = pageRuleSkipSpace(text, start+1)
	case !pageRuleIs(text, start, '('):
		return "", 0, 0, false
	}
	return key, start, pageRuleValueEnd(text, start), true
}

// pageRuleValueEnd is SkipBalancedDeclarationValue: the top-level comma or closing brace after the value.
func pageRuleValueEnd(text string, index int) int {
	var nesting pageRuleNesting
	for index < len(text) {
		if after, skipped := pageRuleSkipComment(text, index); skipped {
			index = after
			continue
		}
		char := text[index]
		if nesting.top() && (char == ',' || char == '}') {
			return index
		}
		if pageRuleIsQuote(char) {
			index = pageRuleSkipString(text, index)
			continue
		}
		nesting.track(char)
		index++
	}
	return len(text)
}

// pageRuleTrimAsync is TrimAndStripAsync.
func pageRuleTrimAsync(expression string) string {
	trimmed := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(expression), ","))
	return strings.TrimSpace(strings.TrimPrefix(trimmed, "async "))
}

// pageRuleIsCallable is IsCallableFunctionExpression of converters and validators.
func pageRuleIsCallable(expression string) bool {
	trimmed := pageRuleTrimAsync(expression)
	return strings.HasPrefix(trimmed, "function") || pageRuleIsMethodValue(trimmed) || pageRuleTopLevelArrow(trimmed) >= 0
}

// pageRuleIsMethodValue is LooksLikeMethodShorthandValue: `(...) {`. Comments are read as code.
func pageRuleIsMethodValue(expression string) bool {
	if !strings.HasPrefix(expression, "(") {
		return false
	}
	depth := 0
	for index := 0; index < len(expression); index++ {
		switch char := expression[index]; {
		case pageRuleIsQuote(char):
			index = pageRuleSkipString(expression, index) - 1
		case char == '(':
			depth++
		case char == ')':
			if depth--; depth == 0 {
				return pageRuleIs(expression, pageRuleSkipSpace(expression, index+1), '{')
			}
		}
	}
	return false
}
