package creatio

import (
	"fmt"
	"slices"
	"strings"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/jsparser"
)

// The rules of PageBodyAstLinter. Its comments explain each rule at length; here is only what the code does.
const (
	pageLintValidatorBadReturnLiteral    = "validator-bad-return-literal"
	pageLintConverterCrtPrefixReserved   = "converter-crt-prefix-reserved"
	pageLintBodyTooDeeplyNested          = "body-too-deeply-nested"
	pageLintContextExecuteRequest        = "handler-uses-context-execute-request"
	pageLintProcessWithoutScopes         = "handler-process-without-scopes"
	pageLintConverterFetchCall           = "converter-fetch-call"
	pageLintStaticFilters                = "entity-data-source-static-filters"
	pageLintAttributeChangeUnscopedWrite = "handler-attribute-change-unscoped-write"
	pageLintUndefinedSectionCall         = "undefined-section-call"
	pageLintUnsafeFactoryStatement       = "designer-unsafe-factory-statement"
	pageLintUnsafeSectionCall            = "designer-unsafe-section-call"
)

const pageLintSafeHelperAdvice = "Move the helper to a client module listed in SCHEMA_DEPS, bind its argument in SCHEMA_ARGS, " +
	"and call it from the preserved section (MCP guide: shared-client-logic)."

// pageLintDesignerSummary is DesignerSafetySummary, the sentence clio puts into tool descriptions.
const pageLintDesignerSummary = "Web page lint warns about extra factory-body statements and rejects direct section calls " +
	"to factory declarations removed by Designer saves. Keep helpers in client modules " +
	"declared in SCHEMA_DEPS/SCHEMA_ARGS; see get-guidance shared-client-logic. "

// The limits of a walk and of a report.
const (
	pageLintMaxDepth           = 1000
	pageLintMaxPerRule         = 50
	pageLintMaxTotal           = 150
	pageLintMaxUndefinedNames  = 20
	pageLintMaxOmittedNamesSet = 200
)

// pageLintSeverity is LintSeverity: an error blocks the write, a warning is only reported.
type pageLintSeverity string

const (
	pageLintError   pageLintSeverity = "Error"
	pageLintWarning pageLintSeverity = "Warning"
)

// pageLintFinding is PageBodyLintFinding. Line and column count from 1.
type pageLintFinding struct {
	Rule     string
	Severity pageLintSeverity
	Line     int
	Column   int
	Message  string
}

// pageRuleLint is PageBodyAstLinter.Lint: what clio finds in a body that parsed.
func pageRuleLint(program *jsparser.Program) []pageLintFinding {
	if program == nil {
		return nil
	}
	budget := &pageLintBudget{reported: map[string]int{}, suppressed: map[string]*pageLintSuppressed{}}
	pageLintVisit(program.Root, pageLintContext{}, 0, budget)
	pageLintSectionCalls(program.Root, budget)
	budget.appendSummaries()
	return budget.findings
}

// pageLintFormatErrors is PageBodyAstLinter.FormatErrors, the text a refused write returns.
func pageLintFormatErrors(findings []pageLintFinding) string {
	if len(findings) == 0 {
		panic(pageRuleException{"ArgumentException",
			"FormatErrors is only meaningful when at least one error finding is present. (Parameter 'errors')"})
	}
	lines := make([]string, len(findings))
	for i, finding := range findings {
		lines[i] = pageLintFormatFinding(finding)
	}
	return "Page body lint failed: " + strings.Join(lines, "; ") + ". The body was NOT sent to Creatio."
}

// pageLintFormatFinding is PageBodyAstLinter.FormatFinding.
func pageLintFormatFinding(finding pageLintFinding) string {
	return fmt.Sprintf("line %d, column %d: %s — %s", finding.Line, finding.Column, finding.Rule, finding.Message)
}

// pageLintBudget is LintFindingBudget: it collects findings, keeps at most 50 of a rule, and stops taking
// warnings at 150 findings in all. What is left out is counted.
type pageLintBudget struct {
	findings        []pageLintFinding
	reported        map[string]int
	suppressed      map[string]*pageLintSuppressed
	suppressedOrder []string
}

// pageLintSuppressed counts the findings of a rule that were left out and holds the place of the last one.
type pageLintSuppressed struct {
	severity     pageLintSeverity
	count        int
	line, column int
}

func (b *pageLintBudget) add(rule string, severity pageLintSeverity, node *jsparser.Node, message func() string) {
	line, column := pageLintPlace(node)
	b.addAt(rule, severity, line, column, message)
}

func (b *pageLintBudget) addAt(rule string, severity pageLintSeverity, line, column int, message func() string) {
	fits := severity == pageLintError || len(b.findings) < pageLintMaxTotal
	if fits && b.reported[rule] < pageLintMaxPerRule {
		b.reported[rule]++
		b.findings = append(b.findings, pageLintFinding{rule, severity, line, column, message()})
		return
	}
	left := b.suppressed[rule]
	if left == nil {
		left = &pageLintSuppressed{severity: severity}
		b.suppressed[rule] = left
		b.suppressedOrder = append(b.suppressedOrder, rule)
	}
	left.count++
	left.line, left.column = line, column
}

