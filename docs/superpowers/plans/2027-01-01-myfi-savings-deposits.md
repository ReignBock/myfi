# Savings deposits Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Tie each 0% promotion to the one savings account that pays it off, plan what goes into that account every finance day, and say whether that is enough.

**Architecture:** A pure walk in `internal/money` decides Covered or Short. `internal/accounts` resolves payoff accounts, stores deposits, matches money in to finance-day periods, and gives the walk its figures. The finance day, the look-ahead, the Overview and the suggestions read the same deposit state, so they agree.

**Tech Stack:** Go, PostgreSQL (pgx, goose), OpenAPI with generated Go and TypeScript, Svelte 5, Vitest, Playwright, MCP.

**Spec:** `docs/superpowers/specs/2026-12-23-myfi-savings-deposits-design.md`. Read it with this plan. Where they differ, "Decisions" below says why.

## Global Constraints

- Read `CLAUDE.md` and the skill each task names before you start it.
- Money is integer cents. No floats, in Go or in the pages. A deposit is $0.01 to `money.MaxBillCents`.
- Terms, exactly: **Savings deposit**, **Payoff account**, **Pay off by**, **Savings cover**. Values: `Covered`, `Short $X`, `Unknown`, `Pick an account`.
- US dollars only. A promotion or savings account in another currency takes no part.
- myFi never moves money. Interest is never in the cover check.
- Use the service clock (`s.today()`), never `time.Now()`.
- Every new operation has an MCP tool. Changes need the Allow changes switch.
- Copy has no em-dashes and no emoji. Made-up names and amounts only: this repository is public.
- Run Go, `just` and `psql` only through `nix develop path:./nix --command` from the worktree, and check first that `$PGHOST` is inside it.
- Locally, run only the tests of the code you change. Full Go and browser suites run in CI. A changed screen runs its spec on `desktop-dark`, then `phone-dark`.
- From Task 4 until Task 8 the pages do not match the API, so `svelte-check` fails. In Tasks 4 to 7 run `golangci-lint` and the Redocly lint instead of `just lint`. Task 8 ends with `just lint` passing.
- One commit per task, with a Conventional Commit title. Never push.

## Decisions

The app gained bills, splits and dated terms after the spec was written. These settle what that leaves open. Numbers 1, 2, 5, 10 and 14 change or add to what the approved spec says, so the owner confirms them by approving this plan. The rest are builder's calls.

1. **A promotion someone cannot see.** A savings account can pay off a promotion that one of its viewers cannot see. The check still counts it, or it would say Covered when it is not. That viewer's list reads "Another promotion" with its date and amount, as a hidden split bill already reads "Split bill".
2. **The default payoff account** is the only US dollar savings account, not hidden, that the promotion's **owner** can see. Every viewer then gets the same one. A chosen account that is hidden, or that the owner can no longer see, counts as not chosen until that changes back.
3. **A split promotion.** Its payer pays the payoff. When the payer cannot see the payoff account, the payoff leaves the payer's own Paid from account and no Savings cover shows.
4. **What is left to pay** stays the payoff plus the overdue payments (`PromoPlan.left`), as `docs/design.md` section 8 says. An overdue payment of a promotion in the walk is not taken out a second time as an amount due.
5. **Money out** of the payoff account counts through the Pay off by day itself, not only before it. Otherwise Savings cover could say Covered on a day the look-ahead shows the account run out.
6. **What counts as money out:** amounts due whose details name the account as Paid from, bills paid from it, and expected money out on it. The Spending Budget and items without a Paid from account do not count.
7. **Typed transfers count once.** A typed transfer's other side that the bank has yet to report already left the From account. It closes the allocation, and is still to come in the cover check.
8. **A tick belongs to the period that holds its date,** so a change of finance days never loses it.
9. **Correct the deposit** looks only at periods that began on or after the day the deposit was last set. Otherwise accepting a raise would at once offer to lower it again.
10. **One item per problem.** A payoff that Raise the deposit stands for, shown or dismissed, is not also in the shortfall warning. Overview only counts warnings now, so the spec's link from the Overview warning is not needed.
11. **Who sees a suggestion:** the deposit's owner. Without a deposit, each person who can edit the savings account and has finance days.
12. **A past finance day** shows no Savings deposits step, because nothing stores what the deposit was then.
13. **A deposit ends,** with a line in the account's history, when its savings account or From account is removed or changes its kind, or when its owner can no longer edit the savings account or see the From account.
14. **Where the deposit is set:** Change beside the Savings deposit figure on the savings account's page, as Rate already works, not in Account Settings.

