package jsparser

import (
	"math"
	"unicode/utf16"
	"unicode/utf8"
)

// maxDepth limits how deeply expressions, statements, patterns and classes of a regular expression may
// nest. Acornima asks .NET whether the thread has stack left, so its limit depends on the thread and on the
// construct: with 8 MB it is some 2300 functions or 57000 assignments. This one is a fixed number the stack
// of Go bears. Code people write comes near neither.
const maxDepth = 12000

// tokenContext is where the tokenizer stands. Acornima follows only templates and braces, and leaves it
// to the parser to say where a slash starts a regular expression.
type tokenContext uint8

const (
	inBraces tokenContext = iota
	inTemplateBraces
	inTemplateText
)

// tokenizer reads one token at a time. The fields from typ to endAt describe the current token.
type tokenizer struct {
	input []uint16
	flags *[1 << 16]uint8

	pos       int
	line      int
	lineStart int

	typ            *tokenType
	value          string
	start, end     int
	startAt, endAt Position
	// containsEscape tells whether the last word read has a \u escape.
	containsEscape bool
	// legacyOctalPos is the place of the first escape in the last string that strict code forbids, or -1.
	legacyOctalPos int

	lastStart, lastEnd     int
	lastStartAt, lastEndAt Position

	contexts []tokenContext
	strict   bool
	// requireValidEscapes is false in a tagged template, where an invalid escape is allowed.
	requireValidEscapes bool
	inTemplateElement   bool

	// depth counts for the parser and the regular expressions together.
	depth int

	buf   []uint16
	bytes []byte
	names map[string]string
}

func (t *tokenizer) reset(input []uint16) {
	*t = tokenizer{
		input: input, flags: identifierFlags(), line: 1, typ: ttEOF, legacyOctalPos: -1,
		contexts: []tokenContext{inBraces}, names: map[string]string{},
	}
	t.startAt = t.here()
	t.endAt = t.startAt
}

func (t *tokenizer) here() Position { return Position{int32(t.line), int32(t.pos - t.lineStart)} }

func (t *tokenizer) context() tokenContext {
	if len(t.contexts) == 0 {
		return inBraces
	}
	return t.contexts[len(t.contexts)-1]
}

func (t *tokenizer) charCode(offset int) int { return charAt(t.input, t.pos+offset, len(t.input)) }

func (t *tokenizer) codePoint() int { return codePointAt(t.input, t.pos, len(t.input)) }

// raise stops the parser; ParseScript turns the panic into its result.
func (t *tokenizer) raise(pos int, message string) {
	line, column := lineInfo(t.input, pos)
	panic(&SyntaxError{Line: line, Column: column, Index: pos, Description: message})
}

// enter begins something that may nest, leave ends it.
func (t *tokenizer) enter() {
	t.depth++
	if t.depth > maxDepth {
		panic(&SyntaxError{Cause: CauseTooDeep, Line: 1, Description: "The code is nested too deeply"})
	}
}

func (t *tokenizer) leave() { t.depth-- }

func (t *tokenizer) unexpected(pos int) { t.raise(pos, msgInvalidOrUnexpectedToken) }

// text converts source units to a string and returns the same string for the same text.
func (t *tokenizer) text(units []uint16) string {
	t.bytes = t.bytes[:0]
	for _, c := range units {
		if c >= utf8.RuneSelf {
			return string(utf16.Decode(units))
		}
		t.bytes = append(t.bytes, byte(c))
	}
	if len(t.bytes) > 40 {
		return string(t.bytes)
	}
	if name, ok := t.names[string(t.bytes)]; ok {
		return name
	}
	name := string(t.bytes)
	t.names[name] = name
	return name
}

// next moves to the next token. ignoreKeywordEscape allows an escape in a reserved word, which is fine
// after a dot or as a property name.
func (t *tokenizer) next(strict, ignoreKeywordEscape, requireValidEscapes bool) {
	if !ignoreKeywordEscape && t.typ.isKeyword() && t.containsEscape {
		t.raise(t.start, msgInvalidEscapedReservedWord)
	}
	t.strict = strict
	t.requireValidEscapes = requireValidEscapes
	t.lastStart, t.lastEnd = t.start, t.end
	t.lastStartAt, t.lastEndAt = t.startAt, t.endAt
	t.nextToken()
}

