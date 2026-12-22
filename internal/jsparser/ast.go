package jsparser

import "unicode/utf16"

// Kind is the kind of a node. The names are those of Acornima's node classes.
type Kind uint8

// The kinds of nodes a script can hold.
const (
	KindProgram Kind = iota + 1

	KindBlock
	KindBreak
	KindClassDeclaration
	KindContinue
	KindDebugger
	KindDirective
	KindDoWhile
	KindEmpty
	KindExpressionStatement
	KindFor
	KindForIn
	KindForOf
	KindFunctionDeclaration
	KindIf
	KindLabeled
	KindReturn
	KindSwitch
	KindSwitchCase
	KindThrow
	KindTry
	KindCatchClause
	KindVariableDeclaration
	KindVariableDeclarator
	KindWhile
	KindWith

	KindArray
	KindArrowFunction
	KindAssignment
	KindAwait
	KindBinary
	KindCall
	KindChain
	KindClassExpression
	KindConditional
	KindFunctionExpression
	KindIdentifier
	KindImport
	KindLiteral
	KindLogical
	KindMember
	KindMetaProperty
	KindNew
	KindObject
	KindPrivateIdentifier
	KindSequence
	KindSpread
	KindSuper
	KindTaggedTemplate
	KindTemplate
	KindTemplateElement
	KindThis
	KindUnary
	KindUpdate
	KindYield

	KindProperty
	KindAssignmentProperty
	KindArrayPattern
	KindAssignmentPattern
	KindObjectPattern
	KindRest

	KindClassBody
	KindMethodDefinition
	KindPropertyDefinition
	KindStaticBlock
)

// LiteralKind tells the literals apart.
type LiteralKind uint8

// The kinds of literals.
const (
	LiteralNull LiteralKind = iota + 1
	LiteralBoolean
	LiteralString
	LiteralNumber
	LiteralBigInt
	LiteralRegExp
)

// PropertyKind is the role of an object property or of a class element.
type PropertyKind uint8

// The roles, in Acornima's order.
const (
	PropertyInit PropertyKind = iota + 1
	PropertyGet
	PropertySet
	PropertyConstructor
	PropertyMethod
)

// DeclarationKind is the keyword of a variable declaration.
type DeclarationKind uint8

// The keywords, in Acornima's order.
const (
	DeclarationVar DeclarationKind = iota + 1
	DeclarationLet
	DeclarationConst
	DeclarationUsing
	DeclarationAwaitUsing
)

// Position is a place in the source: the line counts from 1, the column from 0.
type Position struct{ Line, Column int32 }

// Node is one node of the tree. Which fields and which accessors carry something depends on Kind; an
// accessor returns nil where the source has nothing, such as the Init of "var a".
type Node struct {
	Kind        Kind
	LiteralKind LiteralKind
	// PropertyKind is set for the properties of an object literal or pattern and for methods.
	PropertyKind PropertyKind
	// DeclarationKind is set for a variable declaration. It is zero for "using" when the name after
	// it has an escape beyond its first character: Acornima sets no kind there.
	DeclarationKind DeclarationKind

	// Computed marks a[b] and { [a]: b }.
	Computed bool
	// Shorthand marks { a }. Key and Value are then the same node, or Value holds the default of { a = 1 }.
	Shorthand bool
	// Method marks { a() {} }.
	Method bool
	// Optional marks the member access or call right after "?.".
	Optional bool
	// Static marks a static class element.
	Static bool
	// Async and Generator describe a function.
	Async, Generator bool
	// Await marks "for await".
	Await bool
	// Delegate marks "yield*".
	Delegate bool
	// Prefix marks ++a, as opposed to a++.
	Prefix bool
	// Tail marks the last string of a template.
	Tail bool
	// Strict tells whether a program or a function body is strict code.
	Strict bool

	// Start and End are offsets into the source, in UTF-16 units; the character at End is outside.
	Start, End int32
	// From and To are the same places as line and column.
	From, To Position

	// Name is the name of an identifier (without "#" for a private one), with its escapes resolved.
	Name string
	// Value is the text of a string literal with its escapes resolved, "true" or "false" for a boolean,
	// the text between the quotes for a directive, and the resolved text of a template string. A lone
	// surrogate, which only an escape can produce, reads as U+FFFD.
	Value string
	// Operator is the operator of an assignment, binary, logical, unary or update expression.
	Operator string

	a, b, c, d *Node
	list       []*Node
	list2      []*Node
}

// Program is a parsed script.
type Program struct {
	// Root is the KindProgram node.
	Root   *Node
	source []uint16
}

// Text returns the source between two offsets.
func (p *Program) Text(start, end int32) string {
	return string(utf16.Decode(p.source[start:end]))
}

// NodeText returns the source of a node.
func (p *Program) NodeText(n *Node) string { return p.Text(n.Start, n.End) }

// Statements returns the statements of a program, block, static block or switch case.
func (n *Node) Statements() []*Node { return n.list }

// Elements returns the elements of an array literal or pattern; a hole is nil.
func (n *Node) Elements() []*Node { return n.list }

// Properties returns the properties, spreads and rests of an object literal or pattern.
func (n *Node) Properties() []*Node { return n.list }

// Declarations returns the declarators of a variable declaration.
func (n *Node) Declarations() []*Node { return n.list }

// Arguments returns the arguments of a call or of "new".
func (n *Node) Arguments() []*Node { return n.list }

