# T28: differences clio's e2e suite found (clio 8.1.0.142)

Clio's own e2e suite (`clio.mcp.e2e`) ran against creatio-mcp-go v0.2.1 in CI. This is the list of smaller behaviour
differences it showed, what was changed, and what is still open. The texts and shapes come from the 8.1.0.142 source;
the CI failure texts were used only to find the place.

## Changed

| Difference | Cause | Now |
|---|---|---|
| A call without the `args` record ran the tool | the SDK handed an empty object to the tool | refused before the tool runs, with clio's binder text (`call_guard.go`). Tools whose `args` clio does not require are listed in `toolsWithoutArgsRecord`. With `CREATIO_*` variables set the call stays accepted, because the target is known without arguments |
| `get-schema-name-prefix` with a rejected credential had no `correlation-id` | the failure was returned without one | the answer and the forwarded `notifications/message` line carry the same id (`forwardFailure`) |
| `get-`, `list-`, `create-` and `update-sys-setting` failures had no `correlation-id` | the shared classifier did not make one | every classified failure gets an id and a log line in one place (`newSysSettingFailure`), and the tools forward that line. A setting created without its value is a success with an id; as in clio, no line is forwarded for it |
| `create-sys-setting`, `update-sys-setting` sent `"value":null` when there is no value | the field was always written | absent, as in clio |
| `odata-read`, `odata-read-to-file`: `unknown-members` missing for an unknown column | the `$metadata` request sent `Accept: application/json`; the OData library Creatio uses then answers JSON, and the CSDL reader needs the XML (measured on the library, not on a stand) | no `Accept` header, as in clio (`dataWriteGet`). The same request feeds the field check before `odata-update` and the value types of `odata-create`, which until now fell back to the slower probe, or to no types (then a text column holding a date-like value was refused) |
| `list-pages` refused `app-code` with plain text | the refusal was a tool error | clio's JSON envelope with the alias hint |
| `get-package-file` returned `content: ""` for a refused path | the field was always written | absent on failure; `files` is `[]`, and the path texts are clio's |
| `get-app-info`, `list-app-sections` sent no progress | no heartbeat | the heartbeat clio sends, when the caller gives a progress token |
| `clio-run` and direct calls: unknown and renamed names, malformed requests | generic texts | clio's `unknown-tool` answer with suggestions, renamed names resolved, clio's shape errors |
| A flat call with an unknown key ran the tool, or got the tool's own answer | each tool checked its own keys | clio's refusal before the tool runs, for every tool in `tools/list`; the same for keys that differ only in casing; one `mcp-argument-shape` line on standard error per tool and outcome, without values (`argument_shape.go`) |
| A read as a whole had no time limit; only its single HTTP requests had one | no response deadline for reads | clio's `creatio-timeout` envelope after 120 s, `CLIO_MCP_READ_DEADLINE_SECONDS` (`read_deadline.go`). `list-pages`, `list-app-sections`, `execute-esq`, `odata-read`, `compile-status` and `restart-status`, which clio runs in worker processes, take `CLIO_MCP_WORKER_BUDGET_SECONDS` and its envelope instead. The bounded tools are the ones clio's attributes give |
| `list-app-sections`, `list-pages`: texts for a missing application or primary package | own wording | clio's texts |
| A direct call of a hidden tool had no advisory | not ported | clio's advisory block and `_meta` |
| A failed direct call of a hidden tool started with `MCP tool` | one text for every direct call | `Error: tool '<name>' failed:`, as clio's dispatcher writes it; tools in `tools/list` keep `MCP tool` |
| `clio-run` refused any member next to `command` and `args` | strict decoding | ignored, in both call shapes; the two names match by exact spelling |
| `compile-creatio` stopped when the client stopped waiting for it | a cancelled call cancelled its work | the compile goes on and `compile-status` reports it (`runDetachedOperation`). The same for the restarts, `install-process-builder`, `install-dashboards-migrator` and `create-app-section`, which clio starts the same way. A call cancelled before its tool starts still runs nothing |
| A second `compile-creatio` was an ordinary command failure | the tool's own text; the published clio refuses in its dispatcher | `isError` with `error-class` `clio-configuration-build-in-progress` and clio's text. `install-process-builder` now shares the reservation, which that text promises |
| `compile-status` left out an empty `compilation-history` or `older-failures` | empty lists were dropped | `[]` when the history was read, absent when it was not |
| A Creatio that sets only the `CRT_CSRF` cookie refused the calls of a login session | only `BPMCSRF` was known | the token goes back in a header named after its cookie, `CRT_CSRF` first, as Creatio.Client does. This concerns every tool on a login and password, not only `upload-image` |
| `check-theming-access` reported only the HTTP status when the service is missing | a non-2xx answer was not read | clio's texts for an empty, an HTML and a non-JSON answer, with the route in place of the full URL |
| `verify-oauth-app` refused another path on the configured IdentityService | the configured secret was sent only to the very same URL | sent to the same scheme, host and port. Another host, port or scheme still needs credentials of its own, which clio does not ask for (deliberate) |
| `experimental` added a second `features` section to a file that spells it `Features` | sections were looked up by exact case | one section, renamed to clio's spelling in its place; the same for the knowledge sections |
| `send-telemetry` had no served-content attributes | not ported | `guidance_reads`, `guidance_rereads`, `guidance_bytes`, `contract_reads`, `contract_bytes` once the process has served something, and `guidance_library_version` for clio's own library (`internal/telemetry/served.go`) |
| `add-package` with an environment ended with exit code 1; `download-configuration-by-environment` and `restore-workspace` failed as well | cliogate answers `GetAutogeneratedFolder` with an empty body for a package the site does not have, such as the new one; an empty file was read as a damaged archive | no bytes, no files, as in clio, in every reader of a package archive (`ReadPackageArchive`). Text and a wrong checksum stay an error, with clio's text. An archive that is cut short stays an error too: clio takes it for a complete one and loses the missing files without a word (deliberate) |
| `add-package` returned the exit code of the configuration download that follows it | the exit codes were added up | the failure is in the messages and the exit code is 0, as `FollowUpChain` in clio answers |
| `get-tool-contract` with several names was larger than clio's reply | only single contracts were shortened | clio's `ToolContractShortForm.Fit`, with sizes counted as System.Text.Json writes them (`contract_fit.go`) |

