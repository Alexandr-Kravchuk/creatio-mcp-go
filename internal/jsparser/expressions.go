package jsparser

func (p *parser) parseExpression(errs *patternErrors, context expressionContext) *Node {
	start := p.startNode()
	expr := p.parseMaybeAssign(errs, context)
	if p.t.typ != ttComma {
		return expr
	}
	list := []*Node{expr}
	for p.eat(ttComma) {
		list = append(list, p.parseMaybeAssign(errs, context))
	}
	return p.finish(p.listNode(KindSequence, list), start)
}

func (p *parser) parseParenExpression() *Node {
	p.expect(ttParenLeft)
	expr := p.parseExpression(nil, 0)
	p.expect(ttParenRight)
	return expr
}

// parseMaybeAssign parses an expression without a comma. With errs it leaves it to the caller to refuse
// what only a pattern may hold.
func (p *parser) parseMaybeAssign(errs *patternErrors, context expressionContext) *Node {
	p.enter()
	if p.isContextual("yield") && p.inGenerator() {
		return p.leave(p.parseYield(context))
	}
	own := newPatternErrors()
	outer := own
	ownsErrors := errs == nil
	if ownsErrors {
		errs = &own
	} else {
		outer = *errs
		errs.parenthesizedAssign, errs.trailingComma = -1, noComma
	}
	start := p.startNode()
	if p.t.typ == ttParenLeft || p.t.typ == ttName {
		p.potentialArrowAt = p.t.start
	}
	left := p.parseMaybeConditional(errs, context)
	if p.t.typ.isAssignment {
		op := p.t.value
		left = p.toAssignmentTarget(errs, left)
		p.next()
		right := p.parseMaybeAssign(nil, context)
		if !ownsErrors && outer.doubleProto >= 0 {
			errs.doubleProto = outer.doubleProto
		}
		n := p.node(KindAssignment, left, right, nil, nil)
		n.Operator = op
		return p.leave(p.finish(n, start))
	}
	if ownsErrors {
		p.raiseExpressionErrors(errs)
		return p.leave(left)
	}
	if outer.parenthesizedAssign >= 0 {
		errs.parenthesizedAssign = outer.parenthesizedAssign
	}
	if outer.trailingComma != noComma {
		errs.trailingComma = outer.trailingComma
	}
	return p.leave(left)
}

// toAssignmentTarget checks the left side of the assignment operator the parser stands at.
func (p *parser) toAssignmentTarget(errs *patternErrors, left *Node) *Node {
	op, plain := p.t.value, p.t.typ == ttEq
	if plain {
		left = p.toAssignable(left, errs, false, errs.inPattern, !p.strict, leftAssignment)
	}
	errs.parenthesizedAssign, errs.trailingComma, errs.doubleProto = -1, noComma, -1
	if errs.shorthandAssign >= int(left.Start) {
		errs.shorthandAssign = -1
	}
	if plain {
		p.checkPattern(left, bindNone, nil, errs.inPattern, !p.strict, leftAssignment)
		return left
	}
	logical := op == "??=" || op == "||=" || op == "&&="
	p.checkTarget(left, bindNone, nil, errs.inPattern, !p.strict && !logical, leftAssignment)
	return left
}

func (p *parser) parseMaybeConditional(errs *patternErrors, context expressionContext) *Node {
	start := p.startNode()
	expr := p.parseMaybeBinary(errs, context)
	if errs.inExpression() || p.t.typ != ttQuestion || startsArrow(expr, start) {
		return expr
	}
	p.next()
	consequent := p.parseMaybeAssign(nil, 0)
	p.expect(ttColon)
	alternate := p.parseMaybeAssign(nil, context)
	return p.finish(p.node(KindConditional, expr, consequent, alternate, nil), start)
}

// startsArrow tells whether an expression is an arrow function without parentheses, which cannot be an
// operand.
func startsArrow(expr *Node, start marker) bool {
	return expr.Kind == KindArrowFunction && int(expr.Start) == start.index
}

func (p *parser) parseMaybeBinary(errs *patternErrors, context expressionContext) *Node {
	start := p.startNode()
	expr := p.parseMaybeUnary(false, false, errs, context)
	if errs.inExpression() || startsArrow(expr, start) {
		return expr
	}
	return p.parseBinary(start, expr, 0, context)
}

