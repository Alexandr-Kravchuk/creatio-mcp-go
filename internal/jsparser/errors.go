package jsparser

import "fmt"

// Cause tells how Acornima reports a script it refuses.
type Cause uint8

const (
	// CauseSyntax is a syntax error with a description and a place.
	CauseSyntax Cause = iota
	// CauseTooDeep is code nested too deeply. Acornima throws InsufficientExecutionStackException then,
	// without a place or a text of its own.
	CauseTooDeep
	// CauseOverflow is a reference to a group number above 2147483647 in a regular expression, such as
	// /\99999999999/. Acornima has no check for it and lets int.Parse throw an OverflowException.
	CauseOverflow
)

// SyntaxError is the first thing wrong with a script.
type SyntaxError struct {
	Cause Cause
	// Line counts from 1, Column from 0. Index is the offset. All three count UTF-16 units.
	Line, Column, Index int
	// Description is Acornima's text, the same V8 uses, without the place.
	Description string
}

func (e *SyntaxError) Error() string {
	return fmt.Sprintf("%s (%d:%d)", e.Description, e.Line, e.Column)
}

// The texts of Acornima. %s takes a name, a token or, in the regular expression texts, pattern and flags.
const (
	msgStrictDelete                                   = "Delete of an unqualified identifier in strict mode"
	msgInvalidCoverInitializedName                    = "Invalid shorthand property initializer"
	msgInvalidHexEscapeSequence                       = "Invalid hexadecimal escape sequence"
	msgForInOfLoopMultiBindings                       = "Invalid left-hand side in %s loop: Must have a single binding"
	msgLetInLexicalBinding                            = "let is disallowed as a lexically bound name"
	msgDeclarationMissingInitializer_Const            = "Missing initializer in const declaration"
	msgDeclarationMissingInitializer_Using            = "Missing initializer in using declaration"
	msgRegExpIncompleteQuantifier                     = "Invalid regular expression: /%s/%s: Incomplete quantifier"
	msgInvalidLhsInPostfixOp                          = "Invalid left-hand side expression in postfix operation"
	msgStrictWith                                     = "Strict mode code may not include a with statement"
	msgIllegalLanguageModeDirective                   = "Illegal '%s' directive in function with non-simple parameter list"
	msgInvalidUnicodeEscapeSequence                   = "Invalid Unicode escape sequence"
	msgVarRedeclaration                               = "Identifier '%s' has already been declared"
	msgMultipleDefaultsInSwitch                       = "More than one default clause in switch statement"
	msgInvalidPrivateFieldResolution                  = "Private field '%s' must be declared in an enclosing class"
	msgRegExpEscapeAtEndOfPattern                     = "Invalid regular expression: /%s/%s: \\ at end of pattern"
	msgRegExpInvalidClassSetOperation                 = "Invalid regular expression: /%s/%s: Invalid set operation in character class"
	msgParamDupe                                      = "Duplicate parameter name not allowed in this context"
	msgNoIterationStatement                           = "Illegal continue statement: no surrounding iteration statement"
	msgRegExpInvalidCharacterInClass                  = "Invalid regular expression: /%s/%s: Invalid character in character class"
	msgConstructorIsGenerator                         = "Class constructor may not be a generator"
	msgRegExpInvalidFlagGroup                         = "Invalid regular expression: /%s/%s: Invalid flag group"
	msgRegExpMultipleFlagDashes                       = "Invalid regular expression: /%s/%s: Multiple dashes in flag group"
	msgUnexpectedTokenRegExp                          = "Unexpected regular expression"
	msgRegExpInvalidNamedReference                    = "Invalid regular expression: /%s/%s: Invalid named reference"
	msgRegExpInvalidEscape                            = "Invalid regular expression: /%s/%s: Invalid escape"
	msgConstructorIsPrivate                           = "Class constructor may not be a private method"
	msgUnexpectedTokenString                          = "Unexpected string"
	msgUnexpectedTokenIdentifier                      = "Unexpected identifier '%s'"
	msgRegExpUnmatchedParen                           = "Invalid regular expression: /%s/%s: Unmatched ')'"
	msgOptionalChainingNoTemplate                     = "Invalid tagged template on optional chain"
	msgStrictEvalArguments                            = "Unexpected eval or arguments in strict mode"
	msgRegExpInvalidDecimalEscape                     = "Invalid regular expression: /%s/%s: Invalid decimal escape"
	msgInvalidPropertyBindingPattern                  = "Illegal property in declaration context"
	msgInvalidOrUnexpectedToken                       = "Invalid or unexpected token"
	msgNewlineAfterThrow                              = "Illegal newline after throw"
	msgStrictOctalLiteral                             = "Octal literals are not allowed in strict mode"
	msgRegExpInvalidGroup                             = "Invalid regular expression: /%s/%s: Invalid group"
	msgUnexpectedTokenNumber                          = "Unexpected number"
	msgForInOfLoopInitializer                         = "%s loop variable declaration may not have an initializer"
	msgRegExpInvalidClassPropertyName                 = "Invalid regular expression: /%s/%s: Invalid property name in character class"
	msgAsyncFunctionInSingleStatementContext          = "Async functions can only be declared at the top level or inside a block"
	msgUnexpectedToken                                = "Unexpected token '%s'"
	msgUnexpectedSuper                                = "'super' keyword unexpected here"
	msgInvalidEscapedReservedWord                     = "Keyword must not contain escaped characters"
	msgDeclarationMissingInitializer_Destructuring    = "Missing initializer in destructuring declaration"
	msgUnknownLabel                                   = "Undefined label '%s'"
	msgUnterminatedTemplateExpr                       = "Missing } in template expression"
	msgStrictDecimalWithLeadingZero                   = "Decimals with leading zeros are not allowed in strict mode"
	msgRegExpDuplicateCaptureGroupName                = "Invalid regular expression: /%s/%s: Duplicate capture group name"
	msgImportCallNotNewExpression                     = "Cannot use new with %s"
	msgTrailingNumericSeparator                       = "Numeric separators are not allowed at the end of numeric literals"
	msgImportMetaOutsideModule                        = "Cannot use 'import.meta' outside a module"
	msgUnexpectedReserved                             = "Unexpected reserved word"
	msgUnexpectedStrictReserved                       = "Unexpected strict mode reserved word"
	msgInvalidEscapedMetaProperty                     = "'%s' must not contain escaped characters"
	msgOptionalChainingNoNew                          = "Invalid optional chain from new expression"
	msgSloppyFunction                                 = "In non-strict mode code, functions can only be declared at top level, inside a block, or as the body of an if statement"
	msgUndefinedUnicodeCodePoint                      = "Undefined Unicode code-point"
	msgRegExpNegatedCharacterClassWithStrings         = "Invalid regular expression: /%s/%s: Negated character class may contain strings"
	msgYieldInParameter                               = "Yield expression not allowed in formal parameter"
	msgInvalidRegExpFlags                             = "Invalid regular expression flags"
	msgRegExpRepeatedFlag                             = "Invalid regular expression: /%s/%s: Repeated flag in flag group"
	msgBadGetterArity                                 = "Getter must not have any formal parameters"
	msgImportOutsideModule                            = "Cannot use import statement outside a module"
	msgRegExpInvalidCharacterClass                    = "Invalid regular expression: /%s/%s: Invalid character class"
	msgParamAfterRest                                 = "Rest parameter must be last formal parameter"
	msgUnexpectedTemplateString                       = "Unexpected template string"
	msgDuplicateConstructor                           = "A class may only have one constructor"
	msgInvalidDestructuringTarget                     = "Invalid destructuring assignment target"
	msgConstructorIsAccessor                          = "Class constructor may not be an accessor"
	msgConstructorIsAsync                             = "Class constructor may not be an async method"
	msgStaticPrototype                                = "Classes may not have a static property named 'prototype'"
	msgImportMissingSpecifier                         = "%s requires a specifier"
	msgBadSetterRestParameter                         = "Setter function argument must not be a rest parameter"
	msgRegExpLoneQuantifierBrackets                   = "Invalid regular expression: /%s/%s: Lone quantifier brackets"
	msgDeletePrivateField                             = "Private fields can not be deleted"
	msgArgumentsDisallowedInInitializerAndStaticBlock = "'arguments' is not allowed in class field initializer or static initialization block"
	msgAwaitNotInAsyncContext                         = "await is only valid in async functions and the top level bodies of modules"
	msgAwaitExpressionFormalParameter                 = "Illegal await-expression in formal parameters of async function"
	msgStrictFunction                                 = "In strict mode code, functions can only be declared at top level or inside a block"
	msgRegExpInvalidCaptureGroupName                  = "Invalid regular expression: /%s/%s: Invalid capture group name"
	msgUnexpectedNewTarget                            = "new.target expression is not allowed here"
	msgRegExpInvalidPropertyName                      = "Invalid regular expression: /%s/%s: Invalid property name"
	msgRegExpInvalidNamedCaptureReference             = "Invalid regular expression: /%s/%s: Invalid named capture referenced"
	msgElementAfterRest                               = "Rest element must be last element"
	msgConstructorClassField                          = "Classes may not have a field named 'constructor'"
	msgRegExpInvalidQuantifier                        = "Invalid regular expression: /%s/%s: Invalid quantifier"
	msgTemplate8Or9Escape                             = "\\8 and \\9 are not allowed in template strings"
	msgIllegalContinue                                = "'%s' does not denote an iteration statement"
	msgInvalidLhsInAssignment                         = "Invalid left-hand side in assignment"
	msgLabelRedeclaration                             = "Label '%s' has already been declared"
	msgStrict8Or9Escape                               = "\\8 and \\9 are not allowed in strict mode"
	msgRestDefaultInitializer                         = "Rest parameter may not have a default initializer"
	msgInvalidRestAssignmentPattern                   = "`...` must be followed by an assignable reference in assignment contexts"
	msgContinuousNumericSeparator                     = "Only one underscore is allowed as numeric separator"
	msgInvalidLhsInFor                                = "Invalid left-hand side in for-loop"
	msgNoCatchOrFinally                               = "Missing catch or finally after try"
	msgIllegalBreak                                   = "Illegal break statement"
	msgDeclarationMissingInitializer_AwaitUsing       = "Missing initializer in await using declaration"
	msgForOfLet                                       = "The left-hand side of a for-of loop may not start with 'let'"
	msgGeneratorInSingleStatementContext              = "Generators can only be declared at the top level or inside a block"
	msgUnexpectedEOS                                  = "Unexpected end of input"
	msgRegExpInvalidUnicodeEscape                     = "Invalid regular expression: /%s/%s: Invalid Unicode escape"
	msgIllegalReturn                                  = "Illegal return statement"
	msgStrictOctalEscape                              = "Octal escape sequences are not allowed in strict mode"
	msgForOfAsync                                     = "The left-hand side of a for-of loop may not be 'async'"
	msgRegExpRangeOutOfOrderCharacterClass            = "Invalid regular expression: /%s/%s: Range out of order in character class"
	msgAwaitBindingIdentifier                         = "'await' is not a valid identifier name in an async function"
	msgInvalidUsingInForInLoop                        = "Invalid 'using' in for-in loop"
	msgUnterminatedRegExp                             = "Invalid regular expression: missing /"
	msgBadSetterArity                                 = "Setter must have exactly one formal parameter"
	msgDuplicateProto                                 = "Duplicate __proto__ fields are not allowed in object literals"
	msgRegExpUnterminatedCharacterClass               = "Invalid regular expression: /%s/%s: Unterminated character class"
	msgZeroDigitNumericSeparator                      = "Numeric separator can not be used after leading 0"
	msgRegExpUnterminatedGroup                        = "Invalid regular expression: /%s/%s: Unterminated group"
	msgInvalidLhsInPrefixOp                           = "Invalid left-hand side expression in prefix operation"
	msgRegExpRangeOutOfOrder                          = "Invalid regular expression: /%s/%s: numbers out of order in {} quantifier"
	msgUnexpectedTokenUnaryExponentiation             = "Unary operator used immediately before exponentiation expression. Parenthesis must be used to disambiguate operator precedence"
	msgRegExpNothingToRepeat                          = "Invalid regular expression: /%s/%s: Nothing to repeat"
	msgTemplateOctalLiteral                           = "Octal escape sequences are not allowed in template strings"
)
