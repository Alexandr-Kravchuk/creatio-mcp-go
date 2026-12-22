package jsparser

// parseDirectives parses the strings at the start of a script or a function. "use strict" among them makes
// the rest strict code; allowStrict is false in a function whose parameters are not plain names.
func (p *parser) parseDirectives(allowStrict bool) []*Node {
	var list []*Node
	legacyOctalPos := -1
	sawStrict := false
	for p.t.typ == ttString {
		if legacyOctalPos < 0 {
			legacyOctalPos = p.t.legacyOctalPos
		}
		start := p.startNode()
		expr := p.parseExpression(nil, 0)
		n := p.node(KindExpressionStatement, expr, nil, nil, nil)
		isDirective := expr.Kind == KindLiteral && expr.LiteralKind == LiteralString
		if isDirective {
			n.Kind = KindDirective
			n.Value = p.t.text(p.t.input[expr.Start+1 : expr.End-1])
			if !sawStrict && n.Value == "use strict" {
				p.useStrict(start.index, allowStrict, legacyOctalPos)
				sawStrict = true
			}
		}
		p.semicolon()
		list = append(list, p.finish(n, start))
		if !isDirective {
			break
		}
	}
	return list
}

func (p *parser) useStrict(pos int, allowed bool, legacyOctalPos int) {
	if !allowed {
		p.raisef(pos, msgIllegalLanguageModeDirective, "use strict")
	}
	if !p.strict && legacyOctalPos >= 0 {
		if c := p.t.input[legacyOctalPos+1]; c == '8' || c == '9' {
			p.raise(legacyOctalPos, msgStrict8Or9Escape)
		}
		p.raise(legacyOctalPos, msgStrictOctalEscape)
	}
	p.strict = true
}

// parseStatement parses a statement. context is not 0 where the statement is the body of another one.
func (p *parser) parseStatement(context statementContext, topLevel bool) *Node {
	p.enter()
	start := p.startNode()
	if p.isLet(context) {
		return p.leave(p.parseVariableStatement(start, DeclarationLet, context))
	}
	typ := p.t.typ
	if typ.kind == tokenKeyword {
		if n := p.parseKeywordStatement(start, context, topLevel); n != nil {
			return p.leave(n)
		}
	}
	switch {
	case typ == ttBraceLeft:
		return p.leave(p.parseBlock(true))
	case typ == ttSemicolon:
		p.next()
		return p.leave(p.finish(p.newNode(KindEmpty), start))
	case p.isAsyncFunction():
		if context != 0 {
			p.raise(p.t.start, msgAsyncFunctionInSingleStatementContext)
		}
		p.next()
		p.next()
		return p.leave(p.parseFunction(start, functionStatement, true, 0))
	}
	if p.allowUsing() {
		if kind, ok := p.isUsing(false); ok {
			return p.leave(p.parseUsingStatement(start, kind, context))
		}
	}
	name := p.t.value
	expr := p.parseExpression(nil, 0)
	if typ == ttName && expr.Kind == KindIdentifier && p.eat(ttColon) {
		return p.leave(p.parseLabeled(start, name, expr, context))
	}
	return p.leave(p.parseExpressionStatement(start, expr))
}

// parseKeywordStatement parses a statement that starts with a keyword. It returns nil when the keyword
// starts an expression.
func (p *parser) parseKeywordStatement(start marker, context statementContext, topLevel bool) *Node {
	switch p.t.typ {
	case ttBreak, ttContinue:
		return p.parseBreakContinue(start)
	case ttDebugger:
		p.next()
		p.semicolon()
		return p.finish(p.newNode(KindDebugger), start)
	case ttDo:
		return p.parseDoWhile(start)
	case ttFor:
		return p.parseFor(start)
	case ttFunction:
		return p.parseFunctionStatement(start, context)
	case ttClass:
		if context != 0 {
			p.unexpected()
		}
		p.next()
		return p.parseClass(start, true)
	case ttIf:
		return p.parseIf(start)
	case ttReturn:
		return p.parseReturn(start)
	case ttSwitch:
		return p.parseSwitch(start)
	case ttThrow:
		return p.parseThrow(start)
	case ttTry:
		return p.parseTry(start)
	case ttConst:
		return p.parseVariableStatement(start, DeclarationConst, context)
	case ttVar:
		return p.parseVariableStatement(start, DeclarationVar, context)
	case ttWhile:
		p.next()
		test := p.parseParenExpression()
		return p.finish(p.node(KindWhile, test, nil, nil, p.parseLoopBody(inWhile)), start)
	case ttWith:
		return p.parseWith(start)
	case ttExport, ttImport:
		return p.parseImportExport(start, topLevel)
	}
	return nil
}

