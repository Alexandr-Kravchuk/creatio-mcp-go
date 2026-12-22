package creatio

// update-page's command: clio's PageUpdateCommand.TryUpdatePage. The editable schema is resolved the way the
// page designer does (design package, parent hierarchy, a replacing schema created in the design package
// when the app does not own the page yet), the external-modification baseline is checked, the body is merged
// (append mode) and its parents checked against the inherited view, localizable strings are registered, and
// the schema is saved through ClientUnitSchemaDesignerService.SaveSchema.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

const (
	pageWriteResetScriptCacheRoute = "rest/WorkplaceService/ResetScriptCache"

	// pageWriteInvalidResources is clio's PageUpdateCommand.InvalidResourcesError.
	pageWriteInvalidResources = "resources must be a valid JSON object string"
	// PageWriteEscapeHatchHint is clio's ValidationEscapeHatchHint, appended by the MCP tools to a content failure.
	PageWriteEscapeHatchHint = " If this defect pre-exists on the page and is unrelated to your edit, re-run with validate=false."
	// pageWriteResourceCaptureWarning is clio's ResourceWorkspaceCaptureWarning.
	pageWriteResourceCaptureWarning = "Page resources were saved on the server; update-page does not capture your workspace source. " +
		"A push-workspace from stale metadata/resource XML can revert these changes. Preserve local edits, " +
		"capture the affected package with restore-workspace (pull-workspace), and review its schema metadata " +
		"and culture resource XML before pushing. For linked FSM workspaces, follow the workspace's capture instructions."
	pageMobileFailurePrefix = "Mobile page validation failed: "
	pageSlotFailurePrefix   = "Body places an element without a slot: "
	// The slots are checked on the body that would be written, so an append can meet an operation already stored.
	pageSlotAppendHint = " In append mode the index counts the stored body merged with your fragment: an operation already " +
		"stored on the page is fixed by appending the same operation with its propertyName, or by saving " +
		"the corrected get-page body in replace mode."
	pageConfigMergeAppendHint = "In append mode the page's stored viewModelConfigDiff/modelConfigDiff operations are kept and the new ones " +
		"are added after them, so if this merge is already in the stored body, save the page with mode replace to " +
		"fix or remove it."
	pageCaptionFailurePrefix = "Body contains inserted widget captions bound to unregistered localizable strings: "
)

// PageUpdateRequest is clio's PageUpdateOptions.
type PageUpdateRequest struct {
	SchemaName         string
	Body               string
	BodyFile           string
	DryRun             bool
	Resources          string
	OptionalProperties string
	Mode               string
	TargetPackageUID   string
	TargetSchemaUID    string
	Force              bool
	Validate           bool
	ExpectedChecksum   string
	// EnvironmentName / EnvironmentURI identify the target in the .clio-pages baseline, as clio's options do.
	EnvironmentName string
	EnvironmentURI  string

	expectedSchemaUID       string
	expectedSchemaAbsent    bool
	conditionalSchemaUID    string
	conditionalChecksum     string
	conditionalSchemaAbsent bool
	conditionalApplied      bool
	// conditionalDesignPackageUID matches a baseline that recorded no editable schema by its design package.
	conditionalDesignPackageUID string
	// detectionDidNotRun is the warning of a save nothing checks (clio's DetectionDidNotRunWarning).
	detectionDidNotRun string
	// saveOutcomeUnknown is true from sending SaveSchema until its answer is read: the write may have landed.
	saveOutcomeUnknown bool
	// NotifyDesignerPresence asks for the Designer Presence event after a real save; only update-page sends it.
	NotifyDesignerPresence bool
	// stored caches the resource keys of the target schema for the whole tool call.
	stored *pageStoredKeys
}

// ConditionalBaselineApplied reports that a selector-targeted save landed on the schema its baseline
// describes, so the baseline is refreshed after the save.
func (r *PageUpdateRequest) ConditionalBaselineApplied() bool { return r.conditionalApplied }

// PageUpdateResponse is clio's PageUpdateResponse.
type PageUpdateResponse struct {
	Success                bool                  `json:"success"`
	SchemaName             string                `json:"schemaName,omitempty"`
	BodyLength             int                   `json:"bodyLength"`
	DryRun                 bool                  `json:"dryRun"`
	Error                  string                `json:"error,omitempty"`
	ResourcesRegistered    int                   `json:"resourcesRegistered"`
	RegisteredResourceKeys []string              `json:"registeredResourceKeys,omitempty"`
	Warnings               []string              `json:"warnings,omitempty"`
	AppendProjection       *PageAppendProjection `json:"appendProjection,omitempty"`
	Page                   *PageMetadata         `json:"page,omitempty"`
	Conflict               bool                  `json:"conflict,omitempty"`
	ConflictDetails        *PageConflictDetails  `json:"conflictDetails,omitempty"`
	NewChecksum            string                `json:"newChecksum,omitempty"`
	NewModifiedOn          string                `json:"newModifiedOn,omitempty"`
	SavedSchemaUID         string                `json:"savedSchemaUId,omitempty"`
	// Digest is set by the MCP tool on a successful real save only (ENG-103023).
	Digest *PageWriteDigest `json:"digest,omitempty"`

	// ContentValidationFailure marks a failure of the skippable content rules (clio's flag of the same name).
	ContentValidationFailure bool `json:"-"`
}

// PageConflictDetails is clio's PageConflictDetails.
type PageConflictDetails struct {
	Reason            string `json:"reason"`
	ExpectedChecksum  string `json:"expectedChecksum,omitempty"`
	ActualChecksum    string `json:"actualChecksum,omitempty"`
	ExpectedSchemaUID string `json:"expectedSchemaUId,omitempty"`
	ActualSchemaUID   string `json:"actualSchemaUId,omitempty"`
	ModifiedOn        string `json:"modifiedOn,omitempty"`
}

// MarkDryRunFailure is clio's PageUpdateResponse.MarkDryRunFailure.
func (r *PageUpdateResponse) MarkDryRunFailure(dryRun bool, schemaName string) {
	if r.Success || !dryRun {
		return
	}
	r.DryRun = true
	if r.SchemaName == "" {
		r.SchemaName = schemaName
	}
}

