package creatio

// clio 8.1.0.142's JsonDiffApplier and JsonPathDiffApplier, which are ports of the Creatio client's
// JsonApplierService and JsonPathApplierService: the page checks run a submitted diff through them to find out
// what the runtime would reject or drop. The control flow follows the C# method by method, quirks included, so
// that the two can be compared. The merged configs of get-page are built with it too. View configs are merged by
// jsondiff.go, which does not know the merge failures, the unresolved-merge list and the messages the checks report.

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
)

// pageCheckMergeFailure is JsonDiffApplierMergeFailure: why a path merge threw.
type pageCheckMergeFailure int

const (
	pageCheckNotAMergeFailure pageCheckMergeFailure = iota
	pageCheckValuesMissing
	pageCheckTargetNotObject
	pageCheckTargetUnresolved
)

// pageCheckDiffFault is JsonDiffApplierException. Every other exception of the appliers is a
// pageRuleException panic, which only some of clio's callers catch.
type pageCheckDiffFault struct {
	message string
	failure pageCheckMergeFailure
}

func (e *pageCheckDiffFault) Error() string { return e.message }

func pageCheckReject(format string, args ...any) {
	panic(&pageCheckDiffFault{message: fmt.Sprintf(format, args...)})
}

const pageCheckNotContainer = `Item "%s" is not a container for other items`

func pageCheckNullReference() {
	panic(pageRuleException{"NullReferenceException", "Object reference not set to an instance of an object."})
}

func pageCheckNullArgument(name string) {
	panic(pageRuleException{"ArgumentNullException", fmt.Sprintf("Value cannot be null. (Parameter '%s')", name)})
}

// pageCheckReport collects the merges an apply skipped without an error; clio's options object carries it.
type pageCheckReport struct {
	unresolved   []*jnode // the merge's target does not exist
	arrayTargets []*jnode // the merge's target is an array, which loses the merged keys
}

type pageCheckItem struct {
	item         *jnode
	parentName   *string
	propertyName *string
	parentPath   []*string // nil when the item was not found by walking the tree
}

type pageCheckAlias struct {
	name                                 *string
	excludeProperties, excludeOperations []*string
}

// pageCheckDiffer keeps the aliases a chain of diffs declares, so one instance serves one chain.
type pageCheckDiffer struct {
	paths   bool // JsonPathDiffApplier: elements are keyed by _id and addressed by path
	source  *jnode
	wrapper *jnode
	found   map[string]*pageCheckItem
	aliases map[string]pageCheckAlias
	report  *pageCheckReport
}

// apply returns the source with the operations applied, both left untouched.
func (d *pageCheckDiffer) apply(source, operations *jnode, report *pageCheckReport) (result *jnode, err error) {
	d.source, d.wrapper, d.report, d.found = pageCheckClone(source), newObject(), report, map[string]*pageCheckItem{}
	if d.source != nil {
		d.wrapper.set("items", d.source)
	}
	if pageCheckEmptyToken(source) {
		d.aliases = nil
	}
	defer func() {
		d.source, d.wrapper, d.report, d.found = nil, nil, nil, nil
		if fault := recover(); fault != nil {
			typed, ok := fault.(*pageCheckDiffFault)
			if !ok {
				panic(fault)
			}
			result, err = nil, typed
		}
	}()
	d.applyOperations(pageCheckClone(operations))
	return d.source, nil
}

func (d *pageCheckDiffer) aliasName() string {
	if d.paths {
		return "_id"
	}
	return "name"
}

// pageCheckEmptyToken is IsEmpty for a token: missing, null, "" or [].
func pageCheckEmptyToken(node *jnode) bool {
	return pageCheckIsNull(node) || node.kind == jkString && node.text == "" || node.kind == jkArray && len(node.items) == 0
}

// pageCheckFalsy is JavaScript's !value for a token.
func pageCheckFalsy(node *jnode) bool {
	if pageCheckIsNull(node) {
		return true
	}
	switch node.kind {
	case jkString:
		return node.text == ""
	case jkBool:
		return !node.flag
	case jkInteger, jkFloat:
		return pageCheckFloat(node) == 0
	}
	return false
}

