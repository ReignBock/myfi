# myFi Phase 7 (Savings) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Each savings account keeps a typed APY with its history, finds the bank's monthly interest payment after one pick, shows interest earned by month, warns when the interest suggests the rate changed, and warns early when savings will not cover the 0% payoffs. The pay-faster-or-save comparison starts with the savings APY.

**Architecture:** Pure math in `internal/money/savings.go` (APY to a period rate, the implied APY, the mean rate) with table tests first, all in integer cents, basis points and exact `math/big` integers. `internal/accounts` stores rate rows, the interest pick and marks (migration 00008), builds the savings summary and the rate check, and, in milestone 2, the coverage check and its warning (migration 00009). The API gets eight operations in milestone 1 and two in milestone 2; two new MCP tools carry them. The pages add a savings section to the account screen, two warnings, and a savings choice on the loan comparison.

**Tech Stack:** as phase 6 (Go 1.27, pgx v5, goose, oapi-codegen strict server, MCP Go SDK, SvelteKit, Vitest, Playwright).

**Spec:** `docs/superpowers/specs/2026-12-16-myfi-savings-design.md`, building on the six earlier designs in the same directory.

## Global Constraints

- Everything in the earlier plans' Global Constraints still holds: integer cents, no em-dashes or emoji, made-up test people (Jordan, Casey, Riley), nothing specific to the owner's home setup in the repository.
- Read `.claude/skills/money-rules/SKILL.md` before any task that touches amounts or rates. Balances keep the bank's sign; interest, payoff amounts and shortfalls are positive cents.
- Rates are basis points, 0 to 10000. The typed rate is an APY. No `float32` or `float64` anywhere in this phase: roots and powers use `math/big` integers (decision S4).
- The rate margin is 10 basis points: a warning only when the implied APY and the typed APY differ by more than 10.
- Every estimate is labeled on screen and flagged in the API: the implied rate is an estimate; a payoff amount that is predicted, and every Covered or Short result that depends on it, is predicted.
- The shortfall warning uses the attention color (yellow, `--attention`), like the phase 6 promotion warning.
- Fixed copy: "The rate may have changed. November's interest suggests about 3.85%, not 4.10%." and "Savings are $1,199.88 short of the Furnace promo payoff on Jan 20, 2028."
- The app never advises. The rate warning asks the person to check the rate; nothing says to move money.
- Everything follows the account's sharing: view rights read, edit rights change the rate and the interest pick. Every rate and pick change is recorded in account history, with the AI mark when made through MCP.
- Every new operation gets an MCP tool or an `internal/mcp/excluded.go` entry with a reason. Help page and user guide change together, as instructions only.

## Decisions this plan makes

These settle the design's builder's calls (and section 10). Each is a Claude's call the owner may revisit.

- **S1 Storage, milestone 1** (migration `00008_savings.sql`):
  - `savings_rates(id bigserial primary key, account_id bigint not null references accounts on delete restrict, from_on date not null, rate_bp int not null check (rate_bp between 0 and 10000), unique (account_id, from_on))`.
  - `savings_interest(account_id bigint primary key references accounts on delete restrict, description text not null check (char_length(description) >= 1), transaction_id bigint references transactions on delete set null, picked_by bigint not null references people on delete restrict, at timestamptz not null default now())`: the synced account's pick.
  - `interest_marks(transaction_id bigint primary key references transactions on delete cascade, interest boolean not null, marked_by bigint not null references people on delete restrict, at timestamptz not null default now())`: one transaction marked as interest (true) or not interest (false).
  - `rate_warning_dismissals(person_id bigint not null references people on delete restrict, transaction_id bigint not null references transactions on delete cascade, at timestamptz not null default now(), primary key (person_id, transaction_id))`.
  - An index on every foreign key column not leading a key. `internal/admin` `hasDataSQL` names `savings_interest` (`picked_by`), `interest_marks` (`marked_by`) and `rate_warning_dismissals`.
- **S2 Storage, milestone 2** (migration `00009_savings_coverage.sql`): `shortfall_dismissals(person_id bigint primary key references people on delete restrict, short_cents bigint not null check (short_cents > 0), payoff_keys text[] not null, at timestamptz not null default now())`. `hasDataSQL` names it.
- **S3 Rate rows:**
  - `SetSavingsRate(ctx, actor, accountID int64, fromOn time.Time, rate money.RateBP) error` adds a row or replaces the rate of the row on that date; `RemoveSavingsRate(ctx, actor, accountID int64, fromOn time.Time) error`, ErrNotFound without a row. Correcting a date is remove then add. Edit rights. Same rate on the same date writes nothing.
  - ValidationErrors: other kinds on `fromOn` "Only a savings account has a rate."; zero date on `fromOn` "Enter the date the rate took effect."; rate outside 0 to 10000 on `rateBp` "Enter a rate from 0% to 100%.". A future date is allowed (a change the bank announced).
  - History `rate.set` (before, after `{fromOn, rateBp}`) and `rate.removed`.
  - `rateOn(list []SavingsRate, day time.Time) (money.RateBP, bool)`: the row with the latest `FromOn` on or before day; false before the first row (no fallback, unlike `escrowOn`). The current rate is `rateOn(today)`.
- **S4 APY to a period rate** (`internal/money/savings.go`):
  - `type PeriodRate int64`, a rate for one period in units of 10^-12; `const PeriodRateScale PeriodRate = 1_000_000_000_000`.
  - `APYPeriodRate(apy RateBP, periods int) (PeriodRate, error)` is the largest integer `r` with `(scale + r)^periods * 10000 <= (10000 + apy) * scale^periods`, found by binary search over `[0, scale]` with `math/big`. That is the floor of `((1 + APY)^(1/periods) - 1) * 10^12`; the floor's error is below 10^-12 a period. `ErrInterest` for a rate outside 0 to 10000 or periods below 1.
  - `PeriodInterest(balance Cents, r PeriodRate) (Cents, error)` is `round_half_up(balance * r / 10^12)`, with `math/bits` 128-bit multiply and divide. `ErrInterest` for a negative balance or `r` outside 0 to scale.
- **S5 Implied APY:**
  - `ImpliedAPY(interest, balanceDays Cents) (RateBP, error)`: `balanceDays` is the sum of the period's daily balances, so the daily rate `interest / (average × days)` is `interest / balanceDays`. The APY is `(1 + interest/balanceDays)^365 - 1`, computed exactly as `10000 * ((balanceDays + interest)^365 - balanceDays^365) / balanceDays^365` in `math/big` and rounded half up to a basis point. `ErrImplied` when `balanceDays <= 0`, `interest < 0`, or the result is above 10000.
  - `MeanRate(daily []RateBP) (RateBP, error)`: `round_half_up(sum / len)`; `ErrInterest` when empty. The typed APY for a period is the mean of each day's `rateOn`, so each rate counts by its days.
  - `const RateMarginBP RateBP = 10` (in `internal/money`). Differs means `|implied - typed| > RateMarginBP`.
