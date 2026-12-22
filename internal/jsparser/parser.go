package jsparser

import (
	"fmt"
	"unicode/utf16"
)

type bindingType uint8

const (
	bindNone bindingType = iota
	bindVar
	bindLexical
	bindFunction
	bindSimpleCatch
	// bindOutside checks the name but does not declare it.
	bindOutside
)

// statementContext tells what a statement is the body of; a declaration is not allowed everywhere.
type statementContext uint8

const (
	inLabel statementContext = 1 << iota
	inDo
	inFor
	inIf
	inWith
	inWhile
)

// expressionContext tells where an expression stands.
type expressionContext uint8

const (
	// inAwaitForInit goes only together with inForInit, for the head of "for await".
	inAwaitForInit expressionContext = 1 << iota
	// inForInit is the head of a for statement, where "in" is no operator.
	inForInit
	// inNew is the operand of "new".
	inNew
)

// leftSide tells how an invalid assignment target is reported.
type leftSide uint8

const (
	leftUnknown leftSide = iota
	leftAssignment
	leftPrefixUpdate
	leftPostfixUpdate
	leftForInOf
)

type scopeFlags uint16

const (
	scopeTop scopeFlags = 1 << iota
	scopeFunction
	scopeAsync
	scopeGenerator
	scopeArrow
	scopeSimpleCatch
	scopeSuper
	scopeDirectSuper
	scopeClassStaticBlock
	scopeSwitch
	scopeClassFieldInit

	// scopeVar marks the scopes "var" declares in.
	scopeVar = scopeTop | scopeFunction | scopeClassStaticBlock
	// scopeFunctionsAsVar marks the scopes where a function declaration may repeat a var.
	scopeFunctionsAsVar = scopeTop | scopeFunction
)

// nameList holds the names of a scope in order. Long lists get an index.
type nameList struct {
	names []string
	index map[string]struct{}
}

const indexedNames = 16

func (l *nameList) add(name string) {
	l.names = append(l.names, name)
	if len(l.names) < indexedNames {
		return
	}
	if l.index == nil {
		l.index = make(map[string]struct{}, 2*indexedNames)
		for _, known := range l.names {
			l.index[known] = struct{}{}
		}
	}
	l.index[name] = struct{}{}
}

func (l *nameList) contains(name string) bool {
	if l.index != nil {
		_, ok := l.index[name]
		return ok
	}
	for _, known := range l.names {
		if known == name {
			return true
		}
	}
	return false
}

// merge adds the names of another list, which is no longer used then.
func (l *nameList) merge(other *nameList) {
	if len(l.names) < len(other.names) {
		*l, *other = *other, *l
	}
	for _, name := range other.names {
		if !l.contains(name) {
			l.add(name)
		}
	}
}

type scope struct {
	flags scopeFlags
	// varScope and thisScope are the places of the scopes that "var" and "this" belong to.
	varScope, thisScope int
	// vars holds the names declared with var in the scope and in the blocks inside it that have ended.
	vars, lexicals, functions nameList
}

type labelKind uint8

const (
	labelPlain labelKind = iota
	labelLoop
	labelSwitch
)

type label struct {
	kind           labelKind
	name           string
	statementStart int
}

// privateNames are the #names a class body declares and uses.
type privateNames struct {
	declared map[string]int
	used     []*Node
}

// commaPlace is where a comma follows a spread element, which a pattern does not allow.
type commaPlace struct {
	pos      int
	inParams bool
}

var noComma = commaPlace{pos: -1}

// patternErrors collects what is wrong with an expression in case it is one, or in case it turns out to
// be a pattern: "{a = 1}" is only valid as a pattern, "(a)" only as an expression. A place is -1 while
// there is no error. Functions take nil where the expression cannot become a pattern.
type patternErrors struct {
	shorthandAssign     int
	trailingComma       commaPlace
	parenthesizedAssign int
	parenthesizedBind   int
	doubleProto         int
	inPattern           bool
}

func newPatternErrors() patternErrors {
	return patternErrors{shorthandAssign: -1, trailingComma: noComma, parenthesizedAssign: -1,
		parenthesizedBind: -1, doubleProto: -1}
}

// marker is where a node starts.
type marker struct {
	index int
	at    Position
}