func (t *tokenizer) nextToken() {
	context := t.context()
	if context != inTemplateText {
		t.skipSpace()
	}
	t.start = t.pos
	t.startAt = t.here()
	if t.pos >= len(t.input) {
		t.finish(ttEOF, "")
		t.contexts = append(t.contexts[:0], inBraces)
		return
	}
	if context == inTemplateText {
		t.readTemplateElement()
	} else if !t.readToken(t.codePoint()) {
		t.unexpected(t.start)
	}
}

func (t *tokenizer) finish(typ *tokenType, value string) {
	t.end = t.pos
	t.endAt = t.here()
	t.typ = typ
	t.value = value
	switch typ {
	case ttBraceLeft:
		t.contexts = append(t.contexts, inBraces)
	case ttBraceRight:
		t.leaveContext()
	case ttBackQuote:
		if t.context() == inTemplateText {
			t.leaveContext()
		} else {
			t.contexts = append(t.contexts, inTemplateText)
		}
	case ttDollarBraceLeft:
		t.contexts = append(t.contexts, inTemplateBraces)
	}
}

func (t *tokenizer) leaveContext() {
	if len(t.contexts) > 0 {
		t.contexts = t.contexts[:len(t.contexts)-1]
	}
}

func (t *tokenizer) finishOp(typ *tokenType, op string) bool {
	t.pos += len(op)
	t.finish(typ, op)
	return true
}

// readToken reads a token outside a template string. It returns false for a character no token starts with.
func (t *tokenizer) readToken(cp int) bool {
	if isIdentifierStart(cp) || cp == '\\' {
		t.readWord()
		return true
	}
	switch cp {
	case '.':
		return t.readDot()
	case '(':
		return t.finishOp(ttParenLeft, "(")
	case ')':
		return t.finishOp(ttParenRight, ")")
	case ';':
		return t.finishOp(ttSemicolon, ";")
	case ',':
		return t.finishOp(ttComma, ",")
	case '[':
		return t.finishOp(ttBracketLeft, "[")
	case ']':
		return t.finishOp(ttBracketRight, "]")
	case '{':
		return t.finishOp(ttBraceLeft, "{")
	case '}':
		return t.finishOp(ttBraceRight, "}")
	case ':':
		return t.finishOp(ttColon, ":")
	case '`':
		return t.finishOp(ttBackQuote, "`")
	case '0':
		switch t.charCode(1) {
		case 'x', 'X':
			return t.readRadixNumber(16)
		case 'o', 'O':
			return t.readRadixNumber(8)
		case 'b', 'B':
			return t.readRadixNumber(2)
		}
		return t.readZeroNumber()
	case '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return t.readDecimalNumber()
	case '"', '\'':
		return t.readString(cp)
	case '/':
		if t.charCode(1) == '=' {
			return t.finishOp(ttAssign, "/=")
		}
		return t.finishOp(ttSlash, "/")
	case '%':
		return t.readStarOrPercent("%", ttModulo)
	case '*':
		return t.readStarOrPercent("*", ttStar)
	case '&', '|':
		return t.readPipeAmp(cp)
	case '^':
		if t.charCode(1) == '=' {
			return t.finishOp(ttAssign, "^=")
		}
		return t.finishOp(ttBitwiseXor, "^")
	case '+', '-':
		return t.readPlusMinus(cp)
	case '<', '>':
		return t.readAngle(cp)
	case '=', '!':
		return t.readEqualOrNot(cp)
	case '?':
		return t.readQuestion()
	case '~':
		return t.finishOp(ttPrefixOp, "~")
	case '#':
		return t.readPrivateName()
	}
	return false
}

func (t *tokenizer) readDot() bool {
	next := t.charCode(1)
	if isDecimalDigit(next) {
		return t.readFraction(t.pos, '.', false)
	}
	if next == '.' && t.charCode(2) == '.' {
		return t.finishOp(ttEllipsis, "...")
	}
	return t.finishOp(ttDot, ".")
}