- **S6 The interest pick and matching:**
  - A synced savings account stores one pick: the description of the transaction the person picked. A transaction on that account is interest when it is synced, posted (not pending), incoming (amount above 0), and `match.SameWords(description, pick)`: the same `match.Words` in the same order. Digits and punctuation do not count, so "INTEREST PAID 11/30" matches "Interest paid 12/31".
  - A pick whose description has no words is a ValidationError on `transactionId`: "This description has nothing to match. Mark each interest payment instead."
  - A mark overrides the pattern either way: `interest_marks.interest` true makes a transaction interest, false keeps it out. That is how a person corrects a wrong match. `ClearInterestMark` returns a transaction to the pattern.
  - A manual savings account has no pick (ValidationError on `transactionId`: "On a manual account, mark each interest payment."); its interest is the transactions marked true.
  - `MarkInterest(ctx, actor, transactionID int64, interest bool) error`: edit rights on the account; savings only (ValidationError `transactionId` "Only a savings account has interest."); marking true needs an incoming, non-expected transaction (ValidationError `transactionId` "Only money in can be interest."). History `interest.marked` with `{transactionId, postedOn, amountCents, description, interest}`; `ClearInterestMark` writes `interest.unmarked`, ErrNotFound without a mark.
  - `SetInterestPick(ctx, actor, accountID, transactionID int64) error` (history `interest.picked`, before and after `{description, transactionId, postedOn, amountCents}`) and `ClearInterestPick(ctx, actor, accountID int64) error` (`interest.cleared`, ErrNotFound without a pick). The transaction must be on the account, synced, posted and incoming, else ValidationError on `transactionId`.
  - `Transaction` gains `Interest bool`, filled by the list readers for savings accounts, so the transaction list tags it and offers Mark as interest or Not interest.
- **S7 Interest earned:** interest payments are summed by the calendar month of `posted_on`. `Months` always has 12 entries, January first. In the current year a month after the current month is `Future`; the current month is `Pending` when it has no interest yet and the account has a pick or any mark set to true. `YearTotal` sums the year. `Years` lists every year with interest, newest first, and always the current year. A `year` before 2000 or after the current year is a ValidationError on `year`.
- **S8 The rate check** (synced savings accounts, newest payment only; `checkRate` is pure):
  - Payments on the same day are summed as one payment.
  - The period is the days from the previous payment's date, included, to the newest payment's date, left out: `Days = calendarDays(prev, newest)`. The balance on the newest payment's day already holds that interest.
  - A period shorter than 20 days or longer than 45 days is not checked (reason `period`): a payment the pick missed would double the period and halve the rate.
  - A missing daily balance takes the balance of the latest earlier day (also from before the period); a missing first day with no earlier balance takes the first balance in the period. More than 3 missing days stops the check (reason `missing-balances`).
  - Reasons, checked in this order: `manual` (set by `SavingsFor` for a manual account; `checkRate` never sees one), `no-interest` (no payment found), `no-earlier-payment`, `period`, `no-rate` (a day of the period has no typed rate), `missing-balances`, `no-balance` (`ImpliedAPY` refuses).
  - `ChangedInPeriod` is true when a rate row's `FromOn` is after the previous payment's date and on or before the newest payment's date. A warning needs `Differs` and not `ChangedInPeriod` (design: adding a rate row covering the period clears it).
- **S9 The rate warning:**
  - `Attention` kind `rate`, for every synced savings account the actor can see that is not hidden. Fields: `AccountID`, `AccountName`, `TransactionID`, `InterestOn`, `ImpliedBP`, `TypedBP`, `RateFrom` (the day after the previous payment, which Update the rate fills in), `At` = `InterestOn`. The month in the copy is the month of `InterestOn`.
  - `DismissRateWarning(ctx, actor, accountID, transactionID int64) error`: view rights; hides that payment's warning for the actor only. A transaction not on the account is ErrNotFound. The next payment is checked again.
  - Order in `NeedsAttention`: promotion warnings, then (milestone 2) the shortfall warning, then rate warnings by `InterestOn` newest first, then the rest as today. The pages list rate warnings with the other items, not in the top warnings card.
  - Update the rate opens `/accounts/{id}?rate=<impliedBp>&from=<RateFrom>`: the Change rate form opens with only the date filled in (from `RateFrom`). The rate field stays empty, and myFi's estimate shows beside it as a hint ("myFi's estimate: about 3.85%"), so a guess is never saved as the typed APY (ruling after the milestone 1 review).
  - Correcting a rate row onto a date that another row already has is refused on the page ("There is already a rate from <date>. Correct that one instead.") instead of overwriting that row.
- **S10 The comparison:**
  - `money.SavingsGrowth` compounds monthly at `APYPeriodRate(apy, 12)` with `PeriodInterest`, in place of `MonthlyInterest`. `Compare` keeps its signature; its savings rate is an APY. Every caller's savings rate is read as an APY.
  - `LoanSummary` gains `SavingsChoices []SavingsChoice` (`AccountID`, `Name`, `Balance`, `RateBP`): savings accounts the actor can see, not hidden, US dollars, with a current rate; largest balance first, then name, then ID.
  - The page fills the rate field with the first choice's rate (two decimals), shows a choice of account when there are two or more, and keeps a typed rate as a what-if that is not saved. The field is labeled "Savings rate (APY)".
- **S11 API, milestone 1** (tag `accounts`):
  - `GET /accounts/{accountId}/savings?year=` (`getSavings`, read).
  - `PUT` and `DELETE /accounts/{accountId}/savings-rates/{fromOn}` (`setSavingsRate` with body `{rateBp}`, `removeSavingsRate`), 204.
  - `PUT /accounts/{accountId}/interest-pick` with `{transactionId}` (`setInterestPick`) and `DELETE` (`clearInterestPick`), 204.
  - `PUT /transactions/{transactionId}/interest` with `{interest}` (`markInterest`) and `DELETE` (`clearInterestMark`), 204.
  - `POST /accounts/{accountId}/rate-warning/dismiss` with `{transactionId}` (`dismissRateWarning`), 204.
  - `Attention.kind` gains `rate` with `transactionId`, `interestOn`, `impliedBp`, `typedBp`, `rateFrom`. `Transaction` gains `interest`. `Loan` gains `savingsChoices`.