func pageCheckIsItem(node *jnode) bool {
	return node.isObject() && !pageCheckEmptyToken(node.get("name"))
}

// pageCheckStep is what IterateChildItems hands to its iterator.
type pageCheckStep struct {
	item, parent *jnode
	propertyName string
	parentPath   []*string
	childResult  bool
}

func (d *pageCheckDiffer) iterate(config *jnode, iterator func(step pageCheckStep) bool) bool {
	if d.paths {
		return pageCheckWalkPaths(config, iterator, nil)
	}
	return pageCheckWalkItems(config, iterator)
}

// pageCheckWalkItems visits the named elements below a node, children first, until the iterator says stop. A
// property whose first value has no name holds no elements.
func pageCheckWalkItems(config *jnode, iterator func(step pageCheckStep) bool) bool {
	if !config.isObject() {
		return true
	}
	for _, key := range slices.Clone(config.keys) {
		for _, child := range pageCheckChildren(config.props[key]) {
			if !pageCheckIsItem(pageCheckChildren(config.props[key])[0]) {
				break
			}
			deeper := pageCheckWalkItems(child, iterator)
			if !iterator(pageCheckStep{item: pageCheckObject(child), parent: config, propertyName: key, childResult: deeper}) || !deeper {
				return false
			}
		}
	}
	return true
}

func pageCheckChildren(node *jnode) []*jnode {
	switch {
	case node.isArray():
		return node.items
	case node.isObject():
		return []*jnode{node}
	}
	return nil
}

func pageCheckObject(node *jnode) *jnode {
	if node.isObject() {
		return node
	}
	return nil
}

// pageCheckWalkPaths visits every object and array item, with the path that leads to it.
func pageCheckWalkPaths(config *jnode, iterator func(step pageCheckStep) bool, path []*string) bool {
	if !config.isObject() {
		return true
	}
	for _, key := range slices.Clone(config.keys) {
		property := config.props[key]
		for index, child := range pageCheckChildren(property) {
			childPath := append(slices.Clone(path), &key)
			if property.isArray() {
				position := strconv.Itoa(index)
				childPath = append(childPath, &position)
			}
			deeper := pageCheckWalkPaths(child, iterator, childPath)
			step := pageCheckStep{item: pageCheckObject(child), parent: config, propertyName: key, parentPath: childPath, childResult: deeper}
			if !iterator(step) || !deeper {
				return false
			}
		}
	}
	return true
}

func (d *pageCheckDiffer) itemName(item *jnode) *string { return pageCheckField(item, d.aliasName()) }

// find is FindItemInfoInSourceObject: the element of that name or of the name an alias stands for. Elements
// seen on the way back up from a found one are remembered, as clio remembers them.
func (d *pageCheckDiffer) find(name *string) *pageCheckItem {
	if pageCheckEmptyText(name) {
		return nil
	}
	if cached, ok := d.found[*name]; ok {
		return cached
	}
	var aliased string
	if alias, ok := d.aliases[*name]; ok {
		aliased = pageCheckOr(alias.name)
	}
	root := d.wrapper
	if d.paths {
		root = d.source
	}
	var result *pageCheckItem
	d.iterate(root, func(step pageCheckStep) bool {
		itemName := d.itemName(step.item)
		match := pageCheckIs(itemName, *name) || aliased != "" && pageCheckIs(itemName, aliased)
		if !step.childResult || match {
			current := &pageCheckItem{item: step.item, parentName: d.itemName(step.parent), propertyName: &step.propertyName, parentPath: step.parentPath}
			if itemName != nil {
				d.found[*itemName] = current
			}
			if match {
				result = current
			}
		}
		return !match
	})
	return result
}

func (d *pageCheckDiffer) forget(item *jnode) {
	d.iterate(item, func(step pageCheckStep) bool {
		if name := d.itemName(step.item); name != nil {
			delete(d.found, *name)
		}
		return true
	})
	if name := pageCheckValue(pageCheckIndex(item, &[]string{d.aliasName()}[0])); name != nil {
		delete(d.found, *name)
	}
}