// readStarOrPercent looks for "**" after the first character only, as Acornima does, so "a %* b" reads as
// "a ** b".
func (t *tokenizer) readStarOrPercent(single string, typ *tokenType) bool {
	switch {
	case t.charCode(1) == '=':
		return t.finishOp(ttAssign, single+"=")
	case t.charCode(1) != '*':
		return t.finishOp(typ, single)
	case t.charCode(2) == '=':
		return t.finishOp(ttAssign, "**=")
	}
	return t.finishOp(ttStarStar, "**")
}

func (t *tokenizer) readPipeAmp(cp int) bool {
	single, double, typ, doubleType := "&", "&&", ttBitwiseAnd, ttLogicalAnd
	if cp == '|' {
		single, double, typ, doubleType = "|", "||", ttBitwiseOr, ttLogicalOr
	}
	switch {
	case t.charCode(1) == cp && t.charCode(2) == '=':
		return t.finishOp(ttAssign, double+"=")
	case t.charCode(1) == cp:
		return t.finishOp(doubleType, double)
	case t.charCode(1) == '=':
		return t.finishOp(ttAssign, single+"=")
	}
	return t.finishOp(typ, single)
}

func (t *tokenizer) readPlusMinus(cp int) bool {
	single, double := "+", "++"
	if cp == '-' {
		single, double = "-", "--"
	}
	switch next := t.charCode(1); {
	case next == cp:
		// "-->" at the start of a line is a comment, as in a browser.
		if cp == '-' && t.charCode(2) == '>' && (t.lastEnd == 0 || int(t.lastEndAt.Line) != t.line) {
			return t.skipHTMLComment(3)
		}
		return t.finishOp(ttIncDec, double)
	case next == '=':
		return t.finishOp(ttAssign, single+"=")
	}
	return t.finishOp(ttPlusMinus, single)
}

// skipHTMLComment skips "<!--" or "-->" with the rest of the line and reads the token after it.
func (t *tokenizer) skipHTMLComment(length int) bool {
	t.skipLineComment(length)
	t.skipSpace()
	t.nextToken()
	return true
}

func (t *tokenizer) readAngle(cp int) bool {
	next := t.charCode(1)
	if cp == '<' {
		switch {
		case next == '<' && t.charCode(2) == '=':
			return t.finishOp(ttAssign, "<<=")
		case next == '<':
			return t.finishOp(ttBitShift, "<<")
		case next == '!' && t.charCode(2) == '-' && t.charCode(3) == '-':
			return t.skipHTMLComment(4)
		case next == '=':
			return t.finishOp(ttRelational, "<=")
		}
		return t.finishOp(ttRelational, "<")
	}
	switch {
	case next == '>' && t.charCode(2) == '>' && t.charCode(3) == '=':
		return t.finishOp(ttAssign, ">>>=")
	case next == '>' && t.charCode(2) == '>':
		return t.finishOp(ttBitShift, ">>>")
	case next == '>' && t.charCode(2) == '=':
		return t.finishOp(ttAssign, ">>=")
	case next == '>':
		return t.finishOp(ttBitShift, ">>")
	case next == '=':
		return t.finishOp(ttRelational, ">=")
	}
	return t.finishOp(ttRelational, ">")
}

func (t *tokenizer) readEqualOrNot(cp int) bool {
	next, strict := t.charCode(1), t.charCode(2) == '='
	switch {
	case cp == '=' && next == '=' && strict:
		return t.finishOp(ttEquality, "===")
	case cp == '=' && next == '=':
		return t.finishOp(ttEquality, "==")
	case cp == '=' && next == '>':
		return t.finishOp(ttArrow, "=>")
	case cp == '=':
		return t.finishOp(ttEq, "=")
	case next == '=' && strict:
		return t.finishOp(ttEquality, "!==")
	case next == '=':
		return t.finishOp(ttEquality, "!=")
	}
	return t.finishOp(ttPrefixOp, "!")
}

func (t *tokenizer) readQuestion() bool {
	switch next := t.charCode(1); {
	case next == '.' && !isDecimalDigit(t.charCode(2)):
		return t.finishOp(ttQuestionDot, "?.")
	case next == '?' && t.charCode(2) == '=':
		return t.finishOp(ttAssign, "??=")
	case next == '?':
		return t.finishOp(ttCoalesce, "??")
	}
	return t.finishOp(ttQuestion, "?")
}

