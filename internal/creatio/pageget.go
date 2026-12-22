package creatio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
)

// pageHierarchyResponseBytes bounds GetParentSchemas, which returns every layer's full body.
const pageHierarchyResponseBytes = 32 << 20

const pageHierarchyRecoveryHint = " [hint: the page schema hierarchy could not be resolved. This is often the Creatio schema-manager " +
	"cache holding a phantom for a section whose concurrent creation was abandoned, which poisons " +
	"hierarchy reads (ENG-94418). Restart Creatio to clear the server schema-manager cache — " +
	"the confirmed recovery; flushing the Redis cache alone does NOT clear this phantom. Then verify " +
	"the schema UId via list-pages.]"

type PageGetRequest struct {
	SchemaName        string
	IncludeOperations *bool
}

// PageGetResult is clio's MCP get-page envelope. The merged bundle, the editable body and the full page
// metadata are not part of the envelope: WritePageFiles writes them to .clio-pages/{schema}/ and fills Files.
type PageGetResult struct {
	Success  bool              `json:"success"`
	Page     *PageMetadata     `json:"page,omitempty"`
	Files    *PageFiles        `json:"files,omitempty"`
	Editable *PageEditableInfo `json:"editable,omitempty"`
	// Warnings name the operations get-page left out because the platform rejects them.
	Warnings []string `json:"warnings,omitempty"`
	Error    string   `json:"error,omitempty"`

	bundle   *jnode
	rawBody  string
	fullPage *PageMetadata
}

type PageFiles struct {
	BodyFile   string `json:"bodyFile"`
	BundleFile string `json:"bundleFile"`
	MetaFile   string `json:"metaFile"`
	FetchedAt  string `json:"fetchedAt,omitempty"`
}

type PageMetadata struct {
	SchemaName                         string            `json:"schemaName"`
	SchemaUID                          string            `json:"schemaUId"`
	PackageName                        string            `json:"packageName"`
	CurrentLeafPackageName             string            `json:"currentLeafPackageName"`
	PackageUID                         string            `json:"packageUId"`
	ParentSchemaName                   string            `json:"parentSchemaName"`
	OwnBodySummary                     *PageOwnBodyStats `json:"ownBodySummary,omitempty"`
	DesignPackageUID                   string            `json:"designPackageUId,omitempty"`
	DesignPackageName                  *string           `json:"designPackageName,omitempty"`
	WillCreateReplacingInDesignPackage bool              `json:"willCreateReplacingInDesignPackage"`
	RootSchemaUID                      string            `json:"rootSchemaUId,omitempty"`
	SchemaType                         string            `json:"schema-type"`
	SchemaTypeValue                    *int              `json:"schema-type-value,omitempty"`
}

// PageOwnBodyStats carries either the operation list (empty but present when there are none) or, for
// include-operations=false, the counts alone.
type PageOwnBodyStats struct {
	ViewConfigDiffOperations      int             `json:"viewConfigDiffOperations"`
	ViewModelConfigDiffOperations int             `json:"viewModelConfigDiffOperations"`
	ModelConfigDiffOperations     int             `json:"modelConfigDiffOperations"`
	HandlerEntries                int             `json:"handlerEntries"`
	BodyLength                    int             `json:"bodyLength"`
	ViewConfigDiffOps             []PageOperation `json:"viewConfigDiffOps,omitzero"`
	ViewConfigDiffOpCounts        *orderedCounts  `json:"viewConfigDiffOpCounts,omitempty"`
	HandlerRequests               []string        `json:"handlerRequests"`
}

type PageOperation struct {
	Operation  *string `json:"operation,omitempty"`
	Name       *string `json:"name,omitempty"`
	Type       *string `json:"type,omitempty"`
	ParentName *string `json:"parentName,omitempty"`
}

type PageEditableInfo struct {
	EditableSchemaExists bool    `json:"editableSchemaExists"`
	EditableSchemaUID    string  `json:"editableSchemaUId,omitempty"`
	Checksum             *string `json:"checksum,omitempty"`
	ModifiedOn           *string `json:"modifiedOn,omitempty"`
}