// parseImportExport refuses the declarations of a module. Only import() is left for a script.
func (p *parser) parseImportExport(start marker, topLevel bool) *Node {
	if p.t.typ == ttImport {
		pos, _ := p.t.peek(p.t.pos, p.t.line)
		if c := charAt(p.t.input, pos, len(p.t.input)); c == '(' || c == '.' {
			return p.parseExpressionStatement(start, p.parseExpression(nil, 0))
		}
		if topLevel {
			p.raise(p.t.start, msgImportOutsideModule)
		}
	}
	p.unexpected()
	return nil
}

func (p *parser) parseFunctionStatement(start marker, context statementContext) *Node {
	kind := functionStatement
	if context != 0 {
		kind = functionHanging
		if p.strict {
			p.raise(p.t.start, msgStrictFunction)
		}
		if context != inLabel && context != inIf {
			p.raise(p.t.start, msgSloppyFunction)
		}
	}
	p.next()
	return p.parseFunction(start, kind, false, 0)
}

func (p *parser) parseExpressionStatement(start marker, expr *Node) *Node {
	p.semicolon()
	return p.finish(p.node(KindExpressionStatement, expr, nil, nil, nil), start)
}

func (p *parser) parseLabeled(start marker, name string, id *Node, context statementContext) *Node {
	for _, l := range p.labels {
		if l.name == name {
			p.raisef(int(id.Start), msgLabelRedeclaration, name)
		}
	}
	kind := labelPlain
	if p.t.typ.isLoop {
		kind = labelLoop
	} else if p.t.typ == ttSwitch {
		kind = labelSwitch
	}
	// In "a: b: while (1)" the kind of b reaches a, but no label further out: Acornima compares a label's
	// statement with the start of this one.
	for i := len(p.labels) - 1; i >= 0 && p.labels[i].statementStart == start.index; i-- {
		p.labels[i].kind = kind
	}
	p.labels = append(p.labels, label{kind, name, p.t.start})
	body := p.parseStatement(context|inLabel, false)
	p.popLabel()
	return p.finish(p.node(KindLabeled, id, nil, nil, body), start)
}

func (p *parser) popLabel() { p.labels = p.labels[:len(p.labels)-1] }

func (p *parser) parseLoopBody(context statementContext) *Node {
	p.labels = append(p.labels, label{kind: labelLoop})
	body := p.parseStatement(context, false)
	p.popLabel()
	return body
}

func (p *parser) parseBreakContinue(start marker) *Node {
	isBreak := p.t.typ == ttBreak
	n := p.newNode(KindContinue)
	if isBreak {
		n.Kind = KindBreak
	}
	p.next()
	if p.eat(ttSemicolon) || p.canInsertSemicolon() {
		p.checkUnlabeledJump(start.index, isBreak)
		return p.finish(n, start)
	}
	if p.t.typ != ttName {
		p.unexpected()
	}
	n.a = p.parseIdentifier()
	p.semicolon()
	p.checkLabeledJump(start.index, n.a, isBreak)
	return p.finish(n, start)
}

func (p *parser) checkUnlabeledJump(pos int, isBreak bool) {
	for _, l := range p.labels {
		if l.kind == labelLoop || isBreak && l.kind == labelSwitch {
			return
		}
	}
	if isBreak {
		p.raise(pos, msgIllegalBreak)
	}
	p.raise(pos, msgNoIterationStatement)
}