func (t *tokenizer) readPrivateName() bool {
	t.pos++
	if cp := t.codePoint(); !isIdentifierStart(cp) && cp != '\\' {
		return false
	}
	t.finish(ttPrivateID, t.text(t.readWordUnits()))
	return true
}

func (t *tokenizer) readWord() {
	word := t.text(t.readWordUnits())
	if typ := keywords[word]; typ != nil {
		t.finish(typ, typ.label)
		return
	}
	t.finish(ttName, word)
}

// readWordUnits reads an identifier or, with length zero, the flags of a regular expression. The result
// is valid until the next call.
func (t *tokenizer) readWordUnits() []uint16 {
	t.containsEscape = false
	start := t.pos
	for ; t.pos < len(t.input); t.pos++ {
		c := t.input[t.pos]
		if t.flags[c]&flagIdentifierPart != 0 {
			continue
		}
		if c == '\\' || isHighSurrogate(int(c)) {
			return t.readUnusualWord(start)
		}
		break
	}
	return t.input[start:t.pos]
}

// readUnusualWord goes on with a word that has an escape or a character above U+FFFF.
func (t *tokenizer) readUnusualWord(start int) []uint16 {
	t.buf = t.buf[:0]
	chunk := start
	first := t.pos == start
	for {
		cp := t.codePoint()
		if cp < 0 {
			break
		}
		if isIdentifierPart(cp) {
			t.pos += unitCount(cp)
		} else if cp == '\\' {
			t.containsEscape = true
			t.buf = append(t.buf, t.input[chunk:t.pos]...)
			t.pos++
			if t.charCode(0) != 'u' {
				t.unexpected(t.start)
			}
			t.pos++
			cp = t.readUnicodeEscape()
			if first && !isIdentifierStart(cp) || !first && !isIdentifierPart(cp) {
				t.unexpected(t.start)
			}
			t.buf = appendCodePoint(t.buf, cp)
			chunk = t.pos
		} else {
			break
		}
		first = false
	}
	if !t.containsEscape {
		return t.input[chunk:t.pos]
	}
	t.buf = append(t.buf, t.input[chunk:t.pos]...)
	return t.buf
}

func appendCodePoint(units []uint16, cp int) []uint16 {
	if cp > 0xffff {
		hi, lo := utf16.EncodeRune(rune(cp))
		return append(units, uint16(hi), uint16(lo))
	}
	return append(units, uint16(cp))
}

// skipSpace skips white space and comments and counts lines.
func (t *tokenizer) skipSpace() {
	for t.pos < len(t.input) {
		c := t.input[t.pos]
		switch {
		case isWhiteSpace(c):
			t.pos++
		case isNewLine(int(c)):
			t.pos++
			if c == '\r' && t.charCode(0) == '\n' {
				t.pos++
			}
			t.line++
			t.lineStart = t.pos
		case c == '/' && t.charCode(1) == '*':
			t.skipBlockComment()
		case c == '/' && t.charCode(1) == '/', c == '#' && t.pos == 0 && t.charCode(1) == '!':
			t.skipLineComment(2)
		default:
			return
		}
	}
}

func (t *tokenizer) skipLineComment(length int) {
	t.pos += length
	for c := t.charCode(0); c >= 0 && !isNewLine(c); c = t.charCode(0) {
		t.pos++
	}
}

func (t *tokenizer) skipBlockComment() {
	start := t.pos
	end := start + 2
	for ; ; end++ {
		if end+1 >= len(t.input) {
			t.unexpected(start)
		}
		if t.input[end] == '*' && t.input[end+1] == '/' {
			break
		}
	}
	t.pos = end + 2
	for next := nextLineBreak(t.input, start, t.pos); next >= 0; next = nextLineBreak(t.input, next, t.pos) {
		t.line++
		t.lineStart = next
	}
}

// peek returns the place of the first token after pos and its line, without moving there.
func (t *tokenizer) peek(pos, line int) (tokenPos, tokenLine int) {
	savedPos, savedLine, savedStart := t.pos, t.line, t.lineStart
	t.pos, t.line = pos, line
	t.skipSpace()
	tokenPos, tokenLine = t.pos, t.line
	t.pos, t.line, t.lineStart = savedPos, savedLine, savedStart
	return tokenPos, tokenLine
}

