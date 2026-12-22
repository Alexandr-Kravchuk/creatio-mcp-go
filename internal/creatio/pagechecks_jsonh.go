package creatio

// JsonhCs 7.8's JsonhReader.ParseElement(text).Value.GetRawText(), which clio runs on the marker sections of a
// web body before Newtonsoft reads them. lenientJSON (get-page) covers the forms Creatio itself writes; an
// agent's body also brings verbatim (@) strings, nested comments, quotes repeated any number of times and a
// braceless object in the place of a value, and each rejection has its own text.

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
)

// pageCheckJSONH returns the first element of the text as compact JSON, or panics with the exception clio's
// caller sees.
func pageCheckJSONH(text string) string {
	reader := &pageCheckJSONHReader{text: utf16.Encode([]rune(text))}
	var out bytes.Buffer
	pageCheckRelaxed(&out, reader.element())
	return out.String()
}

type pageCheckJSONHReader struct {
	text  []uint16
	pos   int
	depth int
}

func pageCheckJSONHFail(message string) {
	panic(pageRuleException{"InvalidOperationException", `Result was error: "` + message + `"`})
}

const (
	pageCheckJSONHReserved  = "\\,:[]{}/#\"'@"
	pageCheckJSONHNewLines  = "\n\r\u2028\u2029"
	pageCheckJSONHTruncated = "Expected token, got end of input"
)

func pageCheckUnitIn(unit uint16, set string) bool { return strings.ContainsRune(set, rune(unit)) }

func (r *pageCheckJSONHReader) eof() bool { return r.pos >= len(r.text) }

// peek is the next character, 0 at the end; the callers that must tell a NUL from the end ask eof.
func (r *pageCheckJSONHReader) peek() uint16 {
	if r.eof() {
		return 0
	}
	return r.text[r.pos]
}

func (r *pageCheckJSONHReader) take(options string) (uint16, bool) {
	if r.eof() || !pageCheckUnitIn(r.text[r.pos], options) {
		return 0, false
	}
	r.pos++
	return r.text[r.pos-1], true
}

func (r *pageCheckJSONHReader) takeOne(option string) bool {
	_, ok := r.take(option)
	return ok
}

// skip passes white space and comments: # and // to the end of the line, /* */, and /=* *=/ with any number
// of equal signs.
func (r *pageCheckJSONHReader) skip() {
	for !r.eof() {
		switch c := r.peek(); {
		case pageCheckWhite(c):
			r.pos++
		case c == '#':
			r.pos++
			r.skipLine()
		case c == '/':
			r.pos++
			r.comment()
		default:
			return
		}
	}
}

func (r *pageCheckJSONHReader) skipLine() {
	for !r.eof() {
		r.pos++
		if pageCheckUnitIn(r.text[r.pos-1], pageCheckJSONHNewLines) {
			return
		}
	}
}

func (r *pageCheckJSONHReader) comment() {
	if r.takeOne("/") {
		r.skipLine()
		return
	}
	marks := 0
	if !r.takeOne("*") {
		if r.peek() != '=' {
			pageCheckJSONHFail("Unexpected `/`")
		}
		for r.takeOne("=") {
			marks++
		}
		if !r.takeOne("*") {
			pageCheckJSONHFail("Expected `*` after start of nesting block comment")
		}
	}
	for !r.eof() {
		r.pos++
		if r.text[r.pos-1] != '*' {
			continue
		}
		found := 0
		for found < marks && r.takeOne("=") {
			found++
		}
		if found == marks && r.takeOne("/") {
			return
		}
	}
	pageCheckJSONHFail("Expected end of block comment, got end of input")
}

func (r *pageCheckJSONHReader) enter() {
	if r.depth++; r.depth > pageCheckMaxDepth {
		pageCheckJSONHFail("Exceeded max depth")
	}
}

// element reads one value; a scalar followed by a colon opens an object without braces, which runs to the end
// of the text.
func (r *pageCheckJSONHReader) element() *jnode {
	r.skip()
	if r.eof() {
		pageCheckJSONHFail(pageCheckJSONHTruncated)
	}
	switch r.peek() {
	case '{':
		r.pos++
		return r.object()
	case '[':
		r.pos++
		return r.array()
	}
	node, name := r.primitive()
	r.skip()
	if !r.takeOne(":") {
		return node
	}
	r.enter()
	object := newObject()
	r.member(object, name)
	for r.skip(); !r.eof(); r.skip() {
		r.member(object, r.memberName())
	}
	r.depth--
	return object
}

func (r *pageCheckJSONHReader) object() *jnode {
	r.enter()
	object := newObject()
	for {
		r.skip()
		if r.eof() {
			pageCheckJSONHFail("Expected `}` to end object, got end of input")
		}
		if r.takeOne("}") {
			r.depth--
			return object
		}
		r.member(object, r.memberName())
	}
}

