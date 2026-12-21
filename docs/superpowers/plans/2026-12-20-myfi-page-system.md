# myFi Page System Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace cards with one page system (a centered surface, key figures, prompts, tabs, tables with a row menu, sections), redesign the phone navigation, and add a loan type so only a mortgage offers escrow.

**Architecture:** New tokens and a handful of small Svelte components come first, with their pure logic (tab choice, popup position, figure text) in `web/src/lib` under Vitest. The loan type is the only server change: one migration, one details field, the API and MCP carrying it. Then each screen moves onto the system in its own task, the account screen split into one view per kind. `Card.svelte` is deleted last.

**Tech Stack:** as the earlier phases (Go 1.27, pgx v5, goose, oapi-codegen, MCP Go SDK, SvelteKit with Svelte 5, Vitest, Playwright).

**Spec:** `docs/superpowers/specs/2026-12-20-myfi-page-system-design.md`, with its mockups `2026-12-20-myfi-page-system-mockup.html` and `2026-12-20-myfi-page-system-phone-nav.html` in the same directory. Where a mockup and the spec differ, the spec wins.

## Global Constraints

- Everything in the earlier plans' Global Constraints still holds: integer cents, no em-dashes or emoji, made-up people (Jordan, Casey, Riley), nothing from the owner's home setup in the repository.
- Read `.claude/skills/ui-conventions/SKILL.md` before every page task, and `.claude/skills/money-rules/SKILL.md` before Task 3.
- The Content Security Policy blocks inline style attributes. Sizes and positions set from script go through an element's `style` object. Never pass `--css-prop` attributes to a component.
- No new colours beyond spec 5.2. No green: deposits show `+` in the text colour.
- Screens show labels and values. Allowed sentences: an empty state, an error, a warning a person acts on, a confirmation question (spec 5.11).
- Owner wording in the ui-conventions terms table keeps its exact text.
- Every popup follows the conventions: native `<dialog>`, `showModal()`, the X (`CloseButton`) last in the markup, Escape and the shade close it.
- Judge every page task from a full-page screenshot at 1920x1080 in dark and light, then 390x844 (helpers in `.direnv/dev/demo/lib.mjs`, local only). Restart `just dev` after the migration in Task 3.
- All work stays on `overview-actions`. Commit after each task; do not push (owner, 2026-12-20).
- Every new API field reaches the MCP tool that carries its operation (`TestEveryOperationHasAToolOrAReason` and the tool tests).

## Decisions this plan makes

These settle the spec's section 10 and its builder's calls. Each is a Claude's call the owner may revisit.

- **V1 Tokens.** `web/src/app.css` and `web/src/lib/tokens.ts` take the spec 5.2 values. `Tokens` gains `sidebar`. `tokens.test.ts` gains a contrast check: `contrast(fg, bg): number` (WCAG relative luminance) exported from `tokens.ts`, and every pair `text`, `muted`, `accent`, `attention` on `surface`, `surface2` and `bg`, and `onAccent` on `accent`, is at least 4.5 in both themes. A failing pair moves its shade, within the role.
- **V2 Components** (all in `web/src/lib/components/`, flat, as today):
  - `Page.svelte`: `{ title: string; note?: string; actions?: Snippet; children: Snippet }`. The surface with the header (h1, the muted note line, actions on the right).
  - `Figures.svelte` `{ children }` and `Figure.svelte` `{ label: string; value: string; tag?: 'Predicted' | 'Estimate'; note?: Snippet }`.
  - `Prompt.svelte`: `{ text: string; action: string; onclick: (e: MouseEvent) => void }`. The button carries `aria-haspopup="dialog"` when it opens a popup (`popup?: boolean` prop).
  - `PageTabs.svelte`: `{ label: string; tabs: { id: string; label: string }[]; current: string }`. Links with `aria-current="page"`, inside `<nav aria-label={label}>`.
  - `Section.svelte`: `{ title: string; id: string; children }`, rendering `<section aria-labelledby>` with an h2.
  - `Popup.svelte`: `{ label: string; wide?: boolean; onclose?: () => void; children }`, exporting `open(from: HTMLElement)` and `close()`. The account menu's dialog, its X and its positioning move here; the account menu, the row menu, the person menu and every prompt's popup use it.
  - `RowMenu.svelte`: `{ label: string; items: { label: string; onclick: () => void; disabled?: boolean; needsConnection?: boolean }[] }`. A "..." button named `label` opening a `Popup` of buttons styled as the menu items are now.
  - Tables are a stylesheet, not a component: `table.data` in `app.css` (header cells, row lines, hover, `td.amt` right-aligned with tabular figures, `td.act` for the menu, the phone stacking of `td.desc .m`).
