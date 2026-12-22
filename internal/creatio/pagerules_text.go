package creatio

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// The rules about user-visible text: inline literals, caption bindings whose key nobody registers, and the
// resource strings themselves (ResourceStringHelper).

const (
	pageRuleTextLiteralClause = "user-visible text on a view node (label, caption, title, tooltip, placeholder) must be a " +
		"localizable-string binding, not an inline literal: bind it via $Resources.Strings.<Key> and " +
		"register the key with its default-language value through the 'resources' parameter " +
		"(e.g. resources: '{\"<Key>\": \"<text>\"}'), or use the #ResourceString(<Key>)# macro form for " +
		"data-grid column captions and validator messages"
	pageRuleLiteralRequiredClause = "a few components render a text property straight from its raw value and never read the schema's " +
		"localizableStrings (e.g. crt.ImageInput.tooltip), so for those the property MUST NOT be a " +
		"$Resources.Strings.<Key> or #ResourceString(<Key>)# binding (it resolves to empty and renders nothing " +
		"at runtime); a plain inline literal or a dynamic view-model binding is fine"
	pageRuleCaptionClause = "a user-visible caption on a freshly inserted widget/container (title, caption, tooltip, placeholder) " +
		"bound via $Resources.Strings.<Key> or #ResourceString(<Key>)# must resolve: register <Key> with its " +
		"default-language value through the 'resources' parameter (e.g. resources: '{\"<Key>\": \"<text>\"}'), " +
		"unless it is a DS-bound attribute the platform auto-provides or a Usr* key clio auto-derives. A metric " +
		"or chart widget title (e.g. IndicatorWidget_<slug>_title) is NONE of these, so it MUST be registered — " +
		"otherwise the binding renders raw (e.g. \"$Resources.Strings.IndicatorWidget_<slug>_title\") instead of the title"
	pageRuleResourcesGuide = "See the page-schema-resources guide."
)

var (
	pageRuleTextProperties = newPageRuleSet(true, "label", "caption", "title", "tooltip", "placeholder")
	// A field's label has its own rule, so the caption rules leave it out.
	pageRuleCaptionProperties = newPageRuleSet(true, "title", "caption", "tooltip", "placeholder")
)

// ---------------------------------------------------------------------------------------- inline literals

// pageRuleTextViolation is LocalizableTextViolation: one offending property without the message.
type pageRuleTextViolation struct{ NodeName, PropertyName, Kind string }

const (
	pageRuleInlineLiteral   = "InlineLiteral"
	pageRuleBindingOnNative = "ResourceBindingOnLiteralOnlyProperty"
)

// pageRuleTextScan collects both answers clio gives about the same findings.
type pageRuleTextScan struct {
	result     pageRuleResult
	violations []pageRuleTextViolation
}

func pageRuleLocalizableTextLiterals(body string) pageRuleResult {
	return pageRuleScanText(pageRuleViewConfig(body)).result
}

func pageRuleFindLocalizableTextViolations(body string) []pageRuleTextViolation {
	return pageRuleScanText(pageRuleViewConfig(body)).violations
}

// pageRuleScanText is ScanViewConfigDiffForTextLiterals. A merge often carries no type, so an operation takes
// the type of the first operation of the same name that has one.
func pageRuleScanText(viewConfig *jdocElement) pageRuleTextScan {
	scan := pageRuleTextScan{violations: []pageRuleTextViolation{}}
	if !viewConfig.isArray() {
		return scan
	}
	types := map[string]string{}
	each := func(visit func(name string, values *jdocElement)) {
		for _, entry := range viewConfig.items {
			if entry.isObject() {
				if values, ok := pageRuleTyped(entry, "values", jdocObject); ok {
					name, _ := pageRuleString(entry, "name")
					visit(name, values)
				}
			}
		}
	}
	each(func(name string, values *jdocElement) {
		if componentType, _ := pageRuleString(values, "type"); name != "" && types[name] == "" {
			types[name] = componentType
		}
	})
	each(func(name string, values *jdocElement) { scan.node(values, name, types[name], false) })
	return scan
}

// node walks one view node. inheritedType stands in for a missing type and reaches no deeper than the node
// itself. A gallery's itemConfig maps data columns in templateValuesMapping, which is not text.
func (s *pageRuleTextScan) node(node *jdocElement, owner, inheritedType string, galleryItem bool) {
	switch node.kind() {
	case jdocArray:
		for _, item := range node.items {
			s.node(item, owner, "", false)
		}
	case jdocObject:
		if name, ok := pageRuleString(node, "name"); ok {
			owner = name
		}
		componentType, ok := pageRuleString(node, "type")
		if !ok {
			componentType = inheritedType
		}
		for _, member := range node.members {
			if member.name == "_designOptions" || pageRuleIsDescriptor(componentType, member) || galleryItem && member.name == "templateValuesMapping" {
				continue
			}
			if member.value.isString() && pageRuleTextProperties.has(member.name) {
				s.property(owner, componentType, member)
			}
			s.node(member.value, owner, "", componentType == "crt.Gallery" && member.name == "itemConfig")
		}
	}
}