func (r *pageCheckJSONHReader) memberName() string {
	name := r.str()
	r.skip()
	if !r.takeOne(":") {
		pageCheckJSONHFail("Expected `:` after property name in object")
	}
	return name.text
}

func (r *pageCheckJSONHReader) member(object *jnode, name string) {
	object.set(name, r.element())
	r.skip()
	r.takeOne(",")
}

func (r *pageCheckJSONHReader) array() *jnode {
	r.enter()
	array := newArray()
	for {
		r.skip()
		if r.eof() {
			pageCheckJSONHFail("Expected `]` to end array, got end of input")
		}
		if r.takeOne("]") {
			r.depth--
			return array
		}
		array.items = append(array.items, r.element())
		r.skip()
		r.takeOne(",")
	}
}

// primitive also returns the text the value has as a member name.
func (r *pageCheckJSONHReader) primitive() (*jnode, string) {
	if !pageCheckUnitIn(r.peek(), "+-.0123456789") {
		word := r.str()
		return word.node(), word.text
	}
	start := r.pos
	if !r.number() {
		word := r.quoteless(r.text[start:r.pos], false)
		return word.node(), word.text
	}
	digits := r.text[start:r.pos]
	for !r.eof() && pageCheckWhite(r.peek()) && !pageCheckUnitIn(r.peek(), pageCheckJSONHNewLines) {
		r.pos++
	}
	if c := r.peek(); !r.eof() && !pageCheckUnitIn(c, pageCheckJSONHNewLines) && (c == '\\' || !pageCheckUnitIn(c, pageCheckJSONHReserved)) {
		word := r.quoteless(r.text[start:r.pos], false)
		return word.node(), word.text
	}
	text := string(utf16.Decode(digits))
	return pageCheckJSONHDouble(pageCheckJSONHNumber(text)), text
}

// pageCheckJSONHWord is a string token; literal marks an unquoted one without escapes, where null, true and
// false keep their meaning.
type pageCheckJSONHWord struct {
	text    string
	literal bool
}

func (w pageCheckJSONHWord) node() *jnode {
	if w.literal {
		switch w.text {
		case "null":
			return jsonNullNode()
		case "true", "false":
			return newBool(w.text == "true")
		}
	}
	return newString(w.text)
}

func (r *pageCheckJSONHReader) str() pageCheckJSONHWord {
	verbatim := r.takeOne("@")
	if verbatim && (r.eof() || r.peek() == '#' || r.peek() == '/' || pageCheckWhite(r.peek())) {
		pageCheckJSONHFail("Expected string to immediately follow verbatim symbol")
	}
	quote, ok := r.take(`"'`)
	if !ok {
		return r.quoteless(nil, verbatim)
	}
	opening := 1
	for ; !r.eof() && r.peek() == quote; r.pos++ {
		opening++
	}
	if opening == 2 {
		return pageCheckJSONHWord{}
	}
	var units []uint16
	for closing := 0; closing < opening; {
		if r.eof() {
			pageCheckJSONHFail("Expected end of string, got end of input")
		}
		c := r.text[r.pos]
		r.pos++
		if c == quote {
			closing++
			continue
		}
		for ; closing > 0; closing-- {
			units = append(units, quote)
		}
		if c == '\\' && !verbatim {
			units = r.escape(units)
		} else {
			units = append(units, c)
		}
	}
	if opening > 1 {
		units = pageCheckJSONHOutdent(units)
	}
	return pageCheckJSONHWord{text: string(utf16.Decode(units))}
}

// pageCheckJSONHOutdent drops the first and the last line of a multi-quoted string when both are blank, and
// the last line's indentation from every other line.
func pageCheckJSONHOutdent(units []uint16) []uint16 {
	newLine := func(unit uint16) bool { return pageCheckUnitIn(unit, pageCheckJSONHNewLines) }
	pair := func(at int) int {
		if units[at] == '\r' && at+1 < len(units) && units[at+1] == '\n' {
			return at + 1
		}
		return at
	}
	first := slices.IndexFunc(units, func(unit uint16) bool { return newLine(unit) || !pageCheckWhite(unit) })
	if first < 0 || !newLine(units[first]) {
		return units
	}
	blank, last, indent := false, 0, 0
	for at := 0; at < len(units); at++ {
		switch {
		case newLine(units[at]):
			blank, last, indent = true, at, 0
			at = pair(at)
		case pageCheckWhite(units[at]):
			indent++
		default:
			blank, indent = false, 0
		}
	}
	if !blank {
		return units
	}
	start := pair(first) + 1
	if last < start {
		// JsonhCs cuts the last line first; when it is also the first one, cutting that fails.
		panic(pageRuleException{"ArgumentOutOfRangeException", fmt.Sprintf("length ('%d') must be less than or equal to '%d'. (Parameter 'length')%sActual value was %d.", start, last, pageWriteNewLine, start)})
	}
	body := slices.Clone(units[start:last])
	if indent == 0 {
		return body
	}
	kept, leading, width := body[:0:0], true, 0
	for _, unit := range body {
		switch {
		case newLine(unit):
			kept, leading, width = append(kept, unit), true, 0
			continue
		case pageCheckWhite(unit) && leading:
			if width++; width == indent {
				kept, leading = kept[:len(kept)-(width-1)], false
				continue
			}
		case leading:
			kept, leading = kept[:len(kept)-width], false
		}
		kept = append(kept, unit)
	}
	return kept
}