// pageCheckIndex is JToken's indexer with a string key, exceptions included.
func pageCheckIndex(node *jnode, key *string) *jnode {
	switch {
	case node == nil:
		pageCheckNullReference()
	case node.isObject() || node.isArray():
		if key == nil {
			pageCheckNullArgument("key")
		}
		if node.isArray() {
			panic(pageRuleException{"ArgumentException", fmt.Sprintf(`Accessed JArray values with invalid key value: "%s". Int32 array index expected.`, *key)})
		}
	default:
		panic(pageRuleException{"InvalidOperationException", "Cannot access child value on Newtonsoft.Json.Linq.JValue."})
	}
	return node.get(*key)
}

// pageCheckCastObject is the (JObject) cast; a missing value passes it.
func pageCheckCastObject(node *jnode) *jnode {
	if node == nil || node.isObject() {
		return node
	}
	name := pageCheckTypeName(node)
	if name == "" {
		name = "JValue"
	}
	pageCheckCastFault(fmt.Sprintf("Unable to cast object of type 'Newtonsoft.Json.Linq.%s' to type 'Newtonsoft.Json.Linq.JObject'.", name))
	return nil
}

// applyOperations runs the groups in the differ's fixed order: merges, then removes, moves and inserts
// together, then property removals, then sets.
func (d *pageCheckDiffer) applyOperations(operations *jnode) {
	groups := map[string][]*jnode{}
	var propertyRemovals []*jnode
	for _, operation := range pageCheckOperations(operations) {
		d.check(operation)
		kind := pageCheckOr(pageCheckField(operation, "operation"))
		if kind == "remove" && operation.get("properties").isArray() {
			propertyRemovals = append(propertyRemovals, operation)
		} else if !d.excludesOperation(pageCheckField(operation, "name"), kind) {
			groups[kind] = append(groups[kind], operation)
		}
	}
	for _, operation := range groups["merge"] {
		if !d.merge(operation) && d.report != nil {
			d.report.unresolved = append(d.report.unresolved, operation)
		}
	}
	d.changePositions(groups["remove"], groups["insert"], groups["move"], math.MaxInt)
	for _, operation := range propertyRemovals {
		d.remove(operation)
	}
	for _, operation := range groups["set"] {
		d.set(operation)
	}
}

func pageCheckOperations(operations *jnode) []*jnode {
	var objects []*jnode
	if operations.isArray() {
		for _, operation := range operations.items {
			if operation.isObject() {
				objects = append(objects, operation)
			}
		}
	}
	return objects
}

var pageCheckRequired = map[string][]string{"set": {"name", "values"}, "merge": {"name", "values"}, "move": {"name"}, "remove": {"name"}}

func (d *pageCheckDiffer) check(operation *jnode) {
	name, parentName := pageCheckField(operation, "name"), pageCheckField(operation, "parentName")
	if !pageCheckEmptyText(name) && pageCheckSame(name, parentName) {
		pageCheckRejectLoop(*name)
	}
	pageCheckRequire(operation, []string{"operation"})
	if !d.paths {
		pageCheckRequire(operation, pageCheckRequired[pageCheckOr(pageCheckField(operation, "operation"))])
	}
}

func pageCheckRequire(operation *jnode, parameters []string) {
	for _, parameter := range parameters {
		if pageCheckFalsy(operation.get(parameter)) {
			pageCheckReject(`Required parameter "%s" not found in object`, parameter)
		}
	}
}

func pageCheckRejectLoop(name string) {
	pageCheckReject(`Cyclic dependency exists for object "%s". The parentName parameter cannot be equal to name`, name)
}