- **V3 Pure helpers** (Vitest next to each):
  - `web/src/lib/tabs.ts`: `currentTab(url: URL, ids: string[]): string` returns `url.searchParams.get('tab')` when it is in `ids`, else `ids[0]`. `tabHref(url: URL, id: string, ids: string[]): string` returns the path and query with `tab` set, or removed for `ids[0]`, keeping other parameters.
  - `web/src/lib/popup.ts`: `popupPosition(button: { right: number; bottom: number }, viewportWidth: number): { top: number; right: number; maxWidth: number }` returns `top = bottom + 4`, `right = viewportWidth - button.right`, `maxWidth = button.right - 16`.
  - `web/src/lib/accountFigures.ts`: one function per kind returning `FigureData[]` (`{ label; value; tag?; note? }`, `note` a plain string), from the API types the page already loads: `loanFigures`, `savingsFigures`, `cardFigures`, `promotionFigures`, `checkingFigures`. The values and notes are spec 6.2 to 6.6 exactly.
- **V4 Tabs and loading.** Tab links use `data-sveltekit-noscroll` and `data-sveltekit-replacestate`. The account page's `+page.ts` reads `since` and `rate` from the address; it must not rerun on a tab change, which a test checks (Task 5).
- **V5 Shell.** `main` gets `background: var(--bg)` and no max width; `Page` centers the surface at `max-width: 1280px`. The sidebar takes `--sidebar`; its current link takes `--surface2` with `box-shadow: inset 3px 0 0 var(--accent)`; the Groups heading gets a top border, `text-transform: uppercase`, `letter-spacing: 0.08em`, `--text-xs`.
- **V6 Phone navigation.**
  - `nav.ts` `tabs` becomes Overview, Accounts, Add, Finance day, Splits; each `NavItem` gains `icon: 'overview' | 'accounts' | 'add' | 'finance-day' | 'splits'`. `TabBar.svelte` draws the icon above the label from one `Icon.svelte` (`{ name }`, the SVG paths copied from the phone mockup). Add has the class `add`: a 52px accent circle, raised 18px, with no label shown and `aria-label="Add a bill"`. Add keeps today's `?group=` address.
  - The Overview tab shows the waiting count as a badge and names it in its label ("Overview, 3 waiting"). `sidebarReadsWaiting` becomes `readsWaiting(path)`, read on every page change at any width.
  - `TopBar.svelte` (phones only, under 768px): "myFi" and a round button with the person's initial (`aria-label="Your menu"`), opening a `Popup` with the name and three links: Profile, History, Help. The person comes from the `(app)` layout data (`loadMe`).
- **V7 Loan type.**
  - Migration `00011_loan_type.sql`: `alter table account_details add column loan_type text check (loan_type in ('mortgage', 'auto', 'student', 'personal', 'other'))`, a column comment, then `update account_details set loan_type = 'mortgage' where account_id in (select account_id from loan_escrow)`.
  - `accounts.Details` gains `LoanType *string`. `validate(kind)`: a loan accepts nil or one of the five; another kind with a non-nil value is a ValidationError on `loanType`, "Only a loan has a type."; an unknown value on a loan is a ValidationError on `loanType`, "Choose the loan's type.". Details history records it as any other field.
  - `Account` gains `LoanType *string`, read with the account (nil for other kinds and unset loans).
  - OpenAPI: `AccountDetails.loanType` and `Account.loanType`, enum of the five, optional. `just gen`.
  - MCP: the details tool's input and the account readers' output carry `loanType`.
  - Pages: `kindLabel(kind, loanType?)` returns "Mortgage", "Auto loan", "Student loan", "Personal loan", or "Loan" (other or unset). `DetailsForm` gets Type first for a loan, required by the form ("Choose the loan's type."), options in the order Mortgage, Auto, Student, Personal, Other.
