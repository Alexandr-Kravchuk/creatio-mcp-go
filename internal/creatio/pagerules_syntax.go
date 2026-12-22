package creatio

import (
	"fmt"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/jsparser"
)

// pageSyntaxResult is PageBodySyntaxValidationResult. Line and column count from 1; a valid body has zeros
// and no message.
type pageSyntaxResult struct {
	IsValid bool
	Line    int
	Column  int
	Message string
}

const pageSyntaxTooDeep = "JavaScript body nesting depth exceeds the safe parser limit (potential hostile input or LLM truncation artifact)."

// pageRuleSyntax is PageBodySyntaxValidator.Validate: the first syntax error of a page body. An empty body is
// valid; clio refuses it elsewhere.
func pageRuleSyntax(body string) pageSyntaxResult {
	result, _ := pageRuleSyntaxAndParse(body)
	return result
}

// pageRuleSyntaxAndParse is PageBodySyntaxValidator.ValidateAndParse. It also returns the parsed body, nil
// when the syntax is wrong.
func pageRuleSyntaxAndParse(body string) (pageSyntaxResult, *jsparser.Program) {
	program, err := jsparser.ParseScript(body)
	if err == nil {
		return pageSyntaxResult{IsValid: true}, program
	}
	switch err.Cause {
	case jsparser.CauseTooDeep:
		return pageSyntaxResult{Line: 1, Column: 1, Message: pageSyntaxTooDeep}, nil
	case jsparser.CauseOverflow:
		// clio catches only syntax errors and the lack of stack, so this one reaches the tool.
		panic(pageRuleException{"OverflowException", err.Description})
	}
	return pageSyntaxResult{Line: err.Line, Column: err.Column + 1, Message: err.Description}, nil
}

// pageSyntaxFormatError is PageBodySyntaxValidator.FormatError, the text update-page and sync-pages return.
func pageSyntaxFormatError(result pageSyntaxResult) string {
	if result.IsValid {
		panic(pageRuleException{"ArgumentException",
			"FormatError is only meaningful for invalid results. (Parameter 'result')"})
	}
	return fmt.Sprintf("JavaScript syntax error at line %d, column %d: %s. The body was NOT sent to Creatio.",
		result.Line, result.Column, result.Message)
}