type parser struct {
	t      tokenizer
	strict bool

	// potentialArrowAt is where an arrow function may start.
	potentialArrowAt int
	forInitPos       int
	// The first yield, await and use of "await" as a name in the current parameters, or 0.
	yieldPos, awaitPos, awaitNamePos int

	labels       []label
	scopes       []scope
	classes      []privateNames
	patternDepth int

	free []Node
}

// ParseScript parses a script. It returns the first error as Acornima reports it, and no program then.
func ParseScript(source string) (program *Program, err *SyntaxError) {
	p := &parser{potentialArrowAt: -1}
	p.t.reset(utf16.Encode([]rune(source)))
	defer func() {
		if r := recover(); r != nil {
			syntaxError, ok := r.(*SyntaxError)
			if !ok {
				panic(r)
			}
			program, err = nil, syntaxError
		}
	}()
	return &Program{Root: p.parseProgram(), source: p.t.input}, nil
}

func (p *parser) parseProgram() *Node {
	p.enterScope(scopeTop)
	start := p.startNode()
	p.next()
	body := p.parseDirectives(true)
	for p.t.typ != ttEOF {
		body = append(body, p.parseStatement(0, true))
	}
	n := p.newNode(KindProgram)
	n.list = body
	n.Strict = p.strict
	return p.finishAt(n, start, marker{p.t.start, p.t.startAt})
}

func (p *parser) enter() { p.t.enter() }

// leave ends what enter began and passes the node on.
func (p *parser) leave(n *Node) *Node {
	p.t.leave()
	return n
}

func (p *parser) newNode(kind Kind) *Node {
	if len(p.free) == 0 {
		p.free = make([]Node, 128)
	}
	n := &p.free[0]
	p.free = p.free[1:]
	n.Kind = kind
	return n
}

// node makes a node with up to four parts. Which part is what is the business of the Node accessors.
func (p *parser) node(kind Kind, a, b, c, d *Node) *Node {
	n := p.newNode(kind)
	n.a, n.b, n.c, n.d = a, b, c, d
	return n
}

func (p *parser) listNode(kind Kind, list []*Node) *Node {
	n := p.newNode(kind)
	n.list = list
	return n
}

func (p *parser) startNode() marker { return marker{p.t.start, p.t.startAt} }

// finish ends a node at the end of the last token.
func (p *parser) finish(n *Node, start marker) *Node {
	return p.finishAt(n, start, marker{p.t.lastEnd, p.t.lastEndAt})
}

func (p *parser) finishAt(n *Node, start, end marker) *Node {
	n.Start, n.End = int32(start.index), int32(end.index)
	n.From, n.To = start.at, end.at
	return n
}

func (p *parser) next() { p.t.next(p.strict, false, true) }

func (p *parser) nextAfterEscapedKeyword() { p.t.next(p.strict, true, true) }

func (p *parser) eat(typ *tokenType) bool {
	if p.t.typ != typ {
		return false
	}
	p.next()
	return true
}

func (p *parser) expect(typ *tokenType) {
	if !p.eat(typ) {
		p.unexpected()
	}
}

// isContextual tells whether the token is a word that is a keyword only in some places.
func (p *parser) isContextual(name string) bool {
	return p.t.typ == ttName && p.t.value == name && !p.t.containsEscape
}

func (p *parser) eatContextual(name string) bool {
	if !p.isContextual(name) {
		return false
	}
	p.next()
	return true
}

func (p *parser) onNewLine() bool { return p.t.lastEndAt.Line != p.t.startAt.Line }

func (p *parser) canInsertSemicolon() bool {
	return p.t.typ == ttEOF || p.t.typ == ttBraceRight || p.onNewLine()
}

func (p *parser) semicolon() {
	if p.eat(ttSemicolon) || p.canInsertSemicolon() {
		return
	}
	if equalsASCII(p.t.input[p.t.lastStart:p.t.lastEnd], "await") && !p.canAwait() {
		p.t.raise(p.t.lastStart, msgAwaitNotInAsyncContext)
	}
	p.unexpected()
}

func (p *parser) raise(pos int, message string) { p.t.raise(pos, message) }