- **S12 MCP:** a read tool `get_savings` (`getSavings`, and `getSavingsCoverage` in milestone 2) and a write tool `save_savings` (`setSavingsRate`, `removeSavingsRate`, `setInterestPick`, `clearInterestPick`, `markInterest`, `clearInterestMark`, `dismissRateWarning`, and `dismissShortfallWarning` in milestone 2). The tool count goes from 28 to 30; update it in `CLAUDE.md` and `tools_accounts_test.go`. `get_loan` outputs `savings_choices` and describes `savings_rate` as an APY. `listAttention` outputs the new kinds.
- **S13 Kind change and removal:** a savings account that changes kind drops its rate rows and pick (recorded in the `account.kind` record as `savingsRates` and `interestPick`) and its interest marks. `RemoveAccount` deletes `savings_rates` and `savings_interest`; marks and dismissals go with the transactions.
- **S14 The coverage check** (`internal/accounts/coverage.go`):
  - Savings: every savings account the actor can see in US dollars that is not hidden (a hidden account counts in no total, as on the Overview), current balances added; `SavingsPredicted` when any is predicted. With none, `Ran` is false and nothing else runs.
  - Payoffs: the plans of every promotion the actor can see, as `visiblePlans` lists them for the promotion warnings (the owner's hidden accounts included: a hidden account still has a cutoff), less a promotion not in US dollars (the only currency in totals), a plan with `PayoffPaid`, a promotion account whose payoff item on `PayoffOn` is marked handled, a plan with a known amount whose `Remaining` or `PayoffAmount` is 0 (paid off, or payments clear it first). Each payoff is dated `PayoffOn`, else `EndOn`, for `PayoffAmount`, predicted when `PayoffPredicted`.
  - Order: date, then account name (case ignored), then promotion name, then promotion ID.
  - `CoverageOf` (pure): `left` starts at the savings total, never below 0. In order, a payoff with a known amount is Covered when `left >= amount` (then `left -= amount`, `Left = left`), else `Short = amount - left` and `left = 0`. A payoff whose amount is not known is listed, takes nothing, and is neither. `ResultPredicted` is true from the first predicted amount (or predicted savings) on, and on every payoff after one whose amount is not known, because a later result assumes that payoff costs nothing. `Total` sums known amounts; `TotalShort` and `ShortCount` add the shorts.
  - Plans are read once per request: `NeedsAttention` builds the promotion warnings and the coverage from the same `visiblePlans` list (`topWarnings` in `coverage.go`).
- **S15 The shortfall warning:**
  - `Attention` kind `shortfall`, one at most, when `ShortCount > 0`: `AccountID`, `AccountName`, `PromotionID` and `Message` (the promotion name) of the first short payoff, `Amount` its short, `PayoffOn` its date, `TotalShort`, `ShortCount`, `Predicted` its `ResultPredicted`, `At` its date.
  - `DismissShortfallWarning(ctx, actor) error` stores the current `TotalShort` and the keys of the short payoffs (`a<accountID>` for a promotion account, `p<promotionID>` inside a card). The warning shows again when `TotalShort` is above the stored amount or a short payoff's key is not stored. Without a shortfall it is a ConflictError "Savings cover every payoff.".
  - The page lists it in the top warnings card after the promotion warnings.
- **S16 The payoff warning note:** a promotion `Attention` gains `SavingsChecked bool` and `SavingsShort money.Cents` from the coverage result with the same key. The text adds "Savings cover it." or "Savings are $X short of it." Without savings accounts, or with an amount not known, nothing is added.
- **S17 API and MCP, milestone 2:** `GET /savings-coverage` (`getSavingsCoverage`, read) and `POST /savings-coverage/dismiss` (`dismissShortfallWarning`, write, 204, 409 without a shortfall). `Attention.kind` gains `shortfall` with `totalShortCents` and `shortCount`; promotion items gain `savingsChecked` and `savingsShortCents`.
- **S18 Pages:**
  - Page logic in `web/src/lib/savings.ts`. Components `SavingsRate.svelte` (the rate line, Change rate, rate history with Correct and Remove), `InterestChart.svelte` (one bar per month in `--split-principal`, a dashed outline for pending, the amount on hover and tap, Show as table), `InterestPick.svelte`, and in milestone 2 `SavingsCoverage.svelte`.
  - The account screen for kind `savings` shows, top to bottom: balance and rate line, coverage (milestone 2), interest earned, rate history, interest payment. Phone layout first: the chart's bars shrink to fit 12 in the card width, labels are the month's first letter under 400px.
  - Rates show with two decimals: `formatApy(410)` is "4.10%".

## Review Focus

1. **A missed interest payment:** the bank posts November's interest with a new description, so the pick misses it, and December's payment is measured from October's. Expected: no warning built on a 61-day period; the screen says why the check did not run. Test: Task 4 `TestCheckRateSkipsLongPeriod`.
2. **Two credits on one day:** a bonus and the interest post on Nov 30. Expected: summed as one payment, so the second is not measured over a period of 0 days. Test: Task 4 `TestCheckRateSumsSameDayPayments`.
3. **A pick with nothing to match:** a description like "0001234". Expected: refused with the message to mark each payment, not a pattern that matches nothing or everything. Test: Task 3 `TestInterestPickNeedsWords`.
4. **Money in transit:** Jordan moves money out of savings for a payoff before it posts. Expected: a shortfall shows; marking the payoff handled removes that payoff from the check and the warning goes. Test: Task 8 `TestHandledPayoffLeavesCoverage`.
5. **Two viewers, two answers:** Casey sees a promotion of their own that Jordan does not, and only Jordan's savings are shared with Casey. Expected: each sees a check of what they can see; Riley, view only, dismisses the shortfall for Riley alone. Test: Task 8 `TestCoverageUsesWhatTheViewerSees` and Task 9 `TestShortfallDismissIsPersonal`.

## Branches

One pull request per milestone, pushed after the previous one merges. Start milestone 2 while milestone 1's checks run (owner's standing instruction). Titles use `feat:`.

| Milestone | Branch | Tasks |
|---|---|---|
| 1 Rate, interest and the comparison | `savings` (carries the design and this plan) | 1 to 7 |
| 2 Coverage, help and designs | `savings-coverage` | 8 to 12 |

The split is the one asked for. The code agrees with it: milestone 2 reads promotion plans and savings balances but nothing milestone 1 stores, so milestone 1 ships whole without it.

## File Structure

```
internal/db/migrations/00008_savings.sql            S1
internal/db/migrations/00009_savings_coverage.sql   S2
internal/money/savings.go, loan.go                  S4, S5, S10
internal/match/match.go                             SameWords (S6)
internal/accounts/savings.go                        S3, S6, S7 (rates, pick, marks, SavingsFor)
internal/accounts/ratecheck.go                      S8, S9 (checkRate, warnings, dismiss)
internal/accounts/coverage.go                       S14, S15, S16
internal/accounts/loan.go                           S10 (SavingsChoices)
internal/accounts/manual.go, readers.go             Transaction.Interest
internal/accounts/accounts.go                       S13
internal/accounts/sync.go, promoplan.go             Attention fields, NeedsAttention order, visiblePlans
internal/api/savings.go, internal/mcp/tools_savings.go   S11, S12, S17
web/src/lib/savings.ts and the S18 components
```

---

## Milestone 1: Rate, interest and the comparison

### Task 1: Schema and the savings math