// parseBinary goes on after a left operand while operators bind stronger than minPrecedence.
func (p *parser) parseBinary(start marker, left *Node, minPrecedence int, context expressionContext) *Node {
	for {
		typ, op := p.t.typ, p.t.value
		precedence := typ.precedence
		if precedence <= minPrecedence || context&inForInit != 0 && typ == ttIn {
			return left
		}
		logical := typ == ttLogicalOr || typ == ttLogicalAnd
		coalesce := typ == ttCoalesce
		if coalesce {
			precedence = ttLogicalAnd.precedence
		}
		p.next()
		rightStart := p.startNode()
		operand := p.parseMaybeUnary(false, false, nil, context)
		right := p.parseBinary(rightStart, operand, precedence, context)
		kind := KindBinary
		if logical || coalesce {
			kind = KindLogical
		}
		left = p.binaryNode(kind, start, left, right, op)
		if logical && p.t.typ == ttCoalesce || coalesce && (p.t.typ == ttLogicalOr || p.t.typ == ttLogicalAnd) {
			p.unexpected()
		}
	}
}

func (p *parser) binaryNode(kind Kind, start marker, left, right *Node, op string) *Node {
	if right.Kind == KindPrivateIdentifier {
		p.unexpectedToken(int(right.Start), ttPrivateID, right.Name)
	}
	n := p.node(kind, left, right, nil, nil)
	n.Operator = op
	return p.finish(n, start)
}

// parseMaybeUnary parses an operand with its unary operators and a power. sawUnary tells that a unary
// operator stands before it, isUpdate that this is ++ or --.
func (p *parser) parseMaybeUnary(sawUnary, isUpdate bool, errs *patternErrors, context expressionContext) *Node {
	start := p.startNode()
	var expr *Node
	switch {
	case p.isContextual("await") && p.canAwait():
		p.enter()
		expr = p.leave(p.parseAwait(context))
		sawUnary = true
	case p.t.typ.prefix:
		update := p.t.typ == ttIncDec
		expr = p.parsePrefix(start, errs, context)
		sawUnary = sawUnary || !update
	case !sawUnary && p.t.typ == ttPrivateID:
		expr = p.parsePrivateIn(context)
	default:
		expr = p.parseMemberExpression(errs, context)
		for p.t.typ.postfix && !p.canInsertSemicolon() {
			p.checkTarget(expr, bindNone, nil, errs.isInPattern(), !p.strict, leftPostfixUpdate)
			n := p.node(KindUpdate, expr, nil, nil, nil)
			n.Operator = p.t.value
			p.next()
			expr = p.finish(n, start)
		}
	}
	if p.t.typ != ttStarStar || isUpdate || startsArrow(expr, start) {
		return expr
	}
	p.next()
	if sawUnary {
		p.raise(p.t.lastStart, msgUnexpectedTokenUnaryExponentiation)
	}
	p.enter()
	right := p.leave(p.parseMaybeUnary(false, false, nil, context))
	return p.binaryNode(KindBinary, start, expr, right, "**")
}

func (p *parser) parsePrefix(start marker, errs *patternErrors, context expressionContext) *Node {
	kind, op := KindUnary, p.t.value
	if p.t.typ == ttIncDec {
		kind = KindUpdate
	}
	p.next()
	p.enter()
	argument := p.leave(p.parseMaybeUnary(true, kind == KindUpdate, nil, context))
	p.raiseExpressionErrors(errs)
	if kind == KindUpdate {
		p.checkTarget(argument, bindNone, nil, errs.isInPattern(), !p.strict, leftPrefixUpdate)
	} else if op == "delete" {
		p.checkDelete(argument)
	}
	n := p.node(kind, argument, nil, nil, nil)
	n.Operator = op
	n.Prefix = true
	return p.finish(n, start)
}

func (p *parser) checkDelete(argument *Node) {
	if p.strict && argument.Kind == KindIdentifier {
		p.raise(int(argument.Start), msgStrictDelete)
	}
	for argument.Kind == KindChain {
		argument = argument.Expression()
	}
	if argument.Kind == KindMember && argument.Property().Kind == KindPrivateIdentifier {
		p.raise(int(argument.Property().Start), msgDeletePrivateField)
	}
}

