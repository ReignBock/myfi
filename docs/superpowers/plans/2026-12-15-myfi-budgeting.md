# myFi Phase 4 (Budgeting and the Finance Day) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship the finance-day screen. Each person works it top to bottom on each finance day: confirm balances, see money in and out and spending against a spending amount, see what to pay before the next finance day, and read a 12-month look-ahead with its lowest point. Budgets come in panels, one per group of people who share accounts.

**Architecture:** A new pure package `internal/budget` holds the money math: finance-day periods, what counts as spending, schedule expansion, and the look-ahead. It has table tests before anything shows it. `internal/accounts` gains the stored parts (budgets, spending amounts, pay sources, the expected-transaction repeat, "paid from" accounts, budget history) and assembles a finance day from the services that exist. One API read returns a whole finance day. A few writes change budgets and pay sources. Two MCP tools cover them. The pages add a Finance day screen.

**Tech Stack:** as phase 3 (Go 1.27, pgx v5, goose, oapi-codegen strict server, MCP Go SDK, SvelteKit, Vitest, Playwright).

**Spec:** `docs/superpowers/specs/2026-12-15-myfi-budgeting-design.md`, building on the three earlier designs in the same directory.

## Global Constraints

- Everything in the earlier plans' Global Constraints still holds: integer cents, no em-dashes or emoji, made-up test people (Jordan, Casey, Riley), "finance day" as the only name for the concept, nothing specific to the owner's home setup in the repository.
- Read `.claude/skills/money-rules/SKILL.md` before any task that touches amounts. Transactions and balances keep the bank's sign (positive is money into the account). Spending amounts, pay amounts and amounts due are positive.
- Totals are USD only, and hidden accounts are left out, as in the overview.
- Every predicted or expected value is labeled as such in the API (`predicted: true` or `expected: true`) and on the pages (design anti-goal).
- A panel is visible to exactly the people who can see its accounts. A person never sees another person's Mine panel, and never sees an account that was not shared with them (design section 7).
- Every new operation gets an MCP tool or an `internal/mcp/excluded.go` entry with a reason. `TestEveryOperationHasAToolOrAReason` enforces it.
- Every budget change is recorded in history, with the AI mark when made through MCP.

## Decisions this plan makes

These settle the design's builder's calls. Each is a Claude's call the owner may revisit.

- **B1 Panel identity:** a panel is identified by its member set: the sorted person IDs who can see its accounts (the owner plus everyone in `account_shares`). Mine is the set of one. A `budgets` row is keyed by that set (`members bigint[]`, unique) and created the first time someone saves a setting for it. A panel without a row has no spending amount and no default paying account.
- **B2 Panel edit rights:** a person can change a panel when they own or have edit rights on every account in it. Otherwise they view it.
- **B3 Spending amount history:** `budget_amounts(budget_id, from_on date, amount_cents)`. A change writes a row whose `from_on` is the start of the editor's current finance-day period, replacing any row with the same date. A period uses the row with the latest `from_on` on or before its start. Past finance days therefore use the amount in effect then.
- **B4 Pay sources:** `pay_sources(id, account_id, name, amount_cents > 0, schedule, day1, day2, start_on, stopped_on null)`. `schedule` is `weekly`, `biweekly`, `semimonthly` (day1 and day2) or `monthly` (day1). Days 29 to 31 clamp to the month end, like finance days. Pay is used only in the look-ahead; step 2 uses real transactions.
- **B5 Expected repeat:** `transactions.repeat` in (`none`, `monthly`, `yearly`), default `none`, allowed only on `source = 'expected'`. A yearly expected transaction on Feb 29 falls on Feb 28 in other years. Accepting an expected-match suggestion keeps today's behaviour for `none` (delete) and moves a repeating one to its next date. **Mark handled** (new) does the same without a match. Both write account history (`expected.matched` exists; `expected.handled` is new).
- **B6 Matched actuals:** `transactions.budget_bill boolean not null default false`. Accepting an expected match sets it on the real transaction, so step 2 counts it as a bill, not spending.
- **B7 Paid from:** `account_details.paid_from_account_id null` for cards, loans and promotions. `budgets.default_account_id null`. `recurring_paid_from(recurring_bill_id, person_id, account_id)` holds the payer's pick for a recurring bill. Every paid-from account must be checking or savings that the person can edit.
- **B8 What counts (step 2), for the panel's accounts, posted transactions only, in the period:**
  - In: positive amounts. Out: negative amounts.
  - Left out of both: either side of a `transfer_pairs` row whose two accounts are both in the panel, and expected rows.
  - Spending: negative amounts, except payment-linked transactions (`payment_links`), bill-linked transactions (`bill_links`), `budget_bill` transactions, and the out side of any transfer pair.
  - Bills: the panel members' shares of split bills dated in the period whose paying account is in the panel (B10), plus `budget_bill` transactions.
  - Possible transfers: an unlinked negative and an unlinked positive transaction of the same absolute amount, at most 3 days apart (`transferDays`), on two accounts the viewer can edit. They are listed, and they still count until linked.
  - Possible bill payments: an unlinked negative transaction in the panel whose absolute amount equals the expected or actual amount of an unlinked split bill the viewer is in, dated at most 7 days apart. Listed the same way.
