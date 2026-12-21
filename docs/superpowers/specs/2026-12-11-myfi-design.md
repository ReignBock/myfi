# myFi design

Date: 2026-12-11. License: MIT. Repository: `github.com/ReignBock/myfi` (public). Go module path `github.com/ReignBock/myfi`. Image `ghcr.io/reignbock/myfi`.

Marked **(builder's call)** or **(Claude's call)** where the user did not decide. Everything else is a user decision.

## 1. Intent

myFi is a self-hosted finance app for one family. The owner builds it so that it fits how the family handles money. When a family member wants a change, the owner builds it. Nobody gets told "that's how it works."

Success means the family uses it. User experience comes first. Engineering quality serves that goal: changes must be quick to ship and safe, because the app gets small changes for as long as the family uses it.

The app is a complete, standalone product. No other finance app is in use, and nothing gets imported from one.

## 2. People

- **Family members:** each signs in with their own account through the family's OIDC provider (Pocket ID today). Typically 2 to 4 adults share bills. Not everyone connects bank accounts: a person can use myFi only for shared bills, entered by hand, and to see what others share with them. There is no view-only role; every person in a split group has the same rights in it (Claude's call).
- **Administrators:** a separate login, set by OIDC group membership (section 6). An administrator manages the instance and has no finances at all. The owner uses one login for their own finances and a different login for administration.
- **Outside users:** the repository is public, so others may run it and open issues. The family comes first, with no obligation to build what others ask for.

## 3. Goals, non-goals, anti-goals

**Goals (whole product, delivered in phases, section 8)**

- Bill splitting between 2 to 4 people with per-bill-type percentages, settled monthly with the fewest transfers.
- Budgeting by tracking and forecasting: bank sync, recurring income and expenses, money set aside for expected expenses, a review on each finance day.
- Expected versus actual tracking with a comment explaining each difference.
- Loan tracking, including 0% deferred-interest promotions.
- High-yield savings tracking: balance, rate history, interest earned.
- A documented API and an MCP server so features are easy to add and AI harnesses can connect.

**Non-goals**

- The app never recommends financial decisions. It tracks and shows numbers. Example: it does not say whether to pay a loan early or keep money in savings.
- No currencies other than US dollars.
- No investment tracking.
- No notifications in the first version (section 8).
- No import from other finance apps.

**Anti-goals (would make it a failure even if it works)**

- Family members stop using it because it feels slow, clumsy, or confusing on a phone.
- Money math that is wrong by even a cent, or that hides a difference.
- One person's private data visible to another without their choice.
- A family request that is slow or risky to ship because the code or tests make change hard.

## 4. Constraints

### Stack (Claude's call, accepted by the user)

- **Server:** Go. It holds the data, the money math, the API, and later SimpleFIN bank sync and the MCP server.
- **Pages:** Svelte with TypeScript, built as an installable web app (home-screen icon, full screen, offline reading). SvelteKit or plain Svelte with Vite is the builder's call. Go serves the built pages, or a separate container does (builder's call); one image is preferred.
- **Database:** PostgreSQL.
- **Why:** the family judges the app by its phone experience. Svelte gives small, fast, app-like pages. Go keeps the server simple, with few dependencies and tested money math in one place. Go compiled to WebAssembly was considered and rejected: the runtime adds megabytes to the first load on phones and does not make screens faster.

### Money rules

- Amounts are stored and computed as integer cents. No floating point anywhere money is handled, including the pages.
- Percentages are stored exactly (builder's call on representation, for example basis points).
- When a split doesn't divide evenly, leftover cents go to people by a fixed, documented rule, so the same bill always splits the same way (builder's call on the rule).
- Automated tests for the split, settlement, loan interest, and back-interest math exist before the screens that show them.

### Login and access

- No logins, passwords, or API tokens of the app's own. All sign-in is OIDC (section 6).

### Hosting and delivery

- Public GitHub repository holding only the app: code, tests, user docs, API docs. Nothing specific to the owner's home setup goes in it. Test data is made up, or real data with names and amounts anonymized.
- GitHub Actions builds, tests, and releases. Releases publish a container image to ghcr.io.
- A separate, private deploy project run by the owner deploys the image. It is out of scope for this repository, which must only offer a clear deployment contract (section 9).

## 5. First version: bill splitting

The family needs this first. Bills are entered by hand. No bank sync yet.