// changePositions takes removed and moved elements out, deepest first, then inserts new and moved ones,
// shallowest first. Inserts without a parent are retried as moves while each pass places at least one.
func (d *pageCheckDiffer) changePositions(removes, inserts, moves []*jnode, previouslyFailed int) {
	for _, remove := range removes {
		name := pageCheckField(remove, "name")
		moves = slices.DeleteFunc(slices.Clone(moves), func(move *jnode) bool { return pageCheckSame(name, pageCheckField(move, "name")) })
	}
	var detach []*jnode
	for _, operation := range append(slices.Clone(removes), moves...) {
		if remove := d.moveToRemove(operation); remove != nil {
			detach = append(detach, remove)
		}
	}
	detach = d.byPath(detach, false)
	byName := map[string][]*jnode{}
	for _, move := range moves {
		name := pageCheckOr(pageCheckField(move, "name"))
		byName[name] = append(byName[name], move)
	}
	placements := slices.Clone(inserts)
	for _, operation := range detach {
		for _, move := range byName[pageCheckOr(pageCheckField(operation, "name"))] {
			if insert := d.moveToInsert(move); insert != nil {
				placements = append(placements, insert)
			}
		}
		d.remove(operation)
	}
	var failed []*jnode
	for _, insert := range d.byPath(placements, true) {
		if !d.insert(insert) {
			failed = append(failed, insert)
		}
	}
	d.retryInserts(failed, previouslyFailed)
}

// retryInserts drops the inserts whose parent is still missing. The index does not step back after a removal,
// so the entry behind a dropped one is not examined in this pass.
func (d *pageCheckDiffer) retryInserts(failed []*jnode, previouslyFailed int) {
	for index := 0; index < len(failed); index++ {
		failed[index].set("operation", newString("move"))
		if d.find(pageCheckField(failed[index], "parentName")) == nil {
			failed = slices.Delete(failed, index, index+1)
		}
	}
	if len(failed) > 0 && len(failed) < previouslyFailed {
		d.changePositions(nil, nil, failed, len(failed))
	}
}

func (d *pageCheckDiffer) moveToRemove(operation *jnode) *jnode {
	name := pageCheckField(operation, "name")
	item := d.find(name)
	if item == nil {
		return nil
	}
	return toJNode(orderedFields{{"parentName", item.parentName}, {"propertyName", item.propertyName},
		{"index", item.propertyName}, {"operation", "remove"}, {"name", name}})
}

func (d *pageCheckDiffer) moveToInsert(operation *jnode) *jnode {
	item := d.find(pageCheckField(operation, "name"))
	if item == nil {
		return nil
	}
	insert := toJNode(orderedFields{{"values", pageCheckClone(item.item)}, {"operation", ""}})
	insert.get("values").remove(d.aliasName())
	for _, key := range operation.keys {
		insert.set(key, pageCheckClone(operation.props[key]))
	}
	insert.set("operation", newString("insert"))
	return insert
}

type pageCheckPlace struct{ parentName, propertyName string }

// byPath orders operations by the length of the path of parents the operations themselves form, and by index
// within one path.
func (d *pageCheckDiffer) byPath(operations []*jnode, ascending bool) []*jnode {
	places := map[string]pageCheckPlace{}
	for _, operation := range operations {
		if name := pageCheckField(operation, "name"); name != nil {
			place := pageCheckPlace{"_", "_"}
			if parent := pageCheckField(operation, "parentName"); !pageCheckEmptyText(parent) {
				place.parentName = *parent
			}
			if property := pageCheckField(operation, "propertyName"); !pageCheckEmptyText(property) {
				place.propertyName = *property
			}
			places[*name] = place
		}
	}
	groups := map[string][]*jnode{}
	var paths []string
	for _, operation := range operations {
		path := pageCheckPlacePath(pageCheckField(operation, "name"), places)
		if _, ok := groups[path]; !ok {
			paths = append(paths, path)
		}
		groups[path] = append(groups[path], operation)
	}
	slices.SortStableFunc(paths, func(left, right string) int {
		order := cmp.Compare(toFileUTF16Len(left), toFileUTF16Len(right))
		if !ascending {
			return -order
		}
		return order
	})
	var ordered []*jnode
	for _, path := range paths {
		group := groups[path]
		slices.SortStableFunc(group, func(left, right *jnode) int { return pageCheckCompareIndex(left.get("index"), right.get("index")) })
		if !ascending {
			slices.Reverse(group)
		}
		ordered = append(ordered, group...)
	}
	return ordered
}

func pageCheckPlacePath(name *string, places map[string]pageCheckPlace) string {
	path, visited := "", map[string]bool{}
	for name != nil {
		if visited[*name] {
			pageCheckRejectLoop(*name)
		}
		visited[*name] = true
		place, ok := places[*name]
		if !ok {
			break
		}
		path = place.parentName + "=" + place.propertyName + "==" + path
		name = &place.parentName
	}
	return path
}