type pageWriteContext struct {
	schemaName        string
	editableUID       string
	designPackageUID  string
	createReplacing   bool
	parentSchemaUID   string
	parentSchemaName  string
	templateSchemaUID string
	mobile            bool
	knownType         bool
	hierarchy         []pageLayer
	// inherited are the schemas the written body layers over, nearest first, once something has read them.
	inherited []pageLayer
}

func pageUpdateFailure(text string) PageUpdateResponse { return PageUpdateResponse{Error: text} }

// PageWriteLoadBody is clio's PageUpdateBodyLoader.TryResolveBody: body-file is read only when body is blank.
func PageWriteLoadBody(body, bodyFile string) (string, string) {
	if strings.TrimSpace(body) != "" || strings.TrimSpace(bodyFile) == "" {
		return body, ""
	}
	info, err := os.Stat(bodyFile)
	if err != nil || info.IsDir() {
		return "", "File not found: " + bodyFile
	}
	content, err := os.ReadFile(bodyFile)
	if err != nil {
		return "", fmt.Sprintf("Cannot read %s: %s", bodyFile, err.Error())
	}
	return pageWriteDecodeText(content), ""
}

// pageWriteDecodeText is File.ReadAllText: a UTF-8 (or UTF-16 with BOM) file without its byte-order mark.
func pageWriteDecodeText(content []byte) string {
	return pageValidateDecode(content)
}

// UpdatePage is clio's PageUpdateCommand.TryUpdatePage.
func (c *Client) UpdatePage(ctx context.Context, request *PageUpdateRequest) PageUpdateResponse {
	response := c.updatePageCore(ctx, request)
	response.MarkDryRunFailure(request.DryRun, request.SchemaName)
	return response
}

func (c *Client) updatePageCore(ctx context.Context, request *PageUpdateRequest) (response PageUpdateResponse) {
	defer func() {
		if recovered := recover(); recovered != nil {
			response = pageUpdateFailure(pageWriteRecoveredText(recovered))
		}
	}()
	body, problem := PageWriteLoadBody(request.Body, request.BodyFile)
	if problem != "" {
		return pageUpdateFailure(problem)
	}
	request.Body = pageWriteChartPreprocess(body)
	if strings.TrimSpace(request.SchemaName) == "" {
		return pageUpdateFailure("schemaName is required")
	}
	if strings.TrimSpace(request.Body) == "" {
		return pageUpdateFailure("body is required and must not be empty. Reuse the get-page body (CLI: raw.body; MCP: the contents of the file at files.bodyFile) instead of bundle or viewConfig fragments.")
	}
	resources, problem := pageRuleParseResources(request.Resources)
	if problem != "" {
		return pageUpdateFailure(pageWriteInvalidResources)
	}
	optionalProperties, problem := pageWriteParseOptionalProperties(request.OptionalProperties)
	if problem != "" {
		return pageUpdateFailure(problem)
	}
	context_, failure := c.pageWriteResolveContext(ctx, request)
	if failure != nil {
		return *failure
	}
	if failure := c.pageWriteCheckExternal(ctx, request, context_); failure != nil {
		return *failure
	}
	stored := func() []string {
		return request.stored.read(request.keyTarget(), func() ([]string, error) { return c.pageStoredKeysOf(ctx, context_) })
	}
	if failure := pageWriteValidateInput(request, context_.mobile, resources, stored); failure != nil {
		return *failure
	}
	if request.DryRun {
		return c.pageWriteDryRun(ctx, request, context_, resources, optionalProperties, stored)
	}
	return c.pageWriteSave(ctx, request, context_, resources, optionalProperties)
}

// pageWriteRecoveredText turns a recovered applier fault or panic into the exception text clio surfaces.
func pageWriteRecoveredText(recovered any) string {
	switch value := recovered.(type) {
	case applierFault:
		return value.message
	case error:
		return value.Error()
	}
	return fmt.Sprint(recovered)
}

func pageWriteIsAppend(request *PageUpdateRequest) bool {
	return strings.EqualFold(request.Mode, "append")
}

// pageWriteContentFailure marks a failure of a rule that validate=false skips; the tool adds the hint.
func pageWriteContentFailure(prefix string, problems []string) *PageUpdateResponse {
	failure := pageUpdateFailure(prefix + strings.Join(problems, "; "))
	failure.ContentValidationFailure = true
	return &failure
}

// pageWriteValidateInput is PageUpdateCommand.ValidateInput: a structural floor that runs even with
// validate=false, because a body without markers would save and never be readable again, then the content rules
// the command checks itself.
func pageWriteValidateInput(request *PageUpdateRequest, mobile bool, resources *pageWriteResources, stored func() []string) *PageUpdateResponse {
	refuse := func(prefix string, verdict pageRuleResult) *PageUpdateResponse {
		failure := pageUpdateFailure(prefix + strings.Join(verdict.Errors, "; "))
		return &failure
	}
	if mobile {
		if structure := pageRuleMobileBodyStructure(request.Body); !structure.valid() {
			return refuse(pageMobileFailurePrefix, structure)
		}
		if !request.Validate {
			return nil
		}
		if content := pageRuleMobileBody(request.Body); !content.valid() {
			return pageWriteContentFailure(pageMobileFailurePrefix, content.Errors)
		}
		return nil
	}
	if pageWriteIsAppend(request) {
		if fragment := pageRuleAppendFragmentIsRecognizable(request.Body); !fragment.valid() {
			return refuse("Append body carries no recognizable page section: ", fragment)
		}
	} else if markers := pageRuleMarkerIntegrity(request.Body); !markers.valid() {
		return refuse("Body is missing required marker pairs: ", markers)
	}
	if syntax := pageRuleJsSyntax(request.Body); !syntax.valid() {
		return refuse("Body contains invalid JavaScript syntax: ", syntax)
	}
	if !request.Validate {
		return nil
	}
	if handlers := pageRuleHandlerStructure(request.Body); !handlers.valid() {
		return pageWriteContentFailure("Body contains invalid handlers: ", handlers.Errors)
	}
	standard, inserted := pageRuleFieldLabelResources(request.Body, resources, stored)
	if !standard.valid() {
		return pageWriteContentFailure("Body contains invalid form field bindings: ", standard.Errors)
	}
	if !inserted.valid() {
		return pageWriteContentFailure("Body contains inserted field controls without required bindings or resources: ", inserted.Errors)
	}
	if placement := pageRuleValidatorBindingPlacement(request.Body); !placement.valid() {
		return pageWriteContentFailure("Body contains invalid validator bindings: ", placement.Errors)
	}
	return nil
}