Two text changes reach more tools than the ones above, both towards clio: a DataService read that gets an HTML page is
now reported with clio's provider text (`atfReadFailure`, also used by the system-setting reads), and `list-apps` leaves
out `sections` and `pages` when they are not loaded.

`main.go` has one added line, `addCallGuards(server)`, and one changed line in `clioRunInput`.

## Already on main

- `add-package` and `add-item-model`: v0.2.1 did not register them, `main` does.
- `page-smoke` and `get-mobile-page-conversion-guide`: the same.

Confirmed by the tool list only.

## Verification

- Each change has a Go test that fails without it. The `$metadata` test server answers as the library does: JSON to a
  caller that accepts JSON, XML otherwise. That behaviour was measured on a small service built on the library version
  the platform uses (Microsoft.AspNetCore.OData 7.7.7).
- `scripts/fake-stands/t28/fake_creatio.py` makes the calls of the stand tests for the OData, `list-pages`,
  `get-package-file` and progress rows on the published clio 8.1.0.142 and on this server: 11 of 11 answers equal; on
  `main` before this change 0 of 11. Another 15 calls go to the five system-setting tools: a rejected session and an
  unregistered environment for each, a missing code, a refused create and update, a create whose value is not applied,
  and one update that succeeds. The answers and the forwarded log lines are equal in all of them. Two details are left
  out of the comparison: the random `correlation-id`, and the advisory clio repeats for a tool it ran in a worker
  process. One case is a user-visible fix: `odata-update` of a text column with a date-like value was refused.
- `scripts/fake-stands/t28/download_archives.py` answers the three tools with good, empty and damaged archives
  (eleven shapes for the download) on clio and on this server: equal except for the archives that are cut short (above) and one with zeros after
  its end, which clio accepts. `AddPackageToolEnvironmentPrefixE2ETests`, the test that failed against a live Creatio,
  passes on that fake site, and fails there without the change.
- `SysSettingsAuthenticationFailureE2ETests` and `SysSettingsNonJsonWriteResponseE2ETests` need no stand, they start
  their own stub: 7 of 7 pass, 2 of 7 before the ids were added.
- 17 tools of `tools/list` with seven odd argument shapes each, clio against this server: 118 of 119 answers equal. The
  other one lists the unknown keys of `get-tool-contract` sorted, where clio keeps the caller's order.
