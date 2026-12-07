# Migration plan: replacing clio's MCP server with creatio-mcp-go

Goal: an agent (Claude Code, Codex, the CAADT skills) does every Creatio task it does today through
`clio mcp-server`, but through this server, with the same tool names, arguments and answers.

Baseline clio **8.1.0.142** (`docs/clio-inventory.json`, generated 2026-10-20); this server measured at
`caa2eb0` (2026-10-20, after both waves of 8.1.0.142 work: contracts, T19, T20, T6 write side, then T21a and
T21b):

| | clio 8.1.0.142 | this server |
|---|---|---|
| MCP tools | 236: 235 in the get-tool-contract index plus `get-tool-contract`, 19 resident; exact list in [clio-inventory.md](clio-inventory.md) | 200 of the 235 indexed tools plus `get-tool-contract`; all 19 resident tools in tools/list, with clio's contracts (T5). Not served: 33 T16 tools (D3), `page-smoke` and `get-mobile-page-conversion-guide` (T21a, not ported) |
| Contract comparison | — | `scripts/compare-contracts.py` against 8.1.0.142: 1025 match, 0 unexplained; known: the 35 not-served tools (each on two surfaces, 70 rows) and one multi-name batch clio shortens ([comparison report](status/clio-comparison-2026-10-20.md)) |
| MCP prompts and resources | 74 prompts, 195 resources, 5 resource templates (with its installed knowledge bundles) | 74 prompts (generated from 8.1.0.142), 5 resource templates, the knowledge catalog (T6) |
| Environments per process | any, per call (`environment-name`) | any, per call, from clio's `appsettings.json` (T1); `CREATIO_*` as the default |
| Live parity | — | last measured against clio 8.1.0.134 (2026-10-03): 706 calls on two stands served by one process, 0 mismatches (T4). Against 8.1.0.142 (2026-10-20, `ca0e5a1`, read cases, stand `s16123120`): 815 match, 27 both-failed, 41 known-diff, 0 mismatches ([T22](status/t22-live-parity-142-status.md)). Write paths against 142 are compared on fake stands and canned Creatio answers (T17) |

## What "done" means

1. Every clio MCP tool, prompt and resource the CAADT skills and the clio guidance reference exists here
   with the same name, input schema and answer shape, or is deliberately dropped with a reason recorded in
   this file.
2. `scripts/compare-mcp.py` covers every tool, including writes, on a disposable stand, with 0 mismatches.
3. The CAADT plugin and the clio skills run against this server unchanged.
4. Releases are built, signed and published by a repeatable process, and installed the way testers install
   clio today.

## Workstreams

### W1. Multiple environments per process (foundation)
clio resolves `environment-name` per call against its `appsettings.json`; every tool here rejects it.
Read clio's settings file (same locations, same keys, forms and OAuth), keep one authenticated client per
environment, make `environment-name` accepted where clio accepts it, keep `CREATIO_*` as the default
environment when no name is given. Add `list-environments` (read-only) since it is the entry point agents
use. Touches every tool's argument handling, so it goes first and alone.

**Done (T1, 2026-10-03).** Every tool takes `environment-name` (`get-fsm-mode`: `environmentName`), the
tools whose clio counterpart takes `uri`/`login`/`password` (and `describe-environment` the OAuth trio)
build a one-off connection the way clio's `EnvironmentSettings.Fill` does, and each tool reports an
unknown name in its own clio envelope with clio's text. `list-environments` matches clio byte for byte.
Live parity with `--go-env-mode=name` (no `CREATIO_*`): on-premises forms stand 302 cases, cloud OAuth
stand 302 cases, and one Go process serving both stands in alternation 632 calls — 0 mismatches each;
the remaining known differences are `validate-page` warnings and one page's `modifiedOn`. Left as they
are, on purpose or for later tasks:
- a call without `environment-name` goes to `CREATIO_*`, then clio's active environment; clio refuses it;
- `get-fsm-mode` also honours `environment-name`, so a caller using the common spelling is never served
  by another environment (clio ignores that key and then refuses for the missing `environmentName`);
- tools that clio checks for a missing `environment-name` ("environment-name is required...") use the
  default target instead; `compile-status`/`restart-status` without a name answer not-found;
