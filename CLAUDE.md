# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

# myFi

A self-hosted finance app for one family: bill splitting first, then bank sync, budgeting, loans, and savings. Go server, Svelte (TypeScript) pages, PostgreSQL. MIT license, public repository.

## Status

- Phases 1 to 7 are built. Designs are in `docs/superpowers/specs`, plans in `docs/superpowers/plans`. A plan's decisions settle its design's builder's calls. Later designs list what they change in earlier ones.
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
- `just demo` runs the app on made-up demo data in its own database, `myfi_demo`. The first run imports it (`web/demo/import.mjs`) with every date counted from that day. The demo bank (`web/demo/bank.json`) posts new transactions up to today. `just demo-reset` replaces it with a new import; stop `just demo` first.
- One Go test: `go test -race ./internal/money -run 'TestSplit/odd_cent'`.
- One page test: `cd web && npm exec --no -- vitest run src/lib/money.test.ts -t parseDollars`.
- Database tests read `MYFI_TEST_DATABASE_URL`, which the dev shell sets.
- Outside direnv, run every command as `nix develop path:./nix --command <cmd>`.
- `just icons` regenerates the app icons in `web/static` from `web/icons`. Commit the results.
- `just site` builds the GitHub Pages site in `_site`: the user guide from `docs/user` (mdBook) and the API docs at `api/`. The release workflow publishes it. `docs/user` repeats the in-app help pages; change both together. Its deploy page includes `docs/deploy.md`.

## Package map

Each Go package documents itself: `go doc ./internal/<name>`.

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