// appendSummaries adds one finding per rule with findings left out. undefined-section-call writes its own.
func (b *pageLintBudget) appendSummaries() {
	for _, rule := range b.suppressedOrder {
		if rule == pageLintUndefinedSectionCall {
			continue
		}
		left, reported := b.suppressed[rule], b.reported[rule]
		message := fmt.Sprintf("%d `%s` finding(s) were omitted from this report, which had already reached its overall "+
			"size limit; fix the listed findings and re-run validate-page to see these.", left.count, rule)
		if reported > 0 {
			message = fmt.Sprintf("%d further `%s` finding(s) past the first %d were omitted from this report; fix the "+
				"listed ones and re-run validate-page to see the rest.", left.count, rule, reported)
		}
		b.findings = append(b.findings, pageLintFinding{rule, left.severity, left.line, left.column, message})
	}
}

func pageLintPlace(node *jsparser.Node) (line, column int) {
	return int(node.From.Line), int(node.From.Column) + 1
}

// pageLintContext is VisitContext: where in the page schema the walk stands.
type pageLintContext struct {
	insideValidators bool
	insideConverters bool
	// inValidatorInstance is set when the nearest function is the one a validator factory returns.
	inValidatorInstance bool
	// owner is the key of the property the node is the value of, and empty for any other node.
	owner string
}

func pageLintVisit(node *jsparser.Node, context pageLintContext, depth int, budget *pageLintBudget) {
	if depth > pageLintMaxDepth {
		budget.add(pageLintBodyTooDeeplyNested, pageLintError, node, func() string {
			return fmt.Sprintf("Page body AST exceeds the safe traversal depth (%d). The lint pass refuses to walk further "+
				"to avoid a StackOverflowException that would kill the MCP server process.", pageLintMaxDepth)
		})
		return
	}
	switch node.Kind {
	case jsparser.KindObject:
		pageLintConverterKeys(node, budget)
		if context.owner != "_designOptions" {
			pageLintDataSourceFilters(node, budget)
		}
		pageLintAttributeChangeHandler(node, depth, budget)
	case jsparser.KindCall:
		pageLintCall(node, context, budget)
	case jsparser.KindReturn:
		if context.inValidatorInstance && pageLintIsBadValidatorReturn(node.Argument()) {
			budget.add(pageLintValidatorBadReturnLiteral, pageLintError, node, func() string {
				return "validator return must be `{ \"<ValidatorType>\": { message: config.message } }`; literal `true` / `false` / " +
					"`{}` / hardcoded-string returns are rejected — see page-schema-validators guidance. `null` and `undefined` " +
					"returns are allowed (they signal \"no error\")"
			})
		}
	}
	node.EachChild(func(child *jsparser.Node) bool {
		pageLintVisit(child, pageLintChildContext(node, child, context), depth+1, budget)
		return true
	})
}

func pageLintChildContext(parent, child *jsparser.Node, context pageLintContext) pageLintContext {
	context.owner = ""
	if pageLintIsProperty(parent) && child == parent.PropertyValue() {
		context.owner = pageLintStaticKey(parent)
		switch context.owner {
		case "validators":
			context.insideValidators = true
			context.inValidatorInstance = false
		case "converters":
			context.insideConverters = true
		}
		return context
	}
	if context.insideValidators && child.IsFunction() {
		context.inValidatorInstance = parent.Kind == jsparser.KindReturn
	}
	return context
}

func pageLintIsProperty(node *jsparser.Node) bool {
	return node.Kind == jsparser.KindProperty || node.Kind == jsparser.KindAssignmentProperty
}

// pageLintStaticKey is TryGetStaticPropertyName: the key of a property that is a name or a string. clio tells
// an empty key from none, which makes no difference to any rule.
func pageLintStaticKey(property *jsparser.Node) string {
	key := property.Key()
	switch {
	case property.Computed:
	case key.Kind == jsparser.KindIdentifier:
		return key.Name
	case pageLintIsString(key):
		return key.Value
	}
	return ""
}

func pageLintIsString(node *jsparser.Node) bool {
	return node.Kind == jsparser.KindLiteral && node.LiteralKind == jsparser.LiteralString
}

func pageLintIsStringOf(node *jsparser.Node, value string) bool {
	return node != nil && pageLintIsString(node) && node.Value == value
}

func pageLintIsName(node *jsparser.Node, name string) bool {
	return node != nil && node.Kind == jsparser.KindIdentifier && node.Name == name
}

// pageLintEntryKey is TryGetEntryProperty: the static key of "key: value" or "key() {}" in an object, and ""
// for accessors, spreads and computed keys.
func pageLintEntryKey(element *jsparser.Node) string {
	if !pageLintIsProperty(element) || element.PropertyKind != jsparser.PropertyInit {
		return ""
	}
	return pageLintStaticKey(element)
}

// pageLintInitKey is TryGetInitProperty: pageLintEntryKey without methods.
func pageLintInitKey(element *jsparser.Node) string {
	if element.Method {
		return ""
	}
	return pageLintEntryKey(element)
}