- order of checks: where clio validates its own arguments before resolving (e.g. `get-app-info`'s "exactly
  one identifier", the inspect tools' `action`), a call with both problems reports the environment first;
- unknown argument keys are listed sorted, clio lists them in request order (Go maps keep none);
- `start-creatio` still reads the settings through `internal/hosttools`, its own reader (T16);
- the not-found text advises `clio-run reg-web-app`, which this server does not offer yet.

### W2. Shared infrastructure for the remaining tools
- Error-text redaction like clio's `SensitiveErrorTextRedactor`, applied in one place to every failure.
- One type for clio's command envelope (`exit-code` + `execution-log-messages`); three copies exist now.
- Write safety like clio: destructive tools behind the same confirmation contract (`clio-run-destructive`,
  tool annotations), so an agent cannot delete by accident.
- Long-running operations: progress notifications, polling and the operation registry that
  `compile-status` / `restart-status` read, so those two return real states.
- One HTTP helper for `rest/...` service routes (today some tools call internal helpers directly).

**Done (T4, 2026-10-03).** How to use all of it: [writing-tools.md](writing-tools.md).
- Redaction: `internal/redact` ports `SensitiveErrorTextRedactor.Redact` rule for rule (regexp2, the .NET
  engine, for its lookbehinds and backreferences); 1072 input/output pairs produced by clio's own redactor
  match byte for byte. Applied where clio applies it: every raised failure, and every failed result
  (`isError`, `success:false` or a top-level `error` string) of a call through the executors or of a direct
  call to a tool clio does not list, clio's `RedactFailureContent`; a tool clio lists answers a direct call
  with only its own redaction. The
  command envelope stays unredacted, as in clio (measured: clio-run returns `[EnvironmentResolutionException]
  ... "password":"<password>"` as is). The theming tools' partial redactor is gone.
- `creatio.CommandResult` / `LogMessage` replace the three envelope copies; output unchanged.
- Write safety, measured against clio 8.1.0.134: `clio-run` and `clio-run-destructive` are one executor and
  **both run any tool** — clio no longer refuses a destructive tool through `clio-run` — recording
  `_meta["clio-run"] = {dispatchedTool, destructive}`. The refusal clio does have is for a direct call by raw
  name to a hidden tool that is not read-only: `confirmation-required`, pointing at `clio-run`; reproduced.
  Hints come from clio's inventory (resident tools, index `destructive`); `readOnly` of a hidden tool, which
  clio does not publish, from `registerTool(..., withAnnotations(...))`. Parity cases for such tools run
  through `clio-run` on both servers.
- Operations: `runLongOperation` (progress per stage plus a 15 s heartbeat, clio's 150 s response deadline
  with the work continuing, cancellation), and the operation registry `compile-status` / `restart-status`
  read (clio's states, fields, 5 min / 50 records retention, per-environment scoping).
- HTTP: `callService` / `serviceRequest` for `rest/`, `ServiceModel/`, `DataService/` routes; the direct
  callers (record rights, user tasks, inspect, process describe, theming), Data Forge and ClioGate use it.
- `scripts/compare-mcp-writes.py` takes `--go-env-mode` (default `name`).
- Live parity after T4 (rebased on T5/T6): 706 calls on both stands served by one Go process, 657 match, 22 both-failed, 27 known-diff, 0 mismatches (an earlier run had one `dataforge-context` score differing on the cloud stand, where scores vary between calls; alone it matched 3 of 3); before the rebase 632 calls, 0 mismatches; contract comparison 160 match, 0 unexplained.

### W3. Parity harness for writes
Writes cannot be compared by calling both servers with the same arguments. Each case creates its object
under a per-server name (`{side}`), reads it back through both servers, compares the read-backs, then
deletes it. A run against a non-disposable stand is refused. Without this, write tools cannot be verified.
Done (T2): `scripts/compare-mcp-writes.py`, scenarios in `scripts/write-scenarios/`, usage and format in
[parity.md](parity.md).

### W4. Tool contract and resident list
`tools/list`, `get-tool-contract` descriptions and input schemas must match clio, because agents call
`get-tool-contract` before acting. Generate a diff from clio's live answers and close it.

**Done (T5, 2026-10-03, against clio 8.1.0.134; moved to 8.1.0.142 on 2026-10-20, `0bb560b`).** `scripts/clio-inventory.py` records clio's live
tools/list, prompts, resources, resource templates, get-tool-contract index and every tool's contract in
`docs/clio-inventory.json` (summary: [clio-inventory.md](clio-inventory.md), which also lists how a build of
clio master `914dab286` differed while the baseline was 8.1.0.134; the 8.1.0.142 inventory was generated without
`--compare-dll`). `go generate ./internal/cliocontract` embeds the tool part; tools/list and
get-tool-contract answer from it, so every served tool carries clio's description, input schema,
annotations, index entry and contract (how it works: [implementation.md](implementation.md#tool-contracts-t5)).
`scripts/compare-contracts.py` compares both servers live: 0 unexplained differences; known were the
not-ported tools (4 resident, 148 indexed on 2026-10-03; 0 resident, 44 indexed against 8.1.0.142 after the first
wave on 2026-10-20, 35 after the second) and the suggestions for an unknown name. The read parity run on
`s16123120` stays at 0 mismatches (353 cases with the T6 knowledge cases, incl. 4 that call Go with `{"args": {...}}`). Changes in passing:
- tools/list now lists the 15 resident tools served here, in clio's order (before: 4, sorted by name), and
  every tool accepts clio's published `{"args": {...}}` shape besides the flat one;
- get-tool-contract takes clio's `tool-names`/`detail` (flat or wrapped; the older `name` still works) and
  answers in clio's shape (`index`, `tools`, `not-found`), text only; `list-environments` is in the index;
- the `environment-name` property that T1 added to the hand-written schemas is gone with them: the schema
  agents read is clio's;
- list-apps refuses an unknown flat key with clio's text, and ignores it inside `args`, as clio does.
Not matched on purpose or left for later:
- the contract texts describe clio's behaviour; where a Go tool still differs (for example
  `get-entity-schema-properties` refuses `package-name`), the contract is the target, not the description;
- the inventory was rerun on clio 8.1.0.142 (2026-10-20); both scripts read its new `get-tool-contract`
  shape (`tool-index` with `legend` by default, `detail=index-entries`, `full`, `short`);
- the inventory records clio's prompts and resources for reference only; T6 serves them from the
  clio-knowledge bundles, and its `knowledgeClioToolCatalog` is a separate copy of the same tool index.

### W5. Guidance, prompts and resources
`get-guidance` (core-rules, routing, per-area guides), `docs://help/command/{name}` resources, MCP prompts,
knowledge tools (`list-knowledge-sources`, `info-knowledge`, ...), `get-component-info`, `get-request-info`,
`merge-creatio-artifact`, `get-mobile-page-conversion-guide`, telemetry consent tools. Decision needed: serve
the same texts (bundled from clio-knowledge at build time) or leave these tools to clio running alongside.

T6 status (2026-10-03). Done: `internal/knowledge` reads and verifies the bundles clio installed (same cache,
same trust stores, signature and digest checks, compatibility selection, fallback to the previous
generation, topic pins and priorities); `get-guidance`, the `initialize` instructions, the 74 prompts,
`resources/list` / `resources/templates/list` / `resources/read`, `list-knowledge-sources`,
`info-knowledge`, `list-knowledge-examples`, `get-knowledge-feedback-policy`, `get-telemetry-consent`.
Live, against clio 8.1.0.134 and the installed curated library 1.15.95: `scripts/parity-cases/knowledge.json`
33 cases, 31 match, 2 known differences, 0 mismatches; the full case set 349 cases, 0 mismatches; every
prompt rendered for every captured argument combination equals clio's text.

T6 write side (2026-10-20), see [t6-write-status.md](status/t6-write-status.md). Done, from clio 8.1.0.142:
`install-knowledge`, `update-knowledge` (GitHub-release and NuGet transports), `delete-knowledge`, `add-`,
`remove-`, `enable-`, `disable-knowledge-source`, `configure-knowledge-feedback-policy`, `send-telemetry`,
`withdraw-telemetry-consent` (outbox, run state, background upload), `experimental`,
`export-component-registry`, `install-`, `update-`, `delete-toolkit`. They write clio's `appsettings.json`
and installation store under clio's own OS locks (`.locks`, `appsettings.json.lock`), in clio's order and
crash-safe publication sequence; a concurrency test runs Go writers and real clio processes on one home.
`scripts/compare-t6-writes.py`: 140 answers and written files plus 6 settings comparisons; all equal clio's but one known
difference. `info-knowledge checkUpdates` now contacts the publisher, and repository diagnostics are
redacted with clio's rules before they are fenced.

Remaining, in clio only for now:
- Installing or updating a `git`-type knowledge source (clio's Git CLI transport; the runtime does not read
  checkouts), clio's `mcp-server` startup bootstrap of the curated library and its hourly autoupdate.
- `get-component-info`, `get-request-info` and `merge-creatio-artifact` are served (T9, T11); their
  `-to-file` variants are served since the second wave (T21b); `get-mobile-page-conversion-guide` is not
  ported (T21a: it needs clio's web-to-mobile analysis engine, see
  [t21a status](status/t21a-page-package-status.md#not-ported)).

Known differences, each with its reason:
- clio 8.1.0.134 run as `dotnet clio.dll` answered every `docs://help/command/*` with its no-documentation
  fallback and `docs://help/restart|flushdb` with an exception text; this server serves the help text of
  the installed clio tool.
- `git`-type knowledge sources are not read, installed or updated (see above).
- A reader reports an activation marker that lags the library's accepted sequence instead of reconciling it
  (clio rewrites `current.json` and prunes generations on any command; a reader must not). The write tools
  reconcile it under clio's locks, as clio does.
- Telemetry's `clio_version` names this server's build; served-content attributes are not emitted.
- clio 8.1.0.142's Cursor toolkit install copies plugin-runtime directories through an inverted filter (a clio
  defect); it is reproduced for parity.
- clio binds a bool prompt argument only from a JSON boolean, which the Go SDK's string-typed prompt
  arguments cannot carry, so `restart-by-credentials` (required `isNetCore`) cannot be rendered here.
- This server answers bundle compatibility as clio `8.1.0` and declares clio's tool catalog as its
  capability set (`knowledge_tool_catalog.go` reads the inventory's index: 235 tools of clio 8.1.0.142),
  because that catalog is what the migration targets; both follow the clio release used as the parity
  baseline.

### W6. Write tools by area (after W1–W3)
| Area | Tools |
|---|---|
| Applications | `create-app`, `create-app-section`, `update-app-section`, `delete-app-section`, `delete-app`, `install-application` |
| Entity and other schemas | `create-entity-schema`, `create-lookup`, `update-entity-schema`, `set-entity-schema-properties`, `modify-entity-schema-column`, `create-schema`, `update-schema`, `delete-schema`, `sync-schemas`, `create-sql-schema`, `update-sql-schema`, `install-sql-schema`, `export-schema`, `import-schema` |
| Pages | `create-page`, `update-page`, `sync-pages`, `localize-page`, `create-client-unit-schema`, `update-client-unit-schema`, `create-related-page-addon`, `create-user-task-page` |
| Business rules | `create-/update-/delete-entity-business-rules`, `create-/update-/delete-page-business-rules` |
| Data | `odata-create`, `odata-update`, `odata-delete`, `execute-dataservice-batch`, `execute-sql-script`, `create-data-binding`, `add-/remove-data-binding-row`, `create-data-binding-db`, `upsert-/remove-data-binding-row-db`, `run-process`, file variants (`execute-esq-to-file`, `odata-read-to-file`, ...) |
| Settings, users, access | `create-/update-sys-setting`, `download-sys-setting-file`, `set-fsm-mode`, `manage-user`, `manage-role`, `manage-license`, `manage-access`, `set-record-rights`, `create-server-to-server-oauth-app`, `create-oauth-technical-user` |
| Processes | `create-business-process`, `modify-business-process`, `modify-business-process-as-new-version`, `set-active-business-process-version`, `generate-process-model`, `create-user-task`, `modify-user-task-parameters`, `register-process-element`, `enroll-sequence-participants`, `validate-process-graph` |
| Themes and branding | `create-/update-/delete-theme`, `build-theme`, `set-user-theme`, `clear-themes-cache`, `set-logo`, `set-background-image`, `upload-image`, `advise-theme-palette` |
| Packages, compile, restart | `create-package`, `add-/remove-package-dependency`, `compile-creatio`, `watch-compilation`, `restart-by-environment-name`, `restart-by-credentials`, `pkg-to-db`, `pkg-to-file-system`, `install-gate`, `unlock-for-hotfix`, `finish-hotfix`, `download-configuration-*`, `add-custom-logging`, `install-process-builder`, `install-dashboards-migrator`, DataForge `initialize`/`update` |

### W7. Local machine, infrastructure and workspace tools
Windows/IIS/database/Redis/identity: `deploy-creatio`, `uninstall-creatio`, `restore-db-*`, `clear-redis-*`,
`deploy-identity`, `uninstall-identity`, `get-identity-service-config`, `assert-infrastructure`,
`show-passing-infrastructure`, `check-settings-health`, `list-creatio-builds`, `list-db-templates`,
`prune-db-templates`. Workspace: `create-workspace`, `push-workspace`, `restore-workspace`, `add-package`,
`link-from-repository-*`, `new-ui-project`, `new-integration-test-project`, `generate-source-code`,
`add-item-model`. Browser session tools, toolkit/skill management, `experimental`. These need a Windows host
for live checks; several may be deliberately left to clio.

### W8. Delivery and rollout
- CI on GitHub: build, `go vet`, tests, Windows and Linux builds on every push.
- Release automation: tag → build → macOS signing and notarization (secrets stay local or move to CI
  secrets) → GitHub release.
- Distribution that matches how people install clio (download, Homebrew tap, or `dotnet tool`-like
  updater) and an update path that works while the server runs (see the binary-replacement prototype).
- CAADT plugin: an option to point its MCP config at this server; a pilot group; then the default switch.
- Exit criteria per release: parity run on two stands (on-premises .NET Framework, cloud with OAuth), and
  one .NET Core stand once available.

## Checkpoint (2026-10-20)

Code at `caa2eb0`, after both waves of the clio 8.1.0.142 work were merged (first wave up to `fdc3aa4`):

- **Contracts on 8.1.0.142** (`0bb560b`): `docs/clio-inventory.json` and the embedded contracts regenerated
  from clio 8.1.0.142; the prompt table too (`674b18d`). See W4.
- **T19** (`4ad5ac6` and following): `get-object-rights`, `set-object-rights`, `set-default-record-rights`,
  `apply-default-record-rights`, `get-entity-connections`, `update-entity-connections`
  ([status](status/t19-rights-connections-status.md)).
- **T20** (`ee3692d`, `017d22f`, `019616a`): the arguments 8.1.0.142 added to `odata-create`, `odata-update`,
  `odata-delete`, `run-process`, `describe-business-process`, plus binding checks for `get-page`,
  `update-page`, `validate-page`, `update-app-section`, `compile-creatio`
  ([status](status/t20-new-args-status.md)).
- **T6 write side** (`fdc3aa4`): the 15 knowledge, toolkit and telemetry tools that were clio-only
  ([status](status/t6-write-status.md)).
- **T21a** (second wave, stream a): `create-package`, `place-section-in-workplace`, `localize-page`,
  `trigger-smoke` ported; `page-smoke` and `get-mobile-page-conversion-guide` not ported, with the reasons in
  [t21a-page-package-status.md](status/t21a-page-package-status.md#not-ported).
- **T21b** (second wave, stream b): `execute-esq-to-file`, `odata-read-to-file`, `get-component-info-to-file`,
  `get-request-info-to-file`, `list-entity-client-schemas-to-file`; inline `odata-read` and `execute-esq` now
  run the same code as their twins: `odata-read` takes clio 8.1.0.142's arguments, both answer in its shapes
  ([t21b-to-file-status.md](status/t21b-to-file-status.md)).

Served: 200 of clio 8.1.0.142's 235 indexed tools plus `get-tool-contract`, all 19 resident tools.
`scripts/compare-contracts.py` against 8.1.0.142: 1025 match, 70 known not-ported rows (the 35 not-served
tools, each on two surfaces), 1 known fit-multi-name, 0 unexplained (details in
[the comparison report](status/clio-comparison-2026-10-20.md)). Not served: the 33 T16 tools (D3),
`page-smoke` and `get-mobile-page-conversion-guide` (T21a, not ported in this release).

No live stand was called for the 8.1.0.142 work; it was compared with clio 8.1.0.142's own MCP server
without a stand, on fake stands (`scripts/fake-stands/`) and on local fixtures. The live write window run
and the two-stand parity run remain for T17.

The appendix below was regenerated with `scripts/clio-inventory.py` at `caa2eb0`.

## Recovery checkpoint (2026-10-03)

Historical: the state on 2026-10-03, kept as recorded. The current state is the checkpoint above.

Claude session `ba9331a3-c45a-44dd-aaab-caa021018c34` stopped on its weekly API
limit during Stage 3. Work resumed in the original
`.claude/worktrees/clio-mcp-new-implementation-f9a6b6` at `ece7fe5`; partial source
from five sibling worktrees was preserved and integrated. This checkpoint adds
30 implemented tool registrations to the previous 72, for **102 total** (including
`get-tool-contract`). No commit, push or release was made.

| Task | Implemented in this checkpoint | Remaining task tools | Details |
|---|---:|---:|---|
| T7 applications | 1, then 5 in the second round (all 6) | 0; `install-application` awaits the window run | [T7/T8 status](status/t7-t8-t10-status.md) |
| T8 schemas | 8, then 6 in the second round (all 14) | 0; successful writes await the window run | [T7/T8 status](status/t7-t8-t10-status.md) |
| T9 pages | 2, then 7 in the second round (all T9 tools, plus `merge-creatio-artifact` classification and `get-component-info`) | 0; validation and the semantic merge partial, related-page add-on live run window-only | [T9/T11/T12 status](status/t9-t11-t12-status.md) |
| T10 business rules | 2, then 4 in the second round (all 6 done; live success parity is window-only) | 0 | [T10 status](status/t10-status.md) |
| T11 data | 3, then 9 in the third round (all 12, plus `get-request-info` from the T6 row) | 0; `run-process` launches and `execute-sql-script` on rows are window-only, the master-only `*-to-file` tools are not ported | [T9/T11/T12 status](status/t9-t11-t12-status.md) |
| T12 settings/access | 1, then 12 in the third round (all 13) | 0; `set-fsm-mode`, `regenerate-identity-signing-key` and `manage-access operation-position` live runs are window-only | [T9/T11/T12 status](status/t9-t11-t12-status.md) |
| T13 processes | 1, then 10 in the third round (all 11) | 0; ProcessDesignService success paths and the post-write block verification are verified on a canned Creatio (the stand has no CrtProcessBuilder); `install-process-builder` and the designer chain await the window run | [T13/T14/T15 status](status/t13-t14-t15-status.md) |
| T14 themes/email | 8, then 3 in the third round (all 11) | 0; `set-logo` / `set-background-image` live writes await the window run | [T13/T14/T15 status](status/t13-t14-t15-status.md) |
| T15 packages/operations | 4, then 12 in the third round (all 16) | 0; compile, restart, FSM loads, installs, Data Forge and custom logging await the window run | [T13/T14/T15 status](status/t13-t14-t15-status.md) |

Final contract comparison: **220 match, 0 unexplained differences**; remaining
not-ported tools and unknown-name suggestions are explicitly classified. The combined
local-validation comparison is **28 match, 0 mismatches**.

Shared verification passes: `go test -race ./...`, `go vet ./...`, Windows amd64
build, formatting/diff checks and all 21 Python harness tests. HTTP integration
fixtures and MCP tests exercise success/refusal paths, payload preservation,
confirmation/executor routing and failure semantics. Validation parity is separate
from successful live write parity; area reports record exact coverage and known
compatibility limits, including palette floating-point rounding and the installed
clio email argument-binding failure.

Connectivity recovered after the owner logged in on 2026-10-03. Live read parity:
11 matches, eight expected both-failed cases, zero mismatches. Own theme create,
update and delete match; read-back differences are limited to CSS length and the
per-theme cache hash. All explicit content expectations pass after correcting the
scenario's neutralized name casing. Own Contact OData create/update/read also
match. OData DELETE receives the same IIS HTTP 405 on both implementations;
DataService cleanup successfully removed both contacts. The two tentative schemas
from the DNS outage were independently confirmed absent by authenticated
SourceCodeSchemaManager lookups. No stand-wide compile, restart or cache refresh
was run. Stage 3 remains **partial**, not ready for T17 release verification.

Next: run schema/client-unit scenarios in a dedicated owned package, then port
remaining Stage-3 tools. Global-operation scenarios remain in a dedicated
verification window. The appendix below is the generated baseline task allocation;
this checkpoint table and linked reports describe current implementation status.

## Tasks and dependencies

| ID | Task | Depends on | Stage |
|---|---|---|---|
| T1 | Multiple environments per process (W1) — **done** 2026-10-03 | — | 1 |
| T2 | Write-parity harness (W3) — **done**, see [parity.md](parity.md) | — | 1 |
| T3 | CI on GitHub and release automation (W8, first half) — **done**, see [releasing.md](releasing.md) | — | 1 |
| T4 | Shared infrastructure: redaction, envelope type, write safety, long-running operations, `rest/` helper (W2) — **done** 2026-10-03, see W2 | T1 | 2 |
| T5 | Contract and resident-list parity (W4) — **done** 2026-10-03, see W4 | T1 | 2 |
| T6 | Guidance, prompts, resources, knowledge tools from clio-knowledge bundles (W5, D2) — **done** 2026-10-20 except the Git transport of `git`-type sources, see W5 and [t6-write-status.md](status/t6-write-status.md) | — (rebase after T1) | 2, started early |
| T7–T15 | Write tools, one task per W6 area — **done**: every tool of each area is registered (third round, 2026-10-10); the live writes listed as "window run" in each area report are still pending, see the area reports in [status/](status/) | T1, T2, T4, decision D1 | 3 (in parallel) |
| T16 | Local machine, infrastructure and workspace tools (W7) — deferred (D3), not in `v0.2.0` | T1, T4 | later |
| T19 | Object rights, default record rights, entity connections (new in clio 8.1.0.142) — **done** 2026-10-20, see [t19-rights-connections-status.md](status/t19-rights-connections-status.md) | T5 on 8.1.0.142 | 3b |
| T20 | Arguments clio 8.1.0.142 added to served tools — **done** 2026-10-20, see [t20-new-args-status.md](status/t20-new-args-status.md) | T5 on 8.1.0.142 | 3b |
| T21 | The other 11 tools new in clio 8.1.0.142 (second wave, streams a and b) — **done** 2026-10-20: 9 ported, `page-smoke` and `get-mobile-page-conversion-guide` not ported in `v0.2.0`, see [t21a-page-package-status.md](status/t21a-page-package-status.md) and [t21b-to-file-status.md](status/t21b-to-file-status.md) | T5 on 8.1.0.142 | 3b |
| T17 | Full parity run (window run and two stands), docs, release `v0.2.0` | T5–T15, T19–T21 (not T16) | 4 |
| T18 | CAADT plugin switch, pilot, default switch (W8, second half) | T17 | 5 |

Stage 1 runs in parallel because T1 changes Go code, T2 only the comparison scripts and T3 only CI files.
Stage 2 waits for T1 because it touches the same argument handling. Stage 3 is the bulk of the work and
splits into independent areas once the write harness and shared infrastructure exist.

## Decisions (2026-10-03)

- **D1. Stand for write tests: `s16123120`** (on-premises, owned by the project owner). Write scenarios
  create and delete only objects named with the `UsrParity{run}{side}` pattern; leftovers from a failed
  cleanup stay there until the next `--cleanup-ledger` run.
- **D2. Guidance comes from clio-knowledge, the same way clio gets it.** clio does not bundle guidance texts:
  its `Knowledge/` runtime installs and updates a versioned knowledge bundle (Git source, GitHub release or
  NuGet), verifies it against a trust store, caches it and selects a compatible version. This server
  implements the same runtime and reads the same bundles, so a guidance fix in clio-knowledge reaches both
  servers without a binary release.
- **D3. Local machine, infrastructure and workspace tools (W7, T16) are deferred.** They stay in clio for
  now and are outside "done" until revisited.

## Appendix: every clio tool, by task

253 clio tools in the get-tool-contract index of clio 8.1.0.167 (plus `get-tool-contract` itself, which the index leaves out), 19 of them resident in tools/list. Generated by `scripts/clio-inventory.py` from clio's live answers (`docs/clio-inventory.json`, summary in [clio-inventory.md](clio-inventory.md)); do not edit by hand, change `TASKS` in the script and rerun it.

| Task | Count | Tools |
|---|---|---|
| done (served by creatio-mcp-go) | 220 | `add-custom-logging`, `add-data-binding-row`, `add-item-model`, `add-knowledge-source`, `add-package`, `add-package-dependency`, `advise-theme-palette`, `apply-default-record-rights`, `build-theme`, `check-auth-code-flow`, `check-settings-health`, `check-theming-access`, `clear-browser-session`, `clear-themes-cache`, `clio-run`, `clio-run-destructive`, `compile-creatio`, `compile-status`, `configure-knowledge-feedback-policy`, `create-app`, `create-app-section`, `create-business-process`, `create-client-unit-schema`, `create-data-binding`, `create-data-binding-db`, `create-entity-business-rules`, `create-entity-schema`, `create-lookup`, `create-package`, `create-page`, `create-page-business-rules`, `create-related-page-addon`, `create-schema`, `create-server-to-server-oauth-app`, `create-sql-schema`, `create-sys-setting`, `create-theme`, `create-user-task`, `create-user-task-page`, `create-workspace`, `dataforge-context`, `dataforge-find-lookups`, `dataforge-find-tables`, `dataforge-get-relations`, `dataforge-get-table-columns`, `dataforge-initialize`, `dataforge-status`, `dataforge-update`, `delete-app`, `delete-app-section`, `delete-entity-business-rules`, `delete-knowledge`, `delete-page-business-rules`, `delete-schema`, `delete-theme`, `delete-toolkit`, `describe-business-process`, `describe-environment`, `disable-knowledge-source`, `download-configuration-by-build`, `download-configuration-by-environment`, `download-sys-setting-file`, `enable-knowledge-source`, `enroll-sequence-participants`, `execute-dataservice-batch`, `execute-esq`, `execute-esq-to-file`, `execute-sql-script`, `experimental`, `export-component-registry`, `export-schema`, `find-app`, `find-empty-iis-port`, `find-entity-schema`, `finish-hotfix`, `generate-process-model`, `generate-source-code`, `get-app-info`, `get-browser-session`, `get-classic-list-columns`, `get-classic-page-sources`, `get-client-unit-schema`, `get-component-info`, `get-component-info-to-file`, `get-email-template`, `get-entity-connections`, `get-entity-schema-column-properties`, `get-entity-schema-properties`, `get-fsm-mode`, `get-guidance`, `get-identity-assertion`, `get-identity-public-jwk`, `get-identity-service-config`, `get-knowledge-feedback-policy`, `get-mobile-page-conversion-guide`, `get-object-rights`, `get-package-file`, `get-page`, `get-page-hierarchy`, `get-process-page-facts`, `get-process-signature`, `get-record-rights`, `get-related-page-addon`, `get-request-info`, `get-request-info-to-file`, `get-schema`, `get-schema-name-prefix`, `get-sequence-context`, `get-sql-schema`, `get-sys-setting`, `get-target-package`, `get-telemetry-consent`, `get-theme`, `get-user-culture`, `import-schema`, `info-knowledge`, `inspect-access`, `inspect-license`, `inspect-role`, `inspect-user`, `install-application`, `install-dashboards-migrator`, `install-gate`, `install-knowledge`, `install-process-builder`, `install-sql-schema`, `install-toolkit`, `last-compilation-log`, `link-from-repository-by-env-package-path`, `link-from-repository-by-environment`, `link-from-repository-unlocked`, `list-app-sections`, `list-apps`, `list-entity-client-schemas`, `list-entity-client-schemas-to-file`, `list-environments`, `list-knowledge-examples`, `list-knowledge-sources`, `list-package-files`, `list-packages`, `list-page-templates`, `list-pages`, `list-printables`, `list-sys-settings`, `list-themes`, `list-user-tasks`, `localize-page`, `manage-access`, `manage-license`, `manage-role`, `manage-user`, `merge-creatio-artifact`, `modify-business-process`, `modify-business-process-as-new-version`, `modify-entity-schema-column`, `modify-user-task-parameters`, `new-integration-test-project`, `new-test-project`, `new-ui-project`, `odata-create`, `odata-delete`, `odata-read`, `odata-read-to-file`, `odata-update`, `page-smoke`, `pkg-to-db`, `pkg-to-file-system`, `place-section-in-workplace`, `push-workspace`, `read-data-binding-db`, `read-entity-business-rules`, `read-page-business-rules`, `reg-web-app`, `regenerate-identity-signing-key`, `register-process-element`, `remove-data-binding-row`, `remove-data-binding-row-db`, `remove-knowledge-source`, `remove-package-dependency`, `resolve-oauth-system-user`, `restart-by-credentials`, `restart-by-environment-name`, `restart-status`, `restore-workspace`, `run-process`, `send-telemetry`, `set-active-business-process-version`, `set-background-image`, `set-default-record-rights`, `set-entity-schema-properties`, `set-fsm-mode`, `set-logo`, `set-object-rights`, `set-record-rights`, `set-user-theme`, `start-creatio`, `sync-pages`, `sync-schemas`, `trigger-smoke`, `unlock-for-hotfix`, `update-app-section`, `update-client-unit-schema`, `update-email-template`, `update-entity-business-rules`, `update-entity-connections`, `update-entity-schema`, `update-knowledge`, `update-page`, `update-page-business-rules`, `update-schema`, `update-sql-schema`, `update-sys-setting`, `update-theme`, `update-toolkit`, `upload-image`, `upsert-data-binding-row-db`, `validate-page`, `validate-process-graph`, `verify-oauth-app`, `withdraw-telemetry-consent` |
| T16 local, infrastructure, workspace | 15 | `StopAllCreatio`, `assert-infrastructure`, `clear-redis-db-by-credentials`, `clear-redis-db-by-environment`, `deploy-creatio`, `list-creatio-builds`, `list-db-templates`, `prune-db-templates`, `restore-db-by-credentials`, `restore-db-by-environment`, `restore-db-to-local-server`, `show-passing-infrastructure`, `stop-all-creatio`, `stop-creatio`, `uninstall-creatio` |
| unassigned (no task yet; decide before T17) | 18 | `create-dynamic-case`, `delete-data-binding-db`, `delete-pkg-remote`, `describe-dynamic-case`, `describe-web-service`, `get-column-rights`, `get-page-modal-size`, `list-web-services`, `modify-dynamic-case`, `modify-dynamic-case-as-new-version`, `modify-web-service`, `read-wsdl`, `register-web-service`, `set-active-dynamic-case-version`, `set-column-rights`, `set-page-modal-size`, `test-web-service-method`, `upload-file` |
