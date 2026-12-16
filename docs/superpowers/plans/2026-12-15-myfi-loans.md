# myFi Phase 6 (Loans) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Each 0% promotion gets a payoff plan (a payoff date X days before it ends, paid as one amount due), a back-interest figure, and a yellow warning at the top of Needs attention. Each fixed-rate loan gets a page with every payment split into principal, interest and escrow, interest paid and still to come, a whole-loan chart, and a pay-faster-or-save comparison.

**Architecture:** Pure money math (back-interest, the amortization schedule, savings growth, the comparison) goes in `internal/money/loan.go` with table tests first. `internal/accounts` stores the new settings (migration 00007), works out promotion plans and the payoff amount due, adds promotion warnings to Needs attention, applies escrow to manual loan predictions and the look-ahead, and builds the loan summary. Four new API operations, one new MCP read tool, and the existing write tools carry it. The pages add a promotion plan card, the warning, and a loan section on the account screen.

**Tech Stack:** as phase 5 (Go 1.27, pgx v5, goose, oapi-codegen strict server, MCP Go SDK, SvelteKit, Vitest, Playwright).

**Spec:** `docs/superpowers/specs/2026-12-15-myfi-loans-design.md`, building on the five earlier designs in the same directory.

## Global Constraints

- Everything in the earlier plans' Global Constraints still holds: integer cents, no em-dashes or emoji, made-up test people (Jordan, Casey, Riley), nothing specific to the owner's home setup in the repository.
- Read `.claude/skills/money-rules/SKILL.md` before any task that touches amounts. Balances keep the bank's sign (owed is negative); amounts due, splits and interest are positive cents.
- Every estimate is labeled as one on screen and carries an `estimated` or `predicted` flag in the API (design anti-goal "a figure that looks exact but is not").
- A promotion warning cannot be dismissed before its end date (design anti-goal "a missed 0% cutoff").
- Monthly interest is `money.MonthlyInterest` (round half up of `owed * rate / 120000`). Back-interest is `round_half_up(purchase * rate * days / 3650000)` with days from purchase date to end date (design section 7).
- The three split colors are fixed: principal `#257de0`, interest `#f47230`, escrow `#00b894` on light; dark steps `#338ced`, `#e76624`, `#00a888`. Every segment has a text label or legend entry. Validated with the dataviz validator in the design conversation (adjacent CVD Delta E 12.6, contrast WARN, so labels are required).
- Every new operation gets an MCP tool or an `internal/mcp/excluded.go` entry with a reason. Every settings change is recorded in account history, with the AI mark when made through MCP.
- Help page and user guide change together, as instructions only.

## Decisions this plan makes

These settle the design's builder's calls. Each is a Claude's call the owner may revisit.

- **L1 Storage** (migration `00007_loans.sql`):
  - `promotions` gains `purchase_cents bigint null check (> 0)`, `payoff_days int null check (between 1 and 1095)`, `lender_back_interest_cents bigint null check (> 0)`.
  - `account_details` gains `purchase_on date null`, `purchase_cents bigint null check (> 0)`, `payoff_days int null check (between 1 and 1095)`, `lender_back_interest_cents bigint null check (> 0)` (promotion accounts only), and `original_cents bigint null check (> 0)`, `first_payment_on date null` (loans only).
  - New `loan_escrow(id bigserial primary key, account_id bigint not null references accounts on delete restrict, from_on date not null, amount_cents bigint not null check (amount_cents > 0), unique (account_id, from_on))`.
  - New `promotion_dismissals(id bigserial primary key, person_id bigint not null references people on delete restrict, account_id bigint not null references accounts on delete restrict, promotion_id bigint null references promotions on delete cascade, at timestamptz not null default now())` with a unique index on `(person_id, account_id, coalesce(promotion_id, 0))`. `internal/admin` `hasDataSQL` names it.
  - Columns are nullable because no install exists and earlier rows have none; the inputs below say which are required.
- **L2 Settings writes:**
  - `PromotionInput` gains `PurchaseCents money.Cents` (required, 1 to 99,999,999,999), `PayoffDays *int`, `LenderBackInterestCents *money.Cents`.
  - New `UpdatePromotion(ctx, actor, accountID, promotionID int64, in PromotionUpdate) error` with `PromotionUpdate{PurchaseCents, LenderBackInterestCents *money.Cents; PayoffDays *int; ClearPayoffDays, ClearLender bool}`. Edit rights. History action `promotion.changed` with before and after.
  - `Details` gains `PurchaseOn *time.Time`, `PurchaseCents`, `LenderBackInterestCents *money.Cents`, `PayoffDays *int` (promotion accounts only) and `OriginalCents *money.Cents`, `FirstPaymentOn *time.Time` (loans only). Other kinds giving them is the existing "does not take this field" ValidationError. The payoff date before the purchase date is a ValidationError on `payoffDays`.
  - Escrow: `SetEscrow(ctx, actor, accountID int64, fromOn time.Time, amount money.Cents) error` (adds or replaces the amount for that date) and `RemoveEscrow(ctx, actor, accountID int64, fromOn time.Time) error`. Loans only (else ValidationError on `fromOn`), edit rights. History `escrow.set` and `escrow.removed`.