- **V8 Account screen.** `accounts/[id]/+page.svelte` keeps loading, the header, the menu, prompts and popups. Each kind's body moves to its own file in the same route directory: `LoanView.svelte`, `SavingsView.svelte`, `CardView.svelte`, `PromotionView.svelte`, `CheckingView.svelte`. Tab ids: `transactions`, `due`, `payments`, `schedule`, `compare`, `promotions`, `plan`.
  - Menu items, in order, each where it applies: Account Settings, Account History, Rate History, Details, Escrow. Details opens `DetailsForm` in the menu popup; Escrow opens `EscrowEditor`, only when `loanType === 'mortgage'`. `AutoConfirmSwitch` moves into Account Settings.
  - Prompts, in order: kind check ("Check this account's kind", button "Check"), predictions ("1 predicted balance to confirm" / "N predicted balances to confirm", button "Review", popup holding today's `PredictionCard` rows), the savings rate warning (its fixed copy, button "Change rate"), an amount due that needs Mark handled ("Mark the <date> payment handled", button "Review", which opens `?tab=due`).
- **V9 Transactions as a table.** `TransactionList.svelte` renders `table.data`: Date, Description (with its note and tags), Amount, and a `RowMenu` named "Actions for <description>, <date>". Its items are today's row buttons, same names and conditions. Comments, Link, the edit form, expected-match notes and link lines open in a full-width row under their row. `web/e2e/helpers.ts` gains `rowAction(scope: Locator, rowName: string, action: string): Promise<void>`, used wherever a test clicked a row button.
- **V10 Copy sweep.** Each page task removes that screen's explanatory sentences and checks the matching help page and `docs/user` page still say how the feature works, adding a line where the screen's sentence was the only place. A help page states steps, not caveats.
- **V11 Order.** Shell and components, loan type, the loan screen, the other account screens, Accounts, Overview, Finance day, the rest, then the clean-up. The loan screen goes first among screens because it is the owner's proof of the system.

## Review Focus

1. **An address with a tab the screen does not have** (a bookmarked `?tab=schedule` on an account that became a card, or a typo). Expected: the default tab, no blank panel. Test: Task 1 `currentTab` cases and Task 5 e2e `unknown tab shows transactions`.
2. **A view-only person on a shared loan.** Expected: no Details, Escrow or Account Settings in the menu; row menus hold only what view rights allow (Comments, no Edit or Delete); no Review prompt for balances. Test: Task 5 e2e `view-only loan shows no edits`.
3. **A mortgage changed to Auto after escrow was saved.** Expected: the Escrow item goes; Schedule keeps the escrow column and the same figures. Test: Task 3 `TestLoanTypeChangeKeepsEscrow` and Task 5 e2e `escrow item only on a mortgage`.
4. **Offline.** Expected: popups and row menus open for reading; Delete, Edit and other actions that need the connection are disabled with the existing offline hint. Test: Task 9 `offline.spec.ts` assertion on a row menu.
5. **Big numbers and long names on a phone** ($1,234,567.89 owed, a 60-character account name). Expected: no sideways scrolling at 390px; values wrap within their figure. Test: Task 5 e2e on the phone projects, `document.scrollingElement.scrollWidth <= innerWidth`.

## File Structure

```
web/src/app.css, web/src/lib/tokens.ts                     V1, table.data (V2)
web/src/lib/tabs.ts, popup.ts, accountFigures.ts           V3
web/src/lib/components/{Page,Figures,Figure,Prompt,PageTabs,Section,Popup,RowMenu,Icon,TopBar}.svelte
web/src/lib/components/{AppShell,Sidebar,TabBar,nav.ts}    V5, V6
internal/db/migrations/00011_loan_type.sql                 V7
internal/accounts/details.go, accounts.go                  V7
api/openapi.yaml, internal/api, internal/mcp               V7
web/src/routes/(app)/accounts/[id]/*View.svelte            V8
web/src/lib/components/TransactionList.svelte              V9
```

---

## Milestone 1: The system

### Task 1: Tokens, components and their logic

**Files:**
- Create: `web/src/lib/tabs.ts`, `tabs.test.ts`, `popup.ts`, `popup.test.ts`; the V2 components
- Modify: `web/src/app.css`, `web/src/lib/tokens.ts`, `tokens.test.ts`, `web/src/routes/(app)/accounts/[id]/+page.svelte` (its menu uses `Popup`)

**Interfaces:**
- Produces: V2 components with their props; `currentTab`, `tabHref`, `popupPosition`, `contrast`; `table.data`.

- [ ] **Step 1: Write the failing tests**
  - `tabs.test.ts`: ids `['transactions', 'due']`: no `tab` gives `transactions`; `?tab=due` gives `due`; `?tab=schedule` and `?tab=` give `transactions`. `tabHref` on `/accounts/7?since=2026-01-01` to `due` is `/accounts/7?since=2026-01-01&tab=due`, and to `transactions` from `?tab=due` is `/accounts/7`.
  - `popup.test.ts`: button `{ right: 374, bottom: 60 }` in 390 gives `{ top: 64, right: 16, maxWidth: 358 }`; `{ right: 1880, bottom: 70 }` in 1920 gives `{ top: 74, right: 40, maxWidth: 1864 }`.
  - `tokens.test.ts`: the V1 contrast pairs, both themes, each at least 4.5; `contrast('#ffffff', '#000000')` is 21.
- [ ] **Step 2:** `cd web && npm exec --no -- vitest run src/lib/tabs.test.ts src/lib/popup.test.ts src/lib/tokens.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Write the helpers, the tokens, the components and `table.data`. Move the account menu onto `Popup` (its e2e must stay green unchanged).
- [ ] **Step 4:** `npm exec --no -- vitest run` and `npm exec --no -- playwright test e2e/accounts.spec.ts e2e/savings.spec.ts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(web): the page system's tokens and components`.

### Task 2: Shell and phone navigation

**Files:**
- Create: `web/src/lib/components/Icon.svelte`, `TopBar.svelte`
- Modify: `AppShell.svelte`, `Sidebar.svelte`, `TabBar.svelte`, `nav.ts`, `web/src/lib/waiting.svelte.ts`, `waiting.test.ts`, `web/e2e/shell.spec.ts`, `.claude/skills/ui-conventions/SKILL.md` (sidebar and phone navigation lines), and every help page and `docs/user` page that tells a phone user to open Profile from the tab bar (on a phone it now opens from the initial at the top right)

**Interfaces:**
- Consumes: `Popup` (Task 1). Produces: `readsWaiting(path: string): boolean` replacing `sidebarReadsWaiting`.

- [ ] **Step 1: Write the failing tests**
  - `shell.spec.ts`, phone projects: the tab bar's links are `['Overview', 'Accounts', 'Add a bill', 'Finance day', 'Splits']` by accessible name (Overview's may end ", 3 waiting"); Accounts is current on `/accounts/<id>`; "Your menu" opens a dialog with links Profile, History, Help, and Profile opens `/profile`. Desktop projects: no "Your menu" button; the sidebar's Groups heading is an h2.
  - `waiting.test.ts`, replacing the `sidebarReadsWaiting` cases: `readsWaiting('/accounts')` true, `readsWaiting('/overview')` and `readsWaiting('/suggestions')` false (they set the count themselves).
