package creatio

import "slices"

// The page body rules of clio 8.1.0.142 (SchemaValidationService and its neighbours), one Go function per C#
// method, compared in pagerules_golden_test.go with answers recorded from clio itself. A rule is named
// pageRule plus the C# name without "Validate"; its file is pagerules_*.go.

// pageRuleKind is SchemaValidationErrorKind: the identity of a rejection some caller branches on.
type pageRuleKind string

// pageRuleUnresolvedLabel is the one verdict a resource key already stored on the schema can clear.
const pageRuleUnresolvedLabel pageRuleKind = "UnresolvedLabelResource"

// pageRuleResult is SchemaValidationResult. clio's IsValid is "no errors" except where a rule sets it alone.
type pageRuleResult struct {
	Errors   []string
	Warnings []string
	Kinds    []pageRuleKind
}

func (r *pageRuleResult) valid() bool { return len(r.Errors) == 0 }

func (r *pageRuleResult) fail(message string) { r.Errors = append(r.Errors, message) }

func (r *pageRuleResult) failKind(kind pageRuleKind, message string) {
	r.fail(message)
	r.addKind(kind)
}

func (r *pageRuleResult) warn(message string) { r.Warnings = append(r.Warnings, message) }

func (r *pageRuleResult) addKind(kind pageRuleKind) {
	if !slices.Contains(r.Kinds, kind) {
		r.Kinds = append(r.Kinds, kind)
	}
}

func (r *pageRuleResult) has(kind pageRuleKind) bool { return slices.Contains(r.Kinds, kind) }

// merge is MergeResult: the source's errors, warnings and kinds after the target's own.
func (r *pageRuleResult) merge(source pageRuleResult) {
	r.Errors = append(r.Errors, source.Errors...)
	r.Warnings = append(r.Warnings, source.Warnings...)
	for _, kind := range source.Kinds {
		r.addKind(kind)
	}
}

// pageRuleException is a .NET exception a rule lets escape. Rules panic with it; pageRuleGuard turns it into
// the error that clio's tool-level catch reports.
type pageRuleException struct{ typeName, message string }

func (e pageRuleException) Error() string { return e.message }

// pageRuleGuard runs rules and returns the exception that ended them, if one did.
func pageRuleGuard(run func()) (err error) {
	defer func() {
		if fault := recover(); fault != nil {
			exception, ok := fault.(pageRuleException)
			if !ok {
				panic(fault)
			}
			err = exception
		}
	}()
	run()
	return nil
}