// parsePrivateIn parses the left side of "#a in b", the only place for a private name on its own.
func (p *parser) parsePrivateIn(context expressionContext) *Node {
	if context&inForInit != 0 || len(p.classes) == 0 {
		p.unexpected()
	}
	name := p.parsePrivateName()
	if p.t.typ != ttIn {
		p.unexpectedToken(int(name.Start), ttPrivateID, name.Name)
	}
	return name
}

// parseMemberExpression parses an operand with the accesses, calls and templates that follow it.
func (p *parser) parseMemberExpression(errs *patternErrors, context expressionContext) *Node {
	start := p.startNode()
	expr := p.parseAtom(errs, context)
	if expr.Kind == KindArrowFunction && !equalsASCII(p.t.input[p.t.lastStart:p.t.lastEnd], ")") {
		return expr
	}
	result := p.parseSubscripts(start, expr, false, context)
	if errs != nil && result.Kind == KindMember {
		// (a).b is a valid target although (a) is none in a pattern.
		from := int(result.Start)
		if errs.parenthesizedAssign >= from {
			errs.parenthesizedAssign = -1
		}
		if errs.parenthesizedBind >= from {
			errs.parenthesizedBind = -1
		}
		if errs.trailingComma.pos >= from {
			errs.trailingComma = noComma
		}
	}
	return result
}

// chain is the state of a sequence of accesses and calls.
type chain struct {
	noCalls         bool
	maybeAsyncArrow bool
	// optionalPos is the place of the first "?.", or -1.
	optionalPos int
}

func (p *parser) parseSubscripts(start marker, base *Node, noCalls bool, context expressionContext) *Node {
	c := chain{
		noCalls: noCalls,
		maybeAsyncArrow: base.Kind == KindIdentifier && base.Name == "async" && p.t.lastEnd == int(base.End) &&
			!p.canInsertSemicolon() && base.End-base.Start == int32(len("async")) && p.potentialArrowAt == int(base.Start),
		optionalPos: -1,
	}
	expr := base
	for {
		expr = p.parseSubscript(start, base, &c, context)
		if expr == base || expr.Kind == KindArrowFunction {
			break
		}
		base = expr
	}
	if c.optionalPos >= 0 {
		expr = p.finish(p.node(KindChain, expr, nil, nil, nil), start)
	}
	return expr
}

// parseSubscript parses one access, call or template after base. It returns base when there is none.
func (p *parser) parseSubscript(start marker, base *Node, c *chain, context expressionContext) *Node {
	optional := p.eat(ttQuestionDot)
	if optional {
		if c.noCalls {
			p.raise(p.t.lastStart, msgOptionalChainingNoNew)
		}
		if c.optionalPos < 0 {
			c.optionalPos = p.t.lastStart
		}
	}
	computed := p.eat(ttBracketLeft)
	switch {
	case computed || optional && p.t.typ != ttParenLeft && p.t.typ != ttBackQuote || p.eat(ttDot):
		n := p.node(KindMember, base, p.parseMemberName(base, computed), nil, nil)
		n.Computed, n.Optional = computed, optional
		return p.finish(n, start)
	case !c.noCalls && p.eat(ttParenLeft):
		return p.parseCall(start, base, optional, c, context)
	case p.t.typ == ttBackQuote:
		if c.optionalPos >= 0 {
			p.raise(c.optionalPos, msgOptionalChainingNoTemplate)
		}
		return p.finish(p.node(KindTaggedTemplate, base, p.parseTemplate(true), nil, nil), start)
	}
	return base
}

func (p *parser) parseMemberName(base *Node, computed bool) *Node {
	if computed {
		name := p.parseExpression(nil, 0)
		p.expect(ttBracketRight)
		return name
	}
	if p.t.typ == ttPrivateID && base.Kind != KindSuper {
		return p.parsePrivateName()
	}
	return p.parseAnyName()
}