func (r *pageCheckJSONHReader) quoteless(initial []uint16, verbatim bool) pageCheckJSONHWord {
	units, literal := slices.Clone(initial), !verbatim
	for !r.eof() {
		c := r.peek()
		if c != '\\' && (pageCheckUnitIn(c, pageCheckJSONHReserved) || pageCheckUnitIn(c, pageCheckJSONHNewLines)) {
			break
		}
		r.pos++
		switch {
		case c == '\\' && !verbatim:
			units = r.escape(units)
			literal = false
		default:
			units = append(units, c)
			literal = literal && c != '\\'
		}
	}
	if len(units) == 0 {
		pageCheckJSONHFail("Empty quoteless string")
	}
	return pageCheckJSONHWord{dotnetTrim(string(utf16.Decode(units))), literal}
}

var pageCheckJSONHEscapes = map[uint16]uint16{'\\': '\\', 'b': '\b', 'f': '\f', 'n': '\n', 'r': '\r', 't': '\t', 'v': '\v', '0': 0, 'a': '\a', 'e': 0x1B}

func (r *pageCheckJSONHReader) escape(units []uint16) []uint16 {
	if r.eof() {
		pageCheckJSONHFail("Expected escape sequence, got end of input")
	}
	c := r.text[r.pos]
	r.pos++
	if plain, ok := pageCheckJSONHEscapes[c]; ok {
		return append(units, plain)
	}
	switch c {
	case 'x':
		return append(units, uint16(r.hex(2)))
	case 'u':
		return append(units, uint16(r.hex(4)))
	case 'U':
		scalar := r.hex(8)
		if scalar > 0x10FFFF || scalar >= 0xD800 && scalar < 0xE000 {
			panic(pageRuleException{"ArgumentOutOfRangeException", "Specified argument was out of the range of valid values. (Parameter 'value')"})
		}
		return utf16.AppendRune(units, rune(scalar))
	case '\r':
		r.takeOne("\n")
		return units
	case '\n', 0x2028, 0x2029:
		return units
	}
	return append(units, c)
}

func (r *pageCheckJSONHReader) hex(length int) uint32 {
	var value uint32
	for range length {
		c, ok := r.take("0123456789ABCDEFabcdef")
		if !ok {
			pageCheckJSONHFail("Incorrect number of hexadecimal digits in unicode escape sequence")
		}
		digit, _ := strconv.ParseUint(string(rune(c)), 16, 8)
		value = value*16 + uint32(digit)
	}
	return value
}

// number moves behind a number and reports whether one was there; a rejected one becomes the start of a
// quoteless string.
func (r *pageCheckJSONHReader) number() bool {
	start := r.pos
	r.take("+-")
	digits, based, zero := "0123456789", false, r.takeOne("0")
	if zero {
		for prefix, set := range map[string]string{"xX": "0123456789abcdefABCDEF", "bB": "01", "oO": "01234567"} {
			if r.takeOne(prefix) {
				digits, based, zero = set, true, false
				break
			}
		}
	}
	if !r.digits(start, digits, based, zero) {
		return false
	}
	if last := r.text[r.pos-1]; last == 'E' || last == 'e' {
		if r.takeOne("+-") {
			return !(based && r.pos-start == 4) && r.digits(start, digits, false, false)
		}
		return true
	}
	if r.takeOne("eE") {
		r.takeOne("+-")
		return r.digits(start, digits, false, false)
	}
	return true
}

func (r *pageCheckJSONHReader) digits(start int, digits string, based, zero bool) bool {
	if !based && !zero && !r.eof() && r.peek() == '_' {
		return false
	}
	from, point := r.pos, false
	for !r.eof() {
		c := r.peek()
		if c == '.' && r.pos > start && r.text[r.pos-1] == '_' || c == '_' && r.pos > start && r.text[r.pos-1] == '.' {
			return false
		}
		if !pageCheckUnitIn(c, digits+"._") {
			break
		}
		r.pos++
		if c == '.' && point {
			return false
		}
		point = point || c == '.'
	}
	read := r.text[start:r.pos]
	return (zero || r.pos > from) && read[len(read)-1] != '_' &&
		slices.ContainsFunc(read, func(unit uint16) bool { return !pageCheckUnitIn(unit, ".-+_") })
}

