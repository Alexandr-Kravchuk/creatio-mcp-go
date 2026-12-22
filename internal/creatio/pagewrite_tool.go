package creatio

// The gates of clio's update-page that run before the command: body loading, the append full-config guard,
// the JavaScript syntax gate, the body rules, the run-process signatures and the lint. They run before the
// schema is looked up, so a body clio refuses never costs a write.

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/redact"
)

const (
	// PageWriteForceValidateAdvisory is clio's PageUpdateTool.ForceValidateAdvisory.
	PageWriteForceValidateAdvisory = "Both the content-validation chain (validate=false) and the baseline/conflict guard (force=true) are disabled for this save; only the structural floor and the baseline refresh still apply."

	pageRunProcessWithoutEnvironment = "Run-process button parameter codes were not validated because no environment was provided. " +
		"Pass environment-name so update-page can verify codes against the process signature."
)

// PageWriteTarget is the environment a page write goes to: its client, or why there is none.
type PageWriteTarget struct {
	Client  *Client
	Failure error
}

// PageUpdatePreflight is the outcome of the gates. LintWarnings follow the command's own warnings.
type PageUpdatePreflight struct {
	Failure      *PageUpdateResponse
	Warnings     []string
	LintWarnings []string
}

// pageUpdateGate is one run of the gates.
type pageUpdateGate struct {
	target  PageWriteTarget
	request *PageUpdateRequest
}

// PageUpdateCheck is PageUpdateTool.TryCreatePreExecutionFailureAsync. The body is loaded into request.Body.
// err is an exception clio lets escape the tool.
func PageUpdateCheck(ctx context.Context, target PageWriteTarget, request *PageUpdateRequest) (preflight PageUpdatePreflight, err error) {
	if request.stored == nil {
		request.stored = newPageStoredKeys()
	}
	gate := pageUpdateGate{target, request}
	err = pageRuleGuard(func() { preflight = gate.run(ctx) })
	if preflight.Failure != nil {
		preflight.Failure.Warnings = request.withStoredKeyWarning(preflight.Failure.Warnings)
	}
	return preflight, err
}

// withStoredKeyWarning adds why the keys stored on the schema could not be read, if they could not.
func (r *PageUpdateRequest) withStoredKeyWarning(warnings []string) []string {
	if warning := r.stored.warning(r.keyTarget()); warning != "" {
		return append(warnings, warning)
	}
	return warnings
}

// FinishPageWarnings is AppendPersistedResourceKeyWarning for a finished save: a real save registers keys, so
// what was read before it no longer counts.
func (r *PageUpdateRequest) FinishPageWarnings(response *PageUpdateResponse) {
	if response.Success && !r.DryRun {
		r.stored.forget(r.keyTarget())
	}
	response.Warnings = r.withStoredKeyWarning(response.Warnings)
}

func pageUpdateRefusal(text string) PageUpdatePreflight {
	failure := pageUpdateFailure(text)
	return PageUpdatePreflight{Failure: &failure}
}

// pageUpdateHinted is WithEscapeHatchHint: a content failure names validate=false, unless its own text says
// that the flag does not help.
func pageUpdateHinted(text string) PageUpdatePreflight {
	return pageUpdateRefusal(PageWithEscapeHatch(text))
}

// PageWithEscapeHatch adds the validate=false hint to a content failure.
func PageWithEscapeHatch(text string) string {
	if strings.Contains(text, PageWriteEscapeHatchHint) || strings.Contains(text, pageRuleDataSourceNoBypass) {
		return text
	}
	return text + PageWriteEscapeHatchHint
}

