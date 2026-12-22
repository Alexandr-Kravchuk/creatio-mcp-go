package creatio

// The SelectQuery reads of the entity-schema tools, worded as clio's SelectQueryHelper.ExecuteSelectQuery and
// ServiceResponseJsonGuard word them: a body that is not JSON names the operation and the endpoint, never the
// parser's own text and never the page.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

const schemaSelectRoute = "DataService/json/SyncReply/SelectQuery"

// schemaSelectRows runs one SelectQuery and returns its rows.
func (c *Client) schemaSelectRows(ctx context.Context, query any) ([]map[string]json.RawMessage, error) {
	body, err := json.Marshal(query)
	if err != nil {
		return nil, fmt.Errorf("encode SelectQuery: %w", err)
	}
	response, err := c.serviceRequest(ctx, serviceCall{Route: schemaSelectRoute, Body: body, Timeout: 45 * time.Second,
		Limit: maxResponseBytes, Label: "SelectQuery"})
	if err != nil {
		return nil, err
	}
	var decoded struct {
		Success   bool                         `json:"success"`
		Rows      []map[string]json.RawMessage `json:"rows"`
		ErrorInfo *runtimeSchemaErrorInfo      `json:"errorInfo"`
	}
	if err := schemaServiceJSON("SelectQuery", c.serviceURL(schemaSelectRoute), response.payload, &decoded); err != nil {
		return nil, err
	}
	if !decoded.Success {
		if decoded.ErrorInfo != nil && strings.TrimSpace(decoded.ErrorInfo.Message) != "" {
			return nil, errors.New(selectQueryServerFailurePrefix + decoded.ErrorInfo.Message)
		}
		detail := "the server returned no failure details"
		if fenced := DataWriteUntrusted(string(response.payload)); fenced != nil {
			detail = *fenced
		}
		return nil, errors.New(selectQueryServerFailurePrefix + detail)
	}
	return decoded.Rows, nil
}

// schemaServiceJSON is ServiceResponseJsonGuard.Deserialize: it decodes a service answer, or reports an empty,
// an HTML or an unparseable body with clio's text.
func schemaServiceJSON(operation, url string, payload []byte, target any) error {
	text := schemaTrimBody(string(payload))
	if text == "" || text == "null" {
		return errors.New(schemaWriteEmptyBodyMessage(operation, url))
	}
	if err := json.Unmarshal([]byte(text), target); err != nil {
		if strings.HasPrefix(text, "<") {
			return errors.New(schemaWriteMarkupMessage(operation, url))
		}
		return fmt.Errorf("%s returned an unparseable response. URL: %s Parser error: %s. Response preview: %s",
			operation, url, schemaParserError(text, " Path: $ |", err), schemaWritePreview(text))
	}
	return nil
}

// schemaParserError is the System.Text.Json text for a body that does not start as JSON, the way a proxy page or
// a truncated answer looks; path is the part JsonSerializer adds for a serializer that tracks it. A fault further
// into the body keeps Go's wording, except that a value of the wrong kind never names a Go type.
func schemaParserError(body, path string, cause error) string {
	reader := &stjReader{data: []byte(body)}
	reader.skipSpace()
	line := strings.Count(body[:reader.pos], "\n")
	column := reader.pos - (strings.LastIndex(body[:reader.pos], "\n") + 1)
	place := fmt.Sprintf("%s LineNumber: %d | BytePositionInLine: %d.", path, line, column)
	if reader.eof() {
		return "The input does not contain any JSON tokens. Expected the input to start with a valid JSON token, when isFinalBlock is true." + place
	}
	if first := body[reader.pos]; !strings.ContainsRune(`{["-0123456789tfn`, rune(first)) {
		return fmt.Sprintf("'%s' is an invalid start of a value.", stjPrintable(first)) + place
	}
	var mismatch *json.UnmarshalTypeError
	if errors.As(cause, &mismatch) {
		return "The JSON value could not be converted to the expected response." + place
	}
	return cause.Error()
}

// runtimeSchemaJSON posts one RuntimeEntitySchemaRequest for the merged reads of the two property tools and
// decodes the answer whatever its HTTP status, with the text those tools give in clio for a body that is not JSON.
// Other tools word the same fault differently in clio, so they keep readRichRuntimeSchema.
func (c *Client) runtimeSchemaJSON(ctx context.Context, body []byte, target any) error {
	response, err := c.serviceRequest(ctx, serviceCall{Route: schemaWriteEntRuntimeRoute, Body: body, Timeout: 45 * time.Second, Limit: maxResponseBytes})
	if err != nil {
		return err
	}
	if err := json.Unmarshal(response.payload, target); err != nil {
		return errors.New(schemaParserError(string(response.payload), "", err))
	}
	return nil
}

// schemaTrimBody drops surrounding whitespace and a byte-order mark; Creatio's WCF error pages start with one.
func schemaTrimBody(text string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(text), "\uFEFF"))
}

// schemaSignInPage is the HTML arm of clio's ReauthExecutor.IsSessionExpiredResponse: a page is the sign-in
// answer only when its first 4096 characters name Creatio's sign-in route. An error page that merely mentions a
// login is not one.
func schemaSignInPage(payload []byte) bool {
	text := schemaTrimBody(string(payload))
	if !strings.HasPrefix(text, "<") {
		return false
	}
	if runes := []rune(text); len(runes) > 4096 {
		text = string(runes[:4096])
	}
	lower := strings.ToLower(text)
	return strings.Contains(lower, "/login/") || strings.Contains(lower, `"bootstrap.login"`)
}