// pageWriteResolveContext is TryResolveContext / TryResolveEditableSchemaContext.
func (c *Client) pageWriteResolveContext(ctx context.Context, request *PageUpdateRequest) (*pageWriteContext, *PageUpdateResponse) {
	fail := func(text string) (*pageWriteContext, *PageUpdateResponse) {
		failure := pageUpdateFailure(text)
		return nil, &failure
	}
	if strings.TrimSpace(request.TargetSchemaUID) != "" {
		return &pageWriteContext{schemaName: request.SchemaName, editableUID: request.TargetSchemaUID,
			templateSchemaUID: request.TargetSchemaUID, mobile: pageWriteIsMobileBody(request.Body), knownType: true}, nil
	}
	row, problem := c.pageWriteSysSchemaRow(ctx, request.SchemaName)
	if problem != "" {
		return fail(problem)
	}
	rawUID := rowText(row, "UId")
	if strings.TrimSpace(rawUID) == "" {
		return fail(fmt.Sprintf("Schema '%s' metadata is missing UId", request.SchemaName))
	}
	designPackageUID := strings.TrimSpace(request.TargetPackageUID)
	if designPackageUID == "" {
		uid, err := c.pageWriteDesignPackage(ctx, rawUID)
		if err != nil {
			return fail(fmt.Sprintf("Failed to resolve design package for '%s': %s", request.SchemaName, err.Error()))
		}
		if strings.TrimSpace(uid) == "" {
			return fail(fmt.Sprintf("Failed to resolve design package for '%s': no package returned", request.SchemaName))
		}
		designPackageUID = uid
	} else {
		designPackageUID = request.TargetPackageUID
	}
	hierarchy, err := c.pageLayers(ctx, rawUID, designPackageUID)
	if err != nil {
		return fail(pageWriteHierarchyHint(fmt.Sprintf("Failed to load hierarchy for '%s': %s", request.SchemaName, err.Error())))
	}
	if len(hierarchy) == 0 {
		return fail(fmt.Sprintf("Schema '%s' hierarchy is empty", request.SchemaName))
	}
	head := hierarchy[0]
	mobile, known := false, false
	if head.SchemaType != nil && (*head.SchemaType == pageSchemaTypeWeb || *head.SchemaType == pageSchemaTypeMobile) {
		mobile, known = *head.SchemaType == pageSchemaTypeMobile, true
	} else {
		mobile = pageWriteIsMobileBody(request.Body)
	}
	root := head
	for index := len(hierarchy) - 1; index >= 0; index-- {
		if strings.EqualFold(hierarchy[index].Name, request.SchemaName) {
			for _, candidate := range hierarchy {
				if strings.EqualFold(candidate.UID, hierarchy[index].UID) {
					root = candidate
					break
				}
			}
			break
		}
	}
	editableUID, createReplacing := head.UID, false
	if !strings.EqualFold(head.PackageUID, designPackageUID) {
		existing := c.pageWriteSchemaInPackage(ctx, request.SchemaName, designPackageUID)
		if strings.TrimSpace(existing) == "" {
			editableUID, createReplacing = schemaWriteNewGUID(), true
		} else {
			editableUID = existing
		}
	}
	if createReplacing && mobile && (head.Body == nil || strings.TrimSpace(*head.Body) == "") {
		return fail(fmt.Sprintf("Refusing to write mobile page '%s': this would create a REPLACING schema in design package '%s' and leave the "+
			"empty base schema '%s' in package '%s' unrendered — the Creatio Mobile app loads that empty base and crashes. Pass "+
			"target-schema-uid=%s to write the body into the base schema, or create the page directly in the design package.",
			request.SchemaName, designPackageUID, head.UID, head.PackageName, head.UID))
	}
	result := &pageWriteContext{schemaName: request.SchemaName, editableUID: editableUID, designPackageUID: designPackageUID,
		createReplacing: createReplacing, parentSchemaName: root.Name, mobile: mobile, knownType: known}
	if createReplacing {
		result.parentSchemaUID = root.UID
		result.templateSchemaUID = root.UID
	} else {
		result.templateSchemaUID = editableUID
		result.hierarchy = hierarchy
	}
	return result, nil
}

func pageWriteHierarchyHint(message string) string {
	if strings.Contains(strings.ToLower(message), "eng-94418") {
		return message
	}
	if strings.Contains(strings.ToLower(message), strings.ToLower("Incorrect syntax near ')'")) {
		return message + pageHierarchyRecoveryHint
	}
	return message
}

// pageWriteSysSchemaRow is PageSchemaMetadataHelper.QuerySysSchemaRow for the UId of a client-unit schema.
func (c *Client) pageWriteSysSchemaRow(ctx context.Context, schemaName string) (map[string]json.RawMessage, string) {
	rows, err := c.pageRows(ctx, map[string]any{
		"rootSchemaName": "SysSchema", "operationType": 0,
		"filters": map[string]any{"filterType": 6, "logicalOperation": 0, "isEnabled": true, "trimDateTimeParameterToDate": false,
			"items": map[string]any{
				"filter0": comparisonFilter("Name", schemaName, 1, 3),
				"filter1": comparisonFilter("ManagerName", clientUnitSchemaManagerName, 1, 3),
			}},
		"columns":  map[string]any{"items": map[string]any{"UId": map[string]any{"expression": map[string]any{"expressionType": 0, "columnPath": "UId"}}}},
		"rowCount": 1,
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "SelectQuery failed:") {
			return nil, "Failed to query schema metadata"
		}
		if message, ok := c.metadataSelectFailure(err); ok {
			return nil, message
		}
		return nil, err.Error()
	}
	if len(rows) == 0 {
		return nil, fmt.Sprintf("Schema '%s' not found", schemaName)
	}
	return rows[0], ""
}

