package creatio

import (
	"slices"
	"strconv"
	"strings"
)

// The rules about the single operations of a mobile viewConfigDiff. The Creatio differ applies operations
// without complaint that then render nothing; these rules say so before the save.

// pageRuleMobileEntries is ScanMobileViewConfigDiffEntries: inspect sees every entry with its index; entries
// that are no objects are left out, as each of clio's inspectors leaves them.
func pageRuleMobileEntries(body string, inspect func(entry *jdocElement, index int, result *pageRuleResult)) (result pageRuleResult) {
	viewConfig := pageRuleMobileMember(body, "viewConfigDiff")
	if !viewConfig.isArray() {
		return result
	}
	for index, entry := range viewConfig.items {
		if entry.isObject() {
			inspect(entry, index, &result)
		}
	}
	return result
}

func pageRuleEntryLabel(entry *jdocElement, index int) string {
	if name, ok := pageRuleString(entry, "name"); ok {
		return "viewConfigDiff entry '" + pageRuleSanitize(name) + "'"
	}
	return "viewConfigDiff entry at index " + strconv.Itoa(index)
}

func pageRuleMobileViewConfigDiffStructure(body string) pageRuleResult {
	return pageRuleMobileEntries(body, func(entry *jdocElement, index int, result *pageRuleResult) {
		missing := []string{}
		for _, name := range []string{"operation", "name"} {
			if _, ok := entry.property(name); !ok {
				missing = append(missing, name)
			}
		}
		if len(missing) == 0 {
			return
		}
		noun := "property"
		if len(missing) > 1 {
			noun = "properties"
		}
		result.fail("viewConfigDiff entry at index " + strconv.Itoa(index) + " is missing required " + noun + ": " + strings.Join(missing, ", ") + ".")
	})
}

// pageRuleMobileComponentTypes warns about types the mobile catalog does not have. Without a catalog there is
// nothing to compare with; without a web catalog an unknown type stays unreported.
func pageRuleMobileComponentTypes(body string, allowed, webOnly []string) pageRuleResult {
	if len(allowed) == 0 {
		return pageRuleResult{}
	}
	mobile, web := newPageRuleSet(true, allowed...), newPageRuleSet(true, webOnly...)
	return pageRuleMobileEntries(body, func(entry *jdocElement, _ int, result *pageRuleResult) {
		componentType, ok := pageRuleMobileEntryType(entry)
		switch {
		case !ok || mobile.has(componentType):
		case web.has(componentType):
			result.warn("Component type '" + componentType + "' exists in the web registry but not in the mobile registry. " +
				"Do NOT use web-only or unknown components on a mobile page without explicit approval from the user. " +
				"If this is a custom mobile component with the same type name, ignore this warning; " +
				"otherwise use get-component-info to find a supported mobile alternative.")
		case web.len() > 0:
			result.warn("Component type '" + componentType + "' is in NEITHER the mobile nor the web registry. " +
				"If it is a custom mobile component registered in your package, ignore this warning; " +
				"otherwise it is a misspelled or invented type and will not render — " +
				"use get-component-info with schema-type \"mobile\" to find the supported type.")
		}
	})
}

// ------------------------------------------------------------------------------------------- type placement

// pageRuleMobileInsertTypePlacement: the differ builds an element from "values" alone, so a type beside it is
// lost. It also compares operation names with regard to case.
func pageRuleMobileInsertTypePlacement(body string) pageRuleResult {
	return pageRuleMobileEntries(body, func(entry *jdocElement, index int, result *pageRuleResult) {
		operation, _ := pageRuleString(entry, "operation")
		subject := pageRuleEntryLabel(entry, index)
		if operation != "insert" && operation != "set" {
			known := slices.ContainsFunc([]string{"insert", "set", "merge"}, func(name string) bool { return pageRuleEqualFold(operation, name) })
			if operation != "merge" && known {
				result.warn(subject + " declares \"operation\": \"" + operation + "\". The Creatio differ dispatches operations case-sensitively, " +
					"so this entry is silently discarded and authors nothing. Use the exact lowercase form (\"" + strings.ToLower(operation) + "\").")
			}
			return
		}
		entryType, hasEntryType := pageRuleString(entry, "type")
		if values, ok := pageRuleTyped(entry, "values", jdocObject); ok {
			pageRuleCheckValuesType(subject, values, entryType, result)
		} else if operation == "insert" && hasEntryType {
			shown := pageRuleSanitize(entryType)
			result.fail(subject + " declares \"type\": \"" + shown + "\" on the operation object and carries no " +
				"\"values\" object. The Creatio differ builds the element from \"values\" only, so the type is discarded " +
				"and the element cannot render even though the write reports success. Move the component properties " +
				"into \"values\": { \"type\": \"" + shown + "\", ... }. If this entry came back " +
				"from get-page, the page already carries the defect — correct it in the body you send back.")
		}
	})
}