// pageLintConverterKeys refuses custom converters whose name starts with "crt.".
func pageLintConverterKeys(object *jsparser.Node, budget *pageLintBudget) {
	for _, section := range object.Properties() {
		if pageLintInitKey(section) != "converters" || section.PropertyValue().Kind != jsparser.KindObject {
			continue
		}
		for _, entry := range section.PropertyValue().Properties() {
			key := pageLintInitKey(entry)
			if !strings.HasPrefix(key, "crt.") {
				continue
			}
			budget.add(pageLintConverterCrtPrefixReserved, pageLintError, entry, func() string {
				return "Custom converter `" + key + "` uses the reserved `crt.*` namespace; only Creatio built-in converters may use this prefix"
			})
		}
	}
}

// pageLintDataSourceFilters warns about "filters" in the config of a data source, which Creatio ignores. An
// object with entitySchemaName is taken for such a config.
func pageLintDataSourceFilters(object *jsparser.Node, budget *pageLintBudget) {
	var filters *jsparser.Node
	hasEntity := false
	for _, element := range object.Properties() {
		switch pageLintInitKey(element) {
		case "filters":
			filters = element
		case "entitySchemaName":
			hasEntity = true
		}
	}
	if filters == nil || !hasEntity {
		return
	}
	budget.add(pageLintStaticFilters, pageLintWarning, filters, func() string {
		return "`config.filters` on a `crt.EntityDataSource` is never applied — `filters` is not a recognized data-source config key. " +
			"update-page persists it and returns success, but the list shows UNFILTERED data. Put a static filter in a " +
			"`<CollectionAttr>_PredefinedFilter` view-model attribute referenced from the collection attribute's " +
			"`modelConfig.filterAttributes` (per related-list guidance)."
	})
}

// pageLintAttributeChangeHandler warns about a handler of attribute changes that writes an attribute and
// never looks at which attribute changed: its own write starts it again.
func pageLintAttributeChangeHandler(object *jsparser.Node, depth int, budget *pageLintBudget) {
	var request, handler *jsparser.Node
	for _, element := range object.Properties() {
		switch pageLintEntryKey(element) {
		case "request":
			request = element
		case "handler":
			handler = element
		}
	}
	if request == nil || !pageLintIsStringOf(request.PropertyValue(), "crt.HandleViewModelAttributeChangeRequest") ||
		handler == nil || !handler.PropertyValue().IsFunction() {
		return
	}
	var scan pageLintHandlerScan
	scan.walk(handler.PropertyValue(), depth)
	if scan.readsAttributeName || !scan.writesAttribute {
		return
	}
	budget.add(pageLintAttributeChangeUnscopedWrite, pageLintWarning, request, func() string {
		return "A `crt.HandleViewModelAttributeChangeRequest` handler that writes a view-model attribute via `$context.set(...)` is not " +
			"scoped to the triggering attribute, so it re-fires on its own write and can clear the value or loop. Scope it with an " +
			"early guard: `if (request.attributeName !== \"<Attr>\") return next?.handle(request);` (per page-schema-handlers " +
			"guidance). If the write is an intentional cross-field recompute, still guard it so it does not re-enter on its own " +
			"write — skip when `request.attributeName` is the attribute you are writing. Note: `requestArgumentPropertyName` does " +
			"NOT scope this handler — it is silently ignored."
	})
}

// pageLintHandlerScan is ScanHandlerBody: two facts about the code of a handler.
type pageLintHandlerScan struct{ readsAttributeName, writesAttribute bool }

func (s *pageLintHandlerScan) walk(node *jsparser.Node, depth int) {
	if depth > pageLintMaxDepth {
		return
	}
	if pageLintIsName(node, "attributeName") ||
		node.Kind == jsparser.KindMember && node.Computed && pageLintIsStringOf(node.Property(), "attributeName") {
		s.readsAttributeName = true
	} else if node.Kind == jsparser.KindCall && pageLintIsContextSet(node.Callee()) {
		s.writesAttribute = true
	}
	if s.done() {
		return
	}
	node.EachChild(func(child *jsparser.Node) bool {
		s.walk(child, depth+1)
		return !s.done()
	})
}

func (s *pageLintHandlerScan) done() bool { return s.readsAttributeName && s.writesAttribute }

// pageLintIsDot tells whether a node is a plain access x.name.
func pageLintIsDot(node *jsparser.Node, name string) bool {
	return node.Kind == jsparser.KindMember && !node.Computed && pageLintIsName(node.Property(), name)
}

func pageLintIsContextSet(callee *jsparser.Node) bool {
	return pageLintIsDot(callee, "set") &&
		(pageLintIsName(callee.Object(), "$context") || pageLintIsDot(callee.Object(), "$context"))
}

// pageLintIsContextExecuteRequest matches x.$context.executeRequest, x[$context][executeRequest] included,
// because clio does not look at the brackets here.
func pageLintIsContextExecuteRequest(callee *jsparser.Node) bool {
	return callee.Kind == jsparser.KindMember && pageLintIsName(callee.Property(), "executeRequest") &&
		callee.Object().Kind == jsparser.KindMember && pageLintIsName(callee.Object().Property(), "$context")
}