- **L3 Escrow on a day:** `escrowOn(list, day)` is the amount of the latest entry with `from_on <= day`, else the earliest entry's amount, else 0. Payment to the loan = payment minus escrow, never below 0.
- **L4 Promotion plan** (`type PromoPlan` in `internal/accounts/promoplan.go`), for a promotion account (`PromotionID` nil) or a promotion inside a card:
  - `PayoffOn = EndOn - PayoffDays days`, nil when no `PayoffDays`.
  - `Remaining` (positive, owed) today: a promotion inside a card uses `remainingOn`; a promotion account uses `owedOn`. With no balance, `purchase - payments linked on or after the purchase date`, and `Predicted` true.
  - `PayoffAmount`: `Remaining` minus the payment on each due date after today and before `PayoffOn`, never below 0. `Predicted` is true when any payment was taken off.
  - `NeedsPayoff`: `PayoffOn` set and `PayoffAmount > 0`. When payments alone reach 0 before `PayoffOn`, false (design section 3).
  - `WarnFrom`: 30 days before `PayoffOn`, or before `EndOn` with no `PayoffDays`. Constant `promoWarnDays = 30`.
  - `BackInterest`: the lender's figure when set (`FromLender` true), else `money.BackInterest(purchase, postPromoRate, purchaseOn, endOn)`; nil without a purchase amount.
  - `Ended`: `EndOn` before today.
- **L5 The payoff as an amount due:**
  - `Due` gains `PromotionID *int64` and `Payoff bool`.
  - A promotion account: due dates before `PayoffOn` keep the payment; one payoff item is dated `PayoffOn` with `Amount = PayoffAmount` worked out on `PayoffOn`; due dates on or after `PayoffOn` have none.
  - A promotion inside a card: `cardAmount` counts the promotion only for due dates before its `PayoffOn` (or on or before its end date without one), and one card `Due` with `PromotionID` and `Payoff` is dated `PayoffOn`.
  - `dueDates` lists `PayoffOn` like any due date it covers, so coverage, Handled and Overdue work unchanged. Payments go to the oldest item first, as today.
  - The look-ahead adds a payoff item (`Kind budget.ItemDue`, label "<name> payoff") for each plan whose `PayoffOn` is after the last listed due date and within the look-ahead; future regular payments of a promotion account stop at `PayoffOn`.
  - A payoff has its own handled mark, apart from a regular due date on the same day: `due_handled` gains `payoff` and `promotion_id` (in `00007`), and `MarkHandled` takes a `DueItem{Payoff, PromotionID}`. `Due` also gains `PromotionName` (API `promotionName`, MCP `promotion_name`) for a promotion inside a card, and the payoff item shows it.
  - Milestone 1 ruling, narrowed by the re-review: a card promotion's payoff item marked handled pays the promotion off, because card payments cannot otherwise reach a promotion. Coverage by linked payments does not count: payments go to the oldest item first, so a routine card payment can cover the payoff item. `PromoPlan.PayoffPaid` is true, `PayoffAmount` is 0, and from `PayoffOn` `Remaining` is 0, predicted, until a balance confirmed on or after `PayoffOn` says otherwise.
- **L6 Warnings:**
  - `Attention` gains kind `promotion` and fields `PromotionID *int64`, `Amount money.Cents`, `PayoffOn`, `EndOn *time.Time`, `BackInterest *money.Cents`, `FromLender`, `Ended bool`.
  - `NeedsAttention` adds one per promotion on every account the actor can see when today is on or after `WarnFrom` and the remaining balance is above 0. Promotion warnings sort before every other kind, soonest `PayoffOn` (else `EndOn`) first. `At` is `WarnFrom`.
  - `Amount` is `PayoffAmount`, or `Remaining` once `PayoffOn` has passed or there is none.
  - Milestone 1 ruling: without payoff days the warning shows from `WarnFrom` while any balance remains (`Remaining` above 0), even when the payments are predicted to clear it by the end date. This amends design section 3's no-warning sentence, which the owner answered for the case with payoff days set. The plan card then says "No payoff date set" for the payoff amount.
  - `DismissPromotionWarning(ctx, actor, accountID int64, promotionID *int64) error`: view rights are enough; before the end date it is a ConflictError "This warning stays until the promotion ends."; it hides the warning for that person only.