**Accepted limit, for `docs/design.md`:** when the bank shows the money leaving the From account days before it arrives in savings, the deposit stays allocated until it arrives or the person ticks Done.

## Review Focus

- **The finance day itself:** today is a finance day and the transfer arrived the same day. The deposit counts once. Pinned in Task 3.
- **A transfer that arrives early,** the day before the finance day: it counts toward the period it arrived in, and the new period still asks. Extra money does not carry over. Pinned in Task 3.
- **Two promotions on one account with the earlier one short:** the later one gets only what comes in after it. Pinned in Task 1.
- **A raise accepted, then the next sync:** no suggestion to lower it again. Pinned in Task 6.
- **Losing access:** the owner of a shared account stops sharing it with the person who set the deposit. No figure and no name leaks, and nothing stays allocated. Pinned in Task 2.

## File Structure

| File | Responsibility |
| --- | --- |
| `internal/money/cover.go` (new) | The walk and the smallest deposit. Pure. |
| `internal/db/migrations/00045_savings_deposits.sql` (new) | Tables and columns. |
| `internal/accounts/payoffaccount.go` (new) | Choose and resolve a payoff account. |
| `internal/accounts/deposits.go` (new) | Set, remove, tick and end a deposit. |
| `internal/accounts/deposit_periods.go` (new) | Periods, matching, and a deposit's state today. |
| `internal/accounts/outflows.go` (new) | Payments to come of an account, and all money out of one account. |
| `internal/accounts/coverage.go` (rewritten) | The cover check per payoff account, and the shortfall warning. |
| `internal/accounts/deposit_suggest.go` (new) | Raise and Correct. |
| `internal/accounts/financeday*.go`, `overview.go` | The step, the allocation and the look-ahead. |
| `web/src/lib/savingsDeposit.ts` (new) | Words and figures of deposits and cover. |
| `web/src/lib/components/SavingsDepositForm.svelte`, `PayoffAccountField.svelte` (new) | The two inputs. |

---

### Task 1: The walk

Skill: `money-rules`.

**Files:** Create `internal/money/cover.go`, `internal/money/cover_test.go`.

**Interfaces, produces:**

```go
// CoverDeposit is what still goes into an account. Rest is what is left of the current
// period's deposit. Days are the finance days after today, in order.
type CoverDeposit struct {
	Amount, Rest Cents
	Days         []time.Time
}
type CoverOut struct { On time.Time; Amount Cents }              // positive
type CoverPayoff struct { On time.Time; Amount Cents; Unknown bool } // in order
type CoverResult struct { Covered bool; Left, Short Cents }

func CoverPayoffs(balance Cents, deposit CoverDeposit, outs []CoverOut, payoffs []CoverPayoff) []CoverResult
// SmallestDeposit is the smallest multiple of $5 that covers every payoff a deposit can
// help. ok is false when none is short, or no short one has a finance day before it.
func SmallestDeposit(balance Cents, deposit CoverDeposit, outs []CoverOut, payoffs []CoverPayoff) (Cents, bool)
```

Rules: `Rest` is there from the start. Each day and each out counts once, through the payoff's day. Money out can take what is available below 0, and that carries on. After a Short payoff, available is 0. An Unknown payoff takes nothing and is neither. `SmallestDeposit` searches multiples of 500 cents with `CoverPayoffs` itself, and holds `Rest` as it is.

- [ ] **Step 1: Write `TestCoverPayoffs`**, a table. Deposit days are Jan 15, Feb 1, Feb 15. Amounts in cents.

| Case | Balance | Deposit, rest | Outs | Payoffs | Want |
| --- | --- | --- | --- | --- | --- |
| no deposit | 120000 | 0, 0 | | Feb 1: 127040 | short 7040 |
| two deposits | 120000 | 20000, 0 | | Feb 1: 187040 | short 27040 |
| the rest counts | 120000 | 20000, 5000 | | Feb 1: 165000 | covered, left 0 |
| each day once | 120000 | 20000, 0 | | Jan 20: 100000; Feb 20: 90000 | covered, left 40000; short 10000 |
| money out | 120000 | 20000, 0 | Jan 20: 30000 | Feb 1: 130000 | covered, left 0 |
| out on the day | 10000 | 0, 0 | Feb 1: 1 | Feb 1: 10000 | short 1 |
| below zero carries | 0 | 50000, 0 | Jan 2: 50000 | Jan 20: 50000 | short 50000 |
| after a short one | 50000 | 20000, 0 | | Jan 10: 200000; Feb 1: 40000 | short 150000; covered, left 0 |
| unknown | 50000 | 0, 0 | | Jan 10: unknown; Feb 1: 50000 | neither; covered, left 0 |