// orderedCounts serializes operation counts in first-seen order, as clio's dictionary does.
type orderedCounts struct {
	keys   []string
	counts map[string]int
}

func (o *orderedCounts) MarshalJSON() ([]byte, error) {
	var buffer bytes.Buffer
	buffer.WriteByte('{')
	for index, key := range o.keys {
		if index > 0 {
			buffer.WriteByte(',')
		}
		encoded, _ := json.Marshal(key)
		buffer.Write(encoded)
		fmt.Fprintf(&buffer, ":%d", o.counts[key])
	}
	buffer.WriteByte('}')
	return buffer.Bytes(), nil
}

type pageLayer struct {
	UID                string
	Name               string
	PackageUID         string
	PackageName        string
	Body               *string
	SchemaType         *int
	SchemaVersion      int
	Parameters         *jnode
	LocalizableStrings *jnode
	OptionalProperties *jnode
	// Caption is the schema title as {cultureName, value} entries (localize-page reads it).
	Caption *jnode
}

// pageView is a page read from the designer: its hierarchy (HEAD first), the bundle merged from it and the
// layer a save writes.
type pageView struct {
	metadata                        map[string]json.RawMessage
	designPackageUID, rootSchemaUID string
	hierarchy                       []pageLayer
	// parts are what the bundle was built from, without the operations named in warnings.
	parts    []pageBundlePart
	bundle   *jnode
	warnings []string
	// editable is the design package's layer; nil when a save would create it.
	editable *pageLayer
	summary  *PageOwnBodyStats
}

// readPageView reads a page the way clio's get-page does: SysSchema metadata, the design package, the designer
// hierarchy from ClientUnitSchemaDesignerService, then a summary of the editable schema's own body.
func (c *Client) readPageView(ctx context.Context, schemaName string) (*pageView, error) {
	if strings.TrimSpace(schemaName) == "" {
		return nil, errors.New("schemaName is required")
	}
	metadata, err := c.pageSchemaRow(ctx, schemaName)
	if err != nil {
		return nil, err
	}
	view := &pageView{metadata: metadata}
	schemaUID, packageUID := rowText(metadata, "UId"), rowText(metadata, "PackageUId")
	if strings.TrimSpace(schemaUID) == "" || strings.TrimSpace(packageUID) == "" {
		return nil, fmt.Errorf("Schema '%s' metadata is missing package or schema identifiers", schemaName)
	}
	view.designPackageUID = c.pageDesignPackageUID(ctx, schemaUID)
	if strings.TrimSpace(view.designPackageUID) == "" {
		view.designPackageUID = packageUID
	}
	if view.hierarchy, err = c.pageLayers(ctx, schemaUID, view.designPackageUID); err != nil {
		message := fmt.Sprintf("Failed to load hierarchy for '%s': %s", schemaName, err.Error())
		if strings.Contains(strings.ToLower(message), strings.ToLower("Incorrect syntax near ')'")) {
			message += pageHierarchyRecoveryHint
		}
		return nil, errors.New(message)
	}
	if len(view.hierarchy) == 0 {
		return nil, fmt.Errorf("Schema '%s' hierarchy is empty", schemaName)
	}
	view.rootSchemaUID = schemaUID
	for index := len(view.hierarchy) - 1; index >= 0; index-- {
		if strings.EqualFold(view.hierarchy[index].Name, schemaName) {
			view.rootSchemaUID = view.hierarchy[index].UID
			break
		}
	}
	if !strings.EqualFold(view.rootSchemaUID, schemaUID) {
		full, err := c.pageLayers(ctx, view.rootSchemaUID, view.designPackageUID)
		if err != nil {
			return nil, err
		}
		if len(full) > 0 {
			view.hierarchy = full
		}
	}
	for _, schema := range view.hierarchy {
		parsed := emptyParsedPageBody()
		if schema.Body != nil {
			if parsed, err = parsePageBody(*schema.Body); err != nil {
				return nil, err
			}
		}
		view.parts = append(view.parts, pageBundlePart{schema: schema, parsed: parsed})
	}
	if err := view.build(schemaName); err != nil {
		return nil, err
	}
	for index := range view.hierarchy {
		if strings.EqualFold(view.hierarchy[index].PackageUID, view.designPackageUID) {
			view.editable = &view.hierarchy[index]
			break
		}
	}
	if view.editable == nil && strings.TrimSpace(view.designPackageUID) != "" {
		view.editable = c.replacingSchemaInPackage(ctx, schemaName, view.designPackageUID)
	}
	source := view.hierarchy[0]
	if view.editable != nil {
		source = *view.editable
	}
	view.summary, err = ownBodySummary(source)
	return view, err
}