**Files:**
- Create: `internal/db/migrations/00008_savings.sql`, `internal/money/savings.go`, `internal/money/savings_test.go`
- Modify: `internal/money/loan.go` (`SavingsGrowth` per S10), `internal/money/loan_test.go`, `internal/match/match.go`, `internal/match/match_test.go`, `internal/db/migrate_test.go` (version 8), `internal/db/constraints_test.go`, `internal/admin/admin.go` (`hasDataSQL`), `.claude/skills/money-rules/SKILL.md` (S4, S5 and the S10 growth rule, one line each, and a "Savings" row in the tests table)

**Interfaces:**
- Produces: S1 tables; `money.PeriodRate`, `money.PeriodRateScale`, `money.APYPeriodRate`, `money.PeriodInterest`, `money.ImpliedAPY`, `money.ErrImplied`, `money.MeanRate`, `money.RateMarginBP`; `match.SameWords(a, b string) bool`.

- [ ] **Step 1: Write the failing tests**
  - `TestAPYPeriodRate`: `(410, 12)` is 3354094899; `(1200, 12)` is 9488792934; `(0, 12)` is 0; `(10000, 12)` is 59463094359; `(410, 1)` is 41000000000; `(10001, 12)` and `(410, 0)` are `ErrInterest`. Property: for each case, `(scale+r)^n * 10000 <= (10000+apy) * scale^n < (scale+r+1)^n * 10000` checked with `math/big`.
  - `TestPeriodInterest`: 1000000 cents at 3354094899 is 3354; 10000 at 9488792934 is 95; 1 at 500000000000 is 1 (half up); 1 at 499999999999 is 0; `MaxInt64` cents at 59463094359 does not overflow and equals the `math/big` result; a negative balance is `ErrInterest`.
  - `TestImpliedAPY`: `balanceDays` 60000000 ($20,000.00 for 30 days): interest 6210 gives 385, 6440 gives 400, 6439 gives 399, 6772 gives 421, 6771 gives 420, 0 gives 0. `balanceDays` 0 or -1, and interest -1, are `ErrImplied`; interest 60000000 (above 100%) is `ErrImplied`.
  - `TestMeanRate`: 16 days at 410 and 14 at 385 give 398; `[410, 411]` gives 411; empty is `ErrInterest`.
  - `TestSavingsGrowth` now expects `[10000, 10000]` at 1200 to give 20095 (was 20100). `TestCompareOverflow`'s comment reads 2^100 for 100% APY over 1200 months; its assertions stay.
  - `TestSameWords` in `internal/match`: "INTEREST PAID 11/30" and "Interest paid 12/31" true; "INTEREST PAID" and "INTEREST ADJUSTMENT" false; "Interest" and "Interest paid" false; "0001234" and "0001234" false (no words).
  - `TestMigrateFromEmpty` expecting version 8; constraint tests `TestSavingsRateRange` (-1 and 10001 fail) and `TestSavingsRateUniquePerDate`.
- [ ] **Step 2:** `go test ./internal/money ./internal/match ./internal/db ./internal/admin`. Expected: FAIL.
- [ ] **Step 3:** Write the migration (comments on each column as `00007_loans.sql` does) and the math per S4, S5 and S10. No floats.
- [ ] **Step 4:** `go test -race ./internal/money ./internal/match ./internal/db ./internal/admin`. Expected: PASS, `TestCompare` unchanged (it builds its expectations from `SavingsGrowth`), `TestHasDataSQLNamesEveryRestrictingTable` green.
- [ ] **Step 5:** Commit: `feat(money): APY period rates and the implied APY`.

### Task 2: Rate rows

**Files:**
- Create: `internal/accounts/savings.go`, `internal/accounts/savings_test.go`
- Modify: `internal/accounts/accounts.go` (S13: `kindRecord` gains `SavingsRates []rateRecord`, `InterestPick *pickRecord`; `dropForKind` and `RemoveAccount`), `internal/accounts/export_test.go` (`RateOn = rateOn`)

**Interfaces:**
- Produces: `type SavingsRate struct{ FromOn time.Time; RateBP money.RateBP }`; `ActionRateSet = "rate.set"`, `ActionRateRemoved = "rate.removed"`; `SetSavingsRate`, `RemoveSavingsRate` (S3); `func (s *Service) SavingsRates(ctx, actor money.PersonID, accountID int64) ([]SavingsRate, error)` newest first; `rateOn([]SavingsRate, time.Time) (money.RateBP, bool)`; `readSavingsRates(ctx, q querier, accountID int64) ([]SavingsRate, error)`.

- [ ] **Step 1: Write the failing tests** (use `newDueFixture`; a savings account from `f.manualOf(jordan, accounts.KindSavings, "High-Yield Savings", 1845012, "2026-01-01")`):
  - `TestRateOn`: rows 450 from 2026-01-01, 435 from 2026-03-01, 410 from 2026-09-01: 2025-12-31 gives false; 2026-01-01 gives 450; 2026-08-31 gives 435; 2026-12-16 gives 410; a row 400 from 2027-01-01 does not change 2026-12-16.
  - `TestSetAndRemoveSavingsRate`: Casey (edit) sets 410 from 2026-09-01, Jordan sets 435 from 2026-03-01 and 450 from 2026-01-01; Riley (view) reads them newest first and gets ErrForbidden on a set; the same date replaces the rate; the same rate again writes no history row; three `rate.set` rows, one `rate.removed` after removing 2026-01-01; removing it again is ErrNotFound.
  - `TestSavingsRateValidation`: a card is a ValidationError on `fromOn` "Only a savings account has a rate."; 10001 on `rateBp`; a zero date on `fromOn`.
  - `TestKindChangeDropsSavings` and `TestRemoveAccountDeletesSavings` (S13).