// parseCall parses the arguments of a call, or the whole arrow function when "async" and the arguments
// turn out to be its head.
func (p *parser) parseCall(start marker, callee *Node, optional bool, c *chain, context expressionContext) *Node {
	errs := newPatternErrors()
	yieldPos, awaitPos, awaitNamePos := p.yieldPos, p.awaitPos, p.awaitNamePos
	p.yieldPos, p.awaitPos, p.awaitNamePos = 0, 0, 0
	arguments := p.parseExpressionList(ttParenRight, false, &errs)
	if c.maybeAsyncArrow && !optional && !p.canInsertSemicolon() && p.eat(ttArrow) {
		p.checkPatternErrors(&errs, false, false, leftUnknown, -1)
		p.checkYieldAwaitInParams()
		if p.awaitNamePos > 0 {
			p.raise(p.awaitNamePos, msgAwaitBindingIdentifier)
		}
		p.yieldPos, p.awaitPos, p.awaitNamePos = yieldPos, awaitPos, awaitNamePos
		return p.parseArrow(start, arguments, true, context)
	}
	p.raiseExpressionErrors(&errs)
	p.keepPositions(yieldPos, awaitPos)
	if awaitNamePos != 0 {
		p.awaitNamePos = awaitNamePos
	}
	n := p.node(KindCall, callee, nil, nil, nil)
	n.list = arguments
	n.Optional = optional
	return p.finish(n, start)
}

// keepPositions restores the places of an earlier yield and await over later ones.
func (p *parser) keepPositions(yieldPos, awaitPos int) {
	if yieldPos != 0 {
		p.yieldPos = yieldPos
	}
	if awaitPos != 0 {
		p.awaitPos = awaitPos
	}
}

// parseExpressionList parses arguments or array elements up to end.
func (p *parser) parseExpressionList(end *tokenType, allowHoles bool, errs *patternErrors) []*Node {
	var list []*Node
	for first := true; !p.eat(end); first = false {
		if !first {
			p.expect(ttComma)
			if p.eat(end) {
				break
			}
		}
		switch {
		case allowHoles && p.t.typ == ttComma:
			list = append(list, nil)
		case p.t.typ == ttEllipsis:
			spread := p.parseSpread(errs)
			if errs != nil && p.t.typ == ttComma && errs.trailingComma == noComma {
				errs.trailingComma = commaPlace{int(spread.Argument().Start), end == ttParenRight}
			}
			list = append(list, spread)
		default:
			list = append(list, p.parseMaybeAssign(errs, 0))
		}
	}
	return list
}

func (p *parser) parseSpread(errs *patternErrors) *Node {
	start := p.startNode()
	p.next()
	return p.finish(p.node(KindSpread, p.parseMaybeAssign(errs, 0), nil, nil, nil), start)
}

// parseAtom parses the innermost part of an expression.
func (p *parser) parseAtom(errs *patternErrors, context expressionContext) *Node {
	start := p.startNode()
	switch p.t.typ.kind {
	case tokenIdentifier:
		if p.t.typ == ttName {
			return p.parseNameOrArrow(start, context)
		}
	case tokenKeyword:
		if n := p.parseKeywordAtom(start, context); n != nil {
			return n
		}
	case tokenNull:
		return p.parseLiteral(LiteralNull)
	case tokenBoolean:
		return p.parseLiteral(LiteralBoolean)
	case tokenString:
		return p.parseLiteral(LiteralString)
	case tokenNumber:
		return p.parseLiteral(LiteralNumber)
	case tokenBigInt:
		return p.parseLiteral(LiteralBigInt)
	case tokenRegExp:
		return p.parseLiteral(LiteralRegExp)
	case tokenPunctuator:
		if n := p.parsePunctuatorAtom(start, errs, context); n != nil {
			return n
		}
	}
	p.unexpected()
	return nil
}

func (p *parser) parseKeywordAtom(start marker, context expressionContext) *Node {
	switch p.t.typ {
	case ttSuper:
		return p.parseSuper(start)
	case ttThis:
		p.next()
		return p.finish(p.newNode(KindThis), start)
	case ttFunction:
		p.next()
		return p.parseFunction(start, functionExpression, false, 0)
	case ttClass:
		p.next()
		p.enter()
		return p.leave(p.parseClass(start, false))
	case ttNew:
		p.enter()
		return p.leave(p.parseNew())
	case ttImport:
		return p.parseImport(context)
	}
	return nil
}

func (p *parser) parseSuper(start marker) *Node {
	if !p.allowSuper() {
		p.raise(p.t.start, msgUnexpectedSuper)
	}
	p.next()
	switch p.t.typ {
	case ttDot, ttBracketLeft:
	case ttParenLeft:
		if !p.allowDirectSuper() {
			p.raise(start.index, msgUnexpectedSuper)
		}
	default:
		p.raise(start.index, msgUnexpectedSuper)
	}
	return p.finish(p.newNode(KindSuper), start)
}

