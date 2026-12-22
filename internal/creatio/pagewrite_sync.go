package creatio

// sync-pages: clio's PageSyncTool. Every page is validated, saved through update-page's command with its own
// baseline, and optionally read back; a failing page does not stop the others.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/redact"
)

// PageSyncPageInput is clio's PageSyncPageInput.
type PageSyncPageInput struct {
	SchemaName         string `json:"schema-name"`
	Body               string `json:"body"`
	Resources          string `json:"resources"`
	OptionalProperties string `json:"optional-properties"`
	Force              *bool  `json:"force"`
	Checksum           string `json:"checksum"`
}

// PageSyncRequest is clio's PageSyncArgs.
type PageSyncRequest struct {
	EnvironmentName string
	Pages           []PageSyncPageInput
	Validate        bool
	Verify          bool
	OutputDirectory string
}

// PageSyncResponse is clio's PageSyncResponse.
type PageSyncResponse struct {
	Success bool                 `json:"success"`
	Pages   []PageSyncPageResult `json:"pages"`
}

// PageSyncPageResult is clio's PageSyncPageResult.
type PageSyncPageResult struct {
	SchemaName          string                  `json:"schema-name,omitempty"`
	Success             bool                    `json:"success"`
	BodyLength          int                     `json:"body-length,omitempty"`
	Validation          *PageValidationOutcomes `json:"validation,omitempty"`
	Error               string                  `json:"error,omitempty"`
	ResourcesRegistered int                     `json:"resources-registered,omitempty"`
	Page                *PageMetadata           `json:"page,omitempty"`
	VerifiedBodyFile    string                  `json:"verified-body-file,omitempty"`
	Digest              *PageWriteDigest        `json:"digest,omitempty"`
	Conflict            bool                    `json:"conflict,omitempty"`
	ConflictDetails     *PageConflictDetails    `json:"conflict-details,omitempty"`
}

// PageSyncBatch is one sync-pages call: the pages that already have their answer and what the rest still need.
type PageSyncBatch struct {
	target  PageWriteTarget
	request PageSyncRequest
	// results hold an answer per page; nil is a page still to be saved.
	results []*PageSyncPageResult
	lint    []pageLintVerdict
	stored  *pageStoredKeys
	version string
}

// pageSyncFailurePrefix starts the error of a page its own body fails.
const pageSyncFailurePrefix = "Client-side validation failed: "

// NewPageSyncBatch answers the pages their own bodies fail, before anything is saved and whether or not the
// environment can be used. A schema that appears twice is judged at its turn the second time: the first save
// may register the keys the second body needs. err is an exception clio lets escape the tool.
func NewPageSyncBatch(ctx context.Context, target PageWriteTarget, request PageSyncRequest) (batch *PageSyncBatch, err error) {
	batch = &PageSyncBatch{target: target, request: request, stored: newPageStoredKeys(),
		results: make([]*PageSyncPageResult, len(request.Pages)), lint: make([]pageLintVerdict, len(request.Pages))}
	if request.Validate {
		bodies := make([]string, len(request.Pages))
		for index, page := range request.Pages {
			bodies[index] = page.Body
		}
		batch.version = target.platformVersion(ctx, bodies...)
	}
	err = pageRuleGuard(func() {
		seen := map[string]bool{}
		for index, page := range request.Pages {
			var syntax string
			if batch.lint[index], syntax = pageLintBody(page.Body); syntax != "" {
				message := pageSyncSyntaxMessage(page, syntax, request.Validate)
				batch.results[index] = &PageSyncPageResult{SchemaName: page.SchemaName, Error: message,
					Validation: &PageValidationOutcomes{Errors: []string{message}}}
				continue
			}
			repeated := seen[page.SchemaName]
			seen[page.SchemaName] = true
			batch.results[index] = batch.bodyFailure(ctx, page, batch.lint[index], repeated)
		}
	})
	return batch, err
}

