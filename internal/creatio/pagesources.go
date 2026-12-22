package creatio

import (
	"context"
	"slices"
	"strings"
	"sync"
)

// What the body rules need from outside the body: the component catalogs, the configs merged from the parent
// schemas and the lint. Each is read only when a rule can use it.

// pageMergedBase holds the merged configs a body layers over. degraded: the mobile diff needed them and they
// could not be read.
type pageMergedBase struct {
	pageCheckBase
	resolved, degraded bool
}

// pageBaseSource reads the merged configs; a nil source means there is no page to read them from.
type pageBaseSource func() pageCheckBase

// model is the part of the base the data-source check reads.
func (source pageBaseSource) model() func() string {
	if source == nil {
		return nil
	}
	return func() string { return source().Model }
}

// source is how the rules read an already resolved base; nil when nothing asked for one.
func (b pageMergedBase) source() pageBaseSource {
	if !b.resolved {
		return nil
	}
	return func() pageCheckBase { return b.pageCheckBase }
}

// mergedConfig is PageMergedConfigResolver: it reads the page at most once, when the first rule asks. A failed
// read leaves the base empty, so the rules fall back to what the body alone tells them.
func (t PageWriteTarget) mergedConfig(ctx context.Context, schemaName string, keepOwnBody bool) pageBaseSource {
	return sync.OnceValue(func() pageCheckBase { return t.resolveBase(ctx, schemaName, keepOwnBody) })
}

func (t PageWriteTarget) resolveBase(ctx context.Context, schemaName string, keepOwnBody bool) pageCheckBase {
	if t.Client == nil {
		return pageCheckBase{}
	}
	view, err := t.Client.readPageView(ctx, schemaName)
	if err != nil {
		return pageCheckBase{}
	}
	viewModelConfig, modelConfig := view.bundle.get("viewModelConfig"), view.bundle.get("modelConfig")
	if !keepOwnBody {
		if viewModelConfig, modelConfig, err = view.baseConfigs(); err != nil {
			return pageCheckBase{}
		}
	}
	return pageCheckBase{ViewModel: pageConfigText(viewModelConfig), Model: pageConfigText(modelConfig)}
}

func pageConfigText(config *jnode) string {
	if config == nil {
		return ""
	}
	return string(config.stjJSON())
}

// syncBase is PreResolveValidationBases for one page: sync-pages always replaces, so the base leaves the page's
// own body out.
func (t PageWriteTarget) syncBase(ctx context.Context, page PageSyncPageInput) pageMergedBase {
	oracle := pageWriteIsMobileBody(page.Body) && pageRuleMobileDiffNeedsBase(page.Body)
	if !oracle && !pageRuleDataSourcesNeedBase(page.Body) {
		return pageMergedBase{}
	}
	base := pageMergedBase{pageCheckBase: t.resolveBase(ctx, page.SchemaName, false), resolved: true}
	base.degraded = oracle && base.pageCheckBase == pageCheckBase{}
	return base
}

const pageChartWidgetType = "crt.ChartWidget"

// platformVersion is the version whose catalogs the bodies are checked against. Clio probes it for every call;
// here a call whose bodies need no catalog skips the request, because nothing else depends on the answer.
func (t PageWriteTarget) platformVersion(ctx context.Context, bodies ...string) string {
	if t.Client == nil || !slices.ContainsFunc(bodies, pageNeedsCatalog) {
		return ""
	}
	resolution, err := t.Client.componentInfoProbeVersion(ctx)
	if err != nil {
		return ""
	}
	return resolution.version
}

func pageNeedsCatalog(body string) bool { return pageWriteIsMobileBody(body) || pageMayHoldChart(body) }

// pageMayHoldChart: an escape sequence can spell any part of the type name.
func pageMayHoldChart(body string) bool {
	return strings.Contains(body, pageChartWidgetType) || strings.Contains(body, `\`) && strings.Contains(body, `\u`)
}

// pageChartVerdict is ChartWidgetValidation: an unreachable registry skips the check, it does not block a save.
func pageChartVerdict(ctx context.Context, body, version string) pageRuleResult {
	if !pageMayHoldChart(body) {
		// No chart to check, but the walk still refuses a diff whose entries are not objects.
		return pageRuleChartWidgets(body, map[string]*jdocElement{"": nil})
	}
	types, err := pageRuleChartTypeDefinitions(ctx, version)
	if err != nil {
		panic(pageRuleException{"InvalidOperationException", err.Error()})
	}
	return pageRuleChartWidgets(body, types)
}

// pageMobileVerdict is MobilePageValidation: the mobile rules against the catalogs, then, for a body they
// accept, the diff applied over the base and the data-source references. A catalog that cannot be loaded ends
// the call, as in clio.
func pageMobileVerdict(ctx context.Context, body, version string, resources *pageWriteResources, base pageBaseSource) *PageValidationOutcomes {
	catalogs, err := pageRuleMobileCatalogs(ctx, version)
	if err != nil {
		panic(pageRuleException{"ComponentRegistryUnavailableException", err.Error()})
	}
	var declared pageRuleMobileProperties
	if len(catalogs.Declared) > 0 {
		declared = pageRuleMobileProperties{}
	}
	for componentType, names := range catalogs.Declared {
		declared.declare(componentType, names...)
	}
	found := pageRuleMobilePageChecks(body, pageRuleMobilePage(body, catalogs.Allowed, catalogs.WebOnly, declared, resources), base)
	verdict := &PageValidationOutcomes{MarkersOK: true, JSSyntaxOK: true, ContentOK: found.valid(), Errors: []string{}, Warnings: found.Warnings}
	if !found.valid() {
		verdict.Errors = found.Errors
	}
	return verdict
}

// pageLintVerdict is what the lint found in a body: a failure blocks a save even with validate=false.
type pageLintVerdict struct {
	failure  string
	warnings []string
}

// pageLintBody parses a web body and lints it. syntax is the text of the parse error. Mobile bodies are JSON.
func pageLintBody(body string) (lint pageLintVerdict, syntax string) {
	if pageWriteIsMobileBody(body) {
		return lint, ""
	}
	parsed, program := pageRuleSyntaxAndParse(body)
	if !parsed.IsValid {
		return lint, pageSyntaxFormatError(parsed)
	}
	var problems []pageLintFinding
	for _, finding := range pageRuleLint(program) {
		if finding.Severity == pageLintError {
			problems = append(problems, finding)
		} else {
			lint.warnings = append(lint.warnings, pageLintFormatFinding(finding))
		}
	}
	if len(problems) > 0 {
		lint.failure = pageLintFormatErrors(problems)
	}
	return lint, ""
}