// pageWriteSchemaRowByUID is QuerySysSchemaRowByUId with the Checksum and ModifiedOn columns.
func (c *Client) pageWriteSchemaRowByUID(ctx context.Context, schemaUID string) (map[string]json.RawMessage, string) {
	column := func(path string) map[string]any {
		return map[string]any{"expression": map[string]any{"expressionType": 0, "columnPath": path}}
	}
	rows, err := c.pageRows(ctx, map[string]any{
		"rootSchemaName": "SysSchema", "operationType": 0,
		"filters": map[string]any{"filterType": 6, "logicalOperation": 0, "isEnabled": true, "items": map[string]any{
			"byUId":     pageWriteGUIDEquals("UId", schemaUID),
			"byManager": schemaWriteTextEquals("ManagerName", clientUnitSchemaManagerName),
		}},
		"columns":  map[string]any{"items": map[string]any{"Checksum": column("Checksum"), "ModifiedOn": column("ModifiedOn")}},
		"rowCount": 1,
	})
	if err != nil {
		if strings.HasPrefix(err.Error(), "SelectQuery failed:") {
			return nil, "Failed to query schema metadata"
		}
		if message, ok := c.metadataSelectFailure(err); ok {
			return nil, message
		}
		return nil, err.Error()
	}
	if len(rows) == 0 {
		return nil, fmt.Sprintf("Schema '%s' not found", schemaUID)
	}
	return rows[0], ""
}

func pageWriteGUIDEquals(column, value string) map[string]any {
	return map[string]any{"filterType": 1, "comparisonType": 3, "isEnabled": true,
		"leftExpression": map[string]any{"expressionType": 0, "columnPath": column},
		"rightExpression": map[string]any{"expressionType": 2,
			"parameter": map[string]any{"dataValueType": 0, "value": value}}}
}

// pageWriteSchemaInPackage is PageSchemaMetadataHelper.FindExistingSchemaInPackage: a failed lookup counts as
// absent.
func (c *Client) pageWriteSchemaInPackage(ctx context.Context, schemaName, packageUID string) string {
	if strings.TrimSpace(schemaName) == "" || strings.TrimSpace(packageUID) == "" {
		return ""
	}
	rows, err := c.pageRows(ctx, map[string]any{
		"rootSchemaName": "SysSchema", "operationType": 0,
		"filters": map[string]any{"filterType": 6, "logicalOperation": 0, "isEnabled": true, "items": map[string]any{
			"byName":    schemaWriteTextEquals("Name", schemaName),
			"byManager": schemaWriteTextEquals("ManagerName", clientUnitSchemaManagerName),
			"byPackage": pageWriteGUIDEquals("SysPackage.UId", packageUID),
		}},
		"columns":  map[string]any{"items": map[string]any{"UId": map[string]any{"expression": map[string]any{"expressionType": 0, "columnPath": "UId"}}}},
		"rowCount": 1,
	})
	if err != nil || len(rows) == 0 {
		return ""
	}
	return rowText(rows[0], "UId")
}

// pageWriteDesignPackage is PageDesignerHierarchyClient.GetDesignPackageUId, which fails loudly.
func (c *Client) pageWriteDesignPackage(ctx context.Context, schemaUID string) (string, error) {
	body, _ := json.Marshal(map[string]any{"schemaUId": schemaUID, "userLevelSchema": false})
	payload, err := c.callService(ctx, serviceCall{Route: "ServiceModel/ApplicationPackagesService.svc/GetDesignPackageUId", Body: body, Timeout: pageCallTimeout})
	if err != nil {
		return "", err
	}
	response, err := parseJNode(payload)
	if err != nil || !response.isObject() {
		return "", errors.New(pageWriteNewtonsoftParseError(payload, err))
	}
	if success := response.get("success"); success == nil || success.kind != jkBool || !success.flag {
		detail := ""
		for _, key := range []string{"errorInfo", "message", "error"} {
			if value := response.get(key); value != nil && value.kind != jkNull {
				detail = pageWriteJTokenText(value)
				break
			}
		}
		if strings.TrimSpace(detail) == "" {
			return "", errors.New("Failed to resolve design package")
		}
		return "", fmt.Errorf("Failed to resolve design package: %s", detail)
	}
	uid := pageWriteTokenText(response.get("uId"))
	if strings.TrimSpace(uid) == "" {
		return "", errors.New("Design package response did not return a uId")
	}
	return uid, nil
}

// pageWriteJTokenText is Newtonsoft's JToken.ToString(): a string as itself, a container indented.
func pageWriteJTokenText(node *jnode) string {
	if node.isObject() || node.isArray() {
		return newtonsoftIndented(node)
	}
	return pageWriteTokenText(node)
}

func pageWriteSchemaUIDsMatch(recorded, resolved string) bool {
	if strings.TrimSpace(recorded) == "" || strings.TrimSpace(resolved) == "" {
		return false
	}
	left, right := normalizeGUID(recorded), normalizeGUID(resolved)
	if left != "" && right != "" {
		return left == right
	}
	return strings.EqualFold(recorded, resolved)
}