- [ ] **Step 2:** `go test ./internal/accounts -run 'RateOn|SavingsRate|DropsSavings|DeletesSavings'`. Expected: FAIL.
- [ ] **Step 3:** Implement S3 and S13, modeled on `escrow.go`.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): savings rates and their history`.

### Task 3: The interest pick, marks and interest earned

**Files:**
- Modify: `internal/accounts/savings.go`, `savings_test.go`, `internal/accounts/manual.go` (`Transaction.Interest`), the list readers in `internal/accounts/readers.go`, `internal/accounts/accounts.go` (S13 marks), `due_test.go` (helper `f.syncedTxDesc(acct int64, on string, cents money.Cents, desc string) int64`)

**Interfaces:**
- Consumes: `match.SameWords`, `rateOn`.
- Produces: `ActionInterestPicked = "interest.picked"`, `ActionInterestCleared = "interest.cleared"`, `ActionInterestMarked = "interest.marked"`, `ActionInterestUnmarked = "interest.unmarked"`; `SetInterestPick`, `ClearInterestPick`, `MarkInterest`, `func (s *Service) ClearInterestMark(ctx, actor money.PersonID, transactionID int64) error` (S6); `type InterestPayment struct{ TransactionID int64; On time.Time; Amount money.Cents; Description string }`; `interestPayments(ctx, q querier, accountID int64, manual bool) ([]InterestPayment, error)` oldest first; `type InterestPick struct{ Description string; TransactionID *int64; Latest *InterestPayment }`; `type InterestMonth struct{ Month time.Month; Amount money.Cents; Pending, Future bool }`; `type Savings struct{ AccountID int64; Manual bool; Rates []SavingsRate; Current *SavingsRate; Pick *InterestPick; Year int; Months []InterestMonth; YearTotal money.Cents; Years []int; Check RateCheck }`; `func (s *Service) SavingsFor(ctx, actor money.PersonID, accountID int64, year int) (Savings, error)` (year 0 is the current year; other kinds are a ConflictError "Only a savings account has savings details.").

- [ ] **Step 1: Write the failing tests** (today 2026-12-16; a synced savings account with "INTEREST PAID 10/31" +6100 on 2026-10-31, "INTEREST PAID 11/30" +6210 on 2026-11-30, "Transfer from checking" +50000 on 2026-11-05, "INTEREST PAID ADJ" -100 on 2026-11-06):
  - `TestInterestPickMatches`: Jordan picks the Nov 30 transaction; `interestPayments` lists Oct 31 and Nov 30 only; marking the transfer true adds it; marking Oct 31 false drops it; `ClearInterestMark` on Oct 31 brings it back; history has `interest.picked`, two `interest.marked`, one `interest.unmarked`.
  - `TestInterestPickNeedsWords` (Review Focus 3): picking a "0001234" transaction is the S6 ValidationError.
  - `TestInterestPickRules`: an outgoing or pending transaction, or one on another account, is a ValidationError on `transactionId`; a manual account's pick is the S6 manual ValidationError; Riley (view) gets ErrForbidden; `ClearInterestPick` without a pick is ErrNotFound.
  - `TestManualInterestMarks`: on a manual savings account, two hand entries marked true are its interest; marking an outgoing entry true is "Only money in can be interest."
  - `TestSavingsInterestEarned`: `SavingsFor(jordan, acct, 0)` has 12 months, October 6100, November 6210, December `Pending`, `YearTotal` 12310, `Years` `[2026]`; with no pick and no marks, December is not pending; `SavingsFor(..., 2025)` has no pending or future months; year 1999 and 2027 are ValidationErrors on `year`.
  - `TestTransactionsShowInterest`: `Transactions` returns `Interest` true on the two payments only.
- [ ] **Step 2:** `go test ./internal/accounts -run 'Interest'`. Expected: FAIL.
- [ ] **Step 3:** Implement S6 and S7. `SavingsFor` leaves `Check` at its zero value until Task 4.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): the interest payment and interest earned`.

### Task 4: The rate check and its warning

**Files:**
- Create: `internal/accounts/ratecheck.go`, `internal/accounts/ratecheck_test.go`
- Modify: `internal/accounts/sync.go` (`Attention` fields, `KindAttentionRate = "rate"`, `NeedsAttention` order per S9), `internal/accounts/savings.go` (`SavingsFor` fills `Check`), `export_test.go` (`CheckRate = checkRate`)

**Interfaces:**
- Consumes: `money.ImpliedAPY`, `money.MeanRate`, `money.RateMarginBP`, `rateOn`, `interestPayments`.
- Produces: `type DayBalance struct{ Day time.Time; Balance money.Cents }`; `type RateCheck struct{ Ran bool; Reason string; TransactionID int64; InterestOn, PeriodFrom, RateFrom time.Time; Days, MissingDays int; Interest, BalanceDays money.Cents; ImpliedBP, TypedBP money.RateBP; Differs, ChangedInPeriod bool }`; reason constants `CheckManual`, `CheckNoInterest`, `CheckNoEarlierPayment`, `CheckPeriod`, `CheckNoRate`, `CheckMissingBalances`, `CheckNoBalance` with the S8 strings; `checkRate(payments []InterestPayment, rates []SavingsRate, balances []DayBalance) RateCheck` (balances oldest first, from the latest one before the period); `Attention` gains `TransactionID *int64; InterestOn, RateFrom *time.Time; ImpliedBP, TypedBP money.RateBP`; `func (s *Service) DismissRateWarning(ctx, actor money.PersonID, accountID, transactionID int64) error`.

- [ ] **Step 1: Write the failing tests.** Pure `checkRate` cases share a base: payments 6100 on 2026-10-31 and 6210 on 2026-11-30, a balance of 2000000 on every day from 2026-10-31 to 2026-11-29, a rate of 410 from 2026-09-01.
  - `TestCheckRate`: base gives `Ran`, `Days` 30, `BalanceDays` 60000000, `Interest` 6210, `ImpliedBP` 385, `TypedBP` 410, `Differs`, not `ChangedInPeriod`, `PeriodFrom` 2026-10-31, `RateFrom` 2026-11-01, `TransactionID` of the Nov 30 payment.
  - `TestCheckRateMargin`: interest 6440 (400) and 6771 (420) do not differ; 6439 (399) and 6772 (421) do.
  - `TestCheckRateWeightsRatesByDays`: a second row 385 from 2026-11-16 gives `TypedBP` 398 and `ChangedInPeriod` true.
  - `TestCheckRateFillsMissingDays`: rows 2000000 from Oct 31 to Nov 14, 2100000 on Nov 15, none on Nov 16 and 17, 2100000 from Nov 18 to Nov 29: `MissingDays` 2, `BalanceDays` 61500000. Without Oct 31 and with a 1990000 row on Oct 30: Oct 31 is filled from Oct 30. With no row before Nov 1: Oct 31 is filled from Nov 1 and counts as missing.
  - `TestCheckRateMissingCutoff`: 3 missing days runs; 4 is `missing-balances`.
  - `TestCheckRateSkipsLongPeriod` (Review Focus 1): payments on 2026-09-30 and 2026-11-30 give `period`; payments on 2026-11-20 and 2026-11-30 give `period`.
  - `TestCheckRateSumsSameDayPayments` (Review Focus 2): 6000 and 210 on Nov 30 give `Interest` 6210 and `ImpliedBP` 385.
  - `TestCheckRateReasons`: no payments `no-interest`; one payment `no-earlier-payment`; first rate row 2026-11-05 `no-rate`; every balance 0 `no-balance`.
  - Database: `TestRateWarning`: the base on a synced savings account Jordan shares with Riley (view): both get one `rate` item with `ImpliedBP` 385, `TypedBP` 410, `InterestOn` 2026-11-30, listed after a promotion warning and before a connection error; a manual account with the same marks gets none and its `Check.Reason` is `manual`; a hidden account gets none.
  - `TestRateWarningClears`: Jordan adds 385 from 2026-11-01: gone. Separately, Riley dismisses it: gone for Riley, still there for Jordan; a December payment on 2026-12-31 (today 2027-01-02) is checked again. A transaction from another account is ErrNotFound.
