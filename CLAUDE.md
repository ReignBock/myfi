# myFi

A self-hosted finance app for one family: bill splitting first, then bank sync, budgeting, loans, and savings. Go server, Svelte (TypeScript) pages, PostgreSQL. MIT license, public repository.

## Status

- The design is approved: `docs/superpowers/specs/2026-12-11-myfi-design.md`, with the approved mockup `docs/superpowers/specs/2026-12-11-myfi-visual-direction.html`.
- Next step: write the implementation plan for the first version (bill splitting) from that design with the `superpowers:writing-plans` skill. Nothing is built yet.

## Rules

- The design is the source of truth. Items marked "Claude's call" may be revisited; user decisions may not, without asking.
- This repository is public. Never commit anything specific to the owner's home setup: hostnames, internal URLs, GitLab projects, real names, or real financial data. Test data is made up or anonymized.
- Money is integer cents everywhere. Money math gets tests before the screens that show it.
- All development tools come from the project flake (`flake.nix`, loaded by direnv), except the core utilities of a default install.