// pageWriteCheckExternal is TryCheckForExternalModification (with PromoteConditionalBaselineWhenTargetMatches).
func (c *Client) pageWriteCheckExternal(ctx context.Context, request *PageUpdateRequest, context_ *pageWriteContext) *PageUpdateResponse {
	if pageWriteSchemaUIDsMatch(request.conditionalSchemaUID, context_.editableUID) ||
		pageWriteSchemaUIDsMatch(request.conditionalDesignPackageUID, context_.designPackageUID) {
		request.conditionalApplied = true
		if strings.TrimSpace(request.ExpectedChecksum) == "" {
			request.ExpectedChecksum = request.conditionalChecksum
			request.expectedSchemaUID = request.conditionalSchemaUID
			request.expectedSchemaAbsent = request.conditionalSchemaAbsent
		}
	}
	if request.Force {
		return nil
	}
	hasChecksum := strings.TrimSpace(request.ExpectedChecksum) != ""
	if !hasChecksum && !request.expectedSchemaAbsent {
		return nil
	}
	conflict := func(details PageConflictDetails) *PageUpdateResponse {
		return &PageUpdateResponse{Conflict: true, ConflictDetails: &details, SchemaName: request.SchemaName,
			Error: fmt.Sprintf("Page schema '%s' was modified outside this session (external modification detected). Do NOT retry with the same body. "+
				"Re-run get-page for this schema, re-apply your change on top of the fresh body, then retry. Re-sending this response's actualChecksum "+
				"as the checksum argument is NOT a resolution - it discards the external change exactly like force=true and needs the same explicit "+
				"user confirmation. Use force=true ONLY after the user explicitly confirms overwriting the external changes.", request.SchemaName)}
	}
	if request.expectedSchemaAbsent {
		if context_.createReplacing {
			return nil
		}
		return conflict(PageConflictDetails{Reason: "schema-created-externally", ExpectedChecksum: request.ExpectedChecksum, ActualSchemaUID: context_.editableUID})
	}
	if context_.createReplacing {
		return conflict(PageConflictDetails{Reason: "schema-deleted-externally", ExpectedChecksum: request.ExpectedChecksum, ExpectedSchemaUID: request.expectedSchemaUID})
	}
	if strings.TrimSpace(request.expectedSchemaUID) != "" && !pageWriteSchemaUIDsMatch(request.expectedSchemaUID, context_.editableUID) {
		return conflict(PageConflictDetails{Reason: "schema-uid-mismatch", ExpectedChecksum: request.ExpectedChecksum,
			ExpectedSchemaUID: request.expectedSchemaUID, ActualSchemaUID: context_.editableUID})
	}
	expectedUID := request.expectedSchemaUID
	if expectedUID == "" {
		expectedUID = context_.editableUID
	}
	row, _ := c.pageWriteSchemaRowByUID(ctx, context_.editableUID)
	if row == nil {
		return conflict(PageConflictDetails{Reason: "schema-deleted-externally", ExpectedChecksum: request.ExpectedChecksum, ExpectedSchemaUID: expectedUID})
	}
	actual := rowText(row, "Checksum")
	if strings.TrimSpace(actual) == "" {
		return nil
	}
	if actual != request.ExpectedChecksum {
		return conflict(PageConflictDetails{Reason: "checksum-mismatch", ExpectedChecksum: request.ExpectedChecksum, ActualChecksum: actual,
			ExpectedSchemaUID: expectedUID, ActualSchemaUID: context_.editableUID, ModifiedOn: rowText(row, "ModifiedOn")})
	}
	return nil
}

// pageWriteGetSchema is TryGetSchema: the designer schema without its hierarchy.
func (c *Client) pageWriteGetSchema(ctx context.Context, schemaUID string) (*jnode, string) {
	body, _ := json.Marshal(map[string]any{"schemaUId": schemaUID, "useFullHierarchy": false})
	payload, err := c.callService(ctx, serviceCall{Route: pageWriteGetDesignerRoute, Body: body, Timeout: pageCallTimeout,
		Limit: schemaWriteResponseBytes})
	if err != nil {
		panic(err)
	}
	response, err := parseJNode(payload)
	if err != nil || !response.isObject() {
		panic(errors.New(pageWriteNewtonsoftParseError(payload, err)))
	}
	schema := response.get("schema")
	if success := response.get("success"); success == nil || success.kind != jkBool || !success.flag || !schema.isObject() {
		if message := response.get("errorInfo").get("message"); message != nil && message.kind != jkNull {
			return nil, pageWriteJTokenText(message)
		}
		return nil, fmt.Sprintf("Failed to load schema '%s'", schemaUID)
	}
	return schema, ""
}

type pageWritePrepared struct {
	schema     *jnode
	body       string
	projection *PageAppendProjection
	registered []string
	// downgrades and inert are advisories about the body; merges its config merges against the parent schemas.
	downgrades, inert []string
	merges            pageRuleResult
	// caption is the failure that blocks a save and only warns on a dry run.
	caption string
}

