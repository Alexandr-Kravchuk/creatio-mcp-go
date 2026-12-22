package creatio

// Newtonsoft's JToken.Parse, JObject.Parse and JArray.Parse as clio's page checks call them on text an agent
// wrote: comments, single quotes, unquoted names, repeated and trailing commas, NaN, undefined, hexadecimal
// and octal numbers are all accepted, a string that looks like an ISO date becomes a date, and an error names
// the path, the line and the position. The rest of the package reads JSON clio already normalised and uses
// parseJNode.

import (
	"bytes"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
)

// The JTokenType values jnode has no kind for. No page rule writes them; they decide which values are not
// strings, objects or arrays.
const (
	pageCheckDate        jsonKind = iota + 64 // text is the date as JSON shows it, without quotes
	pageCheckUndefined                        // undefined, or a missing value between two commas
	pageCheckConstructor                      // new Name(...): text is the name, items are the arguments
)

// pageCheckJSONError is Newtonsoft's JsonReaderException.
type pageCheckJSONError struct{ message string }

func (e *pageCheckJSONError) Error() string { return e.message }

const (
	pageCheckAnyRoot    = "JToken"
	pageCheckObjectRoot = "JObject"
	pageCheckArrayRoot  = "JArray"
)

func pageCheckParseObject(text string) (*jnode, error) {
	return pageCheckParse(text, pageCheckObjectRoot)
}
func pageCheckParseArray(text string) (*jnode, error) {
	return pageCheckParse(text, pageCheckArrayRoot)
}
func pageCheckParseAny(text string) (*jnode, error) { return pageCheckParse(text, pageCheckAnyRoot) }

func pageCheckParse(text, root string) (node *jnode, err error) {
	reader := &pageCheckReader{text: utf16.Encode([]rune(text)), line: 1, token: pageCheckNone}
	defer func() {
		if fault := recover(); fault != nil {
			typed, ok := fault.(*pageCheckJSONError)
			if !ok {
				panic(fault)
			}
			node, err = nil, typed
		}
	}()
	node = reader.root(root)
	for reader.read() {
	}
	return node, nil
}

// pageCheckTokenType is JsonToken; the names occur in error texts.
type pageCheckTokenType string

const (
	pageCheckNone             pageCheckTokenType = "None"
	pageCheckStartObject      pageCheckTokenType = "StartObject"
	pageCheckStartArray       pageCheckTokenType = "StartArray"
	pageCheckStartConstructor pageCheckTokenType = "StartConstructor"
	pageCheckEndObject        pageCheckTokenType = "EndObject"
	pageCheckEndArray         pageCheckTokenType = "EndArray"
	pageCheckEndConstructor   pageCheckTokenType = "EndConstructor"
	pageCheckPropertyName     pageCheckTokenType = "PropertyName"
	pageCheckComment          pageCheckTokenType = "Comment"
)

// pageCheckContainers maps the opening and closing tokens to JsonContainerType.
var pageCheckContainers = map[pageCheckTokenType]string{
	pageCheckStartObject: "Object", pageCheckStartArray: "Array", pageCheckStartConstructor: "Constructor",
	pageCheckEndObject: "Object", pageCheckEndArray: "Array", pageCheckEndConstructor: "Constructor",
}

func (t pageCheckTokenType) starts() bool {
	return t == pageCheckStartObject || t == pageCheckStartArray || t == pageCheckStartConstructor
}

type pageCheckState int

const (
	pageCheckAtStart pageCheckState = iota
	pageCheckAtOpening
	pageCheckAtProperty
	pageCheckInside
	pageCheckAfterValue
	pageCheckFinished
)

// pageCheckPosition is JsonPosition: one step of the path an error names.
type pageCheckPosition struct {
	container string // "" outside any container
	index     int
	name      string
}

// pageCheckReader is JsonTextReader over the whole text.
type pageCheckReader struct {
	text            []uint16
	pos             int
	line, lineStart int
	ended           bool // a look-ahead has reached the end, after which trailing text goes unnoticed
	state           pageCheckState
	token           pageCheckTokenType
	name            string
	value           *jnode
	stack           []pageCheckPosition
	here            pageCheckPosition
}

const pageCheckMaxDepth = 64