func (p *parser) checkLabeledJump(pos int, id *Node, isBreak bool) {
	for _, l := range p.labels {
		if l.name != id.Name {
			continue
		}
		if !isBreak && l.kind != labelLoop {
			p.raisef(pos, msgIllegalContinue, id.Name)
		}
		return
	}
	p.raisef(int(id.Start), msgUnknownLabel, id.Name)
}

// parseBlock parses a block. The block of a catch clause shares the scope of its parameter.
func (p *parser) parseBlock(ownScope bool) *Node {
	start := p.startNode()
	p.expect(ttBraceLeft)
	if ownScope {
		p.enterScope(0)
	}
	n := p.newNode(KindBlock)
	for !p.eat(ttBraceRight) {
		n.list = append(n.list, p.parseStatement(0, false))
	}
	if ownScope {
		p.exitScope()
	}
	return p.finish(n, start)
}

func (p *parser) parseDoWhile(start marker) *Node {
	p.next()
	body := p.parseLoopBody(inDo)
	p.expect(ttWhile)
	test := p.parseParenExpression()
	p.eat(ttSemicolon)
	return p.finish(p.node(KindDoWhile, test, nil, nil, body), start)
}

func (p *parser) parseIf(start marker) *Node {
	p.next()
	test := p.parseParenExpression()
	consequent := p.parseStatement(inIf, false)
	var alternate *Node
	if p.eat(ttElse) {
		alternate = p.parseStatement(inIf, false)
	}
	return p.finish(p.node(KindIf, test, consequent, alternate, nil), start)
}

func (p *parser) parseReturn(start marker) *Node {
	if !p.inFunction() {
		p.raise(p.t.start, msgIllegalReturn)
	}
	p.next()
	n := p.newNode(KindReturn)
	if !p.eat(ttSemicolon) && !p.canInsertSemicolon() {
		n.a = p.parseExpression(nil, 0)
		p.semicolon()
	}
	return p.finish(n, start)
}

func (p *parser) parseThrow(start marker) *Node {
	p.next()
	if p.onNewLine() {
		p.raise(p.t.lastEnd, msgNewlineAfterThrow)
	}
	argument := p.parseExpression(nil, 0)
	p.semicolon()
	return p.finish(p.node(KindThrow, argument, nil, nil, nil), start)
}

func (p *parser) parseWith(start marker) *Node {
	if p.strict {
		p.raise(p.t.start, msgStrictWith)
	}
	p.next()
	object := p.parseParenExpression()
	return p.finish(p.node(KindWith, object, nil, nil, p.parseStatement(inWith, false)), start)
}

func (p *parser) parseSwitch(start marker) *Node {
	p.next()
	n := p.node(KindSwitch, p.parseParenExpression(), nil, nil, nil)
	p.expect(ttBraceLeft)
	p.labels = append(p.labels, label{kind: labelSwitch})
	p.enterScope(scopeSwitch)
	hasDefault := false
	for !p.eat(ttBraceRight) {
		caseStart := p.startNode()
		c := p.newNode(KindSwitchCase)
		switch p.t.typ {
		case ttCase:
			p.next()
			c.a = p.parseExpression(nil, 0)
		case ttDefault:
			if hasDefault {
				p.raise(p.t.start, msgMultipleDefaultsInSwitch)
			}
			hasDefault = true
			p.next()
		default:
			p.unexpected()
		}
		p.expect(ttColon)
		for p.t.typ != ttBraceRight && p.t.typ != ttCase && p.t.typ != ttDefault {
			c.list = append(c.list, p.parseStatement(0, false))
		}
		n.list = append(n.list, p.finish(c, caseStart))
	}
	p.exitScope()
	p.popLabel()
	return p.finish(n, start)
}

func (p *parser) parseTry(start marker) *Node {
	p.next()
	n := p.newNode(KindTry)
	n.a = p.parseBlock(true)
	if p.t.typ == ttCatch {
		n.b = p.parseCatch()
	}
	if p.eat(ttFinally) {
		n.c = p.parseBlock(true)
	}
	if n.b == nil && n.c == nil {
		p.raise(p.t.lastEnd, msgNoCatchOrFinally)
	}
	return p.finish(n, start)
}

