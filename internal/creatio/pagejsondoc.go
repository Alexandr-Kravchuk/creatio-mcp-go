package creatio

// System.Text.Json's JsonDocument.Parse(string) as clio's page rules use it: the reader's exact error texts
// (LineNumber and BytePositionInLine included), and elements that keep repeated members, their order and the
// raw text. Two option sets occur in clio: the defaults, and "skip comments, allow trailing commas".

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

type jdocKind int

// The names JsonElement puts in its InvalidOperationException texts are jdocKindNames.
const (
	jdocUndefined jdocKind = iota
	jdocObject
	jdocArray
	jdocString
	jdocNumber
	jdocTrue
	jdocFalse
	jdocNull
)

var jdocKindNames = [...]string{"Undefined", "Object", "Array", "String", "Number", "True", "False", "Null"}

func (k jdocKind) String() string { return jdocKindNames[k] }

// jdocElement is a JsonElement. A nil element is default(JsonElement): kind Undefined.
type jdocElement struct {
	valueKind jdocKind
	text      string // the unescaped string, or the number as written
	raw       string // GetRawText()
	members   []jdocMember
	items     []*jdocElement
}

// jdocMember is a JsonProperty; a repeated name occurs as often as the text repeats it.
type jdocMember struct {
	name  string
	value *jdocElement
}

func (e *jdocElement) kind() jdocKind {
	if e == nil {
		return jdocUndefined
	}
	return e.valueKind
}

func (e *jdocElement) isObject() bool { return e.kind() == jdocObject }
func (e *jdocElement) isArray() bool  { return e.kind() == jdocArray }
func (e *jdocElement) isString() bool { return e.kind() == jdocString }

// require throws what JsonElement throws when a method needs another kind.
func (e *jdocElement) require(kind jdocKind) {
	if e.kind() != kind {
		panic(pageRuleException{"InvalidOperationException",
			fmt.Sprintf("The requested operation requires an element of type '%s', but the target element has type '%s'.", kind, e.kind())})
	}
}

// property is TryGetProperty: the LAST member of that name, and an exception for a non-object.
func (e *jdocElement) property(name string) (*jdocElement, bool) {
	e.require(jdocObject)
	for index := len(e.members) - 1; index >= 0; index-- {
		if e.members[index].name == name {
			return e.members[index].value, true
		}
	}
	return nil, false
}

// enumerateObject and enumerateArray are EnumerateObject and EnumerateArray, exceptions included.
func (e *jdocElement) enumerateObject() []jdocMember { e.require(jdocObject); return e.members }
func (e *jdocElement) enumerateArray() []*jdocElement {
	e.require(jdocArray)
	return e.items
}

// getString is GetString(): nil for a JSON null, an exception for every kind but String and Null.
func (e *jdocElement) getString() *string {
	if e.kind() == jdocNull {
		return nil
	}
	e.require(jdocString)
	return &e.text
}

type jdocOptions struct{ skipComments, trailingCommas bool }

// jdocLenient is the option set of clio's marker sections; the zero value is JsonDocument's default.
var jdocLenient = jdocOptions{skipComments: true, trailingCommas: true}

const jdocMaxDepth = 64

// jdocFault is a JsonReaderException; Error is its message.
type jdocFault struct {
	text         string
	line, column int
}

func (f *jdocFault) Error() string {
	return fmt.Sprintf("%s LineNumber: %d | BytePositionInLine: %d.", f.text, f.line, f.column)
}

type jdocReader struct {
	data         string
	options      jdocOptions
	pos          int
	line, column int // where the reader reports an error, moved exactly as Utf8JsonReader moves it
	depth        int
}