func (r *pageCheckReader) fail(format string, args ...any) {
	message := strings.TrimFunc(fmt.Sprintf(format, args...), dotnetIsWhiteSpace)
	if !strings.HasSuffix(message, ".") {
		message += "."
	}
	line := r.line
	if r.state == pageCheckAtStart && r.pos == r.lineStart && r.token != pageCheckComment {
		line = 0
	}
	panic(&pageCheckJSONError{fmt.Sprintf("%s Path '%s', line %d, position %d.", message, r.path(), line, r.pos-r.lineStart)})
}

func (r *pageCheckReader) path() string {
	if r.here.container == "" {
		return ""
	}
	var path strings.Builder
	positions := r.stack
	if r.state != pageCheckAtOpening {
		positions = append(positions[:len(positions):len(positions)], r.here)
	}
	for _, position := range positions {
		switch {
		case position.container != "Object":
			fmt.Fprintf(&path, "[%d]", position.index)
		case strings.ContainsAny(position.name, ". '/\"[]()\t\n\r\f\b\\\u0085\u2028\u2029"):
			path.WriteString("['" + pageCheckEscape(position.name, '\'') + "']")
		default:
			if path.Len() > 0 {
				path.WriteByte('.')
			}
			path.WriteString(position.name)
		}
	}
	return path.String()
}

// at is the character at a position; 0 also stands for the end of the text.
func (r *pageCheckReader) at(pos int) uint16 {
	if pos < len(r.text) {
		return r.text[pos]
	}
	return 0
}

// ensure is EnsureChars: whether the character at the offset exists.
func (r *pageCheckReader) ensure(offset int) bool {
	if r.pos+offset < len(r.text) {
		return true
	}
	r.ended = true
	return false
}

func (r *pageCheckReader) slice(from, to int) string { return string(utf16.Decode(r.text[from:to])) }

func pageCheckChar(c uint16) string { return string(rune(c)) }

func pageCheckWhite(c uint16) bool { return dotnetIsWhiteSpace(rune(c)) }

// blank consumes one white-space or NUL character, counting lines; it reports whether there was one.
func (r *pageCheckReader) blank() bool {
	switch c := r.at(r.pos); {
	case c == 0:
		if r.pos >= len(r.text) {
			r.ended = true
			return false
		}
		r.pos++
	case c == '\r':
		r.carriageReturn()
	case c == '\n':
		r.lineFeed()
	case pageCheckWhite(c):
		r.pos++
	default:
		return false
	}
	return true
}

func (r *pageCheckReader) lineFeed() { r.pos++; r.newLine() }
func (r *pageCheckReader) newLine()  { r.line++; r.lineStart = r.pos }

func (r *pageCheckReader) carriageReturn() {
	r.pos++
	if r.ensure(1) && r.at(r.pos) == '\n' {
		r.pos++
	}
	r.newLine()
}

func (r *pageCheckReader) skipBlanks() {
	for r.blank() {
	}
}

func (r *pageCheckReader) depth() int {
	if r.token.starts() || r.here.container == "" {
		return len(r.stack)
	}
	return len(r.stack) + 1
}

func (r *pageCheckReader) countValue() {
	if r.here.container == "Array" || r.here.container == "Constructor" {
		r.here.index++
	}
}

// finishValue is SetPostValueState.
func (r *pageCheckReader) finishValue() {
	r.state = pageCheckFinished
	if r.here.container != "" {
		r.state = pageCheckAfterValue
	}
}

func (r *pageCheckReader) scalar(node *jnode) {
	r.token, r.value = "Value", node
	r.finishValue()
	r.countValue()
}

func (r *pageCheckReader) open(token pageCheckTokenType) {
	r.token, r.state = token, pageCheckAtOpening
	r.countValue()
	outer := r.here
	r.here = pageCheckPosition{container: pageCheckContainers[token], index: -1}
	if outer.container == "" {
		return
	}
	r.stack = append(r.stack, outer)
	if len(r.stack)+1 > pageCheckMaxDepth {
		r.fail("The reader's MaxDepth of %d has been exceeded.", pageCheckMaxDepth)
	}
}

func (r *pageCheckReader) close(token pageCheckTokenType) {
	r.token = token
	closed := r.here.container
	if n := len(r.stack); n > 0 {
		r.here, r.stack = r.stack[n-1], r.stack[:n-1]
	} else {
		r.here = pageCheckPosition{}
	}
	if pageCheckContainers[token] != closed {
		if closed == "" {
			closed = "None"
		}
		r.fail("JsonToken %s is not valid for closing JsonType %s.", token, closed)
	}
	r.finishValue()
}

