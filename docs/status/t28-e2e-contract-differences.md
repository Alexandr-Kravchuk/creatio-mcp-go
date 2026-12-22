# T28: differences clio's e2e suite found (clio 8.1.0.142)

Clio's own e2e suite (`clio.mcp.e2e`) ran against creatio-mcp-go v0.2.1 in CI. This is the list of smaller behaviour
differences it showed, what was changed, and what is still open. The texts and shapes come from the 8.1.0.142 source;
the CI failure texts were used only to find the place.

## Changed

| Difference | Cause | Now |
|---|---|---|
| A call without the `args` record ran the tool | the SDK handed an empty object to the tool | refused before the tool runs, with clio's binder text (`call_guard.go`). Tools whose `args` clio does not require are listed in `toolsWithoutArgsRecord`. With `CREATIO_*` variables set the call stays accepted, because the target is known without arguments |
| `get-schema-name-prefix` with a rejected credential had no `correlation-id` | the failure was returned without one | the answer and the forwarded `notifications/message` line carry the same id (`forwardFailure`) |
| `odata-read`, `odata-read-to-file`: `unknown-members` missing for an unknown column | the `$metadata` request sent `Accept: application/json`; Creatio's OData library then answers JSON, and the CSDL reader needs the XML | no `Accept` header, as in clio (`dataWriteGet`). The same request feeds the field check before `odata-update` and the value types of `odata-create`, which until now fell back to the slower probe, or to no types (then a text column holding a date-like value was refused) |
| `list-pages` refused `app-code` with plain text | the refusal was a tool error | clio's JSON envelope with the alias hint |
| `get-package-file` returned `content: ""` for a refused path | the field was always written | absent on failure; `files` is `[]`, and the path texts are clio's |
| `get-app-info`, `list-app-sections` sent no progress | no heartbeat | the heartbeat clio sends, when the caller gives a progress token |
| `clio-run` and direct calls: unknown and renamed names, malformed requests | generic texts | clio's `unknown-tool` answer with suggestions, renamed names resolved, clio's shape errors |
| A flat call with an unknown key ran the tool, or got the tool's own answer | each tool checked its own keys | clio's refusal before the tool runs, for every tool in `tools/list`; the same for keys that differ only in casing; one `mcp-argument-shape` line on standard error per tool and outcome, without values (`argument_shape.go`) |
| A read that never got an answer ended with an HTTP client error after about 100 s | no response deadline for reads | clio's `creatio-timeout` envelope after 120 s, `CLIO_MCP_READ_DEADLINE_SECONDS` (`read_deadline.go`) |
| `list-app-sections`, `list-pages`: texts for a missing application or primary package | own wording | clio's texts |
| A direct call of a hidden tool had no advisory | not ported | clio's advisory block and `_meta` |
| `get-tool-contract` with several names was larger than clio's reply | only single contracts were shortened | clio's `ToolContractShortForm.Fit`, with sizes counted as System.Text.Json writes them (`contract_fit.go`) |

Two text changes reach more tools than the ones above, both towards clio: a DataService read that gets an HTML page is
now reported with clio's provider text (`atfReadFailure`, also used by the system-setting reads), and `list-apps` leaves
out `sections` and `pages` when they are not loaded.

`main.go` has one added line, `addCallGuards(server)`.

## Already on main

- `add-package` and `add-item-model`: v0.2.1 did not register them, `main` does.
- `page-smoke` and `get-mobile-page-conversion-guide`: the same.

Confirmed by the tool list only.

## Verification

- Each change has a Go test that fails without it. The `$metadata` test server answers as the library does: JSON to a
  caller that accepts JSON, XML otherwise. That behaviour was measured on a small service built on the library version
  the platform uses (Microsoft.AspNetCore.OData 7.7.7).
- `scripts/fake-stands/t28/fake_creatio.py` makes the calls of the stand tests for the OData, `list-pages`,
  `get-package-file` and progress rows on the published clio 8.1.0.142 and on this server: 11 of 11 answers equal; on `main` before this change 0 of 11. Two details are
  left out of the comparison: the random `correlation-id`, and the advisory clio repeats for a tool it ran in a worker
  process. One case is a user-visible fix: `odata-update` of a text column with a date-like value was refused.
- 17 tools of `tools/list` with seven odd argument shapes each, clio against this server: 118 of 119 answers equal. The
  other one lists the unknown keys of `get-tool-contract` sorted, where clio keeps the caller's order.
- `scripts/compare-contracts.py` against the published clio 8.1.0.142: 1127 match, 30 not ported, 0 unexplained.
- 254 batches of contract names against clio: every reply has the same content.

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

- `get-sys-setting`, `list-sys-settings`, `create-sys-setting`, `update-sys-setting` still answer a rejected credential
  without `correlation-id` (`SysSettingsAuthenticationFailureE2ETests`).
- `ListPages_Should_Return_WorkerBudgetEnvelope_When_TheParentBudgetElapses`,
  `ClioRun_Should_Return_WorkerBudgetEnvelope_When_DispatchingACohortRead`,
  `CohortTool_Should_Answer_Identically_ThroughAWorker_AndInProcess` and
  `WedgeSequence_Should_Match_The_Expected_RequestCounter_Column` check clio's worker processes. This server has none
  and answers with the read deadline's envelope instead, so they are expected to fail.
- `clio-run` in clio ignores unknown members next to `command` and `args`; here they are refused.
- A failed direct call of a hidden tool starts with `MCP tool`; clio writes `Error: tool`.
- `scripts/test_install_sh.py`: `test_unknown_version_fails_and_installs_nothing` fails on the development Mac, on unchanged `main` as well.