// build merges the parts into the bundle. An older clio saved an insert or a move that names a parent but no
// slot, and the platform rejects such a page. The page must stay readable to be repaired, so exactly the
// operation a rejection names is left out and reported, until the bundle builds or fails for another reason.
func (v *pageView) build(schemaName string) error {
	for {
		bundle, rejection, err := mergePageBundle(v.parts, schemaName)
		if err == nil {
			v.bundle = bundle
			return nil
		}
		if rejection == "" || !v.dropRejected(rejection) {
			return err
		}
	}
}

func (v *pageView) dropRejected(rejection string) bool {
	dropped := false
	parts := slices.Clone(v.parts)
	for index, part := range parts {
		rejected := map[int]bool{}
		for _, placement := range pageRuleFindSlotlessPlacements(part.parsed.viewConfigDiff) {
			if placement.isRejectionOf(rejection) {
				rejected[placement.Index] = true
				v.warnings = append(v.warnings, placement.describeSkipped(part.schema.Name, part.schema.PackageName))
			}
		}
		if len(rejected) == 0 {
			continue
		}
		dropped = true
		kept := newArray()
		for position, operation := range part.parsed.viewConfigDiff.items {
			if !rejected[position] {
				kept.items = append(kept.items, operation.clone())
			}
		}
		parts[index].parsed.viewConfigDiff = kept
	}
	v.parts = parts
	return dropped
}

// baseConfigs are the merged view-model and model configs a replace of the page's own body layers over. A page
// whose own layer does not exist yet is replaced on top of everything.
func (v *pageView) baseConfigs() (viewModelConfig, modelConfig *jnode, err error) {
	parts := v.parts
	if v.editable != nil {
		parts = slices.DeleteFunc(slices.Clone(parts), func(part pageBundlePart) bool { return strings.EqualFold(part.schema.UID, v.editable.UID) })
	}
	defer pageRecoverError(&err)
	_, viewModelConfig, modelConfig = buildPageConfigs(pageMergeOrder(parts))
	return viewModelConfig, modelConfig, nil
}

// GetPage answers get-page for a page schema.
func (c *Client) GetPage(ctx context.Context, input PageGetRequest) PageGetResult {
	view, err := c.readPageView(ctx, input.SchemaName)
	if err != nil {
		return PageGetResult{Error: err.Error()}
	}
	current, editable := view.hierarchy[0], view.editable
	rawBody := emptyPageBody(input.SchemaName, current.SchemaType)
	if editable != nil && editable.Body != nil {
		rawBody = *editable.Body
	}
	fullPage := &PageMetadata{
		SchemaName: current.Name, SchemaUID: current.UID, PackageName: current.PackageName,
		CurrentLeafPackageName: current.PackageName, PackageUID: current.PackageUID,
		ParentSchemaName: rowText(view.metadata, "ParentSchemaName"), OwnBodySummary: view.summary,
		DesignPackageUID: view.designPackageUID, DesignPackageName: c.pagePackageName(ctx, view.designPackageUID),
		WillCreateReplacingInDesignPackage: editable == nil && strings.TrimSpace(view.designPackageUID) != "" &&
			!strings.EqualFold(view.designPackageUID, current.PackageUID),
		RootSchemaUID: view.rootSchemaUID,
		SchemaType:    pageSchemaTypeLabel(current.SchemaType), SchemaTypeValue: current.SchemaType,
	}
	page := fullPage
	if input.IncludeOperations != nil && !*input.IncludeOperations {
		compact := *view.summary
		compact.ViewConfigDiffOpCounts = operationCounts(view.summary.ViewConfigDiffOps)
		compact.ViewConfigDiffOps = nil
		copied := *fullPage
		copied.OwnBodySummary = &compact
		page = &copied
	}
	return PageGetResult{Success: true, Page: page, Editable: c.editableSchemaInfo(ctx, editable), Warnings: view.warnings,
		bundle: view.bundle, rawBody: rawBody, fullPage: fullPage}
}