func (p *parser) parseCatch() *Node {
	start := p.startNode()
	p.next()
	var param *Node
	if p.eat(ttParenLeft) {
		param = p.parseCatchParam()
	} else {
		p.enterScope(0)
	}
	body := p.parseBlock(false)
	p.exitScope()
	return p.finish(p.node(KindCatchClause, param, nil, nil, body), start)
}

func (p *parser) parseCatchParam() *Node {
	param := p.parseBinding()
	if param.Kind == KindIdentifier {
		p.enterScope(scopeSimpleCatch)
		p.checkPattern(param, bindSimpleCatch, nil, false, false, leftUnknown)
	} else {
		p.enterScope(0)
		p.checkPattern(param, bindLexical, nil, false, false, leftUnknown)
	}
	p.expect(ttParenRight)
	return param
}

func (p *parser) parseVariableStatement(start marker, kind DeclarationKind, context statementContext) *Node {
	if context != 0 && kind != DeclarationVar {
		p.unexpected()
	}
	p.next()
	n := p.parseDeclarators(kind, false)
	p.semicolon()
	return p.finish(n, start)
}

func (p *parser) parseUsingStatement(start marker, kind DeclarationKind, context statementContext) *Node {
	if kind == DeclarationAwaitUsing {
		if !p.canAwait() {
			p.raise(p.t.start, msgAwaitNotInAsyncContext)
		}
		p.next()
	}
	p.next()
	if context != 0 {
		p.unexpected()
	}
	n := p.parseDeclarators(kind, false)
	p.semicolon()
	return p.finish(n, start)
}

// parseDeclarators parses what follows the keyword of a declaration. The caller sets the place.
func (p *parser) parseDeclarators(kind DeclarationKind, isFor bool) *Node {
	n := p.newNode(KindVariableDeclaration)
	n.DeclarationKind = kind
	isUsing := kind == DeclarationUsing || kind == DeclarationAwaitUsing
	for {
		start := p.startNode()
		var id, init *Node
		if isUsing {
			id = p.parseIdentifier()
		} else {
			id = p.parseBinding()
		}
		if kind == DeclarationVar {
			p.checkPattern(id, bindVar, nil, false, false, leftUnknown)
		} else {
			p.checkPattern(id, bindLexical, nil, false, false, leftUnknown)
		}
		if p.eat(ttEq) {
			context := expressionContext(0)
			if isFor {
				context = inForInit
			}
			init = p.parseMaybeAssign(nil, context)
		} else {
			p.checkMissingInit(id, kind, isFor)
		}
		n.list = append(n.list, p.finish(p.node(KindVariableDeclarator, id, init, nil, nil), start))
		if !p.eat(ttComma) {
			return n
		}
	}
}

func (p *parser) checkMissingInit(id *Node, kind DeclarationKind, isFor bool) {
	inHead := p.t.typ == ttIn || p.isContextual("of")
	switch {
	case kind == DeclarationConst && !inHead:
		p.raise(p.t.lastEnd, msgDeclarationMissingInitializer_Const)
	case kind == DeclarationUsing && !inHead:
		p.raise(p.t.lastEnd, msgDeclarationMissingInitializer_Using)
	case kind == DeclarationAwaitUsing && !inHead:
		p.raise(p.t.lastEnd, msgDeclarationMissingInitializer_AwaitUsing)
	case id.Kind != KindIdentifier && (!isFor || !inHead):
		p.raise(p.t.lastEnd, msgDeclarationMissingInitializer_Destructuring)
	}
}

// parseFor parses all four forms of for. awaitPos is the place of "await" in "for await", or -1.
func (p *parser) parseFor(start marker) *Node {
	p.next()
	awaitPos := -1
	if p.isContextual("await") {
		if !p.canAwait() {
			p.raise(p.t.start, msgUnexpectedReserved)
		}
		awaitPos = p.t.start
		p.next()
	}
	p.labels = append(p.labels, label{kind: labelLoop})
	p.enterScope(0)
	p.expect(ttParenLeft)
	var n *Node
	if p.t.typ == ttSemicolon {
		p.refuseAwait(awaitPos)
		n = p.parseForRest(nil)
	} else {
		n = p.parseForHead(awaitPos)
	}
	n.d = p.parseStatement(inFor, false)
	p.exitScope()
	p.popLabel()
	return p.finish(n, start)
}