// read is Read(): the next token, or false at the end of the text.
func (r *pageCheckReader) read() bool {
	for {
		switch r.state {
		case pageCheckAfterValue:
			if r.afterValue() {
				return true
			}
		case pageCheckFinished:
			r.skipBlanks()
			if r.ended {
				r.token = pageCheckNone
				return false
			}
			if r.at(r.pos) != '/' {
				r.fail("Additional text encountered after finished reading JSON content: %s.", pageCheckChar(r.at(r.pos)))
			}
			r.comment()
			return true
		case pageCheckAtOpening, pageCheckInside:
			if r.here.container == "Object" {
				return r.member()
			}
			return r.readValue()
		default:
			return r.readValue()
		}
	}
}

// afterValue is ParsePostValue: a closing bracket or a comment is a token, a comma or the end is not.
func (r *pageCheckReader) afterValue() bool {
	for {
		if r.blank() {
			continue
		}
		c := r.at(r.pos)
		if c == 0 {
			r.state = pageCheckFinished
			return false
		}
		switch c {
		case '}', ']', ')':
			r.closing(c)
			return true
		case '/':
			r.comment()
			return true
		case ',':
			r.pos++
			r.state = pageCheckInside
			return false
		}
		r.fail("After parsing a value an unexpected character was encountered: %s.", pageCheckChar(c))
	}
}

func (r *pageCheckReader) closing(c uint16) {
	r.pos++
	switch c {
	case '}':
		r.close(pageCheckEndObject)
	case ']':
		r.close(pageCheckEndArray)
	default:
		r.close(pageCheckEndConstructor)
	}
}

// member is ParseObject and ParseProperty.
func (r *pageCheckReader) member() bool {
	r.skipBlanks()
	c := r.at(r.pos)
	switch {
	case c == 0:
		return false
	case c == '}':
		r.closing(c)
		return true
	case c == '/':
		r.comment()
		return true
	case c == '"' || c == '\'':
		r.pos++
		r.name = r.quoted(c)
	case !pageCheckIdentifier(c):
		r.fail("Invalid property identifier character: %s.", pageCheckChar(c))
	default:
		r.name = r.identifier()
	}
	r.skipBlanks()
	if c := r.at(r.pos); c != ':' {
		r.fail("Invalid character after parsing property name. Expected ':' but got: %s.", pageCheckChar(c))
	}
	r.pos++
	r.token, r.state, r.here.name = pageCheckPropertyName, pageCheckAtProperty, r.name
	return true
}

func pageCheckIdentifier(c uint16) bool {
	return pageCheckLetterOrDigit(c) || c == '_' || c == '$'
}

func pageCheckLetterOrDigit(c uint16) bool {
	return unicode.IsLetter(rune(c)) || unicode.Is(unicode.Nd, rune(c))
}

func (r *pageCheckReader) identifier() string {
	start := r.pos
	for {
		c := r.at(r.pos)
		switch {
		case pageCheckIdentifier(c):
			r.pos++
		case c == 0 && r.pos >= len(r.text):
			r.ended = true
			r.fail("Unexpected end while parsing unquoted property name.")
		case c == 0 || pageCheckWhite(c) || c == ':':
			return r.slice(start, r.pos)
		default:
			r.fail("Invalid JavaScript property identifier character: %s.", pageCheckChar(c))
		}
	}
}

// readValue is ParseValue.
func (r *pageCheckReader) readValue() bool {
	r.skipBlanks()
	switch c := r.at(r.pos); c {
	case 0:
		return false
	case '"', '\'':
		r.pos++
		start := r.pos
		text := r.quoted(c)
		if slices.Contains(r.text[start:r.pos], '\\') {
			start = 0 // a string with an escape is read from a buffer of its own
		}
		if date, ok := pageCheckReadDate(text, start); ok {
			r.scalar(&jnode{kind: pageCheckDate, text: date})
		} else {
			r.scalar(newString(text))
		}
	case 't':
		r.literal("true", "boolean", newBool(true))
	case 'f':
		r.literal("false", "boolean", newBool(false))
	case 'u':
		r.literal("undefined", "undefined", &jnode{kind: pageCheckUndefined})
	case 'N':
		r.literal("NaN", "NaN", &jnode{kind: jkFloat, text: "NaN"})
	case 'I':
		r.literal("Infinity", "Infinity", &jnode{kind: jkFloat, text: "Infinity"})
	case 'n':
		if !r.ensure(1) {
			r.pos++
			r.fail("Unexpected end when reading JSON.")
		}
		switch r.at(r.pos + 1) {
		case 'u':
			r.literal("null", "null", jsonNullNode())
		case 'e':
			r.constructor()
		default:
			r.unexpected(c)
		}
	case '-':
		if r.ensure(1) && r.at(r.pos+1) == 'I' {
			r.literal("-Infinity", "-Infinity", &jnode{kind: jkFloat, text: "-Infinity"})
		} else {
			r.number()
		}
	case '/':
		r.comment()
	case '{':
		r.pos++
		r.open(pageCheckStartObject)
	case '[':
		r.pos++
		r.open(pageCheckStartArray)
	case ']', ')':
		r.closing(c)
	case ',':
		r.scalar(&jnode{kind: pageCheckUndefined})
	default:
		if c != '.' && !unicode.IsNumber(rune(c)) {
			r.unexpected(c)
		}
		r.number()
	}
	return true
}