// bodyFailure is TryMaterialiseDeterministicFailure and TryMaterialiseChartWidgetFailure for a web page. The
// lint blocks with validate=false too.
func (b *PageSyncBatch) bodyFailure(ctx context.Context, page PageSyncPageInput, lint pageLintVerdict, repeated bool) *PageSyncPageResult {
	if pageWriteIsMobileBody(page.Body) {
		return nil
	}
	if b.request.Validate && !repeated {
		if verdict := pageSyncVerdict(page.Body, page.Resources, b.storedKeys(ctx, page)); !verdict.valid() {
			return b.refuse(page, verdict)
		}
	}
	if lint.failure != "" {
		return &PageSyncPageResult{SchemaName: page.SchemaName, Error: lint.failure,
			Validation: &PageValidationOutcomes{MarkersOK: b.request.Validate, JSSyntaxOK: true, Errors: []string{lint.failure}}}
	}
	if b.request.Validate {
		if charts := pageChartVerdict(ctx, page.Body, b.version); !charts.valid() {
			return &PageSyncPageResult{SchemaName: page.SchemaName, Error: pageSyncFailurePrefix + strings.Join(charts.Errors, "; "),
				Validation: &PageValidationOutcomes{MarkersOK: true, JSSyntaxOK: true, Errors: charts.Errors}}
		}
	}
	return nil
}

func (b *PageSyncBatch) refuse(page PageSyncPageInput, verdict *PageValidationOutcomes) *PageSyncPageResult {
	return &PageSyncPageResult{SchemaName: page.SchemaName, Validation: b.withStoredKeyWarning(page, verdict),
		Error: pageSyncFailurePrefix + strings.Join(verdict.Errors, "; ")}
}

func (b *PageSyncBatch) storedKeys(ctx context.Context, page PageSyncPageInput) func() []string {
	return func() []string {
		return b.target.storedKeys(ctx, &PageUpdateRequest{SchemaName: page.SchemaName, Body: page.Body, stored: b.stored})
	}
}

func (b *PageSyncBatch) withStoredKeyWarning(page PageSyncPageInput, validation *PageValidationOutcomes) *PageValidationOutcomes {
	return pageWriteSyncWarnings(validation, b.stored.warning(pageKeyTarget{schemaName: page.SchemaName}))
}

// Fail answers every page still to be saved with one failure (an unusable environment).
func (b *PageSyncBatch) Fail(message string) PageSyncResponse {
	for index := range b.results {
		if b.results[index] == nil {
			b.results[index] = &PageSyncPageResult{SchemaName: b.request.Pages[index].SchemaName, Error: message}
		}
	}
	return pageSyncResponse(b.results)
}

func pageSyncResponse(results []*PageSyncPageResult) PageSyncResponse {
	response := PageSyncResponse{Success: len(results) > 0, Pages: make([]PageSyncPageResult, 0, len(results))}
	for _, result := range results {
		response.Pages = append(response.Pages, *result)
		response.Success = response.Success && result.Success
	}
	return response
}

// Save saves the pages that have no answer yet, in order. What their checks need from the parent schemas is
// read before the first save.
func (b *PageSyncBatch) Save(ctx context.Context) PageSyncResponse {
	if !slices.Contains(b.results, nil) {
		return pageSyncResponse(b.results)
	}
	bases := make([]pageMergedBase, len(b.results))
	for index, page := range b.request.Pages {
		if b.results[index] == nil && b.request.Validate {
			bases[index] = b.target.syncBase(ctx, page)
		}
	}
	if err := b.target.Client.InPageQueue(ctx, func() {
		for index, page := range b.request.Pages {
			if b.results[index] == nil {
				result := b.savePage(ctx, page, b.lint[index], bases[index])
				b.results[index] = &result
			}
		}
	}); err != nil {
		return b.Fail(err.Error())
	}
	return pageSyncResponse(b.results)
}

// pageSyncSyntaxMessage is ResolvePrePassSyntaxFailureMessage: a content rule that explains the syntax error is
// reported instead of it.
func pageSyncSyntaxMessage(page PageSyncPageInput, syntax string, validate bool) string {
	if markers := pageRuleMarkerIntegrity(page.Body); !validate || !markers.valid() {
		return syntax
	}
	if problems := pageSyncVerdict(page.Body, page.Resources, nil).Errors; len(problems) > 0 {
		return pageSyncFailurePrefix + strings.Join(problems, "; ")
	}
	return syntax
}

