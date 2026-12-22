package creatio

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"
)

// parseNewtonsoftObject reads an object as Newtonsoft's JObject.Parse does, for the payload of the platform's schema
// exporter. That exporter puts a line break before every \n of the finished JSON, so the metadata, which is a string
// of formatted JSON, holds raw CR and LF. RFC 8259, and so encoding/json, refuses them; Newtonsoft keeps them. A \\n
// becomes a backslash before a line break, which Newtonsoft refuses too.
//
// Beyond JSON it accepts what Newtonsoft does in a file edited by hand: comments, single quotes, names without quotes
// and a trailing comma. It refuses more than 64 levels. Not taken over: NaN, undefined, constructors, octal and hex
// numbers, and the reading of date strings as dates.
func parseNewtonsoftObject(text string) (*jnode, error) {
	reader := &newtonsoftReader{text: strings.ToValidUTF8(text, "\uFFFD")}
	if err := reader.skip(); err != nil {
		return nil, err
	}
	if reader.peek() != '{' {
		return nil, errors.New("the JSON value is not an object")
	}
	node, err := reader.value(1)
	if err != nil {
		return nil, err
	}
	if err := reader.skip(); err != nil {
		return nil, err
	}
	if reader.pos < len(reader.text) {
		return nil, reader.unexpected()
	}
	return node, nil
}

const newtonsoftMaxDepth = 64

type newtonsoftReader struct {
	text string
	pos  int
}

// peek is the next byte, or 0 at the end.
func (r *newtonsoftReader) peek() byte {
	if r.pos >= len(r.text) {
		return 0
	}
	return r.text[r.pos]
}

func (r *newtonsoftReader) unexpected() error {
	if r.pos >= len(r.text) {
		return errors.New("unexpected end of JSON")
	}
	return fmt.Errorf("unexpected character at offset %d", r.pos)
}

// skip passes white space and comments.
func (r *newtonsoftReader) skip() error {
	for r.pos < len(r.text) {
		rest := r.text[r.pos:]
		character, size := utf8.DecodeRuneInString(rest)
		switch {
		case unicode.IsSpace(character):
			r.pos += size
		case strings.HasPrefix(rest, "//"):
			end := strings.IndexAny(rest, "\r\n")
			if end < 0 {
				end = len(rest)
			}
			r.pos += end
		case strings.HasPrefix(rest, "/*"):
			end := strings.Index(rest[2:], "*/")
			if end < 0 {
				return errors.New("unexpected end while parsing a comment")
			}
			r.pos += end + 4
		default:
			return nil
		}
	}
	return nil
}

func (r *newtonsoftReader) value(depth int) (*jnode, error) {
	switch character := r.peek(); character {
	case '{', '[':
		if depth > newtonsoftMaxDepth {
			return nil, fmt.Errorf("the depth of %d is exceeded", newtonsoftMaxDepth)
		}
		if character == '{' {
			return r.object(depth)
		}
		return r.array(depth)
	case '"', '\'':
		text, err := r.quoted()
		if err != nil {
			return nil, err
		}
		return newString(text), nil
	}
	start := r.pos
	for r.pos < len(r.text) && (r.text[r.pos] == '-' || r.text[r.pos] == '+' || r.text[r.pos] == '.' || newtonsoftNameByte(r.text[r.pos])) {
		r.pos++
	}
	switch word := r.text[start:r.pos]; {
	case word == "null":
		return jsonNullNode(), nil
	case word == "true", word == "false":
		return newBool(word == "true"), nil
	case json.Valid([]byte(word)):
		return numberNode(word), nil
	}
	r.pos = start
	return nil, r.unexpected()
}

func (r *newtonsoftReader) object(depth int) (*jnode, error) {
	object := newObject()
	err := r.members('}', func() error {
		name, err := r.name()
		if err != nil {
			return err
		}
		if err := r.skip(); err != nil {
			return err
		}
		if r.peek() != ':' {
			return r.unexpected()
		}
		r.pos++
		if err := r.skip(); err != nil {
			return err
		}
		value, err := r.value(depth + 1)
		if err == nil {
			object.set(name, value)
		}
		return err
	})
	return object, err
}

func (r *newtonsoftReader) array(depth int) (*jnode, error) {
	array := newArray()
	err := r.members(']', func() error {
		value, err := r.value(depth + 1)
		if err == nil {
			array.items = append(array.items, value)
		}
		return err
	})
	return array, err
}

// members reads the members of a container up to its closing character; a comma may precede that character.
func (r *newtonsoftReader) members(closing byte, member func() error) error {
	r.pos++
	for {
		if err := r.skip(); err != nil {
			return err
		}
		if r.peek() == closing {
			r.pos++
			return nil
		}
		if err := member(); err != nil {
			return err
		}
		if err := r.skip(); err != nil {
			return err
		}
		switch r.peek() {
		case ',':
			r.pos++
		case closing:
		default:
			return r.unexpected()
		}
	}
}

func newtonsoftNameByte(character byte) bool {
	return character == '_' || character == '$' || character >= '0' && character <= '9' || character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z'
}

func (r *newtonsoftReader) name() (string, error) {
	if character := r.peek(); character == '"' || character == '\'' {
		return r.quoted()
	}
	start := r.pos
	for r.pos < len(r.text) && newtonsoftNameByte(r.text[r.pos]) {
		r.pos++
	}
	if r.pos == start {
		return "", r.unexpected()
	}
	return r.text[start:r.pos], nil
}

var newtonsoftEscapes = map[byte]byte{'b': '\b', 't': '\t', 'n': '\n', 'f': '\f', 'r': '\r', '\\': '\\', '/': '/', '"': '"', '\'': '\''}

// quoted reads a string; every raw character but the quote and the backslash stands for itself.
func (r *newtonsoftReader) quoted() (string, error) {
	quote := r.text[r.pos]
	r.pos++
	var out strings.Builder
	for {
		end := strings.IndexAny(r.text[r.pos:], string([]byte{quote, '\\'}))
		if end < 0 {
			return "", errors.New("unterminated string")
		}
		out.WriteString(r.text[r.pos : r.pos+end])
		r.pos += end + 1
		if r.text[r.pos-1] == quote {
			return out.String(), nil
		}
		escape := r.peek()
		r.pos++
		if escape != 'u' {
			character, known := newtonsoftEscapes[escape]
			if !known {
				return "", fmt.Errorf("bad JSON escape sequence at offset %d", r.pos-1)
			}
			out.WriteByte(character)
			continue
		}
		unit, err := r.hex()
		if err != nil {
			return "", err
		}
		if utf16.IsSurrogate(unit) {
			pair := rune(unicode.ReplacementChar)
			if strings.HasPrefix(r.text[r.pos:], `\u`) {
				before := r.pos
				r.pos += 2
				low, err := r.hex()
				if err != nil {
					return "", err
				}
				if pair = utf16.DecodeRune(unit, low); pair == unicode.ReplacementChar {
					r.pos = before
				}
			}
			unit = pair
		}
		out.WriteRune(unit)
	}
}

func (r *newtonsoftReader) hex() (rune, error) {
	if r.pos+4 > len(r.text) {
		return 0, errors.New("unexpected end while parsing a Unicode escape sequence")
	}
	unit, err := strconv.ParseUint(r.text[r.pos:r.pos+4], 16, 16)
	if err != nil {
		return 0, fmt.Errorf("invalid Unicode escape sequence at offset %d", r.pos)
	}
	r.pos += 4
	return rune(unit), nil
}