- **B9 Look-ahead rule (design section 5):** start balance is the panel's cash today (checking and savings, `Predicted` carried). Daily for 365 days from the finance day: add pay on its dates; apply expected transactions (repeats expanded) on their dates with their own sign, and an overdue one (date passed, unmatched, not handled) on the first day; subtract loan and promotion payments on each due date from their details; subtract card amounts due that are already known (`dueItems` today) on their due dates; subtract the spending amount on the first day of each period. Future card charges are never subtracted again: they are the spending amount. Split bills follow B10.
- **B10 Split bills in a panel:** a bill's paying account is the account of its linked transaction, else the payer's `recurring_paid_from` pick, else the payer's Mine panel default account. In the look-ahead, a panel whose account pays a bill subtracts the full amount on the bill date; a panel whose members are in the bill but do not pay it subtracts their shares on the bill date (an approximation of settling up). Future bills come from active recurring bills.
- **B11 Lowest point:** the lowest combined balance in the 365 days. Ties take the earliest day. Its cause is the largest subtraction on that day. Per-account lines report the same for each account.
- **B12 API shape:** `GET /finance-day?on=YYYY-MM-DD` (`getFinanceDay`, `on` defaults to the current finance day) returns every panel the actor can see with steps 1 to 4. The look-ahead is reported at each of the viewer's finance days, plus the lowest point. `PUT /budgets` (`setBudget`, body `{members, spendingAmountCents, defaultAccountId}`). `POST /accounts/{id}/pay-sources` (`addPaySource`), `PUT /pay-sources/{id}` (`updatePaySource`), `DELETE /pay-sources/{id}` (`removePaySource`). `POST /transactions/{id}/handled` (`markExpectedHandled`). `PUT /recurring-bills/{id}/paid-from` (`setRecurringPaidFrom`). `GET /budgets/history?members=` (`listBudgetHistory`). `addExpected` and `updateEntry` gain `repeat`. `setAccountDetails` gains `paidFromAccountId`. All carry tag `accounts`, bearer `read:accounts` or `write:accounts`, and `session`.
- **B13 History:** `budget_history(id, budget_id, actor_id, via_ai, at, action, before, after)`. Actions: `budget.amount`, `budget.default`, `pay.added`, `pay.updated`, `pay.removed`, `recurring.paidfrom`. Profile Changes also lists the actor's Mine panel rows.
- **B14 MCP:** `get_finance_day` (read: `getFinanceDay`, `listBudgetHistory`) and `save_budget` (write, `action` enum: `set`, `add_pay`, `update_pay`, `remove_pay`, `recurring_paid_from`; ops `setBudget`, `addPaySource`, `updatePaySource`, `removePaySource`, `setRecurringPaidFrom`). `markExpectedHandled` joins `save_entry` as action `handled`. The tool count becomes 27.
- **B15 Screen:** route `(app)/finance-day` with `?on=`. Panels are stacked, Mine first, then shared panels by member count, then by name. The overview's "Due by finance day" heading links to it. The nav gains "Finance day" after Overview. The look-ahead is an SVG line (no inline styles, CSP) with a per-account select.