// checkPage is TryValidatePage: the verdict of a page about to be saved, or the answer that refuses it.
func (b *PageSyncBatch) checkPage(ctx context.Context, page PageSyncPageInput, base pageMergedBase) (*PageValidationOutcomes, *PageSyncPageResult) {
	if pageWriteIsMobileBody(page.Body) {
		resources, _ := pageRuleParseResources(page.Resources)
		verdict := pageMobileVerdict(ctx, page.Body, b.version, resources, base.source())
		if !verdict.ContentOK {
			return nil, &PageSyncPageResult{SchemaName: page.SchemaName, Validation: verdict,
				Error: pageMobileFailurePrefix + strings.Join(verdict.Errors, "; ")}
		}
		return verdict, nil
	}
	verdict := pageSyncVerdict(page.Body, page.Resources, b.storedKeys(ctx, page))
	if !verdict.valid() {
		return nil, b.refuse(page, verdict)
	}
	sources := pageRuleDataSourceReferences(page.Body, base.source().model())
	verdict.warn(sources.Warnings...)
	if !sources.valid() {
		verdict.reject(sources.Errors...)
		return nil, &PageSyncPageResult{SchemaName: page.SchemaName, Validation: verdict,
			Error: pageSyncFailurePrefix + strings.Join(sources.Errors, "; ")}
	}
	return verdict, nil
}

func pageWriteSyncWarnings(validation *PageValidationOutcomes, warnings ...string) *PageValidationOutcomes {
	added := []string{}
	for _, warning := range warnings {
		if strings.TrimSpace(warning) != "" {
			added = append(added, warning)
		}
	}
	if len(added) == 0 {
		return validation
	}
	if validation == nil {
		return &PageValidationOutcomes{MarkersOK: true, JSSyntaxOK: true, ContentOK: true, Warnings: added}
	}
	copied := *validation
	copied.Warnings = append(append([]string{}, validation.Warnings...), added...)
	return &copied
}

// savePage is SyncSinglePage. A fault of one page does not stop the others.
func (b *PageSyncBatch) savePage(ctx context.Context, page PageSyncPageInput, lint pageLintVerdict, base pageMergedBase) (result PageSyncPageResult) {
	defer func() {
		if recovered := recover(); recovered != nil {
			result = PageSyncPageResult{SchemaName: page.SchemaName, Error: redact.Text(pageWriteRecoveredText(recovered))}
		}
	}()
	c, request := b.target.Client, b.request
	var validation *PageValidationOutcomes
	if request.Validate {
		var refusal *PageSyncPageResult
		if validation, refusal = b.checkPage(ctx, page, base); refusal != nil {
			return *refusal
		}
	}
	validation = pageWriteSyncWarnings(validation, lint.warnings...)
	force := page.Force != nil && *page.Force
	if !request.Validate && force {
		validation = pageWriteSyncWarnings(validation, PageWriteForceValidateAdvisory)
	}
	if base.degraded {
		validation = pageWriteSyncWarnings(validation, "Mobile apply-oracle base for '"+page.SchemaName+"' could not be resolved; the body was validated against "+
			"a permissive seeded base, so a template-owned-array error may not have been caught. Re-run when "+
			"the environment/credentials are available to validate against the real base.")
	}
	update := &PageUpdateRequest{SchemaName: page.SchemaName, Body: page.Body, Resources: page.Resources,
		OptionalProperties: page.OptionalProperties, EnvironmentName: request.EnvironmentName, Force: force,
		Validate: request.Validate, ExpectedChecksum: page.Checksum, stored: b.stored}
	metaPath, refresh, baselineWarning := c.ArmPageBaseline(update, request.OutputDirectory)
	response := c.UpdatePage(ctx, update)
	validation = pageWriteSyncWarnings(validation, pageWriteForOutcome(baselineWarning, update, response.Success))
	validation = pageWriteSyncWarnings(validation, response.Warnings...)
	validation = b.withStoredKeyWarning(page, validation)
	if !response.Success {
		return PageSyncPageResult{SchemaName: page.SchemaName, Validation: validation, Error: response.Error,
			Conflict: response.Conflict, ConflictDetails: response.ConflictDetails}
	}
	b.stored.forget(update.keyTarget())
	if request.Verify {
		return c.syncVerify(ctx, request, page, response, validation, syncSavedBody(update, page))
	}
	if refresh || update.conditionalApplied {
		validation = pageWriteSyncWarnings(validation, pageWriteRefreshOrDrop(metaPath, update, &response))
	}
	return PageSyncPageResult{SchemaName: page.SchemaName, Success: true, BodyLength: response.BodyLength, Validation: validation,
		ResourcesRegistered: response.ResourcesRegistered,
		Digest:              BuildPageWriteDigest(syncSavedBody(update, page), false, request.Validate, nil, response.NewChecksum)}
}

