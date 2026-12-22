package creatio

import (
	"fmt"
	"slices"
	"strings"
)

// pageCheckProcessButton is RunProcessButtonConfig: one crt.RunBusinessProcessRequest of a page body.
type pageCheckProcessButton struct {
	ButtonName                   *string
	ProcessName                  *string
	ProcessRunType               *string
	ParameterCodes               []string
	RecordIdProcessParameterName *string
}

const pageCheckProcessRequest = "crt.RunBusinessProcessRequest"

// pageRuleRunProcessConfigs is RunProcessButtonConfigReader.Read; an unreadable body has no buttons.
func pageRuleRunProcessConfigs(body string) []pageCheckProcessButton {
	if !strings.Contains(body, pageCheckProcessRequest) {
		return nil
	}
	mobile := pageCheckIsMobile(body)
	text := body
	if !mobile {
		text, _ = readPageSection(body, "SCHEMA_VIEW_CONFIG_DIFF")
	}
	root, err := jdocParse(text, jdocLenient)
	if err != nil {
		return nil
	}
	if mobile {
		root, _ = root.property("viewConfigDiff")
	}
	return pageCheckProcessButtons(root, nil, nil)
}

func pageCheckProcessButtons(element *jdocElement, buttonName *string, found []pageCheckProcessButton) []pageCheckProcessButton {
	switch {
	case element == nil:
	case element.isArray():
		for _, item := range element.items {
			found = pageCheckProcessButtons(item, buttonName, found)
		}
	case element.isObject():
		if name := pageCheckButtonName(element); name != nil {
			buttonName = name
		}
		if pageCheckIs(pageCheckMemberText(element, "request"), pageCheckProcessRequest) {
			found = append(found, pageCheckProcessButtonOf(element, buttonName))
		}
		for _, member := range element.members {
			found = pageCheckProcessButtons(member.value, buttonName, found)
		}
	}
	return found
}

// pageCheckMemberText is a property's string value, nil when it is missing or not a string.
func pageCheckMemberText(element *jdocElement, name string) *string {
	value, ok := element.property(name)
	if !ok || !value.isString() {
		return nil
	}
	return value.getString()
}

// pageCheckButtonName is the name of a crt.Button or of an operation (an object with name and values).
func pageCheckButtonName(element *jdocElement) *string {
	_, isOperation := element.property("values")
	if !isOperation && !pageCheckIs(pageCheckMemberText(element, "type"), "crt.Button") {
		return nil
	}
	return pageCheckMemberText(element, "name")
}

func pageCheckProcessButtonOf(request *jdocElement, buttonName *string) pageCheckProcessButton {
	button := pageCheckProcessButton{ButtonName: buttonName, ParameterCodes: []string{}}
	params, ok := request.property("params")
	if !ok || !params.isObject() {
		return button
	}
	button.ProcessName = pageCheckMemberText(params, "processName")
	button.ProcessRunType = pageCheckMemberText(params, "processRunType")
	for _, name := range []string{"processParameters", "parameterMappings"} {
		if codes, ok := params.property(name); ok && codes.isObject() {
			for _, member := range codes.members {
				if !pageCheckBlank(member.name) {
					button.ParameterCodes = append(button.ParameterCodes, member.name)
				}
			}
		}
	}
	if code := pageCheckMemberText(params, "recordIdProcessParameterName"); code != nil && !pageCheckBlank(*code) {
		button.RecordIdProcessParameterName = code
		button.ParameterCodes = append(button.ParameterCodes, *code)
	}
	return button
}

// pageRuleRunProcessSignature is RunProcessButtonSignatureValidator.Validate: an error for codes the process
// does not have, or else warnings for codes it only returns.
func pageRuleRunProcessSignature(button pageCheckProcessButton, parameters []ProcessSignatureParameter) (string, []string) {
	directions := map[string]string{}
	var known []string
	for _, parameter := range parameters {
		if pageCheckBlank(parameter.Name) {
			continue
		}
		if _, seen := directions[parameter.Name]; !seen {
			known = append(known, parameter.Name)
		}
		directions[parameter.Name] = parameter.Direction
	}
	label := "a run-process button"
	if name := pageCheckOr(button.ButtonName); !pageCheckBlank(name) {
		label = fmt.Sprintf("run-process button '%s'", name)
	}
	var codes, unknown []string
	for _, code := range button.ParameterCodes {
		if slices.Contains(codes, code) {
			continue
		}
		codes = append(codes, code)
		if _, ok := directions[code]; !ok {
			unknown = append(unknown, code)
		}
	}
	if len(unknown) > 0 {
		return fmt.Sprintf("%s references parameter code(s) [%s] that do not exist on process '%s'. Valid parameter codes: [%s]. "+
			"The key must be the parameter CODE (the 'name' from get-process-signature), not its caption — "+
			"the platform silently drops values keyed by an unknown code.",
			label, strings.Join(unknown, ", "), pageCheckOr(button.ProcessName), strings.Join(known, ", ")), nil
	}
	var warnings []string
	for _, code := range codes {
		if direction := directions[code]; pageCheckIsWord(direction, "Output") || pageCheckIsWord(direction, "Internal") {
			warnings = append(warnings, fmt.Sprintf("%s maps a value to parameter '%s' whose direction is '%s'; the process will not receive it as an input.", label, code, direction))
		}
	}
	return "", warnings
}