## Review Focus

1. **A card purchase and the card payment in one period:** Jordan buys $80 on the card, then pays the card $80 from checking. Expected: spending $80 once; the payment is not spending. Test: Task 2 `TestCardPurchaseAndPaymentCountOnce`.
2. **An account's sharing changes:** Jordan shares the savings account with Casey. Expected: it leaves Jordan's Mine panel and joins the Jordan and Casey panel with its pay sources. Mine keeps its own spending amount. Test: Task 3 `TestSharingMovesAccountBetweenPanels`.
3. **Finance days at month ends:** finance days on the 15th and 31st, and a yearly expected bill on Feb 29. Expected: periods and the bill land on Feb 28 in 2027 with no gap or double count. Test: Task 2 table cases.
4. **A shared panel seen by two people with different finance days:** Casey's days are the 1st and 15th, Jordan's the 5th. Expected: each sees the panel cut into their own periods. The spending amount and the lowest point are the same panel, with no error. Test: Task 4 `TestSharedPanelUsesViewerFinanceDays`.
5. **Someone who cannot see an account:** Riley, in the split group but not shared the joint account, opens the finance day. Expected: no joint panel, and no joint account transactions in possible bill payments. Test: Task 4 `TestPanelsArePrivate`.

## Branches

One pull request per milestone, pushed one at a time after the previous one merges. Titles use `feat:`.

| Milestone | Branch | Tasks |
|---|---|---|
| 1 Budget core | `budget-core` (carries the design and this plan) | 1 to 4 |
| 2 Finance day screen | `finance-day` | 5 to 8 |

## File Structure

```
internal/db/migrations/00005_budget.sql   budgets, budget_amounts, pay_sources, budget_history, recurring_paid_from, transactions.repeat and budget_bill, account_details.paid_from_account_id
internal/budget/                          pure: periods, schedules, spending, look-ahead, lowest point
internal/accounts/budget.go               panels, settings, pay sources, paid from, history
internal/accounts/financeday.go           assembles a finance day (steps 1 to 4)
internal/accounts/expected.go, suggest.go repeat, handled, matched actuals
internal/api/budget.go                    the B12 operations
internal/mcp/tools_budget.go              get_finance_day, save_budget
web/src/routes/(app)/finance-day          the screen; lib/financeDay.ts with Vitest
web/src/routes/(app)/help/finance-day, docs/user/src/budget/finance-day.md
```

---

## Milestone 1: Budget core

### Task 1: Schema

**Files:**
- Create: `internal/db/migrations/00005_budget.sql`
- Modify: `internal/db/migrate_test.go` (expected version 5), `internal/admin/admin.go` (`hasDataSQL` names the new tables that reference people), and `TestHasDataSQLNamesEveryRestrictingTable` stays green

**Interfaces:**
- Produces the tables and columns in B1, B3 to B7 and B13, with checks: `budgets.members` sorted, distinct, non-empty; `budget_amounts.amount_cents >= 0`; `pay_sources` day checks per schedule; `transactions.repeat <> 'none'` only when `source = 'expected'`.