// jdocParse reads one document; the error is the text JsonException.Message carries.
func jdocParse(text string, options jdocOptions) (element *jdocElement, err error) {
	reader := &jdocReader{data: strings.ToValidUTF8(text, "\uFFFD"), options: options}
	defer func() {
		if fault := recover(); fault != nil {
			typed, ok := fault.(*jdocFault)
			if !ok {
				panic(fault)
			}
			element, err = nil, typed
		}
	}()
	reader.skipSpace()
	if reader.eof() {
		reader.fail("The input does not contain any JSON tokens. Expected the input to start with a valid JSON token, when isFinalBlock is true.")
	}
	element = reader.value(true)
	reader.skipFiller()
	if !reader.eof() {
		reader.failByte("'%s' is invalid after a single JSON value. Expected end of data.", reader.data[reader.pos])
	}
	return element, nil
}

func (r *jdocReader) eof() bool { return r.pos >= len(r.data) }

func (r *jdocReader) fail(text string) {
	panic(&jdocFault{text: text, line: r.line, column: r.column})
}

func (r *jdocReader) failByte(format string, b byte) { r.fail(fmt.Sprintf(format, stjPrintable(b))) }

func (r *jdocReader) advance(count int) { r.pos += count; r.column += count }

func (r *jdocReader) skipSpace() {
	for ; !r.eof(); r.pos++ {
		switch r.data[r.pos] {
		case '\n':
			r.line++
			r.column = 0
		case ' ', '\t', '\r':
			r.column++
		default:
			return
		}
	}
}

// skipFiller skips the white space between tokens and, where the options allow it, the comments.
func (r *jdocReader) skipFiller() {
	r.skipSpace()
	for r.options.skipComments && !r.eof() && r.data[r.pos] == '/' {
		r.comment()
		r.skipSpace()
	}
}

func (r *jdocReader) comment() {
	rest := r.data[r.pos+1:]
	if rest == "" {
		r.failByte("'%s' is an invalid start of a value.", '/')
	}
	switch rest[0] {
	case '/':
		body := rest[1:]
		end := strings.IndexAny(body, "\n\u2028\u2029")
		switch {
		case end < 0:
			r.advance(2 + len(body))
		case body[end] != '\n':
			r.fail("Found invalid line or paragraph separator character while reading a comment.")
		default:
			r.pos += 2 + end + 1
			r.line++
			r.column = 0
		}
	case '*':
		body := rest[1:]
		end := strings.Index(body, "*/")
		if end < 0 {
			r.fail("Expected end of comment, but instead reached end of data.")
		}
		r.pos += 2 + end + 2
		if lines := strings.Count(body[:end], "\n"); lines > 0 {
			r.line += lines
			r.column = end - strings.LastIndexByte(body[:end], '\n') - 1 + 2
		} else {
			r.column += 2 + end + 2
		}
	default:
		r.failByte("'%s' is an invalid start of a value.", '/')
	}
}

const jdocOpenAtEnd = "Expected depth to be zero at the end of the JSON payload. There is an open JSON object or array that should be closed."

// value reads the value at the reader; first marks the document's root, which may end the text.
func (r *jdocReader) value(first bool) *jdocElement {
	r.skipFiller()
	if r.eof() {
		if first {
			r.fail("The input does not contain any JSON tokens. Expected the input to start with a valid JSON token, when isFinalBlock is true.")
		}
		r.fail(jdocOpenAtEnd)
	}
	start := r.pos
	element := &jdocElement{}
	switch b := r.data[r.pos]; {
	case b == '"':
		element.valueKind, element.text = jdocString, r.str()
	case b == '{':
		element.valueKind = jdocObject
		r.object(element)
	case b == '[':
		element.valueKind = jdocArray
		r.array(element)
	case b == '-' || (b >= '0' && b <= '9'):
		element.valueKind, element.text = jdocNumber, r.number()
		if r.eof() && !first {
			r.failByte("'%s' is an invalid end of a number. Expected a delimiter.", r.data[r.pos-1])
		}
	case b == 't':
		element.valueKind = jdocTrue
		r.literal("true")
	case b == 'f':
		element.valueKind = jdocFalse
		r.literal("false")
	case b == 'n':
		element.valueKind = jdocNull
		r.literal("null")
	default:
		r.failByte("'%s' is an invalid start of a value.", b)
	}
	element.raw = r.data[start:r.pos]
	return element
}