// safePageBundle builds the merged bundle and turns a merge fault into clio's error text.
func safePageBundle(parts []pageBundlePart, schemaName string) (*jnode, error) {
	bundle, _, err := mergePageBundle(parts, schemaName)
	return bundle, err
}

// mergePageBundle is safePageBundle that also returns the differ's own text when it refused an operation.
func mergePageBundle(parts []pageBundlePart, schemaName string) (bundle *jnode, rejection string, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			fault, ok := recovered.(applierFault)
			if !ok {
				panic(recovered)
			}
			if fault.diff {
				rejection = fault.message
				err = fmt.Errorf("Failed to resolve page bundle for '%s': the schema chain contains an operation the platform itself would reject (%s).", schemaName, fault.message)
				return
			}
			err = errors.New(fault.message)
		}
	}()
	return buildPageBundle(parts), "", nil
}

// emptyPageBody is the body clio writes to body.js when the design package has no layer of this page yet.
func emptyPageBody(schemaName string, schemaType *int) string {
	if schemaType != nil && *schemaType == 10 {
		return "{\n\t\"viewConfigDiff\": [],\n\t\"viewModelConfigDiff\": [],\n\t\"modelConfigDiff\": []\n}"
	}
	return "define(\"" + schemaName + "\", /**SCHEMA_DEPS*/[]/**SCHEMA_DEPS*/, function/**SCHEMA_ARGS*/()/**SCHEMA_ARGS*/ {\n\treturn {\n\t\tviewConfigDiff: /**SCHEMA_VIEW_CONFIG_DIFF*/[]/**SCHEMA_VIEW_CONFIG_DIFF*/,\n\t\tviewModelConfigDiff: /**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/[]/**SCHEMA_VIEW_MODEL_CONFIG_DIFF*/,\n\t\tmodelConfigDiff: /**SCHEMA_MODEL_CONFIG_DIFF*/[]/**SCHEMA_MODEL_CONFIG_DIFF*/,\n\t\thandlers: /**SCHEMA_HANDLERS*/[]/**SCHEMA_HANDLERS*/,\n\t\tconverters: /**SCHEMA_CONVERTERS*/{}/**SCHEMA_CONVERTERS*/,\n\t\tvalidators: /**SCHEMA_VALIDATORS*/{}/**SCHEMA_VALIDATORS*/\n\t};\n});"
}

func (c *Client) pageSchemaRow(ctx context.Context, schemaName string) (map[string]json.RawMessage, error) {
	query := entityQuery("SysSchema", map[string]string{
		"Name": "Name", "UId": "UId", "PackageName": "SysPackage.Name", "PackageUId": "SysPackage.UId",
		"ParentSchemaName": "[SysSchema:Id:Parent].Name",
	}, map[string]any{"filter0": eqFilter("Name", schemaName, 1), "filter1": eqFilter("ManagerName", "ClientUnitSchemaManager", 1)}, 1)
	rows, err := c.selectRows(ctx, query)
	if err != nil {
		if message, ok := c.metadataSelectFailure(err); ok {
			return nil, errors.New(message)
		}
		if isTransportError(err) || isAuthenticationError(err) {
			return nil, err
		}
		return nil, errors.New("Failed to query schema metadata")
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("Schema '%s' not found", schemaName)
	}
	return rows[0], nil
}