- **L7 Escrow in predictions and the look-ahead:** `readMoves` takes `escrowOn(payment day)` off each payment to a manual loan (positive move), never below 0. The look-ahead's future loan payments lower `owed` by the payment minus escrow; a loan's amount due is `min(payment, owed + escrowOn(due))`.
- **L8 Loan math** (`internal/money/loan.go`):
  - `BackInterest(purchase Cents, rate RateBP, from, to time.Time) (Cents, error)`.
  - `type PaymentSplit struct{ Principal, Interest, Escrow Cents }` and `Schedule(owed Cents, rate RateBP, toLoan Cents, maxMonths int) ([]PaymentSplit, error)` (`PaymentSplit`, because `money.Split` is the bill split): each month interest is `MonthlyInterest(owed)`, principal is `min(toLoan - interest, owed)`; stops when owed is 0. `ErrNeverPaid` when `toLoan <= MonthlyInterest(owed)` in the first month; `maxMonths` is 1200. Escrow is left 0 for the caller to fill.
  - `SavingsGrowth(deposits []Cents, rate RateBP) (Cents, error)`: each month the balance gains `MonthlyInterest(balance)`, then that month's deposit is added.
  - `Compare(owed Cents, rate RateBP, toLoan, extra Cents, savingsRate RateBP) (Comparison, error)` with `Comparison{BaseMonths, FastMonths int; InterestSaved, SaveSide, FastSide Cents}`. Both sides run `BaseMonths` and spend `toLoan + extra` every month. Save side deposits `extra` every month, plus, in the regular schedule's last month, `toLoan` minus that month's payment (milestone 2 ruling: the unused part of the short last payment is saved too, so the comparison is fair). Fast side deposits nothing while paying; in its last month it deposits `toLoan + extra` minus that month's payment; then `toLoan + extra` every month to `BaseMonths`.