- [ ] **Step 2:** Run those tests. Expected: FAIL.
- [ ] **Step 3:** Build V5 and V6.
- [ ] **Step 4:** `npm exec --no -- playwright test e2e/shell.spec.ts` and `vitest run`. Expected: PASS. Screenshots of Overview at 1920x1080 and 390x844, both themes.
- [ ] **Step 5:** Commit: `feat(web): the page surface, the sidebar, and phone navigation`.

## Milestone 2: Loan type

### Task 3: The loan type, end to end

**Files:**
- Create: `internal/db/migrations/00011_loan_type.sql`
- Modify: `internal/accounts/details.go`, `details_test.go`, `accounts.go` (`Account.LoanType`), `internal/db/migrate_test.go` (version 11), `internal/db/constraints_test.go`, `api/openapi.yaml`, `internal/api` (details and account mapping), `internal/mcp/tools_accounts.go`, `tools_accounts_test.go`, `tools_read.go`, `web/src/lib/overview.ts` (`kindLabel`), `overview.test.ts`, `web/src/lib/components/DetailsForm.svelte`, `.claude/skills/money-rules/SKILL.md` (one line: escrow shows only on a mortgage, still counts on any loan)

**Interfaces:**
- Produces: `Details.LoanType *string`; `Account.LoanType *string`; API `loanType` on `AccountDetails` and `Account`; `kindLabel(kind: Kind, loanType?: LoanType | null): string`.

