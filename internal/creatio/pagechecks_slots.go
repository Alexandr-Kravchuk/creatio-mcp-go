package creatio

import "fmt"

// pageCheckPlacement is SlotlessPlacement: an insert or move that names a parent but not the parent's slot.
type pageCheckPlacement struct {
	Index      int
	Operation  string
	Name       *string
	ParentName string
	NameTo     *string
}

// pageRulePlacementSlots is PagePlacementSlotValidation.Validate. A body it cannot read is left to the rules
// that report unreadable bodies.
func pageRulePlacementSlots(body string) pageRuleResult {
	var result pageRuleResult
	var diff *jnode
	if err := pageRuleGuard(func() { diff = pageCheckPlacementDiff(body) }); err != nil {
		return result
	}
	for _, placement := range pageRuleFindSlotlessPlacements(diff) {
		result.fail(placement.describeError())
	}
	return result
}

func pageCheckPlacementDiff(body string) *jnode {
	if pageCheckBlank(body) {
		return nil
	}
	if !pageCheckIsMobile(body) {
		return pageRuleReadDiff(body)
	}
	page, err := pageCheckParseObject(body)
	pageCheckThrow(err)
	return page.get("viewConfigDiff")
}

// pageRuleFindSlotlessPlacements is PagePlacementSlotValidation.Find. A move of an element the same diff
// removes is passed over: the differ drops it before it places anything.
func pageRuleFindSlotlessPlacements(diff *jnode) []pageCheckPlacement {
	removed := map[string]bool{}
	for _, operation := range pageCheckOperations(diff) {
		name := pageCheckString(operation.get("name"))
		if name != nil && pageCheckIs(pageCheckString(operation.get("operation")), "remove") && !operation.get("properties").isArray() {
			removed[*name] = true
		}
	}
	var found []pageCheckPlacement
	for index, operation := range pageCheckArrayItems(diff) {
		if !operation.isObject() || !pageRuleIsSlotless(operation) {
			continue
		}
		kind, name := operation.get("operation").text, pageCheckString(operation.get("name"))
		if kind == "move" && removed[pageCheckOr(name)] {
			continue
		}
		found = append(found, pageCheckPlacement{index, kind, name, operation.get("parentName").text, pageCheckString(operation.get("nameTo"))})
	}
	return found
}

// pageRuleIsSlotless is PagePlacementSlotValidation.IsSlotless.
func pageRuleIsSlotless(operation *jnode) bool {
	kind := pageCheckString(operation.get("operation"))
	return (pageCheckIs(kind, "insert") || pageCheckIs(kind, "move")) &&
		!pageCheckEmptyText(pageCheckString(operation.get("parentName"))) &&
		pageCheckEmptyText(pageCheckString(operation.get("propertyName")))
}

func (p pageCheckPlacement) describeError() string {
	return fmt.Sprintf("viewConfigDiff[%d] (%s '%s') names parentName '%s' but no propertyName. The Creatio differ places the element into the parent's "+
		`propertyName slot, so without it the platform rejects the page ("%s") and get-page can no longer resolve it. `+
		`Add the parent's slot to this operation, e.g. "propertyName": "items".`,
		p.Index, p.Operation, pageCheckOr(p.Name), p.ParentName, p.rejection())
}

// describeSkipped is the note of a page read that left the operation out of the bundle.
func (p pageCheckPlacement) describeSkipped(schemaName, packageName string) string {
	return fmt.Sprintf("Schema '%s' (package '%s') viewConfigDiff[%d] (%s '%s') names parentName '%s' but no propertyName. The Creatio differ "+
		`rejects such an operation ("%s"), so the page cannot render; get-page resolved the bundle WITHOUT it. `+
		`Fix the operation in that schema's body (add the parent's slot, e.g. "propertyName": "items", or remove the operation) and save it with update-page.`,
		schemaName, packageName, p.Index, p.Operation, pageCheckOr(p.Name), p.ParentName, p.rejection())
}

// isRejectionOf reports whether a differ error is the one this placement causes.
func (p pageCheckPlacement) isRejectionOf(differError string) bool {
	return differError == p.rejection()
}

func (p pageCheckPlacement) rejection() string {
	parent := p.ParentName
	if !pageCheckEmptyText(p.NameTo) {
		parent = *p.NameTo
	}
	return fmt.Sprintf(pageCheckNotContainer, parent)
}