- **L9 Loan summary** (`type LoanSummary` in `internal/accounts/loan.go`, `LoanFor(ctx, actor, accountID int64, extra *money.Cents, savingsRate *money.RateBP) (LoanSummary, error)`), loans with details only, view rights:
  - **Past payments**, one per due date from `FirstPaymentOn` (else the account's creation) through today. A payment is the linked payments and hand-entered positive transactions (manual loan) or the account's positive transactions (synced loan) in `(previous due date, due date]`.
  - **The real split:** the owed balance on both bounding due dates is known (synced balance, or a confirmed balance on that day), principal is `owedBefore - owedAfter`, escrow is `escrowOn(due)`, and interest is `paid - escrow - principal` with `0 <= interest <= paid - escrow` and interest within 15% of `MonthlyInterest(owedBefore)` (milestone 2 ruling: a balance that lags a payment by a day gives an implausible split, which is estimated instead). Otherwise the split is estimated: interest is `MonthlyInterest(owed at the start)`, principal the rest, `Estimated` true.
  - **Months before myFi has the account** come from `Schedule(OriginalCents, ...)` from `FirstPaymentOn`, estimated. Without `OriginalCents` and `FirstPaymentOn` they are left out and `StartKnown` is false.
  - **Future payments:** `Schedule` from today's owed balance at the payment minus `escrowOn(today)`, each with that escrow, estimated. `EndOn` is the last one's date; `StatedEndOn` comes from the details (term from `FirstPaymentOn`, or `PayoffOn`) and is shown when it is a month or more away.
  - **Totals:** `InterestPaid`, `PaidCount`, `EstimatedCount`, `InterestToCome`.
  - **With `extra` and `savingsRate`:** the future payments are recomputed with `toLoan + extra` (the chart redraws), and `Comparison` is filled. `extra` is 1 to 99,999,999,999 cents and the savings rate 0 to 10000 basis points; otherwise ValidationErrors.
  - A loan whose payment never covers its interest returns the past payments, `NeverPaid` true, and no future ones.
- **L10 API** (tag `accounts`):
  - `PATCH /accounts/{accountId}/promotions/{promotionId}` (`updatePromotion`, write, 204).
  - `GET /accounts/{accountId}/promotion-plans` (`listPromotionPlans`, read).
  - `PUT /accounts/{accountId}/escrow/{fromOn}` (`setEscrow`, write, body `{amountCents}`, 204) and `DELETE` the same path (`removeEscrow`, 204).
  - `GET /accounts/{accountId}/loan?extraCents=&savingsRateBp=` (`getLoan`, read).
  - `POST /accounts/{accountId}/promotion-warning/dismiss` with optional `promotionId` (`dismissPromotionWarning`, 204).
  - `Promotion`, `PromotionInput` and `AccountDetails` gain the L2 fields. `Attention.kind` gains `promotion` with the L6 fields. `Due` gains `promotionId` and `payoff`.
- **L11 MCP:**
  - `update_account` gains `updatePromotion`, `setEscrow`, `removeEscrow`.
  - `plan_payment` gains `dismissPromotionWarning`.
  - A new read tool `get_loan` covers `getLoan` and `listPromotionPlans`. The tool count goes from 27 to 28; update the count wherever docs and tests state it.
- **L12 Pages:**
  - Page logic in `web/src/lib/loan.ts` (bar widths, labels, the comparison text) and `web/src/lib/promoPlan.ts` (warning and plan text).
  - Components `PromoPlanCard.svelte`, `PaymentSplitBar.svelte` (one bar, three labeled segments, a 2px surface gap between them), `LoanSchedule.svelte` (one thin column per payment, a today line, lighter estimated columns, a tooltip on hover and tap, and a table view behind a "Show as table" button), `PayFasterOrSave.svelte`, `EscrowEditor.svelte`.
  - Split colors are CSS custom properties in `web/src/app.css`, light and dark.
  - The Overview warning uses the existing attention color as a highlighted row. Milestone 1 ruling: when any promotion warning exists, the Overview shows the warnings first, in their own card ("0% promotion warnings") above Cash right now and the accounts, so the design's "impossible to overlook" holds on a phone. The other Needs attention items stay at the end.

## Review Focus

1. **The payoff and the regular payment in the same month:** a promotion account with a $150.00 payment due on the 15th and a payoff on the 10th. Expected: one payoff item on the 10th for the predicted balance, nothing on the 15th, and the look-ahead subtracts the money once. Test: Task 2 `TestPayoffReplacesThatMonthsPayment`.
2. **Payments alone clear the promotion:** $900.00 left, $300.00 a month, three due dates before the payoff date. Expected: no payoff item and no warning. Test: Task 2 `TestNoPayoffWhenPaymentsClearIt` and Task 3 `TestNoWarningWhenPaymentsClearIt`.
3. **A promotion ends with a balance left:** Expected: the warning stays, says it ended, shows back-interest, and only then can be dismissed, by one person at a time. Test: Task 3 `TestEndedPromotionWarning`.
4. **A view-only person:** Casey edits a card with a promotion and Riley views it. Expected: both see the warning; Riley cannot change payoff days (403); Riley can dismiss it after the end for Riley only. Test: Task 3 `TestWarningIsSharedAndDismissIsPersonal`.
5. **A loan payment that does not cover interest:** $10,000.00 at 24% with $150.00 to the loan. Expected: `ErrNeverPaid` in `Schedule`, and the page shows the past payments and a message instead of a chart that never ends. Test: Task 1 `TestScheduleNeverPaid` and Task 7 `TestLoanNeverPaid`.

## Branches

One pull request per milestone, pushed after the previous one merges. Start each milestone while the previous PR's checks run (owner's standing instruction). Titles use `feat:`.

| Milestone | Branch | Tasks |
|---|---|---|
| 1 Promotion payoff | `promotion-payoff` (carries the design and this plan) | 1 to 5 |
| 2 Loan page | `loan-page` | 6 to 10 |

## File Structure

```
internal/db/migrations/00007_loans.sql   L1
internal/money/loan.go                   L8
internal/accounts/promoplan.go           L4, L6 (plans, warnings, dismiss)
internal/accounts/details.go             L2 (details fields, UpdatePromotion)
internal/accounts/due.go                 L5, L7 (payoff item, escrow cap)
internal/accounts/predict.go             L7 (escrow in readMoves)
internal/accounts/financeday_lookahead.go L5, L7
internal/accounts/escrow.go              L2, L3
internal/accounts/loan.go                L9
internal/accounts/sync.go                NeedsAttention joins promotion warnings
internal/api, internal/mcp               L10, L11
web/src/lib/loan.ts, promoPlan.ts, components listed in L12
```

---

## Milestone 1: Promotion payoff

### Task 1: Schema and the loan math

**Files:**
- Create: `internal/db/migrations/00007_loans.sql`, `internal/money/loan.go`, `internal/money/loan_test.go`
- Modify: `internal/db/migrate_test.go` (version 7), `internal/admin/admin.go` (`hasDataSQL` names `promotion_dismissals`), `.claude/skills/money-rules/SKILL.md` (back-interest, the schedule, savings growth and the comparison, one line each with where the tests live)

**Interfaces:**
- Produces: L1 tables; `money.BackInterest`, `money.PaymentSplit`, `money.Schedule`, `money.ErrNeverPaid`, `money.SavingsGrowth`, `money.Comparison`, `money.Compare` as L8.