// readInt reads the digits of a base. It returns how many there are, their value, and whether the value
// outgrew 64 bits. maxLength limits the digits when it is not negative; an escape uses that.
func (t *tokenizer) readInt(base uint64, separators, startsWithZero bool, maxLength int) (digits int, value uint64, overflow bool) {
	last := 0
	for i := 0; maxLength < 0 || i < maxLength; i++ {
		c := t.charCode(0)
		if separators && c == '_' {
			t.checkSeparator(i, startsWithZero, last)
			last = c
			t.pos++
			continue
		}
		digit := digitValue(c)
		if digit >= base {
			break
		}
		last = c
		if value > (math.MaxUint64-digit)/base {
			overflow = true
		} else if !overflow {
			value = value*base + digit
		}
		digits++
		t.pos++
	}
	if separators && last == '_' {
		t.raise(t.pos-1, msgTrailingNumericSeparator)
	}
	return digits, value, overflow
}

func (t *tokenizer) checkSeparator(index int, startsWithZero bool, last int) {
	if startsWithZero {
		if index > 1 {
			t.unexpected(t.pos)
		}
		t.raise(t.pos, msgZeroDigitNumericSeparator)
	}
	if index == 0 {
		t.unexpected(t.start)
	}
	if last == '_' {
		t.raise(t.pos, msgContinuousNumericSeparator)
	}
}

func (t *tokenizer) readRadixNumber(base uint64) bool {
	t.pos += 2
	if digits, _, _ := t.readInt(base, true, false, -1); digits <= 0 {
		t.unexpected(t.start)
	}
	if t.charCode(0) == 'n' {
		t.pos++
		t.finish(ttBigInt, "")
		return true
	}
	return t.finishNumber(t.start, ttNumber)
}

// finishNumber ends a number, which a letter must not follow.
func (t *tokenizer) finishNumber(start int, typ *tokenType) bool {
	if isIdentifierStart(t.codePoint()) {
		t.unexpected(start)
	}
	t.finish(typ, "")
	return true
}

func (t *tokenizer) readDecimalNumber() bool {
	start := t.pos
	t.readInt(10, true, false, -1)
	return t.readBigIntOrFraction(start)
}

// readZeroNumber reads a number that starts with 0 but not with 0x, 0o or 0b: zero, a fraction, an old
// octal number such as 010, or 08, which is decimal.
func (t *tokenizer) readZeroNumber() bool {
	start := t.pos
	digits, _, _ := t.readInt(8, true, true, -1)
	if next := t.charCode(0); next == '8' || next == '9' {
		t.pos = start
		digits, _, _ = t.readInt(10, true, true, -1)
		if t.charCode(0) == 'n' {
			t.unexpected(start)
		}
		return t.readFraction(start, t.charCode(0), digits > 1)
	}
	if digits > 1 {
		if isIdentifierStart(t.codePoint()) {
			t.unexpected(start)
		}
		if t.strict {
			t.raise(start, msgStrictOctalLiteral)
		}
		t.finish(ttNumber, "")
		return true
	}
	return t.readBigIntOrFraction(start)
}

func (t *tokenizer) readBigIntOrFraction(start int) bool {
	next := t.charCode(0)
	if next == 'n' {
		t.pos++
		return t.finishNumber(start, ttBigInt)
	}
	return t.readFraction(start, next, false)
}

// readFraction reads what may follow the whole part of a decimal number: a fraction and an exponent.
func (t *tokenizer) readFraction(start, next int, leadingZero bool) bool {
	if next == '.' {
		t.pos++
		t.readInt(10, true, false, -1)
		next = t.charCode(0)
	}
	if next == 'e' || next == 'E' {
		t.pos++
		if sign := t.charCode(0); sign == '+' || sign == '-' {
			t.pos++
		}
		if digits, _, _ := t.readInt(10, true, false, -1); digits <= 0 {
			t.unexpected(start)
		}
	}
	if leadingZero && t.strict {
		t.raise(start, msgStrictDecimalWithLeadingZero)
	}
	return t.finishNumber(start, ttNumber)
}

