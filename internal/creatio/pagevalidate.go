package creatio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// pageValidateMaxBodyFileBytes is clio's MaxBodyFileBytes for body-file.
const pageValidateMaxBodyFileBytes = 4 * 1024 * 1024

const (
	pageValidateMissingBody      = "Either 'body' or 'body-file' must provide page body content."
	pageValidateMissingBodyFile  = "body-file was not found."
	pageValidateEmptyBodyFile    = "body-file is empty."
	pageValidateUnreadable       = "body-file could not be read."
	pageValidateNonLocalBodyFile = "body-file must be an absolute local path."
)

type PageValidateRequest struct {
	Body      string
	BodyFile  string
	Resources string
	// Version scopes the component catalogs; blank is the latest one.
	Version string
	// KnownContainers are the page's inherited element names; nil when the caller gave none, which makes an
	// unresolved parent a warning instead of an error.
	KnownContainers []string
}

// PageValidateResult is clio's validate-page envelope.
type PageValidateResult struct {
	Valid      bool                   `json:"valid"`
	Validation PageValidationOutcomes `json:"validation"`
}

// PageValidationOutcomes is clio's PageSyncValidationResult.
type PageValidationOutcomes struct {
	MarkersOK  bool `json:"markers-ok"`
	JSSyntaxOK bool `json:"js-syntax-ok"`
	ContentOK  bool `json:"content-ok"`
	// Errors is empty but present in the verdict of a valid mobile body, and absent in that of a valid web body.
	Errors   []string `json:"errors,omitzero"`
	Warnings []string `json:"warnings,omitempty"`
}

// ValidatePage is clio's validate-page: a verdict on a Freedom UI page body without calling Creatio. err is an
// exception clio lets escape the tool.
func ValidatePage(ctx context.Context, input PageValidateRequest) (result PageValidateResult, err error) {
	body, refusal := pageValidateResolveBody(input)
	if refusal != "" {
		return pageValidateInvalidSource(refusal), nil
	}
	var verdict *PageValidationOutcomes
	err = pageRuleGuard(func() {
		if pageWriteIsMobileBody(body) {
			verdict = pageValidateMobile(ctx, body, input)
		} else {
			verdict = pageValidateWeb(ctx, body, input)
		}
	})
	if err != nil {
		return PageValidateResult{}, err
	}
	return PageValidateResult{Valid: verdict.valid(), Validation: *verdict}, nil
}

func pageValidateWeb(ctx context.Context, body string, input PageValidateRequest) *PageValidationOutcomes {
	var verdict *PageValidationOutcomes
	if lint, syntax := pageLintBody(body); syntax != "" {
		// The rules below still run: each of them explains a defect the syntax error may come from.
		invalid := pageValidateInvalidSource(syntax).Validation
		verdict = &invalid
	} else {
		verdict = pageValidateVerdict(body, input.Resources)
		if lint.failure != "" {
			verdict.reject(lint.failure)
		}
		verdict.warn(lint.warnings...)
	}
	verdict.reject(pageChartVerdict(ctx, body, input.Version).Errors...)
	verdict.reject(pageRuleRunProcessButtonStructure(body).Errors...)
	verdict.reject(pageRulePlacementSlots(body).Errors...)
	// Without an environment there is no inherited model, so this check only warns.
	verdict.warn(pageRuleDataSourceReferences(body, nil).Warnings...)
	if verdict.valid() {
		parents := pageRuleParentNames(body, input.KnownContainers)
		verdict.reject(parents.Errors...)
		verdict.warn(parents.Warnings...)
	}
	return verdict
}

// pageValidateMobile has no schema to read, so the diff is applied over a seeded base.
func pageValidateMobile(ctx context.Context, body string, input PageValidateRequest) *PageValidationOutcomes {
	resources, _ := pageRuleParseResources(input.Resources)
	verdict := pageMobileVerdict(ctx, body, input.Version, resources, nil)
	verdict.reject(pageRuleRunProcessButtonStructure(body).Errors...)
	verdict.reject(pageRulePlacementSlots(body).Errors...)
	return verdict
}

