package jsparser

// functionKind tells how a function or class came about.
type functionKind uint8

const (
	functionExpression functionKind = iota
	functionStatement
	// functionHanging is the body of an if or a label. It declares nothing and cannot be a generator.
	functionHanging
)

// parseFunction parses what follows "function".
func (p *parser) parseFunction(start marker, kind functionKind, async bool, context expressionContext) *Node {
	if p.t.typ == ttStar && kind == functionHanging {
		p.raise(start.index, msgGeneratorInSingleStatementContext)
	}
	generator := p.eat(ttStar)
	var id *Node
	if kind != functionExpression {
		id = p.parseIdentifier()
	}
	if kind == functionStatement {
		p.checkTarget(id, p.functionBinding(async || generator), nil, false, false, leftUnknown)
	}
	yieldPos, awaitPos, awaitNamePos := p.yieldPos, p.awaitPos, p.awaitNamePos
	p.yieldPos, p.awaitPos, p.awaitNamePos = 0, 0, 0
	p.enterScope(functionScope(async, generator))
	if kind == functionExpression && p.t.typ == ttName {
		id = p.parseIdentifier()
	}
	params := p.parseParams()
	n := p.newNode(KindFunctionExpression)
	if kind != functionExpression {
		n.Kind = KindFunctionDeclaration
	}
	n.a, n.list, n.Async, n.Generator = id, params, async, generator
	n.d = p.parseFunctionBody(id, params, false, false, context)
	p.yieldPos, p.awaitPos, p.awaitNamePos = yieldPos, awaitPos, awaitNamePos
	return p.finish(n, start)
}

// functionBinding tells how a function declaration declares its name.
func (p *parser) functionBinding(asyncOrGenerator bool) bindingType {
	switch {
	case !p.strict && !asyncOrGenerator:
		return bindFunction
	case p.scope().flags&scopeFunctionsAsVar != 0:
		return bindVar
	}
	return bindLexical
}

func (p *parser) parseParams() []*Node {
	p.expect(ttParenLeft)
	params := p.parseBindingList(ttParenRight, false)
	p.checkYieldAwaitInParams()
	return params
}

// parseMethod parses the parameters and the body of a method.
func (p *parser) parseMethod(generator, async, allowDirectSuper bool) *Node {
	start := p.startNode()
	yieldPos, awaitPos, awaitNamePos := p.yieldPos, p.awaitPos, p.awaitNamePos
	p.yieldPos, p.awaitPos, p.awaitNamePos = 0, 0, 0
	flags := functionScope(async, generator) | scopeSuper
	if allowDirectSuper {
		flags |= scopeDirectSuper
	}
	p.enterScope(flags)
	n := p.newNode(KindFunctionExpression)
	n.Async, n.Generator = async, generator
	n.list = p.parseParams()
	n.d = p.parseFunctionBody(nil, n.list, false, true, 0)
	p.yieldPos, p.awaitPos, p.awaitNamePos = yieldPos, awaitPos, awaitNamePos
	return p.finish(n, start)
}

// parseArrow parses the body of an arrow function whose parameters were read as expressions.
func (p *parser) parseArrow(start marker, params []*Node, async bool, context expressionContext) *Node {
	yieldPos, awaitPos, awaitNamePos := p.yieldPos, p.awaitPos, p.awaitNamePos
	p.yieldPos, p.awaitPos, p.awaitNamePos = 0, 0, 0
	p.enterScope(functionScope(async, false) | scopeArrow)
	p.toAssignableList(params, true)
	n := p.newNode(KindArrowFunction)
	n.list, n.Async = params, async
	n.d = p.parseFunctionBody(nil, params, true, false, context)
	p.yieldPos, p.awaitPos, p.awaitNamePos = yieldPos, awaitPos, awaitNamePos
	return p.finish(n, start)
}

// parseFunctionBody parses a body, checks the name and the parameters, which a "use strict" in the body
// affects, and leaves the scope of the function.
func (p *parser) parseFunctionBody(id *Node, params []*Node, arrow, method bool, context expressionContext) *Node {
	defer p.exitScope()
	if arrow && p.t.typ != ttBraceLeft {
		p.checkParams(params, false)
		return p.parseMaybeAssign(nil, context)
	}
	start := p.startNode()
	simple := hasOnlyNames(params)
	outerStrict := p.strict
	p.expect(ttBraceLeft)
	n := p.newNode(KindBlock)
	n.list = p.parseDirectives(simple)
	n.Strict = p.strict
	p.checkParams(params, !p.strict && !arrow && !method && simple)
	if p.strict && id != nil {
		p.checkTarget(id, bindOutside, nil, false, false, leftUnknown)
	}
	labels := p.labels
	p.labels = nil
	for !p.eat(ttBraceRight) {
		n.list = append(n.list, p.parseStatement(0, false))
	}
	p.strict = outerStrict
	p.labels = labels
	return p.finish(n, start)
}