func pageLintIsChainProcess(callee *jsparser.Node) bool {
	if !pageLintIsDot(callee, "process") || !pageLintIsDot(callee.Object(), "instance") {
		return false
	}
	service := callee.Object().Object()
	return pageLintIsName(service, "HandlerChainService") || pageLintIsDot(service, "HandlerChainService")
}

func pageLintIsFetch(callee *jsparser.Node) bool {
	return pageLintIsName(callee, "fetch") || pageLintIsDot(callee, "fetch") &&
		(pageLintIsName(callee.Object(), "globalThis") || pageLintIsName(callee.Object(), "window"))
}

// pageLintLacksScopes tells whether the first argument is an object without "scopes". A spread or a computed
// key may bring them.
func pageLintLacksScopes(call *jsparser.Node) bool {
	arguments := call.Arguments()
	if len(arguments) == 0 || arguments[0].Kind != jsparser.KindObject {
		return false
	}
	return !slices.ContainsFunc(arguments[0].Properties(), func(property *jsparser.Node) bool {
		return property.Kind == jsparser.KindSpread || property.Computed || pageLintStaticKey(property) == "scopes"
	})
}

func pageLintCall(call *jsparser.Node, context pageLintContext, budget *pageLintBudget) {
	callee := call.Callee()
	if pageLintIsContextExecuteRequest(callee) {
		budget.add(pageLintContextExecuteRequest, pageLintWarning, call, func() string {
			return "`request.$context.executeRequest(...)` works (it fills in the page scopes itself) but is not part of the typed " +
				"@creatio-devkit/common API; write new dispatch code as `sdk.HandlerChainService.instance.process({ type, $context: " +
				"request.$context, scopes: [...request.scopes] })`. When converting an existing call, keep `scopes`: without it the " +
				"call silently skips the page's own handlers"
		})
	}
	if pageLintIsChainProcess(callee) && pageLintLacksScopes(call) {
		budget.add(pageLintProcessWithoutScopes, pageLintWarning, call, func() string {
			return "`HandlerChainService.instance.process({ ... })` without `scopes` reaches only handlers registered without scopes: " +
				"the page's own SCHEMA_HANDLERS and scoped platform handlers (for example card-level save/open-page) may be skipped " +
				"silently: a request handled by the page itself never reaches its handler, and a platform request may run only part of " +
				"its chain. Pass `scopes: [...request.scopes]` unless the target request intentionally changes scope"
		})
	}
	if context.insideConverters && pageLintIsFetch(callee) {
		budget.add(pageLintConverterFetchCall, pageLintWarning, call, func() string {
			return "Direct `fetch(...)` inside a converter fires on every render of the bound control; replace with a cached SDK service " +
				"such as `SysSettingsService` (per page-schema-converters guidance)"
		})
	}
}

// pageLintIsBadValidatorReturn tells whether a validator returns true, false, a string or {}.
func pageLintIsBadValidatorReturn(value *jsparser.Node) bool {
	if value == nil {
		return false
	}
	if value.Kind == jsparser.KindLiteral {
		return value.LiteralKind == jsparser.LiteralBoolean || value.LiteralKind == jsparser.LiteralString
	}
	return value.Kind == jsparser.KindObject && len(value.Properties()) == 0
}

// pageLintCallableGlobals are the names a page may call without declaring them, pageLintOtherGlobals the ones
// the runtime has but that fail when called without "new".
var pageLintCallableGlobals = pageLintNames(`
	Array BigInt Boolean Date decodeURI decodeURIComponent encodeURI encodeURIComponent Error escape eval
	EvalError Function isFinite isNaN Number Object parseFloat parseInt RangeError ReferenceError RegExp String
	Symbol SyntaxError TypeError unescape URIError alert atob btoa cancelAnimationFrame cancelIdleCallback
	clearInterval clearTimeout confirm getComputedStyle fetch matchMedia prompt queueMicrotask
	requestAnimationFrame requestIdleCallback setInterval setTimeout structuredClone TextDecoder TextEncoder
	createImageBitmap setImmediate reportError addEventListener removeEventListener dispatchEvent open close
	postMessage focus blur print stop scroll scrollTo scrollBy moveBy moveTo resizeBy resizeTo getSelection
	define require requirejs`)

var pageLintOtherGlobals = pageLintNames(`
	Atomics globalThis Infinity Intl JSON Math NaN Reflect undefined AggregateError ArrayBuffer BigInt64Array
	BigUint64Array DataView FinalizationRegistry Float32Array Float64Array Int16Array Int32Array Int8Array Map
	Promise Proxy Set SharedArrayBuffer Uint16Array Uint32Array Uint8Array Uint8ClampedArray WeakMap WeakRef
	WeakSet caches console crypto CSS customElements devicePixelRatio document closed frameElement frames
	history indexedDB innerHeight innerWidth isSecureContext length localStorage location name navigator opener
	origin outerHeight outerWidth pageXOffset pageYOffset parent performance screen screenLeft screenTop screenX
	screenY scrollX scrollY self sessionStorage top visualViewport window AbortController AbortSignal Audio Blob
	CustomEvent DOMParser Element Event EventSource EventTarget File FileReader FormData Headers HTMLElement
	Image IntersectionObserver MutationObserver Node Notification Request ResizeObserver Response URL
	URLSearchParams WebSocket Worker XMLHttpRequest BPMSoft crt Ext sdk Terrasoft`)

