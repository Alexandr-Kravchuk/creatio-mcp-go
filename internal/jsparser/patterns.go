package jsparser

// inExpression tells whether the expression read so far is only valid as a pattern.
func (e *patternErrors) inExpression() bool {
	return e != nil && (e.shorthandAssign >= 0 || e.doubleProto >= 0)
}

func (e *patternErrors) isInPattern() bool { return e != nil && e.inPattern }

// enterPattern notes that the parser is inside an array or object that may be a pattern. leavePattern
// takes back what it returned.
func (e *patternErrors) enterPattern() bool {
	if e == nil {
		return false
	}
	before := e.inPattern
	e.inPattern = true
	return before
}

func (e *patternErrors) leavePattern(before bool) {
	if e != nil {
		e.inPattern = before
	}
}

// raiseExpressionErrors refuses an expression that is only valid as a pattern.
func (p *parser) raiseExpressionErrors(errs *patternErrors) {
	if errs == nil {
		return
	}
	if errs.shorthandAssign >= 0 {
		p.raise(errs.shorthandAssign, msgInvalidCoverInitializedName)
	}
	if errs.doubleProto >= 0 {
		p.raise(errs.doubleProto, msgDuplicateProto)
	}
}

// checkPatternErrors refuses an expression that cannot be a pattern. assign tells an assignment from the
// parameters of an arrow function, nodeStart is where the whole left side starts.
func (p *parser) checkPatternErrors(errs *patternErrors, assign, inPattern bool, side leftSide, nodeStart int) {
	if errs == nil {
		return
	}
	if comma := errs.trailingComma; comma.pos >= 0 {
		if comma.inParams {
			p.raise(comma.pos, msgParamAfterRest)
		}
		p.raise(comma.pos, msgElementAfterRest)
	}
	pos := errs.parenthesizedBind
	if assign {
		pos = errs.parenthesizedAssign
	}
	if pos >= 0 && pos < nodeStart {
		p.raiseLeftSide(pos, false, inPattern, side)
	}
	if pos >= 0 {
		p.raise(pos, msgInvalidDestructuringTarget)
	}
}

func (p *parser) checkYieldAwaitInParams() {
	if p.yieldPos != 0 && (p.awaitPos == 0 || p.yieldPos < p.awaitPos) {
		p.raise(p.yieldPos, msgYieldInParameter)
	}
	if p.awaitPos != 0 {
		p.raise(p.awaitPos, msgAwaitExpressionFormalParameter)
	}
}

func (p *parser) raiseLeftSide(pos int, isBinding, inPattern bool, side leftSide) {
	if !isBinding && !inPattern {
		switch side {
		case leftAssignment:
			p.raise(pos, msgInvalidLhsInAssignment)
		case leftPrefixUpdate:
			p.raise(pos, msgInvalidLhsInPrefixOp)
		case leftPostfixUpdate:
			p.raise(pos, msgInvalidLhsInPostfixOp)
		case leftForInOf:
			p.raise(pos, msgInvalidLhsInFor)
		}
	}
	p.raise(pos, msgInvalidDestructuringTarget)
}

// toAssignable turns an expression into the pattern it stands for, in place. allowCall lets f() = 1 pass,
// which sloppy code may hold and which fails only when it runs.
func (p *parser) toAssignable(n *Node, errs *patternErrors, isBinding, inPattern, allowCall bool, side leftSide) *Node {
	pos := int(n.Start)
	switch n.Kind {
	case KindIdentifier:
		if n.Name == "await" && p.inAsync() {
			p.raise(pos, msgAwaitBindingIdentifier)
		}
	case KindArrayPattern, KindObjectPattern, KindAssignmentPattern, KindRest, KindAssignmentProperty:
	case KindProperty:
		if n.PropertyKind != PropertyInit || n.b.Kind == KindFunctionExpression {
			p.raise(pos, msgInvalidDestructuringTarget)
		}
		n.b = p.toAssignable(n.b, nil, isBinding, true, false, leftUnknown)
		n.Kind = KindAssignmentProperty
	case KindMember:
		if isBinding {
			p.raise(pos, msgInvalidPropertyBindingPattern)
		}
	case KindObject:
		p.checkPatternErrors(errs, true, inPattern, side, pos)
		p.toAssignableList(n.list, isBinding)
		for _, property := range n.list {
			if property.Kind == KindRest && (property.a.Kind == KindArrayPattern || property.a.Kind == KindObjectPattern) {
				p.raise(int(property.a.Start), msgInvalidRestAssignmentPattern)
			}
		}
		n.Kind = KindObjectPattern
	case KindArray:
		p.checkPatternErrors(errs, true, inPattern, side, pos)
		p.toAssignableList(n.list, isBinding)
		n.Kind = KindArrayPattern
	case KindSpread:
		argumentPos := int(n.a.Start)
		n.a = p.toAssignable(n.a, nil, isBinding, true, false, leftUnknown)
		if n.a.Kind == KindAssignmentPattern {
			if isBinding {
				p.raise(argumentPos, msgRestDefaultInitializer)
			}
			p.raise(pos, msgInvalidDestructuringTarget)
		}
		n.Kind = KindRest
	case KindAssignment:
		if n.Operator != "=" {
			p.raiseLeftSide(int(n.a.Start), isBinding, inPattern, side)
		}
		n.a = p.toAssignable(n.a, nil, isBinding, inPattern, false, side)
		n.Kind, n.Operator = KindAssignmentPattern, ""
	case KindCall:
		if !allowCall || inPattern {
			p.raiseLeftSide(pos, isBinding, inPattern, side)
		}
	default:
		p.raiseLeftSide(pos, isBinding, inPattern, side)
	}
	return n
}