func (r *pageCheckReader) unexpected(c uint16) {
	r.fail("Unexpected character encountered while parsing value: %s.", pageCheckChar(c))
}

func (r *pageCheckReader) literal(word, what string, node *jnode) {
	if !r.match(word) {
		r.fail("Error parsing %s value.", what)
	}
	r.scalar(node)
}

// match is MatchValueWithTrailingSeparator.
func (r *pageCheckReader) match(word string) bool {
	if !r.ensure(len(word) - 1) {
		r.pos = len(r.text)
		r.fail("Unexpected end when reading JSON.")
	}
	for index := range len(word) {
		if r.at(r.pos+index) != uint16(word[index]) {
			r.pos += index
			return false
		}
	}
	r.pos += len(word)
	if !r.ensure(0) {
		return true
	}
	switch c := r.at(r.pos); c {
	case ',', ']', '}', 0:
		return true
	case '/':
		return r.ensure(1) && (r.at(r.pos+1) == '*' || r.at(r.pos+1) == '/')
	case ')':
		return r.here.container == "Constructor" && (r.state == pageCheckAtOpening || r.state == pageCheckInside)
	default:
		return pageCheckWhite(c)
	}
}

func (r *pageCheckReader) constructor() {
	if !r.match("new") {
		r.fail("Unexpected content while parsing JSON.")
	}
	r.skipBlanks()
	start := r.pos
	for pageCheckLetterOrDigit(r.at(r.pos)) {
		r.pos++
	}
	end := r.pos
	if c := r.at(end); c != '(' && !r.blank() {
		if c == 0 {
			r.fail("Unexpected end while parsing constructor.")
		}
		r.fail("Unexpected character while parsing constructor: %s.", pageCheckChar(c))
	}
	if start == end {
		r.fail("Empty constructor name.")
	}
	r.name = r.slice(start, end)
	r.skipBlanks()
	if c := r.at(r.pos); c != '(' {
		r.fail("Unexpected character while parsing constructor: %s.", pageCheckChar(c))
	}
	r.pos++
	r.open(pageCheckStartConstructor)
}

// comment is ParseComment; a line comment ends before the line break.
func (r *pageCheckReader) comment() {
	r.pos++
	if !r.ensure(1) {
		r.fail("Unexpected end while parsing comment.")
	}
	kind := r.at(r.pos)
	if kind != '*' && kind != '/' {
		r.fail("Error parsing comment. Expected: *, got %s.", pageCheckChar(kind))
	}
	r.pos++
	for {
		c := r.at(r.pos)
		switch {
		case r.pos >= len(r.text):
			r.ended = true
			if kind == '*' {
				r.fail("Unexpected end while parsing comment.")
			}
			r.token = pageCheckComment
			return
		case kind == '/' && (c == '\r' || c == '\n'):
			r.token = pageCheckComment
			return
		case c == '\r':
			r.carriageReturn()
		case c == '\n':
			r.lineFeed()
		case c == '*':
			r.pos++
			if kind == '*' && r.ensure(0) && r.at(r.pos) == '/' {
				r.token = pageCheckComment
				r.pos++
				return
			}
		default:
			r.pos++
		}
	}
}

// quoted reads a string whose opening quote is behind the reader; a lone surrogate escape becomes U+FFFD.
func (r *pageCheckReader) quoted(quote uint16) string {
	var units []uint16
	for {
		if r.pos >= len(r.text) {
			r.ended = true
			r.fail("Unterminated string. Expected delimiter: %s.", pageCheckChar(quote))
		}
		switch c := r.at(r.pos); c {
		case quote:
			r.pos++
			return string(utf16.Decode(units))
		case '\\':
			r.pos++
			units = r.escape(units, quote)
		case '\r', '\n':
			from := r.pos
			if c == '\r' {
				r.carriageReturn()
			} else {
				r.lineFeed()
			}
			units = append(units, r.text[from:r.pos]...)
		default:
			units = append(units, c)
			r.pos++
		}
	}
}