// pageWritePrepare is TryPrepareWrite: load the schema to save, resolve the body, check it as it would be
// written and merge the localizable strings. A dry run and a save differ only in what they do with the result.
func (c *Client) pageWritePrepare(ctx context.Context, request *PageUpdateRequest, context_ *pageWriteContext,
	resources *pageWriteResources, optionalProperties *jnode) (*pageWritePrepared, *PageUpdateResponse) {
	template, problem := c.pageWriteGetSchema(ctx, context_.templateSchemaUID)
	if problem != "" {
		failure := pageUpdateFailure(problem)
		return nil, &failure
	}
	schema := template
	if context_.createReplacing {
		schema = pageWriteReplacingSchema(template, context_)
	}
	body := request.Body
	var projection *PageAppendProjection
	if pageWriteIsAppend(request) {
		current := pageWriteTokenText(schema.get("body"))
		if strings.TrimSpace(current) == "" {
			// GH-1839 (clio 8.1.0.142): an empty stored body (every page create-page makes without an entity) is
			// merged as the empty page body; the fragment used to be saved verbatim as the whole body.
			name := request.SchemaName
			if node := schema.get("name"); node != nil && node.kind != jkNull {
				name = pageWriteTokenText(node)
			}
			current = pageWriteEmptyReplacingBody(name, context_.mobile)
			if !context_.mobile {
				current = pageWriteAdoptSchemaHeader(current, request.Body)
			}
		}
		{
			merged, mergedProjection, message, fullConfig := pageWriteMergeBodies(current, request.Body)
			if message != "" {
				text := "Append merge failed: " + message + " [hint: the body must contain valid marker pairs with new viewConfigDiff/handlers operations. See docs://mcp/guides/page-modification.]"
				if fullConfig {
					text = message + " [hint: see docs://mcp/guides/page-modification for the append diff-form contract.]"
				}
				failure := pageUpdateFailure(text)
				return nil, &failure
			}
			body, projection = merged, mergedProjection
		}
		if request.Validate && !pageWriteIsMobileBody(body) {
			if references := pageRuleCustomValidatorReferences(body); !references.valid() {
				return nil, pageWriteContentFailure("Body contains unresolved custom validator references: ", references.Errors)
			}
		}
	}
	if failure := c.pageWriteCheckPlacement(ctx, request, body, context_); failure != nil {
		return nil, failure
	}
	prepared := &pageWritePrepared{schema: schema, body: body, projection: projection,
		downgrades: pageRuleInsertDowngrades(pageWriteTokenText(schema.get("body")), body), inert: pageRuleInertOperations(body),
		merges: c.pageWriteConfigMerges(ctx, body, context_)}
	schema.set("body", newString(body))
	if optionalProperties != nil {
		pageWriteMergeOptionalProperties(schema, optionalProperties)
	}
	readBound := pageRuleViewModelPaths
	if context_.mobile {
		readBound = pageRuleMobileViewModelPaths
	}
	cleaned, registered := pageWriteCleanAndMerge(schema.get("localizableStrings"), resources, pageWriteOrderedBodyKeys(body),
		&readBound(body).pageRuleSet)
	schema.set("localizableStrings", cleaned)
	if len(registered) > 0 {
		prepared.registered = registered
	}
	if request.Validate && !context_.mobile {
		captions := pageRuleInsertedWidgetCaptionsRegistered(body, context_.resolvableKeys(schema.get("localizableStrings")), pageRuleViewModelPaths(body).keys)
		if !captions.valid() {
			prepared.caption = pageCaptionFailurePrefix + strings.Join(captions.Errors, "; ")
		}
	}
	return prepared, nil
}

// pageWriteCheckPlacement checks where the body places its elements: a slot for every placement (mobile bodies
// too), then the parents of a web body.
func (c *Client) pageWriteCheckPlacement(ctx context.Context, request *PageUpdateRequest, body string, context_ *pageWriteContext) *PageUpdateResponse {
	if slots := pageRulePlacementSlots(body); !slots.valid() {
		text := pageSlotFailurePrefix + strings.Join(slots.Errors, "; ")
		if pageWriteIsAppend(request) {
			text += pageSlotAppendHint
		}
		failure := pageUpdateFailure(text)
		return &failure
	}
	c.pageWriteValidateParents(ctx, body, context_)
	return nil
}

// pageWriteConfigMerges is DetectUnresolvedConfigMerges. A check that could not run must not fail the save, and
// must not look like a clean result either.
func (c *Client) pageWriteConfigMerges(ctx context.Context, body string, context_ *pageWriteContext) (report pageRuleResult) {
	if context_.mobile || pageWriteIsMobileBody(body) {
		return report
	}
	var err error
	func() {
		defer pageRecoverError(&err)
		report, err = pageRuleUnresolvedMerges(body, func() (bodies []string, err error) {
			defer pageRecoverError(&err)
			for _, layer := range c.pageWriteInherited(ctx, context_) {
				bodies = append(bodies, pageCheckOr(layer.Body))
			}
			return bodies, nil
		})
	}()
	if err != nil {
		reason := "Exception"
		if text := DataWriteUntrusted(err.Error()); text != nil {
			reason = *text
		}
		return pageRuleResult{Warnings: []string{"Could not check whether the viewModelConfigDiff/modelConfigDiff merges resolve against the parent schemas, " +
			"so a merge whose path does not exist would not be reported: " + reason}}
	}
	return report
}

// pageWriteReplacingSchema is BuildNewReplacingSchemaDto: the parent's schema cloned into a new replacing
// schema in the design package with an empty body.
func pageWriteReplacingSchema(template *jnode, context_ *pageWriteContext) *jnode {
	original := pageWriteTokenText(template.get("name"))
	if template.get("name") == nil || template.get("name").kind == jkNull {
		original = context_.schemaName
	}
	dto := template.clone()
	dto.set("uId", newString(context_.editableUID))
	dto.set("name", newString(original))
	dto.set("isReadOnly", newBool(false))
	dto.set("extendParent", newBool(true))
	if strings_ := template.get("localizableStrings"); strings_ != nil && strings_.kind != jkNull {
		dto.set("localizableStrings", strings_.clone())
	} else {
		dto.set("localizableStrings", newArray())
	}
	pkg := newObject()
	pkg.set("uId", pageWriteNullableString(context_.designPackageUID))
	pkg.set("name", newString(""))
	dto.set("package", pkg)
	parent := newObject()
	parent.set("uId", pageWriteNullableString(context_.parentSchemaUID))
	parentName := context_.parentSchemaName
	if parentName == "" {
		parentName = original
	}
	parent.set("name", newString(parentName))
	dto.set("parent", parent)
	dto.set("body", newString(pageWriteEmptyReplacingBody(original, context_.mobile)))
	return dto
}

func pageWriteEmptyReplacingBody(schemaName string, mobile bool) string {
	if mobile {
		return "{\n\t\"viewConfigDiff\": [],\n\t\"viewModelConfigDiff\": [],\n\t\"modelConfigDiff\": []\n}"
	}
	return "define(\"" + schemaName + "\", /**SCHEMA_DEPS*/[]/**SCHEMA_DEPS*/, function/**SCHEMA_ARGS*/()/**SCHEMA_ARGS*/ {\n" +
		"\treturn {\n" +
		"\t\tviewConfigDiff: /**SCHEMA_VIEW_CONFIG_DIFF*/[]/**SCHEMA_VIEW_CONFIG_DIFF*/,\n" +
		"\t\tviewModelConfigDiff: /**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/,\n" +
		"\t\tmodelConfigDiff: /**SCHEMA_MODEL_CONFIG_DIFF*/[]/**SCHEMA_MODEL_CONFIG_DIFF*/,\n" +
		"\t\thandlers: /**SCHEMA_HANDLERS*/[]/**SCHEMA_HANDLERS*/,\n" +
		"\t\tconverters: /**SCHEMA_CONVERTERS*/{}/**SCHEMA_CONVERTERS*/,\n" +
		"\t\tvalidators: /**SCHEMA_VALIDATORS*/{}/**SCHEMA_VALIDATORS*/\n" +
		"\t};\n" +
		"});"
}