- [ ] **Step 2: Write `TestSmallestDeposit`.** "two deposits" gives 34000. "each day once" gives 23500. "after a short one" with the second payoff at 41000 gives 20500: the first has no finance day before it and is left out. "the rest counts" gives `ok` false. A single payoff on Jan 10 that is short gives `ok` false.
- [ ] **Step 3: Write `TestSmallestDepositProperties`**, 2,000 random cases with a fixed seed: with the answer, every payoff that has a day on or before it is covered; with 500 cents less, one is not.
- [ ] **Step 4: Run** `go test ./internal/money -run 'Cover|SmallestDeposit'`. Expected: it does not compile.
- [ ] **Step 5: Implement both functions.** Overflow gives the largest `Cents`, never a wrapped value; test it with two payoffs of `MaxBillCents` and a deposit of the same over 400 days.
- [ ] **Step 6: Run** the same with `-race`. Expected: PASS. Commit `feat: work out whether deposits cover a payoff`.

### Task 2: Storage, the payoff account and the deposit

Skills: `feature-end-to-end`, `money-rules`.

**Files:** Create `internal/db/migrations/00045_savings_deposits.sql`, `payoffaccount.go`, `deposits.go` and their `_test.go` files. Modify `internal/db/migrate_test.go` (version 45), `constraints_test.go`, `accounts.go` (`removeSteps`, `dropForKind`), `savings.go` (`dropSavings`), `sharing.go` (`Share`), `history.go`.

**Schema:**

- `account_details.payoff_account_id` and `promotions.payoff_account_id`: bigint, null, references `accounts` on delete restrict, each with an index where not null. `storeDetails` does not write the first one, so a change of the details keeps it.
- `savings_deposits`: `account_id` primary key, `amount_cents` 1 to 99999999999, `from_account_id` not null and not equal to `account_id`, `person_id`, `set_on date`.
- `savings_deposit_ticks`: `account_id` references `savings_deposits` on delete cascade, `on_day`, `person_id`, primary key (`account_id`, `on_day`).
- `deposit_dismissals`: `person_id`, `account_id`, `kind` in (`raise`, `correct`), `amount_cents` above 0, primary key of the first three.
- A comment on every column whose meaning its name does not give.

**Interfaces, produces:**

```go
type PayoffAccount struct { ID int64; Name string; Chosen bool }

// payoffAccountOf resolves the payoff account of a promotion for every viewer alike.
// It is nil without one; pick is true when the owner has two or more to choose from.
func payoffAccountOf(ctx context.Context, q querier, accountID int64, promotionID *int64) (acct *PayoffAccount, pick bool, err error)
func (s *Service) SetPayoffAccount(ctx context.Context, actor money.PersonID, accountID int64, promotionID, payoffAccountID *int64) error

type SavingsDeposit struct {
	AccountID, FromAccountID int64
	Amount                   money.Cents
	Person                   money.PersonID
	SetOn                    time.Time
}
func readDeposit(ctx context.Context, q querier, accountID int64) (*SavingsDeposit, error)
func (s *Service) SetSavingsDeposit(ctx context.Context, actor money.PersonID, accountID int64, amount money.Cents, fromAccountID int64) error
func (s *Service) RemoveSavingsDeposit(ctx context.Context, actor money.PersonID, accountID int64) error
// endDeposits removes the deposits into or from an account, all of them when person is nil,
// else those of that person. actor is nil when no person made the change.
func endDeposits(ctx context.Context, tx pgx.Tx, actor *money.PersonID, accountID int64, person *money.PersonID) error
```

History actions: `promotion.payoffaccount`, `deposit.set`, `deposit.removed`. Records hold account IDs, amount and person, and go through `hideHistoryDetails`: a reader who cannot see the other account gets no ID of it.