func (p *parser) parsePunctuatorAtom(start marker, errs *patternErrors, context expressionContext) *Node {
	switch p.t.typ {
	case ttParenLeft:
		expr := p.parseParens(p.potentialArrowAt == p.t.start, context&^inNew)
		if errs != nil {
			if errs.parenthesizedAssign < 0 && expr.Kind != KindIdentifier && expr.Kind != KindMember {
				errs.parenthesizedAssign = start.index
			}
			if errs.parenthesizedBind < 0 {
				errs.parenthesizedBind = start.index
			}
		}
		return expr
	case ttBracketLeft:
		inPattern := errs.enterPattern()
		p.next()
		n := p.finish(p.listNode(KindArray, p.parseExpressionList(ttBracketRight, true, errs)), start)
		errs.leavePattern(inPattern)
		return n
	case ttBraceLeft:
		inPattern := errs.enterPattern()
		p.enter()
		n := p.leave(p.parseObject(false, errs))
		errs.leavePattern(inPattern)
		return n
	case ttBackQuote:
		return p.parseTemplate(false)
	case ttSlash:
		p.t.readRegExp()
		return p.parseLiteral(LiteralRegExp)
	case ttAssign:
		if p.t.value == "/=" {
			p.t.pos--
			p.t.readRegExp()
			return p.parseLiteral(LiteralRegExp)
		}
	}
	return nil
}

func (p *parser) parseLiteral(kind LiteralKind) *Node {
	start := p.startNode()
	n := p.newNode(KindLiteral)
	n.LiteralKind = kind
	if kind == LiteralString || kind == LiteralBoolean {
		n.Value = p.t.value
	}
	p.next()
	return p.finish(n, start)
}

// parseNameOrArrow parses a name, an async function, or an arrow function that starts with a name.
func (p *parser) parseNameOrArrow(start marker, context expressionContext) *Node {
	arrowPossible := p.potentialArrowAt == p.t.start
	escaped := p.t.containsEscape
	id := p.parseIdentifier()
	async := id.Name == "async" && !escaped
	if async && !p.canInsertSemicolon() && p.eat(ttFunction) {
		return p.parseFunction(start, functionExpression, true, context&^inNew)
	}
	if !arrowPossible || p.canInsertSemicolon() {
		return id
	}
	if p.eat(ttArrow) {
		return p.parseArrow(start, []*Node{id}, false, context&^inNew)
	}
	forAwait := context&inAwaitForInit != 0
	if !async || p.t.typ != ttName || forAwait && p.t.value == "of" && !p.t.containsEscape {
		return id
	}
	escaped = p.t.containsEscape
	param := p.parseIdentifier()
	if p.canInsertSemicolon() || !p.eat(ttArrow) {
		if context&inForInit != 0 && !forAwait && !escaped && param.Name == "of" {
			if start.index == p.forInitPos {
				p.raise(p.forInitPos, msgForOfAsync)
			}
			p.raise(p.forInitPos, msgInvalidLhsInFor)
		}
		p.unexpected()
	}
	return p.parseArrow(start, []*Node{param}, true, context&^inNew)
}

// parseImport parses import(...). import.meta is read as well, but a script may not use it.
func (p *parser) parseImport(context expressionContext) *Node {
	start := p.startNode()
	p.next()
	switch p.t.typ {
	case ttParenLeft:
	case ttDot:
		p.next()
		escaped := p.t.containsEscape
		name := p.parseAnyName()
		if name.Name != "meta" {
			p.unexpectedToken(int(name.Start), ttName, name.Name)
		}
		if escaped {
			p.raisef(int(name.Start), msgInvalidEscapedMetaProperty, "import.meta")
		}
		p.raise(int(name.Start), msgImportMetaOutsideModule)
	default:
		p.unexpected()
	}
	n := p.parseDynamicImport(start)
	if context&inNew != 0 {
		p.raisef(int(n.Start), msgImportCallNotNewExpression, "import")
	}
	return n
}

func (p *parser) parseDynamicImport(start marker) *Node {
	p.next()
	if p.t.typ == ttParenRight {
		p.raisef(p.t.lastStart, msgImportMissingSpecifier, "import")
	}
	source := p.parseMaybeAssign(nil, 0)
	var options *Node
	if !p.eat(ttParenRight) {
		p.expect(ttComma)
		if !p.eat(ttParenRight) {
			options = p.parseMaybeAssign(nil, 0)
			if !p.eat(ttParenRight) {
				p.expect(ttComma)
				p.expect(ttParenRight)
			}
		}
	}
	return p.finish(p.node(KindImport, source, options, nil, nil), start)
}

