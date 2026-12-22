# Entity-schema reads from a package, and `sync-schemas` (clio 8.1.0.142)

Started from the clio e2e tests that passed against clio 8.1.0.142 and failed against this server (2026-12-22).

## What changed

- **`get-entity-schema-properties` with `package-name`** was refused. It now reads that package's layer through the
  schema designer (`GetSchemaDesignItem`, `useFullHierarchy: false`): own columns first, then the inherited ones, both
  in the designer's order; `indexes-count`, `ssp-available`, `use-record-deactivation`, `use-deny-record-rights` and
  `use-live-editing` have values here (the merged view has none); `required-only` filters the columns and leaves the
  counts alone. Code: `internal/creatio/schemapackageread.go`. Arguments are bound as clio binds them: a wrong type, an
  unknown key, then the environment, then `schema-name`.
- **`get-entity-schema-column-properties` with `package-name`** already worked but had its own loader with its own
  failure texts. Both tools now share the loader of the entity-schema write tools, so a schema the designer cannot open
  is explained the same way: the packages that contribute it, and `add-package-dependency`.
- **An answer that is not JSON** is named as clio names it (`internal/creatio/schemaselect.go`): `find-entity-schema` and
  the package lookup say "SelectQuery returned an HTML page instead of JSON"; the designer says "answered with an
  HTML/XML page instead of JSON"; a page counts as the sign-in page only when it names Creatio's sign-in route; the
  merged reads give the serializer's own text, whatever the HTTP status. The page itself is never repeated.
  The merged reader is shared, so `get-app-info`, `dataforge-get-table-columns` and the record watcher of `run-process`
  report a broken schema answer with the same text; in clio they share one reader too.
- **`sync-schemas` `seed-data`** (standalone and inline `seed-rows`) was refused as "not supported by this server yet".
  It now runs `create-data-binding-db` and reports its lines. It is tried once: repeating an insert after a lost answer
  could apply the rows twice.
- **`clio-run` / `clio-run-destructive`**: `args` that is a string, a number or an array is refused with clio's
  `invalid-parameter-type` text; `args` that is missing or null is refused by the entity-schema tools with clio's
  "The arguments dictionary is missing a value for the required parameter 'args'". An empty object still reaches the
  tool.

`SchemaSyncTool_Should_Keep_Messages_On_The_Correct_Operation` did not fail because of `IsODataBuildRunning`. In the CI
answer that check left only a warning and both creates succeeded; the batch stopped at the refused `seed-data`.

## How it was compared

- **Stub Creatio, clio and this server side by side**, 104 calls: normal and bare layers, and each of the designer,
  `SysPackage`, `SysSchema` and runtime-schema routes answering an error page, a sign-in page, a fragment, XML with a
  byte-order mark, an empty body, text, `null`, a refusal, no schema, HTTP 500. Null members were ignored, clio's
  `ping` was ignored, and the order of the calls was not compared. 97 match; the other 7 are listed below.
- **Argument handling**, 105 calls of the entity-schema tools and `clio-run`: 96 match; the other 9 are listed below.
- **clio's e2e tests that need no stand** (`EntitySchemaDesignerHtmlResponseE2ETests`,
  `FindEntitySchemaNonJsonResponseE2ETests`, `SchemaSyncTool_Should_Return_Invocation_Error_*`): 6 failed before the
  change, 6 passed after it, none skipped. clio itself: 6 passed.
- **Go unit tests**: each of 13 changes was taken out in a copy of the repository and at least one test failed every time.

Not run: the tests that need a stand (`EntitySchemaToolE2ETests`, `EntitySchemaRequiredColumnsE2ETests`, the stand part of
`SchemaSyncToolE2ETests`) and the three new cases of `scripts/parity-cases/group-a.json`.

## Known differences

- Members without a value are `null` here and absent in clio, and this server adds `structuredContent`; both were so
  before this change, for every tool that answers through `structuredToolResult`.
- A `Const` default whose value is an object: clio answers `{"a": []}` for `{"a": 1}`; this server answers the value.
- An HTML page that mentions a login without being the sign-in page: the answers match, but this server logs in again
  and repeats the request once, because the shared client recognises a sign-in page by looser signs (`client.go`).
- When the lookup of contributing packages fails, clio has already read the package's dependencies in parallel; this
  server stops. The answers match.
- A JSON answer of the wrong kind (an array) names clio's own type in clio, "the expected response" here. A fault
  further inside a JSON body keeps Go's wording.
- `seed-rows` values are previewed in alphabetical order in "Created row: ... (a=b, ...)"; clio keeps the caller's order.
- Shared dispatcher, not changed here: clio has another text for unknown keys of a direct call, for a direct call with
  `{}` or `{"args": null}`, and for an unknown tool name; it ignores unknown keys next to `command`.