- [ ] **Step 1: Write the failing tests**
  - `TestSetDetailsLoanType`: a loan saves each of the five and reads it back; `nil` is kept; `"boat"` is a ValidationError on `loanType` "Choose the loan's type."; a card with `"auto"` is a ValidationError on `loanType` "Only a loan has a type."; history records the change.
  - `TestLoanTypeChangeKeepsEscrow`: a mortgage with escrow from Jan 1 changed to `auto` keeps its escrow rows and its loan summary's escrow parts unchanged.
  - `TestLoanTypeMigration` (in `internal/db`, migrating to 10, inserting a loan with escrow and one without, then to 11): the first is `mortgage`, the second null. `TestLoanTypeValues`: `'boat'` fails the check.
  - `TestMigrateFromEmpty` expects version 11.
  - MCP: the details tool saves `loanType: "auto"`, and the account read tool returns it.
  - `overview.test.ts`: `kindLabel('loan', 'mortgage')` "Mortgage", `'auto'` "Auto loan", `'student'` "Student loan", `'personal'` "Personal loan", `'other'` "Loan", `null` "Loan"; `kindLabel('card')` unchanged.
- [ ] **Step 2:** `go test ./internal/... && cd web && npm exec --no -- vitest run src/lib/overview.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Build V7. `just gen`. Pass `loanType` to every `kindLabel` caller that has the account.
- [ ] **Step 4:** `just check`. Expected: PASS, no generated-code drift. Restart `just dev`; the demo data's loans read "Loan" until a type is chosen.
- [ ] **Step 5:** Commit: `feat: a loan's type, so only a mortgage offers escrow`.

## Milestone 3: Account screens

### Task 4: Transactions as a table

**Files:**
- Modify: `web/src/lib/components/TransactionList.svelte` and the components it renders per row, `web/e2e/helpers.ts`, every e2e that clicked a row button (accounts, savings, links, expected-match, finance-day, sync, history)

**Interfaces:**
- Consumes: `RowMenu`, `table.data`. Produces: `rowAction(scope, rowName, action)`.

- [ ] **Step 1: Write the failing test:** `accounts.spec.ts` `transactions are a table`: on a manual account, the Transactions region holds a table whose first row's cells read the date, the description with "Added manually", and the amount; "Actions for <description>, <date>" opens a menu with Comments, Link, Edit, Delete; Edit opens the form in the row below; Escape closes the menu.
- [ ] **Step 2:** Run it. Expected: FAIL.
- [ ] **Step 3:** Build V9. Move the existing row-button clicks in e2e onto `rowAction`.
- [ ] **Step 4:** `npm exec --no -- playwright test`. Expected: PASS (the whole suite, since row buttons are everywhere).
- [ ] **Step 5:** Commit: `feat(web): transactions are a table with one menu per row`.

### Task 5: The loan screen

**Files:**
- Create: `web/src/lib/accountFigures.ts`, `accountFigures.test.ts`, `web/src/routes/(app)/accounts/[id]/LoanView.svelte`
- Modify: `accounts/[id]/+page.svelte` (menu items, prompts per V8), `web/src/lib/components/LoanSchedule.svelte`, `PayFasterOrSave.svelte`, `PaymentSplitBar.svelte`, `PredictionCard.svelte`, `EscrowEditor.svelte`, `web/e2e/loan-page.spec.ts`, `promotion-payoff.spec.ts`, help pages `loans` and `manual`, `docs/user` loans and manual pages

**Interfaces:**
- Consumes: Tasks 1, 3, 4. Produces: `FigureData`, `loanFigures(loan: components['schemas']['Loan'], details: components['schemas']['AccountDetails'], today: string): FigureData[]`, the V8 page structure the other views reuse.

