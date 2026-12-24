# Skill sources

This folder holds Claude Code skills for myFi. A skill is instructions for future sessions, so each one is a supply-chain decision.

## Rules for adopting an external skill

- It comes from the tool's own maintainers (their GitHub organization or website) or from Anthropic.
- Every file in it was read in full.
- It has no script that downloads or runs remote code.
- Its advice fits this project. Where some of it conflicts, `CLAUDE.md` says the project wins, and this file lists the conflicts under the skill.
- It is copied into this folder, never referenced remotely, with its license kept.

Adopted skills are upstream text. They are exempt from the project's writing rules and are not edited locally.

## Project skills

Written for this repository. MIT, like the rest of it.

| Skill | Use |
| --- | --- |
| `money-rules` | Integer cents, basis points, the exact money rules and their tests. |
| `openapi-first` | Changing the API: spec, `just gen`, strict handler, route guard rules, `just gen-check`. |
| `feature-end-to-end` | Migration, service, API, page, Vitest, and the Playwright harness. |
| `design-a-change` | Taking a request, what to decide and what to ask, rules for new behaviour, checking and handing over. |
| `screen-design` | Designing a screen: its order, a form for each kind of information, controls, tips, the review list. |
| `ui-conventions` | The owner's terms, copy rules, tags, alerts and warnings, and the components. |

No other project skill was written. `CLAUDE.md` already covers the Nix flake (`path:./nix` because of SHA-256 object IDs) and the commands. The e2e harness is in `feature-end-to-end`.

## Adopted

### `svelte-core-bestpractices`

- Source: https://github.com/sveltejs/ai-tools/tree/5c3ad9bac30f332e3e539d0a36a2c7822c44def2/plugins/claude/svelte/skills/svelte-core-bestpractices
- Publisher: the Svelte maintainers (`sveltejs` organization), Claude Code plugin `svelte` version 1.0.11.
- Commit: `5c3ad9bac30f332e3e539d0a36a2c7822c44def2` (2026-11-26).
- License: MIT, copyright Svelte Contributors. The repository's `LICENSE` is copied as `svelte-core-bestpractices/LICENSE`.
- Adopted: 2026-12-12. Copied unchanged: `SKILL.md` and the nine files in `references/`.
- Why: Svelte 5 runes guidance for the pages (Svelte 5.60). Markdown only, no scripts.

Conflicts with this project (the project wins, as `CLAUDE.md` says):

- "Styling child components" suggests `--css-prop` attributes on a component. Svelte wraps the component in an element with an inline style, which the Content Security Policy blocks. Do not pass them.
- "Async Svelte" and `references/await-expressions.md` and `references/hydratable.md` cover `experimental.async` and `hydratable`. The app is an SPA with `ssr = false`. Do not enable or use them.
- "Avoid legacy features" prefers classes with `$state` over stores, `{@attach}` over `use:`, and arrays or objects in `class` over `class:`. The pages use stores (`web/src/lib/offline.ts`, `web/src/lib/lastGroup.ts`) and `class:` directives. Do not rewrite them unless that rewrite is the task.

## Surveyed, not adopted

Surveyed 2026-12-12. Places checked for every tool: the tool's GitHub organization (code search for `SKILL.md`), `github.com/anthropics/skills`, `github.com/anthropics/claude-plugins-official` (`plugins/` and `external_plugins/`), and a web search for an official skill.

| Tool | Found | Decision |
| --- | --- | --- |
| Go tests | Nothing from the Go team (`golang` organization has only a `pkgsite` internal skill). Web results were community skills. | No official skill. Not adopted. |
| golangci-lint | Nothing in the `golangci` organization. Web results were community skills. | No official skill. Not adopted. |
| Svelte, SvelteKit | `sveltejs/ai-tools`: `svelte-core-bestpractices` and `svelte-code-writer`. | Adopted the first. `svelte-code-writer` runs `npx @sveltejs/mcp`, which downloads and runs a package outside the flake. Not adopted. |
| Vitest | Only a repository-internal `typo-checker` in `vitest-dev/vitest`. Web results were personal or community skills. | No official skill. Not adopted. |
| Playwright | `microsoft/playwright` ships `playwright-cli`, `playwright-trace`, and `playwright-component-testing` (also in `@playwright/test` 1.64.1). `external_plugins/playwright` in the Anthropic marketplace is an MCP server. | Not adopted. `playwright-cli` needs a separate `playwright-cli` tool outside the flake. `playwright-trace` runs `npx playwright`, which downloads Playwright when run outside `web/`; this project runs `npm exec --no --`. `feature-end-to-end` gives the trace commands that way. Component testing covers React and Vue only. The MCP server runs `npx @playwright/mcp@latest`. |
| goose | Nothing in the `pressly` organization or on the web. | No official skill. Not adopted. |
| oapi-codegen | Nothing in the `oapi-codegen` organization or on the web. | No official skill. Not adopted. |
| Nix flake | Nothing in the `NixOS` organization. Web results were community skills. | No official skill. Not adopted. |
| GitHub Actions | `actions/runner-images` has a repository-internal skill. `github/awesome-copilot` is a community-created collection. `github/github-mcp-server` serves skills that need its MCP tools. | No official standalone skill. Not adopted. |
| Release process (semantic-release) | Nothing in the `semantic-release` organization. Web results were community skills. | No official skill. Not adopted. |
| Anthropic skills | `anthropics/skills`: `webapp-testing` (Python Playwright with helper scripts), `frontend-design`, and others. `claude-plugins-official`: LSP plugins (`gopls-lsp`, `typescript-lsp`), not skills. | Not adopted. `webapp-testing` needs Python Playwright, outside the flake. `frontend-design` would compete with `screen-design`. |