func (p *parser) toAssignableList(list []*Node, isBinding bool) {
	for i, n := range list {
		if n != nil {
			list[i] = p.toAssignable(n, nil, isBinding, true, false, leftUnknown)
		}
	}
}

// parseBinding parses what a declaration or a parameter binds: a name or a pattern.
func (p *parser) parseBinding() *Node {
	p.enter()
	p.patternDepth++
	var n *Node
	switch p.t.typ {
	case ttBracketLeft:
		start := p.startNode()
		p.next()
		n = p.finish(p.listNode(KindArrayPattern, p.parseBindingList(ttBracketRight, true)), start)
	case ttBraceLeft:
		n = p.parseObject(true, nil)
	default:
		n = p.parseIdentifier()
	}
	p.patternDepth--
	return p.leave(n)
}

// parseBindingList parses parameters or the elements of an array pattern up to end.
func (p *parser) parseBindingList(end *tokenType, allowHoles bool) []*Node {
	var list []*Node
	for first := true; !p.eat(end); first = false {
		if !first {
			p.expect(ttComma)
			if p.eat(end) {
				break
			}
		}
		if allowHoles && p.t.typ == ttComma {
			list = append(list, nil)
			continue
		}
		if p.t.typ == ttEllipsis {
			list = append(list, p.parseRestBinding(end))
			break
		}
		list = append(list, p.parseMaybeDefault(p.startNode(), nil))
	}
	return list
}

// parseRestBinding parses a rest element, which has to be the last one of its list.
func (p *parser) parseRestBinding(end *tokenType) *Node {
	start := p.startNode()
	p.next()
	rest := p.finish(p.node(KindRest, p.parseBinding(), nil, nil, nil), start)
	if p.t.typ == ttComma {
		if end == ttParenRight {
			p.raise(int(rest.a.Start), msgParamAfterRest)
		}
		p.raise(int(rest.a.Start), msgElementAfterRest)
	}
	p.expect(end)
	return rest
}

// parseMaybeDefault parses a binding with an optional default value. left is the binding when it is
// already read.
func (p *parser) parseMaybeDefault(start marker, left *Node) *Node {
	if left == nil {
		left = p.parseBinding()
	}
	if !p.eat(ttEq) {
		return left
	}
	patternDepth := p.patternDepth
	p.patternDepth = 0
	right := p.parseMaybeAssign(nil, 0)
	p.patternDepth = patternDepth
	return p.finish(p.node(KindAssignmentPattern, left, right, nil, nil), start)
}

// checkTarget checks a name or member that is assigned or, with a binding type, declared. clashes holds
// the parameters read so far when they must differ.
func (p *parser) checkTarget(n *Node, binding bindingType, clashes *nameList, inPattern, allowCall bool, side leftSide) {
	pos, isBinding := int(n.Start), binding != bindNone
	switch {
	case n.Kind == KindIdentifier:
		p.checkBoundName(n, binding, clashes)
	case n.Kind == KindMember:
		if isBinding {
			p.raise(pos, msgInvalidPropertyBindingPattern)
		}
	case n.Kind != KindCall || !allowCall || inPattern:
		p.raiseLeftSide(pos, isBinding, inPattern, side)
	}
}

func (p *parser) checkBoundName(id *Node, binding bindingType, clashes *nameList) {
	name, pos := id.Name, int(id.Start)
	if p.strict {
		if name == "eval" || name == "arguments" {
			p.raise(pos, msgStrictEvalArguments)
		}
		if name == "enum" || isStrictReservedWord(name) {
			p.raiseReservedWord(id)
		}
	}
	if binding == bindNone {
		return
	}
	if binding == bindLexical && name == "let" {
		p.raise(pos, msgLetInLexicalBinding)
	}
	if clashes != nil {
		if clashes.contains(name) {
			p.raise(pos, msgParamDupe)
		}
		clashes.add(name)
	}
	if binding != bindOutside {
		p.declareName(id, binding)
	}
}

// checkPattern is checkTarget for a target that may be a pattern.
func (p *parser) checkPattern(n *Node, binding bindingType, clashes *nameList, inPattern, allowCall bool, side leftSide) {
	if n.Kind != KindObjectPattern && n.Kind != KindArrayPattern {
		p.checkTarget(n, binding, clashes, inPattern, allowCall, side)
		return
	}
	for _, element := range n.list {
		if element != nil {
			p.checkInnerPattern(element, binding, clashes)
		}
	}
}

func (p *parser) checkInnerPattern(n *Node, binding bindingType, clashes *nameList) {
	if n.Kind == KindAssignmentProperty {
		p.checkInnerPattern(n.b, binding, clashes)
		return
	}
	if n.Kind == KindAssignmentPattern || n.Kind == KindRest {
		n = n.a
	}
	p.checkPattern(n, binding, clashes, true, false, leftUnknown)
}
