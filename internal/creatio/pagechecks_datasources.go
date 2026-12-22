package creatio

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
)

const (
	pageCheckMaxReferrers      = 3
	pageCheckMaxDataSources    = 10
	pageCheckMaxDataSourceEcho = 300
	pageCheckDataSources       = "dataSources"
	pageRuleDataSourceNoBypass = "Unless the page already lacked these data sources before your edit, do not re-run with validate=false: that saves the page with these bindings unresolved."
	pageCheckPrimaryDataSource = "primaryDataSourceName"
	pageCheckMobileUndeclared  = "neither the body's modelConfigDiff nor the page's inherited modelConfig declares it, so these " +
		`bindings resolve to nothing (Mobile Designer shows "Column removed"). A replace write (sync-pages, ` +
		"update-page mode=replace) overwrites the page's own modelConfigDiff: carry the dataSources and " +
		"primaryDataSourceName operations over from get-page raw.body, or add fields with update-page mode=append."
	pageCheckWebUndeclared = "neither the body's SCHEMA_MODEL_CONFIG / SCHEMA_MODEL_CONFIG_DIFF nor the page's inherited " +
		"modelConfig declares it, so these bindings resolve to nothing in Freedom UI Designer. A replace write " +
		"(sync-pages, update-page mode=replace) overwrites the page's own body: keep its SCHEMA_MODEL_CONFIG " +
		"section from get-page raw.body. A non-empty SCHEMA_MODEL_CONFIG_DIFF makes SCHEMA_MODEL_CONFIG " +
		"ignored, so a diff-form body must carry the dataSources and primaryDataSourceName operations " +
		"instead; update-page mode=append works only on a page whose current body is in diff form."
)

// pageCheckReferences is an ordered map from a data source to what refers to it.
type pageCheckReferences struct {
	names     []string
	referrers map[string][]string
}

func (r *pageCheckReferences) add(dataSource, referrer string) {
	if _, seen := r.referrers[dataSource]; !seen {
		r.names = append(r.names, dataSource)
	}
	r.referrers[dataSource] = append(r.referrers[dataSource], referrer)
}

// pageRuleDataSourceReferences is PageDataSourceReferenceValidator.Validate: errors for bindings to data
// sources that neither the body nor the page's inherited modelConfig declares. inheritedModel returns that
// config as JSON text, "" when it cannot be read; it runs only when the body leaves a binding open
// (pageRuleDataSourcesNeedBase). Nil means the caller has no page to read, which is a warning.
func pageRuleDataSourceReferences(body string, inheritedModel func() string) pageRuleResult {
	var result pageRuleResult
	sections, ok := pageCheckTryParseBody(body)
	if !ok {
		return result
	}
	references := pageCheckCollectReferences(sections)
	open := references.undeclared(sections, nil)
	if len(open) == 0 {
		return result
	}
	unchecked := "Data-source bindings to " + pageCheckSanitize(strings.Join(open, ", ")) + " were not checked: "
	if inheritedModel == nil {
		result.warn(unchecked + "the body does not declare them and no inherited modelConfig is available here; update-page and sync-pages check them against it.")
		return result
	}
	inherited, _ := pageCheckParseAny(inheritedModel())
	if !inherited.isObject() {
		result.warn(unchecked + "the page's inherited modelConfig could not be read, so a data source this write drops may have been missed.")
		return result
	}
	undeclared := references.undeclared(sections, inherited)
	for _, name := range undeclared[:min(len(undeclared), pageCheckMaxDataSources)] {
		result.fail(pageCheckDataSourceError(name, references.referrers[name], pageCheckIsMobile(body)))
	}
	if more := len(undeclared) - pageCheckMaxDataSources; more > 0 {
		result.fail(fmt.Sprintf("%d more undeclared data sources are not listed.", more))
	}
	if last := len(result.Errors) - 1; last >= 0 {
		result.Errors[last] += " " + pageRuleDataSourceNoBypass
	}
	return result
}

// pageRuleDataSourcesNeedBase is PageDataSourceReferenceValidator.NeedsResolvedBase.
func pageRuleDataSourcesNeedBase(body string) bool {
	sections, ok := pageCheckTryParseBody(body)
	return ok && len(pageCheckCollectReferences(sections).undeclared(sections, nil)) > 0
}

func pageCheckTryParseBody(body string) (sections pageCheckSections, ok bool) {
	err := pageRuleGuard(func() { sections = pageCheckParseBody(body) })
	return sections, err == nil
}