- [ ] **Step 1:** Write the tests:
  - `TestBackInterest`: $3,000.00 at 26.99% from 2025-01-15 to 2028-01-15 (1095 days) is `round_half_up(300000 * 2699 * 1095 / 3650000)` = 242910 cents; 0% is 0; `to` before `from` is an error; a negative purchase is an error.
  - `TestSchedule`: $1,000.00 at 12% with $100.00 to the loan: month 1 interest 1000, principal 9000; 11 months, the last payment's principal equals what was owed, and the principals sum to 100000. `TestScheduleNeverPaid` (Review Focus 5). A 0% loan of $300.00 at $100.00 is three months with no interest.
  - `TestSavingsGrowth`: deposits [10000, 10000] at 12%: month 1 ends 10000, month 2 is 10000 + 100 + 10000 = 20100. Empty deposits give 0.
  - `TestCompare`: $1,000.00 at 12%, $100.00 to the loan, $50.00 extra, savings at 12%: `BaseMonths` 11, `FastMonths` 7, `InterestSaved` equal to the difference of the two schedules' interest sums, and `FastSide` and `SaveSide` equal to `SavingsGrowth` of the deposit lists L8 describes (build them in the test).
  - `TestMigrateFromEmpty` expecting version 7, and `TestPayoffDaysRange` (0 and 1096 fail).
- [ ] **Step 2:** `go test ./internal/money ./internal/db ./internal/admin`. Expected: FAIL.
- [ ] **Step 3:** Write the migration and `loan.go`. Integer cents only; days with `to.Sub(from)` in whole days on dates.
- [ ] **Step 4:** `go test -race ./internal/money ./internal/db ./internal/admin`. Expected: PASS, with `TestHasDataSQLNamesEveryRestrictingTable` green.
- [ ] **Step 5:** Commit: `feat(money): back-interest, loan schedules and the pay-faster comparison`.

### Task 2: Promotion settings, plans and the payoff amount due

**Files:**
- Create: `internal/accounts/promoplan.go`, `internal/accounts/promoplan_test.go`
- Modify: `details.go` (L2 promotion and details fields, `UpdatePromotion`), `due.go` (L5), `predict.go` (`promoInfo` carries purchase, payoff days, lender figure and rate), `financeday_lookahead.go` (L5 look-ahead), `budget_test.go` or `due_test.go` for the due tests

**Interfaces:**
- Consumes: `money.BackInterest`.
- Produces: `type PromoPlan struct{ AccountID int64; PromotionID *int64; Name string; PurchaseOn, EndOn time.Time; PayoffOn *time.Time; PayoffDays *int; Remaining, PayoffAmount money.Cents; Predicted, NeedsPayoff, Ended, FromLender bool; BackInterest *money.Cents; WarnFrom time.Time }`; `func (s *Service) PromotionPlans(ctx, actor money.PersonID, accountID int64) ([]PromoPlan, error)`; `PromotionUpdate`, `UpdatePromotion`; `Due.PromotionID`, `Due.Payoff`.

- [ ] **Step 1:** Write the tests, with made-up data:
  - `TestPromotionPlan`: Jordan's manual promotion account, purchase $3,000.00 on 2025-01-15, end 2028-01-15, payment $50.00 on the 15th, 26.99% after, payoff 75 days before. Confirmed balance -$1,500.00 on 2027-06-15, today 2027-06-20. Expected `PayoffOn` 2027-11-01, `PayoffAmount` 1500.00 minus 50.00 for each of 07-15, 08-15, 09-15, 10-15 = $1,300.00, `Predicted`, `BackInterest` 242910, `WarnFrom` 2027-10-02. With a lender figure of $2,500.00, `BackInterest` is 250000 and `FromLender`.
  - `TestPayoffReplacesThatMonthsPayment` (Review Focus 1) and `TestNoPayoffWhenPaymentsClearIt` (Review Focus 2).
  - `TestPayoffInsideACard`: a card with a promotion; the card's due item on the due date after `PayoffOn` leaves the promotion's payment out, and a separate payoff `Due` with `PromotionID` is dated `PayoffOn`. A linked payment of the payoff amount covers it.
  - `TestPromotionWithoutBalanceStartsFromPurchase`: a manual promotion account with no confirmed balance and $200.00 linked: `Remaining` is purchase minus $200.00, `Predicted`.
  - `TestUpdatePromotion`: Casey changes payoff days and the lender figure; history has `promotion.changed`; Riley (view only) gets ErrForbidden; payoff days giving a date before the purchase are a ValidationError on `payoffDays`.
  - `TestLookAheadSubtractsPayoffOnce`: the finance-day look-ahead holds one payoff item on `PayoffOn` for `PayoffAmount` and no promotion payments after it.