// pageCheckCompareIndex puts a missing index last, compares two numbers as numbers and anything else as text.
func pageCheckCompareIndex(left, right *jnode) int {
	switch leftEmpty, rightEmpty := pageCheckEmptyToken(left), pageCheckEmptyToken(right); {
	case leftEmpty && rightEmpty:
		return 0
	case leftEmpty:
		return 1
	case rightEmpty:
		return -1
	}
	number := func(node *jnode) bool { return node.kind == jkInteger || node.kind == jkFloat }
	if number(left) && number(right) {
		if left.kind == jkInteger && left.flag || right.kind == jkInteger && right.flag {
			panic(pageRuleException{"InvalidOperationException", "Failed to compare two elements in the array."})
		}
		return cmp.Compare(pageCheckFloat(left), pageCheckFloat(right))
	}
	return pageCheckOrdinal(*pageCheckToString(left), *pageCheckToString(right))
}

// saveAlias remembers the element's alias; an alias that is not an object fails the cast.
func (d *pageCheckDiffer) saveAlias(config *jnode) {
	if pageCheckEmptyToken(config.get("alias")) {
		return
	}
	alias := pageCheckCastObject(config.get("alias"))
	name := pageCheckField(alias, "name")
	list := func(key string) []*string {
		var texts []*string
		if entries := alias.get(key); entries.isArray() {
			for _, entry := range entries.items {
				texts = append(texts, pageCheckValue(entry))
			}
		}
		return texts
	}
	saved := pageCheckAlias{pageCheckField(config, "name"), list("excludeProperties"), list("excludeOperations")}
	if name == nil {
		pageCheckNullArgument("key")
	}
	if d.aliases == nil {
		d.aliases = map[string]pageCheckAlias{}
	}
	d.aliases[*name] = saved
}

func pageCheckHas(texts []*string, text string) bool {
	return slices.ContainsFunc(texts, func(entry *string) bool { return pageCheckIs(entry, text) })
}

func (d *pageCheckDiffer) alias(name *string) pageCheckAlias {
	if name == nil {
		return pageCheckAlias{}
	}
	return d.aliases[*name]
}

func (d *pageCheckDiffer) excludesOperation(name *string, operation string) bool {
	return pageCheckHas(d.alias(name).excludeOperations, operation)
}

// mergedKeys are the keys of the values the element's alias does not exclude.
func (d *pageCheckDiffer) mergedKeys(name *string, values *jnode) []string {
	excluded := d.alias(name).excludeProperties
	return slices.DeleteFunc(slices.Clone(values.keys), func(key string) bool { return pageCheckHas(excluded, key) })
}

// pageCheckSegments are the texts of a path's entries.
func pageCheckSegments(path *jnode) []*string {
	segments := make([]*string, 0, len(path.items))
	for _, segment := range path.items {
		segments = append(segments, pageCheckValue(segment))
	}
	return segments
}

// pageCheckAt is GetByPath: nil when a step does not exist, and for an empty path.
func pageCheckAt(root *jnode, path []*string) *jnode {
	if len(path) == 0 {
		return nil
	}
	for _, segment := range path {
		if !root.isObject() && !root.isArray() {
			return nil
		}
		if segment == nil {
			pageCheckNullReference()
		}
		if root.isObject() {
			root = root.get(*segment)
			continue
		}
		index, invalid := pageCheckParseInt(*segment)
		if invalid || index < 0 || index >= int64(len(root.items)) {
			return nil
		}
		root = root.items[index]
	}
	return root
}

// findByPath resolves a path from the root, or else from the element its first segment names.
func (d *pageCheckDiffer) findByPath(segments []*string, found *jnode) *pageCheckItem {
	if !pageCheckFalsy(found) {
		return &pageCheckItem{item: found}
	}
	if len(segments) == 0 {
		return nil
	}
	item := d.find(segments[0])
	if item != nil && item.item != nil && len(segments) > 1 {
		return &pageCheckItem{item: pageCheckAt(item.item, segments[1:])}
	}
	return item
}