var pageCheckEscapes = map[uint16]uint16{'b': '\b', 't': '\t', 'n': '\n', 'f': '\f', 'r': '\r', '\\': '\\', '"': '"', '\'': '\'', '/': '/'}

func (r *pageCheckReader) escape(units []uint16, quote uint16) []uint16 {
	if !r.ensure(0) {
		r.fail("Unterminated string. Expected delimiter: %s.", pageCheckChar(quote))
	}
	c := r.at(r.pos)
	r.pos++
	if plain, ok := pageCheckEscapes[c]; ok {
		return append(units, plain)
	}
	if c != 'u' {
		r.fail("Bad JSON escape sequence: \\%s.", pageCheckChar(c))
	}
	const replacement = 0xFFFD
	unit := r.hex()
	for pageCheckIsHigh(unit) {
		if !r.ensure(2) || r.at(r.pos) != '\\' || r.at(r.pos+1) != 'u' {
			return append(units, replacement)
		}
		r.pos += 2
		next := r.hex()
		if pageCheckIsLow(next) {
			return append(units, unit, next)
		}
		units = append(units, replacement)
		if !pageCheckIsHigh(next) {
			return append(units, next)
		}
		unit = next
	}
	if pageCheckIsLow(unit) {
		unit = replacement
	}
	return append(units, unit)
}

func pageCheckIsHigh(unit uint16) bool { return unit >= 0xD800 && unit < 0xDC00 }
func pageCheckIsLow(unit uint16) bool  { return unit >= 0xDC00 && unit < 0xE000 }

func (r *pageCheckReader) hex() uint16 {
	if !r.ensure(4) {
		r.fail("Unexpected end while parsing Unicode escape sequence.")
	}
	digits := r.slice(r.pos, r.pos+4)
	value, err := strconv.ParseUint(digits, 16, 16)
	if err != nil {
		r.fail("Invalid Unicode escape sequence: \\u%s.", digits)
	}
	r.pos += 4
	return uint16(value)
}

func (r *pageCheckReader) number() {
	start := r.pos
	for {
		c := r.at(r.pos)
		if c < 0x80 && strings.IndexByte("+-.0123456789ABCDEFXabcdefx", byte(c)) >= 0 && c != 0 {
			r.pos++
			continue
		}
		if c == 0 && r.pos >= len(r.text) {
			r.ended = true
		}
		if c != 0 && !pageCheckWhite(c) && c != ',' && c != '}' && c != ']' && c != ')' && c != '/' {
			r.fail("Unexpected character encountered while parsing number: %s.", pageCheckChar(c))
		}
		break
	}
	text := r.slice(start, r.pos)
	r.finishValue()
	r.countValue()
	node, problem := pageCheckNumber(text)
	if node == nil {
		r.fail(problem, text)
	}
	r.token, r.value = "Value", node
}