// pageRuleCheckValuesType is ReportValuesShapeTypePlacement; entryType is "" when the operation has none.
func pageRuleCheckValuesType(subject string, values *jdocElement, entryType string, result *pageRuleResult) {
	shown := pageRuleSanitize(entryType)
	valuesType, ok := pageRuleString(values, "type")
	switch {
	case ok:
		if entryType != "" && entryType != valuesType {
			shownValues := pageRuleSanitize(valuesType)
			result.warn(subject + " declares \"type\": \"" + shown + "\" on the operation object but " +
				"\"type\": \"" + shownValues + "\" inside \"values\". The Creatio differ applies the \"values\" " +
				"copy and discards the other, so the element renders as '" + shownValues + "'. Remove the operation-level " +
				"type so the intent is unambiguous.")
		}
	case entryType != "":
		result.fail(subject + " declares \"type\": \"" + shown + "\" on the operation object instead of inside " +
			"\"values\". The Creatio differ builds the element from \"values\" only, so the type is discarded and the " +
			"element cannot render even though the write reports success. Move it: " +
			"\"values\": { \"type\": \"" + shown + "\", ... }. If this entry came back from get-page, the " +
			"page already carries the defect — correct it in the body you send back.")
	case len(values.members) > 0:
		result.warn(subject + " declares no \"type\" inside \"values\", so the mobile runtime has no component to " +
			"render and the element stays invisible even though the write reports success. Add " +
			"\"type\" to \"values\" (use get-component-info schema-type=mobile to pick the component).")
	}
}

// pageRuleMobileSingleScaffoldRoot: the template owns the page's crt.Scaffold and a second one hides it.
func pageRuleMobileSingleScaffoldRoot(body string) pageRuleResult {
	return pageRuleMobileEntries(body, func(entry *jdocElement, index int, result *pageRuleResult) {
		operation, _ := pageRuleString(entry, "operation")
		if operation != "insert" && operation != "set" {
			return
		}
		componentType, _ := pageRuleMobileEntryType(entry)
		values, _ := entry.property("values")
		name, _ := pageRuleString(entry, "name")
		if componentType != "crt.Scaffold" && !pageRuleDeclaresScaffold(values) && !(operation == "insert" && name == "Scaffold") {
			return
		}
		result.fail("viewConfigDiff[" + strconv.Itoa(index) + "] authors a second 'crt.Scaffold'. The mobile template already " +
			"provides the Scaffold root and a page may not add another — it would shadow the native element. " +
			"Use operation 'merge' on 'Scaffold' to patch the template's own root instead.")
	})
}

func pageRuleDeclaresScaffold(element *jdocElement) bool {
	if element.isObject() {
		if componentType, ok := pageRuleTyped(element, "type", jdocString); ok && componentType.text == "crt.Scaffold" {
			return true
		}
		return slices.ContainsFunc(element.members, func(member jdocMember) bool { return pageRuleDeclaresScaffold(member.value) })
	}
	return element.isArray() && slices.ContainsFunc(element.items, pageRuleDeclaresScaffold)
}

// -------------------------------------------------------------------------------------------------- slots

// pageRuleMobileButtonSlotPlacement: a button in the Scaffold's actions is saved but the designer never shows it.
func pageRuleMobileButtonSlotPlacement(body string) pageRuleResult {
	return pageRuleMobileEntries(body, func(entry *jdocElement, index int, result *pageRuleResult) {
		is := func(owner *jdocElement, name, expected string) bool {
			value, _ := pageRuleString(owner, name)
			return value == expected
		}
		values, ok := pageRuleTyped(entry, "values", jdocObject)
		if !ok || !is(entry, "operation", "insert") || !is(values, "type", "crt.Button") ||
			!is(entry, "parentName", "Scaffold") || !is(entry, "propertyName", "actions") {
			return
		}
		result.warn(pageRuleEntryLabel(entry, index) + " inserts a crt.Button into " +
			"\"parentName\": \"Scaffold\", \"propertyName\": \"actions\". " +
			"The save succeeds, but a button placed there does not appear on the Freedom UI mobile designer " +
			"canvas, so nobody can see or edit it there (ENG-95429). Place it as an item of a page container " +
			"instead — \"propertyName\": \"items\" on a container THIS page or its template " +
			"actually declares (confirm the name with get-page; inserting into a parent that does not exist is " +
			"silently dropped by the differ and fails the same way) — and give it a \"layoutConfig\", which is " +
			"what the designer itself emits.")
	})
}