func (g *pageUpdateGate) run(ctx context.Context) PageUpdatePreflight {
	request := g.request
	body, problem := PageWriteLoadBody(request.Body, request.BodyFile)
	if problem != "" {
		return pageUpdateRefusal(problem)
	}
	request.Body = body
	if strings.TrimSpace(body) == "" {
		return pageUpdateRefusal("Either 'body' or 'body-file' must provide page body content.")
	}
	if pageWriteIsAppend(request) {
		if full, message := pageWriteUsesFullConfig(body, false); full {
			return pageUpdateRefusal("Append merge cannot use this body: " + message + " See docs://mcp/guides/page-modification for the append diff-form contract.")
		}
	}
	lint, syntax := pageLintBody(body)
	if syntax != "" {
		return g.syntaxRefusal(ctx, syntax)
	}
	var warnings []string
	if !request.Validate && request.Force {
		warnings = append(warnings, PageWriteForceValidateAdvisory)
	}
	if request.Validate {
		failure, found := g.validateBody(ctx, g.target.platformVersion(ctx, body), false)
		if failure != "" {
			return pageUpdateHinted(failure)
		}
		warnings = append(warnings, found...)
		if failure, found = g.validateRunProcess(ctx); failure != "" {
			return pageUpdateHinted(failure)
		}
		warnings = append(warnings, found...)
	}
	if lint.failure != "" {
		return pageUpdateRefusal(lint.failure)
	}
	return PageUpdatePreflight{Warnings: warnings, LintWarnings: lint.warnings}
}

// syntaxRefusal is ResolveSyntaxFailure: a syntax error is often the side effect of something the caller can
// act on, so a malformed argument, a content rule or an unknown environment is reported first. Nothing here
// calls Creatio.
func (g *pageUpdateGate) syntaxRefusal(ctx context.Context, syntax string) PageUpdatePreflight {
	request := g.request
	if !request.Validate {
		return pageUpdateRefusal(syntax)
	}
	if _, problem := pageRuleParseResources(request.Resources); problem != "" {
		return pageUpdateRefusal(pageWriteInvalidResources)
	}
	if _, problem := pageWriteParseOptionalProperties(request.OptionalProperties); problem != "" {
		return pageUpdateRefusal(problem)
	}
	if buttons := pageRuleRunProcessButtonStructure(request.Body); !buttons.valid() {
		return pageUpdateHinted(pageValidationFailedPrefix + strings.Join(buttons.Errors, "; "))
	}
	if markers := pageRuleMarkerIntegrity(request.Body); markers.valid() {
		if failure, _ := g.validateBody(ctx, "", true); failure != "" {
			return pageUpdateRefusal(failure)
		}
	}
	if g.target.Failure != nil && g.named() {
		return pageUpdateRefusal(g.target.Failure.Error())
	}
	return pageUpdateRefusal(syntax)
}

// named reports whether the call itself names an environment.
func (g *pageUpdateGate) named() bool {
	return strings.TrimSpace(g.request.EnvironmentName) != "" || strings.TrimSpace(g.request.EnvironmentURI) != ""
}

// validateBody is PageUpdateTool.ValidateBody. offline runs only what needs no request to Creatio.
func (g *pageUpdateGate) validateBody(ctx context.Context, version string, offline bool) (failure string, warnings []string) {
	request := g.request
	resources, _ := pageRuleParseResources(request.Resources)
	// A replace writes over the page's own body, so its base leaves that body out; an append keeps it.
	base := g.target.mergedConfig(ctx, request.SchemaName, pageWriteIsAppend(request))
	if pageWriteIsMobileBody(request.Body) {
		verdict := pageMobileVerdict(ctx, request.Body, version, resources, base)
		if !verdict.ContentOK {
			return pageValidationFailedPrefix + strings.Join(verdict.Errors, "; "), nil
		}
		if buttons := pageRuleRunProcessButtonStructure(request.Body); !buttons.valid() {
			return pageValidationFailedPrefix + strings.Join(buttons.Errors, "; "), nil
		}
		return "", verdict.Warnings
	}
	stored := func() []string { return g.target.storedKeys(ctx, request) }
	if offline {
		stored = nil
	}
	if failure, warnings = pageUpdateWebVerdict(request.Body, resources, stored); failure != "" {
		return failure, nil
	}
	if charts := pageChartVerdict(ctx, request.Body, version); !charts.valid() {
		return pageValidationFailedPrefix + strings.Join(charts.Errors, "; "), nil
	}
	if offline {
		return "", warnings
	}
	sources := pageRuleDataSourceReferences(request.Body, base.model())
	if !sources.valid() {
		return pageValidationFailedPrefix + strings.Join(sources.Errors, "; "), nil
	}
	return "", append(warnings, sources.Warnings...)
}