- [ ] **Step 2:** `go test ./internal/accounts -run 'CheckRate|RateWarning'`. Expected: FAIL.
- [ ] **Step 3:** Implement S8 and S9. `rateWarnings(ctx, tx, actor)` lists the accounts with `listAccounts(ctx, tx, actor, ViewOurs, false, today)` and reads balances from `account_balances`.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS, every promotion warning test still green.
- [ ] **Step 5:** Commit: `feat(accounts): check the savings rate against the interest paid`.

### Task 5: The comparison uses the savings APY

**Files:**
- Modify: `internal/accounts/loan.go` (`SavingsChoices`), `internal/accounts/loan_test.go`

**Interfaces:**
- Consumes: `rateOn`, `readSavingsRates`, `listAccounts`, `money.Compare` (now APY).
- Produces: `type SavingsChoice struct{ AccountID int64; Name string; Balance money.Cents; RateBP money.RateBP }`; `LoanSummary.SavingsChoices []SavingsChoice` (never nil).

- [ ] **Step 1: Write the failing tests:**
  - `TestLoanSavingsChoices`: Jordan's "High-Yield Savings" ($18,450.12, 410 from 2026-09-01), "Emergency Fund" ($25,000.00, 435 from 2026-01-01), "Old Savings" ($900.00, no rate), and a hidden savings account with a rate: choices are Emergency Fund (435) then High-Yield Savings (410). Riley, who sees the loan but no savings account, gets none.
  - `TestLoanComparison` keeps asserting `Comparison` equals `money.Compare` on the same inputs; its savings rate is now an APY, so only its expected figures from `Compare` change.
- [ ] **Step 2:** `go test ./internal/accounts -run 'Loan'`. Expected: FAIL.
- [ ] **Step 3:** Implement S10's `SavingsChoices` inside `LoanFor`'s snapshot. Update the `LoanFor` doc comment: the savings rate is an APY.
- [ ] **Step 4:** `go test -race ./internal/accounts ./internal/money`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): the loan comparison offers the savings rates`.

### Task 6: API and MCP for savings

**Files:**
- Create: `internal/api/savings.go`, `internal/api/savings_test.go`, `internal/mcp/tools_savings.go`, `internal/mcp/tools_savings_test.go`
- Modify: `api/openapi.yaml` (S11), `internal/api/sync.go` (`toAttention`), `internal/api/accounts.go` (`toTransaction`), `internal/api/loans.go` (`savingsChoices`), `internal/mcp/tools_read.go` (`toAttentionOut`, `get_loan` per S12), `internal/mcp/registry.go`, `internal/mcp/tools_accounts_test.go` (count 30), `CLAUDE.md` (the tool count); run `just gen`

**Interfaces:**
- Consumes: Tasks 2 to 5.
- Produces: generated `Savings`, `SavingsRate`, `SavingsRateInput`, `InterestPickInput`, `InterestMarkInput`, `RateCheck`, `InterestMonth`, `SavingsChoice`, `RateWarningDismissal`; the `rate` Attention fields. `RateCheck.reason` is an enum of the S8 strings; `RateCheck` carries `estimated: true` when it ran.

- [ ] **Step 1: Write the failing tests:**
  - API: `TestGetSavings` (the Task 3 and 4 figures, `year` query, 409 for a card, 404 without rights, 422 for year 1999), `TestSetSavingsRate` (204, 403 view only, 422 on a card, 422 for 10001), `TestRemoveSavingsRate` (204, 404), `TestInterestPick` (204 set, 422 manual, 204 clear, 404 clear again), `TestMarkInterest` (204, 422 outgoing, 204 clear, 404 clear again), `TestDismissRateWarning` (204, 404 for another account's transaction), `TestAttentionRate` (kind `rate` with its fields), `TestTransactionInterestFlag`, `TestGetLoanSavingsChoices`.
  - MCP: `TestGetSavingsTool` (rates newest first as percent strings, months, the check with its reason), `TestSaveSavingsSetsRate` (needs Allow changes; refused without it), `TestSaveSavingsMarksInterest`, `TestListAttentionRate`, `TestGetLoanSavingsChoices`. `TestEveryOperationHasAToolOrAReason` passes.
- [ ] **Step 2:** `go test ./internal/api ./internal/mcp`. Expected: FAIL.
- [ ] **Step 3:** Add the operations, `just gen`, the handlers (translation only) and the two tools. `save_savings` takes `action` (`set_rate`, `remove_rate`, `set_interest_pick`, `clear_interest_pick`, `mark_interest`, `clear_interest_mark`, `dismiss_rate_warning`), `account_id`, `transaction_id`, `from_on`, `rate` (percent string), `interest` (boolean).
- [ ] **Step 4:** `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(api): savings rates, interest and the rate warning`.

### Task 7: The savings pages and the comparison choice

**Files:**
- Create: `web/src/lib/savings.ts`, `web/src/lib/savings.test.ts`, `web/src/lib/components/SavingsRate.svelte`, `InterestChart.svelte`, `InterestPick.svelte`, `web/e2e/savings.spec.ts`
- Modify: the account screen `web/src/routes/(app)/accounts/[id]/+page.svelte` and `+page.ts` (savings section for kind `savings`; `?rate=&from=` opens Change rate), `TransactionList.svelte` and `web/src/lib/account.ts` (`rowTag` gains `'Interest'`; Mark as interest and Not interest on a savings account with edit rights), `PayFasterOrSave.svelte` and `web/src/lib/loan.ts` (S10 choices), the Overview (rate warning row with Update the rate and Dismiss), `web/src/lib/overview.ts` (`attentionKey` uses `transactionId`; `attentionHref` for `rate`), `web/src/lib/historyText.ts` and its test (the six S3 and S6 actions)

**Interfaces:**
- Consumes: `getSavings`, `setSavingsRate`, `removeSavingsRate`, `setInterestPick`, `clearInterestPick`, `markInterest`, `clearInterestMark`, `dismissRateWarning`, `getLoan.savingsChoices`.
- Produces: in `savings.ts`: `formatApy(bp: number): string`; `rateLine(current?: SavingsRate): string`; `rateWarningText(a: Pick<Attention, 'interestOn' | 'impliedBp' | 'typedBp'>): string`; `rateWarningHref(a): string`; `rateFormFromQuery(params: URLSearchParams): { rate: string; from: string } | null`; `checkReasonText(c: RateCheck): string`; `interestBars(months: InterestMonth[]): Bar[]` with `Bar = { label: string; heightPct: number; amountText: string; pending: boolean; future: boolean }`; `pickText(p: InterestPick): string`.

- [ ] **Step 1: Write the failing tests:**
  - Vitest: `formatApy(410)` "4.10%", `formatApy(385)` "3.85%", `formatApy(0)` "0.00%", `formatApy(10000)` "100.00%". `rateLine` gives "Earning 4.10% since Sep 1, 2026" and, with no rate, "No rate set". `rateWarningText({interestOn: '2026-11-30', impliedBp: 385, typedBp: 410})` is exactly "The rate may have changed. November's interest suggests about 3.85%, not 4.10%."; `rateWarningHref` is `/accounts/7?rate=385&from=2026-11-01`; `rateFormFromQuery` reads it back as `{ rate: '', from: '2026-11-01', hint: "myFi's estimate: about 3.85%" }`, gives no hint for a bad rate and null for a bad date. `rateDateTaken` refuses correcting a row onto another row's date. `checkReasonText` has one sentence per reason, for example `period`: "The interest payment before this one is more than 45 days or fewer than 20 days earlier, so the rate was not checked." and, when it ran without a difference, "The interest paid matches the rate (estimate: about 4.08%)." `interestBars` scales heights to the largest month (100), gives pending a 0 height with `pending` true, and `amountText` "$62.10". `pickText` is "myFi counts transactions like this one as interest: \"INTEREST PAID\" on Nov 30, $62.10." `rowTag` gives "Interest". `historyText` cases: "Jordan set the rate to 4.10% from Sep 1, 2026", "Jordan picked the interest payment \"INTEREST PAID 11/30\"", "Jordan marked a $500.00 transaction as not interest". `comparisonChoices` (in `loan.ts`) starts on the first choice and gives its rate as "4.10".
  - e2e `a savings account keeps its rate and interest`: `signInNew`; a manual savings account; Change rate to 4.10 from the first of last month, with a loading state; two hand entries "Interest paid" marked as interest from the transaction list; the chart shows two bars and the year total, Show as table lists the same amounts; rate history lists newest first; Remove takes a row out.
  - e2e `the loan comparison starts with the savings rate`: the same person adds a manual loan with details; the loan page's "Savings rate (APY)" field holds 4.10, and typing an extra amount shows both sides.
  - The rate warning needs synced daily balances, which the e2e fake Bridge does not give; Vitest and `TestAttentionRate` cover it.
- [ ] **Step 2:** `cd web && npm exec --no -- vitest run src/lib/savings.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Build the components per S18. Loading states on every save, Skeleton while `getSavings` loads, `LoadFailed` on error. Bar heights go through a `style:` directive the Content Security Policy allows, as `LoanSchedule.svelte` does. Hover and tap show the amount; Show as table is a button.
- [ ] **Step 4:** `just check` and `just e2e`. Expected: PASS in all four projects, phone layouts included.
- [ ] **Step 5:** Commit: `feat(web): the savings account screen`.