- [ ] **Step 2:** `go test ./internal/accounts -run 'Promotion|Payoff|LookAheadSubtracts'`. Expected: FAIL.
- [ ] **Step 3:** Implement L2 (promotion parts), L4 and L5.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS, every phase 2 and 4 due and look-ahead test still green.
- [ ] **Step 5:** Commit: `feat(accounts): promotion payoff plans`.

### Task 3: The warning

**Files:**
- Modify: `promoplan.go` (warnings, `DismissPromotionWarning`), `sync.go` (`Attention` fields, `NeedsAttention` joins them), `promoplan_test.go`

**Interfaces:**
- Consumes: `PromoPlan`.
- Produces: `KindAttentionPromotion = "promotion"`; the L6 `Attention` fields; `func (s *Service) DismissPromotionWarning(ctx, actor money.PersonID, accountID int64, promotionID *int64) error`.

- [ ] **Step 1:** Write the tests:
  - `TestWarningStartsThirtyDaysBefore`: the Task 2 promotion has no warning on 2027-10-01 and one on 2027-10-02 with Amount $1,300.00, `PayoffOn` 2027-11-01 and BackInterest 242910, listed before a connection error.
  - `TestWarningWithoutPayoffDaysUsesEndDate`: no payoff days: the warning starts 2027-12-16 and Amount is the remaining balance.
  - `TestNoWarningWhenPaymentsClearIt` (Review Focus 2).
  - `TestEndedPromotionWarning` (Review Focus 3): dismissing before the end is a ConflictError; after the end the warning shows `Ended`, dismissing hides it for that person; it goes for everyone at a zero balance.
  - `TestWarningIsSharedAndDismissIsPersonal` (Review Focus 4).
- [ ] **Step 2:** `go test ./internal/accounts -run 'Warning'`. Expected: FAIL.
- [ ] **Step 3:** Implement L6.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): warn before each 0% promotion ends`.

### Task 4: API and MCP for promotions

**Files:**
- Modify: `api/openapi.yaml` (`updatePromotion`, `listPromotionPlans`, `dismissPromotionWarning`, the L10 schema fields for promotions, details, attention and due), `internal/api` handlers and mapping, `internal/mcp/tools_accounts.go` (L11 promotion parts), `internal/mcp/tools_read.go` (new `get_loan` with `listPromotionPlans` now; `getLoan` joins in Task 8), the tool count in docs and tests; run `just gen`

**Interfaces:**
- Consumes: Tasks 2 and 3.
- Produces: generated types `PromoPlan`, `PromotionUpdate`, the new `Attention` fields.

- [ ] **Step 1:** Write API tests: `TestUpdatePromotion` (204, 403 view only, 404 no rights, 422 payoff before purchase), `TestListPromotionPlans` (the Task 2 figures), `TestAttentionPromotion` (kind `promotion` with its fields), `TestDismissPromotionWarning` (409 before the end, 204 after), `TestDuePayoffFields`. MCP: `TestGetLoanListsPromotionPlans`, `TestUpdateAccountUpdatesPromotion` (needs Allow changes). `TestEveryOperationHasAToolOrAReason` passes.
- [ ] **Step 2:** `go test ./internal/api ./internal/mcp`. Expected: FAIL.
- [ ] **Step 3:** Add the operations, `just gen`, the handlers and the tool changes.
- [ ] **Step 4:** `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(api): promotion payoff plans and warnings`.

### Task 5: Promotion pages, help and guide

**Files:**
- Create: `web/src/lib/promoPlan.ts`, `web/src/lib/promoPlan.test.ts`, `web/src/lib/components/PromoPlanCard.svelte`, `web/e2e/promotion-payoff.spec.ts`
- Modify: `DetailsForm.svelte` (promotion account: purchase date, purchase amount, pay off days before end, lender's back-interest), the add-promotion form and a promotion edit form on the account screen, the account screen (one `PromoPlanCard` per plan), the Overview (`attention` snippet: promotion warnings highlighted in the attention color at the top), `web/src/lib/overview.ts` (`attentionKey`, `attentionHref` for kind `promotion`), the payoff due item label in the finance-day and Overview due lists, help and user guide pages for cards and promotions and the Overview, `CLAUDE.md` (Status: phase 6 design and plan; package map)

**Interfaces:**
- Consumes: the generated API types and operations.

- [ ] **Step 1:** Write Vitest cases: `warningText` gives "Pay off $1,300.00 by Nov 1, 2027. If a balance is left on Jan 15, 2028, back-interest is about $2,429.10." and, ended, "Ended Jan 15, 2028 with $1,300.00 left. Back-interest is about $2,429.10."; with a lender figure the "about" becomes "from the lender:". `planRows` lists end date, days left, payoff date, payoff amount (marked predicted) and back-interest (marked estimate). Write the e2e `a promotion warns before its payoff date`: Jordan adds a promotion with payoff days set so the warning is due today; the Overview shows it first in Needs attention with the attention class; the account screen shows the plan card; the finance day lists the payoff item.
- [ ] **Step 2:** `cd web && npm exec --no -- vitest run src/lib/promoPlan.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Build the forms, card and warning. Loading states on every save. Help and guide: the same instructions in both.
- [ ] **Step 4:** `just check`, `just site` and `just e2e`. Expected: PASS in all four projects.
- [ ] **Step 5:** Commit: `feat(web): promotion payoff plans and warnings`.