// parseParens parses an expression in parentheses or an arrow function that starts with them. The
// parentheses leave no node behind.
func (p *parser) parseParens(arrowPossible bool, context expressionContext) *Node {
	start := p.startNode()
	p.next()
	innerStart := p.startNode()
	errs := newPatternErrors()
	yieldPos, awaitPos := p.yieldPos, p.awaitPos
	p.yieldPos, p.awaitPos = 0, 0
	var list []*Node
	spreadPos := -1
	trailingComma := false
	for first := true; p.t.typ != ttParenRight; first = false {
		if !first {
			if !p.eat(ttComma) {
				p.raiseExpressionErrors(&errs)
				p.unexpected()
			}
			if p.t.typ == ttParenRight {
				trailingComma = true
				break
			}
		}
		if p.t.typ != ttEllipsis {
			list = append(list, p.parseMaybeAssign(&errs, 0))
			continue
		}
		if spreadPos < 0 {
			spreadPos = p.t.start
		}
		spread := p.parseSpread(&errs)
		list = append(list, spread)
		if p.t.typ == ttComma && errs.trailingComma == noComma {
			errs.trailingComma = commaPlace{int(spread.Argument().Start), true}
		}
	}
	innerEnd := marker{p.t.lastEnd, p.t.lastEndAt}
	p.expect(ttParenRight)
	if arrowPossible && !p.canInsertSemicolon() && p.eat(ttArrow) {
		p.checkPatternErrors(&errs, false, false, leftUnknown, -1)
		p.checkYieldAwaitInParams()
		p.yieldPos, p.awaitPos = yieldPos, awaitPos
		return p.parseArrow(start, list, false, context)
	}
	if len(list) == 0 {
		p.unexpectedToken(p.t.lastStart, ttParenRight, ")")
	}
	if spreadPos >= 0 {
		p.unexpectedToken(spreadPos, ttEllipsis, "...")
	}
	p.raiseExpressionErrors(&errs)
	if trailingComma {
		p.unexpectedToken(p.t.lastStart, ttParenRight, ")")
	}
	p.keepPositions(yieldPos, awaitPos)
	if len(list) > 1 {
		return p.finishAt(p.listNode(KindSequence, list), innerStart, innerEnd)
	}
	return list[0]
}

func (p *parser) parseNew() *Node {
	start := p.startNode()
	p.next()
	if p.t.typ == ttDot {
		return p.parseNewTarget(start)
	}
	calleeStart := p.startNode()
	callee := p.parseSubscripts(calleeStart, p.parseAtom(nil, inNew), true, 0)
	if callee.Kind == KindSuper {
		p.raise(calleeStart.index, msgUnexpectedSuper)
	}
	n := p.node(KindNew, callee, nil, nil, nil)
	if p.eat(ttParenLeft) {
		n.list = p.parseExpressionList(ttParenRight, false, nil)
	}
	return p.finish(n, start)
}

func (p *parser) parseNewTarget(start marker) *Node {
	meta := p.newNode(KindIdentifier)
	meta.Name = "new"
	p.finish(meta, start)
	p.next()
	escaped := p.t.containsEscape
	name := p.parseAnyName()
	if name.Name != "target" {
		p.unexpectedToken(int(name.Start), ttName, name.Name)
	}
	if escaped {
		p.raisef(int(name.Start), msgInvalidEscapedMetaProperty, "new.target")
	}
	if !p.allowNewTarget() {
		p.raise(int(name.Start), msgUnexpectedNewTarget)
	}
	return p.finish(p.node(KindMetaProperty, meta, name, nil, nil), start)
}

func (p *parser) parseTemplate(tagged bool) *Node {
	start := p.startNode()
	n := p.newNode(KindTemplate)
	p.t.next(p.strict, false, !tagged)
	for {
		element := p.parseTemplateElement()
		n.list2 = append(n.list2, element)
		if element.Tail {
			break
		}
		if p.t.typ == ttEOF {
			p.raise(p.t.start, msgUnexpectedEOS)
		}
		opening := p.t.start
		p.expect(ttDollarBraceLeft)
		n.list = append(n.list, p.parseExpression(nil, 0))
		if p.t.typ != ttBraceRight {
			p.raise(opening, msgUnterminatedTemplateExpr)
		}
		p.t.next(p.strict, false, !tagged)
	}
	p.next()
	return p.finish(n, start)
}

