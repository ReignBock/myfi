# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

# myFi

A self-hosted finance app for one family: bill splitting first, then bank sync, budgeting, loans, and savings. Go server, Svelte (TypeScript) pages, PostgreSQL. MIT license, public repository.

## Status

- The design is approved: `docs/superpowers/specs/2026-12-11-myfi-design.md`, with the approved mockup `docs/superpowers/specs/2026-12-11-myfi-visual-direction.html`.
- The phase 2 design (accounts and bank sync) is approved: `docs/superpowers/specs/2026-12-12-myfi-bank-sync-design.md`. Its section 12 lists what it changes in the first design.
- The first version (bill splitting) is built: all five milestones of `docs/superpowers/plans/2026-12-11-myfi-bill-splitting.md`. The plan's "Decisions this plan makes" settle the design's builder's calls.
- Phase 2 (accounts and bank sync) is built: all five milestones of `docs/superpowers/plans/2026-12-13-myfi-bank-sync.md`. Its decisions P1 to P13 settle the phase 2 design's builder's calls.
- Phase 3 (the MCP server) is built: `docs/superpowers/plans/2026-12-14-myfi-mcp.md`. Its decisions M1 to M15 settle the design's builder's calls. Design: `docs/superpowers/specs/2026-12-14-myfi-mcp-design.md`.
- The phase 4 design (budgeting and the finance day) is approved: `docs/superpowers/specs/2026-12-15-myfi-budgeting-design.md`. Its section 11 lists what it changes in the earlier designs.
- Phase 4 (budgeting and the finance day) is built: `docs/superpowers/plans/2026-12-15-myfi-budgeting.md`. Its decisions B1 to B15 settle the design's builder's calls.
- The phase 5 design (expected versus actual for personal spending) is approved: `docs/superpowers/specs/2026-12-15-myfi-expected-vs-actual-design.md`. Its section 9 lists what it changes in the earlier designs.
- Phase 5 (expected versus actual) is built: `docs/superpowers/plans/2026-12-15-myfi-expected-vs-actual.md`. Its decisions E1 to E12 settle the design's builder's calls.
- The phase 6 design (loans and 0% promotion payoff) is approved: `docs/superpowers/specs/2026-12-15-myfi-loans-design.md`. Its section 9 lists what it changes in the earlier designs.
- Phase 6 (loans and 0% promotion payoff) is built: `docs/superpowers/plans/2026-12-15-myfi-loans.md`. Its decisions L1 to L12 settle the design's builder's calls.
- The phase 7 design (savings) is approved: `docs/superpowers/specs/2026-12-16-myfi-savings-design.md`. Its section 9 lists what it changes in the earlier designs.
- Phase 7 (savings) is built: `docs/superpowers/plans/2026-12-16-myfi-savings.md`. Its decisions S1 to S18 settle the design's builder's calls.
- The page system design (one surface per screen, key figures, prompts, tabs, tables, sections; no cards; desktop first) is approved: `docs/superpowers/specs/2026-12-20-myfi-page-system-design.md`. It is built on branch `overview-actions` by `docs/superpowers/plans/2026-12-20-myfi-page-system.md`.
- The savings deposits design (one payoff savings account per 0% promotion, a Savings deposit per finance day, and the cover check built on them) is approved: `docs/superpowers/specs/2026-12-23-myfi-savings-deposits-design.md`. It is built on its own branch after `overview-actions` merges; no plan yet.
- CI runs `just audit-web` (the pages' `npm audit`) and `just audit-image` (govulncheck on the server binary in the built image). The source scan, `just audit`, joins CI when the flake's Go reaches 1.27.5.

## Commands

- `just db` starts the local PostgreSQL.
- `just lint` runs the linters. `just test` runs the tests. `just check` runs the generated-code drift check, then both (the CI `check` job).
- `just gen` regenerates `internal/api/gen` and `web/src/lib/api/schema.d.ts` from `api/openapi.yaml`.
- `just e2e` runs Playwright, all four projects. `just audit` runs govulncheck and `just audit-web` (`npm audit`). `just audit-image <image>` runs govulncheck on the binary in an image (default `myfi:ci`).
- `just dev` runs the app at `http://localhost:5173` with the fake OIDC provider.
- `just dev` also starts `cmd/fake-simplefin` on `localhost:9997` with `web/e2e/simplefin-seed.json`, and sets a development encryption key kept in `.direnv/dev/encryption-key`. `curl http://localhost:9997/setup-token` prints a setup token to paste into Connect on Profile.
- One Go test: `go test -race ./internal/money -run 'TestSplit/odd_cent'`.
- One page test: `cd web && npm exec --no -- vitest run src/lib/money.test.ts -t parseDollars`.
- Database tests read `MYFI_TEST_DATABASE_URL`, which the dev shell sets.
- Outside direnv, run every command as `nix develop path:./nix --command <cmd>`.
- `just icons` regenerates the app icons in `web/static` from `web/icons`. Commit the results.
- `just site` builds the GitHub Pages site in `_site`: the user guide from `docs/user` (mdBook) and the API docs at `api/`. The release workflow publishes it. `docs/user` repeats the in-app help pages; change both together. Its deploy page includes `docs/deploy.md`.

## Package map

- `cmd/myfi`: the server. `cmd/fake-oidc`: a fake OIDC provider for `just dev` and the e2e tests.
- `cmd/fake-simplefin`: a fake SimpleFIN Bridge for `just dev` (port 9997) and the e2e tests (port 9996), seeded from a JSON file. `GET /setup-token` returns a fresh setup token. Never part of the image.
- `internal/config`: settings from `MYFI_*` environment variables and `*_FILE` files.
- `internal/db`: the PostgreSQL pool and the embedded, forward-only migrations.
- `internal/money`: money math in integer cents and basis points: splits, balances, fewest transfers, the interest estimate, and the loan math (back-interest, the payment schedule, savings growth, and the pay-faster-or-save comparison), and the savings math (an APY as a period rate, a period's interest, the APY implied by interest paid, and the mean of daily rates).
- `internal/months`: the month type and the rules for which month a bill belongs to.
- `internal/financeday`: finance days, and which finance day a due date belongs to.
- `internal/splits`: groups, members, bill types, bills, recurring bills, settlement, and change history.
- `internal/accounts`: SimpleFIN connections, the sync engine and scheduler, synced and manual accounts, sharing, details, amounts due and coverage, predictions, links, suggestions, auto-confirm, the overview, 0% promotion payoff plans and their warnings, comments, account history, budget panels, pay sources, paid-from accounts, the finance day, and expected matches (synced charges linked to expected transactions, with Got it, notes, and Undo link), loan escrow amounts, and the loan summary (each payment's split, interest paid and to come, the whole-loan schedule, and the pay-faster-or-save comparison, built on `internal/money`), savings rates, the interest pick, interest earned by month, the rate check and its warning, and the coverage of the 0% payoffs by savings with its shortfall warning.
- `internal/budget`: the finance-day money math: finance-day periods, pay schedules, expected repeats, what counts as spending (step 2), and the look-ahead with its lowest point. Pure; `internal/accounts` gathers panels and their data and calls it.
- `internal/match`: scores how well a transaction fits a link target, and `SameWords` tells whether two descriptions have the same words (the interest pick). Pure; `internal/accounts` gathers candidates and acts on the scores.
- `internal/simplefin`: the only code that talks to SimpleFIN Bridge: claims setup tokens and reads accounts. It never logs or returns the access URL.
- `internal/simplefintest`: a scripted fake SimpleFIN Bridge for tests, also served by `cmd/fake-simplefin`.
- `internal/secret`: seals stored bank access URLs with AES-256-GCM.
- `internal/auth`: OIDC sign-in, sessions, bearer tokens, and the identity a request acts as.
- `internal/admin`: what administrators do. It never reads financial data.
- `internal/mcp`: the MCP server at `/mcp`: bearer check, switches, the 30 tools (savings: `get_savings` and `save_savings`), and the list of API operations left out (`excluded.go`). Tools call the same services as the API.
- `internal/origin`: marks a request context as made through the AI endpoint, so history records "(AI)".
- `internal/api`: the HTTP API from `api/openapi.yaml`; `internal/api/gen` is generated.
- `internal/httpserver`: the HTTP handler: health endpoints, the API, and the embedded pages.
- `internal/version`: the build version, set by the image build.
- `internal/oidctest`, `internal/testdb`: test helpers (a fake OIDC provider, one database per test).
- `web/src/routes`: the pages. `(app)` holds the family screens, `admin` the administrator screens.
- `web/src/routes/(app)`: `overview` (cash, allocated on finance day, accounts, Needs attention), `finance-day` (the finance-day screen: a budget panel per group of accounts, its four steps, and panel settings; `?on=` opens an earlier one), `accounts` (every account, grouped by kind), `accounts/[id]` (the account screen), `accounts/new` (add a manual account), `suggestions`, and `help`. Profile holds finance days, the bank connection, AI access, and the Changes list.
- `web/src/lib`: page logic with Vitest tests next to it; `lib/components` the Svelte components; `lib/api` the generated API types.
- `web/e2e`: Playwright tests. `web/src/service-worker`: offline reading.

## Money rules

Read `.claude/skills/money-rules/SKILL.md` before changing anything that handles amounts, percentages, splits, transfers, months, interest, finance days, or balance signs.

## UI conventions

Read `.claude/skills/ui-conventions/SKILL.md` before changing wording, labels, cards, menus, or layout in the pages, help pages, or `docs/user`.

## Rules

- The design is the source of truth. Items marked "Claude's call" may be revisited; user decisions may not, without asking. Items marked "builder's call" are open: decide them in the plan and record the choice.
- This repository is public. Never commit anything specific to the owner's home setup: hostnames, internal URLs, GitLab projects, real names, or real financial data. Test data is made up or anonymized.
- Money is integer cents everywhere, including the pages. Money math gets tests before the screens that show it.
- All development tools come from the project flake (`flake.nix`, loaded by direnv), except the core utilities of a default install.
- The flake lives in `nix/` and is loaded as `path:./nix`, because the repository uses SHA-256 object IDs, which Nix cannot read as a flake yet.
- Where `.claude/skills/svelte-core-bestpractices` conflicts with this project, the project wins. Never pass `--css-prop` attributes to a component: Svelte's wrapper uses an inline style, which the Content Security Policy blocks. Do not enable `experimental.async` or use `hydratable`: the app is an SPA with `ssr = false`. Do not rewrite existing stores, `use:` actions, or `class:` directives unless that rewrite is the task.

## MCP rule

Every new API operation gets an MCP tool (its operation ID in the tool's `Ops` in `internal/mcp`), or an entry with a reason in `internal/mcp/excluded.go`. `TestEveryOperationHasAToolOrAReason` fails otherwise.

## Architecture (as designed)

- The repository lives on GitHub. GitHub Actions builds, tests, and releases it, and publishes the image to ghcr.io. The owner's GitLab is not involved. CI runs its checks inside `nix develop`.
- The Go server holds the data, the money math, and the API. The pages are an installable Svelte web app; one container image serving both is preferred.
- The OpenAPI file is the contract. The API docs and the pages' API client are generated from it, and CI fails when they drift. Every screen uses this API; there are no hidden endpoints.
- MCP is a second front for the same services, not a second path into the data. Each person's Allow AI access and Allow changes switches (Profile) are read on every `/mcp` request. Only the app changes them.
- Sign-in is OIDC only. The app has no passwords or tokens of its own. API tokens are JWTs checked locally against the provider's keys, and always act as one person.
- Administrators are separate logins with no access to any financial data.
- PostgreSQL is the only state. Migrations are forward-only and tested.
- Bank data comes from SimpleFIN Bridge, through the server only. Access URLs are stored sealed with `MYFI_ENCRYPTION_KEY`; without the key, manual accounts work and connecting answers 409. Synced dates, amounts, descriptions and balances are never writable.
- The image must meet the deployment contract in design section 9: settings from environment variables (secrets also from `*_FILE`), one HTTP port with health and readiness endpoints, structured logs to standard output.
- Design section 10 lists the checks every pull request must pass.