func (t *tokenizer) readString(quote int) bool {
	t.legacyOctalPos = -1
	t.pos++
	t.buf = t.buf[:0]
	chunk, plain := t.pos, true
	for {
		c := t.charCode(0)
		switch {
		case c == quote:
			content := t.input[chunk:t.pos]
			if !plain {
				t.buf = append(t.buf, content...)
				content = t.buf
			}
			t.pos++
			t.finish(ttString, t.text(content))
			return true
		case c == '\\':
			t.buf = append(t.buf, t.input[chunk:t.pos]...)
			t.readEscape(false)
			chunk, plain = t.pos, false
		case c == 0x2028 || c == 0x2029:
			t.pos++
			t.line++
			t.lineStart = t.pos
		case c < 0 || isNewLine(c):
			t.unexpected(t.start)
		default:
			t.pos++
		}
	}
}

// readEscape reads an escape and adds its meaning to buf. It returns false for an invalid one, which only
// a tagged template may hold.
func (t *tokenizer) readEscape(inTemplate bool) bool {
	t.pos++
	c := t.charCode(0)
	t.pos++
	switch c {
	case 'n':
		c = '\n'
	case 'r':
		c = '\r'
	case 't':
		c = '\t'
	case 'b':
		c = '\b'
	case 'v':
		c = '\v'
	case 'f':
		c = '\f'
	case 'x':
		if c = t.readHex(2, t.pos, false); c < 0 {
			return false
		}
	case 'u':
		if c = t.readUnicodeEscape(); c < 0 {
			return false
		}
	case '\r', '\n', 0x2028, 0x2029:
		if c == '\r' && t.charCode(0) == '\n' {
			t.pos++
		}
		t.line++
		t.lineStart = t.pos
		return true
	case '0', '1', '2', '3', '4', '5', '6', '7':
		return t.readOctalEscape(c, inTemplate)
	case '8', '9':
		if !t.checkLegacyEscape(t.pos-2, inTemplate, msgTemplate8Or9Escape, msgStrict8Or9Escape) {
			return false
		}
	}
	t.buf = appendCodePoint(t.buf, c&0x1fffff)
	return true
}

func (t *tokenizer) readOctalEscape(c int, inTemplate bool) bool {
	t.pos--
	start := t.pos
	value := 0
	for ok := true; ok; ok = isOctalDigit(c) {
		next := value<<3 + c - '0'
		if next > 255 {
			break
		}
		value = next
		t.pos++
		c = charAt(t.input, t.pos, min(start+3, len(t.input)))
	}
	// "\0" is no octal escape unless another digit follows.
	if value != 0 || t.pos-start != 1 || c == '8' || c == '9' {
		if !t.checkLegacyEscape(start-1, inTemplate, msgTemplateOctalLiteral, msgStrictOctalEscape) {
			return false
		}
	}
	t.buf = append(t.buf, uint16(value))
	return true
}

// checkLegacyEscape refuses an octal escape, \8 or \9 in strict code and in templates. Elsewhere it
// remembers the place, because a "use strict" may still follow.
func (t *tokenizer) checkLegacyEscape(pos int, inTemplate bool, templateMessage, strictMessage string) bool {
	if inTemplate {
		t.invalidEscape(pos, templateMessage)
		return false
	}
	if t.strict {
		t.raise(pos, strictMessage)
	}
	if t.legacyOctalPos < 0 {
		t.legacyOctalPos = pos
	}
	return true
}

func (t *tokenizer) invalidEscape(pos int, message string) {
	if !t.inTemplateElement || t.requireValidEscapes {
		t.raise(pos, message)
	}
}

// readUnicodeEscape reads what follows \u and returns the code point, or -1 where that is no error.
func (t *tokenizer) readUnicodeEscape() int {
	if t.charCode(0) != '{' {
		return t.readHex(4, t.pos, false)
	}
	start := t.pos
	t.pos++
	length := indexUnit(t.input, '}', t.pos, len(t.input)) - t.pos
	if length <= 0 {
		t.invalidEscape(start-2, msgInvalidUnicodeEscapeSequence)
		return -1
	}
	cp := t.readHex(length, start, true)
	if cp > 0x10ffff {
		t.invalidEscape(start-2, msgUndefinedUnicodeCodePoint)
		return -1
	}
	if cp >= 0 {
		t.pos++
	}
	return cp
}