func (d *pageCheckDiffer) findInsertParent(config *jnode) *pageCheckItem {
	item := d.find(pageCheckField(config, "parentName"))
	path := config.get("path")
	if !d.paths || !path.isArray() {
		return item
	}
	segments := pageCheckSegments(path)
	if item != nil && item.item != nil {
		return &pageCheckItem{item: pageCheckAt(item.item, segments)}
	}
	return d.findByPath(segments, pageCheckAt(d.source, segments))
}

func (d *pageCheckDiffer) findTarget(config *jnode) *pageCheckItem {
	item := d.find(pageCheckField(config, "name"))
	path := config.get("path")
	if !d.paths || item != nil && item.item != nil || !path.isArray() {
		return item
	}
	segments := pageCheckSegments(path)
	if len(segments) == 0 {
		return d.findByPath(segments, d.source)
	}
	return d.findByPath(segments, pageCheckAt(d.source, segments))
}

// insert reports whether the parent exists; an element without one lands at the root for the time being.
func (d *pageCheckDiffer) insert(config *jnode) bool {
	parentName, name := pageCheckField(config, "parentName"), pageCheckField(config, "name")
	if nameTo := pageCheckField(config, "nameTo"); !pageCheckEmptyText(nameTo) {
		parentName = nameTo
	}
	holder := d.findInsertParent(config)
	parentExists := holder != nil || pageCheckEmptyText(pageCheckField(config, "parentName"))
	item := newObject()
	if values := config.get("values"); values != nil && values.kind != jkNull {
		item = pageCheckClone(values)
	}
	d.saveAlias(config)
	parent := d.source
	if holder != nil {
		parent = holder.item
		if !d.paths {
			parent = holder.item.get(pageCheckOr(pageCheckField(config, "propertyName")))
		}
	}
	if !pageCheckEmptyText(name) && item.isObject() {
		item.set(d.aliasName(), newString(*name))
	}
	switch {
	case parent.isArray():
		length := len(parent.items)
		index := length
		if position := config.get("index"); !pageCheckEmptyToken(position) {
			index = pageCheckInt(position)
		}
		if index < 0 {
			index = max(length+index, 0)
		}
		parent.insertAt(min(index, length), item)
	case parent.isObject() && holder != nil:
		property := pageCheckField(config, "propertyName")
		pageCheckIndex(holder.item, property)
		holder.item.set(*property, item)
	default:
		pageCheckReject(pageCheckNotContainer, pageCheckOr(parentName))
	}
	return parentExists
}

// set replaces an element in place: it is removed and inserted again with the operation's values.
func (d *pageCheckDiffer) set(config *jnode) {
	parentName := pageCheckField(config, "parentName")
	if nameTo := pageCheckField(config, "nameTo"); !pageCheckEmptyText(nameTo) {
		parentName = nameTo
	}
	if removed := d.remove(config); removed != nil {
		config.set("index", removed.get("index"))
		config.set("nameTo", toJNode(parentName))
		config.set("parentName", toJNode(parentName))
		config.set("propertyName", removed.get("propertyName"))
	}
	d.insert(config)
}

func (d *pageCheckDiffer) merge(config *jnode) bool {
	target := d.findTarget(config)
	if target == nil {
		return false
	}
	if d.paths {
		d.mergeAtPath(target.item, config)
		return true
	}
	values := config.get("values")
	if !values.isObject() {
		return true
	}
	for _, key := range target.item.keys {
		// A slot of elements is not a value a merge may replace: the runtime drops it with a warning.
		first := target.item.props[key]
		if first.isArray() {
			first = nil
			if items := target.item.props[key].items; len(items) > 0 {
				first = items[0]
			}
		}
		if pageCheckIsItem(first) {
			values.remove(key)
		}
	}
	for _, key := range d.mergedKeys(pageCheckField(config, "name"), values) {
		target.item.set(key, pageCheckClone(values.props[key]))
	}
	return true
}