---

## Milestone 2: Loan page

### Task 6: Escrow

**Files:**
- Create: `internal/accounts/escrow.go`, `internal/accounts/escrow_test.go`
- Modify: `details.go` (loan fields `OriginalCents`, `FirstPaymentOn`), `predict.go` (L7 `readMoves`), `due.go` (L7 cap), `financeday_lookahead.go` (L7)

**Interfaces:**
- Produces: `type Escrow struct{ FromOn time.Time; Amount money.Cents }`; `SetEscrow`, `RemoveEscrow`, `func (s *Service) EscrowFor(ctx, actor, accountID int64) ([]Escrow, error)`; `escrowOn([]Escrow, time.Time) money.Cents`.

- [ ] **Step 1:** Write the tests:
  - `TestEscrowOn`: entries $580.00 from 2025-01-01 and $600.71 from 2026-01-01: 2024-06-01 gives 58000, 2025-12-31 gives 58000, 2026-01-01 gives 60071; no entries give 0.
  - `TestSetAndRemoveEscrow`: set, replace the same date, remove; history `escrow.set`, `escrow.removed`; a card is a ValidationError; Riley (view only) gets ErrForbidden.
  - `TestManualLoanPredictionTakesEscrowOff`: a manual mortgage owed $237,912.40, a $2,140.00 hand-entered payment with $600.71 escrow lowers the predicted owed balance by $1,539.29 before interest.
  - `TestLoanDueCapIncludesEscrow`: owed $1,000.00, payment $2,140.00, escrow $600.71: the amount due is $1,600.71.
- [ ] **Step 2:** `go test ./internal/accounts -run 'Escrow'`. Expected: FAIL.
- [ ] **Step 3:** Implement L2 (loan parts and escrow), L3 and L7.
  - `RemoveAccount` deletes the account's `loan_escrow` rows with the rest of its data (and `dropForKind` deletes them when a loan changes kind), as it deletes `promotion_dismissals`.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS, every earlier prediction test green.
- [ ] **Step 5:** Commit: `feat(accounts): escrow on loans`.

### Task 7: The loan summary

**Files:**
- Create: `internal/accounts/loan.go`, `internal/accounts/loan_test.go`