func pageLintNames(list string) map[string]bool {
	names := map[string]bool{}
	for _, name := range strings.Fields(list) {
		names[name] = true
	}
	return names
}

// pageLintBinding is BindingResolution: what a called name stands for.
type pageLintBinding uint8

const (
	pageLintUsable pageLintBinding = iota
	// pageLintUnset is a name that is declared but may hold no value when a section calls it.
	pageLintUnset
	// pageLintRemoved is a name of the factory body, which a Page Designer save removes.
	pageLintRemoved
	pageLintUndeclared
)

// pageLintScope is LexicalScope: the names of a scope, each with whether it surely has a value once the
// function around it has run.
type pageLintScope struct {
	parent *pageLintScope
	names  map[string]bool
	// isFunction marks the scope of a function, isRemoved the scopes a Page Designer save empties.
	isFunction, isRemoved bool
	// assignedInside are the names that functions inside this one assign. nil for other scopes.
	assignedInside map[string]bool
}

func (s *pageLintScope) declare(name string, hasValue bool) {
	if name == "" {
		return
	}
	if s.names == nil {
		s.names = map[string]bool{}
	}
	s.names[name] = hasValue || s.names[name]
}

// markSet notes that a name got a value, in the nearest scope that declares it.
func (s *pageLintScope) markSet(name string) {
	for scope := s; scope != nil; scope = scope.parent {
		if hasValue, ok := scope.names[name]; ok {
			if !hasValue {
				scope.names[name] = true
			}
			return
		}
	}
}

// isFactoryParameter tells whether a factory has a parameter of this name. Parameters stand in SCHEMA_ARGS,
// which a save keeps.
func (s *pageLintScope) isFactoryParameter(name string) bool {
	if !s.isRemoved || !s.isFunction || s.parent == nil {
		return false
	}
	_, ok := s.parent.names[name]
	return ok
}

func (s *pageLintScope) resolve(name string) pageLintBinding {
	leftFunction := false
	for scope := s; scope != nil; scope = scope.parent {
		if hasValue, ok := scope.names[name]; ok {
			switch {
			case leftFunction && !hasValue:
				return pageLintUnset
			case scope.isRemoved:
				return pageLintRemoved
			}
			return pageLintUsable
		}
		leftFunction = leftFunction || scope.isFunction
	}
	return pageLintUndeclared
}

// pageLintSectionScan is SectionScanState with UndefinedCallBudget: the search for calls in handlers,
// converters and validators that will fail.
type pageLintSectionScan struct {
	budget *pageLintBudget
	global *pageLintScope
	// factoryList are the functions passed to define(), in the order of the source.
	factoryList []*jsparser.Node
	factories   map[*jsparser.Node]bool
	// sections are the properties that hold the sections.
	sections map[*jsparser.Node]bool

	reportedNames map[string]bool
	omittedNames  map[string]bool
	// omittedNamesCut is set when there were too many omitted names to count.
	omittedNamesCut      bool
	omittedCalls         int
	lastLine, lastColumn int
}

func pageLintSectionCalls(root *jsparser.Node, budget *pageLintBudget) {
	scan := &pageLintSectionScan{
		budget: budget, global: &pageLintScope{names: pageLintCallableGlobals},
		factories: map[*jsparser.Node]bool{}, sections: map[*jsparser.Node]bool{},
		reportedNames: map[string]bool{}, omittedNames: map[string]bool{},
	}
	script := &pageLintScope{parent: scan.global}
	strict := pageLintHasUseStrict(root.Statements())
	pageLintHoist(root, script, 0, strict, true, true)
	pageLintDeclareBlock(root.Statements(), script, 0, true)
	scan.collectFactories(root, 0)
	scan.checkFactoryStatements()
	scan.collectSections(root, 0)
	scan.walk(root, script, pageLintWalk{strict: strict, always: true})
	if scan.omittedCalls > 0 {
		budget.addAt(pageLintUndefinedSectionCall, pageLintError, scan.lastLine, scan.lastColumn, scan.omittedSummary)
	}
}

// collectFactories finds the functions passed to define().
func (s *pageLintSectionScan) collectFactories(node *jsparser.Node, depth int) {
	if depth > pageLintMaxDepth {
		return
	}
	if node.Kind == jsparser.KindCall && pageLintIsName(node.Callee(), "define") {
		for _, argument := range node.Arguments() {
			if argument.IsFunction() {
				s.factoryList = append(s.factoryList, argument)
				s.factories[argument] = true
			}
		}
	}
	node.EachChild(func(child *jsparser.Node) bool {
		s.collectFactories(child, depth+1)
		return true
	})
}