// pageWriteMergeOptionalProperties is MergeOptionalProperties: keyed case-insensitively, incoming wins, the
// first occurrence keeps its position.
func pageWriteMergeOptionalProperties(schema, incoming *jnode) {
	order := []string{}
	merged := map[string]*jnode{}
	add := func(list *jnode) {
		if !list.isArray() {
			return
		}
		for _, item := range list.items {
			key := ""
			if item.isObject() {
				key = pageWriteTokenText(item.get("key"))
			}
			if strings.TrimSpace(key) == "" {
				continue
			}
			folded := strings.ToLower(key)
			if _, seen := merged[folded]; !seen {
				order = append(order, folded)
			}
			merged[folded] = item
		}
	}
	add(schema.get("optionalProperties"))
	add(incoming)
	result := newArray()
	for _, key := range order {
		result.items = append(result.items, merged[key])
	}
	schema.set("optionalProperties", result)
}

// pageWriteValidateParents is TryValidateParents: an insert, move or set naming a parent is applied over the
// view inherited from the parent schemas; an unresolved parent is the differ's fault, which ends the write.
func (c *Client) pageWriteValidateParents(ctx context.Context, body string, context_ *pageWriteContext) {
	if context_.mobile {
		return
	}
	candidate := pageRuleReadDiff(body)
	places := slices.ContainsFunc(candidate.items, func(item *jnode) bool {
		return item.isObject() && slices.Contains([]string{"insert", "move", "set"}, pageCheckOr(pageCheckField(item, "operation"))) &&
			(!pageCheckEmptyText(pageCheckField(item, "parentName")) || !pageCheckEmptyText(pageCheckField(item, "nameTo")))
	})
	if !places {
		return
	}
	applier := newJSONDiffApplier()
	view := newArray()
	for _, part := range slices.Backward(c.pageWriteInherited(ctx, context_)) {
		if part.Body == nil || strings.TrimSpace(*part.Body) == "" {
			continue
		}
		view = applier.apply(view, pageRuleReadDiff(*part.Body), &applierOptions{applyMoveIfIndirectParentMoved: part.SchemaVersion >= 1})
	}
	applier.apply(view, candidate, &applierOptions{rejectUnresolvedParents: true})
}

// pageWriteInherited is GetInheritedHierarchy: the schemas the written body layers over, nearest first. It is
// read once per write; the parent check and the merge check both need it. A failed read panics.
func (c *Client) pageWriteInherited(ctx context.Context, context_ *pageWriteContext) []pageLayer {
	if context_.inherited != nil {
		return context_.inherited
	}
	uid := context_.editableUID
	if context_.createReplacing {
		uid = context_.templateSchemaUID
	}
	hierarchy := context_.hierarchy
	if hierarchy == nil {
		packageUID, err := context_.designPackageUID, error(nil)
		if packageUID == "" {
			packageUID, err = c.pageWriteDesignPackage(ctx, uid)
		}
		if err == nil {
			hierarchy, err = c.pageLayers(ctx, uid, packageUID)
		}
		if err != nil {
			panic(err)
		}
	}
	if len(hierarchy) == 0 {
		panic(errors.New("Cannot read the page's parent schemas: page hierarchy is unavailable."))
	}
	inherited := hierarchy
	if !context_.createReplacing {
		own := pageLayerIndex(hierarchy, uid)
		if own < 0 {
			panic(errors.New("Cannot read the page's parent schemas: target schema is missing from the hierarchy."))
		}
		inherited = hierarchy[own+1:]
	}
	context_.inherited = append([]pageLayer{}, inherited...)
	return context_.inherited
}

// pageWriteDryRun is TryCompleteDryRun. What would block the save is a warning here: a dry run says what would
// happen.
func (c *Client) pageWriteDryRun(ctx context.Context, request *PageUpdateRequest, context_ *pageWriteContext,
	resources *pageWriteResources, optionalProperties *jnode, stored func() []string) PageUpdateResponse {
	if !pageWriteIsAppend(request) {
		if failure := c.pageWriteCheckPlacement(ctx, request, request.Body, context_); failure != nil {
			return *failure
		}
		response := pageWriteSuccess(request, true, nil)
		if request.Validate && !context_.mobile {
			response.Warnings = pageRuleInsertedWidgetCaptionResources(request.Body, resources, stored).Errors
		}
		merges := c.pageWriteConfigMerges(ctx, request.Body, context_)
		response.Warnings = pageJoinWarnings(response.Warnings, pageRuleInertOperations(request.Body), merges.Errors, merges.Warnings)
		return response
	}
	prepared, failure := c.pageWritePrepare(ctx, request, context_, resources, optionalProperties)
	if failure != nil {
		return *failure
	}
	response := pageWriteSuccess(request, true, nil)
	response.AppendProjection = prepared.projection
	var caption, hint []string
	if prepared.caption != "" {
		caption = []string{prepared.caption}
	}
	if len(prepared.merges.Errors) > 0 {
		hint = []string{pageConfigMergeAppendHint}
	}
	response.Warnings = pageJoinWarnings(caption, pageWriteProjectedLoss(prepared.projection), prepared.downgrades, prepared.inert,
		prepared.merges.Errors, prepared.merges.Warnings, hint)
	return response
}

// pageJoinWarnings is CombineWarnings: nil when there are none.
func pageJoinWarnings(groups ...[]string) []string { return slices.Concat(groups...) }