---

## Milestone 2: Coverage, help and designs

### Task 8: The coverage check

**Files:**
- Create: `internal/db/migrations/00009_savings_coverage.sql`, `internal/accounts/coverage.go`, `internal/accounts/coverage_test.go`
- Modify: `internal/accounts/promoplan.go` (extract `visiblePlans(ctx, tx pgx.Tx, actor money.PersonID, days financeday.Days, today time.Time) ([]visiblePlan, error)` with `visiblePlan{plan PromoPlan; accountName string; payoffHandled bool}`, used by `promotionWarnings`), `internal/db/migrate_test.go` (version 9), `internal/admin/admin.go`, `export_test.go` (`CoverageOf = coverageOf`)

**Interfaces:**
- Consumes: `PromoPlan`, `listAccounts`.
- Produces: `type CoveragePayoff struct{ Key string; AccountID int64; AccountName string; PromotionID *int64; Name string; On time.Time; Amount money.Cents; AmountUnknown, Predicted, ResultPredicted, Covered bool; Left, Short money.Cents }`; `type Coverage struct{ Ran bool; Savings money.Cents; SavingsPredicted bool; Payoffs []CoveragePayoff; Total, TotalShort money.Cents; ShortCount int }`; `coverageOf(savings money.Cents, savingsPredicted bool, payoffs []CoveragePayoff) Coverage` (payoffs already in order); `func (s *Service) SavingsCoverage(ctx, actor money.PersonID) (Coverage, error)`.

- [ ] **Step 1: Write the failing tests:**
  - `TestCoverageOf` (pure, the approved mockup): savings 1845012; Couch promo 384000 on 2027-03-12, Appliance promo 920000 on 2027-08-03, Furnace promo 661000 on 2028-01-20: Couch Covered, `Left` 1461012; Appliance Covered, `Left` 541012; Furnace `Short` 119988; `Total` 1965000, `TotalShort` 119988, `ShortCount` 1. Adding Desk promo 50000 on 2028-03-01: `Short` 50000, `TotalShort` 169988, `ShortCount` 2. A predicted Appliance amount makes Appliance and Furnace `ResultPredicted`, not Couch. An unknown amount between them takes nothing. Savings of -5000 start at 0.
  - `TestCoverageOrder`: two payoffs on the same date go by account name ("Alpha Card" before "beta store card"), then promotion name.
  - `TestSavingsCoverage` (database): Jordan's manual savings $18,450.12 and a card with three promotions whose confirmed balances are chosen so the payoff amounts are 384000, 920000 and 661000 (each balance is the payoff amount plus the payments due before its payoff date); the result matches `TestCoverageOf`. A hidden savings account and a euro savings account add nothing. With no savings account, `Ran` is false.
  - `TestCoverageLeavesOut`: a promotion paid off (remaining 0), one whose payments clear it before the payoff date, a card promotion with `PayoffPaid`, and a promotion without payoff days uses its end date and its predicted amount.
  - `TestHandledPayoffLeavesCoverage` (Review Focus 4): Jordan's savings drop below the Furnace payoff; it is short; marking the promotion account's payoff item handled removes it from the list.
  - `TestCoverageUsesWhatTheViewerSees` (Review Focus 5): Jordan shares the savings account with Casey; Casey's own promotion appears in Casey's check and not in Jordan's.
- [ ] **Step 2:** `go test ./internal/accounts ./internal/db ./internal/admin -run 'Coverage|Migrate|HasData'`. Expected: FAIL.
- [ ] **Step 3:** Write the migration and implement S14. `promotionWarnings` keeps its behavior on top of `visiblePlans`.
- [ ] **Step 4:** `go test -race ./internal/accounts ./internal/db ./internal/admin`. Expected: PASS, every promotion warning test green.
- [ ] **Step 5:** Commit: `feat(accounts): check that savings cover the 0% payoffs`.

### Task 9: The shortfall warning and the payoff warning note

**Files:**
- Modify: `internal/accounts/coverage.go` (warning, dismissal), `internal/accounts/sync.go` (`Attention` gains `TotalShort money.Cents; ShortCount int; SavingsChecked bool; SavingsShort money.Cents`; `KindAttentionShortfall = "shortfall"`; `NeedsAttention` order per S9), `internal/accounts/promoplan.go` (S16), `coverage_test.go`

**Interfaces:**
- Consumes: `Coverage`, `visiblePlans`.
- Produces: `func (s *Service) DismissShortfallWarning(ctx, actor money.PersonID) error`; the S15 and S16 `Attention` fields.