func (p *parser) parseTemplateElement() *Node {
	start := p.startNode()
	n := p.newNode(KindTemplateElement)
	n.Value = p.t.value
	p.next()
	n.Tail = p.t.typ == ttBackQuote
	return p.finish(n, start)
}

func (p *parser) parseYield(context expressionContext) *Node {
	if p.yieldPos == 0 {
		p.yieldPos = p.t.start
	}
	start := p.startNode()
	n := p.newNode(KindYield)
	p.next()
	startsArgument := p.t.typ.startsExpression || p.t.typ == ttStar || p.t.typ == ttSlash ||
		p.t.typ == ttAssign && p.t.value == "/="
	if startsArgument && !p.canInsertSemicolon() {
		n.Delegate = p.eat(ttStar)
		n.a = p.parseMaybeAssign(nil, context)
	}
	return p.finish(n, start)
}

func (p *parser) parseAwait(context expressionContext) *Node {
	if p.awaitPos == 0 {
		p.awaitPos = p.t.start
	}
	start := p.startNode()
	p.next()
	return p.finish(p.node(KindAwait, p.parseMaybeUnary(true, false, nil, context), nil, nil, nil), start)
}

// parseObject parses an object literal or an object pattern.
func (p *parser) parseObject(isPattern bool, errs *patternErrors) *Node {
	start := p.startNode()
	p.next()
	var list []*Node
	hasProto := false
	for first := true; !p.eat(ttBraceRight); first = false {
		if !first {
			p.expect(ttComma)
			if p.eat(ttBraceRight) {
				break
			}
		}
		property := p.parseProperty(isPattern, errs)
		if !isPattern && isProto(property) {
			if hasProto && errs == nil {
				p.raise(int(property.Key().Start), msgDuplicateProto)
			}
			if hasProto && errs.doubleProto < 0 {
				errs.doubleProto = int(property.Key().Start)
			}
			hasProto = true
		}
		list = append(list, property)
	}
	if isPattern {
		return p.finish(p.listNode(KindObjectPattern, list), start)
	}
	return p.finish(p.listNode(KindObject, list), start)
}

// isProto tells whether a property sets the prototype, which an object literal may do once.
func isProto(property *Node) bool {
	if property.Kind != KindProperty || property.PropertyKind != PropertyInit ||
		property.Computed || property.Method || property.Shorthand {
		return false
	}
	return isKeyNamed(property.Key(), false, "__proto__")
}

// isKeyNamed tells whether the key of a property or class element is a name or a string with this text.
func isKeyNamed(key *Node, computed bool, name string) bool {
	return !computed && (key.Kind == KindIdentifier && key.Name == name ||
		key.Kind == KindLiteral && key.LiteralKind == LiteralString && key.Value == name)
}

func (p *parser) parseProperty(isPattern bool, errs *patternErrors) *Node {
	start := p.startNode()
	if p.eat(ttEllipsis) {
		return p.parseObjectRest(start, isPattern, errs)
	}
	n := p.newNode(KindProperty)
	n.PropertyKind = PropertyInit
	var valueStart marker
	if isPattern || errs != nil {
		valueStart = p.startNode()
	}
	generator := !isPattern && p.eat(ttStar)
	escaped := p.t.containsEscape
	async := false
	if isPattern {
		n.Kind = KindAssignmentProperty
		patternDepth := p.patternDepth
		p.patternDepth = 0
		n.a, n.Computed = p.parsePropertyName()
		p.patternDepth = patternDepth
	} else {
		n.a, n.Computed = p.parsePropertyName()
		if !escaped && !generator && p.startsAsyncMethod(n) {
			async = true
			generator = p.eat(ttStar)
			n.a, n.Computed = p.parsePropertyName()
		}
	}
	p.parsePropertyValue(n, isPattern, generator, async, escaped, valueStart, errs)
	return p.finish(n, start)
}