// refuseAwait refuses the "await" of "for await" where the loop is no for-of.
func (p *parser) refuseAwait(awaitPos int) {
	if awaitPos >= 0 {
		p.unexpectedToken(awaitPos, ttName, "await")
	}
}

func (p *parser) parseForHead(awaitPos int) *Node {
	start := p.startNode()
	kind := DeclarationVar
	isDeclaration, isUsing := true, false
	switch {
	case p.t.typ == ttVar:
	case p.t.typ == ttConst:
		kind = DeclarationConst
	case p.isLet(0):
		kind = DeclarationLet
	default:
		kind, isUsing = p.isUsing(true)
		isDeclaration = isUsing
	}
	if !isDeclaration {
		return p.parseForExpression(awaitPos)
	}
	p.next()
	if isUsing && kind == DeclarationAwaitUsing {
		if !p.canAwait() {
			p.unexpected()
		}
		p.next()
	}
	init := p.finish(p.parseDeclarators(kind, true), start)
	if n := p.parseForInOfDeclaration(init, awaitPos); n != nil {
		return n
	}
	p.refuseAwait(awaitPos)
	return p.parseForRest(init)
}

// parseForInOfDeclaration goes on after "for (var a" when "in" or "of" follows, and returns nil otherwise.
func (p *parser) parseForInOfDeclaration(init *Node, awaitPos int) *Node {
	isIn := p.t.typ == ttIn
	if !isIn && !p.isContextual("of") {
		return nil
	}
	pos := int(init.Start)
	loop := "for-of"
	if isIn {
		loop = "for-in"
	}
	if len(init.list) != 1 {
		p.raisef(pos, msgForInOfLoopMultiBindings, loop)
	}
	first := init.list[0]
	if isIn {
		isUsing := init.DeclarationKind == DeclarationUsing || init.DeclarationKind == DeclarationAwaitUsing
		if isUsing && first.b == nil {
			p.raise(pos, msgInvalidUsingInForInLoop)
		}
		p.refuseAwait(awaitPos)
	}
	p.next()
	// "for (var a = 1 in b)" is an old form that sloppy code may still use.
	oldForm := isIn && !p.strict && init.DeclarationKind == DeclarationVar && first.a.Kind == KindIdentifier
	if first.b != nil && !oldForm {
		p.raisef(int(first.a.Start), msgForInOfLoopInitializer, loop)
	}
	return p.parseForInOfRest(init, isIn, awaitPos >= 0)
}

func (p *parser) parseForInOfRest(left *Node, isIn, await bool) *Node {
	n := p.newNode(KindForOf)
	n.a, n.Await = left, await
	if isIn {
		n.Kind = KindForIn
		n.b = p.parseExpression(nil, 0)
	} else {
		n.b = p.parseMaybeAssign(nil, 0)
	}
	p.expect(ttParenRight)
	return n
}

// parseForExpression parses a head that starts with an expression.
func (p *parser) parseForExpression(awaitPos int) *Node {
	startsWithLet := p.isContextual("let")
	escaped := p.t.containsEscape
	errs := newPatternErrors()
	startPos, outerPos := p.t.start, p.forInitPos
	p.forInitPos = startPos
	var init *Node
	if awaitPos < 0 {
		init = p.parseExpression(&errs, inForInit)
	} else {
		init = p.parseMemberExpression(&errs, inForInit|inAwaitForInit)
	}
	p.forInitPos = outerPos
	isIn := p.t.typ == ttIn
	if !isIn && !p.isContextual("of") {
		if awaitPos >= 0 {
			p.unexpected()
		}
		p.raiseExpressionErrors(&errs)
		return p.parseForRest(init)
	}
	if isIn {
		p.refuseAwait(awaitPos)
	} else {
		isAsync := init.Kind == KindIdentifier && init.Name == "async" && !escaped && int(init.Start) == startPos
		if awaitPos < 0 && isAsync {
			p.raise(startPos, msgForOfAsync)
		}
		if startsWithLet {
			p.raise(int(init.Start), msgForOfLet)
		}
	}
	init = p.toAssignable(init, &errs, false, errs.inPattern, !p.strict, leftForInOf)
	p.checkPattern(init, bindNone, nil, errs.inPattern, !p.strict, leftForInOf)
	p.next()
	return p.parseForInOfRest(init, isIn, awaitPos >= 0)
}