- [ ] **Step 1:** Write `TestMigrateFromEmpty` expecting version 5. Write `TestRepeatOnlyOnExpected` (an insert of a synced row with `repeat = 'yearly'` fails) and `TestPaySourceDayChecks` (`monthly` with `day1 = 0` fails, `semimonthly` without `day2` fails).
- [ ] **Step 2:** `go test ./internal/db ./internal/admin`. Expected: FAIL.
- [ ] **Step 3:** Write the migration.
- [ ] **Step 4:** `go test -race ./internal/db ./internal/admin`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(db): budgets, pay sources, and expected repeats`.

### Task 2: Budget math (`internal/budget`)

**Files:**
- Create: `internal/budget/doc.go`, `period.go`, `schedule.go`, `spending.go`, `lookahead.go`, and a `_test.go` for each

**Interfaces:**
- `type Period struct{ Start, End time.Time }` (End is the day before the next finance day). `PeriodOf(day time.Time, d financeday.Days) (Period, bool)` and `Next(p Period, d financeday.Days) Period`. Add `financeday.Next(after time.Time, d Days) time.Time` (first finance day strictly after) with its own tests.
- `type Schedule struct{ Kind string; Day1, Day2 int; Start time.Time; Stop *time.Time }`. `(Schedule) Dates(from, to time.Time) []time.Time`. `Repeat(on time.Time, kind string, from, to time.Time) []time.Time` for expected repeats (B5).
- `type Tx struct{ ID int64; AccountID int64; On time.Time; Amount money.Cents; Payment, BillLinked, BudgetBill, TransferInPanel, TransferOut bool }`. `Summarize(txs []Tx, shares money.Cents) Summary`, with `Summary{In, Out, Spending, Bills money.Cents}`, per B8.
- `type Item struct{ AccountID int64; On time.Time; Amount money.Cents; Label string; Expected bool }` (signed: positive adds). `LookAhead(start map[int64]money.Cents, items []Item, from time.Time, days int) Result`, with `Result{Points []Point; Lowest Point; ByAccount map[int64][]Point; LowestByAccount map[int64]Point}` and `Point{On time.Time; Balance money.Cents; Cause string}`, per B9 and B11.

- [ ] **Step 1:** Write table tests:
  - Periods with finance days `{1, 15}`, `{31}` and `{15, 31}`, across February 2027 and 2028.
  - `Dates` for each schedule kind, including biweekly across a year end, and semimonthly `{15, 31}` in February.
  - `Repeat` yearly from 2028-02-29 gives 2029-02-28.
  - `TestCardPurchaseAndPaymentCountOnce` (Review Focus 1).
  - `TestTransferInsidePanelLeftOut`.
  - `TestBillLinkedIsBillNotSpending`.
  - `TestLookAheadLowestPointAndCause`: start $1,000; pay $500 on the 1st and 15th; car insurance -$1,200 on Aug 2; spending amount $700 per period. The lowest point is on Aug 2 with cause "car insurance". Use exact cents.
  - `TestLookAheadTiesTakeEarliest`.
- [ ] **Step 2:** `go test ./internal/budget ./internal/financeday`. Expected: FAIL.
- [ ] **Step 3:** Implement with integer cents only.
- [ ] **Step 4:** `go test -race ./internal/budget ./internal/financeday`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(budget): periods, schedules, spending, and the look-ahead`.

### Task 3: Budgets, pay sources, repeats, paid from (`internal/accounts`)

**Files:**
- Create: `internal/accounts/budget.go`, `budget_test.go`
- Modify: `expected.go`, `manual.go` (`EntryInput.Repeat`), `suggest.go` (`matchExpected`, B5 and B6), `details.go` (`PaidFromAccountID`), `profile.go` (Profile Changes includes Mine panel rows), `history.go`

**Interfaces:**
- `type Panel struct{ Members []money.PersonID; MemberNames []string; Accounts []Account; CanEdit bool; SpendingAmount *money.Cents; DefaultAccountID *int64; PaySources []PaySource }`.
- `(*Service).Panels(ctx, actor money.PersonID) ([]Panel, error)`, ordered per B15.
- `SetBudget(ctx, actor, members []money.PersonID, amount *money.Cents, defaultAccount *int64) error` (B2, B3).
- `AddPaySource(ctx, actor, accountID int64, in PaySourceInput) (PaySource, error)`, `UpdatePaySource(ctx, actor, id int64, in PaySourceInput) (PaySource, error)`, `RemovePaySource(ctx, actor, id int64) error`. Edit rights on the account.
- `MarkExpectedHandled(ctx, actor, txID int64) error` (B5).
- `SetRecurringPaidFrom(ctx, actor, recurringID int64, accountID *int64) error`. Only the recurring bill's payer.
- `BudgetHistory(ctx, actor, members []money.PersonID, before int64, limit int) ([]HistoryEntry, error)`. Only panel members.
- Each change writes the B13 action in its transaction.