- [ ] **Step 1: Write the failing tests**
  - `accountFigures.test.ts` `loanFigures` with the demo car loan (owed 1224040, borrowed 2200000, payment 43033 due 2027-01-05, rate 649, term 60, end 2029-07-05 estimated, 31 payments left, interest to come 108671, paid 273223): labels `['Owed', 'Next payment', 'Rate', 'Paid off', 'Interest']`; values `['$12,240.40', '$430.33', '6.49%', 'Jul 2029', '$1,086.71']`; notes `['of $22,000.00 borrowed', 'Due Jan 5, 2027', '60 months', '31 payments left', '$2,732.23 paid']`; Owed tagged Predicted when the balance is predicted, Paid off tagged Estimate when estimated. A loan that is never paid off at its payment shows Paid off "Never" with note "at this payment".
  - `loan-page.spec.ts`: the figures above in order; the tabs Transactions, Amounts due, Payments, Schedule, Pay faster or save, each setting `?tab=` and Back returning; `unknown tab shows transactions`; no request to `GET /api/v1/accounts/<id>` after the first load when a tab is clicked; `escrow item only on a mortgage` (Type Auto: no Escrow item; Type Mortgage: Escrow opens the editor); predictions prompt "3 predicted balances to confirm", Review opens Confirm and Adjust; `view-only loan shows no edits`; on phone projects no sideways scroll with a 60-character name and owed $1,234,567.89.
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Build `LoanView` per spec 6.3 and V8: the figures, the latest-payment line, prompts, tabs, Schedule's one table of past and coming payments (it absorbs Earlier payments), Payments as a table, Amounts due as a table with Plan payment and Mark handled in the row menu. Remove the loan's explanatory sentences (V10).
- [ ] **Step 4:** `npm exec --no -- playwright test e2e/loan-page.spec.ts e2e/promotion-payoff.spec.ts e2e/accounts.spec.ts` and `vitest run`. Expected: PASS. Screenshots of the car loan at 1920x1080 (dark, light) and 390x844, compared with the mockup.
- [ ] **Step 5:** Commit: `feat(web): the loan screen on the page system`.

### Task 6: Savings, card, 0% promotion and checking screens

**Files:**
- Create: `SavingsView.svelte`, `CardView.svelte`, `PromotionView.svelte`, `CheckingView.svelte` in `accounts/[id]/`
- Modify: `accountFigures.ts` and its test, `InterestChart.svelte` (into a popup from "By month"), `SavingsRate.svelte` (the line becomes the Rate figure with Change), `PromoPlanCard.svelte`, `web/e2e/savings.spec.ts`, `savings-coverage.spec.ts`, `accounts.spec.ts`, help pages `savings`, `promotions`, `bank`, and their `docs/user` pages

**Interfaces:**
- Consumes: Task 5's page structure and `FigureData`. Produces: `savingsFigures`, `cardFigures`, `promotionFigures`, `checkingFigures`.

- [ ] **Step 1: Write the failing tests**
  - `accountFigures.test.ts`: `savingsFigures` for Rainy Day Savings (balance 100000, available 100000, rate 390 since 2026-11-01, interest 2026 1461): labels `['Balance', 'Rate', 'Interest in 2026']`, values `['$1,000.00', '3.90% APY', '$14.61']`, notes `['Available $1,000.00', 'Since Nov 1, 2026', '']` (the Rate and Interest notes carry the Change and By month links in the view). `cardFigures`: Owed, Next due ("Due <date>"), Paid from. `promotionFigures`: Owed, Ends, Pay each month, and Savings cover only when tracked. `checkingFigures`: Balance, and Available only when given.
  - `savings.spec.ts`: no tabs on a savings account; a Transactions heading; Change opens the rate form in a popup; By month opens the chart with Show as table and the year picker; the rate warning shows as a prompt only when it is a warning; "The rate is checked only on a synced account." is gone.
  - `accounts.spec.ts`: a card's tabs Transactions, Amounts due, Payments (and Promotions with a 0% promotion); a checking account has no tabs.
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Build the four views per spec 6.2, 6.4, 6.5, 6.6 and V8. Remove explanatory sentences (V10).
- [ ] **Step 4:** `npm exec --no -- playwright test` and `vitest run`. Expected: PASS. Screenshots of Rainy Day Savings, Rewards Card, Appliance store 0% and Everyday at both sizes.
- [ ] **Step 5:** Commit: `feat(web): savings, card, promotion and checking screens on the page system`.

## Milestone 4: Lists

### Task 7: Accounts and Overview

**Files:**
- Modify: `web/src/routes/(app)/accounts/+page.svelte`, `overview/+page.svelte`, `SyncNowControl.svelte`, `web/src/lib/overview.ts` and its test (group totals), `web/e2e/accounts.spec.ts`, `smoke.spec.ts`, `savings-coverage.spec.ts`

**Interfaces:**
- Produces: `groupTotal(accounts: Account[]): { cents: number; owes: boolean }` in `overview.ts` if no existing helper gives it.

