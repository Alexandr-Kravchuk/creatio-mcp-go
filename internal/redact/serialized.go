package redact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf16"
)

// SerializedText redacts a text that usually is a JSON envelope. clio redacts such a text in the spelling of
// System.Text.Json's default encoder, where a quote inside a string is \u0022, because its path and value
// rules take a backslash and stop at a quote: over \" they eat the backslash of a closing quote and break the
// JSON. The same spelling is used here, so the same part of a message is replaced. A text the rules leave
// alone, or one that is not JSON, keeps its own spelling.
func SerializedText(text string) string {
	spelled, ok := defaultSpelling(text)
	if !ok {
		return Text(text)
	}
	redacted := Text(spelled)
	if redacted == spelled {
		return text
	}
	return redacted
}

// defaultSpelling writes compact JSON with every string spelled as the default encoder does.
func defaultSpelling(text string) (string, bool) {
	var compact bytes.Buffer
	if json.Compact(&compact, []byte(text)) != nil {
		return "", false
	}
	var result strings.Builder
	rest := compact.Bytes()
	for len(rest) > 0 {
		start := bytes.IndexByte(rest, '"')
		if start < 0 {
			break
		}
		end := start + 1
		for rest[end] != '"' {
			if rest[end] == '\\' {
				end++
			}
			end++
		}
		var value string
		if json.Unmarshal(rest[start:end+1], &value) != nil {
			return "", false
		}
		result.Write(rest[:start])
		writeDefaultString(&result, value)
		rest = rest[end+1:]
	}
	result.Write(rest)
	return result.String(), true
}

var shortEscapes = map[rune]string{'\n': `\n`, '\r': `\r`, '\t': `\t`, '\b': `\b`, '\f': `\f`, '\\': `\\`}

func writeDefaultString(result *strings.Builder, value string) {
	result.WriteByte('"')
	for _, r := range value {
		if escape, ok := shortEscapes[r]; ok {
			result.WriteString(escape)
		} else if r >= ' ' && r <= '~' && !strings.ContainsRune("\"&'+<>`", r) {
			result.WriteRune(r)
		} else {
			for _, unit := range utf16.Encode([]rune{r}) {
				fmt.Fprintf(result, `\u%04X`, unit)
			}
		}
	}
	result.WriteByte('"')
}