// designPackageUID asks ApplicationPackagesService for the package designer writes go to; any failure
// returns empty so the caller falls back to the schema's own package, as clio does.
func (c *Client) pageDesignPackageUID(ctx context.Context, schemaUID string) string {
	body, _ := json.Marshal(map[string]any{"schemaUId": schemaUID, "userLevelSchema": false})
	response, err := c.postCreatioServiceJSON(ctx, "ServiceModel/ApplicationPackagesService.svc/GetDesignPackageUId", body, 45*time.Second, maxResponseBytes)
	if err != nil {
		return ""
	}
	var decoded struct {
		Success bool            `json:"success"`
		UID     json.RawMessage `json:"uId"`
	}
	if json.Unmarshal(response, &decoded) != nil || !decoded.Success {
		return ""
	}
	return rowText(map[string]json.RawMessage{"uId": decoded.UID}, "uId")
}

// pageHierarchyFailure is the detail of a refused hierarchy read: the first of the three members the answer has.
func pageHierarchyFailure(response json.RawMessage) string {
	node, err := parseJNode(response)
	if err != nil {
		return ""
	}
	for _, key := range []string{"errorInfo", "message", "error"} {
		if value := node.get(key); value != nil {
			return pageWriteJTokenText(value)
		}
	}
	return ""
}

func (c *Client) pageLayers(ctx context.Context, schemaUID, packageUID string) ([]pageLayer, error) {
	body, _ := json.Marshal(map[string]any{"schemaUId": schemaUID, "packageUId": packageUID, "useFullHierarchy": true, "userLevelSchema": false})
	response, err := c.postCreatioServiceJSON(ctx, "ServiceModel/ClientUnitSchemaDesignerService.svc/GetParentSchemas", body, 120*time.Second, pageHierarchyResponseBytes)
	if err != nil {
		return nil, err
	}
	var decoded struct {
		Success *bool             `json:"success"`
		Values  []json.RawMessage `json:"values"`
	}
	if err := json.Unmarshal(response, &decoded); err != nil {
		return nil, fmt.Errorf("page schema hierarchy response is not JSON: %w", err)
	}
	if decoded.Success == nil || !*decoded.Success {
		detail := pageHierarchyFailure(response)
		if strings.TrimSpace(detail) == "" {
			return nil, errors.New("Failed to load page schema hierarchy")
		}
		return nil, fmt.Errorf("Failed to load page schema hierarchy: %s", detail)
	}
	if decoded.Values == nil {
		return nil, errors.New("Page schema hierarchy response does not contain values")
	}
	schemas := make([]pageLayer, 0, len(decoded.Values))
	for _, raw := range decoded.Values {
		var value map[string]json.RawMessage
		if json.Unmarshal(raw, &value) != nil {
			continue
		}
		var pkg map[string]json.RawMessage
		_ = json.Unmarshal(value["package"], &pkg)
		schema := pageLayer{
			UID:         firstText(value, "uId", "id"),
			Name:        rowText(value, "name"),
			PackageUID:  firstText(pkg, "uId"),
			PackageName: firstText(pkg, "name"),
		}
		if schema.PackageUID == "" {
			schema.PackageUID = rowText(value, "packageUId")
		}
		if schema.PackageName == "" {
			schema.PackageName = rowText(value, "packageName")
		}
		if text := rowText(value, "body"); strings.TrimSpace(text) != "" {
			schema.Body = &text
		}
		var schemaType int
		if raw := value["schemaType"]; len(raw) > 0 && string(raw) != "null" && json.Unmarshal(raw, &schemaType) == nil {
			schema.SchemaType = &schemaType
		}
		var schemaVersion float64
		if raw := value["schemaVersion"]; len(raw) > 0 && json.Unmarshal(raw, &schemaVersion) == nil {
			schema.SchemaVersion = int(schemaVersion)
		}
		schema.Parameters = hierarchyArray(value["parameters"])
		schema.LocalizableStrings = hierarchyArray(value["localizableStrings"])
		schema.OptionalProperties = hierarchyArray(value["optionalProperties"])
		schema.Caption = hierarchyArray(value["caption"])
		schemas = append(schemas, schema)
	}
	return schemas, nil
}