**Interfaces:**
- Consumes: `money.Schedule`, `money.Compare`, `escrowOn`, `owedOn`.
- Produces: `type LoanPayment struct{ On time.Time; Paid money.Cents; Split money.PaymentSplit; Extra money.Cents; Estimated, Future bool }` (`Extra` is principal above the schedule's for that month, for the "included extra" note); `type LoanSummary struct{ AccountID int64; Balance money.Cents; RateBP money.RateBP; Payment, Escrow money.Cents; Payments []LoanPayment /* oldest first, past then future */; InterestPaid, InterestToCome money.Cents; PaidCount, EstimatedCount int; EndOn time.Time; StatedEndOn *time.Time; StartKnown, NeverPaid bool; Comparison *money.Comparison }`; `LoanFor`.

- [ ] **Step 1:** Write the tests, with made-up data:
  - `TestLoanRealSplit`: a synced loan with daily balances; a $2,140.00 payment between two due dates where owed goes from $238,212.65 to $237,912.40 and escrow is $600.71: the split is principal 30025, interest 123904, escrow 60071, not estimated.
  - `TestLoanEstimatedSplitWhenBalanceMissing`: a manual loan with no confirmed balance on a due date: interest is `MonthlyInterest` of the owed balance at the start, `Estimated`.
  - `TestLoanBeforeMyFiFromOriginal`: original $250,000.00, first payment 2023-01-01, 6.25%, payment to the loan $1,539.29: months before the account existed come from the schedule, estimated; without `OriginalCents` they are absent and `StartKnown` false.
  - `TestLoanFutureAndEnd`: future payments run to 0; `EndOn` is the last one; a stated 30-year term ending a year later fills `StatedEndOn`.
  - `TestLoanComparison`: with extra $200.00 and savings 4.10%, the future payments are shorter and `Comparison` equals `money.Compare` on the same inputs.
  - `TestLoanNeverPaid` (Review Focus 5), and `TestLoanNeedsViewRights` (no rights: ErrNotFound) and `TestLoanRejectsBadExtra`.
  - `money.Compare` rejects a negative `extra` with an error, and `LoanFor` answers a negative extra with a ValidationError (field `extraCents`) before calling it. Add the guard and its case to `TestCompare` in `internal/money/loan_test.go`.
- [ ] **Step 2:** `go test ./internal/accounts -run 'Loan'`. Expected: FAIL.
- [ ] **Step 3:** Implement L9.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): the loan summary`.

### Task 8: API and MCP for loans

**Files:**
- Modify: `api/openapi.yaml` (`setEscrow`, `removeEscrow`, `getLoan`, `AccountDetails` loan fields), `internal/api`, `internal/mcp/tools_accounts.go` (`update_account` escrow ops), `internal/mcp/tools_read.go` (`get_loan` adds `getLoan` with `extraCents` and `savingsRateBp` arguments); run `just gen`

- [ ] **Step 1:** Write API tests: `TestGetLoan` (the Task 7 figures, `estimated` flags, `comparison` only with both query values, 400 for a bad rate), `TestSetEscrow` (204, 403, 422 on a card), `TestRemoveEscrow`. MCP: `TestGetLoanTool`, `TestUpdateAccountSetsEscrow`. `TestEveryOperationHasAToolOrAReason` passes.
- [ ] **Step 2:** `go test ./internal/api ./internal/mcp`. Expected: FAIL.
- [ ] **Step 3:** Add the operations, `just gen`, the handlers and tools.
- [ ] **Step 4:** `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(api): the loan summary and escrow`.

### Task 9: The loan page

**Files:**
- Create: `web/src/lib/loan.ts`, `web/src/lib/loan.test.ts`, `web/src/lib/components/PaymentSplitBar.svelte`, `LoanSchedule.svelte`, `PayFasterOrSave.svelte`, `EscrowEditor.svelte`, `web/e2e/loan-page.spec.ts`
- Modify: the account screen (a loan section for kind `loan`: balance and end, the latest payment's split bar, earlier payments as thinner bars newest first, interest paid and to come, pay faster or save, escrow, then the whole-loan chart at the bottom), `DetailsForm.svelte` (original amount, first payment date), `web/src/app.css` (split colors, light and dark)

**Interfaces:**
- Consumes: `getLoan`, `setEscrow`, `removeEscrow`.

- [ ] **Step 1:** Write Vitest cases: `splitSegments(split)` gives three segments with widths proportional to cents summing to 100, labels "Principal $300.25", "Interest $1,239.04", "Escrow $600.71", and leaves escrow out when it is 0; `comparisonText` gives "Saves $63,420.15 in interest. Paid off Mar 2047, 5 years 10 months sooner." from cents and months; `scheduleColumns` marks estimated and future columns and the today index. Write the e2e `the loan page shows each payment's split`: a manual loan with details, escrow and two payments; the split bar labels show; typing an extra amount and a savings rate shows both sides and the chart shortens (fewer columns); the escrow editor saves with a loading state.
- [ ] **Step 2:** `cd web && npm exec --no -- vitest run src/lib/loan.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Build the components. The extra amount and rate are not saved (design section 6); requests wait 300 ms after typing stops and show a skeleton while loading. No inline styles: widths go through CSS custom properties set by a `use:` action or a `style:` directive allowed by the Content Security Policy as the existing charts do (check `LookAhead.svelte`).
- [ ] **Step 4:** `just check` and `just e2e`. Expected: PASS in all four projects, phone layouts included.
- [ ] **Step 5:** Commit: `feat(web): the loan page`.

### Task 10: Help, guide and designs

**Files:**
- Modify: the help page and user guide for loans (escrow, the split, interest, the chart, pay faster or save), the same words in both; `CLAUDE.md` (Status: phase 6 built; package map: `internal/money` loan math, `internal/accounts` promotion plans, escrow, loan summary); `docs/superpowers/specs/2026-12-11-myfi-design.md` section 8 and `docs/superpowers/specs/2026-12-12-myfi-bank-sync-design.md` (a dated note pointing to the phase 6 design for the changes its section 9 lists)

- [ ] **Step 1:** Write the text as instructions only.
- [ ] **Step 2:** `just site`. Expected: the guide builds.
- [ ] **Step 3:** `just check`. Expected: PASS.
- [ ] **Step 4:** Commit: `docs: loans in the help and designs`.