func (p *parser) raisef(pos int, format string, args ...any) {
	p.t.raise(pos, fmt.Sprintf(format, args...))
}

func (p *parser) unexpected() { p.unexpectedToken(p.t.start, p.t.typ, p.t.value) }

func (p *parser) unexpectedToken(pos int, typ *tokenType, value string) {
	switch typ.kind {
	case tokenPunctuator:
		if typ == ttBackQuote {
			p.raise(pos, msgUnexpectedTemplateString)
		}
		p.raisef(pos, msgUnexpectedToken, value)
	case tokenKeyword, tokenNull, tokenBoolean:
		p.raisef(pos, msgUnexpectedToken, typ.label)
	case tokenIdentifier:
		if typ == ttPrivateID {
			value = "#" + value
		}
		p.raisef(pos, msgUnexpectedTokenIdentifier, value)
	case tokenNumber, tokenBigInt:
		p.raise(pos, msgUnexpectedTokenNumber)
	case tokenString:
		p.raise(pos, msgUnexpectedTokenString)
	case tokenRegExp:
		p.raise(pos, msgUnexpectedTokenRegExp)
	case tokenEOF:
		p.raise(pos, msgUnexpectedEOS)
	}
	p.t.unexpected(pos)
}

func (p *parser) enterScope(flags scopeFlags) {
	s := scope{flags: flags, varScope: len(p.scopes), thisScope: len(p.scopes)}
	if flags&scopeVar == 0 {
		s.varScope, s.thisScope = p.scope().varScope, p.scope().thisScope
	} else if flags&scopeArrow != 0 {
		s.thisScope = p.scope().thisScope
	}
	p.scopes = append(p.scopes, s)
}

func (p *parser) exitScope() {
	last := len(p.scopes) - 1
	if s := &p.scopes[last]; s.flags&scopeVar == 0 {
		p.scopes[last-1].vars.merge(&s.vars)
	}
	p.scopes = p.scopes[:last]
}

func (p *parser) scope() *scope { return &p.scopes[len(p.scopes)-1] }

func (p *parser) varScopeFlags() scopeFlags { return p.scopes[p.scope().varScope].flags }

func (p *parser) thisScopeFlags() scopeFlags { return p.scopes[p.scope().thisScope].flags }

func (p *parser) inFunction() bool { return p.varScopeFlags()&scopeFunction != 0 }

func (p *parser) inGenerator() bool {
	return p.varScopeFlags()&(scopeGenerator|scopeClassFieldInit) == scopeGenerator
}

func (p *parser) inAsync() bool {
	return p.varScopeFlags()&(scopeAsync|scopeClassFieldInit) == scopeAsync
}

// canAwait tells whether "await" is an operator here. A script has no await at its top level.
func (p *parser) canAwait() bool { return p.inFunction() && p.inAsync() }

func (p *parser) allowSuper() bool {
	return p.thisScopeFlags()&(scopeSuper|scopeClassFieldInit) != 0
}

func (p *parser) allowDirectSuper() bool { return p.thisScopeFlags()&scopeDirectSuper != 0 }

func (p *parser) allowNewTarget() bool {
	return p.thisScopeFlags()&(scopeFunction|scopeClassStaticBlock|scopeClassFieldInit) != 0
}

// allowUsing tells whether "using" can declare here: not at the top of a script and not right in a switch.
func (p *parser) allowUsing() bool { return p.scope().flags&(scopeSwitch|scopeTop) == 0 }

func functionScope(async, generator bool) scopeFlags {
	flags := scopeFunction
	if async {
		flags |= scopeAsync
	}
	if generator {
		flags |= scopeGenerator
	}
	return flags
}

// declareName adds a name to the scopes it is visible in and refuses a clash with another declaration.
func (p *parser) declareName(id *Node, binding bindingType) {
	name := id.Name
	current := p.scope()
	clash := false
	switch binding {
	case bindLexical:
		clash = current.lexicals.contains(name) || current.functions.contains(name) || current.vars.contains(name)
		current.lexicals.add(name)
	case bindSimpleCatch:
		current.lexicals.add(name)
	case bindFunction:
		clash = current.lexicals.contains(name) ||
			current.flags&scopeFunctionsAsVar == 0 && current.vars.contains(name)
		current.functions.add(name)
	default:
		clash = p.declareVar(name)
	}
	if clash {
		p.raisef(int(id.Start), msgVarRedeclaration, name)
	}
}