// pageCheckNumber is ParseReadNumber: a leading zero means hexadecimal or octal, an integer beyond 64 bits is
// a BigInteger (marked by flag), and everything else is a double.
func pageCheckNumber(text string) (*jnode, string) {
	const invalid = "Input string '%s' is not a valid number."
	if len(text) > 1 && text[0] == '0' && strings.IndexByte(".eE", text[1]) < 0 {
		digits, base := text, 8
		if text[1] == 'x' || text[1] == 'X' {
			digits, base = text[2:], 16
		}
		value, err := strconv.ParseUint(digits, base, 64)
		if err != nil {
			return nil, invalid
		}
		return &jnode{kind: jkInteger, text: strconv.FormatInt(int64(value), 10)}, ""
	}
	digits := strings.TrimPrefix(text, "-")
	if digits != "" && strings.Trim(digits, "0123456789") == "" {
		value, err := strconv.ParseInt(text, 10, 64)
		if err == nil && len(digits) <= 19 {
			return &jnode{kind: jkInteger, text: strconv.FormatInt(value, 10)}, ""
		}
		if len(text) > 380 {
			return nil, "JSON integer %s is too large to parse."
		}
		large, _ := new(big.Int).SetString(text, 10)
		return &jnode{kind: jkInteger, text: large.String(), flag: true}, ""
	}
	if strings.ContainsAny(text, "xXaAbBcCdDfF") {
		return nil, invalid
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil && !math.IsInf(value, 0) {
		return nil, invalid
	}
	return &jnode{kind: jkFloat, text: pageCheckDouble(value)}, ""
}

// pageCheckDouble is a double as Newtonsoft's writer shows it: .NET's text, with ".0" when that reads as an
// integer.
func pageCheckDouble(value float64) string {
	text := pageCheckDoubleText(value)
	if strings.ContainsAny(text, ".ENy") {
		return text
	}
	return text + ".0"
}

// pageCheckDoubleText is double.ToString(): the shortest digits that read back, scientific below 1E-05 and
// where the integer part is longer than those digits and than 15.
func pageCheckDoubleText(value float64) string {
	switch {
	case math.IsNaN(value):
		return "NaN"
	case math.IsInf(value, 0):
		return strings.TrimPrefix(strconv.FormatFloat(value, 'f', -1, 64), "+") + "inity"
	}
	text := strconv.FormatFloat(value, 'E', -1, 64)
	mantissa, power, _ := strings.Cut(text, "E")
	digits := len(strings.Trim(strings.Replace(mantissa, ".", "", 1), "-"))
	exponent, _ := strconv.Atoi(power)
	if value == 0 || exponent >= -4 && exponent+1 <= max(digits, 15) {
		return strconv.FormatFloat(value, 'f', -1, 64)
	}
	return fmt.Sprintf("%sE%+03d", mantissa, exponent)
}

// root reads the document as JToken.Load, JObject.Load and JArray.Load do.
func (r *pageCheckReader) root(kind string) *jnode {
	if !r.read() {
		r.fail("Error reading %s from JsonReader.", kind)
	}
	if kind == pageCheckAnyRoot {
		switch {
		case r.token == pageCheckComment:
			return &jnode{kind: pageCheckUndefined}
		case r.token == pageCheckStartObject:
			kind = pageCheckObjectRoot
		case r.token == pageCheckStartArray:
			kind = pageCheckArrayRoot
		case r.token == pageCheckStartConstructor:
			kind = "JConstructor"
		case r.token == "Value":
			return r.value
		default:
			r.fail("Error reading JToken from JsonReader. Unexpected token: %s", r.token)
		}
		return r.load(kind)
	}
	for r.token == pageCheckComment && r.read() {
	}
	expected, noun := pageCheckStartObject, "an object"
	if kind == pageCheckArrayRoot {
		expected, noun = pageCheckStartArray, "an array"
	}
	if r.token != expected {
		r.fail("Error reading %s from JsonReader. Current JsonReader item is not %s: %s", kind, noun, r.tokenName())
	}
	return r.load(kind)
}

// tokenName is the JsonToken of the current token: a scalar's own name.
func (r *pageCheckReader) tokenName() string {
	if r.token != "Value" {
		return string(r.token)
	}
	switch r.value.kind {
	case jkNull:
		return "Null"
	case jkBool:
		return "Boolean"
	case jkInteger:
		return "Integer"
	case jkFloat:
		return "Float"
	case pageCheckDate:
		return "Date"
	case pageCheckUndefined:
		return "Undefined"
	}
	return "String"
}

// load reads a container's content (JContainer.ReadTokenFrom); a repeated member replaces the value in place.
func (r *pageCheckReader) load(kind string) *jnode {
	depth := r.depth()
	root := r.container()
	if !r.read() {
		r.fail("Error reading %s from JsonReader.", kind)
	}
	open, names := []*jnode{root}, []string{""}
	add := func(node *jnode) {
		last := len(open) - 1
		if open[last].kind == jkObject {
			open[last].set(names[last], node)
		} else {
			open[last].items = append(open[last].items, node)
		}
	}
	for {
		switch {
		case r.token.starts():
			node := r.container()
			add(node)
			open, names = append(open, node), append(names, "")
		case r.token == pageCheckEndObject, r.token == pageCheckEndArray, r.token == pageCheckEndConstructor:
			if len(open) == 1 {
				return root
			}
			open, names = open[:len(open)-1], names[:len(names)-1]
		case r.token == pageCheckPropertyName:
			names[len(names)-1] = r.name
		case r.token == "Value":
			add(r.value)
		}
		if !r.read() {
			break
		}
	}
	if r.depth() > depth {
		r.fail("Unexpected end of content while loading %s.", kind)
	}
	return root
}

func (r *pageCheckReader) container() *jnode {
	switch r.token {
	case pageCheckStartObject:
		return newObject()
	case pageCheckStartArray:
		return newArray()
	}
	return &jnode{kind: pageCheckConstructor, text: r.name}
}

// pageCheckReadDate is DateTimeUtils.TryParseDateTime: the ISO form with a 'T' and seconds, or /Date(ms)/. A
// date with an offset is kept in the time zone of this machine, as clio keeps it.
func pageCheckReadDate(text string, start int) (string, bool) {
	if len(text) < 9 || len(text) > 40 || !strings.HasPrefix(text, "/Date(") && (text[0] < '0' || text[0] > '9') {
		return "", false
	}
	if text[0] == '/' {
		return pageCheckReadScriptDate(text, start)
	}
	if len(text) < 19 || text[10] != 'T' || text[4] != '-' || text[7] != '-' || text[13] != ':' || text[16] != ':' {
		return "", false
	}
	number := func(from, to int) int {
		value, err := strconv.ParseUint(text[from:to], 10, 32)
		if err != nil || strings.ContainsAny(text[from:to], "+_") {
			return -1
		}
		return int(value)
	}
	year, month, day := number(0, 4), number(5, 7), number(8, 10)
	hour, minute, second := number(11, 13), number(14, 16), number(17, 19)
	if year < 1 || month < 1 || month > 12 || day < 1 || day > time.Date(year, time.Month(month)+1, 0, 0, 0, 0, 0, time.UTC).Day() ||
		hour < 0 || hour > 24 || minute < 0 || minute > 59 || second < 0 || second > 59 || hour == 24 && minute+second != 0 {
		return "", false
	}
	rest, nanoseconds := text[19:], 0
	if strings.HasPrefix(rest, ".") {
		digits := 0
		for digits < 7 && digits+1 < len(rest) && rest[digits+1] >= '0' && rest[digits+1] <= '9' {
			digits++
			nanoseconds = nanoseconds*10 + int(rest[digits]-'0')
		}
		if digits == 0 {
			return "", false
		}
		rest = rest[digits+1:]
		for ; digits < 9; digits++ {
			nanoseconds *= 10
		}
		if hour == 24 && nanoseconds != 0 {
			return "", false
		}
	}
	moment := time.Date(year, time.Month(month), day, hour, minute, second, nanoseconds, time.UTC)
	const plain = "2006-01-02T15:04:05.9999999"
	if rest == "Z" || rest == "z" {
		return moment.Format(plain) + "Z", true
	}
	offset, zoned, ok := pageCheckDateZone(rest)
	if ok && zoned {
		return moment.Add(-offset).Local().Format(plain + "-07:00"), true
	}
	return moment.Format(plain), ok
}

// pageCheckDateZone is DateTimeParser.ParseZone: +hh, +hhmm or +hh:mm. Minutes without a signed hour are
// accepted and mean nothing.
func pageCheckDateZone(zone string) (offset time.Duration, zoned, ok bool) {
	digits := func(from int) (int, bool) {
		if from+2 > len(zone) || strings.Trim(zone[from:from+2], "0123456789") != "" {
			return 0, false
		}
		value, _ := strconv.Atoi(zone[from : from+2])
		return value, true
	}
	at := 0
	if hours, ok := digits(1); ok && (zone[0] == '+' || zone[0] == '-') {
		offset, zoned, at = time.Duration(hours)*time.Hour, true, 3
	}
	if at < len(zone) && zone[at] == ':' {
		at++
	}
	if minutes, ok := digits(at); ok {
		offset += time.Duration(minutes) * time.Minute
		at += 2
	}
	if zoned && zone[0] == '-' {
		offset = -offset
	}
	return offset, zoned, at == len(zone)
}

// pageCheckReadScriptDate reads /Date(milliseconds+hhmm)/. The offset only has to be there: its value is not
// used. Newtonsoft compares the length of the string with a position in the whole text, so the minutes of a
// string further on are not looked at; start is where the string begins.
func pageCheckReadScriptDate(text string, start int) (string, bool) {
	inner, ok := strings.CutSuffix(strings.TrimPrefix(text, "/Date("), ")/")
	if !ok || strings.HasPrefix(inner, "+") {
		return "", false
	}
	const head = len("/Date(")
	at := strings.IndexByte(inner[min(1, len(inner)):], '+')
	if at < 0 {
		at = strings.IndexByte(inner[min(1, len(inner)):], '-')
	}
	if at >= 0 {
		sign := head + 1 + at
		if !pageCheckIsPair(text[sign+1:]) || len(text)-(sign+start) > 5 && !pageCheckIsPair(text[sign+3:]) {
			return "", false
		}
		inner = inner[:at+1]
	}
	milliseconds, err := strconv.ParseInt(inner, 10, 64)
	if err != nil {
		return "", false
	}
	// DateTime counts 100-nanosecond ticks from year 1 to year 9999; the multiplication may wrap around.
	const epoch, last = 621355968000000000, 3155378975999999999
	ticks := milliseconds*10000 + epoch
	if ticks < 0 || ticks > last {
		panic(pageRuleException{"ArgumentOutOfRangeException", "Ticks must be between DateTime.MinValue.Ticks and DateTime.MaxValue.Ticks. (Parameter 'ticks')"})
	}
	moment := time.Unix((ticks-epoch)/1e7, (ticks-epoch)%1e7*100).UTC()
	if at < 0 {
		return moment.Format("2006-01-02T15:04:05.9999999") + "Z", true
	}
	return moment.Local().Format("2006-01-02T15:04:05.9999999-07:00"), true
}

// pageCheckEscape is JavaScriptUtils.WriteEscapedJavaScriptString without the delimiters.
func pageCheckEscape(text string, quote rune) string {
	var escaped strings.Builder
	for _, c := range text {
		switch {
		case c == quote || c == '\\':
			escaped.WriteByte('\\')
			escaped.WriteRune(c)
		case c == '\t':
			escaped.WriteString(`\t`)
		case c == '\n':
			escaped.WriteString(`\n`)
		case c == '\r':
			escaped.WriteString(`\r`)
		case c == '\f':
			escaped.WriteString(`\f`)
		case c == '\b':
			escaped.WriteString(`\b`)
		case c < ' ' || c == 0x85 || c == 0x2028 || c == 0x2029:
			fmt.Fprintf(&escaped, `\u%04x`, c)
		default:
			escaped.WriteRune(c)
		}
	}
	return escaped.String()
}

// pageCheckText is JToken.ToString(Formatting.None).
func pageCheckText(node *jnode) string {
	var out bytes.Buffer
	pageCheckWrite(&out, node, "", "")
	return out.String()
}

// pageCheckIndented is JToken.ToString(): two spaces a level and the host's line breaks.
func pageCheckIndented(node *jnode) string {
	var out bytes.Buffer
	pageCheckWrite(&out, node, pageWriteNewLine, "  ")
	return out.String()
}

// pageCheckWrite starts every line with newLine, which grows by indent with each level; both are empty for
// compact text.
func pageCheckWrite(out *bytes.Buffer, node *jnode, newLine, indent string) {
	quoted := func(text string) { out.WriteString(`"` + pageCheckEscape(text, '"') + `"`) }
	deeper := newLine + indent
	list := func(opening, closing byte, count int, item func(index int)) {
		out.WriteByte(opening)
		for index := range count {
			if index > 0 {
				out.WriteByte(',')
			}
			out.WriteString(deeper)
			item(index)
		}
		if count > 0 {
			out.WriteString(newLine)
		}
		out.WriteByte(closing)
	}
	write := func(child *jnode) { pageCheckWrite(out, child, deeper, indent) }
	switch node.kind {
	case jkNull:
		out.WriteString("null")
	case pageCheckUndefined:
		out.WriteString("undefined")
	case jkBool:
		out.WriteString(strconv.FormatBool(node.flag))
	case jkString, pageCheckDate:
		quoted(node.text)
	case jkFloat:
		if strings.ContainsAny(node.text, "Ny") {
			quoted(node.text)
			return
		}
		out.WriteString(node.text)
	case jkObject:
		list('{', '}', len(node.keys), func(index int) {
			quoted(node.keys[index])
			out.WriteByte(':')
			if indent != "" {
				out.WriteByte(' ')
			}
			write(node.props[node.keys[index]])
		})
	case jkArray:
		list('[', ']', len(node.items), func(index int) { write(node.items[index]) })
	case pageCheckConstructor:
		out.WriteString("new " + node.text)
		list('(', ')', len(node.items), func(index int) { write(node.items[index]) })
	default:
		out.WriteString(node.text)
	}
}

// pageCheckIsPair: the text begins with two digits, or with a minus and a digit.
func pageCheckIsPair(text string) bool {
	if len(text) < 2 {
		return false
	}
	_, err := strconv.ParseInt(text[:2], 10, 32)
	return err == nil && text[0] != '+'
}