// checkFactoryStatements warns about every statement of a factory but "return {...}".
func (s *pageLintSectionScan) checkFactoryStatements() {
	for _, factory := range s.factoryList {
		if !pageLintIsBlock(factory.Body()) {
			continue
		}
		for _, statement := range factory.Body().Statements() {
			if statement.Kind == jsparser.KindReturn && statement.Argument() != nil &&
				statement.Argument().Kind == jsparser.KindObject {
				continue
			}
			s.budget.add(pageLintUnsafeFactoryStatement, pageLintWarning, statement, func() string {
				return "Page Designer regenerates the page factory and removes statements outside its SCHEMA_* regions. Keep only " +
					"return { ... } in the factory body. " + pageLintSafeHelperAdvice
			})
		}
	}
}

func pageLintIsBlock(node *jsparser.Node) bool {
	return node.Kind == jsparser.KindBlock || node.Kind == jsparser.KindStaticBlock
}

// collectSections finds the sections in what the factories return, or in what any function returns when the
// body has no define().
func (s *pageLintSectionScan) collectSections(node *jsparser.Node, depth int) {
	if depth > pageLintMaxDepth {
		return
	}
	if node.IsFunction() && (len(s.factories) == 0 || s.factories[node]) {
		s.collectReturnedSections(node.Body())
	}
	node.EachChild(func(child *jsparser.Node) bool {
		s.collectSections(child, depth+1)
		return true
	})
}

func (s *pageLintSectionScan) collectReturnedSections(body *jsparser.Node) {
	if body.Kind == jsparser.KindObject {
		s.addSections(body)
		return
	}
	if !pageLintIsBlock(body) {
		return
	}
	for _, statement := range body.Statements() {
		if statement.Kind != jsparser.KindReturn || statement.Argument() == nil {
			continue
		}
		returned := statement.Argument()
		if returned.Kind == jsparser.KindIdentifier {
			returned = pageLintFindObject(body, returned.Name)
		}
		if returned != nil && returned.Kind == jsparser.KindObject {
			s.addSections(returned)
		}
	}
}

// pageLintFindObject finds the object that a declaration right in the block gives to a name.
func pageLintFindObject(body *jsparser.Node, name string) *jsparser.Node {
	for _, statement := range body.Statements() {
		if statement.Kind != jsparser.KindVariableDeclaration {
			continue
		}
		for _, declarator := range statement.Declarations() {
			if pageLintIsName(declarator.ID(), name) && declarator.Init() != nil && declarator.Init().Kind == jsparser.KindObject {
				return declarator.Init()
			}
		}
	}
	return nil
}

func (s *pageLintSectionScan) addSections(object *jsparser.Node) {
	for _, element := range object.Properties() {
		switch pageLintEntryKey(element) {
		case "handlers", "converters", "validators":
			s.sections[element] = true
		}
	}
}

// pageLintHasUseStrict tells whether statements open with "use strict". Unlike the language, clio also takes
// the string in parentheses and with escapes.
func pageLintHasUseStrict(statements []*jsparser.Node) bool {
	for _, statement := range statements {
		if statement.Kind != jsparser.KindDirective && statement.Kind != jsparser.KindExpressionStatement ||
			!pageLintIsString(statement.Expression()) {
			return false
		}
		if statement.Expression().Value == "use strict" {
			return true
		}
	}
	return false
}

// pageLintHoist is DeclareHoistedNames: it declares the vars and functions that belong to one function.
// always tells whether the node surely runs.
func pageLintHoist(node *jsparser.Node, scope *pageLintScope, depth int, strict, atTop, always bool) {
	if depth > pageLintMaxDepth {
		return
	}
	isList := node.Kind == jsparser.KindProgram || pageLintIsBlock(node) || node.Kind == jsparser.KindSwitchCase
	afterReturn := false
	node.EachChild(func(child *jsparser.Node) bool {
		if afterReturn && child.Kind != jsparser.KindFunctionDeclaration {
			return true
		}
		if isList && child.Kind == jsparser.KindReturn {
			afterReturn = true
			return true
		}
		childAlways := pageLintAlwaysRuns(node, child, always)
		if !child.IsFunction() {
			if child.Kind == jsparser.KindVariableDeclaration && child.DeclarationKind == jsparser.DeclarationVar {
				pageLintDeclareVars(child, scope, depth, childAlways)
			}
			pageLintHoist(child, scope, depth+1, strict, false, childAlways)
		} else if child.Kind == jsparser.KindFunctionDeclaration && child.ID() != nil && (!strict || atTop) {
			// Strict code keeps a function of a block inside the block.
			scope.declare(child.ID().Name, childAlways)
		}
		return true
	})
}

func pageLintDeclareVars(declaration *jsparser.Node, scope *pageLintScope, depth int, always bool) {
	for _, declarator := range declaration.Declarations() {
		id, init := declarator.ID(), declarator.Init()
		// "var sdk;" does not take the value from a parameter of the factory.
		if init == nil && id.Kind == jsparser.KindIdentifier && scope.isFactoryParameter(id.Name) {
			continue
		}
		pageLintDeclare(id, scope, depth+1, always && init != nil)
	}
}

