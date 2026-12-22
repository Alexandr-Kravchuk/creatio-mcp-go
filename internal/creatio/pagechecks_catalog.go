package creatio

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/redact"
)

// pageCheckComponentCatalog loads the registry get-component-info reads. A platform version clio cannot read
// means the latest one.
func pageCheckComponentCatalog(ctx context.Context, flavor componentInfoFlavor, platformVersion string) (*componentInfoCatalog, error) {
	version, ok := componentInfoThreePartVersion(platformVersion)
	if !ok {
		version = componentInfoLatestVersion
	}
	fetched, err := componentInfoFetchRegistry(ctx, flavor, version)
	if err != nil {
		return nil, err
	}
	return componentInfoParseCatalog(fetched.content, fetched.resolvedVersion, fetched.source)
}

// pageRuleChartTypeDefinitions is ChartWidgetValidation.ResolveTypeDefinitionsAsync: the types
// pageRuleChartWidgets needs. A registry that is neither cached nor reachable gives none, so clio passes the
// chart check over without a word; every other error of the registry is returned.
func pageRuleChartTypeDefinitions(ctx context.Context, platformVersion string) (map[string]*jdocElement, error) {
	catalog, err := pageCheckComponentCatalog(ctx, componentInfoWebFlavor, platformVersion)
	if errors.As(err, new(componentInfoUnavailableError)) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return pageCheckChartTypes(catalog)
}

// pageCheckMobileCatalogs is what ValidateMobilePage takes from the component registries; it compares all
// these names ignoring case.
type pageCheckMobileCatalogs struct {
	Allowed []string // the types of the mobile registry
	WebOnly []string // the types only the web registry has
	// Declared lists the property names of each mobile type, those every component inherits included. A type
	// that declares none of its own is left out; an empty map switches the property check off.
	Declared map[string][]string
}

// pageRuleMobileCatalogs loads both registries at once, as MobilePageValidation does. Unlike the chart check
// it has no fallback: without a registry the validation of a mobile page fails with that error.
func pageRuleMobileCatalogs(ctx context.Context, platformVersion string) (pageCheckMobileCatalogs, error) {
	var web *componentInfoCatalog
	var webErr error
	loaded := make(chan struct{})
	go func() {
		defer close(loaded)
		web, webErr = pageCheckComponentCatalog(ctx, componentInfoWebFlavor, platformVersion)
	}()
	mobile, err := pageCheckComponentCatalog(ctx, componentInfoMobileFlavor, platformVersion)
	<-loaded
	if err == nil {
		err = webErr
	}
	if err != nil {
		return pageCheckMobileCatalogs{}, err
	}
	catalogs := pageCheckMobileCatalogs{Declared: map[string][]string{}}
	for _, entry := range mobile.entries {
		catalogs.Allowed = append(catalogs.Allowed, entry.ComponentType)
	}
	for _, entry := range web.entries {
		if mobile.lookup[componentInfoFold(entry.ComponentType)] == nil {
			catalogs.WebOnly = append(catalogs.WebOnly, entry.ComponentType)
		}
	}
	for _, entry := range mobile.lookup {
		if names := pageCheckDeclaredNames(entry); len(names) > 0 {
			if mobile.global != nil {
				names = append(names, pageCheckBindingKeys(mobile.global.BaseInputs)...)
			}
			catalogs.Declared[entry.ComponentType] = names
		}
	}
	return catalogs, nil
}

func pageCheckDeclaredNames(entry *componentInfoEntry) []string {
	var names []string
	for _, property := range entry.Properties {
		names = append(names, property.Key)
	}
	return append(append(names, pageCheckBindingKeys(entry.Inputs)...), pageCheckBindingKeys(entry.Outputs)...)
}

func pageCheckBindingKeys(bindings componentInfoBindings) []string {
	keys := make([]string, 0, len(bindings))
	for _, binding := range bindings {
		keys = append(keys, binding.Key)
	}
	return keys
}

// pageRuleMobilePageChecks is the order of MobilePageValidation.RunAsync: the static rules (verdict is what
// ValidateMobilePage found), and only when they pass the differ and the data-source checks, which share one
// read of the page's merged config. resolveBase is nil when there is no page to read.
func pageRuleMobilePageChecks(body string, verdict pageRuleResult, resolveBase func() pageCheckBase) pageRuleResult {
	if !verdict.valid() {
		return verdict
	}
	var inheritedModel func() string
	if resolveBase != nil {
		resolveBase = sync.OnceValue(resolveBase)
		inheritedModel = func() string { return resolveBase().Model }
	}
	verdict.merge(pageRuleMobileDiffApply(body, resolveBase))
	verdict.merge(pageRuleDataSourceReferences(body, inheritedModel))
	return verdict
}

const pageCheckDegradedValidation = "the mobile apply oracle falls back to the insert-path-seeded base and the data-source check reports that it did not run."

// pageCheckPageRead is what get-page answers for the merged config of a page. A failure get-page reports itself
// is a Reason; an error next to it is one get-page did not get to handle, such as an unknown environment.
type pageCheckPageRead struct {
	Found  bool
	Reason string // why the page has no bundle, "" when get-page did not say
	Config pageCheckBase
}

// pageRuleMergedConfig is PageMergedConfigResolver.ResolveMergedConfig: the config a body is checked against.
// read reads the page; with excludeOwnBody it leaves the page's own body out of the merge, because every mode
// but append replaces that body. A page that cannot be read gives an empty base and a redacted warning. A
// cancelled read gives neither: clio lets the cancellation through, so the caller checks its context. warn may
// be nil.
func pageRuleMergedConfig(schemaName, mode string, read func(excludeOwnBody bool) (pageCheckPageRead, error), warn func(message string)) pageCheckBase {
	if read == nil || pageCheckBlank(schemaName) {
		return pageCheckBase{}
	}
	if warn == nil {
		warn = func(string) {}
	}
	page, err := read(!pageCheckIsWord(mode, "append"))
	head := "Validation base for '" + schemaName + "' "
	switch {
	case errors.Is(err, context.Canceled):
	case err != nil && pageCheckIsAccessDenied(err.Error()):
		warn(redact.Text(head + "could not be resolved: ACCESS DENIED (" + err.Error() + ") — check the environment credentials/permissions; " + pageCheckDegradedValidation))
	case err != nil:
		warn(redact.Text(head + "failed to resolve: " + err.Error() + "; " + pageCheckDegradedValidation))
	case !page.Found:
		reason := page.Reason
		if reason == "" {
			reason = "no bundle returned"
		}
		warn(redact.Text(head + "could not be resolved (" + reason + "); " + pageCheckDegradedValidation))
	default:
		return page.Config
	}
	return pageCheckBase{}
}

func pageCheckIsAccessDenied(message string) bool {
	message = strings.ToLower(message)
	return slices.ContainsFunc([]string{"401", "403", "unauthorized", "forbidden", "access denied"},
		func(sign string) bool { return strings.Contains(message, sign) })
}