func pageCheckCollectReferences(sections pageCheckSections) *pageCheckReferences {
	references := &pageCheckReferences{referrers: map[string][]string{}}
	if len(pageCheckArrayItems(sections.viewModelDiff)) > 0 {
		for _, operation := range pageCheckOperations(sections.viewModelDiff) {
			references.collectOperation(operation)
		}
	} else {
		references.collectPaths(sections.viewModel, "")
	}
	for _, operation := range pageCheckOperations(sections.viewDiff) {
		references.collectNames(operation, pageCheckOr(pageCheckString(operation.get("name"))))
	}
	if len(pageCheckArrayItems(sections.modelDiff)) > 0 {
		for _, operation := range pageCheckOperations(sections.modelDiff) {
			if pageCheckIsRootOperation(operation) {
				references.addPrimary(operation.get("values"))
			}
		}
	} else {
		references.addPrimary(sections.model)
	}
	return references
}

func (r *pageCheckReferences) collectOperation(operation *jnode) {
	path, values := pageCheckPathOf(operation), operation.get("values")
	last := len(path) - 1
	if last >= 1 && pageCheckIs(path[last], "modelConfig") && values.isObject() {
		r.addPath(values, pageCheckOr(path[last-1]))
		return
	}
	owner := ""
	if last >= 0 {
		owner = pageCheckOr(path[last])
	}
	if property := pageCheckString(operation.get("propertyName")); property != nil && pageCheckKindOf(operation) == "insert" {
		owner = *property
	}
	r.collectPaths(values, owner)
}

// collectPaths finds every modelConfig.path; owner is the attribute the modelConfig belongs to.
func (r *pageCheckReferences) collectPaths(node *jnode, owner string) {
	if node.isObject() {
		for _, key := range node.keys {
			value := node.props[key]
			if key == "modelConfig" && value.isObject() {
				r.addPath(value, owner)
			}
			r.collectPaths(value, key)
		}
	}
	for _, item := range pageCheckArrayItems(node) {
		r.collectPaths(item, owner)
	}
}

func (r *pageCheckReferences) addPath(modelConfig *jnode, owner string) {
	path := pageCheckOr(pageCheckString(modelConfig.get("path")))
	first, _, _ := strings.Cut(path, ".")
	if first = dotnetTrim(first); first != "" && !pageCheckIsMacro(first) {
		r.add(first, fmt.Sprintf("attribute '%s' (modelConfig.path '%s')", owner, path))
	}
}

func (r *pageCheckReferences) collectNames(node *jnode, element string) {
	if node.isObject() {
		for _, key := range node.keys {
			value := node.props[key]
			if name := pageCheckOr(pageCheckString(value)); key == "dataSourceName" && !pageCheckBlank(name) && !pageCheckIsMacro(name) {
				r.add(name, fmt.Sprintf("viewConfigDiff element '%s' (dataSourceName)", element))
			}
			r.collectNames(value, element)
		}
	}
	for _, item := range pageCheckArrayItems(node) {
		r.collectNames(item, element)
	}
}

func (r *pageCheckReferences) addPrimary(config *jnode) {
	if !config.isObject() {
		return
	}
	if primary := pageCheckOr(pageCheckString(config.get(pageCheckPrimaryDataSource))); !pageCheckBlank(primary) {
		r.add(primary, pageCheckPrimaryDataSource)
	}
}

func (r *pageCheckReferences) undeclared(sections pageCheckSections, inherited *jnode) []string {
	declared := pageCheckDeclaredSources(sections, inherited)
	return slices.DeleteFunc(slices.Clone(r.names), func(name string) bool { return declared.names[name] })
}

// pageCheckDeclared follows the names under dataSources through the groups of a modelConfigDiff, in the
// order the differ applies them.
type pageCheckDeclared struct {
	names  map[string]bool
	exists bool // dataSources itself is there, so a path into it resolves
}

func (d *pageCheckDeclared) addKeys(node *jnode) {
	if node.isObject() {
		for _, key := range node.keys {
			d.names[key] = true
		}
	}
}