// syncSavedBody is clio's `updateOptions.Body ?? page.Body`: the body as saved, after the before-save
// preprocessing, which is what the ENG-103023 digest describes.
func syncSavedBody(update *PageUpdateRequest, page PageSyncPageInput) string {
	if update.Body != "" {
		return update.Body
	}
	return page.Body
}

// syncVerify is VerifySavedPage: the page is read back, its body written to .clio-pages/{schema}/body.js and
// meta.json rewritten from the read-back.
func (c *Client) syncVerify(ctx context.Context, request PageSyncRequest, page PageSyncPageInput, response PageUpdateResponse,
	validation *PageValidationOutcomes, savedBody string) PageSyncPageResult {
	read := c.GetPage(ctx, PageGetRequest{SchemaName: page.SchemaName})
	if !read.Success {
		return PageSyncPageResult{SchemaName: page.SchemaName, BodyLength: response.BodyLength, Validation: validation,
			Error: "Page saved but verification failed: " + read.Error}
	}
	bodyFile, warning := c.syncPublishReadBack(page.SchemaName, request, read)
	validation = pageWriteSyncWarnings(validation, warning)
	validation = pageWriteSyncWarnings(validation, read.Warnings...)
	return PageSyncPageResult{SchemaName: page.SchemaName, Success: true, BodyLength: response.BodyLength, Validation: validation,
		ResourcesRegistered: response.ResourcesRegistered, Page: read.fullPage, VerifiedBodyFile: bodyFile,
		Digest: BuildPageWriteDigest(savedBody, false, request.Validate, nil, response.NewChecksum)}
}

func (c *Client) syncPublishReadBack(schemaName string, request PageSyncRequest, read PageGetResult) (string, string) {
	anchor, err := pageOutputAnchor(request.OutputDirectory)
	if err != nil {
		panic(err)
	}
	schemaDir := filepath.Join(anchor, clioPagesDirectoryName, schemaName)
	bodyFile := filepath.Join(schemaDir, "body.js")
	metaFile := filepath.Join(schemaDir, "meta.json")
	warning, err := pageWriteGated(metaFile, func() (string, error) {
		if err := os.MkdirAll(schemaDir, 0o755); err != nil {
			return "", err
		}
		if err := os.WriteFile(bodyFile, []byte(read.rawBody), 0o644); err != nil {
			return "", err
		}
		return c.syncFreshMeta(metaFile, schemaName, request.EnvironmentName, read), nil
	})
	if err != nil {
		panic(err)
	}
	return bodyFile, warning
}

func (c *Client) syncFreshMeta(metaFile, schemaName, environmentName string, read PageGetResult) string {
	fetchedAt := pageWriteRoundTripTime(time.Now())
	fields := orderedFields{{"fetchedAt", fetchedAt}, {"page", pageMetadataNode(read.fullPage)}}
	if read.Editable != nil {
		baseline := &pageWriteBaseline{SchemaName: schemaName, EnvironmentName: strings.TrimSpace(environmentName),
			EditableSchemaExists: read.Editable.EditableSchemaExists, EditableSchemaUID: read.Editable.EditableSchemaUID,
			CapturedAt: fetchedAt}
		if baseline.EnvironmentName == "" {
			baseline.EnvironmentURI = strings.TrimSpace(c.config.BaseURL)
		}
		if read.Editable.Checksum != nil {
			baseline.Checksum = *read.Editable.Checksum
		}
		if read.Editable.ModifiedOn != nil {
			baseline.ModifiedOn = *read.Editable.ModifiedOn
		}
		if pageWriteFileExists(metaFile) {
			if meta, err := pageWriteReadMeta(metaFile); err == nil && meta.isObject() {
				baseline = pageWriteMergeIdentity(baseline, pageWriteBaselineFrom(meta.get("baseline")))
			}
		}
		fields = append(fields, field{"baseline", baseline.node()})
	}
	if err := pageWriteMetaAtomically(metaFile, toJNode(fields).stjJSON()); err != nil {
		return fmt.Sprintf("The page was saved and verified, but its conflict baseline '%s' could not be rewritten from the verified "+
			"read-back (%s). The next save of this page may report a conflict that is not real; re-run get-page to recapture the baseline.",
			metaFile, err.Error())
	}
	return ""
}