// declareVar adds a var to the current scope and looks for a clash in every scope up to its function. The
// parameter of "catch (e)" does not clash. The outer scopes get the name when the current one ends, because
// adding it to each of them at once is slow in deeply nested blocks.
func (p *parser) declareVar(name string) (clash bool) {
	current := p.scope()
	if current.vars.contains(name) {
		return false
	}
	current.vars.add(name)
	for i := len(p.scopes) - 1; i >= current.varScope; i-- {
		s := &p.scopes[i]
		if s.lexicals.contains(name) && (s.flags&scopeSimpleCatch == 0 || s.lexicals.names[0] != name) ||
			s.flags&scopeFunctionsAsVar == 0 && s.functions.contains(name) {
			return true
		}
	}
	return false
}

// isReservedWord tells whether a name cannot be an identifier. "await" is reserved only in modules.
func isReservedWord(name string, strict bool) bool {
	return name == "enum" || strict && isStrictReservedWord(name)
}

func isStrictReservedWord(name string) bool {
	switch name {
	case "implements", "interface", "let", "package", "private", "protected", "public", "static", "yield":
		return true
	}
	return false
}

func (p *parser) raiseReservedWord(id *Node) {
	if p.strict && (isStrictReservedWord(id.Name) || id.Name == "eval" || id.Name == "arguments") {
		p.raise(int(id.Start), msgUnexpectedStrictReserved)
	}
	p.raise(int(id.Start), msgUnexpectedReserved)
}

// checkUnreserved refuses a name that means something else where it stands.
func (p *parser) checkUnreserved(id *Node) {
	name, pos := id.Name, int(id.Start)
	if p.inGenerator() && name == "yield" {
		if p.patternDepth > 1 {
			p.raise(pos, msgInvalidDestructuringTarget)
		}
		if isReservedWord(name, p.strict) {
			p.raiseReservedWord(id)
		}
		p.unexpectedToken(pos, ttName, name)
	}
	if p.inAsync() && name == "await" {
		if p.patternDepth > 1 {
			p.raise(pos, msgInvalidDestructuringTarget)
		}
		p.raiseReservedWord(id)
	}
	inStaticBlock := p.varScopeFlags()&scopeClassStaticBlock != 0
	if name == "arguments" && (inStaticBlock || p.thisScopeFlags()&scopeClassFieldInit != 0) {
		p.raise(pos, msgArgumentsDisallowedInInitializerAndStaticBlock)
	}
	if name == "await" && inStaticBlock {
		p.raise(pos, msgUnexpectedReserved)
	}
	if typ := keywords[name]; typ != nil {
		p.unexpectedToken(pos, typ, typ.label)
	}
	if isReservedWord(name, p.strict) {
		p.raiseReservedWord(id)
	}
}

func (p *parser) parseIdentifier() *Node {
	id := p.parseName(false)
	p.checkUnreserved(id)
	if id.Name == "await" && p.awaitNamePos == 0 {
		p.awaitNamePos = int(id.Start)
	}
	return id
}

// parseAnyName parses an identifier where a reserved word is fine: after a dot or as a property name.
func (p *parser) parseAnyName() *Node { return p.parseName(true) }

func (p *parser) parseName(allowEscapedKeyword bool) *Node {
	start := p.startNode()
	if p.t.typ != ttName && !p.t.typ.isKeyword() {
		p.unexpected()
	}
	id := p.newNode(KindIdentifier)
	id.Name = p.t.value
	if allowEscapedKeyword {
		p.nextAfterEscapedKeyword()
	} else {
		p.next()
	}
	return p.finish(id, start)
}

func (p *parser) parsePrivateName() *Node {
	start := p.startNode()
	id := p.newNode(KindPrivateIdentifier)
	id.Name = p.t.value
	p.next()
	p.finish(id, start)
	if len(p.classes) == 0 {
		p.raisef(int(id.Start), msgInvalidPrivateFieldResolution, "#"+id.Name)
	}
	class := &p.classes[len(p.classes)-1]
	class.used = append(class.used, id)
	return id
}
