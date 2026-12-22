package creatio

import (
	"context"
	"errors"
	"sync"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/panics"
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
	var crash *panics.Recovered
	loaded := make(chan struct{})
	panics.Go(func() {
		defer close(loaded)
		crash = panics.Try(func() { web, webErr = pageCheckComponentCatalog(ctx, componentInfoWebFlavor, platformVersion) })
	})
	mobile, err := pageCheckComponentCatalog(ctx, componentInfoMobileFlavor, platformVersion)
	<-loaded
	crash.Repanic()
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