// pageLintAlwaysRuns is IsUnconditionalChild: whether a child runs each time its parent does. Of the branches
// only "if (true)" and "if (false)" are told apart.
func pageLintAlwaysRuns(parent, child *jsparser.Node, parentAlways bool) bool {
	if parent.IsFunction() && child == parent.Body() {
		return true
	}
	if !parentAlways {
		return false
	}
	if parent.Kind == jsparser.KindIf {
		test := parent.Test()
		if test.Kind != jsparser.KindLiteral || test.LiteralKind != jsparser.LiteralBoolean {
			return false
		}
		return child == parent.Consequent() && test.Value == "true" || child == parent.Alternate() && test.Value == "false"
	}
	return parent.Kind == jsparser.KindProgram || pageLintIsBlock(parent)
}

// pageLintDeclareBlock is DeclareBlockNames: it declares what belongs to one block. always tells whether the
// assignments among the statements surely run.
func pageLintDeclareBlock(statements []*jsparser.Node, scope *pageLintScope, depth int, always bool) {
	afterReturn := false
	for _, statement := range statements {
		if afterReturn && statement.Kind != jsparser.KindFunctionDeclaration {
			continue
		}
		switch statement.Kind {
		case jsparser.KindReturn:
			afterReturn = true
		case jsparser.KindVariableDeclaration:
			if statement.DeclarationKind < jsparser.DeclarationLet {
				continue
			}
			for _, declarator := range statement.Declarations() {
				pageLintDeclare(declarator.ID(), scope, depth+1, declarator.Init() != nil)
			}
		case jsparser.KindFunctionDeclaration, jsparser.KindClassDeclaration:
			if statement.ID() != nil {
				scope.declare(statement.ID().Name, true)
			}
		case jsparser.KindExpressionStatement:
			if name := pageLintAssignedName(statement.Expression()); name != "" && always {
				scope.markSet(name)
			}
		}
	}
}

// pageLintAssignedName returns the name in "name = value", or "".
func pageLintAssignedName(node *jsparser.Node) string {
	if node.Kind == jsparser.KindAssignment && node.Operator == "=" && node.Left().Kind == jsparser.KindIdentifier {
		return node.Left().Name
	}
	return ""
}

// pageLintDeclare is DeclareBindings: it declares the names of a target, which may be a pattern.
func pageLintDeclare(target *jsparser.Node, scope *pageLintScope, depth int, hasValue bool) {
	if target == nil || depth > pageLintMaxDepth {
		return
	}
	switch target.Kind {
	case jsparser.KindIdentifier:
		scope.declare(target.Name, hasValue)
	case jsparser.KindObjectPattern:
		for _, property := range target.Properties() {
			if pageLintIsProperty(property) {
				property = property.PropertyValue()
			}
			pageLintDeclare(property, scope, depth+1, hasValue)
		}
	case jsparser.KindArrayPattern:
		for _, element := range target.Elements() {
			pageLintDeclare(element, scope, depth+1, hasValue)
		}
	case jsparser.KindAssignmentPattern:
		pageLintDeclare(target.Left(), scope, depth+1, hasValue)
	case jsparser.KindRest:
		pageLintDeclare(target.Argument(), scope, depth+1, hasValue)
	}
}

// openFunction is OpenFunctionScope. A factory sees the globals and not the rest of the script, because a
// save may drop what stands outside define(). Its parameters get a scope of their own, which a save keeps.
func (s *pageLintSectionScan) openFunction(function *jsparser.Node, scope *pageLintScope, depth int, strict bool) *pageLintScope {
	opened := &pageLintScope{parent: scope, isFunction: true}
	parameters := opened
	if s.factories[function] {
		parameters = &pageLintScope{parent: s.global}
		opened.parent, opened.isRemoved = parameters, true
	}
	if function.ID() != nil {
		opened.declare(function.ID().Name, true)
	}
	for _, parameter := range function.Params() {
		pageLintDeclare(parameter, parameters, depth+1, true)
	}
	pageLintHoist(function.Body(), opened, depth+1, strict, true, true)
	opened.assignedInside = map[string]bool{}
	pageLintCollectAssigned(function.Body(), opened.assignedInside, depth+1, false)
	return opened
}

// pageLintCollectAssigned is CollectNestedFunctionAssignments: the names assigned in functions inside a body.
// clio takes them as set without asking whether the function is ever called.
func pageLintCollectAssigned(node *jsparser.Node, names map[string]bool, depth int, inside bool) {
	if depth > pageLintMaxDepth {
		return
	}
	if inside {
		if name := pageLintAssignedName(node); name != "" {
			names[name] = true
		}
	}
	node.EachChild(func(child *jsparser.Node) bool {
		pageLintCollectAssigned(child, names, depth+1, inside || child.IsFunction())
		return true
	})
}