// pageRuleMobileMergeSlotAuthoring: a merge that puts child elements into a slot loses them when the slot
// already has elements. The Scaffold's own slots always do, so there it is an error.
func pageRuleMobileMergeSlotAuthoring(body string) pageRuleResult {
	return pageRuleMobileEntries(body, func(entry *jdocElement, index int, result *pageRuleResult) {
		values, ok := pageRuleTyped(entry, "values", jdocObject)
		if operation, _ := pageRuleString(entry, "operation"); !ok || operation != "merge" {
			return
		}
		target, _ := pageRuleString(entry, "name")
		subject := pageRuleEntryLabel(entry, index)
		blocking, advisory := pageRuleSlotReport{channel: "blocking"}, pageRuleSlotReport{channel: "advisory"}
		for _, slot := range values.members {
			child, ok := pageRuleAuthoredChild(slot.value)
			if !ok {
				continue
			}
			blocks := target == "Scaffold" && slices.Contains([]string{"actions", "leading", "items"}, slot.name)
			report := &advisory
			if blocks {
				report = &blocking
			}
			if !report.admit(subject, result) {
				continue
			}
			message := pageRuleMergeSlotMessage(subject, slot, child, blocks)
			if blocks {
				result.fail(message)
			} else {
				result.warn(message)
			}
		}
	})
}

// pageRuleSlotReport lets ten slots of one entry through and then says once that there are more.
type pageRuleSlotReport struct {
	channel  string
	reported int
}

func (r *pageRuleSlotReport) admit(subject string, result *pageRuleResult) bool {
	const limit = 10
	r.reported++
	if r.reported == limit+1 {
		result.warn(subject + " authors child elements in further slots not listed here; only the first " +
			strconv.Itoa(limit) + " " + r.channel + " slots are reported.")
	}
	return r.reported <= limit
}

func pageRuleMergeSlotMessage(subject string, slot jdocMember, child string, blocks bool) string {
	remedy := "To author into a collection slot the target genuinely lacks, use the platform's two-step idiom: " +
		"a \"merge\" that creates the slot as an empty array, then one " +
		"\"insert\" per child (the merge group runs first). Note that an " +
		"\"insert\" into a property the target does not carry throws."
	switch {
	case blocks:
		remedy = "Place the child in a page container instead: its own " +
			"\"insert\" with \"propertyName\": \"items\" on a container " +
			"this page or its template declares, plus a \"layoutConfig\". A button in the Scaffold " +
			"navigation slots is not shown on the mobile designer canvas even when it does apply."
	case slot.value.isObject():
		remedy = "This slot holds a single element rather than a collection, so a merge is the ONLY route to " +
			"it: an \"insert\" needs a container and throws on a property that is null or " +
			"absent. It applies when the target's slot is null or absent, and is discarded when the target " +
			"already holds an element there. Do NOT convert it to an array."
	}
	return subject + " is a \"merge\" whose \"values\" authors child elements in " +
		"\"" + pageRuleSanitize(slot.name) + "\" (starting with '" + pageRuleSanitize(child) + "'). Where the target already holds " +
		"elements in that slot the differ strips the whole property out of the merge, so the write succeeds and " +
		"the children never reach the page (ENG-95429). Where the slot is absent or empty the merge does apply " +
		"— clio validates viewConfigDiff against an empty base and cannot tell the two apart. " + remedy
}

// pageRuleAuthoredChild is TryGetAuthoredElementName: the name of the element a slot holds, or of the first
// named one in its array.
func pageRuleAuthoredChild(slot *jdocElement) (string, bool) {
	if slot.isObject() {
		return pageRuleItemName(slot)
	}
	for _, item := range slot.items {
		if item.isObject() {
			if name, ok := pageRuleItemName(item); ok {
				return name, true
			}
		}
	}
	return "", false
}

// pageRuleItemName is TryGetItemConfigName: any "name" but null, an empty array and an empty string counts, as
// it does for the differ.
func pageRuleItemName(item *jdocElement) (string, bool) {
	name, ok := item.property("name")
	if !ok {
		return "", false
	}
	switch name.kind() {
	case jdocNull:
		return "", false
	case jdocString:
		return name.text, name.text != ""
	case jdocTrue, jdocFalse:
		return name.kind().String(), true
	case jdocArray:
		return name.raw, len(name.items) > 0
	}
	return name.raw, true
}

// ------------------------------------------------------------------------------------------ indicator widgets

