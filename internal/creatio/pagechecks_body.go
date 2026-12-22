package creatio

import "strings"

// pageCheckIsMobile is PageSchemaTypeExtensions.FromBody() == Mobile: the first character that is not white
// space opens an object. A blank body has no type and is read as a web body.
func pageCheckIsMobile(body string) bool {
	return strings.HasPrefix(strings.TrimLeftFunc(body, dotnetIsWhiteSpace), "{")
}

// pageCheckViewOperations reads viewConfigDiff the way the operation detectors do: strict JSON, no JSONH, with
// ok false when clio's catch for JsonException would end the check without a finding.
func pageCheckViewOperations(body string, markers ...string) (operations []*jnode, ok bool) {
	if pageCheckIsMobile(body) {
		page, err := pageCheckParseObject(body)
		return pageCheckArrayItems(page.get("viewConfigDiff")), err == nil
	}
	section, found := readPageSection(body, markers...)
	section = dotnetTrim(section)
	if !found || section == "" || section == "[]" {
		return nil, true
	}
	diff, err := pageCheckParseArray(section)
	return pageCheckArrayItems(diff), err == nil
}

func pageCheckArrayItems(node *jnode) []*jnode {
	if !node.isArray() {
		return nil
	}
	return node.items
}

// pageCheckThrow lets a JsonReaderException escape, as clio does where it has no catch for it.
func pageCheckThrow(err error) {
	if err != nil {
		panic(pageRuleException{"JsonReaderException", err.Error()})
	}
}

// pageCheckIsWord compares with an ASCII word the way StringComparer.OrdinalIgnoreCase does: strings.EqualFold
// also accepts the long s and the Kelvin sign.
func pageCheckIsWord(text, word string) bool {
	return len(text) == len(word) && strings.EqualFold(text, word)
}

// pageCheckSections are the config sections of PageParsedSchemaBody the checks read. A web section can hold
// any JSON value; a missing one is an empty array or object.
type pageCheckSections struct{ viewDiff, viewModelDiff, modelDiff, viewModel, model *jnode }

// pageCheckParseBody is PageSchemaBodyParser.Parse: every failure is an InvalidOperationException that names
// the section.
func pageCheckParseBody(body string) pageCheckSections {
	if pageCheckBlank(body) {
		panic(pageRuleException{"InvalidOperationException", "Page schema body is empty"})
	}
	if pageCheckIsMobile(body) {
		page := pageCheckParseAs("Failed to parse mobile page body as JSON: ", func() (*jnode, error) { return pageCheckParseObject(body) })
		diff := func(name string) *jnode {
			if value := page.get(name); value.isArray() {
				return value
			}
			return newArray()
		}
		return pageCheckSections{diff("viewConfigDiff"), diff("viewModelConfigDiff"), diff("modelConfigDiff"), newObject(), newObject()}
	}
	var sections pageCheckSections
	sections.viewDiff = pageCheckSection(body, newArray(), "SCHEMA_VIEW_CONFIG_DIFF", "SCHEMA_DIFF")
	sections.viewModel = pageCheckSection(body, newObject(), "SCHEMA_VIEW_MODEL_CONFIG")
	sections.viewModelDiff = pageCheckSection(body, newArray(), "SCHEMA_VIEW_MODEL_CONFIG_DIFF")
	sections.model = pageCheckSection(body, newObject(), "SCHEMA_MODEL_CONFIG")
	sections.modelDiff = pageCheckSection(body, newArray(), "SCHEMA_MODEL_CONFIG_DIFF")
	return sections
}

func pageCheckSection(body string, fallback *jnode, markers ...string) *jnode {
	content, found := readPageSection(body, markers...)
	if !found {
		return fallback
	}
	return pageCheckParseAs("Failed to parse schema section '"+markers[0]+"': ", func() (*jnode, error) {
		return pageCheckParseAny(pageCheckJSONH(content))
	})
}

// pageCheckParseAs puts what failed before the message of any exception.
func pageCheckParseAs(failure string, parse func() (*jnode, error)) (node *jnode) {
	err := pageRuleGuard(func() {
		parsed, err := parse()
		pageCheckThrow(err)
		node = parsed
	})
	if err != nil {
		panic(pageRuleException{"InvalidOperationException", failure + err.Error()})
	}
	return node
}
