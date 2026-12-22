package creatio

import "encoding/json"

// lenientJSON reads the first element of a JSONH text as strict JSON. JSONH is JSON plus comments, single-quoted,
// triple-quoted and quoteless strings, optional commas and a braceless root object. Errors carry clio's wording,
// `Result was error: "<JSONH message>"`.
func lenientJSON(text string) (raw json.RawMessage, err error) {
	err = pageRuleGuard(func() { raw = json.RawMessage(pageCheckJSONH(text)) })
	return raw, err
}
