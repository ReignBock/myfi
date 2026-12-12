# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

# myFi

A self-hosted finance app for one family: bill splitting first, then bank sync, budgeting, loans, and savings. Go server, Svelte (TypeScript) pages, PostgreSQL. MIT license, public repository.

## Status

- The design is approved: `docs/superpowers/specs/2026-12-11-myfi-design.md`, with the approved mockup `docs/superpowers/specs/2026-12-11-myfi-visual-direction.html`.
- The first version (bill splitting) is built: all five milestones of `docs/superpowers/plans/2026-12-11-myfi-bill-splitting.md`. The plan's "Decisions this plan makes" settle the design's builder's calls.
- CI runs `just audit-web` (the pages' `npm audit`) and `just audit-image` (govulncheck on the server binary in the built image). The source scan, `just audit`, joins CI when the flake's Go reaches 1.27.5.

## Commands

- `just db` starts the local PostgreSQL.
- `just lint` runs the linters. `just test` runs the tests. `just check` runs the generated-code drift check, then both (the CI `check` job).
- `just gen` regenerates `internal/api/gen` and `web/src/lib/api/schema.d.ts` from `api/openapi.yaml`.
- `just e2e` runs Playwright, all four projects. `just audit` runs govulncheck and `just audit-web` (`npm audit`). `just audit-image <image>` runs govulncheck on the binary in an image (default `myfi:ci`).
- `just dev` runs the app at `http://localhost:5173` with the fake OIDC provider.
- One Go test: `go test -race ./internal/money -run 'TestSplit/odd_cent'`.
- One page test: `cd web && npm exec --no -- vitest run src/lib/money.test.ts -t parseDollars`.
- Database tests read `MYFI_TEST_DATABASE_URL`, which the dev shell sets.
- Outside direnv, run every command as `nix develop path:./nix --command <cmd>`.
- `just icons` regenerates the app icons in `web/static` from `web/icons`. Commit the results.
- `redocly build-docs api/openapi.yaml` builds the API docs page that the release workflow publishes.

## Package map

- `cmd/myfi`: the server. `cmd/fake-oidc`: a fake OIDC provider for `just dev` and the e2e tests.
- `internal/config`: settings from `MYFI_*` environment variables and `*_FILE` files.
- `internal/db`: the PostgreSQL pool and the embedded, forward-only migrations.
- `internal/money`: bill math in integer cents and basis points: splits, balances, fewest transfers.
- `internal/months`: the month type and the rules for which month a bill belongs to.
- `internal/splits`: groups, members, bill types, bills, recurring bills, settlement, and change history.
- `internal/auth`: OIDC sign-in, sessions, bearer tokens, and the identity a request acts as.
- `internal/admin`: what administrators do. It never reads financial data.
- `internal/api`: the HTTP API from `api/openapi.yaml`; `internal/api/gen` is generated.
- `internal/httpserver`: the HTTP handler: health endpoints, the API, and the embedded pages.
- `internal/version`: the build version, set by the image build.
- `internal/oidctest`, `internal/testdb`: test helpers (a fake OIDC provider, one database per test).
- `web/src/routes`: the pages. `(app)` holds the family screens, `admin` the administrator screens.
- `web/src/lib`: page logic with Vitest tests next to it; `lib/components` the Svelte components; `lib/api` the generated API types.
- `web/e2e`: Playwright tests. `web/src/service-worker`: offline reading.

## Money rules

Read `.claude/skills/money-rules/SKILL.md` before changing anything that handles amounts, percentages, splits, transfers, or months.

## Rules

- The design is the source of truth. Items marked "Claude's call" may be revisited; user decisions may not, without asking. Items marked "builder's call" are open: decide them in the plan and record the choice.
- This repository is public. Never commit anything specific to the owner's home setup: hostnames, internal URLs, GitLab projects, real names, or real financial data. Test data is made up or anonymized.
- Money is integer cents everywhere, including the pages. Money math gets tests before the screens that show it.
- All development tools come from the project flake (`flake.nix`, loaded by direnv), except the core utilities of a default install.
- The flake lives in `nix/` and is loaded as `path:./nix`, because the repository uses SHA-256 object IDs, which Nix cannot read as a flake yet.
- Where `.claude/skills/svelte-core-bestpractices` conflicts with this project, the project wins. Never pass `--css-prop` attributes to a component: Svelte's wrapper uses an inline style, which the Content Security Policy blocks. Do not enable `experimental.async` or use `hydratable`: the app is an SPA with `ssr = false`. Do not rewrite existing stores, `use:` actions, or `class:` directives unless that rewrite is the task.

## Architecture (as designed)

- The repository lives on GitHub. GitHub Actions builds, tests, and releases it, and publishes the image to ghcr.io. The owner's GitLab is not involved. CI runs its checks inside `nix develop`.
- The Go server holds the data, the money math, and the API. The pages are an installable Svelte web app; one container image serving both is preferred.
- The OpenAPI file is the contract. The API docs and the pages' API client are generated from it, and CI fails when they drift. Every screen uses this API; there are no hidden endpoints.
- Sign-in is OIDC only. The app has no passwords or tokens of its own. API tokens are JWTs checked locally against the provider's keys, and always act as one person.
- Administrators are separate logins with no access to any financial data.
- PostgreSQL is the only state. Migrations are forward-only and tested.
- The image must meet the deployment contract in design section 9: settings from environment variables (secrets also from `*_FILE`), one HTTP port with health and readiness endpoints, structured logs to standard output.
- Design section 10 lists the checks every pull request must pass.