- [ ] **Step 1: Write the failing tests**
  - Accounts e2e: one table per kind present, in the order Cash, Credit cards, Loans, 0% promotions; each heading row shows its total ("$6,684.79", "Owes $1,789.05"); the header holds "Bank sync: <time>, <n> of <m> left today", Sync now and Add account; Personal and Shared and the hidden accounts behave as today.
  - Overview e2e: figures Current balance, Allocated on finance day, Balance after allocation, Critical Debt, Long Term Debt; a "Review 3 suggestions" prompt; 0% promotion warnings and Needs attention items as prompts; the tables below.
  - `overview.test.ts` for any new total helper, with cents and the owes sign.
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Build spec 6.7 and 6.8. Remove explanatory sentences (V10).
- [ ] **Step 4:** Those specs and `vitest run`. Expected: PASS. Screenshots at both sizes, both themes.
- [ ] **Step 5:** Commit: `feat(web): Accounts and Overview on the page system`.

### Task 8: Finance day

**Files:**
- Modify: `web/src/routes/(app)/finance-day/+page.svelte`, `FinanceDayPanel.svelte`, `LookAhead.svelte`, `BudgetForm.svelte`, `PaySourceForm.svelte`, `web/e2e/finance-day.spec.ts`, help `finance-day`, `docs/user` finance day page

- [ ] **Step 1: Write the failing test:** `finance-day.spec.ts`: one tab per panel named for the panel, the first current with no `?tab=`; figures for the lowest point and the balance after this finance day; "12 balances to confirm" prompt whose Review opens Confirm and Adjust; Since the last finance day and Pay before the next finance day are tables; Panel settings and Pay open from the panel's menu; Earlier still works.
- [ ] **Step 2:** Run it. Expected: FAIL.
- [ ] **Step 3:** Build spec 6.9. Tab ids are the panel ids as strings. Remove explanatory sentences (V10).
- [ ] **Step 4:** `npm exec --no -- playwright test e2e/finance-day.spec.ts e2e/expected-match.spec.ts`. Expected: PASS. Screenshots at both sizes.
- [ ] **Step 5:** Commit: `feat(web): Finance day on the page system`.

## Milestone 5: The rest

### Task 9: Every other screen, and Card's removal

**Files:**
- Modify: `splits`, `bills/[id]`, `groups/[id]/settings`, `groups/new`, `add`, `history`, `profile`, `suggestions`, `accounts/new`, `help` and each help page, `admin`, `admin/health`, `admin/log`, `no-access`, and the components they use that import `Card`; their e2e specs; `web/e2e/offline.spec.ts`
- Delete: `web/src/lib/components/Card.svelte`

- [ ] **Step 1: Write the failing tests**
  - `offline.spec.ts`: offline, a row menu opens and its Delete is disabled with the offline hint.
  - `help.spec.ts`: every help page's prose sits on the surface (a `main` region with an h1) and no help page has a line longer than 80 characters' width (check `max-width` in characters on the prose element).
  - A Vitest or lint check `no Card left`: `grep -r "Card.svelte\|<Card" web/src` finds nothing (as a step in `just lint` or a unit test reading the file list).
- [ ] **Step 2:** Run them. Expected: FAIL.
- [ ] **Step 3:** Move each screen onto `Page`, `Section` and `table.data` (spec 6.10). Profile's sections sit in two columns at 1600px and up. Remove explanatory sentences (V10). Delete `Card.svelte`.
- [ ] **Step 4:** `just check` and `just e2e`. Expected: PASS. Screenshots of each screen at both sizes.
- [ ] **Step 5:** Commit: `feat(web): every screen on the page system; Card is gone`.

### Task 10: Conventions and the earlier designs

**Files:**
- Modify: `.claude/skills/ui-conventions/SKILL.md` (spec section 8: the Cards pattern replaced by the page system, the phone navigation, the tab and row-menu rules), `docs/superpowers/specs/2026-12-11-myfi-design.md` section 7 (a line pointing to the page system design for colours and desktop first), `CLAUDE.md` (Status line for the page system)

- [ ] **Step 1:** Write the changes; no code.
- [ ] **Step 2:** `just lint` (it builds the user guide). Expected: PASS.
- [ ] **Step 3:** Commit: `docs: conventions and designs follow the page system`.