- [ ] **Step 1: Write the constraint tests and `TestPayoffAccount`.** Cases: one savings account gives it with `Chosen` false and stores nothing; two give `pick` true; a chosen one; a hidden chosen one counts as none, and counts again once shown; one in euros is never offered; one that the promotion's owner can no longer see counts as none. Each is the same for Casey as for Jordan. A card promotion and a promotion account on the same card company do not share a pick.
- [ ] **Step 2: Write `TestSetPayoffAccount`.** View rights only: `ErrForbidden`. An account the actor cannot see: `ValidationError` on `payoffAccountId`, the same as a missing one. A checking account or a hidden one: the same field. `SetDetails` afterwards keeps the pick. Same value twice: one history line.
- [ ] **Step 3: Write `TestSetSavingsDeposit`.** Needs edit rights on the savings account. From must be a US dollar checking account, not hidden, that the actor can see. Casey changing Jordan's deposit makes Casey its person and sets `SetOn` to today. 0 cents is a `ValidationError` on `amountCents`.
- [ ] **Step 4: Write `TestDepositEnds`:** the savings account or the From account is removed, changes its kind, or stops being shared with the deposit's person, or is shared to view only (savings account). Each removes the deposit and its ticks, and adds one `deposit.removed` line. Casey's history after that names no account that Casey cannot see.
- [ ] **Step 5: Run** `go test ./internal/db ./internal/accounts -run 'Migrat|Constraint|PayoffAccount|Deposit'`. Expected: FAIL.
- [ ] **Step 6: Implement.** Clear both `payoff_account_id` columns in `removeSteps` and in `dropSavings`. Lock both accounts in ID order, as `bills.go` does for a paying account.
- [ ] **Step 7: Run** it with `-race`. Expected: PASS. Commit `feat: store payoff accounts and savings deposits`.

### Task 3: Periods, matching and ticks

**Files:** Create `deposit_periods.go`, `deposit_periods_test.go`. Modify `deposits.go`.

**Interfaces:**

- Consumes: `readDeposit`, `financeDaysOf`, `budget.PeriodOf`, `interestPayments`.
- Produces:

```go
// depositState is a deposit in the current period of its person's finance days.
// Arrived is the money in that counts. OnWay is a typed transfer that the bank has yet to
// report. Ticked means the person marked the period Done.
type depositState struct {
	SavingsDeposit
	Days            financeday.Days // none: the deposit counts nothing
	Period          budget.Period
	Arrived, OnWay  money.Cents
	Ticked          bool
}
func (d depositState) toCome() money.Cents    // cover check: Amount less Arrived
func (d depositState) allocated() money.Cents // Amount less Arrived and OnWay, 0 once ticked
func depositStateOf(ctx context.Context, q querier, accountID int64, today time.Time) (*depositState, error)
// depositTotals adds the money in of each of the last n finished periods, newest first.
func depositTotals(ctx context.Context, q querier, accountID int64, days financeday.Days, today time.Time, n int) ([]money.Cents, []budget.Period, error)
func (s *Service) TickSavingsDeposit(ctx context.Context, actor money.PersonID, accountID int64, done bool) error
```

Both amounts are never below 0. `toCome` after a tick is the unmatched rest: the cover check counts it as there. Without finance days both are 0.

**What counts as money in:** a posted transaction with a positive amount on the savings account that is not interest (`isInterest`), not linked to pay, and not matched to an expected deposit, unless that expected deposit is the other side of a typed transfer. A transfer pair counts from any account.

- [ ] **Step 1: Write `TestDepositState`.** Jordan's finance days are 1 and 15, today is January 16, 2027, the deposit is $200.00. Cases, as `Arrived/OnWay/toCome/allocated` in dollars:

| Money in | Want |
| --- | --- |
| none | 0/0/200/200 |
| $150 on January 15 and $50 on January 16 | 200/0/0/0 |
| $50 on January 16 | 50/0/150/150 |
| $200 on January 14 | 0/0/200/200 |
| $500 on January 15 | 500/0/0/0 |
| interest of $4 on January 16 | 0/0/200/200 |
| pay of $2,000 linked on January 15 | 0/0/200/200 |
| a pending $200 | 0/0/200/200 |
| a typed transfer of $200, the bank's side still expected | 0/200/200/0 |
| the same, once the bank's own arrives | 200/0/0/0 |
| ticked | 0/0/200/0 |
| ticked, then $200 arrives | 200/0/0/0 |

