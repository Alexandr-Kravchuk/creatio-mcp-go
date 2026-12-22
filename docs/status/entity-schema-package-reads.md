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
- **`sync-schemas` `seed-data`** (standalone and inline `seed-rows`) was refused as "not supported by this server yet".
  It now runs `create-data-binding-db` and reports its lines. It is tried once: repeating an insert after a lost answer
  could apply the rows twice.
- **`clio-run` / `clio-run-destructive`**: `args` that is a string, a number or an array is refused with clio's
  `invalid-parameter-type` text; `args` that is missing or null is refused by the entity-schema tools with clio's
  "The arguments dictionary is missing a value for the required parameter 'args'". An empty object still reaches the
  tool.

- **`import-schema`** refused a bundle that `export-schema` had just written: "The bundle does not name a schema". The
  platform's exporter (`Terrasoft.Core.SchemaExport.SchemaExporter.FormatExportedSchema`) puts a line break before every
  `\n` of the finished JSON, so the metadata string holds raw CR and LF, which Go's parser refuses and Newtonsoft keeps.
  The payload is now read as Newtonsoft reads it (`internal/creatio/schematransfer_json.go`). Where Newtonsoft fails too
  (a `\\n` of the metadata becomes a backslash before a line break), the names come from `descriptor.json`, as in clio;
  the payload is always sent as it is. A `Name` that is an object, in either file, no longer ends the whole server.
- **`export-schema`** wrote `metadata.json`, `properties.json` and `resources/` only for a payload without line breaks,
  so for no real one, and said nothing about it. All files now have clio's content, `descriptor.json` its member order.
- The ClioGate routes of both tools are read whatever the HTTP status, with clio's texts for an answer that is not JSON,
  and wait up to 10 minutes instead of 45 seconds (clio sets no limit).

`SchemaSyncTool_Should_Keep_Messages_On_The_Correct_Operation` did not fail because of `IsODataBuildRunning`. In the CI
answer that check left only a warning and both creates succeeded; the batch stopped at the refused `seed-data`.

## How it was compared

- **A canned Creatio, clio and this server side by side**: `scripts/fake-stands/entity-schema/compare.py` (its header has
  the command). Null members, generated ids, durations and clio's `ping` are ignored. It exits with 1 on a difference
  that is not listed below.

  | Suite | Calls | Match before the change | Match now |
  |---|---|---|---|
  | `reads`: a normal and a bare layer; the designer, `SysPackage`, `SysSchema` and runtime-schema routes answering a page, a fragment, XML with a byte-order mark, an empty body, text, `null`, a refusal, no schema, HTTP 500 | 104 | 20 | 97 |
  | `arguments`: the entity-schema tools and `clio-run` with wrong types, unknown keys, missing and non-object `args` | 105 | 14 | 96 |
  | `sync`: `sync-schemas` with `seed-data` alone, inline `seed-rows`, a mixed batch sent twice, and failures of the insert, the binding save, the schema and package reads and `IsODataBuildRunning`; the bodies of the writes are compared too | 24 | 3 | 19 |
  | `transfer`: `export-schema` and `import-schema` with payloads formatted as the platform does, the files of the bundle byte for byte, bundles edited by hand, and failures of the three ClioGate routes | 220 | 112 | 219 |

  The operations of `SchemaSyncTool_Should_Keep_Messages_On_The_Correct_Operation` are one of the `sync` batches: four
  results, each with its own messages, the same as clio's.

  For `IsODataBuildRunning` answered with an HTML page, a refusal or an empty body, clio and this server print the same
  warning and publish.
- **clio's e2e tests that need no stand** (`EntitySchemaDesignerHtmlResponseE2ETests`,
  `FindEntitySchemaNonJsonResponseE2ETests`, `SchemaSyncTool_Should_Return_Invocation_Error_*`): 6 failed before the
  change, 6 passed after it, none skipped. clio itself: 6 passed.
  The refusal of a non-object `args` also fixed `UpsertDataBindingRowDb_Should_Return_Invocation_Error_When_Args_Have_Invalid_Type`.
  `CreateDataBindingDb_*` and `RemoveDataBindingRowDb_Should_Return_Invocation_Error_When_Args_Wrapper_Is_Missing` still
  fail: the handlers of those tools (`tool_data_binding_db.go`) do not refuse a missing `args`; not changed here.