func (d *pageCheckDiffer) mergeAtPath(target, config *jnode) {
	fail := func(failure pageCheckMergeFailure, format string) {
		text := pageCheckOr(pageCheckMergeTarget(config))
		panic(&pageCheckDiffFault{fmt.Sprintf(format, text), failure})
	}
	configValues := config.get("values")
	if pageCheckIsNull(configValues) {
		fail(pageCheckValuesMissing, `Merge into "%s" has no "values": cannot convert undefined or null to object`)
	}
	keyed := pageCheckKeyedValues(configValues)
	values := newObject()
	for _, key := range d.mergedKeys(pageCheckField(config, "name"), keyed) {
		values.set(key, pageCheckClone(keyed.props[key]))
	}
	const notObject = `Merge into "%s" cannot set properties: the value at that path is not an object`
	switch {
	case target.isObject():
		// Every member is written back as a copy, the untouched ones too, so an element found earlier in this
		// apply is no longer the one in the tree.
		merged := pageCheckDeepMerge(target, values)
		for _, key := range merged.keys {
			target.set(key, merged.props[key])
		}
	case target.isArray():
		if len(values.keys) > 0 && d.report != nil {
			d.report.arrayTargets = append(d.report.arrayTargets, config)
		}
	case pageCheckIsNull(target):
		fail(pageCheckTargetUnresolved, `Merge into "%s" cannot read its target: the path after the element matched by its first segment does not resolve`)
	case target.kind == jkString && target.text != "", target.kind == pageCheckDate, len(values.keys) > 0:
		fail(pageCheckTargetNotObject, notObject)
	}
}

// pageCheckMergeTarget is how messages name a merge: its path, or its name when it has none.
func pageCheckMergeTarget(config *jnode) *string {
	if path := config.get("path"); path.isArray() {
		text := pageCheckText(path)
		return &text
	}
	return pageCheckField(config, "name")
}

// pageCheckKeyedValues is Object.keys over a value: an object as it is, an array or a string by index, and
// nothing for a number or a boolean.
func pageCheckKeyedValues(values *jnode) *jnode {
	if values.isObject() {
		return values
	}
	keyed := newObject()
	if values.isArray() {
		for index, item := range values.items {
			keyed.set(strconv.Itoa(index), pageCheckClone(item))
		}
	}
	if values.kind == jkString {
		for index := range toFileUTF16Len(values.text) {
			keyed.set(strconv.Itoa(index), newString(pageCheckUnit(values.text, index)))
		}
	}
	return keyed
}

// pageCheckDeepMerge merges objects key by key and replaces everything else, arrays included.
func pageCheckDeepMerge(target, incoming *jnode) *jnode {
	if !target.isObject() || !incoming.isObject() {
		return pageCheckClone(incoming)
	}
	merged := pageCheckClone(target)
	for _, key := range incoming.keys {
		merged.set(key, pageCheckDeepMerge(merged.get(key), incoming.props[key]))
	}
	return merged
}

func (d *pageCheckDiffer) findRemovalParent(target *pageCheckItem) *pageCheckItem {
	parent := d.find(target.parentName)
	if !d.paths || parent != nil || target.parentPath == nil {
		return parent
	}
	path := target.parentPath[:max(len(target.parentPath)-2, 0)]
	if len(path) == 0 {
		return nil
	}
	return &pageCheckItem{item: pageCheckAt(d.source, path)}
}

// remove takes the element, or only its listed properties, out of the tree. The result is nil when there is no
// such element.
func (d *pageCheckDiffer) remove(config *jnode) *jnode {
	target := d.findTarget(config)
	if target == nil {
		return nil
	}
	if properties := config.get("properties"); properties.isArray() {
		item := pageCheckCastObject(target.item)
		for _, property := range properties.items {
			name := pageCheckValue(property)
			if item == nil {
				pageCheckNullReference()
			}
			if name != nil {
				item.remove(*name)
			}
		}
		return newObject()
	}
	parent := d.findRemovalParent(target)
	items := d.source
	if parent != nil {
		items = pageCheckIndex(parent.item, target.propertyName)
	}
	index := 0
	if items.isArray() {
		if index = slices.Index(items.items, target.item); index >= 0 {
			items.removeAt(index)
		}
	} else {
		if parent == nil {
			pageCheckNullReference()
		}
		pageCheckCastObject(parent.item).remove(pageCheckOr(target.propertyName))
	}
	d.forget(target.item)
	return toJNode(orderedFields{{"index", index}, {"propertyName", target.propertyName}})
}