// pagePackageName names the design package: PackageService first, because it also knows virtual packages
// that have no SysPackage row before their first save, then SysPackage. Failures leave the name absent.
func (c *Client) pagePackageName(ctx context.Context, packageUID string) *string {
	if strings.TrimSpace(packageUID) == "" {
		return nil
	}
	body, _ := json.Marshal(packageUID)
	if response, err := c.postCreatioServiceJSON(ctx, "ServiceModel/PackageService.svc/GetPackageProperties", body, 45*time.Second, maxResponseBytes); err == nil {
		var decoded struct {
			Success bool `json:"success"`
			Package struct {
				Name json.RawMessage `json:"name"`
			} `json:"package"`
		}
		if json.Unmarshal(response, &decoded) == nil && decoded.Success {
			var name string
			if json.Unmarshal(decoded.Package.Name, &name) == nil && strings.TrimSpace(name) != "" {
				return &name
			}
		}
	}
	rows, err := c.selectRows(ctx, entityQuery("SysPackage", map[string]string{"Name": "Name"},
		map[string]any{"byUId": eqFilter("UId", packageUID, 0)}, 1))
	if err != nil || len(rows) == 0 {
		return nil
	}
	return rowTextPointer(rows[0], "Name")
}

func (c *Client) replacingSchemaInPackage(ctx context.Context, schemaName, packageUID string) *pageLayer {
	rows, err := c.selectRows(ctx, entityQuery("SysSchema", map[string]string{"UId": "UId"}, map[string]any{
		"byName": eqFilter("Name", schemaName, 1), "byManager": eqFilter("ManagerName", "ClientUnitSchemaManager", 1),
		"byPackage": eqFilter("SysPackage.UId", packageUID, 0),
	}, 1))
	if err != nil || len(rows) == 0 {
		return nil
	}
	replacingUID := rowText(rows[0], "UId")
	if strings.TrimSpace(replacingUID) == "" {
		return nil
	}
	hierarchy, err := c.pageLayers(ctx, replacingUID, packageUID)
	if err != nil {
		return nil
	}
	for index := range hierarchy {
		if strings.EqualFold(hierarchy[index].UID, replacingUID) {
			return &hierarchy[index]
		}
	}
	return nil
}

// editableSchemaInfo is the conflict-detection baseline. It is best effort: when the checksum query fails
// the block is left out, as clio does. ModifiedOn is kept as the raw DataService value: clio renders it
// through .NET DateTime.ToString() in the clio host's culture, which is not reproducible here.
func (c *Client) editableSchemaInfo(ctx context.Context, editable *pageLayer) *PageEditableInfo {
	if editable == nil {
		return &PageEditableInfo{}
	}
	rows, err := c.selectRows(ctx, entityQuery("SysSchema", map[string]string{"Checksum": "Checksum", "ModifiedOn": "ModifiedOn"}, map[string]any{
		"byUId": eqFilter("UId", editable.UID, 0), "byManager": eqFilter("ManagerName", "ClientUnitSchemaManager", 1),
	}, 1))
	if err != nil || len(rows) == 0 {
		return nil
	}
	return &PageEditableInfo{EditableSchemaExists: true, EditableSchemaUID: editable.UID,
		Checksum: rowTextPointer(rows[0], "Checksum"), ModifiedOn: rowTextPointer(rows[0], "ModifiedOn")}
}

func hierarchyArray(raw json.RawMessage) *jnode {
	if len(raw) == 0 {
		return newArray()
	}
	node, err := parseJNode(raw)
	if err != nil {
		return newArray()
	}
	return arrayOrEmpty(node)
}

