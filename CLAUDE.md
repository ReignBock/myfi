# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

# myFi

A self-hosted finance app for one family: bill splitting first, then bank sync, budgeting, loans, and savings. Go server, Svelte (TypeScript) pages, PostgreSQL. MIT license, public repository.

## Status

- The design is approved: `docs/superpowers/specs/2026-12-11-myfi-design.md`, with the approved mockup `docs/superpowers/specs/2026-12-11-myfi-visual-direction.html`.
- The first version's implementation plan: `docs/superpowers/plans/2026-12-11-myfi-bill-splitting.md`. Its "Decisions this plan makes" settle the design's builder's calls.
- Milestones 1 to 3 are merged. Milestone 4 (Pages) is built.

## Commands

- `just db` starts the local PostgreSQL.
- `just lint` runs the linters. `just test` runs the tests. `just check` runs both.
- One Go test: `go test -race ./internal/money -run 'TestSplit/odd_cent'`.
- Database tests read `MYFI_TEST_DATABASE_URL`, which the dev shell sets.
- Outside direnv, run every command as `nix develop path:./nix --command <cmd>`.
- `just icons` regenerates the app icons in `web/static` from `web/icons`. Commit the results.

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