func hasOnlyNames(params []*Node) bool {
	for _, param := range params {
		if param.Kind != KindIdentifier {
			return false
		}
	}
	return true
}

func (p *parser) checkParams(params []*Node, allowDuplicates bool) {
	var clashes *nameList
	if !allowDuplicates {
		clashes = &nameList{}
	}
	for _, param := range params {
		p.checkInnerPattern(param, bindVar, clashes)
	}
}

// parseClass parses what follows "class".
func (p *parser) parseClass(start marker, isStatement bool) *Node {
	outerStrict := p.strict
	p.strict = true
	n := p.newNode(KindClassExpression)
	if isStatement {
		n.Kind = KindClassDeclaration
	}
	n.a = p.parseClassName(isStatement)
	p.enterScope(0)
	if p.eat(ttExtends) {
		n.b = p.parseMemberExpression(nil, 0)
	}
	p.classes = append(p.classes, privateNames{})
	bodyStart := p.startNode()
	p.expect(ttBraceLeft)
	members := p.parseClassMembers(n.b != nil)
	p.strict = outerStrict
	p.next()
	n.d = p.finish(p.listNode(KindClassBody, members), bodyStart)
	p.exitClassBody()
	p.exitScope()
	return p.finish(n, start)
}

func (p *parser) parseClassName(isStatement bool) *Node {
	if p.t.typ != ttName {
		if isStatement {
			p.unexpected()
		}
		return nil
	}
	id := p.parseIdentifier()
	if isStatement {
		p.checkTarget(id, bindLexical, nil, false, false, leftUnknown)
	}
	return id
}

func (p *parser) parseClassMembers(derived bool) []*Node {
	class := len(p.classes) - 1
	var members []*Node
	hasConstructor := false
	for p.t.typ != ttBraceRight {
		if p.eat(ttSemicolon) {
			continue
		}
		member := p.parseClassElement(derived)
		members = append(members, member)
		if member.PropertyKind == PropertyConstructor {
			if hasConstructor {
				p.raise(int(member.Start), msgDuplicateConstructor)
			}
			hasConstructor = true
		} else if member.Kind != KindStaticBlock && member.a.Kind == KindPrivateIdentifier {
			if !p.classes[class].declare(member) {
				p.raisef(int(member.a.Start), msgVarRedeclaration, "#"+member.a.Name)
			}
		}
	}
	return members
}

// exitClassBody hands the private names the class does not declare to the class around it.
func (p *parser) exitClassBody() {
	last := len(p.classes) - 1
	class := p.classes[last]
	p.classes = p.classes[:last]
	for _, name := range class.used {
		if _, ok := class.declared[name.Name]; ok {
			continue
		}
		if last == 0 {
			p.raisef(int(name.Start), msgInvalidPrivateFieldResolution, "#"+name.Name)
		}
		p.classes[last-1].used = append(p.classes[last-1].used, name)
	}
}

// What a class declares under a private name.
const (
	privateStatic = 1
	privateGet    = 1 << 2
	privateSet    = 1 << 3
	privateBoth   = privateGet | privateSet
)

// declare adds the private name of a class element. It returns false when the name is taken; only a getter
// and a setter that are both static or both not may share one.
func (c *privateNames) declare(member *Node) bool {
	if c.declared == nil {
		c.declared = map[string]int{}
	}
	name := member.a.Name
	known := c.declared[name]
	if known&privateBoth == privateBoth {
		return false
	}
	static := 0
	if member.Static {
		static = privateStatic
	}
	var added int
	switch member.PropertyKind {
	case PropertyGet:
		added = privateGet
	case PropertySet:
		added = privateSet
	default:
		if known != 0 {
			return false
		}
		added = privateBoth
	}
	if known&added != 0 || known != 0 && known&privateStatic != static {
		return false
	}
	c.declared[name] = known | added | static
	return true
}

// classModifiers are the words before the name of a class element.
type classModifiers struct {
	static, async, generator bool
	kind                     PropertyKind
	// name is set when the last word turned out to be the name itself, as in "static = 1".
	name string
}

