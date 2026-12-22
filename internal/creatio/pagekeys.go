package creatio

import (
	"context"
	"strings"

	"github.com/Alexandr-Kravchuk/creatio-mcp-go/internal/redact"
)

// The resource keys a page schema already stores: clio's PersistedResourceKeyReader. A label or a caption
// bound to a key that neither the body nor the resources argument supplies is still fine when the schema holds
// that key. Reading the keys costs several requests, so a rule asks for them only when nothing else resolves a
// binding, and one tool call reads each schema once.

// pageKeyTarget names what is read: the redirect arguments decide which schema a page name resolves to.
type pageKeyTarget struct{ packageUID, schemaUID, schemaName string }

func (r *PageUpdateRequest) keyTarget() pageKeyTarget {
	return pageKeyTarget{r.TargetPackageUID, r.TargetSchemaUID, r.SchemaName}
}

// pageStoredKeys is the cache of one tool call.
type pageStoredKeys struct {
	keys     map[pageKeyTarget][]string
	failures map[pageKeyTarget]string
}

func newPageStoredKeys() *pageStoredKeys {
	return &pageStoredKeys{keys: map[pageKeyTarget][]string{}, failures: map[pageKeyTarget]string{}}
}

// read returns the keys of the target. A failed read leaves the stricter verdict and its reason, and is tried
// again by the next rule that asks: one timeout must not decide for the whole call.
func (s *pageStoredKeys) read(target pageKeyTarget, read func() ([]string, error)) []string {
	if s == nil {
		keys, _ := read()
		return keys
	}
	if keys, ok := s.keys[target]; ok {
		return keys
	}
	keys, err := read()
	if err != nil {
		detail := err.Error()
		if strings.TrimSpace(detail) == "" {
			detail = "The target schema context could not be resolved."
		}
		s.failures[target] = redact.Text("Persisted resource keys could not be read; the stricter resource-key verdict stands. " + detail)
		return nil
	}
	s.keys[target] = keys
	delete(s.failures, target)
	return keys
}

// forget drops what is known about a schema: a save registers keys.
func (s *pageStoredKeys) forget(target pageKeyTarget) {
	if s != nil {
		delete(s.keys, target)
		delete(s.failures, target)
	}
}

// warning is the reason the last read of the target failed, or "".
func (s *pageStoredKeys) warning(target pageKeyTarget) string {
	if s == nil {
		return ""
	}
	return s.failures[target]
}

// pageReadStoredKeys resolves the schema the request writes and reads its keys.
func (c *Client) pageReadStoredKeys(ctx context.Context, request *PageUpdateRequest) (keys []string, err error) {
	defer pageRecoverError(&err)
	target, failure := c.pageWriteResolveContext(ctx, request)
	if failure != nil {
		return nil, pageKeyError(failure.Error)
	}
	return c.pageStoredKeysOf(ctx, target)
}

// pageStoredKeysOf reads the keys of a resolved schema. A schema this save creates copies the strings of the
// one it replaces, which is what templateSchemaUID names then.
func (c *Client) pageStoredKeysOf(ctx context.Context, target *pageWriteContext) (keys []string, err error) {
	defer pageRecoverError(&err)
	schema, problem := c.pageWriteGetSchema(ctx, target.templateSchemaUID)
	if schema == nil {
		return nil, pageKeyError(problem)
	}
	return target.resolvableKeys(schema.get("localizableStrings")), nil
}

type pageKeyError string

func (e pageKeyError) Error() string { return string(e) }

// pageRecoverError turns a recovered page fault into the error clio's catch reports.
func pageRecoverError(err *error) {
	if recovered := recover(); recovered != nil {
		*err = pageKeyError(pageWriteRecoveredText(recovered))
	}
}

// resolvableKeys are the given strings' keys and those of the schemas the page extends: GetSchema omits a key
// that a replacing schema of another package declares, although it renders.
func (w *pageWriteContext) resolvableKeys(localizableStrings *jnode) []string {
	keys := pageRuleExistingKeys(localizableStrings)
	own := pageLayerIndex(w.hierarchy, w.editableUID)
	if own < 0 {
		return keys
	}
	for _, layer := range w.hierarchy[own:] {
		keys = append(keys, pageRuleExistingKeys(layer.LocalizableStrings)...)
	}
	return keys
}

func pageLayerIndex(hierarchy []pageLayer, schemaUID string) int {
	for index := range hierarchy {
		if pageWriteSchemaUIDsMatch(hierarchy[index].UID, schemaUID) {
			return index
		}
	}
	return -1
}
