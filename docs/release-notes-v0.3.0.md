# creatio-mcp-go v0.3.0 — release notes

Everything since [v0.2.1](release-notes-v0.2.1.md) (2026-10-23): 20 more of clio's tools, clio's whole page validation,
and the differences clio's own end-to-end suite found. The reference is still clio **8.1.0.142**.

## Highlights

- **220 of clio 8.1.0.142's 235 tools** (200 before), plus `get-tool-contract`.
- **`update-page`, `sync-pages` and `validate-page` run all of clio's page checks**, web and mobile.
- **A bug in one tool no longer ends the server.** The call answers `internal error: …`, every other call goes on.
- **The part of clio's end-to-end suite that was run on a live Creatio** gives the same results as with clio, except for
  one test, and takes 25 % less time. What was and was not run: [Verification](#verification).

## Breaking change

- **A call without `environment-name` is refused**, as clio refuses it. Before, it went to the `CREATIO_*` variables or
  to clio's active environment. One exception: with `CREATIO_*` set and no clio `appsettings.json`, the variables are the
  only environment there is, and such a call still goes there ([install.md](install.md#2-pick-the-connection-settings)).

## New tools

| Area | Tools |
|---|---|
| Workspaces | `create-workspace`, `push-workspace`, `restore-workspace`, `add-package`, `new-test-project`, `new-integration-test-project`, `new-ui-project`, `link-from-repository-by-environment`, `link-from-repository-by-env-package-path`, `link-from-repository-unlocked` |
| Code generation | `generate-source-code`, `add-item-model` |
| Settings and sign-in | `reg-web-app`, `check-settings-health`, `check-auth-code-flow`, `get-identity-service-config`, `get-browser-session`, `clear-browser-session` |
| Pages | `page-smoke` (opens a Freedom UI page in a headless Chromium), `get-mobile-page-conversion-guide` |

Details: [workspaces and code generation](status/t16c-status.md), [settings and sign-in](status/t16a-status.md),
[page-smoke](status/t27-page-smoke-mobile.md), [mobile guide](status/t27-mobile-guide-section.md).

## Pages

- The three tools check the JavaScript syntax, run clio's lint and all its rules in clio's order and with its texts; the
  "declared subset" warning is gone. A body v0.2.1 saved can now be refused, as clio refuses it. Compared with clio on
  2,471 recorded bodies.
- Page calls run one at a time per environment and account, and page requests have no time limit of their own, both as in
  clio. Before, two saves at once, or one slow save, could leave two schemas with one name.

Details: [page-validation-status.md](status/page-validation-status.md).

## Schemas, data and packages

- `get-entity-schema-properties` reads one package's layer with `package-name`; `sync-schemas` runs `seed-data` and inline
  `seed-rows`. Both were refused before ([details](status/entity-schema-package-reads.md)).
- `import-schema` accepts a bundle `export-schema` has just written, and `export-schema` writes all of its files.
- `odata-read` has no 4 MiB limit any more; the reads name an unknown column in `unknown-members`.
- `odata-update` no longer refuses a text column with a date-like value.
- `set-fsm-mode` retries while the site restarts, as clio does. `list-user-tasks` and `describe-business-process` refuse
  an outdated CrtProcessBuilder, `list-themes` and `get-theme` a Creatio older than 10.0.0
  ([details](status/clio-gaps-live-2026-10-23.md)).

## Calls and answers

- `compile-creatio`, the restarts, `install-process-builder`, `install-dashboards-migrator` and `create-app-section` go on
  when the client stops waiting; `compile-status` and `restart-status` report them. A second compile of the same
  environment is refused while the first one runs.
- A read that takes over 120 s answers with clio's `creatio-timeout` (`CLIO_MCP_READ_DEADLINE_SECONDS`).
- Unknown tools, wrong argument names and types, and a missing `args` are answered with clio's texts and suggestions.
- Network failures are worded as clio words them, on Windows too ([details](status/t25-network-failure-texts.md)).
- A Creatio that sets only the `CRT_CSRF` cookie works with a login and password.

The full list: [t28-e2e-contract-differences.md](status/t28-e2e-contract-differences.md).

## A bug in one tool ends one call

A Go program ends when a bug (a panic) is not caught, so one tool could take down the server and every other call with
it. Now only that call fails. For a tool that writes, the answer says that the effects are unknown and should be checked.
Go cannot catch three kinds of failure: no memory left, a stack over its limit, concurrent writes to one map. Those still
end the server ([details](implementation.md#a-bug-in-one-tool-ends-one-call)).

## Verification

- The tests of clio's end-to-end suite that need a Creatio, without those of the business-process tools. The published
  v0.3.0 Windows archive gives the same result as clio in every one of the 486 tests: 454 passed, 1 failed, 31 skipped.
  The one failure is the same on both: that Creatio cannot import a schema.
- Speed was measured on the code just before the crash guard was added: one run per server on the same CI agent, each
  against its own freshly deployed Creatio. The 453 tests that passed on both took 2994 s with clio 8.1.0.142 and 2232 s
  here. Agents differ in speed and this is one run each, so take 25 % as an estimate.
- The tests of that suite that need no Creatio, run with the published v0.3.0 macOS binary: 702 of 732 passed, 729 with
  clio. Of the 30 that failed, 3 fail with clio too, 22 are about tools this server does not have, 4 look for clio's
  worker processes or their separate sessions, and 1 needs its stub to send all 84 MB of an answer that this server stops
  reading at the byte limit ([details](status/t28-e2e-contract-differences.md#the-no-environment-tier-of-clios-suite)).
- The suite's business-process tests were not run for this release.
- Contracts against clio 8.1.0.142: 1127 match, 30 are the tools not served, 0 unexplained.
- CI: formatting, vet and all tests on Linux (with the race detector) and on Windows.

Checked only in part on a live Creatio: `get-mobile-page-conversion-guide` (5 of the suite's 16 tests ran, the rest found
no suitable page, with clio as well) and `page-smoke` (reading a page and clicking a button; downloading its own browser
was not tried). `generate-source-code` ran against fake sites only. The area reports were written before this run, so they
list more as not checked live.

## Known differences from clio

- **15 tools are not served**: `deploy-creatio`, `uninstall-creatio`, `stop-creatio`, `stop-all-creatio`,
  `StopAllCreatio`, `restore-db-by-environment`, `restore-db-by-credentials`, `restore-db-to-local-server`,
  `list-db-templates`, `prune-db-templates`, `clear-redis-db-by-environment`, `clear-redis-db-by-credentials`,
  `list-creatio-builds`, `assert-infrastructure`, `show-passing-infrastructure`. Use clio for them.
- **4 tools that clio keeps off by default are not served either**, so they are not among the 15: `deploy-identity`,
  `uninstall-identity`, `create-oauth-technical-user` and `watch-compilation`.
- **Newer clio versions are not covered.** clio has published versions after 8.1.0.142 with changed tools; this release
  answers as 8.1.0.142 does.
- `reg-web-app` cannot register sites from IIS on Windows (`add-from-iis`).
- `localize-page` does not wait in the page queue: a save that lands between its read and its write is overwritten.
- A second restart while one is running is refused by clio and runs here.
- The Git transport of `install-knowledge` / `update-knowledge` is still not ported.

Smaller ones are listed in the area reports under [status/](status/).

## Upgrading

Run the installer again, or `brew upgrade creatio-mcp-go`. If your registration relied on the default environment, name
it with `environment-name` in the calls.