func (p *parser) parseClassElement(derived bool) *Node {
	start := p.startNode()
	var m classModifiers
	if p.eatContextual("static") {
		if p.eat(ttBraceLeft) {
			return p.parseStaticBlock(start)
		}
		m.static = p.atClassElementName() || p.t.typ == ttStar
		if !m.static {
			m.name = "static"
		}
	}
	if m.name == "" {
		p.parseMethodModifiers(&m)
	}
	n := p.newNode(KindPropertyDefinition)
	n.Static = m.static
	if m.name == "" {
		n.a, n.Computed = p.parseClassElementName()
	} else {
		id := p.newNode(KindIdentifier)
		id.Name = m.name
		n.a = p.finish(id, marker{p.t.lastStart, p.t.lastStartAt})
	}
	if p.t.typ == ttParenLeft || m.kind != 0 || m.generator || m.async {
		return p.parseClassMethod(start, n, m, derived)
	}
	return p.parseClassField(start, n)
}

func (p *parser) parseMethodModifiers(m *classModifiers) {
	if p.eatContextual("async") {
		if !p.atClassElementName() && p.t.typ != ttStar || p.canInsertSemicolon() {
			m.name = "async"
			return
		}
		m.async = true
		m.generator = p.eat(ttStar)
		return
	}
	if m.generator = p.eat(ttStar); m.generator {
		return
	}
	word, kind := "get", PropertyGet
	if p.isContextual("set") {
		word, kind = "set", PropertySet
	}
	if !p.eatContextual(word) {
		return
	}
	if p.atClassElementName() {
		m.kind = kind
	} else {
		m.name = word
	}
}

func (p *parser) atClassElementName() bool {
	typ := p.t.typ
	return typ == ttName || typ == ttPrivateID || typ == ttBracketLeft || typ.isPropertyLiteral() || typ.isKeyword()
}

func (p *parser) parseClassElementName() (name *Node, computed bool) {
	if p.t.typ != ttPrivateID {
		return p.parsePropertyName()
	}
	if p.t.value == "constructor" {
		p.raise(p.t.start, msgConstructorIsPrivate)
	}
	return p.parsePrivateName(), false
}

func (p *parser) parseClassMethod(start marker, n *Node, m classModifiers, derived bool) *Node {
	n.Kind = KindMethodDefinition
	n.PropertyKind = m.kind
	if m.kind == 0 {
		n.PropertyKind = PropertyMethod
	}
	pos := int(n.a.Start)
	isConstructor := !m.static && isKeyNamed(n.a, n.Computed, "constructor")
	if isConstructor {
		switch {
		case m.kind != 0:
			p.raise(pos, msgConstructorIsAccessor)
		case m.generator:
			p.raise(pos, msgConstructorIsGenerator)
		case m.async:
			p.raise(pos, msgConstructorIsAsync)
		}
		n.PropertyKind = PropertyConstructor
	} else if m.static && isKeyNamed(n.a, n.Computed, "prototype") {
		p.raise(pos, msgStaticPrototype)
	}
	n.b = p.parseMethod(m.generator, m.async, isConstructor && derived)
	p.checkAccessorParams(n.PropertyKind, n.b)
	return p.finish(n, start)
}

func (p *parser) parseClassField(start marker, n *Node) *Node {
	if isKeyNamed(n.a, n.Computed, "constructor") {
		p.raise(int(n.a.Start), msgConstructorClassField)
	}
	if n.Static && isKeyNamed(n.a, n.Computed, "prototype") {
		p.raise(int(n.a.Start), msgStaticPrototype)
	}
	if p.eat(ttEq) {
		// The value runs like a method: it has "this" and "super", but no yield, await or arguments.
		varScope, thisScope := p.scope().varScope, p.scope().thisScope
		varFlags, thisFlags := p.scopes[varScope].flags, p.scopes[thisScope].flags
		p.scopes[varScope].flags |= scopeClassFieldInit
		p.scopes[thisScope].flags |= scopeClassFieldInit
		n.b = p.parseMaybeAssign(nil, 0)
		p.scopes[varScope].flags, p.scopes[thisScope].flags = varFlags, thisFlags
	}
	p.semicolon()
	return p.finish(n, start)
}

func (p *parser) parseStaticBlock(start marker) *Node {
	labels := p.labels
	p.labels = nil
	p.enterScope(scopeClassStaticBlock | scopeSuper)
	n := p.newNode(KindStaticBlock)
	for !p.eat(ttBraceRight) {
		n.list = append(n.list, p.parseStatement(0, false))
	}
	p.exitScope()
	p.labels = labels
	return p.finish(n, start)
}