func ownBodySummary(schema pageLayer) (*PageOwnBodyStats, error) {
	if schema.Body == nil || strings.TrimSpace(*schema.Body) == "" {
		return &PageOwnBodyStats{ViewConfigDiffOps: []PageOperation{}, HandlerRequests: []string{}}, nil
	}
	body := *schema.Body
	parsed, err := parsePageBody(body)
	if err != nil {
		return nil, err
	}
	count, requests := handlerInfo(strings.TrimSpace(parsed.handlers))
	ops, err := pageViewConfigOps(parsed)
	if err != nil {
		return nil, err
	}
	return &PageOwnBodyStats{
		BodyLength:                    len(utf16.Encode([]rune(body))),
		ViewConfigDiffOperations:      countItems(parsed.viewConfigDiff),
		ViewModelConfigDiffOperations: countItems(parsed.viewModelConfigDiff),
		ModelConfigDiffOperations:     countItems(parsed.modelConfigDiff),
		HandlerEntries:                count,
		ViewConfigDiffOps:             ops,
		HandlerRequests:               requests,
	}, nil
}

// pageViewConfigOps is clio's PageGetCommand.ExtractViewConfigOps: one entry per viewConfigDiff object. values
// that are not an object end the listing with Newtonsoft's indexer error.
func pageViewConfigOps(parsed parsedPageBody) (ops []PageOperation, err error) {
	defer pageRecoverError(&err)
	ops = []PageOperation{}
	if !parsed.viewConfigDiff.isArray() {
		return ops, nil
	}
	for _, item := range parsed.viewConfigDiff.items {
		if !item.isObject() {
			continue
		}
		operation := PageOperation{Operation: item.get("operation").tokenString(), Name: item.get("name").tokenString(),
			ParentName: item.get("parentName").tokenString()}
		if values := item.get("values"); values != nil {
			key := "type"
			operation.Type = indexByName(values, &key).tokenString()
		}
		ops = append(ops, operation)
	}
	return ops, nil
}

func countItems(n *jnode) int {
	if n.isArray() {
		return len(n.items)
	}
	return 0
}

func operationCounts(ops []PageOperation) *orderedCounts {
	counts := &orderedCounts{counts: map[string]int{}}
	for _, op := range ops {
		key := derefString(op.Operation)
		if key == "" {
			key = "unknown"
		}
		if _, seen := counts.counts[key]; !seen {
			counts.keys = append(counts.keys, key)
		}
		counts.counts[key]++
	}
	return counts
}

var handlerRequestPattern = regexp.MustCompile(`request\s*:\s*["']([^"']+)["']`)

func handlerInfo(handlers string) (int, []string) {
	requests := []string{}
	if handlers == "" || handlers == "[]" {
		return 0, requests
	}
	count, depth := 0, 0
	for _, ch := range handlers {
		switch ch {
		case '{':
			if depth == 0 {
				count++
			}
			depth++
		case '}':
			depth--
		}
	}
	for _, match := range handlerRequestPattern.FindAllStringSubmatch(handlers, -1) {
		requests = append(requests, match[1])
	}
	return count, requests
}

func pageSchemaTypeLabel(value *int) string {
	if value != nil {
		switch *value {
		case 9:
			return "web"
		case 10:
			return "mobile"
		}
	}
	return "unknown"
}

func readPageSection(body string, markers ...string) (string, bool) {
	for _, marker := range markers {
		quoted := regexp.QuoteMeta(marker)
		pattern := regexp.MustCompile(`/\*\*` + quoted + `\*/([\s\S]*?)/\*\*` + quoted + `\*/`)
		if match := pattern.FindStringSubmatch(body); match != nil {
			return match[1], true
		}
	}
	return "", false
}

func firstText(values map[string]json.RawMessage, keys ...string) string {
	for _, key := range keys {
		if raw, ok := values[key]; ok && string(raw) != "null" {
			return rowText(values, key)
		}
	}
	return ""
}