- A stand that accepts the connection and never answers, both limits set to 5 s: `list-app-sections`, `list-pages`,
  `odata-read`, `execute-esq`, `compile-status`, `list-packages` and `get-schema-name-prefix` answer as clio does.
- 19 calls of `clio-run` with extra members and of hidden and listed tools that fail, clio against this server: the
  texts are equal. One detail differs: for a name typed in another case clio repeats the caller's spelling in `_meta`
  and in the advisory, this server the tool's own.
- `scripts/compare-contracts.py` against the published clio 8.1.0.142: 1127 match, 30 not ported, 0 unexplained.
- 254 batches of contract names against clio: every reply has the same content.

## The no-environment tier of clio's suite

`TestCategory=McpE2E.NoEnvironment`, 749 tests, 17 of them not executed, against the published clio 8.1.0.142 and this
server on one Mac:

| Server | Passed | Failed |
|---|---|---|
| clio | 729 | 3 |
| `main` before this change | 640 | 92 |
| this change | 663 | 69 |

No test that passed on `main` fails now, and 23 that failed pass. Two of the 69 fail on clio as well; the rest:

| Tests | Why |
|---|---|
| the tools listed below (22) | tools this server does not have |
| `PageValidateTool_*`, `ValidatePage_*` (38) | `validate-page` does not check mobile bodies and lacks some web checks |
| `GetEntitySchemaProperties_Should_Report_Invalid_Environment`, `GetProperties_ShouldRejectInvalidArguments_WhenWrapped` | texts of the entity-schema tools |
| `PageSmoke_*` (2), `CohortTool_Should_Answer_Identically_…`, `WedgeSequence_…` | they look for clio's worker processes or their separate sessions; there are none here |
| `ClioRun_ShouldKeepSessionUsable_WhenExecuteEsqResponseExceedsByteBudget` | the test's stub has to send all 84 MB; this server closes the connection at the byte limit, so the stub fails, not the tool |

### Tools this server does not have

Not ported here; whether to port them is an open decision.

| Tool | Tests |
|---|---|
| `deploy-creatio` | 4, `ProgressCaptureWait_…` included |
| `deploy-identity` | 3 |
| `uninstall-identity` | 3 |
| `restore-db-by-environment`, `restore-db-by-credentials`, `restore-db-to-local-server` | 2, one of them for all three |
| `prune-db-templates` | 2 |
| `create-oauth-technical-user` | 2; the other four tools these tests name are served |
| `uninstall-creatio` | 1 |
| `list-db-templates` | 1 |
| `clear-redis-db-by-environment` | 1 |
| `clear-redis-db-by-credentials` | 1 |
| `assert-infrastructure` | 1 |
| `show-passing-infrastructure` | 1 |

## Still needs a live Creatio

No stand was used. These tests of clio's suite are the ones to run against one:

- `ODataReadColumnValidationE2ETests`: `ODataRead_Should_Suggest_ActivityCategoryId_For_Unknown_CategoryId`,
  `ODataRead_Should_Suggest_A_Filter_Form_Creatio_Accepts`,
  `ODataReadToFile_Should_Explain_Unknown_Columns_Like_The_Inline_Read`
- `PageGetToolE2ETests.PageListTool_Should_Reject_Legacy_AppCode_Alias`
- `PackageFileToolE2ETests.GetPackageFile_ShouldRejectUnsafePathWithoutReturningContent` (2 cases)
- `ApplicationSectionToolE2ETests.ApplicationTool_Should_Stream_Progress_For_LongRunning_Call`
- `AddPackageToolEnvironmentPrefixE2ETests.AddPackage_ShouldApplyEnvironmentPrefix_WhenOnlyEnvironmentNameIsSupplied`
  and `AddItemModelToolE2ETests` (tools `main` already serves)
- `PageSmokeToolE2ETests` (2) and `MobilePageConversionGuideSandboxE2ETests` (16) (tools `main` already serves)

## Open

- Recovery texts of the system-setting tools leave out clio's advice to rerun with `--debug`: this server has no such
  switch.
- `delete-app` with an unregistered environment: clio's error starts with `[EnvironmentResolutionException]`, here it
  does not.
- A second restart while one is running: clio refuses it with `clio-long-operation-in-progress`; here it runs.
- `scripts/test_install_sh.py`: `test_unknown_version_fails_and_installs_nothing` fails on the development Mac, on unchanged `main` as well.