- [ ] **Step 2: Write `TestTickSavingsDeposit`.** Only the deposit's person can tick: anyone else who sees it gets `ErrForbidden`. `done` false takes it back. On February 1 the tick no longer counts. Finance days changed from 1 and 15 to 1 and 10 keep a tick of January 16. Without finance days it is a `ConflictError`: "Set your finance days first."
- [ ] **Step 3: Write `TestDepositTotals`:** three finished periods, newest first, without the current one, and zeros for empty ones.
- [ ] **Step 4: Run** `go test ./internal/accounts -run 'DepositState|TickSavings|DepositTotals'`. Expected: FAIL. Implement. Run with `-race`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: match money in to a savings deposit`.

### Task 4: The cover check per payoff account

Skills: `openapi-first`, `money-rules`.

**Files:** Create `outflows.go`, `outflows_test.go`. Rewrite `coverage.go`, `coverage_test.go`. Modify `financeday_lookahead.go`, `promoplan.go`, `sync.go` (`Attention`), `api/openapi.yaml`, `internal/api/savings.go`, `internal/api/sync.go`, `internal/mcp/tools_savings.go`, `tools_read.go` and their tests.

**Interfaces, produces:**

```go
// toComeInput is what the payments to come of one card, loan or promotion follow from.
type toComeInput struct {
	account     Account
	dues        []Due
	details     *Details
	plans       []PromoPlan
	escrow      []Escrow
	shared      sharedDues // the due dates a group shares, as dayBuilder.shared holds them
	current     time.Time  // the current finance day
	today, end  time.Time
}
// paymentsToCome are the payments of a card, loan or promotion from today through end: the
// open amounts due, then the later ones, without those a group shares. lookAhead and
// outflowsOf both use it.
func paymentsToCome(in toComeInput) []laterPayment
func (s *Service) outflowsOf(ctx context.Context, q querier, accountID int64, today, end time.Time) ([]money.CoverOut, error)