- **Go unit tests**: each of 13 changes was taken out in a copy of the repository and at least one test failed every time.

**Not checked live.** No Creatio stand was used, so these still need one:

- `EntitySchemaToolE2ETests`: `EntitySchemaTools_Should_Complete_Create_Read_Modify_Flow`,
  `SetEntitySchemaProperties_Should_Set_Primary_Display_Column_And_Read_It_Back`,
  `SetEntitySchemaProperties_Should_Rename_Schema_Caption_And_Read_It_Back`,
  `SetEntitySchemaProperties_Should_Refuse_Caption_Culture_Absent_From_Environment`,
  `ModifyEntitySchemaColumn_Should_Accept_Money_Alias_For_Currency2_Column`, `CreateLookup_Should_Create_BaseLookup_Schema`,
  `CreateLookup_Should_Create_BaseLookup_Schema_When_Columns_Are_Omitted`,
  `UpdateEntitySchema_Should_Add_BinaryLike_Columns_And_Read_Back_Friendly_Types`,
  `UpdateEntitySchema_Should_Add_ImageLookup_Column_Referencing_SysImage`,
  `GetEntitySchemaProperties_Should_Return_Stable_Contact_Metadata`;
- `EntitySchemaRequiredColumnsE2ETests`: `GetProperties_ShouldFilterRequiredColumns_WhenRequested("CrtCoreBase")`;
- `SchemaSyncToolE2ETests`: `SchemaSyncTool_Should_RoundTrip_Read_Shape_For_Add_Modify_Remove`,
  `SchemaSync_ExistingSchema_*`, `SchemaSync_IdenticalReplay_*`, `SchemaSync_ShouldPersistReplacement_WhenBaseExistsInAnotherPackage`
  (two cases), `SchemaSyncTool_Should_Keep_Messages_On_The_Correct_Operation`;
- `SchemaTransferToolE2ETests`: `SchemaTransfer_Should_RoundTrip_Export_And_Import_Against_A_Live_Environment`. clio fails
  it too on a site whose platform has neither import overload; there this server has to end with the same two messages,
  "Plan: REPLACE schema ..." and "This Creatio version exposes neither ...";
- the three new cases of `scripts/parity-cases/group-a.json`.

## Known differences

- A column whose `dataValueType` is null in the merged answer: clio refuses the whole answer, this server reads it as 0.
  Seen only on the fake.
- Members without a value are `null` here and absent in clio, and this server adds `structuredContent`; both were so
  before this change, for every tool that answers through `structuredToolResult`.
- A `Const` default whose value is an object: clio answers `{"a": []}` for `{"a": 1}`; this server answers the value.
- An HTML page that mentions a login without being the sign-in page: the answers match, but this server logs in again
  and repeats the request once, because the shared client recognises a sign-in page by looser signs (`client.go`).
- When the lookup of contributing packages fails, clio has already read the package's dependencies in parallel; this
  server stops. The answers match.
- A JSON answer of the wrong kind (an array) names clio's own type in clio, "the expected response" here. A fault
  further inside a JSON body keeps Go's wording.
- `seed-data` when a service answers with an HTML page (the insert, the binding save, the schema or the package read):
  the binding code of `create-data-binding-db` still says "returned HTML instead of JSON; authentication or routing
  failed", where clio has its own text for each. The same wording is left in `get-app-info` and
  `dataforge-get-table-columns`.
- `seed-rows` values are previewed in alphabetical order in "Created row: ... (a=b, ...)"; clio keeps the caller's order.
- `properties.json`, `metadata.json` and `resources/` of a bundle: clio rewrites a text that looks like a date
  (`13:00:00.000Z` as `13:00:00Z`); this server keeps it. Import does not read these files.
- A `LocalizableValues` culture with a path separator: this server writes no file for it and warns; clio follows the path.
- Shared dispatcher, not changed here: clio has another text for unknown keys of a direct call, for a direct call with
  `{}` or `{"args": null}`, and for an unknown tool name; it ignores unknown keys next to `command`.