- [ ] **Step 1:** Write:
  - `TestPanelsGroupByMembers`: Jordan owns checking (unshared), savings shared with Casey, and joint checking shared with Casey and Riley. Jordan sees three panels; Casey sees two shared panels plus her own Mine.
  - `TestSharingMovesAccountBetweenPanels` (Review Focus 2).
  - `TestPanelEditNeedsEditOnEveryAccount` (B2).
  - `TestSpendingAmountFromCurrentPeriod` (B3).
  - `TestPaySourceRightsAndHistory`.
  - `TestRepeatingExpectedMovesOnMatch`.
  - `TestHandledOneOffDeletesRepeatingMoves`.
  - `TestMatchSetsBudgetBill`.
  - `TestPaidFromMustBeEditableCash`.
  - `TestRecurringPaidFromOnlyPayer`.
  - `TestBudgetHistoryIsPrivate`.
  - `TestProfileChangesIncludeMineBudget`.
- [ ] **Step 2:** `go test ./internal/accounts`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): budget panels, pay sources, expected repeats, and paid-from accounts`.

### Task 4: Assemble a finance day (`internal/accounts`)

**Files:**
- Create: `internal/accounts/financeday.go`, `financeday_test.go`
- Modify: `internal/splits` (an exported reader of a person's split bills with shares and payer for a date range, used here), `internal/accounts/service.go` wiring if needed

**Interfaces:**
- `(*Service).FinanceDay(ctx, actor money.PersonID, on *time.Time) (FinanceDay, error)`. With no finance days set it returns `FinanceDay{FinanceDaysSet: false}` and nothing else.
- `type FinanceDay struct{ On time.Time; Period budget.Period; Next time.Time; FinanceDaysSet bool; Panels []PanelDay }`.
- `type PanelDay struct{ Panel; Confirm []Prediction; Summary budget.Summary; SpendingAmount *money.Cents; PossibleTransfers []TxPair; PossibleBillPayments []BillCandidate; ToPay []PayItem; LookAhead budget.Result }`.
- `PayItem` covers amounts due (`Due`), split bill shares, expected transactions in the coming period (with `Overdue` for passed unmatched ones), each with `Covered` where phase 2 defines it.
- `splits.(*Service).BillsFor(ctx, person money.PersonID, from, to time.Time) ([]PersonBill, error)` with `PersonBill{Bill; Shares []money.Share}`, including future bills from active recurring bills up to `to`.

- [ ] **Step 1:** Write:
  - `TestFinanceDayStepsFromSeed`: Jordan with finance days `{1, 15}`, a manual card with a prediction waiting, checking with $2,850 in and a mix of spending, a card payment and a linked rent bill. Assert the exact `Summary`, the `Confirm` list, and the `ToPay` items.
  - `TestSharedPanelUsesViewerFinanceDays` (Review Focus 4).
  - `TestPanelsArePrivate` (Review Focus 5).
  - `TestPossibleTransferListedAndStillCounted`.
  - `TestPossibleBillPaymentListed`.
  - `TestOverdueExpectedStaysInToPay`.
  - `TestPastFinanceDayUsesAmountThen`.
  - `TestLookAheadPaysSplitBillPerB10`: the payer's panel subtracts $2,000 rent; the other member's panel subtracts their $1,000 share.
  - `TestNoFinanceDays`.
- [ ] **Step 2:** `go test ./internal/accounts ./internal/splits`. Expected: FAIL.
- [ ] **Step 3:** Implement. Gather with the existing readers (`listAccounts`, `Predictions`, `dueItems`, links), then call `internal/budget`. No new money math here.
- [ ] **Step 4:** `go test -race ./internal/accounts ./internal/splits` and `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): the finance day`.

## Milestone 2: Finance day screen

### Task 5: API

**Files:**
- Modify: `api/openapi.yaml`; create `internal/api/budget.go`, `budget_test.go`; modify `internal/api/accounts.go` (repeat, paid from, handled); regenerate with `just gen`

**Interfaces:**
- The B12 operations. Amounts are cents in the API, as elsewhere. `FinanceDay` JSON mirrors Task 4's types, with `predicted` and `expected` flags on every value that needs one.

- [ ] **Step 1:** Write `TestFinanceDayEndpoint`, `TestSetBudgetNeedsEditOnPanel` (403), `TestPaySourceCRUD`, `TestExpectedRepeatRoundTrip`, `TestMarkExpectedHandled`, `TestRecurringPaidFrom`, `TestBudgetHistoryEndpoint`, and confirm `TestAccountsPolicies` covers the new operations.
- [ ] **Step 2:** `go test ./internal/api`. Expected: FAIL.
- [ ] **Step 3:** Edit the OpenAPI file, run `just gen`, and implement. Mark `TestEveryOperationHasAToolOrAReason` with `t.Skip("Task 6 adds the budget tools")`; Task 6 removes the skip.
- [ ] **Step 4:** `go test -race ./internal/api`, then `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(api): the finance day, budgets, and pay sources`.

### Task 6: MCP tools

**Files:**
- Create: `internal/mcp/tools_budget.go`, `tools_budget_test.go`
- Modify: `internal/mcp/registry.go`, `tools_accounts.go` (`save_entry` gains action `handled`, `repeat`; `update_account` details gain `paid_from_account_id`)

**Interfaces:**
- B14. Amounts are dollar strings; `repeat` and `action` are schema enums. `get_finance_day` takes optional `on` (YYYY-MM-DD) and returns panels with the look-ahead's finance-day points and lowest point.

- [ ] **Step 1:** Write one test per tool and action, each checking the change, `via_ai` on its history row, and a refusal. Also `TestGetFinanceDayMatchesAPI` (same panel totals as the API for the same seed). `TestEveryWriteToolRefused` and `TestWriteToolHints` pick up `save_budget`. Update the tool count to 27. Remove the Task 5 skip from `TestEveryOperationHasAToolOrAReason`.
- [ ] **Step 2:** `go test ./internal/mcp`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(mcp): finance day and budget tools`.