// readHex reads exactly length hexadecimal digits. A number above 31 bits comes back as the largest one.
func (t *tokenizer) readHex(length, start int, variableLength bool) int {
	digits, value, overflow := t.readInt(16, false, false, length)
	if digits != length {
		if !variableLength && length == 2 {
			t.invalidEscape(start-2, msgInvalidHexEscapeSequence)
		} else {
			t.invalidEscape(start-2, msgInvalidUnicodeEscapeSequence)
		}
		return -1
	}
	if overflow || value > math.MaxInt32 {
		return math.MaxInt32
	}
	return int(value)
}

func (t *tokenizer) readTemplateElement() {
	t.inTemplateElement = true
	if !t.readTemplateText() {
		t.readInvalidTemplateText()
	}
	t.inTemplateElement = false
}

// readTemplateText reads the text of a template up to "${" or the closing quote, or one of these two when
// the text before it was just read. It returns false at an invalid escape of a tagged template.
func (t *tokenizer) readTemplateText() bool {
	t.legacyOctalPos = -1
	t.buf = t.buf[:0]
	chunk, plain := t.pos, true
	for {
		c := t.charCode(0)
		switch {
		case c < 0:
			t.raise(t.pos, msgUnexpectedEOS)
		case c == '`' || c == '$' && t.charCode(1) == '{':
			if t.pos == t.start && t.typ.kind == tokenTemplate {
				if c == '$' {
					return t.finishOp(ttDollarBraceLeft, "${")
				}
				return t.finishOp(ttBackQuote, "`")
			}
			content := t.input[chunk:t.pos]
			if !plain {
				t.buf = append(t.buf, content...)
				content = t.buf
			}
			t.finish(ttTemplate, t.text(content))
			return true
		case c == '\\':
			t.buf = append(t.buf, t.input[chunk:t.pos]...)
			if !t.readEscape(true) {
				return false
			}
			chunk, plain = t.pos, false
		case isNewLine(c):
			t.pos++
			t.buf = append(t.buf, t.input[chunk:t.pos]...)
			if c == '\r' {
				t.buf[len(t.buf)-1] = '\n'
				if t.charCode(0) == '\n' {
					t.pos++
				}
			}
			t.line++
			t.lineStart = t.pos
			chunk, plain = t.pos, false
		default:
			t.pos++
		}
	}
}

// readInvalidTemplateText goes on after an invalid escape. A line break after a backslash is not counted
// here, which is Acornima's behaviour.
func (t *tokenizer) readInvalidTemplateText() {
	for {
		c := t.charCode(0)
		switch {
		case c < 0:
			t.raise(t.pos, msgUnexpectedEOS)
		case c == '`' || c == '$' && t.charCode(1) == '{':
			t.finish(ttInvalidTemplate, "")
			return
		case c == '\\':
			t.pos++
		case isNewLine(c):
			if c == '\r' && t.charCode(1) == '\n' {
				t.pos++
			}
			t.pos++
			t.line++
			t.lineStart = t.pos
			continue
		}
		t.pos++
	}
}

// readRegExp reads a regular expression; pos stands after its first slash.
func (t *tokenizer) readRegExp() {
	start := t.pos
	inClass := false
	for {
		c, escaped := t.charCode(0), false
		if c == '\\' {
			t.pos++
			c = t.charCode(0)
			escaped = true
		}
		if c < 0 || isNewLine(c) {
			t.raise(start-1, msgUnterminatedRegExp)
		}
		if c == '/' && !inClass && !escaped {
			break
		}
		if !escaped && (c == '[' || c == ']') {
			inClass = c == '['
		}
		t.pos++
	}
	pattern := t.input[start:t.pos]
	t.pos++
	flagsStart := t.pos
	flags := t.readWordUnits()
	if t.containsEscape {
		t.raise(flagsStart, msgInvalidRegExpFlags)
	}
	checkRegExp(t, pattern, start, flags, flagsStart)
	t.finish(ttRegExp, "")
}