func pageCheckDeclaredSources(sections pageCheckSections, inherited *jnode) *pageCheckDeclared {
	member := func(node *jnode) *jnode {
		if !node.isObject() || !node.get(pageCheckDataSources).isObject() {
			return nil
		}
		return node.get(pageCheckDataSources)
	}
	declared := &pageCheckDeclared{names: map[string]bool{}, exists: member(inherited) != nil}
	declared.addKeys(member(inherited))
	if len(pageCheckArrayItems(sections.modelDiff)) == 0 {
		declared.addKeys(member(sections.model))
		return declared
	}
	operations := pageCheckOperations(sections.modelDiff)
	of := func(kind string, removesProperties bool, visit func(operation *jnode, path []*string)) {
		for _, operation := range operations {
			if pageCheckKindOf(operation) == kind && (kind != "remove" || operation.get("properties").isArray() == removesProperties) {
				visit(operation, pageCheckPathOf(operation))
			}
		}
	}
	of("merge", false, func(operation *jnode, path []*string) {
		values := operation.get("values")
		if sources := member(values); sources != nil && pageCheckIsRootOperation(operation) {
			declared.addKeys(sources)
			declared.exists = true
		} else if declared.exists && pageCheckIsSources(path, 1) {
			declared.addKeys(values)
		}
	})
	of("remove", false, func(_ *jnode, path []*string) {
		if pageCheckIsSources(path, 2) {
			delete(declared.names, *path[1])
		}
	})
	of("insert", false, func(operation *jnode, path []*string) {
		name := pageCheckString(operation.get("propertyName"))
		if declared.exists && pageCheckIsSources(path, 1) && name != nil && operation.get("values").isObject() {
			declared.names[*name] = true
		}
	})
	of("remove", true, func(operation *jnode, path []*string) {
		for _, property := range operation.get("properties").items {
			key := pageCheckString(property)
			switch {
			case key == nil:
			case pageCheckIsSources(path, 1):
				delete(declared.names, *key)
			case *key == pageCheckDataSources && pageCheckIsRootOperation(operation):
				clear(declared.names)
			}
		}
	})
	of("set", false, func(operation *jnode, path []*string) {
		values := operation.get("values")
		switch {
		case !values.isObject():
		case pageCheckIsSources(path, 1):
			clear(declared.names)
			declared.addKeys(values)
		case declared.exists && pageCheckIsSources(path, 2):
			declared.names[*path[1]] = true
		}
	})
	return declared
}

// pageCheckIsSources matches the path ["dataSources"], or ["dataSources", name] for length 2.
func pageCheckIsSources(path []*string, length int) bool {
	return len(path) == length && pageCheckIs(path[0], pageCheckDataSources) && path[length-1] != nil
}

func pageCheckKindOf(operation *jnode) string {
	return pageCheckOr(pageCheckString(operation.get("operation")))
}

func pageCheckIsRootOperation(operation *jnode) bool {
	path := operation.get("path")
	return path.isArray() && len(path.items) == 0
}

// pageCheckPathOf are the segments of a path; one that is not a string is nil.
func pageCheckPathOf(operation *jnode) []*string {
	var path []*string
	for _, segment := range pageCheckArrayItems(operation.get("path")) {
		path = append(path, pageCheckString(segment))
	}
	return path
}

func pageCheckIsMacro(name string) bool {
	return strings.HasPrefix(name, "#") && strings.HasSuffix(name, "#")
}

func pageCheckDataSourceError(name string, referrers []string, mobile bool) string {
	text := fmt.Sprintf("Data source '%s' is referenced by %s", pageCheckSanitize(name),
		pageCheckSanitize(strings.Join(referrers[:min(len(referrers), pageCheckMaxReferrers)], ", ")))
	if more := len(referrers) - pageCheckMaxReferrers; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	if mobile {
		return text + ", but " + pageCheckMobileUndeclared
	}
	return text + ", but " + pageCheckWebUndeclared
}

// pageCheckSanitize makes text of a page safe to repeat: control, format and line-separating characters turn
// into spaces, and a long text is cut without splitting a surrogate pair.
func pageCheckSanitize(text string) string {
	flat := strings.Map(func(r rune) rune {
		// clio looks at UTF-16 units, so a format character outside the BMP stays.
		if r <= 0xFFFF && unicode.In(r, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, text)
	units := utf16.Encode([]rune(flat))
	if len(units) <= pageCheckMaxDataSourceEcho {
		return flat
	}
	cut := pageCheckMaxDataSourceEcho
	if units[cut-1] >= 0xD800 && units[cut-1] < 0xDC00 {
		cut--
	}
	return string(utf16.Decode(units[:cut])) + "…"
}