### Concepts

- **Person:** someone who has signed in at least once and is in a user group (section 6). Display name and picture come from the OIDC claims.
- **Split group:** a named set of 2 to 4 people, for example "House". A person can be in several groups. Any person in a user group can create a split group and becomes its first member (Claude's call). Any group member can add a person in the user groups or remove a member (Claude's call). A member with bills in unsettled months cannot be removed until those months are settled (Claude's call).
- **Bill type:** belongs to one group, for example "Mortgage" or "Repairs". It has a default percentage per member. The percentages add up to exactly 100.
- **Shared bill:** belongs to one group. It has an amount, a date, a payee, a bill type, the person who paid, and an optional comment. When the bill is entered, it copies the bill type's percentages, or takes an override for that bill only. An override also adds to 100. The bill keeps its own copy: later changes to the bill type, or to the group's members, never change bills already entered (Claude's call). Editing a bill's percentages is a recorded change like any other.
- **Recurring shared bill:** for example the mortgage. It has a bill type, a usual payer, an expected amount, and a schedule (monthly on a day; other schedules are the builder's call). Each period it creates an expected bill. The payer records the actual amount against it.

### Expected versus actual (first version scope)

- An expected bill from a recurring shared bill keeps the expected amount. When the actual is recorded, both amounts stay, and the difference is shown.
- Each bill has a comment field for why the amounts differ.
- An expected bill with no actual after its date is shown as overdue.
- Recording a different actual offers to update the recurring bill's expected amount for future periods. The person decides; it never changes on its own.
- The split always uses the actual amount. An expected bill with no actual does not count toward settlement (Claude's call). It shows as overdue instead.

### Month-end settlement

- Each group has months. When a bill is entered, it is assigned to the month of its date, unless that month is already settled; then it is assigned to the earliest unsettled month. The assigned month is stored and never moves on its own, including when a month is reopened (Claude's call). Month boundaries use one time zone set for the whole install (Claude's call).
- For a month, the app computes each member's share of every bill (actual amount times their percentage) and what each member paid. Each member's balance is paid minus share.
- The app shows the fewest transfers that bring every balance to zero, for example "Jordan pays Casey $2,394". With at most 4 people this is small enough to search exhaustively for the true minimum (builder's call on method). Ties are broken by a fixed rule so the result never changes between page loads.
- Example: Jordan pays the 5,000 mortgage and a 212 electric bill (expected 180); Casey pays a 10,000 contractor; all 50/50. Each share is 7,606. Jordan paid 5,212, so Jordan pays Casey 2,394.
- Any group member can mark a month settled once the transfers have been made outside the app. The app records the transfers shown at that moment. A settled month is locked: its bills can't be added, edited, or deleted.
- A group member can reopen a settled month. Only the most recent settled month can be reopened, so months stay settled in order (Claude's call). Reopening and settling are recorded in the change history.
- Months settle in order: a month can only be settled if all earlier months with bills are settled (Claude's call).
- A month with overdue expected bills (no actual recorded) can be settled. The settle screen lists them first, and settling moves them to the next month (Claude's call).

### Change history

- Any group member can add, edit, or delete any bill in an unsettled month.
- Every change records who made it, when, and the before and after values. Group members can read the history.

### Screens (first version)

- **Splits:** for the chosen group and month: the settlement card (who pays whom, each person's paid and share, the "Mark settled" action), then the month's bills with expected and actual amounts, differences, and comments.
- **Add bill:** quick entry, designed for a phone. Defaults: today's date, the current person as payer, the group's most used bill type.
- **History:** settled months and the change history.
- **Profile:** the signed-in person, their groups, light or dark override, sign out.
- **Group settings:** members, bill types and percentages, recurring shared bills.
- **Help:** short pages in plain language for family members (section 7).

The approved mockup is `2026-12-11-myfi-visual-direction.html`, next to this document. Its names and amounts are sample data.

### Offline

- The installed app shows the last data it loaded when there is no connection, and marks it as possibly out of date.
- Writes need a connection in the first version (Claude's call). Queued offline writes risk conflicts in settlement.

## 6. Login, API, and MCP access

### Sign-in

- OIDC authorization code flow with PKCE. The server keeps the session (builder's call on cookie or token handling, following current guidance for web apps).
- Settings, all provider-neutral: issuer URL (standard discovery), client ID and secret, the name of the claim that holds groups (default `groups`), a list of user groups, a list of admin groups.
- A person who signs in without being in a user group sees a "no access" page.
- Group membership is checked on every sign-in, even if the provider also restricts the app.
- Groups come from the ID token or access token when present, otherwise from the standard userinfo endpoint.
- People are keyed to the provider's `sub`. An admin tool relinks a person's data to a new `sub`, for a provider switch.

### Administrators

- Admin rights come only from the admin groups. An administrator is a separate login from any finance user (user decision).
- An administrator account has no finances at all: it is never a person in a split group, has no bills, accounts, loans, or savings, and cannot read or change anyone's financial data through the pages, the API, or MCP.
- A login in both an admin group and a user group gets admin access only, and its admin pages say that finances need a separate login (Claude's call).
- In the first version, administrators can: list people (name, sign-in ID, last sign-in, groups), relink a person's data to a new `sub`, remove a person's access while keeping their history, and see instance health (version, database status) (Claude's call). None of these show amounts, bills, or group contents.
- Admin actions are recorded in an admin log that administrators can read.

### API

- Every screen uses the same documented HTTP API. No hidden endpoints.
- The OpenAPI file is the contract. The docs and the pages' API client are generated from it, and CI fails if they drift.
- The API is registered with the OIDC provider as a resource with permission keys. A suggested set: `read:splits` and `write:splits` (builder's call on the final set). Tokens are JWTs checked against the provider's signing keys for signature, `iss`, `aud`, `exp`, and the permission the endpoint needs. Not by introspection.
- A token always belongs to a person and sees exactly what that person sees in the app. No client-credentials access.
- Command-line tools and scripts sign in with the device code flow. The API accepts those tokens from phase 1. No command-line tool ships in phase 1 (Claude's call).

### Required standards

The app uses the standards Pocket ID implements. A future provider must support them too: resource indicators with JWT access tokens, the device code flow, and Client ID Metadata Documents (for MCP). **Provider status (checked 2026-12-11 from the provider's discovery document):** the owner runs the latest Pocket ID. It advertises authorization code with `S256` PKCE, refresh tokens, the device code flow, client credentials, pushed authorization requests, RS256 ID tokens, a `groups` claim, and OAuth authorization server metadata. `client_id_metadata_document_supported` is `false`: CIMD is a feature switch in Pocket ID that is off. The owner turns on CIMD before the MCP phase, and turns on the APIs feature before phase 1's API work. Discovery does not show the APIs feature, so the first API task confirms that a token requested with `resource` carries the resource as `aud` and the permission keys in `scope`.

### MCP server

- Lets a person connect their AI harness. It reads and writes within the permissions the person approved, and sees what they see.
- Authorization follows the current MCP spec. The server publishes protected resource metadata pointing at the OIDC provider. Clients register through Client ID Metadata Documents; the provider holds an allowlist of client URLs.
- Built on the same API rules. It is not a second path into the data.
- Each person has two switches in Profile, Allow AI access and Allow changes, both off until turned on. Changes made through MCP show in history with the person's name and (AI). See the MCP design, sections 4 and 7.

## 7. Visual design and experience

The page system design, `2026-12-20-myfi-page-system-design.md`, changes this section (its section 8): its section 5.2 replaces the colour table below, the card surface becomes the page surface, and design is checked desktop first, then iPhone (owner, 2026-12-20).

- Modeled on the qualities of Seerr, the media request app the family uses, without copying its look.
- Dark by default. Light mode follows the device setting, with an override in Profile.
- Colors:

| Role | Dark | Light |
|---|---|---|
| Background | `#111827` | `#f9fafb` |
| Card surface | `#1f2937` | `#ffffff` |
| Border | `#374151` | `#e5e7eb` |
| Text | `#f3f4f6` | `#111827` |
| Muted text | `#9ca3af` | `#6b7280` |
| Accent (actions, current page) | `#6366f1` | `#4f46e5` |
| Attention (differences, overdue, warnings) | `#f59e0b` | `#b45309` |

- No other colors, no gradients, no glows. Every color pairing meets WCAG AA contrast (builder verifies; adjust shades if one fails).
- One corner radius (8 px), an 8-point spacing scale, one shadow style or none, Inter or the system font, one defined type scale.
- Sidebar navigation on desktop, a bottom tab bar on phones. Phone layout is designed and tested first.
- No hover lifts, bounces, or decorative motion. Motion only in response to a person's action, short and eased.
- Every async action shows a loading state, and data-heavy areas show skeletons.
- Every button and link works. Nothing is shown for features that don't exist yet.
- Complete page metadata: title, description, icons for home-screen install, an app manifest.
- User docs: short help pages inside the app, written for family members, not developers. No emoji anywhere.

## 8. Phases

The owner confirmed this order on 2026-12-12. The phase 2 design, `2026-12-12-myfi-bank-sync-design.md`, details phase 2. Its section 12 lists what it changed in this section and in section 3. The MCP design, `2026-12-14-myfi-mcp-design.md` (section 10), moved the MCP server to phase 3. The phase 4 design, `2026-12-15-myfi-budgeting-design.md` (section 11), merged budgeting and the finance day review into phase 4 (owner decision, 2026-12-15). The list below is in the current order and numbering.

1. **Bill splitting** (first, user decision): section 5, plus sign-in, admin basics, API, help, and the full engineering setup (section 10).
2. **Bank sync and accounts:** SimpleFIN Bridge. Each person connects their own accounts; the SimpleFIN access URL is stored encrypted (builder's call on method). Accounts and transactions are private by default. A person can share an account with chosen people, with view or edit rights per person. Marking a synced transaction as a shared bill shares only that transaction with that split's members, and replaces typing it in. Each person sets their finance days. Card, loan and 0% promotion details, amounts due by finance day, and balance predictions with confirmation move here from phase 6. Transactions link to bills and payments by suggestion, or by auto-confirm once the person turns it on.
3. **MCP server:** section 6. Built as phase 3 (design `2026-12-14-myfi-mcp-design.md`).
4. **Budgeting and the finance day review:** one finance-day screen per finance day, with a budget panel for each group of accounts a person can see: a spending amount per period, pay entered as a pay schedule (not detected), and expected expenses with a repeat. Bills due before the next finance day, and a look-ahead of each panel's balances for 12 months with the lowest point marked. Categories are dropped, and so is categorizing new transactions. Money set aside becomes expected expenses in the look-ahead. Details: design `2026-12-15-myfi-budgeting-design.md`.
5. **Expected versus actual for personal spending** (built as the phase 5 design `2026-12-15-myfi-expected-vs-actual-design.md` describes; its section 9 lists what it changes here): a synced charge is matched to its expected expense. Matches are suggested by payee, an amount range, and a date window, and the person confirms them. The person can turn on auto-confirm per bill or account, as in phase 2; every automatic link stays visible and can be undone. The rest works as in section 5.
6. **Loans:** the details below (term, rate, balance, payments, promo end date, post-promo rate), amounts due, and balance predictions with confirmation are built in phase 2. Phase 6 keeps the back-interest estimate, the warnings before each 0% cutoff, and interest paid so far and still to come.
   - Fixed-rate loans: full term, rate, balance, payments, interest paid so far, interest still to come.
   - 0% deferred-interest loans: promo end date, days left, post-promo rate, balance, and the back-interest that would be charged if a balance remained at the cutoff. Back-interest accrues from the purchase date at the post-promo rate. Lenders calculate it differently, so the app shows it as an estimate, and the person can enter the lender's own figure.
   - A warning before each 0% cutoff, shown inside the app.
   - Private unless shared, like accounts.

   > Note (2026-12-15): The phase 6 design, `2026-12-15-myfi-loans-design.md` (section 9), changes this phase: it is built as that design describes, with the payoff plan, the warning, back-interest, escrow, the loan page and the pay-faster-or-save comparison.
7. **Savings:** high-yield savings balance, the rate with its history (entered by the person when it changes), interest earned each month, and whether savings cover the total remaining 0% loan balances.

   > Note (2026-12-16): The phase 7 design, `2026-12-16-myfi-savings-design.md` (section 9), changes this phase: it is built as that design describes, with the rate history, interest earned, the interest pick, the rate warning, and the check that savings cover the 0% payoffs.
8. **Notifications:** added after the family is using the app. Until then, everything is shown inside the app.

   > Note (2026-12-16): The owner decided to skip notifications outside the app. Phase 7 (savings) is the last planned phase; everything is shown inside the app.

## 9. Deployment contract

The repository delivers an image; the owner's deploy project runs it. The image must:

- Be a minimal, non-root container image, built for `linux/amd64` (other platforms are the builder's call).
- Take all settings from environment variables, with secrets also readable from files (`*_FILE`). Document every setting.
- Connect to an external PostgreSQL. Apply database migrations on start, or through a separate command (builder's call). Migrations are forward-only and tested.
- Expose one HTTP port, with health and readiness endpoints. TLS ends at the reverse proxy (Caddy). The app trusts forwarded headers only from configured proxy addresses.
- Write structured logs to standard output.
- Publish tags for the full version, the minor, the major, and `latest`. The deploy project pulls the major tag.
- Document backup and restore: the PostgreSQL database is the only state.

## 10. Engineering practices

All checks run on every pull request and block the merge if they fail.

- **Formatting and linting:** `gofmt`, `golangci-lint` (with `gosec`), Prettier, ESLint, `svelte-check`.
- **Tests:** `go test` with the race detector; Vitest for page logic; Playwright end-to-end tests on phone-sized and desktop screens, in dark and light; database tests against a real PostgreSQL. Money math gets table-driven tests and property-based tests (for example: shares always add up to the bill; settlement transfers always zero every balance).
- **MCP coverage:** every API operation has an MCP tool or a reason in `internal/mcp/excluded.go`, checked by `go test`.
- **Security scanning:** CodeQL for Go and TypeScript, secret scanning with push protection, `govulncheck`, a dependency check for the page packages (builder's call on tool), Trivy on the built image.
- **Dependencies:** Dependabot for Go modules, npm packages, GitHub Actions, and the base image.
- **Releases:** automated from `main`. Commit messages follow a convention that produces version numbers and release notes (builder's call on tooling). A release creates a tag, a GitHub release, and the images.
- **API docs:** generated from the OpenAPI file and published with each release (builder's call on where, for example GitHub Pages).
- **Repository files:** a README with usage for someone running myFi, a CLAUDE.md with the facts a developer needs, CONTRIBUTING, SECURITY with a private reporting path, the MIT LICENSE.
- **Branch protection:** `main` only changes through pull requests with passing checks.

## 11. Development environment and AI skills

### Project flake (user decision)

- Development happens on NixOS with direnv and flakes. The repository has a `flake.nix` with a development shell, and an `.envrc` containing `use flake`. `.direnv/` is git-ignored.
- Every tool development needs comes from the flake, even when the host already has it. The only exceptions are the core utilities of a default install (shell, coreutils, git). Examples: Go, `gopls`, `golangci-lint`, `govulncheck`, Node.js and the package manager, PostgreSQL (for tests), the OpenAPI generator, Trivy, Playwright's browsers, and the migration tool.
- `flake.lock` is committed. Dependabot or a scheduled workflow keeps it updated (builder's call).
- Playwright's browsers come from nixpkgs. The npm Playwright version must match the nixpkgs browsers' version; a check fails the build when they drift (Claude's call).
- CI runs its checks inside the same development shell (`nix develop`), so tool versions match between the dev machine and CI (Claude's call). The container image is built separately and needs no Nix.
- `README` and `CONTRIBUTING` explain how to start: install Nix with flakes and direnv, run `direnv allow`.

### Skills for Claude Code (user decision)

- The plan identifies the tools used most during development. Likely candidates: Go testing and table-driven tests, `golangci-lint`, Svelte, Playwright, PostgreSQL migrations, OpenAPI code generation, the Nix flake, GitHub Actions, the release process, and the money-math rules in this document.
- For each tool, use a reputable existing skill when one exists. Reputable means published by the tool's maintainers or by Anthropic. Read each skill in full before adding it, and record its source and version.
- When no reputable skill exists, write a project skill in `.claude/skills/`. Project skills cover myFi's own conventions too: the money rules, the OpenAPI-first workflow, and adding a feature end to end.
- Skills live in the repository so every contributor using Claude Code gets them.

## 12. Left to the builder

- SvelteKit or Svelte with Vite; whether Go serves the pages.
- Go libraries (router, PostgreSQL driver, migrations, OIDC and JWT), within the "few dependencies" spirit.
- Database schema, apart from the rules above.
- The leftover-cent rule, the fewest-transfers method, and tie-breaking, each documented and tested.
- Permission key names.
- Release, API docs, and dependency-check tooling.
- The order of phases 2 to 9, for the owner to confirm.