func pageValidateInvalidSource(message string) PageValidateResult {
	return PageValidateResult{Validation: PageValidationOutcomes{Errors: []string{message}}}
}

// pageValidateResolveBody is clio's ResolveBodyAsync: inline body wins; body-file must be an absolute local
// path to a regular, non-empty file of at most 4 MiB.
func pageValidateResolveBody(input PageValidateRequest) (string, string) {
	if strings.TrimSpace(input.Body) != "" {
		return input.Body, ""
	}
	if strings.TrimSpace(input.BodyFile) == "" {
		return "", pageValidateMissingBody
	}
	if !pageValidateAbsoluteLocal(input.BodyFile) {
		return "", pageValidateNonLocalBodyFile
	}
	path := filepath.Clean(input.BodyFile)
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", pageValidateMissingBodyFile
		}
		return "", pageValidateUnreadable
	}
	if info.IsDir() || info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeDevice != 0 {
		return "", pageValidateUnreadable
	}
	if info.Size() == 0 {
		return "", pageValidateEmptyBodyFile
	}
	if info.Size() > pageValidateMaxBodyFileBytes {
		return "", fmt.Sprintf("body-file exceeds the %d-byte limit.", pageValidateMaxBodyFileBytes)
	}
	file, err := os.Open(path)
	if err != nil {
		return "", pageValidateUnreadable
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, pageValidateMaxBodyFileBytes+1))
	if err != nil {
		return "", pageValidateUnreadable
	}
	if len(data) == 0 {
		return "", pageValidateEmptyBodyFile
	}
	if len(data) > pageValidateMaxBodyFileBytes {
		return "", fmt.Sprintf("body-file exceeds the %d-byte limit.", pageValidateMaxBodyFileBytes)
	}
	body := pageValidateDecode(data)
	if strings.TrimSpace(body) == "" {
		return "", pageValidateEmptyBodyFile
	}
	return body, ""
}

// pageValidateAbsoluteLocal is Path.IsPathFullyQualified without UNC (\\ or //) paths.
func pageValidateAbsoluteLocal(path string) bool {
	if strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, "//") {
		return false
	}
	if runtime.GOOS == "windows" {
		return len(path) >= 3 && hasWindowsDrivePrefix(path) && (path[2] == '\\' || path[2] == '/')
	}
	return strings.HasPrefix(path, "/")
}

// pageValidateDecode reads UTF-8 with BOM detection, as StreamReader(UTF8, detectEncodingFromByteOrderMarks).
func pageValidateDecode(data []byte) string {
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return pageValidateUTF8(data[3:])
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}) || bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		bigEndian := data[0] == 0xFE
		units := make([]uint16, 0, len(data)/2)
		for index := 2; index+1 < len(data); index += 2 {
			if bigEndian {
				units = append(units, uint16(data[index])<<8|uint16(data[index+1]))
			} else {
				units = append(units, uint16(data[index+1])<<8|uint16(data[index]))
			}
		}
		return string(utf16.Decode(units))
	}
	return pageValidateUTF8(data)
}

// pageValidateUTF8 replaces invalid sequences with U+FFFD, as .NET's UTF-8 decoder does.
func pageValidateUTF8(data []byte) string {
	if utf8.Valid(data) {
		return string(data)
	}
	return strings.ToValidUTF8(string(data), "�")
}

