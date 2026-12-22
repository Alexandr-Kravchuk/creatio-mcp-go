package creatio

// pageRuleReadDiff is PageParentNameValidation.ReadDiff: viewConfigDiff read as JSONH, then as strict JSON.
func pageRuleReadDiff(body string) *jnode {
	section, found := readPageSection(body, "SCHEMA_VIEW_CONFIG_DIFF", "SCHEMA_DIFF")
	if !found {
		return newArray()
	}
	diff, err := pageCheckParseArray(pageCheckJSONH(section))
	pageCheckThrow(err)
	return diff
}

// pageRuleParentNames is PageParentNameValidation.Validate: an operation of a web page names a parent that
// neither this body nor the inherited page has. Without the inherited names (nil) it can only warn.
func pageRuleParentNames(body string, inherited []string) pageRuleResult {
	var result pageRuleResult
	if pageCheckIsMobile(body) {
		return result
	}
	operations := pageCheckOperations(pageRuleReadDiff(body))
	known := pageCheckKnownNames(operations, inherited)
	for _, operation := range pageCheckParentOperations(operations) {
		name := pageCheckField(operation, "name")
		if inherited != nil && pageCheckIs(pageCheckField(operation, "operation"), "move") && !known.has(pageCheckOr(name)) {
			continue
		}
		parent := pageCheckField(operation, "parentName")
		if pageCheckEmptyText(parent) || known.has(*parent) {
			continue
		}
		message := pageParentDiagnostic(name, *parent, known.values())
		if inherited == nil {
			result.warn(message + pageParentUnverifiedHint)
		} else {
			result.fail(message)
		}
	}
	return result
}

func pageCheckRemovesElement(operation *jnode) bool {
	return pageCheckIs(pageCheckField(operation, "operation"), "remove") && !operation.get("properties").isArray()
}

// pageCheckParentOperations keeps the operations that place an element: inserts, and moves of elements this
// body does not remove.
func pageCheckParentOperations(operations []*jnode) []*jnode {
	var removed []*string
	for _, operation := range operations {
		if pageCheckRemovesElement(operation) {
			removed = append(removed, pageCheckField(operation, "name"))
		}
	}
	var placing []*jnode
	for _, operation := range operations {
		kind := pageCheckField(operation, "operation")
		if pageCheckIs(kind, "insert") || pageCheckIs(kind, "move") && !pageCheckContains(removed, pageCheckField(operation, "name")) {
			placing = append(placing, operation)
		}
	}
	return placing
}

func pageCheckContains(values []*string, wanted *string) bool {
	for _, value := range values {
		if pageCheckSame(value, wanted) {
			return true
		}
	}
	return false
}

func pageCheckKnownNames(operations []*jnode, inherited []string) *pageParentSet {
	known := newPageParentSet()
	for _, name := range inherited {
		known.add(name)
	}
	for _, operation := range operations {
		if pageCheckRemovesElement(operation) {
			known.remove(pageCheckOr(pageCheckField(operation, "name")))
		}
	}
	for _, operation := range operations {
		if !pageCheckIs(pageCheckField(operation, "operation"), "insert") {
			continue
		}
		if name := pageCheckField(operation, "name"); name != nil {
			known.add(*name)
		}
		if values := operation.get("values"); values.isObject() {
			for _, key := range values.keys {
				if key != "name" {
					pageParentNames(values.props[key], known)
				}
			}
		}
	}
	return known
}
