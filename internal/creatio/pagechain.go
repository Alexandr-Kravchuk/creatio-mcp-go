package creatio

import "strings"

// The order in which clio's page tools run the body rules, and how each tool words the outcome.

type pageBodyRule = func(body string) pageRuleResult

// pageUpdateWebRules is the order of PageUpdateTool.ValidateWebPageBody; the field rules follow it.
var pageUpdateWebRules = []pageBodyRule{
	pageRuleMarkerContent, pageRuleLocalizableTextLiterals, pageRuleValidatorParamResourceBindings,
	pageRuleValidatorControlBindings, pageRuleValidatorBindingPlacement, pageRuleValidatorBindingShape,
	pageRuleStandardValidatorUsage, pageRuleCustomValidatorParamCompleteness, pageRuleCustomValidatorFactoryShape,
	pageRuleConverterDeclarations, pageRuleConverterFunctionShape, pageRuleHandlerStructure,
	pageRuleRunProcessButtonStructure, pageRuleValidatorDeclarations,
}

// pageSyncRules is the order of PageSyncTool.ValidateBody after the marker, content and field rules.
var pageSyncRules = []pageBodyRule{
	pageRuleLocalizableTextLiterals, pageRuleHandlerStructure, pageRuleValidatorControlBindings,
	pageRuleValidatorBindingPlacement, pageRuleValidatorBindingShape, pageRuleValidatorParamResourceBindings,
	pageRuleStandardValidatorUsage, pageRuleCustomValidatorParamCompleteness, pageRuleCustomValidatorFactoryShape,
	pageRuleConverterDeclarations, pageRuleConverterFunctionShape, pageRuleValidatorDeclarations,
}

// pageValidateRules is the order of PageValidateTool.BuildResult after the marker, content and field rules.
var pageValidateRules = []pageBodyRule{
	pageRuleLocalizableTextLiterals, pageRuleConverterDeclarations, pageRuleConverterFunctionShape,
	pageRuleHandlerStructure, pageRuleValidatorDeclarations, pageRuleCustomValidatorFactoryShape,
}

const pageValidationFailedPrefix = "Validation failed: "

// pageUpdateWebVerdict is PageUpdateTool.ValidateWebPageBody: every violation in one text, or the warnings.
func pageUpdateWebVerdict(body string, resources *pageWriteResources, stored func() []string) (failure string, warnings []string) {
	var problems []string
	for _, rule := range pageUpdateWebRules {
		problems = append(problems, rule(body).Errors...)
	}
	standard, inserted := pageRuleFieldLabelResources(body, resources, stored)
	for _, problem := range append(append([]string{}, standard.Errors...), inserted.Errors...) {
		problems = append(problems, "invalid form field bindings: "+problem)
	}
	if len(problems) > 0 {
		return pageValidationFailedPrefix + strings.Join(problems, "; "), nil
	}
	return "", append(append([]string{}, pageRuleSchemaDepsCompleteness(body).Warnings...), pageRuleContextAccessAwait(body).Warnings...)
}

// pageSyncVerdict is PageSyncTool.ValidateBody.
func pageSyncVerdict(body, resources string, stored func() []string) *PageValidationOutcomes {
	verdict, explicit, readable := pageBodyVerdict(body, resources, stored, pageSyncRules)
	if readable {
		verdict.warn(pageRuleColumnBindings(body).Errors...)
		verdict.warn(pageRuleSchemaDepsCompleteness(body).Warnings...)
		verdict.warn(pageRuleContextAccessAwait(body).Warnings...)
		verdict.warn(pageRuleInsertedWidgetCaptionResources(body, explicit, stored).Errors...)
	}
	return verdict
}

// pageValidateVerdict is PageValidateTool.Validate without the syntax gate and the lint, which need the parsed
// script. There is no environment, so an unregistered caption key is only a warning here.
func pageValidateVerdict(body, resources string) *PageValidationOutcomes {
	verdict, explicit, readable := pageBodyVerdict(body, resources, nil, pageValidateRules)
	if readable {
		verdict.warn(pageRuleColumnBindings(body).Errors...)
		verdict.warn(pageRuleInsertedWidgetCaptionResourcesGrouped(body, explicit).Errors...)
		verdict.warn(pageRuleSchemaDepsCompleteness(body).Warnings...)
		verdict.warn(pageRuleContextAccessAwait(body).Warnings...)
	}
	return verdict
}

// pageBodyVerdict runs the rules both envelopes share. readable is false when a section or the resources
// argument cannot be read, which skips every other rule; missing markers skip only the section check.
func pageBodyVerdict(body, resources string, stored func() []string, rules []pageBodyRule) (verdict *PageValidationOutcomes, explicit *pageWriteResources, readable bool) {
	markers := pageRuleMarkerIntegrity(body)
	verdict = &PageValidationOutcomes{MarkersOK: markers.valid(), JSSyntaxOK: true, ContentOK: true, Errors: markers.Errors}
	var content pageRuleResult
	if markers.valid() {
		content = pageRuleMarkerContent(body)
	}
	if content.valid() {
		var problem string
		if explicit, problem = pageRuleParseResources(resources); problem != "" {
			content.fail(pageWriteInvalidResources)
		}
	}
	verdict.reject(content.Errors...)
	if !content.valid() {
		return verdict, nil, false
	}
	standard, inserted := pageRuleFieldLabelResources(body, explicit, stored)
	verdict.reject(standard.Errors...)
	verdict.reject(inserted.Errors...)
	verdict.warn(standard.Warnings...)
	for _, rule := range rules {
		verdict.reject(rule(body).Errors...)
	}
	return verdict, explicit, true
}

func (o *PageValidationOutcomes) valid() bool { return o.MarkersOK && o.JSSyntaxOK && o.ContentOK }

// reject adds content errors.
func (o *PageValidationOutcomes) reject(problems ...string) {
	if len(problems) > 0 {
		o.Errors = append(o.Errors, problems...)
		o.ContentOK = false
	}
}

func (o *PageValidationOutcomes) warn(warnings ...string) {
	o.Warnings = append(o.Warnings, warnings...)
}