// opened runs where Utf8JsonReader sends a slash to its "next token" branch: right after an opening bracket
// or a property name.
func (r *jdocReader) opened() {
	if !r.eof() && !r.options.skipComments && r.data[r.pos] == '/' {
		r.failByte("'%s' is invalid after a value. Expected either ',', '}', or ']'.", '/')
	}
}

func (r *jdocReader) enter(kind string) {
	if r.depth >= jdocMaxDepth {
		r.fail(fmt.Sprintf("The maximum configured depth of %d has been exceeded. Cannot read next JSON %s.", jdocMaxDepth, kind))
	}
	r.depth++
	r.advance(1)
}

// separator reads what follows a member or an item: true for a comma with another one behind it, false for
// the closing bracket (which it consumes).
func (r *jdocReader) separator(closing byte, trailing string) bool {
	r.skipFiller()
	if r.eof() {
		r.fail(jdocOpenAtEnd)
	}
	switch b := r.data[r.pos]; b {
	case ',':
		r.advance(1)
		const missing = "Expected start of a property name or value, but instead reached end of data."
		if r.eof() {
			r.column--
			r.fail(missing)
		}
		r.skipFiller()
		if r.eof() {
			r.fail(missing)
		}
		if r.data[r.pos] != closing {
			return true
		}
		if !r.options.trailingCommas {
			r.fail(trailing)
		}
		r.advance(1)
		return false
	case closing:
		r.advance(1)
		return false
	case '}', ']':
		r.failByte("'%s' is invalid without a matching open.", b)
	default:
		r.failByte("'%s' is invalid after a value. Expected either ',', '}', or ']'.", b)
	}
	return false
}

func (r *jdocReader) object(element *jdocElement) {
	r.enter("object")
	defer func() { r.depth-- }()
	r.skipFiller()
	if r.eof() {
		r.fail(jdocOpenAtEnd)
	}
	r.opened()
	if r.data[r.pos] == '}' {
		r.advance(1)
		return
	}
	for {
		if b := r.data[r.pos]; b != '"' {
			r.failByte("'%s' is an invalid start of a property name. Expected a '\"'.", b)
		}
		name := r.str()
		r.skipSpace()
		if r.eof() {
			r.fail("Expected a value, but instead reached end of data.")
		}
		if b := r.data[r.pos]; b != ':' {
			r.failByte("'%s' is invalid after a property name. Expected a ':'.", b)
		}
		r.advance(1)
		r.skipSpace()
		r.opened()
		element.members = append(element.members, jdocMember{name, r.value(false)})
		if !r.separator('}', "The JSON object contains a trailing comma at the end which is not supported in this mode. Change the reader options.") {
			return
		}
	}
}

func (r *jdocReader) array(element *jdocElement) {
	r.enter("array")
	defer func() { r.depth-- }()
	r.skipFiller()
	if r.eof() {
		r.fail(jdocOpenAtEnd)
	}
	r.opened()
	if r.data[r.pos] == ']' {
		r.advance(1)
		return
	}
	for {
		element.items = append(element.items, r.value(false))
		if !r.separator(']', "The JSON array contains a trailing comma at the end which is not supported in this mode. Change the reader options.") {
			return
		}
	}
}

func (r *jdocReader) literal(word string) {
	rest := r.data[r.pos:]
	if strings.HasPrefix(rest, word) {
		r.advance(len(word))
		return
	}
	for index := 1; index < len(word); index++ {
		if index >= len(rest) || rest[index] != word[index] {
			r.column += index
			break
		}
	}
	r.fail(fmt.Sprintf("'%s' is an invalid JSON literal. Expected the literal '%s'.", rest, word))
}