// validateRunProcess is ValidateRunProcessButtons: the parameter codes of each run-process button against the
// signature of its process, read once per process. Only a verdict blocks the save; a signature that cannot be
// read is a warning.
func (g *pageUpdateGate) validateRunProcess(ctx context.Context) (failure string, warnings []string) {
	buttons := pageRuleRunProcessConfigs(g.request.Body)
	if len(buttons) == 0 {
		return "", nil
	}
	if g.target.Client == nil && !g.named() {
		return "", []string{pageRunProcessWithoutEnvironment}
	}
	signatures := map[string]ProcessSignatureResponse{}
	for _, button := range buttons {
		if button.ProcessName == nil || strings.TrimSpace(*button.ProcessName) == "" {
			continue
		}
		process := *button.ProcessName
		if g.target.Client == nil {
			warnings = append(warnings, redact.Text(pageRunProcessUnchecked(process, g.target.Failure.Error())))
			continue
		}
		key := strings.ToUpper(process)
		signature, known := signatures[key]
		if !known {
			signature = g.target.Client.GetProcessSignature(ctx, process, "")
			signatures[key] = signature
		}
		switch {
		case !signature.Success && signature.ProcessResolutionFailed:
			return fmt.Sprintf("Run-process button references process '%s' which could not be uniquely resolved on the environment: %s "+
				"Resolve it with get-process-signature and use the returned processCode.", process, signature.Error), nil
		case !signature.Success:
			warnings = append(warnings, pageRunProcessUnchecked(process, signature.Error))
		default:
			problem, found := pageRuleRunProcessSignature(button, signature.Parameters)
			if problem != "" {
				return problem, nil
			}
			warnings = append(warnings, found...)
		}
	}
	return "", warnings
}

func pageRunProcessUnchecked(process, reason string) string {
	return "Run-process button parameter codes for process '" + process + "' were not validated: " + reason
}

// storedKeys reads the keys stored on the schema the request writes; an unusable environment is a failed read.
func (t PageWriteTarget) storedKeys(ctx context.Context, request *PageUpdateRequest) []string {
	return request.stored.read(request.keyTarget(), func() ([]string, error) {
		if t.Client == nil {
			return nil, t.Failure
		}
		return t.Client.pageReadStoredKeys(ctx, request)
	})
}

// ArmPageBaseline is PageBaselineGuard.TryArm for this client: a call that named neither an environment nor a
// URI (this server's CREATIO_* default) is identified by the configured URL. The client is nil when the
// environment cannot be used.
func (c *Client) ArmPageBaseline(request *PageUpdateRequest, outputDirectory string) (string, bool, string) {
	if c != nil {
		c.pageWriteIdentity(request)
	}
	return pageWriteArm(request, outputDirectory)
}

func (c *Client) pageWriteIdentity(request *PageUpdateRequest) {
	if strings.TrimSpace(request.EnvironmentName) == "" && strings.TrimSpace(request.EnvironmentURI) == "" {
		request.EnvironmentURI = strings.TrimSpace(c.config.BaseURL)
	}
}

// PageBaselineWarning is PageBaselineGuard.ForSaveOutcome: the arming warning as it stands after the save.
func PageBaselineWarning(warning string, request *PageUpdateRequest, saved bool) string {
	return pageWriteForOutcome(warning, request, saved)
}

// RefreshPageBaseline is PageBaselineGuard.RefreshOrDrop.
func RefreshPageBaseline(metaPath string, request *PageUpdateRequest, response *PageUpdateResponse) string {
	return pageWriteRefreshOrDrop(metaPath, request, response)
}

// VerifyPage is update-page's best-effort read-back: the page metadata get-page would answer, complete unless
// include-operations is false.
func (c *Client) VerifyPage(ctx context.Context, schemaName string, includeOperations *bool, response *PageUpdateResponse) {
	defer func() { _ = recover() }()
	if result := c.GetPage(ctx, PageGetRequest{SchemaName: schemaName, IncludeOperations: includeOperations}); result.Success {
		response.Page = result.Page
		response.Warnings = append(slices.Clone(response.Warnings), result.Warnings...)
	}
}