// pageCheckJSONHNumber is JsonhNumberParser.Parse.
func pageCheckJSONHNumber(text string) float64 {
	text = strings.ReplaceAll(text, "_", "")
	sign := 1.0
	if text[0] == '-' || text[0] == '+' {
		if text[0] == '-' {
			sign = -1
		}
		text = text[1:]
	}
	base := 10
	if len(text) > 1 && text[0] == '0' {
		switch text[1] {
		case 'x', 'X':
			base, text = 16, text[2:]
		case 'b', 'B':
			base, text = 2, text[2:]
		case 'o', 'O':
			base, text = 8, text[2:]
		}
	}
	exponent := strings.IndexAny(text, "eE")
	if base == 16 {
		exponent = -1
		for at := 0; at+1 < len(text); at++ {
			if (text[at] == 'e' || text[at] == 'E') && (text[at+1] == '+' || text[at+1] == '-') {
				exponent = at
				break
			}
		}
	}
	if exponent < 0 {
		return sign * pageCheckJSONHFraction(text, base)
	}
	mantissa, power := pageCheckJSONHFraction(text[:exponent], base), pageCheckJSONHFraction(text[exponent+1:], base)
	scale := math.Pow(10, power)
	if power == math.Trunc(power) && math.Abs(power) < 1e6 {
		scale, _ = strconv.ParseFloat(fmt.Sprintf("1e%d", int(power)), 64)
	}
	return sign * (mantissa * scale)
}

func pageCheckJSONHFraction(digits string, base int) float64 {
	if base == 10 {
		value, err := strconv.ParseFloat(digits, 64)
		if err != nil && !math.IsInf(value, 0) {
			pageCheckJSONHFail(fmt.Sprintf("System.FormatException: The input string '%s' was not in a correct format.", digits))
		}
		return value
	}
	whole, fraction, _ := strings.Cut(digits, ".")
	digit := func(c byte) float64 {
		value, _ := strconv.ParseUint(string(c), base, 8)
		return float64(value)
	}
	sign := 1.0
	if whole != "" && (whole[0] == '-' || whole[0] == '+') {
		if whole[0] == '-' {
			sign = -1
		}
		whole = whole[1:]
	}
	value, rest := 0.0, 0.0
	for index := range len(whole) {
		value = value*float64(base) + digit(whole[index])
	}
	for index := len(fraction) - 1; index >= 0; index-- {
		rest = (rest + digit(fraction[index])) / float64(base)
	}
	return sign*value + rest
}

// pageCheckJSONHDouble is a number as System.Text.Json writes it: a value JSON has no number for is a string.
func pageCheckJSONHDouble(value float64) *jnode {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return newString(pageCheckDoubleText(value))
	}
	return &jnode{kind: jkFloat, text: pageCheckDoubleText(value)}
}

// pageCheckRelaxed writes a node as System.Text.Json does with UnsafeRelaxedJsonEscaping.
func pageCheckRelaxed(out *bytes.Buffer, node *jnode) {
	switch node.kind {
	case jkString:
		pageCheckRelaxedString(out, node.text)
	case jkArray:
		out.WriteByte('[')
		for index, item := range node.items {
			if index > 0 {
				out.WriteByte(',')
			}
			pageCheckRelaxed(out, item)
		}
		out.WriteByte(']')
	case jkObject:
		out.WriteByte('{')
		for index, key := range node.keys {
			if index > 0 {
				out.WriteByte(',')
			}
			pageCheckRelaxedString(out, key)
			out.WriteByte(':')
			pageCheckRelaxed(out, node.props[key])
		}
		out.WriteByte('}')
	default:
		out.WriteString(pageCheckText(node))
	}
}

func pageCheckRelaxedString(out *bytes.Buffer, text string) {
	out.WriteByte('"')
	for _, c := range text {
		if at := strings.IndexRune("\"\\\b\f\n\r\t", c); at >= 0 {
			out.WriteString([]string{`\"`, `\\`, `\b`, `\f`, `\n`, `\r`, `\t`}[at])
			continue
		}
		if c == 0xFFFD || c > 0xFFFF || c != ' ' && !unicode.IsPrint(c) && !unicode.Is(unicode.Cf, c) {
			for _, unit := range utf16.Encode([]rune{c}) {
				fmt.Fprintf(out, `\u%04X`, unit)
			}
			continue
		}
		out.WriteRune(c)
	}
	out.WriteByte('"')
}