// number reads a number token; the byte that breaks it is reported where Utf8JsonReader reports it.
func (r *jdocReader) number() string {
	start := r.pos
	digits := func() {
		for !r.eof() && r.data[r.pos] >= '0' && r.data[r.pos] <= '9' {
			r.advance(1)
		}
	}
	required := func(after string) {
		if r.eof() {
			r.fail("Expected a digit ('0'-'9'), but instead reached end of data.")
		}
		if b := r.data[r.pos]; b < '0' || b > '9' {
			r.failByte("'%s' is invalid within a number, immediately after "+after+". Expected a digit ('0'-'9').", b)
		}
	}
	ended := func() bool { return r.eof() || strings.IndexByte(",}] \n\r\t/", r.data[r.pos]) >= 0 }
	const sign = "a sign character ('+' or '-')"
	if r.data[r.pos] == '-' {
		r.advance(1)
		required(sign)
	}
	if r.data[r.pos] == '0' {
		r.advance(1)
		if ended() {
			return r.data[start:r.pos]
		}
		if b := r.data[r.pos]; b >= '0' && b <= '9' {
			r.failByte("Invalid leading zero before '%s'.", b)
		}
	} else {
		digits()
		if ended() {
			return r.data[start:r.pos]
		}
	}
	b := r.data[r.pos]
	if b != '.' && b != 'e' && b != 'E' {
		r.failByte("'%s' is an invalid end of a number. Expected a delimiter.", b)
	}
	if b == '.' {
		r.advance(1)
		required("a decimal point ('.')")
		digits()
		if ended() {
			return r.data[start:r.pos]
		}
		if b = r.data[r.pos]; b != 'e' && b != 'E' {
			r.failByte("'%s' is an invalid end of a number. Expected 'E' or 'e'.", b)
		}
	}
	r.advance(1)
	if !r.eof() && (r.data[r.pos] == '+' || r.data[r.pos] == '-') {
		r.advance(1)
	}
	required(sign)
	digits()
	if !ended() {
		r.failByte("'%s' is an invalid end of a number. Expected a delimiter.", r.data[r.pos])
	}
	return r.data[start:r.pos]
}

// str reads a string token and returns it unescaped.
func (r *jdocReader) str() string {
	r.advance(1)
	var text strings.Builder
	for {
		if r.eof() {
			r.fail("Expected end of string, but instead reached end of data.")
		}
		b := r.data[r.pos]
		switch {
		case b == '"':
			r.advance(1)
			return text.String()
		case b < 0x20:
			r.failByte("'%s' is invalid within a JSON string. The string should be correctly escaped.", b)
		case b != '\\':
			text.WriteByte(b)
			r.advance(1)
		default:
			r.advance(1)
			if r.eof() {
				r.fail("Expected end of string, but instead reached end of data.")
			}
			r.escape(&text)
		}
	}
}

func (r *jdocReader) escape(text *strings.Builder) {
	b := r.data[r.pos]
	if b == 'u' {
		r.advance(1)
		unit := r.hex()
		if utf16.IsSurrogate(unit) {
			// A pair is one character; GetString throws on a lone surrogate, which no page body needs.
			if strings.HasPrefix(r.data[r.pos:], `\u`) && unit < 0xDC00 && len(r.data) >= r.pos+6 {
				if low, err := strconv.ParseUint(r.data[r.pos+2:r.pos+6], 16, 32); err == nil && low >= 0xDC00 && low <= 0xDFFF {
					r.advance(6)
					text.WriteRune(utf16.DecodeRune(unit, rune(low)))
					return
				}
			}
			unit = utf8.RuneError
		}
		text.WriteRune(unit)
		return
	}
	index := strings.IndexByte(`"nrt/\bf`, b)
	if index < 0 {
		r.failByte("'%s' is an invalid escapable character within a JSON string. The string should be correctly escaped.", b)
	}
	text.WriteByte("\"\n\r\t/\\\b\f"[index])
	r.advance(1)
}

func (r *jdocReader) hex() rune {
	var unit rune
	for count := 0; count < 4; count++ {
		if r.eof() {
			r.fail("Expected end of string, but instead reached end of data.")
		}
		digit := strings.IndexByte("0123456789abcdef", r.data[r.pos]|0x20)
		if digit < 0 || r.data[r.pos] < '0' {
			r.failByte(`'%s' is not a hex digit following '\u' within a JSON string. The string should be correctly escaped.`, r.data[r.pos])
		}
		unit = unit<<4 | rune(digit)
		r.advance(1)
	}
	return unit
}