// parseForRest parses the head of a plain for loop from its first semicolon on.
func (p *parser) parseForRest(init *Node) *Node {
	n := p.node(KindFor, nil, init, nil, nil)
	p.expect(ttSemicolon)
	if p.t.typ != ttSemicolon {
		n.a = p.parseExpression(nil, 0)
	}
	p.expect(ttSemicolon)
	if p.t.typ != ttParenRight {
		n.c = p.parseExpression(nil, 0)
	}
	p.expect(ttParenRight)
	return n
}

// isLet tells whether "let" starts a declaration here. In sloppy code it may also be a name.
func (p *parser) isLet(context statementContext) bool {
	if !p.isContextual("let") {
		return false
	}
	input := p.t.input
	pos, _ := p.t.peek(p.t.pos, p.t.line)
	cp := codePointAt(input, pos, len(input))
	if cp == '[' || cp == '\\' {
		return true
	}
	if context != 0 {
		return false
	}
	if cp == '{' {
		return true
	}
	if !isIdentifierStart(cp) {
		return false
	}
	end, escaped := p.wordEnd(pos)
	return escaped || !isRelationalKeyword(input[pos:end])
}

// wordEnd returns the end of the word at pos and whether an escape follows there.
func (p *parser) wordEnd(pos int) (end int, escaped bool) {
	input := p.t.input
	cp := codePointAt(input, pos, len(input))
	for {
		pos += unitCount(cp)
		cp = codePointAt(input, pos, len(input))
		if !isIdentifierPart(cp) {
			return pos, cp == '\\'
		}
	}
}

func isRelationalKeyword(word []uint16) bool {
	return equalsASCII(word, "in") || equalsASCII(word, "instanceof")
}

// startsWord tells whether the source has this whole word at pos.
func (p *parser) startsWord(pos int, word string) bool {
	input := p.t.input
	end := pos + len(word)
	if end >= len(input) || !equalsASCII(input[pos:end], word) {
		return false
	}
	cp := codePointAt(input, end, len(input))
	return !isIdentifierPart(cp) && cp != '\\'
}

func (p *parser) isAsyncFunction() bool {
	if !p.isContextual("async") {
		return false
	}
	pos, line := p.t.peek(p.t.pos, p.t.line)
	return line == p.t.line && p.startsWord(pos, "function")
}

// isUsing tells whether "using" or "await using" starts a declaration here: the name has to follow on the
// same line. The kind stays 0 when that name has an escape after its first character.
func (p *parser) isUsing(isFor bool) (kind DeclarationKind, ok bool) {
	kind = DeclarationUsing
	if p.isContextual("await") {
		kind = DeclarationAwaitUsing
	} else if !p.isContextual("using") {
		return 0, false
	}
	input := p.t.input
	pos, line := p.t.peek(p.t.pos, p.t.line)
	if line != p.t.line {
		return 0, false
	}
	if kind == DeclarationAwaitUsing {
		if !p.startsWord(pos, "using") {
			return 0, false
		}
		if pos, line = p.t.peek(pos+len("using"), line); line != p.t.line {
			return 0, false
		}
	}
	if cp := codePointAt(input, pos, len(input)); !isIdentifierStart(cp) && cp != '\\' {
		return 0, false
	}
	end, escaped := p.wordEnd(pos)
	if escaped {
		return 0, true
	}
	word := input[pos:end]
	if isRelationalKeyword(word) {
		return 0, false
	}
	if isFor && kind == DeclarationUsing && equalsASCII(word, "of") {
		// "for (using of" is a loop over a variable named using, unless "of" is the name declared.
		pos, _ = p.t.peek(end, line)
		next := charAt(input, pos+1, len(input))
		if charAt(input, pos, len(input)) != '=' || next == '=' || next == '>' {
			return 0, false
		}
	}
	return kind, true
}
