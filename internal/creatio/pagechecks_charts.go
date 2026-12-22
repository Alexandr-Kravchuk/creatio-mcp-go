package creatio

import (
	"fmt"
	"slices"
	"strings"
)

const pageCheckChartWidget = "crt.ChartWidget"

var (
	pageCheckChartAliases = map[string]string{"SeriesConfig": "ChartSeriesConfig"}
	// The registry lists the fields of a generic type but not the order of its parameters.
	pageCheckChartGenerics = map[string][]string{"WidgetDataConfig": {"TProvidingConfig", "TFormat"}}
)

// pageCheckChartCheck walks a chart's config along the registry's type definitions.
type pageCheckChartCheck struct {
	types  map[string]*jdocElement
	result *pageRuleResult
}

// pageRuleChartWidgets is ValidateChartWidgetConfig: errors for fields the component registry requires below
// the data provider of a chart this body inserts. types are the definitions of pageRuleChartTypeDefinitions;
// without them nothing is checked.
func pageRuleChartWidgets(body string, types map[string]*jdocElement) pageRuleResult {
	var result pageRuleResult
	if len(types) == 0 {
		return result
	}
	section, _ := readPageSection(body, "SCHEMA_VIEW_CONFIG_DIFF", "SCHEMA_DIFF")
	diff, err := jdocParse(section, jdocLenient)
	if err != nil || !diff.isArray() {
		return result
	}
	check := pageCheckChartCheck{types, &result}
	for _, entry := range diff.items {
		operation, ok := entry.property("operation")
		if ok && operation.isString() && pageCheckIsWord(*operation.getString(), "insert") {
			check.scan(entry, "")
		}
	}
	return result
}

func (c pageCheckChartCheck) scan(node *jdocElement, owner string) {
	switch {
	case node.isObject():
		if name := pageCheckMemberText(node, "name"); name != nil && !pageCheckBlank(*name) {
			owner = *name
		}
		config, _ := node.property("config")
		if componentType := pageCheckMemberText(node, "type"); componentType != nil && pageCheckIsWord(*componentType, pageCheckChartWidget) && config.isObject() {
			path := "a crt.ChartWidget config"
			if owner != "" {
				path = fmt.Sprintf("chart widget '%s' config", owner)
			}
			c.value(config, "ChartWidgetConfig", nil, path, false)
		}
		for _, member := range node.members {
			c.scan(member.value, owner)
		}
	case node.isArray():
		for _, item := range node.items {
			c.scan(item, owner)
		}
	}
}

// value checks a value against a named type. Missing fields are reported from the data provider down.
func (c pageCheckChartCheck) value(value *jdocElement, typeName string, arguments map[string]string, path string, report bool) {
	if alias, ok := pageCheckChartAliases[typeName]; ok && c.types[typeName] == nil && c.types[alias] != nil {
		typeName = alias
	}
	definition := c.types[typeName]
	if definition == nil {
		return
	}
	if fields, ok := definition.property("fields"); ok && fields.isObject() {
		c.fields(value, fields, arguments, path, report || typeName == "WidgetDataProvidingConfig")
	}
}

func (c pageCheckChartCheck) fields(value, fields *jdocElement, arguments map[string]string, path string, report bool) {
	if !value.isObject() {
		return
	}
	for _, field := range fields.members {
		required, ok := field.value.property("required")
		fieldPath := path + "." + field.name
		if present, found := value.property(field.name); found {
			c.field(present, field.value, arguments, fieldPath, report)
		} else if report && ok && required.kind() == jdocTrue {
			c.result.fail(fieldPath + " is required by the component registry but is missing. " +
				"Call get-guidance with name 'chart-widget-guidance' for the full contract.")
		}
	}
}

func (c pageCheckChartCheck) field(value, definition *jdocElement, arguments map[string]string, path string, report bool) {
	if shape, ok := definition.property("shape"); ok && shape.isObject() {
		c.fields(value, shape, arguments, path, report)
		return
	}
	expression := pageCheckMemberText(definition, "type")
	if expression == nil {
		return
	}
	if *expression == "array" {
		if items, ok := definition.property("items"); ok && value.isArray() {
			for index, item := range value.items {
				c.field(item, items, arguments, fmt.Sprintf("%s[%d]", path, index), report)
			}
		}
		return
	}
	typeName := *expression
	if argument, ok := arguments[typeName]; ok {
		typeName = argument
	}
	if name, concrete, ok := pageCheckGenericType(typeName); ok {
		bound := map[string]string{}
		for index, parameter := range pageCheckChartGenerics[name] {
			if index < len(concrete) {
				bound[parameter] = concrete[index]
			}
		}
		c.value(value, name, bound, path, report)
	} else if !strings.Contains(typeName, "|") {
		c.value(value, typeName, nil, path, report)
	}
}

// pageCheckGenericType splits "Name<A, B<C>>" into its name and its top-level arguments.
func pageCheckGenericType(expression string) (name string, arguments []string, ok bool) {
	open := strings.IndexByte(expression, '<')
	if open <= 0 || !strings.HasSuffix(expression, ">") {
		return "", nil, false
	}
	inner := expression[open+1 : len(expression)-1]
	depth, start := 0, 0
	for index, char := range inner {
		switch {
		case char == '<':
			depth++
		case char == '>':
			depth--
		case char == ',' && depth == 0:
			arguments = append(arguments, dotnetTrim(inner[start:index]))
			start = index + 1
		}
	}
	return dotnetTrim(expression[:open]), append(arguments, dotnetTrim(inner[start:])), true
}

// pageCheckChartTypes is MergeChartTypeDefinitions: the registry's shared definitions overlaid with those of
// the chart's own entry.
func pageCheckChartTypes(catalog *componentInfoCatalog) (map[string]*jdocElement, error) {
	var bindings componentInfoBindings
	if catalog.global != nil {
		bindings = slices.Clone(catalog.global.TypeDefinitions)
	}
	if entry := catalog.lookup[componentInfoFold(pageCheckChartWidget)]; entry != nil && entry.References != nil {
		bindings = append(bindings, entry.References.TypeDefinitions...)
	}
	types := map[string]*jdocElement{}
	for _, binding := range bindings {
		definition, err := jdocParse(string(binding.Value), jdocLenient)
		if err != nil {
			return nil, err
		}
		types[binding.Key] = definition
	}
	return types, nil
}