- [ ] **Step 1: Write the failing tests:**
  - `TestShortfallWarning`: the Task 8 case gives one `shortfall` item: `Message` "Furnace promo", `Amount` 119988, `PayoffOn` 2028-01-20, `ShortCount` 1, listed after promotion warnings and before rate warnings. With Desk promo, still one item, `TotalShort` 169988, `ShortCount` 2. Once savings cover every payoff, none.
  - `TestShortfallDismiss`: dismissing hides it; a smaller shortfall stays hidden; `TotalShort` growing by a cent shows it again; the same total with another payoff now short shows it again. Dismissing with no shortfall is the ConflictError.
  - `TestShortfallDismissIsPersonal` (Review Focus 5): Riley (view only on both accounts) dismisses; Jordan still sees it.
  - `TestNoShortfallWithoutSavings`: no savings account gives no shortfall item and leaves promotion warnings unchanged with `SavingsChecked` false.
  - `TestPayoffWarningSaysWhetherSavingsCover`: the Couch promo's 30-day warning has `SavingsChecked` and `SavingsShort` 0; the Furnace one, 30 days out, has `SavingsShort` 119988.
- [ ] **Step 2:** `go test ./internal/accounts -run 'Shortfall|SavingsCover'`. Expected: FAIL.
- [ ] **Step 3:** Implement S15 and S16.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): warn when savings fall short of the payoffs`.

### Task 10: API and MCP for coverage

**Files:**
- Modify: `api/openapi.yaml` (S17), `internal/api/savings.go`, `savings_test.go`, `internal/api/sync.go`, `internal/mcp/tools_savings.go`, `tools_savings_test.go`, `internal/mcp/tools_read.go` (`toAttentionOut`); run `just gen`

**Interfaces:**
- Consumes: Tasks 8 and 9.
- Produces: generated `SavingsCoverage`, `CoveragePayoff`; the `shortfall` Attention fields and the promotion `savingsChecked`, `savingsShortCents`.

- [ ] **Step 1: Write the failing tests:** API `TestGetSavingsCoverage` (the Task 8 figures, `ran` false without savings, predicted flags), `TestDismissShortfallWarning` (204, then 409 with savings covering), `TestAttentionShortfall`, `TestAttentionPromotionSavingsNote`. MCP `TestGetSavingsCoverage` (through `get_savings` with `coverage: true`), `TestSaveSavingsDismissesShortfall`. `TestEveryOperationHasAToolOrAReason` passes and the tool count stays 30.
- [ ] **Step 2:** `go test ./internal/api ./internal/mcp`. Expected: FAIL.
- [ ] **Step 3:** Add the operations, `just gen`, the handlers and tool changes (`save_savings` action `dismiss_shortfall_warning`).
- [ ] **Step 4:** `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(api): the savings coverage check`.

### Task 11: Coverage pages

**Files:**
- Create: `web/src/lib/components/SavingsCoverage.svelte`, `web/e2e/savings-coverage.spec.ts`
- Modify: `web/src/lib/savings.ts` and its test, `web/src/lib/promoPlan.ts` and its test (S16 note), `web/src/lib/overview.ts` (`splitAttention` puts `shortfall` in the warnings, after `promotion`; `attentionKey`, `attentionHref` to the first savings account), the Overview (the shortfall row in the attention color with Dismiss), the account screen (coverage between the rate line and interest earned, only when `payoffs` is not empty)

**Interfaces:**
- Consumes: `getSavingsCoverage`, `dismissShortfallWarning`.
- Produces: `shortfallText(a: Pick<Attention, 'message' | 'amountCents' | 'payoffOn' | 'totalShortCents' | 'shortCount'>): string`; `coverageRows(c: SavingsCoverage): CoverageRow[]` with `CoverageRow = { title: string; amountText: string; byText: string; result: string; tone: 'ok' | 'short' | 'unknown'; predicted: boolean }`; `coverageTotals(c): { payoffs: string; savings: string }`.

- [ ] **Step 1: Write the failing tests:**
  - Vitest: `shortfallText` gives exactly "Savings are $1,199.88 short of the Furnace promo payoff on Jan 20, 2028." for one short, and adds " In all, savings are $1,699.88 short." for two. `coverageRows` gives "Couch promo (Store card)", "$3,840.00", "by Mar 12, 2027", "Covered, $14,610.12 left", and "Short by $1,199.88" for Furnace, with `predicted` from `resultPredicted`; an unknown amount gives "Amount not known". `coverageTotals` gives "All payoffs $19,650.00" and "Savings $18,450.12". `warningText` (promoPlan) appends " Savings cover it." or " Savings are $1,199.88 short of it." and nothing when `savingsChecked` is false. `splitAttention` puts `shortfall` after `promotion` in `warnings`.
  - e2e `savings that fall short warn on the Overview`: `signInNew`; a manual savings account with $100.00 and a manual promotion account owing more than $100.00 with payoff days set (the shortfall shows at once, not 30 days out); the Overview's warnings card shows "Savings are $" ... "short of the" with the attention class; the savings screen lists Short; Dismiss hides it with a loading state.
- [ ] **Step 2:** `cd web && npm exec --no -- vitest run src/lib/savings.test.ts src/lib/promoPlan.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Build the component and the warning. The list's explanation line reads "Payoffs in date order, each paid from what is left after the one before. Today's balance only."
- [ ] **Step 4:** `just check` and `just e2e`. Expected: PASS in all four projects.
- [ ] **Step 5:** Commit: `feat(web): do savings cover the 0% payoffs`.

### Task 12: Help, guide and designs

**Files:**
- Create: `web/src/routes/(app)/help/savings/+page.svelte`, `docs/user/src/accounts/savings.md`
- Modify: the help index `web/src/routes/(app)/help/+page.svelte`, `docs/user/src/SUMMARY.md` (Savings after Loans), the loans and promotions help and guide pages (the comparison reads the savings APY; the payoff warning says whether savings cover it), the Overview guide (the two new warnings), `CLAUDE.md` (Status: phase 7 design and plan, built; package map: `internal/money` savings math, `internal/match` `SameWords`, `internal/accounts` rates, interest, rate check, coverage; the tool count), `docs/superpowers/specs/2026-12-11-myfi-design.md` section 8, `2026-12-12-myfi-bank-sync-design.md` and `2026-12-15-myfi-loans-design.md` (a dated note pointing to the phase 7 design for the changes its section 9 lists)

- [ ] **Step 1:** Write the help page and guide page with the same words: set and correct the rate (APY), pick the interest payment and correct a match, read interest earned, what the rate warning means and how to clear it, what the coverage check counts, and what to do after moving money for a payoff (mark the payoff handled or dismiss). Instructions only.
- [ ] **Step 2:** `just site`. Expected: the guide builds.
- [ ] **Step 3:** `just check` and `just e2e` (`help.spec.ts` lists the new topic). Expected: PASS.
- [ ] **Step 4:** Commit: `docs: savings in the help and designs`.
