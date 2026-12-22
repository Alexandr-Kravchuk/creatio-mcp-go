package creatio

import (
	"fmt"
	"slices"
)

const pageCheckModificationGuide = " See docs://mcp/guides/page-modification."

// pageCheckInertRule: beside a live operation of the element, the discarded one has no effect at runtime,
// because the differ applies whole groups in a fixed order. An operation of the rescuer group lifts the rule.
type pageCheckInertRule struct{ live, discarded, rescuer, message string }

const (
	pageCheckElementRemove  = "element remove"
	pageCheckPropertyRemove = "property remove"
	pageCheckMaxInert       = 12
)

// Of the rules that discard one group of an element only the first that fires is reported.
var pageCheckInertRules = []pageCheckInertRule{
	{pageCheckElementRemove, "move", "", "Component '%s' carries both an element 'remove' and a 'move' in the submitted body. " +
		"Before applying anything the differ filters the move list against the remove list and drops " +
		"every move whose name matches a remove — unconditionally, whether or not the remove itself " +
		"resolves. The component is deleted and the move never runs. Drop the remove if you meant to relocate the component."},
	{pageCheckElementRemove, "merge", "", "Component '%s' carries both a 'merge' and an element 'remove' in the submitted body. " +
		"Merges are applied first and removes second, so the merge patches the element and the remove " +
		"then deletes it: the merged values never reach runtime. Drop whichever of the two you did not intend."},
	{"set", "merge", "", "Component '%s' carries both a 'merge' and a 'set' in the submitted body. 'set' is applied " +
		"last and replaces the element wholesale with its own 'values', so the merge's values are " +
		"overwritten and never reach runtime. Fold the merge's values into the set's 'values'."},
	{"set", pageCheckPropertyRemove, "", "Component '%s' carries both a 'set' and a property 'remove' (one with a 'properties' " +
		"array) in the submitted body. Property removals are applied in the group before 'set', and " +
		"'set' then discards the element and rebuilds it from its own 'values' — so a stripped key " +
		"either comes back with the set or was never going to survive it. The property removal does " +
		"nothing at all. Drop it, or omit that key from the set's 'values'."},
	{pageCheckElementRemove, pageCheckPropertyRemove, "insert", "Component '%s' carries both an element 'remove' and a property 'remove' (one with a " +
		"'properties' array) in the submitted body. Element removals are applied in the group before " +
		"property removals, so by the time the property removal runs the element is gone and it does " +
		"nothing. Drop the property removal, or drop the element removal if you only meant to strip properties."},
	{"insert", "merge", "", "Component '%s' carries both an 'insert' and a 'merge' in the submitted body. The differ " +
		"applies whole operation groups in a fixed order — merges run BEFORE inserts, never in array " +
		"order — so the merge resolves against a base that does not contain the component yet and is " +
		"silently dropped. Fold the merge's values into the insert's own 'values', or use 'set', which " +
		"is applied after inserts. If a parent schema inserts this name too, the merge patches " +
		"the parent's element and this body's insert then adds a second component with the same name."},
	{"insert", "move", "", "Component '%s' carries both an 'insert' and a 'move' in the submitted body. Moves are " +
		"resolved against the unmodified base before any insert runs, so a move aimed at a component " +
		"the same body inserts resolves to nothing and is discarded entirely — not even the relocation " +
		"survives. Set the insert's own 'parentName' and 'index' instead of adding a move. If a parent " +
		"schema inserts this name too, the move relocates the parent's element and this body's insert " +
		"then adds a second component with the same name."},
	{"insert", pageCheckElementRemove, "", "Component '%s' carries both an 'insert' and an element 'remove' in the submitted body. If " +
		"the component comes from a parent schema this is the replace-an-inherited-component idiom and " +
		"both operations apply — 'set' expresses it in one operation. If the component is instead " +
		"self-inserted, the remove does nothing at all: within a single body ALL removes are applied " +
		"before ANY insert, so the remove can never delete what this body inserts. Prefer 'set', or " +
		"drop whichever of the two is redundant."},
}

// pageCheckNamedOperations is an ordered map from an element to the operations a body applies to it.
type pageCheckNamedOperations struct {
	names  []string
	byName map[string][]string
}

func (o *pageCheckNamedOperations) add(name, operation string) {
	if o.byName == nil {
		o.byName = map[string][]string{}
	}
	if _, seen := o.byName[name]; !seen {
		o.names = append(o.names, name)
	}
	o.byName[name] = append(o.byName[name], operation)
}