// pageValidateCleanJSON removes comments and trailing commas (System.Text.Json's JsonCommentHandling.Skip and
// AllowTrailingCommas, which clio 8.1.0.142 parses the sections with) and returns strict JSON that decodes.
// An unterminated block comment is left in place, so the decode fails as clio's parse does.
func pageValidateCleanJSON(content string) (string, error) {
	var cleaned strings.Builder
	runes := []rune(content)
	for index := 0; index < len(runes); index++ {
		ch := runes[index]
		switch {
		case ch == '/' && index+1 < len(runes) && runes[index+1] == '/':
			for index < len(runes) && runes[index] != '\n' && runes[index] != '\r' {
				index++
			}
			index--
			cleaned.WriteRune(' ')
		case ch == '/' && index+1 < len(runes) && runes[index+1] == '*':
			end := -1
			for probe := index + 2; probe+1 < len(runes); probe++ {
				if runes[probe] == '*' && runes[probe+1] == '/' {
					end = probe
					break
				}
			}
			if end < 0 {
				cleaned.WriteString(string(runes[index:]))
				index = len(runes)
				break
			}
			index = end + 1
			cleaned.WriteRune(' ')
		case ch == '"':
			start := index
			for index++; index < len(runes) && runes[index] != '"'; index++ {
				if runes[index] == '\\' {
					index++
				}
			}
			cleaned.WriteString(string(runes[start:min(index+1, len(runes))]))
		case ch == ']' || ch == '}':
			// Drop a trailing comma before the closer.
			if text := strings.TrimRight(cleaned.String(), " \t\r\n"); strings.HasSuffix(text, ",") {
				cleaned.Reset()
				cleaned.WriteString(strings.TrimSuffix(text, ","))
			}
			cleaned.WriteRune(ch)
		default:
			cleaned.WriteRune(ch)
		}
	}
	var probe any
	decoder := json.NewDecoder(strings.NewReader(cleaned.String()))
	if err := decoder.Decode(&probe); err != nil {
		return "", err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return "", errors.New("unexpected data after the JSON value")
	}
	return cleaned.String(), nil
}

// pageValidateBracketSyntax is clio's legacy brace counter ValidateJsSyntax, used for object sections. It
// reports positions as UTF-16 offsets, as .NET string indexes are.
func pageValidateBracketSyntax(text string) string {
	units := utf16.Encode([]rune(text))
	type opened struct {
		bracket  uint16
		position int
	}
	stack := []opened{}
	length := len(units)
	for index := 0; index < length; {
		ch := units[index]
		switch {
		case ch == '/' && index+1 < length && units[index+1] == '/':
			for index += 2; index < length && units[index] != '\n' && units[index] != '\r'; index++ {
			}
		case ch == '/' && index+1 < length && units[index+1] == '*':
			start := index
			closed := false
			for index += 2; index+1 < length; index++ {
				if units[index] == '*' && units[index+1] == '/' {
					index += 2
					closed = true
					break
				}
			}
			if !closed {
				return fmt.Sprintf("Unterminated block comment at position %d.", start)
			}
		case ch == '\'' || ch == '"':
			start := index
			for index++; index < length; {
				if units[index] == '\\' {
					index += 2
					continue
				}
				if units[index] == ch {
					index++
					break
				}
				if units[index] == '\n' || units[index] == '\r' {
					return fmt.Sprintf("Unterminated string literal at position %d.", start)
				}
				index++
			}
		case ch == '`':
			start := index
			for index++; index < length; {
				if units[index] == '\\' {
					index += 2
					continue
				}
				if units[index] == '`' {
					index++
					break
				}
				index++
			}
			if index > length || (index == length && units[length-1] != '`') {
				return fmt.Sprintf("Unterminated template literal at position %d.", start)
			}
		case ch == '(' || ch == '{' || ch == '[':
			stack = append(stack, opened{ch, index})
			index++
		case ch == ')' || ch == '}' || ch == ']':
			if len(stack) == 0 {
				return fmt.Sprintf("Unexpected closing '%c' at position %d with no matching opening bracket.", rune(ch), index)
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			expected := map[uint16]uint16{')': '(', '}': '{', ']': '['}[ch]
			if top.bracket != expected {
				return fmt.Sprintf("Mismatched bracket: '%c' at position %d closed by '%c' at position %d.", rune(top.bracket), top.position, rune(ch), index)
			}
			index++
		default:
			index++
		}
	}
	if len(stack) > 0 {
		top := stack[len(stack)-1]
		return fmt.Sprintf("Unclosed '%c' at position %d.", rune(top.bracket), top.position)
	}
	return ""
}