// pageRuleIsDescriptor: a component's "data" with a typeName describes a data source, not a view node.
func pageRuleIsDescriptor(componentType string, member jdocMember) bool {
	if componentType == "" || member.name != "data" || !member.value.isObject() {
		return false
	}
	_, ok := pageRuleTyped(member.value, "typeName", jdocString)
	return ok
}

func (s *pageRuleTextScan) property(owner, componentType string, member jdocMember) {
	node, value := pageRuleNodeLabel(owner), member.value.text
	isMacro := pageWriteResourceMacro.MatchString(value)
	if pageRuleEqualFold(componentType, "crt.ImageInput") && pageRuleEqualFold(member.name, "tooltip") {
		if isMacro || pageRulePrefixFold(value, pageRuleResourcePrefix) {
			s.report("View node "+node+" ("+componentType+") binds text property '"+member.name+"' to the localizable resource "+
				"\""+pageRuleTruncate(value)+"\", but this property must not be a localizable-resource binding (a plain literal or a "+
				"dynamic $-binding is fine). Rule: "+pageRuleLiteralRequiredClause+". "+pageRuleResourcesGuide,
				pageRuleTextViolation{owner, member.name, pageRuleBindingOnNative})
		}
		return
	}
	if !isMacro && !pageRuleBlank(value) && !pageRuleIsBinding(value) {
		s.report("View node "+node+" sets user-visible text property '"+member.name+"' to the inline literal "+
			"\""+pageRuleTruncate(value)+"\" instead of a localizable string. Rule: "+pageRuleTextLiteralClause+". "+pageRuleResourcesGuide,
			pageRuleTextViolation{owner, member.name, pageRuleInlineLiteral})
	}
}

func (s *pageRuleTextScan) report(message string, violation pageRuleTextViolation) {
	s.result.fail(message)
	s.violations = append(s.violations, violation)
}

func pageRuleNodeLabel(name string) string {
	if pageRuleBlank(name) {
		return "a view node"
	}
	return "'" + name + "'"
}

// pageRuleIsBinding: "$" and a letter or an underscore; "$5 off" is text.
func pageRuleIsBinding(value string) bool {
	attribute, ok := strings.CutPrefix(value, "$")
	next, _ := pageRuleRuneAt(attribute, 0)
	return ok && (next == '_' || unicode.IsLetter(next))
}

// --------------------------------------------------------------------------------------- caption bindings

// pageRuleCaptionBinding is a caption of an inserted node bound to a key nothing resolves.
type pageRuleCaptionBinding struct{ node, property, key string }

// pageRuleInsertedWidgetCaptionResources resolves captions against the body and the resources argument;
// persistedKeys (nil when the caller has none) costs a request and runs only when a binding is left over.
func pageRuleInsertedWidgetCaptionResources(body string, resources *pageWriteResources, persistedKeys func() []string) pageRuleResult {
	bindings := pageRuleUnresolvedCaptions(body, pageRuleBodyResolver(body, resources))
	if len(bindings) > 0 && persistedKeys != nil {
		persisted := newPageRuleSet(false, persistedKeys()...)
		bindings = slices.DeleteFunc(bindings, func(binding pageRuleCaptionBinding) bool { return persisted.has(binding.key) })
	}
	return pageRuleCaptionErrors(bindings)
}

// pageRuleInsertedWidgetCaptionResourcesGrouped is the same verdict as one error, which validate-page shows.
func pageRuleInsertedWidgetCaptionResourcesGrouped(body string, resources *pageWriteResources) (result pageRuleResult) {
	bindings := pageRuleUnresolvedCaptions(body, pageRuleBodyResolver(body, resources))
	if len(bindings) == 0 {
		return result
	}
	message := "1 view-node binding of a user-visible text property uses a localizable key"
	if len(bindings) > 1 {
		message = strconv.Itoa(len(bindings)) + " view-node bindings of user-visible text properties use localizable keys"
	}
	message += " that will not be registered, so each binding will render raw (e.g. \"" + pageRuleResourcePrefix + "<key>\") " +
		"instead of the localized text. Rule: " + pageRuleCaptionClause + ". " + pageRuleResourcesGuide +
		" Unresolved bindings (node, property, key):"
	for _, binding := range bindings {
		message += "\n- " + pageRuleNodeLabel(pageRuleSanitize(binding.node)) + ", '" + binding.property + "', '" + pageRuleSanitize(binding.key) + "'"
	}
	result.fail(message)
	return result
}