func (p *parser) parseObjectRest(start marker, isPattern bool, errs *patternErrors) *Node {
	if isPattern {
		p.patternDepth++
		id := p.parseIdentifier()
		p.patternDepth--
		if p.t.typ == ttComma {
			p.raise(int(id.Start), msgElementAfterRest)
		}
		return p.finish(p.node(KindRest, id, nil, nil, nil), start)
	}
	argument := p.parseMaybeAssign(errs, 0)
	if errs != nil && p.t.typ == ttComma && errs.trailingComma == noComma {
		errs.trailingComma = commaPlace{pos: int(argument.Start)}
	}
	return p.finish(p.node(KindSpread, argument, nil, nil, nil), start)
}

// startsAsyncMethod tells whether the name "async" just read is the keyword of a method.
func (p *parser) startsAsyncMethod(property *Node) bool {
	if property.Computed || property.a.Kind != KindIdentifier || property.a.Name != "async" || p.onNewLine() {
		return false
	}
	typ := p.t.typ
	return typ == ttName || typ == ttBracketLeft || typ == ttStar || typ.isPropertyLiteral() || typ.isKeyword()
}

func (p *parser) parsePropertyName() (name *Node, computed bool) {
	if p.eat(ttBracketLeft) {
		name = p.parseMaybeAssign(nil, 0)
		p.expect(ttBracketRight)
		return name, true
	}
	if p.t.typ.isPropertyLiteral() {
		return p.parseAtom(nil, 0), false
	}
	return p.parseAnyName(), false
}

// parsePropertyValue parses what follows the name of a property and fills the property in.
func (p *parser) parsePropertyValue(n *Node, isPattern, generator, async, escaped bool, valueStart marker,
	errs *patternErrors) {
	modified := generator || async
	if modified && p.t.typ == ttColon {
		p.unexpected()
	}
	if p.eat(ttColon) {
		if isPattern {
			n.b = p.parseMaybeDefault(valueStart, nil)
		} else {
			n.b = p.parseMaybeAssign(errs, 0)
		}
		return
	}
	if p.t.typ == ttParenLeft {
		if isPattern {
			p.raise(int(n.a.Start), msgInvalidDestructuringTarget)
		}
		n.Method = true
		n.b = p.parseMethod(generator, async, false)
		return
	}
	isName := !n.Computed && n.a.Kind == KindIdentifier
	accessor := isName && !isPattern && !escaped && (n.a.Name == "get" || n.a.Name == "set")
	if accessor && p.t.typ != ttComma && p.t.typ != ttBraceRight && p.t.typ != ttEq {
		if modified {
			p.unexpected()
		}
		p.parseAccessor(n)
		return
	}
	if !isName || modified {
		p.unexpected()
	}
	p.parseShorthand(n, isPattern, valueStart, errs)
}

func (p *parser) parseAccessor(n *Node) {
	n.PropertyKind = PropertyGet
	if n.a.Name == "set" {
		n.PropertyKind = PropertySet
	}
	n.a, n.Computed = p.parsePropertyName()
	n.b = p.parseMethod(false, false, false)
	p.checkAccessorParams(n.PropertyKind, n.b)
}

func (p *parser) checkAccessorParams(kind PropertyKind, function *Node) {
	params, pos := function.Params(), int(function.Start)
	switch {
	case kind == PropertyGet && len(params) != 0:
		p.raise(pos, msgBadGetterArity)
	case kind == PropertySet && len(params) != 1:
		p.raise(pos, msgBadSetterArity)
	case kind == PropertySet && params[0].Kind == KindRest:
		p.raise(pos, msgBadSetterRestParameter)
	}
}

// parseShorthand fills in { a } and, where a pattern is possible, { a = 1 }.
func (p *parser) parseShorthand(n *Node, isPattern bool, valueStart marker, errs *patternErrors) {
	n.Shorthand = true
	patternDepth := p.patternDepth
	p.patternDepth = 0
	p.checkUnreserved(n.a)
	p.patternDepth = patternDepth
	if n.a.Name == "await" && p.awaitNamePos == 0 {
		p.awaitNamePos = valueStart.index
	}
	switch {
	case isPattern:
		n.b = p.parseMaybeDefault(valueStart, n.a)
	case p.t.typ == ttEq && errs != nil:
		if errs.shorthandAssign < 0 {
			errs.shorthandAssign = p.t.start
		}
		p.next()
		right := p.parseMaybeAssign(nil, 0)
		n.b = p.finish(p.node(KindAssignmentPattern, n.a, right, nil, nil), valueStart)
	default:
		n.b = n.a
	}
}
