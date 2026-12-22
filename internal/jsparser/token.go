package jsparser

type tokenKind uint8

const (
	tokenPunctuator tokenKind = iota + 1
	tokenKeyword
	tokenIdentifier
	tokenNull
	tokenBoolean
	tokenString
	tokenNumber
	tokenBigInt
	tokenRegExp
	tokenTemplate
	tokenEOF
)

// tokenType is the type of a token. The token types are single values, compared by address.
type tokenType struct {
	kind tokenKind
	// label is the text error messages use for a keyword.
	label string
	// startsExpression tells whether an expression may begin with the token; only yield asks.
	startsExpression bool
	isLoop           bool
	isAssignment     bool
	prefix, postfix  bool
	// precedence is the binding strength of a binary operator, 0 for other tokens.
	precedence int
}

// isKeyword tells whether the token is a reserved word of the language, "null" and "true" included.
func (t *tokenType) isKeyword() bool {
	return t.kind == tokenKeyword || t.kind == tokenNull || t.kind == tokenBoolean
}

// isPropertyLiteral tells whether the token is a literal that can name a property.
func (t *tokenType) isPropertyLiteral() bool {
	return t.kind == tokenString || t.kind == tokenNumber || t.kind == tokenBigInt
}

var (
	ttEOF             = &tokenType{kind: tokenEOF}
	ttName            = &tokenType{kind: tokenIdentifier, startsExpression: true}
	ttPrivateID       = &tokenType{kind: tokenIdentifier, startsExpression: true}
	ttNumber          = &tokenType{kind: tokenNumber, startsExpression: true}
	ttBigInt          = &tokenType{kind: tokenBigInt, startsExpression: true}
	ttRegExp          = &tokenType{kind: tokenRegExp, startsExpression: true}
	ttString          = &tokenType{kind: tokenString, startsExpression: true}
	ttTemplate        = &tokenType{kind: tokenTemplate}
	ttInvalidTemplate = &tokenType{kind: tokenTemplate}

	ttBracketLeft     = &tokenType{kind: tokenPunctuator, startsExpression: true}
	ttBracketRight    = &tokenType{kind: tokenPunctuator}
	ttBraceLeft       = &tokenType{kind: tokenPunctuator, startsExpression: true}
	ttBraceRight      = &tokenType{kind: tokenPunctuator}
	ttParenLeft       = &tokenType{kind: tokenPunctuator, startsExpression: true}
	ttParenRight      = &tokenType{kind: tokenPunctuator}
	ttComma           = &tokenType{kind: tokenPunctuator}
	ttSemicolon       = &tokenType{kind: tokenPunctuator}
	ttColon           = &tokenType{kind: tokenPunctuator}
	ttDot             = &tokenType{kind: tokenPunctuator}
	ttQuestion        = &tokenType{kind: tokenPunctuator}
	ttQuestionDot     = &tokenType{kind: tokenPunctuator}
	ttArrow           = &tokenType{kind: tokenPunctuator}
	ttEllipsis        = &tokenType{kind: tokenPunctuator}
	ttBackQuote       = &tokenType{kind: tokenPunctuator, startsExpression: true}
	ttDollarBraceLeft = &tokenType{kind: tokenPunctuator, startsExpression: true}

	ttEq         = &tokenType{kind: tokenPunctuator, isAssignment: true}
	ttAssign     = &tokenType{kind: tokenPunctuator, isAssignment: true}
	ttIncDec     = &tokenType{kind: tokenPunctuator, startsExpression: true, prefix: true, postfix: true}
	ttPrefixOp   = &tokenType{kind: tokenPunctuator, startsExpression: true, prefix: true}
	ttLogicalOr  = &tokenType{kind: tokenPunctuator, precedence: 1}
	ttCoalesce   = &tokenType{kind: tokenPunctuator, precedence: 1}
	ttLogicalAnd = &tokenType{kind: tokenPunctuator, precedence: 2}
	ttBitwiseOr  = &tokenType{kind: tokenPunctuator, precedence: 3}
	ttBitwiseXor = &tokenType{kind: tokenPunctuator, precedence: 4}
	ttBitwiseAnd = &tokenType{kind: tokenPunctuator, precedence: 5}
	ttEquality   = &tokenType{kind: tokenPunctuator, precedence: 6}
	ttRelational = &tokenType{kind: tokenPunctuator, precedence: 7}
	ttBitShift   = &tokenType{kind: tokenPunctuator, precedence: 8}
	ttPlusMinus  = &tokenType{kind: tokenPunctuator, startsExpression: true, prefix: true, precedence: 9}
	ttModulo     = &tokenType{kind: tokenPunctuator, precedence: 10}
	ttStar       = &tokenType{kind: tokenPunctuator, precedence: 10}
	ttSlash      = &tokenType{kind: tokenPunctuator, precedence: 10}
	ttStarStar   = &tokenType{kind: tokenPunctuator}

	ttBreak      = &tokenType{kind: tokenKeyword, label: "break"}
	ttCase       = &tokenType{kind: tokenKeyword, label: "case"}
	ttCatch      = &tokenType{kind: tokenKeyword, label: "catch"}
	ttContinue   = &tokenType{kind: tokenKeyword, label: "continue"}
	ttDebugger   = &tokenType{kind: tokenKeyword, label: "debugger"}
	ttDefault    = &tokenType{kind: tokenKeyword, label: "default"}
	ttDo         = &tokenType{kind: tokenKeyword, label: "do", isLoop: true}
	ttElse       = &tokenType{kind: tokenKeyword, label: "else"}
	ttFinally    = &tokenType{kind: tokenKeyword, label: "finally"}
	ttFor        = &tokenType{kind: tokenKeyword, label: "for", isLoop: true}
	ttFunction   = &tokenType{kind: tokenKeyword, label: "function", startsExpression: true}
	ttIf         = &tokenType{kind: tokenKeyword, label: "if"}
	ttReturn     = &tokenType{kind: tokenKeyword, label: "return"}
	ttSwitch     = &tokenType{kind: tokenKeyword, label: "switch"}
	ttThrow      = &tokenType{kind: tokenKeyword, label: "throw"}
	ttTry        = &tokenType{kind: tokenKeyword, label: "try"}
	ttVar        = &tokenType{kind: tokenKeyword, label: "var"}
	ttConst      = &tokenType{kind: tokenKeyword, label: "const"}
	ttWhile      = &tokenType{kind: tokenKeyword, label: "while", isLoop: true}
	ttWith       = &tokenType{kind: tokenKeyword, label: "with"}
	ttNew        = &tokenType{kind: tokenKeyword, label: "new", startsExpression: true}
	ttThis       = &tokenType{kind: tokenKeyword, label: "this", startsExpression: true}
	ttSuper      = &tokenType{kind: tokenKeyword, label: "super", startsExpression: true}
	ttClass      = &tokenType{kind: tokenKeyword, label: "class", startsExpression: true}
	ttExtends    = &tokenType{kind: tokenKeyword, label: "extends"}
	ttExport     = &tokenType{kind: tokenKeyword, label: "export"}
	ttImport     = &tokenType{kind: tokenKeyword, label: "import", startsExpression: true}
	ttNull       = &tokenType{kind: tokenNull, label: "null", startsExpression: true}
	ttTrue       = &tokenType{kind: tokenBoolean, label: "true", startsExpression: true}
	ttFalse      = &tokenType{kind: tokenBoolean, label: "false", startsExpression: true}
	ttIn         = &tokenType{kind: tokenKeyword, label: "in", precedence: 7}
	ttInstanceOf = &tokenType{kind: tokenKeyword, label: "instanceof", precedence: 7}
	ttTypeOf     = &tokenType{kind: tokenKeyword, label: "typeof", startsExpression: true, prefix: true}
	ttVoid       = &tokenType{kind: tokenKeyword, label: "void", startsExpression: true, prefix: true}
	ttDelete     = &tokenType{kind: tokenKeyword, label: "delete", startsExpression: true, prefix: true}
)

// keywords finds the token type of a reserved word.
var keywords = func() map[string]*tokenType {
	types := []*tokenType{ttBreak, ttCase, ttCatch, ttContinue, ttDebugger, ttDefault, ttDo, ttElse, ttFinally,
		ttFor, ttFunction, ttIf, ttReturn, ttSwitch, ttThrow, ttTry, ttVar, ttConst, ttWhile, ttWith, ttNew, ttThis,
		ttSuper, ttClass, ttExtends, ttExport, ttImport, ttNull, ttTrue, ttFalse, ttIn, ttInstanceOf, ttTypeOf,
		ttVoid, ttDelete}
	byLabel := make(map[string]*tokenType, len(types))
	for _, t := range types {
		byLabel[t.label] = t
	}
	return byLabel
}()