// pageRuleMobileIndicatorWidgetProviding: a metric widget without its layout, text or data source breaks the
// mobile designer.
func pageRuleMobileIndicatorWidgetProviding(body string) pageRuleResult {
	return pageRuleMobileEntries(body, func(entry *jdocElement, index int, result *pageRuleResult) {
		operation, _ := pageRuleString(entry, "operation")
		if operation != "insert" && operation != "set" && operation != "merge" {
			return
		}
		values, ok := entry.property("values")
		if !ok {
			return
		}
		label := pageRuleEntryLabel(entry, index)
		var scan func(element *jdocElement)
		scan = func(element *jdocElement) {
			if element.isObject() {
				if componentType, _ := pageRuleString(element, "type"); componentType == "crt.IndicatorWidget" {
					pageRuleCheckIndicator(element, label, result)
				}
			}
			for _, member := range element.members {
				scan(member.value)
			}
			for _, item := range element.items {
				scan(item)
			}
		}
		scan(values)
	})
}

func pageRuleCheckIndicator(widget *jdocElement, label string, result *pageRuleResult) {
	// A nil config has none of the members, which is how clio reads a missing one.
	config, _ := pageRuleObject(widget, "config")
	designer := []string{}
	for _, name := range []string{"layout", "text"} {
		if _, ok := pageRuleObject(config, name); !ok {
			designer = append(designer, "config."+name)
		}
	}
	providing := []string{}
	if data, bound := widget.property("data"); !bound || data.kind() == jdocNull {
		providing = pageRuleProvidingGaps(config)
	}
	if len(designer)+len(providing) == 0 {
		return
	}
	if name, ok := pageRuleString(widget, "name"); ok {
		label = "'" + pageRuleSanitize(name) + "'"
	}
	message := "crt.IndicatorWidget " + label + " is incomplete: " + strings.Join(slices.Concat(designer, providing), ", ") + " missing or malformed."
	if len(designer) > 0 {
		message += " The Mobile Interface Designer requires both: \"layout\": {\"color\": \"green\"}, " +
			"\"text\": {\"template\": \"{0}\", \"metricMacros\": \"{0}\"}."
	}
	if len(providing) > 0 {
		message += " An aggregation metric needs schemaName and aggregation.column.expression with " +
			"expressionType 1, functionArgument.columnPath and aggregationType 1-5; a calculated metric uses an expressionSchema " +
			"object instead."
	}
	result.fail(message + " Copy the working example from get-component-info crt.IndicatorWidget with schema-type mobile.")
}

// pageRuleProvidingGaps is CollectProvidingGaps: the first missing step on the way to the data source, or what
// the source itself lacks. An expressionSchema makes the metric a calculated one.
func pageRuleProvidingGaps(config *jdocElement) []string {
	data, ok := pageRuleObject(config, "data")
	if !ok {
		return []string{"config.data"}
	}
	const root = "config.data.providing"
	providing, ok := pageRuleObject(data, "providing")
	if !ok {
		return []string{root}
	}
	if schema, ok := providing.property("expressionSchema"); ok && schema.kind() != jdocNull {
		if schema.isObject() {
			return nil
		}
		return []string{root + ".expressionSchema"}
	}
	gaps := []string{}
	if _, ok := pageRuleString(providing, "schemaName"); !ok {
		gaps = append(gaps, root+".schemaName")
	}
	aggregation, _ := pageRuleObject(providing, "aggregation")
	column, _ := pageRuleObject(aggregation, "column")
	expression, ok := pageRuleObject(column, "expression")
	path := root + ".aggregation.column.expression"
	if !ok {
		return append(gaps, path)
	}
	if !pageRuleIntBetween(expression, "expressionType", 1, 1) {
		gaps = append(gaps, path+".expressionType")
	}
	argument, ok := pageRuleObject(expression, "functionArgument")
	if ok {
		_, ok = pageRuleString(argument, "columnPath")
	}
	if !ok {
		gaps = append(gaps, path+".functionArgument.columnPath")
	}
	if !pageRuleIntBetween(expression, "aggregationType", 1, 5) {
		gaps = append(gaps, path+".aggregationType")
	}
	return gaps
}

// pageRuleIntBetween: a number TryGetInt32 reads, so 1.0 and 1e0 do not count.
func pageRuleIntBetween(owner *jdocElement, name string, low, high int64) bool {
	number, ok := pageRuleTyped(owner, name, jdocNumber)
	if !ok {
		return false
	}
	value, err := strconv.ParseInt(number.text, 10, 32)
	return err == nil && value >= low && value <= high
}