// openScope returns the scope the children of a node see.
func (s *pageLintSectionScan) openScope(node *jsparser.Node, scope *pageLintScope, depth int, strict, always bool) *pageLintScope {
	var loopHead *jsparser.Node
	switch node.Kind {
	case jsparser.KindFunctionDeclaration, jsparser.KindFunctionExpression, jsparser.KindArrowFunction:
		return s.openFunction(node, scope, depth, strict)
	case jsparser.KindBlock, jsparser.KindStaticBlock:
		opened := &pageLintScope{parent: scope, isRemoved: scope.isRemoved}
		pageLintDeclareBlock(node.Statements(), opened, depth+1, always)
		for name := range scope.assignedInside {
			opened.markSet(name)
		}
		return opened
	case jsparser.KindSwitch:
		opened := &pageLintScope{parent: scope}
		for _, switchCase := range node.Cases() {
			pageLintDeclareBlock(switchCase.Statements(), opened, depth+1, false)
		}
		return opened
	case jsparser.KindCatchClause:
		opened := &pageLintScope{parent: scope}
		pageLintDeclare(node.Param(), opened, depth+1, true)
		return opened
	case jsparser.KindClassExpression:
		if node.ID() == nil {
			return scope
		}
		opened := &pageLintScope{parent: scope}
		opened.declare(node.ID().Name, true)
		return opened
	case jsparser.KindFor:
		loopHead = node.Init()
	case jsparser.KindForIn, jsparser.KindForOf:
		loopHead = node.Left()
	}
	if loopHead == nil || loopHead.Kind != jsparser.KindVariableDeclaration {
		return scope
	}
	opened := &pageLintScope{parent: scope}
	for _, declarator := range loopHead.Declarations() {
		pageLintDeclare(declarator.ID(), opened, depth+1, true)
	}
	return opened
}

// pageLintWalk is where the search for calls stands.
type pageLintWalk struct {
	depth     int
	inSection bool
	strict    bool
	always    bool
}

func (s *pageLintSectionScan) walk(node *jsparser.Node, scope *pageLintScope, at pageLintWalk) {
	if at.depth > pageLintMaxDepth {
		return
	}
	strict := at.strict || node.IsFunction() && pageLintIsBlock(node.Body()) && pageLintHasUseStrict(node.Body().Statements())
	opened := s.openScope(node, scope, at.depth, strict, at.always)
	if at.inSection && node.Kind == jsparser.KindCall && node.Callee().Kind == jsparser.KindIdentifier {
		s.report(opened.resolve(node.Callee().Name), node.Callee())
	}
	inner := pageLintWalk{depth: at.depth + 1, inSection: at.inSection || s.sections[node], strict: strict}
	node.EachChild(func(child *jsparser.Node) bool {
		inner.always = pageLintAlwaysRuns(node, child, at.always)
		s.walk(child, opened, inner)
		return true
	})
}

func (s *pageLintSectionScan) report(binding pageLintBinding, callee *jsparser.Node) {
	name := callee.Name
	switch {
	case binding == pageLintUsable:
	case binding == pageLintRemoved:
		s.budget.add(pageLintUnsafeSectionCall, pageLintError, callee, func() string {
			return "Call to `" + name + "()` depends on a page factory declaration that Page Designer removes on save. " + pageLintSafeHelperAdvice
		})
	case s.mustReport(name):
		s.budget.add(pageLintUndefinedSectionCall, pageLintError, callee, func() string {
			return pageLintBadCallMessage(binding, name)
		})
	default:
		s.lastLine, s.lastColumn = pageLintPlace(callee)
	}
}

// mustReport takes the first call of each of the first 20 names. It counts the other calls and names.
func (s *pageLintSectionScan) mustReport(name string) bool {
	if s.reportedNames[name] {
		s.omittedCalls++
		return false
	}
	if len(s.reportedNames) < pageLintMaxUndefinedNames {
		s.reportedNames[name] = true
		return true
	}
	if len(s.omittedNames) < pageLintMaxOmittedNamesSet || s.omittedNames[name] {
		s.omittedNames[name] = true
	} else {
		s.omittedNamesCut = true
	}
	s.omittedCalls++
	return false
}

func pageLintBadCallMessage(binding pageLintBinding, name string) string {
	call := "Call to `" + name + "()` in a handlers/converters/validators section"
	if binding == pageLintUnset {
		return call + " resolves to a binding that is declared but not guaranteed to hold a value when the section runs " +
			"(declared without an initializer, initialized only inside a branch that may not run, or assigned only after the " +
			"factory's `return`). The call throws a TypeError at runtime. " + pageLintSafeHelperAdvice
	}
	if pageLintOtherGlobals[name] {
		return call + ": the runtime does supply `" + name + "`, but as a value rather than as a function callable without `new`, " +
			"so this call throws a TypeError. Read it as a property, or construct it with `new`."
	}
	return call + " references an identifier that is not declared in the enclosing scopes of this page body and is not a known " +
		"JavaScript, browser, AMD or Creatio global. A helper may have been deleted by a Page Designer save. " + pageLintSafeHelperAdvice
}

func (s *pageLintSectionScan) omittedSummary() string {
	names := ""
	if len(s.omittedNames) > 0 {
		if s.omittedNamesCut {
			names = "at least "
		}
		names += fmt.Sprintf("%d further undeclared name(s) past the first %d, and ", len(s.omittedNames), pageLintMaxUndefinedNames)
	}
	return fmt.Sprintf("%s%d further call site(s) of undeclared identifiers were omitted from this report; %d distinct name(s) "+
		"are listed above. Fix the listed ones and re-run validate-page to see the rest.", names, s.omittedCalls, len(s.reportedNames))
}