type CoverageAccount struct {
	ID                  int64
	Name                string
	Balance             money.Cents
	Predicted           bool
	Deposit             *money.Cents
	Payoffs             []CoveragePayoff // in order; one that the actor cannot see is Anonymous
	Short               money.Cents
	ShortCount          int
	ShortPredicted      bool
}
type Coverage struct {
	Accounts []CoverageAccount
	Pick     []CoveragePayoff // promotions that need a payoff account
}
```

`CoveragePayoff` keeps its fields and gains `Anonymous bool` and `PayoffAccountID *int64`. `SavingsCoverage(ctx, actor)` keeps its name.

- [ ] **Step 1: Take `paymentsToCome` out of `lookAhead`** with no change in behaviour. Run `go test ./internal/accounts -run 'LookAhead|FinanceDay|Payoff'`. Expected: PASS before and after.
- [ ] **Step 2: Write `TestOutflowsOf`:** a card, a loan and a promotion whose Paid from is the savings account; a bill paid from it that is overdue, due soon and repeating; a split bill whose payer pays from it, at the whole amount; an expected withdrawal. A handled or covered amount due, a payoff, and an item with another Paid from account are not in it. Each counts once.
- [ ] **Step 3: Rewrite the coverage tests** for one account at a time: the order (date, then account name, then promotion name); a deposit of another person's finance days gives Jordan and Casey the same answer; predicted balances and amounts mark the result predicted; an overdue payment of a promotion in the walk counts once; a split promotion whose payer cannot see the account (decision 3); an unseen promotion reads Anonymous with no name, key or account ID; a viewer who cannot see the payoff account gets no cover for that promotion.
- [ ] **Step 4: Write `TestCoverAgreesWithTheLookAhead`**, 200 random households with a fixed seed: while every payoff of an account is Covered, the look-ahead of that account alone is never below 0 through the last payoff, when the panel has no Spending Budget and every item has a Paid from account. It needs Task 5's look-ahead: write it here with `t.Skip("Task 5")`.
- [ ] **Step 5: Implement.** `noteSavings` names the account. The shortfall warning takes the first short payoff in date order over all accounts, and `SavingsAccountID` is its payoff account. Its dismissal rule stays. Without any savings account there is no warning.
- [ ] **Step 6: Change the API.** `SavingsCoverage` has `accounts` and `pick`, and drops the pooled fields. `Attention` gains `savingsAccountName`. Run `just gen`. Update the `coverage` part of the MCP tool `get_savings` the same way.
- [ ] **Step 7: Run** `go test -race ./internal/accounts ./internal/api ./internal/mcp -run 'Cover|Shortfall|Outflow|Savings|Warning|Operation'` and `just gen-check`. Expected: PASS. Commit `feat!: check savings cover for each payoff account`.

### Task 5: The finance day, the look-ahead and the Overview

Skill: `money-rules`.

**Files:** Modify `financeday.go`, `financeday_lookahead.go`, `financeday_bills.go`, `overview.go`, `internal/budget/lookahead.go` (`ItemDeposit = "deposit"`), and their tests.

**Interfaces, produces:**

```go
// DepositStep is a savings deposit to make on a finance day, in the panel of its From account.
type DepositStep struct {
	AccountID, FromAccountID int64
	AccountName, FromName    string
	Amount, Left             money.Cents // Left is what is still allocated
	Done, Ticked             bool
}
```

`PanelDay.Deposits []DepositStep` and `Overview.Deposits []DepositStep`, only for the deposit's own person, ordered by account name.

- [ ] **Step 1: Write `TestFinanceDayDeposit`.** Everyday holds $1,000.00, Rainy Day $500.00, the deposit is $200.00, nothing else is due. On the current finance day: one step with Left $200.00. The look-ahead moves $200.00 today and on each later finance day. The combined line stays at $1,500.00, Everyday falls and Rainy Day rises. `After.Balance` is $1,300.00. With $50.00 matched: Left $150.00, `After.Balance` $1,350.00. Ticked: Left 0 and Done, `After.Balance` $1,500.00. Casey, who shares both accounts, has no step and no move.
- [ ] **Step 2: Write `TestUpcomingFinanceDayDeposit`:** the whole deposit is a step that cannot be ticked, and is in `Upcoming.ToPay`. A past finance day has none.
- [ ] **Step 3: Write `TestOverviewDeposit`:** `LeftAfter` falls by the allocated amount in the views that hold the From account, and by nothing in the others. Without finance days nothing changes.
- [ ] **Step 4: Write `TestPayoffLeavesItsPayoffAccount`:** a promotion on a card paid from Everyday with payoff account Rainy Day takes the payoff from Rainy Day, and its monthly payments from Everyday. When Rainy Day is in another panel that the viewer sees, the payoff is in that panel's list and look-ahead, and in no other. When the viewer does not see it, it stays where it is today. The same for a split promotion with its payer.
- [ ] **Step 5: Run** `go test ./internal/accounts -run 'Deposit|PayoffLeaves'`. Expected: FAIL. Implement, and remove the skip from `TestCoverAgreesWithTheLookAhead`.
- [ ] **Step 6: Run** `go test -race ./internal/budget ./internal/accounts -run 'Deposit|Payoff|LookAhead|FinanceDay|Overview|Cover'`. Expected: PASS. Commit `feat: set savings deposits aside on the finance day`.

### Task 6: The two suggestions

**Files:** Create `deposit_suggest.go`, `deposit_suggest_test.go`. Modify `coverage.go` (`topWarnings`), `sync.go` (`Attention`, `NeedsAttention`).

**Interfaces, produces:** `Attention` kinds `depositRaise` and `depositCorrect`, both warnings. `AccountID` is the savings account, `Amount` the suggested deposit, `Expected` the deposit now (0 for none), `Count` the promotions a raise covers, and the new `FromAccountID` the From account when it is known.

```go
func (s *Service) depositSuggestions(ctx context.Context, q querier, actor money.PersonID, c Coverage) ([]Attention, error)
// DismissDepositSuggestion hides one from the actor. It is a ConflictError when there is none.
func (s *Service) DismissDepositSuggestion(ctx context.Context, actor money.PersonID, savingsID int64, kind string) error
```

- [ ] **Step 1: Write `TestRaiseDeposit`.** The account of Task 1's "each day once" suggests $235.00 and counts 2 promotions. Setting it covers both, and the item goes. A dismissed one returns when the total short grows, and not when it falls. Its payoffs are not in the shortfall warning, shown or dismissed. A payoff with no finance day before it stays in the shortfall warning. Someone who sees the account but is not its deposit's person gets the shortfall warning instead.
- [ ] **Step 2: Write `TestCorrectDeposit`.** Three finished periods of $150.00 with a deposit of $200.00 set before them suggest $150.00. Two such periods, totals of $150.00, $150.00 and $150.01, and three of $0.00 suggest nothing. A deposit raised today suggests nothing until three periods have begun and ended since. With no deposit, three periods of $150.00 suggest $150.00, and `FromAccountID` is set when every one came by a transfer pair from one checking account. A dismissed one returns when the amount found changes.
- [ ] **Step 3: Write `TestOneDepositSuggestion`:** when both fit one account, only Raise shows.
- [ ] **Step 4: Run** `go test ./internal/accounts -run 'RaiseDeposit|CorrectDeposit|OneDeposit'`. Expected: FAIL. Implement. Run with `-race`, with `Shortfall|Attention` added. Expected: PASS. Commit `feat: suggest a better savings deposit`.

### Task 7: The API and MCP

Skill: `openapi-first`.

**Files:** Modify `api/openapi.yaml`, `internal/api/savings.go`, `promotions.go`, `budget.go`, `overview.go`, `internal/mcp/tools_savings.go`, `tools_read.go`, `internal/mcp/excluded.go` if needed, and their tests. Generated files through `just gen`.

| Operation | Path | Body |
| --- | --- | --- |
| `setSavingsDeposit` | `PUT /accounts/{accountId}/savings-deposit` | `amountCents`, `fromAccountId` |
| `removeSavingsDeposit` | `DELETE` the same | |
| `tickSavingsDeposit` | `PUT /accounts/{accountId}/savings-deposit/done` | `done` |
| `dismissDepositSuggestion` | `POST /accounts/{accountId}/savings-deposit/dismiss` | `kind`: `raise` or `correct` |
| `setPayoffAccount` | `PUT /accounts/{accountId}/payoff-account` | `promotionId` optional, `payoffAccountId` or null |

Each answers 204 and is tagged `accounts` with `write:accounts`. `Savings` gains `deposit` (amount, From account ID and name when the caller sees it, person name, `mine`, `counts` false without finance days). `PromoPlan` gains `payoffAccount` (ID, name, `chosen`) and `pickPayoffAccount`. `BudgetPanel` and `Overview` gain `deposits`.

- [ ] **Step 1: Write the `apitest` tests:** the access rules of each operation with a view share, an edit share, a stranger and a token of each scope; the field name in each 422; a From account that Casey cannot see has no ID and no name in Casey's `Savings`, finance day, Overview and history.
- [ ] **Step 2: Write the MCP tests:** one tool `set_savings_deposit` (set, remove, done, dismiss) and one `set_payoff_account`, both refused without Allow changes. `get_savings` gives the deposit.
- [ ] **Step 3: Implement. Run** `go test -race ./internal/api ./internal/mcp` and `just gen-check`. Expected: PASS. Commit `feat: savings deposits in the API and for AI apps`.

### Task 8: The screens

Skills: `screen-design`, `ui-conventions`, `svelte-core-bestpractices`.

**Files:** Create `web/src/lib/savingsDeposit.ts` with its test, `SavingsDepositForm.svelte`, `PayoffAccountField.svelte`, `web/e2e/savings-deposits.spec.ts`. Modify `accountFigures.ts`, `savings.ts`, `attention.ts`, `hrefs.ts`, `historyText.ts`, `financeDayScreen.ts`, `SavingsView.svelte`, `PromotionView.svelte`, `CardView.svelte`, `DetailsForm.svelte`, `PromotionEditForm.svelte`, `ChargePromotionForm.svelte`, `FinanceDayPanel.svelte`, `LookAhead.svelte`, `AttentionItem.svelte`, the Overview page, and the tests of each. Delete `web/e2e/savings-coverage.spec.ts`: the new spec has its cases.

**Exact copy:**

- Figure: `Savings cover`, note `from Rainy Day Savings`, and no date. Help: "Rainy Day Savings has $1,200.00 now and gets $200.00 each finance day. By the Pay off by date it should hold enough to pay this off, after any promotions due before it." Without a deposit: "... has $1,200.00 now and no Savings deposit. By the Pay off by date ...".
- Prompt on a promotion: "Pick the savings account that pays this off".
- Step: heading `Savings deposits`, row "Move $200.00 to Rainy Day Savings", fact "from Everyday", button `Done`. In part: "$50.00 of $200.00 left". A ticked row has `Undo`.
- Savings account without finance days: "Set your finance days to count this deposit".
- Raise: "Raise the Rainy Day Savings deposit to $235.00 to cover 2 promotions." Without a deposit: "Set a Rainy Day Savings deposit of $235.00 to cover 2 promotions."
- Correct: "Your deposits to Rainy Day Savings look like $150.00 each finance day, not $200.00." Without a deposit, it ends after "each finance day."
- 30-day warning: "Rainy Day Savings covers it." or "Rainy Day Savings is $70.40 short of it."
- Shortfall warning: "Rainy Day Savings is $70.40 short of the Furnace promo payoff on Jan 20, 2028."
- Unseen promotion: "Another promotion".

**Layout:** the savings account's figures are Balance, Rate, Interest and `Savings deposit` (value or `None`, note "from Everyday", action `Change`). Under the prompts, a table `Pays off` has one row per promotion: name, Pay off by, payoff amount, Covered or Short. It shows only when there is a row. The step is after what there is to pay. The form's From account starts on the panel's default paying account, when it is a checking account the person can see. Clearing the amount removes the deposit. Accept saves at once when the deposit has a From account, else it opens the form filled in. A dismissed or accepted item leaves without a reload.

- [ ] **Step 1: Write the Vitest tests** for every line of copy above, one promotion and several, and a name with an apostrophe. Run `vitest run src/lib/savingsDeposit.test.ts src/lib/accountFigures.test.ts src/lib/savings.test.ts src/lib/attention.test.ts src/lib/historyText.test.ts`. Expected: FAIL. Implement the modules. Expected: PASS.
- [ ] **Step 2: Build the screens.** Every button acts, every load has a loading and a failed state, and each popup has an X. The forms pass `showProblems` the field of a 422.
- [ ] **Step 3: Write `savings-deposits.spec.ts`**, each test with its own family member (`signInNew`): set a deposit and see the promotion turn from Short to Covered; pick one of two payoff accounts from the prompt; tick Done on the finance day, see Balance after allocation rise, and undo it; accept a raise; dismiss a raise and the shortfall warning. Run it on `desktop-dark`, then `phone-dark`, with `finance-day.spec.ts`, `savings.spec.ts` and `promotion-payoff.spec.ts`.
- [ ] **Step 4: Take full-page screenshots** at 1920x1080, then 390x844, of a savings account, a promotion, a card with two promotions, the finance day, the Overview and Suggestions. Answer the eight questions of `screen-design`. Fix what fails.
- [ ] **Step 5: Run** `just lint` and `just test-web`. Expected: PASS. Commit `feat: savings deposits on every screen`.

### Task 9: Demo data, help and the design

Skills: `ui-conventions`, `screen-design`.

**Files:** Modify `web/demo/import.mjs`, `web/demo/bank.json`, `docs/user/src/accounts/savings.md`, `promotions.md`, `overview.md`, `docs/user/src/budget/finance-day.md`, `docs/design.md`, `.claude/skills/ui-conventions/SKILL.md`, `.claude/skills/money-rules/SKILL.md`, `CLAUDE.md`. Delete the spec and this plan.

- [ ] **Step 1: Demo data.** Rainy Day Savings gets a deposit from Everyday and pays off the sofa and the appliance, and the bank posts a transfer on each finance day for three periods, less than the deposit. So the demo shows a Short promotion, a Raise and a step to do. Test the import on a fresh database of the worktree only, never on `myfi_demo` of the main checkout.
- [ ] **Step 2: User guide,** then `just gen` for the in-app help: the deposit, the payoff account, Done, Savings cover, both suggestions. Say that the whole balance of the payoff account counts, so an emergency fund belongs in another account.
- [ ] **Step 3: `docs/design.md`:** sections 2 (the exception to Financial advice), 5, 7, 8, 10 and 11, with the decisions and the accepted limit of this plan. `money-rules`: replace "Savings coverage" with the walk and its tests. `ui-conventions`: the terms Savings deposit, Payoff account and Pay off by.
- [ ] **Step 4: Check that nothing is left behind:** `grep -rn "savingsAccounts\|coverageOf\|added together" internal web/src api docs` finds nothing of the pooled check. Remove "Approved, not built" from `CLAUDE.md`.
- [ ] **Step 5: Run** `just lint`, `just gen-check`, and the help spec on `desktop-dark` and `phone-dark`. Commit `docs: describe savings deposits`.

## After the tasks

One review of the whole branch, with these questions: does every screen show the same Covered or Short, is any dollar allocated twice, and does any answer name an account its reader cannot see? Fix every finding. Then push and open one pull request. The title is `feat!: plan savings deposits that pay off 0% promotions`, because the coverage response changes.