func (c *Client) pageWriteSave(ctx context.Context, request *PageUpdateRequest, context_ *pageWriteContext,
	resources *pageWriteResources, optionalProperties *jnode) PageUpdateResponse {
	prepared, failure := c.pageWritePrepare(ctx, request, context_, resources, optionalProperties)
	if failure != nil {
		return *failure
	}
	if prepared.caption != "" {
		return pageUpdateFailure(prepared.caption)
	}
	found := pageJoinWarnings(pageWriteProjectedLoss(prepared.projection), prepared.downgrades, prepared.inert, prepared.merges.Warnings)
	if problems := prepared.merges.Errors; len(problems) > 0 {
		if pageWriteIsAppend(request) {
			problems = append(slices.Clone(problems), pageConfigMergeAppendHint)
		}
		response := pageUpdateFailure(strings.Join(problems, pageWriteNewLine))
		response.Warnings = found
		return response
	}
	if problem := c.pageWriteSaveSchema(ctx, request, prepared.schema); problem != "" {
		return pageUpdateFailure(problem)
	}
	response := pageWriteSuccess(request, false, prepared.registered)
	response.AppendProjection = prepared.projection
	if resources.count() > 0 || len(prepared.registered) > 0 {
		found = append(found, pageWriteResourceCaptureWarning)
	}
	response.Warnings = found
	c.pageWritePostSaveChecksum(ctx, request, context_, &response)
	if request.NotifyDesignerPresence {
		if warning := c.notifyPageSaved(ctx, request.SchemaName); warning != "" {
			response.Warnings = append(response.Warnings, warning)
		}
	}
	return response
}

func pageWriteSuccess(request *PageUpdateRequest, dryRun bool, registered []string) PageUpdateResponse {
	return PageUpdateResponse{Success: true, SchemaName: request.SchemaName, BodyLength: utf16Length(request.Body), DryRun: dryRun,
		ResourcesRegistered: len(registered), RegisteredResourceKeys: registered}
}

// pageWriteProjectedLoss is BuildProjectedLossWarnings.
func pageWriteProjectedLoss(projection *PageAppendProjection) []string {
	if projection == nil {
		return nil
	}
	var warnings []string
	warnings = append(warnings, projection.supersededDropWarnings...)
	if !projection.ViewConfigDiffApplied && projection.IncomingOperationCount > 0 {
		warnings = append(warnings, "The page's current body has no SCHEMA_VIEW_CONFIG_DIFF marker pair, so the merged viewConfigDiff array "+
			"cannot be written back and EVERY viewConfigDiff operation in the fragment is discarded - the counts in appendProjection describe "+
			"an array the write throws away. Use --mode replace with a body that carries the marker pair. See docs://mcp/guides/page-modification.")
	}
	return warnings
}

// pageWriteSaveSchema is TrySaveSchema: SaveSchema, then the best-effort ResetScriptCache the page designer
// sends after a save.
func (c *Client) pageWriteSaveSchema(ctx context.Context, request *PageUpdateRequest, schema *jnode) string {
	request.saveOutcomeUnknown = true
	payload, err := c.callService(ctx, serviceCall{Route: pageWriteSaveDesignerRoute, Body: schema.newtonsoftJSON(),
		Timeout: pageCallTimeout, Limit: schemaWriteResponseBytes})
	if err != nil {
		panic(err)
	}
	response, err := parseJNode(payload)
	if err != nil || !response.isObject() {
		panic(errors.New(pageWriteNewtonsoftParseError(payload, err)))
	}
	request.saveOutcomeUnknown = false
	if success := response.get("success"); success != nil && success.kind == jkBool && success.flag {
		_, _ = c.serviceRequest(ctx, serviceCall{Route: pageWriteResetScriptCacheRoute, Body: []byte{}, Timeout: pageCallTimeout})
		return ""
	}
	return pageWriteActionableHint(schemaWriteSaveErrorMessage(response, "Failed to save page schema"))
}

// pageWriteActionableHint is AppendActionableHint.
func pageWriteActionableHint(serverError string) string {
	lower := strings.ToLower(serverError)
	switch {
	case serverError == "":
		return serverError
	case strings.Contains(lower, "requires an element of type 'object'") && strings.Contains(lower, "type 'array'"):
		return serverError + " [hint: this typically happens when re-sending the full get-page body verbatim in mode='replace' — the mode " +
			"in which the body reaches the server; backend re-applies existing merges that now conflict with parent hierarchy. Send only NEW " +
			"viewConfigDiff/handlers operations (the new component insert + matching handler), not the entire inherited body. See " +
			"docs://mcp/guides/page-modification for the minimal-diff pattern.]"
	case strings.Contains(lower, "item with name") && strings.Contains(lower, "not found"):
		return serverError + " [hint: the schema manager cache may be holding a stale phantom replacing schema from an earlier failed save. " +
			"Restart Creatio to clear the cache, or verify the schema UId via list-pages.]"
	case strings.Contains(lower, "third-party publisher") || strings.Contains(lower, "installed from the file archive"):
		return serverError + " [hint: the schema is owned by a package whose maintainer differs from the current workspace maintainer, so " +
			"Creatio blocks direct in-place edits. Fix by saving into a replacing schema in your design package: call update-page with " +
			"mode=append (auto-detects design package and creates a replacement there) or pass target-package-uid explicitly to the app's " +
			"design package. See docs://mcp/guides/page-modification section 'multi-app replacements'.]"
	}
	return serverError
}

// pageWritePostSaveChecksum is PopulatePostSaveChecksum: only when a baseline is in play.
func (c *Client) pageWritePostSaveChecksum(ctx context.Context, request *PageUpdateRequest, context_ *pageWriteContext, response *PageUpdateResponse) {
	if !request.Force && !request.expectedSchemaAbsent && strings.TrimSpace(request.ExpectedChecksum) == "" {
		return
	}
	response.SavedSchemaUID = context_.editableUID
	row, _ := c.pageWriteSchemaRowByUID(ctx, context_.editableUID)
	if row == nil {
		return
	}
	response.NewChecksum = rowText(row, "Checksum")
	response.NewModifiedOn = rowText(row, "ModifiedOn")
}
