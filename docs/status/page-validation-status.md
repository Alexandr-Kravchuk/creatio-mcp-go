# Page validation: update-page, sync-pages, validate-page (clio 8.1.0.142)

Until now the three tools ran only the structural part of clio's page validation and said so in a warning. They now run
all of it, in clio's order and with clio's texts, and the warning is gone. The save-conflict checks were brought to clio
8.1.0.142 in the same change.

## What runs

| Check | Go | clio |
|---|---|---|
| JavaScript syntax, with the parser's line, column and message | `internal/jsparser`, `pagerules_syntax.go` | Acornima, `PageBodySyntaxValidator` |
| AST lint; blocks a save with `validate=false` too | `pagerules_lint.go` | `PageBodyAstLinter` |
| Markers, section content, bindings, captions and inline literals, handlers, converters, validators, deps, context | `pagerules_*.go` | `SchemaValidationService` |
| Mobile bodies, applied to the page's base | `pagerules_mobile*.go`, `pagechecks_mobilediff.go` | `MobilePageValidation` and the mobile appliers |
| Charts, run-process buttons and the process signature, placement slots, parent names, data sources, merges that change nothing | `pagechecks_*.go` | the classes named after each check |
| Which rule runs when, per tool | `pagechain.go` | `PageUpdateTool`, `PageSyncTool`, `PageValidateTool` |
| What a rule needs from Creatio or a catalog: stored resource keys, the inherited model, the mobile base, components | `pagekeys.go`, `pagesources.go` | the same tools and `PageUpdateCommand` |

- A body is judged before the environment and the schema are looked up. What needs the environment comes after.
- The component catalog, and with it the version request to the stand, is read only for a mobile body or one that may
  hold a chart. clio reads it for every body; the answer is the same.
- The `.clio-pages` baseline guard, pinned checksums, `force`, the "detection did not run" warning and the digest follow
  8.1.0.142. After a save the Designer Presence event is sent over a WebSocket or SignalR.
- Arguments are bound as clio binds them, `get-page` and `get-page-hierarchy` included: an unknown name is ignored, at the
  top level and inside a page of `sync-pages`; a name in another letter case (`Dry-Run`) is the documented name; a
  refusal repeats the caller's spelling.
- Failed results of `clio-run` are redacted in the spelling clio redacts (`"` as `\u0022`), so the same words are cut.

## How it was compared

- `internal/creatio/testdata/pagerules/tools.jsonl.gz`: clio's answers of the three tools for 2,471 bodies: those of
  clio's own unit tests, alone and placed in a whole page, and pages with two or more defects, which show the order of the
  rules. `TestPageToolsAnswerBodiesLikeClio` replays them. `scripts/record-page-answers.py` records them again from any
  `clio.dll`; no stand is needed.
- The rules, the parser and the lint have recorded answers of their own in the same directory and in
  `internal/jsparser/testdata`.
- Against a fake Creatio, both servers side by side: 22,968 calls of the three tools over 2,088 bodies, and `get-page`
  over the same bodies. The calls that differ all have one body, the first known difference below. Another 517 calls over
  47 pages with unusual numbers, dates and JSONH forms gave equal answers. Stored keys,
  inherited sources, mobile bases, process signatures and refused requests were compared the same way.
- The requests of a save, against the same fake: 55 calls (pinned, on a baseline, without one, after an outside change,
  forced, dry run, read-back, redirected, append, stored caption keys, two schemas of one name, a schema outside the
  design package, a refused or broken save). Both servers sent the same page requests in the same order with the same
  bodies, except that clio writes out `"trimDateTimeParameterToDate": false` in filters. clio also signs in again, pings
  and reads the version of the stand for most calls.
- Unknown and differently spelled argument names: 38 variants for each of `update-page`, `sync-pages` (top level and inside
  a page), `validate-page`, `get-page` and `get-page-hierarchy`, through `clio-run`. One differs, the last known
  difference below.
- clio's own e2e suite, 155 page tests, without a stand: the same outcome, test by test, as with clio's server.
- The page tests of that suite against the fake Creatio, one class at a time, with clio's own server next to it:
  `PageSyncToolE2ETests` 32 of 32, `PageUpdateToolE2ETests` 46 of 49, the get, list and validate classes 64 of 72 (clio 65).
  Failed with both servers: the two `PageWriters_ShouldPreserveMappings_…` (the fake has no `create-page`; the same body
  saved by both tools comes back unchanged), the Designer Presence test (it looks its environment up in the settings of the
  user who runs it) and `PageValidateTool_Should_Skip_Binding_In_Property_The_Registry_Does_Not_Declare`. Failed only here:
  `PageListTool_Should_Reject_Legacy_AppCode_Alias`, not a page write tool. Six more need the seeded application and did
  not run.
- Not checked on a live stand: the Designer Presence event, a generated page of a new application, and anything the fake
  answers differently from Creatio.

## An unchanged checksum after a save

Two replacing schemas with one name in one design package make the designer save one and read the other, so `newChecksum`
does not change and a pinned save is refused. clio answers the same: 12 orderings of the two schemas on the fake gave
equal answers. In one test run, after a restart of the site, every save went to one schema and every read showed the body of
the other. A fake that names the first and returns the body of the second gives that picture, with both servers alike.

Such a pair appears when two saves of a page with no replacing schema overlap, because each finds none and creates one.
Two clio CLI processes do it, without any MCP server; clio's e2e test `ClioPagesMetaJson_Should_StayWhole_When_TwoProcessesSaveOneSchema`
starts exactly that, so on a fresh stand it can leave the pair for the page tests that follow.

Inside one server it must not happen, and two causes were removed here:

- `update-page`, `sync-pages`, `create-page`, `get-page` and `get-page-hierarchy` run one at a time per environment and
  account, as in clio (`pagequeue.go`). Before, two saves at once left two schemas; clio's server left one.
- Page requests have no time limit of their own, as in clio. Before, a lookup in the design package that took over 45 s
  read as "no such schema", and a save that took over 100 s was reported as failed while Creatio still stored it; the next
  save then created a second schema.

`localize-page` does not wait in that queue yet. It never creates a schema, but a save that lands between its read and its
write is overwritten.

## Known differences

- Nesting. clio's parser refuses a body when its stack runs out: at 378 nested arrays, 319 parentheses, 305 functions,
  256 objects. This server refuses such a body with the lint's text, from about 1,000 levels; its parser stops at
  4,000 functions or 12,000 brackets.
- `newModifiedOn` and `conflictDetails.modifiedOn`: clio prints the date in its host's culture, this server the value
  Creatio sent.
- SignalR presence uses the WebSockets transport only; clio falls back to the other two.
- `sync-pages` with `null` in `pages`: clio fails with "Object reference not set…"; this server names the item.
- A run-process button whose process cannot be read, because Creatio refuses the request or answers without a schema: both
  servers save and warn, the reason in the warning is worded differently ("SelectQuery failed: …").
- Validator params clio declares missing are listed in its culture's order; here names with letters outside ASCII are
  sorted by character code.
- A lone surrogate escape (`"\uDE00"`) in a name or a text: clio's reader throws, this one reads U+FFFD.
- One argument given twice in different letter case (`validate` and `Validate`): clio takes the last one, this server the
  documented spelling, because its arguments carry no order.
