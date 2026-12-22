package creatio

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

// How clio's page checks read a value out of a Newtonsoft token.

// pageCheckTypeName is the token class an InvalidCastException names; "" for a scalar.
func pageCheckTypeName(node *jnode) string {
	switch node.kind {
	case jkObject:
		return "JObject"
	case jkArray:
		return "JArray"
	case pageCheckConstructor:
		return "JConstructor"
	}
	return ""
}

func pageCheckCastFault(message string) { panic(pageRuleException{"InvalidCastException", message}) }

// pageCheckScalar throws for a container and for a BigInteger, neither of which Value<T>() converts.
func pageCheckScalar(node *jnode) {
	if name := pageCheckTypeName(node); name != "" {
		pageCheckCastFault(fmt.Sprintf("Cannot cast Newtonsoft.Json.Linq.%s to Newtonsoft.Json.Linq.JToken.", name))
	}
	if node.kind == jkInteger && node.flag {
		pageCheckCastFault("Object must implement IConvertible.")
	}
}

func pageCheckIsNull(node *jnode) bool {
	return node == nil || node.kind == jkNull || node.kind == pageCheckUndefined
}

// pageCheckValue is Value<string>(): nil for a missing value, null and undefined.
func pageCheckValue(node *jnode) *string {
	if pageCheckIsNull(node) {
		return nil
	}
	pageCheckScalar(node)
	return pageCheckToString(node)
}

// pageCheckField is JObject.Value<string>(key).
func pageCheckField(object *jnode, key string) *string { return pageCheckValue(object.get(key)) }

// pageCheckToString is JToken.ToString(): "" for null, JSON for a container.
func pageCheckToString(node *jnode) *string {
	if node == nil {
		return nil
	}
	text := node.text
	switch node.kind {
	case jkNull, pageCheckUndefined:
		text = ""
	case jkBool:
		text = "False"
		if node.flag {
			text = "True"
		}
	case jkFloat:
		text = strings.TrimSuffix(text, ".0")
	case pageCheckDate:
		text = text[5:7] + "/" + text[8:10] + "/" + text[:4] + " " + text[11:19]
	case jkArray, jkObject, pageCheckConstructor:
		text = pageCheckIndented(node)
	}
	return &text
}

// pageCheckString is the value of a JTokenType.String token and nil for every other one.
func pageCheckString(node *jnode) *string {
	if node == nil || node.kind != jkString {
		return nil
	}
	return &node.text
}

func pageCheckOr(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func pageCheckIs(value *string, want string) bool { return value != nil && *value == want }

func pageCheckSame(left, right *string) bool {
	return left == nil && right == nil || left != nil && right != nil && *left == *right
}

// pageCheckInt is Value<int>(): a double rounds half to even, a string is parsed.
func pageCheckInt(node *jnode) int {
	pageCheckScalar(node)
	overflow := func() {
		panic(pageRuleException{"OverflowException", "Value was either too large or too small for an Int32."})
	}
	switch node.kind {
	case jkBool:
		if node.flag {
			return 1
		}
		return 0
	case jkFloat:
		value := math.RoundToEven(pageCheckFloat(node))
		if math.IsNaN(value) || value < math.MinInt32 || value > math.MaxInt32 {
			overflow()
		}
		return int(value)
	case pageCheckDate:
		pageCheckCastFault("Invalid cast from 'DateTime' to 'Int32'.")
	}
	value, err := pageCheckParseInt(node.text)
	if err {
		panic(pageRuleException{"FormatException", fmt.Sprintf("The input string '%s' was not in a correct format.", node.text)})
	}
	if value < math.MinInt32 || value > math.MaxInt32 {
		overflow()
	}
	return int(value)
}

// pageCheckParseInt is int.Parse's reading of a string: white space around it and a sign are allowed. A value
// beyond 64 bits is returned as one beyond 32.
func pageCheckParseInt(text string) (value int64, invalid bool) {
	digits := strings.Trim(text, " \t\n\v\f\r")
	digits = strings.TrimRight(digits, "\x00")
	unsigned := digits
	if unsigned != "" && (unsigned[0] == '-' || unsigned[0] == '+') {
		unsigned = unsigned[1:]
	}
	if unsigned == "" || strings.Trim(unsigned, "0123456789") != "" {
		return 0, true
	}
	value, _ = strconv.ParseInt(digits, 10, 64)
	return value, false
}

// pageCheckFloat is Value<double>() of a number.
func pageCheckFloat(node *jnode) float64 {
	pageCheckScalar(node)
	value, _ := strconv.ParseFloat(node.text, 64)
	return value
}

// pageCheckClone is DeepClone, for the token types jnode.clone does not know as well.
func pageCheckClone(node *jnode) *jnode {
	copied := node.clone()
	if node != nil && node.kind == pageCheckConstructor {
		copied.items = node.items
	}
	return copied
}

func pageCheckEmptyText(value *string) bool { return value == nil || *value == "" }

func pageCheckBlank(value string) bool { return strings.TrimFunc(value, dotnetIsWhiteSpace) == "" }

// pageCheckShorten cuts a text to a number of UTF-16 units; the flag reports that it was longer.
func pageCheckShorten(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	units := utf16.Encode([]rune(text))
	if len(units) <= limit {
		return text, false
	}
	return string(utf16.Decode(units[:limit])), true
}

// pageCheckUnit is text[index] in UTF-16 units; half of a surrogate pair reads as U+FFFD.
func pageCheckUnit(text string, index int) string {
	return string(utf16.Decode(utf16.Encode([]rune(text))[index : index+1]))
}

// pageCheckOrdinal is string.CompareOrdinal.
func pageCheckOrdinal(left, right string) int {
	return slices.Compare(utf16.Encode([]rune(left)), utf16.Encode([]rune(right)))
}