### Task 7: The finance-day screen

**Files:**
- Create: `web/src/routes/(app)/finance-day/+page.svelte`, `+page.ts`, `web/src/lib/financeDay.ts` with Vitest, `web/src/lib/components/FinanceDayPanel.svelte`, `LookAhead.svelte`, `BudgetForm.svelte`, `PaySourceForm.svelte`, `web/e2e/finance-day.spec.ts`
- Modify: `web/src/lib/components/nav.ts`, `web/src/routes/(app)/overview/+page.svelte` (B15 link)

**Interfaces:**
- The checklist per panel (design section 6), with the steps in order. Possible transfers and bill payments use the existing link actions. Each panel has its settings (spending amount, default paying account, pay sources) behind an Edit button shown only when `canEdit`. The look-ahead line shows finance-day points, marks the lowest point with its date and cause, and has a select for each account. Read the dataviz skill before the chart.

- [ ] **Step 1:** Write Vitest for `financeDay.ts` (step ordering, labels "Predicted" and "Expected", lowest-point text such as "$318.00 on Aug 2: car insurance"). Write e2e: `finance day shows the four steps`, `confirming a balance on the finance day updates it`, `setting a spending amount shows spending against it`, `a view-only person cannot edit a shared panel`, and `adding a yearly expected bill moves the lowest point`.
- [ ] **Step 2:** `just test-web` and `just e2e`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `just check` and `just e2e`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(web): the finance-day screen`.

### Task 8: Account bits, help, and docs

**Files:**
- Modify: the account page's expected-transaction form (repeat, Mark handled), `DetailsForm.svelte` (paid from), the recurring bill settings (paid from, payer only), `web/src/routes/(app)/help/+page.svelte`; create `web/src/routes/(app)/help/finance-day/+page.svelte`, `docs/user/src/budget/finance-day.md`; modify `docs/user/src/SUMMARY.md`, `docs/user/src/accounts/manual.md` (expected repeat), `README.md`, `CLAUDE.md` (status, package map with `internal/budget`), and the first design's section 8 phase list per the budgeting design's section 11

**Interfaces:**
- Help and the user guide change together and agree. They are instructions only.

- [ ] **Step 1:** Write e2e `a yearly expected transaction repeats after it is marked handled` and `paid-from appears on card details`. Extend the help e2e for the new page.
- [ ] **Step 2:** `just e2e`. Expected: FAIL.
- [ ] **Step 3:** Implement and write the docs.
- [ ] **Step 4:** `just check`, `just e2e`, and `just site`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(web): expected repeats, paid-from accounts, and finance-day help`.