// pageRuleInsertedWidgetCaptionsRegistered is the save's own gate: registered are the keys the schema will
// hold (exact), bound the data-source attributes (without regard to case).
func pageRuleInsertedWidgetCaptionsRegistered(body string, registered, bound []string) pageRuleResult {
	names, attributes := newPageRuleSet(false, registered...), newPageRuleSet(true, bound...)
	return pageRuleCaptionErrors(pageRuleUnresolvedCaptions(body, func(key string) bool {
		return names.has(key) || attributes.has(key)
	}))
}

func pageRuleBodyResolver(body string, resources *pageWriteResources) func(string) bool {
	bound := &pageRuleViewModelPaths(body).pageRuleSet
	return func(key string) bool { return pageRuleWillResolve(key, resources, bound) }
}

func pageRuleCaptionErrors(bindings []pageRuleCaptionBinding) (result pageRuleResult) {
	for _, binding := range bindings {
		key := pageRuleTruncate(binding.key)
		result.fail("View node " + pageRuleNodeLabel(pageRuleTruncate(binding.node)) + " binds user-visible text property '" + binding.property +
			"' to localizable key '" + key + "', but that key will not be registered and the binding will render raw " +
			"(e.g. \"" + pageRuleResourcePrefix + key + "\") instead of the localized text. Rule: " + pageRuleCaptionClause + ". " + pageRuleResourcesGuide)
	}
	return result
}

// pageRuleUnresolvedCaptions is FindUnresolvedInsertedWidgetCaptions.
func pageRuleUnresolvedCaptions(body string, resolves func(string) bool) []pageRuleCaptionBinding {
	bindings := []pageRuleCaptionBinding{}
	var walk func(node *jdocElement, owner string)
	walk = func(node *jdocElement, owner string) {
		switch node.kind() {
		case jdocArray:
			for _, item := range node.items {
				walk(item, owner)
			}
		case jdocObject:
			if name, ok := pageRuleString(node, "name"); ok {
				owner = name
			}
			for _, member := range node.members {
				if member.name == "_designOptions" {
					continue
				}
				if member.value.isString() && pageRuleCaptionProperties.has(member.name) {
					for _, key := range pageWriteOrderedBodyKeys(member.value.text) {
						if !resolves(key) {
							bindings = append(bindings, pageRuleCaptionBinding{owner, member.name, key})
						}
					}
				}
				walk(member.value, owner)
			}
		}
	}
	viewConfig := pageRuleViewConfig(body)
	if !viewConfig.isArray() {
		return bindings
	}
	for _, entry := range viewConfig.items {
		if !entry.isObject() || !pageRuleIsOperation(entry, "insert") {
			continue
		}
		if values, ok := pageRuleTyped(entry, "values", jdocObject); ok {
			name, _ := pageRuleString(entry, "name")
			walk(values, name)
		}
	}
	return bindings
}

// ---------------------------------------------------------------------------------------- resource strings

const pageRuleBadResources = "resources must be a valid JSON object string"

// pageRuleParseResources is TryParseResources: the resources argument, nil when it is blank, or the text of
// what is wrong with it. A repeated key keeps its first place and takes the last value.
func pageRuleParseResources(text string) (resources *pageWriteResources, failure string) {
	if pageRuleBlank(text) {
		return nil, ""
	}
	root, err := jdocParse(text, jdocLenient)
	if err != nil {
		return nil, err.Error()
	}
	if !root.isObject() {
		return nil, pageRuleBadResources
	}
	resources = &pageWriteResources{keys: []string{}, values: map[string]string{}}
	for _, member := range root.members {
		if !member.value.isString() {
			return nil, pageRuleBadResources
		}
		if _, seen := resources.values[member.name]; !seen {
			resources.keys = append(resources.keys, member.name)
		}
		resources.values[member.name] = member.value.text
	}
	return resources, ""
}

// pageRuleWillResolve is ResourceStringHelper.WillResolve: a key from the resources argument, one the platform
// provides for a data-source attribute, or a Usr key whose caption clio derives from its name.
func pageRuleWillResolve(key string, resources *pageWriteResources, bound *pageRuleSet) bool {
	if key == "" {
		return false
	}
	_, explicit := resources.lookup(key)
	return explicit || bound.has(key) || strings.HasPrefix(key, "Usr")
}

// pageRuleExistingKeys is ResourceStringHelper.GetExistingKeys: the names in a schema's localizableStrings.
func pageRuleExistingKeys(localizableStrings *jnode) []string {
	names := newPageRuleSet(false)
	if localizableStrings.isArray() {
		for _, item := range localizableStrings.items {
			if name := item.get("name").tokenString(); name != nil && *name != "" {
				names.add(*name)
			}
		}
	}
	return names.keys
}