// Params returns the parameters of a function.
func (n *Node) Params() []*Node { return n.list }

// Expressions returns the parts of a comma expression or the expressions of a template.
func (n *Node) Expressions() []*Node { return n.list }

// Quasis returns the strings of a template, one more than it has expressions.
func (n *Node) Quasis() []*Node { return n.list2 }

// Cases returns the cases of a switch statement.
func (n *Node) Cases() []*Node { return n.list }

// Members returns the elements of a class body.
func (n *Node) Members() []*Node { return n.list }

// ID returns the name of a function or class, or the target of a variable declarator.
func (n *Node) ID() *Node { return n.a }

// Body returns the body of a function, class, loop, labeled, with or catch clause.
func (n *Node) Body() *Node { return n.d }

// SuperClass returns what a class extends.
func (n *Node) SuperClass() *Node { return n.b }

// Init returns the initial value of a variable declarator or the first part of a for statement.
func (n *Node) Init() *Node { return n.b }

// Key returns the key of a property or class element.
func (n *Node) Key() *Node { return n.a }

// PropertyValue returns the value of a property or class element.
func (n *Node) PropertyValue() *Node { return n.b }

// Object returns the object of a member access or of a with statement.
func (n *Node) Object() *Node { return n.a }

// Property returns the property of a member access, or "target" and "meta" of new.target and import.meta.
func (n *Node) Property() *Node { return n.b }

// Meta returns "new" of new.target.
func (n *Node) Meta() *Node { return n.a }

// Callee returns what a call or "new" calls.
func (n *Node) Callee() *Node { return n.a }

// Tag returns the function of a tagged template, Quasi its template.
func (n *Node) Tag() *Node { return n.a }

// Quasi returns the template of a tagged template.
func (n *Node) Quasi() *Node { return n.b }

// Left returns the left side of an assignment, a binary expression, a default or a for-in/of head.
func (n *Node) Left() *Node { return n.a }

// Right returns the right side of an assignment, a binary expression, a default or a for-in/of head.
func (n *Node) Right() *Node { return n.b }

// Argument returns the operand of a unary, update, await, yield, spread, rest, return or throw node.
func (n *Node) Argument() *Node { return n.a }

// Expression returns the expression of an expression statement, a directive or an optional chain.
func (n *Node) Expression() *Node { return n.a }

// Test returns the condition of an if, a conditional or a loop, or the value of a switch case.
func (n *Node) Test() *Node { return n.a }

// Consequent returns the first branch of an if or a conditional.
func (n *Node) Consequent() *Node { return n.b }

// Alternate returns the second branch of an if or a conditional.
func (n *Node) Alternate() *Node { return n.c }

// Update returns the last part of a for statement's head.
func (n *Node) Update() *Node { return n.c }

// Discriminant returns the value a switch statement compares.
func (n *Node) Discriminant() *Node { return n.a }

// Label returns the label of a labeled, break or continue statement.
func (n *Node) Label() *Node { return n.a }

// Param returns the parameter of a catch clause.
func (n *Node) Param() *Node { return n.a }

// Block returns the guarded block of a try statement.
func (n *Node) Block() *Node { return n.a }

// Handler returns the catch clause of a try statement.
func (n *Node) Handler() *Node { return n.b }

// Finalizer returns the finally block of a try statement.
func (n *Node) Finalizer() *Node { return n.c }

// Source returns the first argument of import().
func (n *Node) Source() *Node { return n.a }

// Options returns the second argument of import().
func (n *Node) Options() *Node { return n.b }

// IsFunction tells whether the node is a function of any form.
func (n *Node) IsFunction() bool {
	return n.Kind == KindFunctionDeclaration || n.Kind == KindFunctionExpression || n.Kind == KindArrowFunction
}

// EachChild calls visit for the children of the node in Acornima's order, the order of the source. Holes
// and missing parts are left out, and { a } yields its name once. It stops when visit returns false.
func (n *Node) EachChild(visit func(*Node) bool) {
	switch n.Kind {
	case KindFunctionDeclaration, KindFunctionExpression, KindArrowFunction:
		_ = visitNode(n.a, visit) && visitList(n.list, visit) && visitNode(n.d, visit)
	case KindProperty, KindAssignmentProperty:
		_ = (n.Shorthand || visitNode(n.a, visit)) && visitNode(n.b, visit)
	case KindTemplate:
		n.eachTemplatePart(visit)
	case KindFor:
		_ = visitNode(n.b, visit) && visitNode(n.a, visit) && visitNode(n.c, visit) && visitNode(n.d, visit)
	case KindDoWhile:
		_ = visitNode(n.d, visit) && visitNode(n.a, visit)
	default:
		_ = visitNode(n.a, visit) && visitNode(n.b, visit) && visitNode(n.c, visit) && visitNode(n.d, visit) &&
			visitList(n.list, visit)
	}
}

func (n *Node) eachTemplatePart(visit func(*Node) bool) {
	for i, quasi := range n.list2 {
		if !visit(quasi) || i < len(n.list) && !visit(n.list[i]) {
			return
		}
	}
}

func visitNode(n *Node, visit func(*Node) bool) bool { return n == nil || visit(n) }

func visitList(list []*Node, visit func(*Node) bool) bool {
	for _, n := range list {
		if n != nil && !visit(n) {
			return false
		}
	}
	return true
}