// pageRuleInertOperations is PageInertOperationDetector.Detect: warnings about operations of one element that
// cancel each other within one body.
func pageRuleInertOperations(body string) []string {
	if pageCheckBlank(body) {
		return nil
	}
	operations, ok := pageCheckViewOperations(body, "SCHEMA_VIEW_CONFIG_DIFF", "SCHEMA_DIFF")
	if !ok {
		return nil
	}
	var warnings []string
	suppressed := 0
	groups := pageCheckInertGroups(operations)
	for _, name := range groups.names {
		var reported []string
		for _, rule := range pageCheckInertRules {
			if !rule.fires(groups.byName[name]) || slices.Contains(reported, rule.discarded) {
				continue
			}
			reported = append(reported, rule.discarded)
			if len(warnings) == pageCheckMaxInert {
				suppressed++
				continue
			}
			warnings = append(warnings, fmt.Sprintf(rule.message, name)+pageCheckModificationGuide)
		}
	}
	if suppressed > 0 {
		warnings = append(warnings, fmt.Sprintf("%d further inert-operation finding(s) in this body are not listed. Fix the ones above and re-run to see the rest.", suppressed)+pageCheckModificationGuide)
	}
	return warnings
}

func (r pageCheckInertRule) fires(groups []string) bool {
	return slices.Contains(groups, r.live) && slices.Contains(groups, r.discarded) && !slices.Contains(groups, r.rescuer)
}

func pageCheckInertGroups(operations []*jnode) pageCheckNamedOperations {
	var groups pageCheckNamedOperations
	for _, operation := range operations {
		if !operation.isObject() {
			continue
		}
		name, verb := pageCheckString(operation.get("name")), operation.get("operation")
		if name == nil || verb.isObject() || verb.isArray() || verb != nil && verb.kind == pageCheckConstructor {
			continue
		}
		group := pageCheckOr(pageCheckValue(verb))
		switch {
		case *name == "":
		case group == "remove" && operation.get("properties").isArray():
			groups.add(*name, pageCheckPropertyRemove)
		case group == "remove":
			groups.add(*name, pageCheckElementRemove)
		case slices.Contains([]string{"merge", "set", "insert", "move"}, group):
			groups.add(*name, group)
		}
	}
	return groups
}

// pageRuleInsertDowngrades is PageInsertDowngradeDetector.Detect: warnings about elements the page's own body
// used to insert and the new body only changes, moves or removes.
func pageRuleInsertDowngrades(priorBody, finalBody string) []string {
	if pageCheckBlank(priorBody) || pageCheckBlank(finalBody) {
		return nil
	}
	prior, ok := pageCheckOperationNames(priorBody)
	if !ok {
		return nil
	}
	final, ok := pageCheckOperationNames(finalBody)
	if !ok {
		return nil
	}
	var warnings []string
	for _, name := range prior.names {
		if !prior.has(name, "insert") || final.has(name, "insert") {
			continue
		}
		transform := ""
		switch {
		case final.has(name, "merge"):
			transform = "merge"
		case final.has(name, "move"):
			transform = "move"
		case final.has(name, "remove"):
			warnings = append(warnings, fmt.Sprintf("Component '%[1]s' is introduced by an 'insert' in this page's own body, but the submitted "+
				"body replaces that insert with a 'remove'. Unless a parent schema inserts the same name, the "+
				"remove targets no element: it is a dangling op that misleadingly implies '%[1]s' comes "+
				"from a parent schema. To drop a self-inserted component, omit its insert instead of adding a remove.", name)+pageCheckModificationGuide)
		}
		if transform != "" {
			warnings = append(warnings, fmt.Sprintf("Component '%[1]s' is introduced by an 'insert' in this page's own body, but the submitted "+
				"body changes it to a '%[2]s' with no insert kept. A '%[2]s' targets an element "+
				"that must already exist, so unless a parent schema inserts the same name the component is "+
				"orphaned and disappears at runtime. Edit the existing insert's values, or keep the insert, "+
				"instead of replacing it.", name, transform)+pageCheckModificationGuide)
		}
	}
	return warnings
}

func (o *pageCheckNamedOperations) has(name, operation string) bool {
	return slices.ContainsFunc(o.byName[name], func(entry string) bool { return pageCheckIsWord(entry, operation) })
}

func pageCheckOperationNames(body string) (names pageCheckNamedOperations, ok bool) {
	operations, ok := pageCheckViewOperations(body, "SCHEMA_VIEW_CONFIG_DIFF")
	for _, operation := range operations {
		if !operation.isObject() {
			continue
		}
		name, verb := pageCheckToString(operation.get("name")), pageCheckToString(operation.get("operation"))
		if !pageCheckEmptyText(name) && !pageCheckEmptyText(verb) {
			names.add(*name, *verb)
		}
	}
	return names, ok
}
