---
name: money-rules
description: Use when writing or changing code that handles amounts, percentages, bill splits, balances, transfers, which month a bill belongs to, interest, finance days, amounts due, or the sign of a balance or transaction, in Go or in the pages. Gives myFi's exact money rules (integer cents, basis points, leftover cents, fewest transfers, month assignment, signs, the interest estimate, finance days, coverage) and where their tests live.
---

# Money rules

The plan decisions D2 to D4 fix the first version's rules. They are in `docs/superpowers/plans/2026-12-11-myfi-bill-splitting.md`, section "Decisions this plan makes". Decisions P1 and P2 of `docs/superpowers/plans/2026-12-13-myfi-bank-sync.md` fix the phase 2 rules, with the finance day rule of the phase 2 design, section 4. Do not change a rule without asking the owner.

## Units

- Go uses `money.Cents` (`int64`). SQL uses `bigint` columns named `*_cents`. The API and the pages use integer cents too.
- Percentages are basis points. 10000 is 100%. Go uses `money.BasisPoints` and `money.Whole`.
- Never use floating point for an amount or a percentage. Not in Go, not in TypeScript, not for display.
- A bill is 1 cent to `money.MaxBillCents` ($999,999,999.99). The pages use `maxCents` in `web/src/lib/money.ts`.
- The portions of one bill add up to exactly 10000. `money.ValidatePortions` checks this.

## D2: leftover cents (`money.Split`, `internal/money/split.go`)

1. Each portion gets `floor(amount * bp / 10000)` cents.
2. Give the leftover cents one each, in order of the largest discarded remainder (`amount * bp mod 10000`).
3. On a tied remainder, the lower person ID gets the cent first.

The shares always add up to the amount. Input order does not matter. Example `odd_cent`: 1001 cents at 50/50 gives person 1 501 and person 2 500.

## D3: fewest transfers (`money.FewestTransfers`, `internal/money/settle.go`)

1. Take only people with a non-zero net, ordered by person ID. At most `money.MaxTransferPeople`.
2. Enumerate every set partition in restricted-growth-string order.
3. Take the first partition with the most blocks whose nets each sum to zero.
4. Inside each block, the largest debtor pays the largest creditor until the block is zero. Ties go to the lower person ID.

This gives `n - blocks` transfers, the true minimum. The fixed order keeps the result the same on every page load. `money.Balances` computes the nets: Net is Paid minus Share.

## D4: month assignment (`months.Assign`, `internal/months/months.go`)

- A bill goes to the first unsettled month on or after the month of its date.
- Editing a bill's date reassigns its month by the same rule.
- Settling a month moves its overdue expected bills to the first unsettled month after it (`moveUnpaid` in `internal/splits/settle.go`).

## Phase 2: signs (plan P1)

- Balances and transactions keep the bank's sign, as SimpleFIN sends them: positive is money into the account. A card, loan or promotion that is owed has a negative balance.
- The API and the account screen keep that sign for balances, transactions and predictions.
- The pages show a balance signed, as stored: an owed balance is negative, "-$1,284.10", and a credit positive, "$12" (owner, 2026-12-21). `balanceText`, `debtAmountText` and `predictionLabel` do this; Overview's debt totals are negated to match. A form that takes an owed amount still asks for it positive, with a Credit choice (`owedInput`).
- Amounts due, payments, planned payments and details (payment amounts, minimums) are positive everywhere.
- `PromotionInput.balanceCents` (and `accounts.PromotionInput.Balance`) is what a new promotion still owes, as a positive amount. `AddPromotion` stores it with the bank's sign, so `Promotion.balanceCents` and the `promotion.added` history record are negative when owed.
- A bill link's amount is positive spending at the API edge and on the bill screen (`GetBill` in `internal/api/links.go`), like the bill's own amounts. `accounts.BillLink.Amount` keeps the bank's sign inside the service.
- Interest rates are annual basis points: `2499` is 24.99%. Go uses `money.RateBP`, at most `money.MaxRateBP` (10000).
- Totals count US dollars only. An account in another currency is listed and left out of every total.

## Phase 2: interest estimate (plan P2, `internal/money/interest.go`)

- `money.MonthlyInterest(owed, rate)` is `round_half_up(owed × rateBP / 120000)` cents: the annual rate over 12 months, rounded half up to a cent. Example: 1000 cents at 1000 bp is 8 cents.
- `money.PredictBalance` works in owed terms (positive is owed). Owed after the period is last confirmed + charges − payments, never below 0. One month of interest on that amount is added when it accrues.
- Interest applies to the balance owed after the period's payment, once per due date.
- A 0% promotion accrues nothing before its end date: the caller passes `accrues` false.
- A manual card with promotions inside it accrues interest only on what it owes outside its promotions.
- It is an estimate, and the pages tag every predicted value "Estimate" (owner, 2026-12-21; it was "Predicted") until the person confirms or adjusts it. An unconfirmed prediction is never used as a confirmed value.
- `money.BackInterest(purchase, rate, from, to)` is `round_half_up(purchase × rateBP × days / 3650000)`, days being the whole calendar days from the purchase date to the end date (`internal/money/loan_test.go`, `TestBackInterest`).
- `money.Schedule(owed, rate, toLoan, maxMonths)` splits each month's payment into a `money.PaymentSplit`: interest is `MonthlyInterest(owed)`, principal is the rest of `toLoan`, at most what is owed. A payment that does not exceed the first month's interest returns `ErrNeverPaid` (`TestSchedule`, `TestScheduleNeverPaid`). Escrow is the caller's.
- Phase 7 S4 (`internal/money/savings.go`): a savings rate is an APY. `money.APYPeriodRate(apy, periods)` is the largest `money.PeriodRate` r (units of 10^-12) with `(10^12 + r)^periods * 10000 <= (10000 + apy) * 10^12^periods`, in `math/big`; `money.PeriodInterest(balance, r)` is `round_half_up(balance × r / 10^12)` in 128 bits. No floats.
- Phase 7 S5: `money.ImpliedAPY(interest, balanceDays)` is `(1 + interest/balanceDays)^365 - 1` exactly in `math/big`, rounded half up to a basis point, `balanceDays` being the sum of the period's daily balances; `money.MeanRate` is the half-up mean of each day's typed rate; the two differ when more than `money.RateMarginBP` (10) apart.
- `money.SavingsGrowth` (phase 7 S10) compounds monthly at `APYPeriodRate(apy, 12)` with `PeriodInterest`: it adds a month's interest, then the deposit. `money.Compare` stands both sides on the day paying faster ends the loan (month `FastMonths`), each having spent the regular payment plus the extra every month: the fast side owes nothing and keeps what its last payment leaves (`FastSavings`); the save side pays the regular schedule, saves the rest (`SaveSavings`, with `InterestEarned`), and still owes `SaveOwed`. `InterestSaved` is over the whole loan. Nothing after that day is counted (`TestSavingsGrowth`, `TestCompare`); a negative extra is `ErrCompare`, and savings past int64 cents are `ErrOverflow` (`TestSavingsGrowthOverflow`, `TestCompareOverflow`), which the loan summary refuses as a `savingsRateBp` ValidationError. The loan summary (plan decision L9, `internal/accounts/loan.go`) splits a past payment from the balances on both bounding due dates when it has them and the interest is within 15% of a month's interest on the balance before, else estimates the interest from the rate (`loan_test.go`).
- A confirmed or starting balance includes its own day. Entries dated that day do not change it; entries after it do.

## Phase 2: finance days (`internal/financeday`)

- A finance day is a day of the month, 1 to 31. `financeday.Parse` rejects anything else and repeated days.
- A finance day on the 29th to 31st falls on the last day of a shorter month (`financeday.OnDate`).
- A due date belongs to the last finance day strictly before it (`financeday.For`). A payment due on a finance day belongs to the one before. With finance days on the 1st and 15th: due on the 10th belongs to the 1st, due on the 15th to the 1st, due on the 16th to the 15th.
- Pay goes the other way (owner, 2026-12-23): it counts toward the first finance day on or after its date. With finance days on the 1st and 15th, pay on the 21st and on the 1st both count toward the 1st. The upcoming finance day's In is what arrived plus the pay still expected (`TestUpcomingFinanceDay`).
- A deposit links to a pay date in the same account, within 7 days and within 20% of the amount, and then counts toward the finance day of its pay date. Unclear ones are suggestions. A deposit that fits but is not linked yet stands for its pay, so neither is counted twice. Pay that has not arrived counts for 7 days after its date, then stops (`internal/accounts/paymatch.go`, `paymatch_test.go`).
- The current finance day is the latest finance day on or before today (`financeday.Current`). The overview lists the items that belong to it, plus anything overdue.
- A viewer's own finance days decide, also on accounts shared with them.
- Without finance days, amounts due are listed by due date (`internal/accounts/due.go`).
- `web/src/lib/financeday.ts` repeats `For` for display only. The server decides.

## Phase 2: amounts due and coverage (`internal/accounts/due.go`)

- A card's amount due is its planned payment, else its owed balance on the finance day. A loan or promotion account's amount is its payment, never more than its owed balance when that is known.
- How a card is paid (`Details.CardPayment`, design `2026-12-23-myfi-card-payment-design.md`, tests in `cardpayment_test.go`): `due_date` is the rule above. `finance_day` adds an amount due (`Due.OnFinanceDay`) on each finance day from the current one on without a due date of the card: what it owes that day outside promotions, never overdue, and its unpaid part is left out of the next amount due. `amount` caps each amount due at `PaymentCents`; the rest stays card debt, so its charges never come off as card charges.
- Paid is the sum of linked payments on or after the item's finance day. A payment counts toward the oldest uncovered item first, each cent once. A handled item takes none.
- A typed payment whose other side the bank has yet to report also counts toward Paid; its expected other side is then what Finance day counts (`TestOtherSideCoversDue`).
- Covered means Paid is at least the amount. Overdue means the due date passed, not covered and not handled.
- A promotion with payoff days has a payoff item on its payoff date (end date less the days): what it owes on the item's balance day less its payment at each due date before the payoff date. A promotion account has no payment due on or after that date; a card leaves the promotion's payment out from then on (phase 6 decision L5, `internal/accounts/promoplan.go`, tests in `due_test.go`: `TestPayoffReplacesThatMonthsPayment`, `TestNoPayoffWhenPaymentsClearIt`, `TestPayoffInsideACard`).
- A payoff has its own handled mark, apart from a regular due date on the same day. A card promotion's payoff item marked handled pays the promotion off (coverage by linked payments does not: a routine card payment can cover it): its payoff amount is 0 and, from the payoff date, it owes 0 (predicted) until a balance confirmed on or after that date says otherwise (`TestCoveringCardPaymentKeepsThePromotionWarning`, `TestHandledCardPayoffPaysThePromotionOff`).
- Back-interest is `round_half_up(purchase * rate * days / 3650000)`, days from purchase to end (`money.BackInterest`).
- Escrow (phase 6 decisions L3 and L7, `internal/accounts/escrow.go`): a payment's escrow is the latest entry from on or before its day, else the earliest entry, else 0. Only the payment less escrow, never below 0, lowers a loan's balance, in manual predictions and the look-ahead; a loan's amount due is its payment, never more than it owes plus escrow, and 0 once it owes nothing (`escrow_test.go`: `TestEscrowOn`, `TestManualLoanPredictionTakesEscrowOff`, `TestLoanDueCapIncludesEscrow`, `TestLookAheadLoanPaymentsTakeEscrowOff`).
- Escrow shows only on a mortgage (a loan whose type is `mortgage`), but escrow already set on any loan still counts in all of the above. Changing a loan's type keeps its escrow (`TestLoanTypeChangeKeepsEscrow`).

## Spending Budget in the look-ahead (owner, 2026-12-23, `internal/accounts/financeday_lookahead.go`)

- Today takes off `budget.SpendingLeft(amount, spent)`, `spent` being the panel's spending from the current finance day through today. Later finance days take the whole amount off.
- Card charges since the finance day are spent from the amount but have not left the cash (`periodSpending`). Those no amount due holds come off today. An amount due of a later finance day is today's balance, so it holds them already: the look-ahead takes them off on its due date, never twice (`TestCardChargesCountOnce`).
- After this finance day (`afterFinanceDay`) is the first point less every later item step 3 lists and the card charges a later amount due holds. Pay after today is not in it (`TestAfterThisFinanceDay`, `TestSpendingLeft`).

## Phase 7: savings coverage (plan S14 to S16, `internal/accounts/coverage.go`)

- Savings are the current balances of the US dollar savings accounts the viewer can see, hidden ones left out. Payoffs are the viewer's 0% payoffs in US dollars, by payoff date (else end date), then account name with case ignored, promotion name, promotion ID.
- What is left starts at the savings, never below 0. Each payoff in order: covered when what is left holds it (left minus the amount), else short by the rest, and nothing is left after it. Plain subtraction, no interest or deposits.
- An amount not known takes nothing and is neither covered nor short. Every result from the first predicted amount, from predicted savings, or after an amount not known is predicted. The total short is predicted when the last short payoff's result is.
- A shortfall dismissal holds while the total short is at most the dismissed one and every short payoff was short then. A read with nothing short clears it.

## Pages

- Read typed amounts with `parseDollars` and show them with `formatCents` (`web/src/lib/money.ts`).
- Read percentages with `parsePercent` and show them with `formatBp`.
- These parse the digit string. Never use `parseFloat`, `Number(...) * 100`, or `toFixed` on money.
- Whole-dollar amounts show without `.00`: 523400 is `$5,234`, 21250 is `$212.50`.

## Tests first

Write the money math test before the screen that shows it.

| Rule             | Tests                                                                                                                                                                                                                                                                                                        |
| ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| D2               | `internal/money/split_test.go` (`TestSplit`, `TestSplitProperties`)                                                                                                                                                                                                                                          |
| D3               | `internal/money/settle_test.go` (`TestFewestTransfersTable`, `TestFewestTransfersProperties`, `TestSpecExample`)                                                                                                                                                                                             |
| D4               | `internal/months/months_test.go` (`TestAssign`), `internal/splits/settle_test.go` (`TestSettleMovesOverdueToNextMonth`), `internal/splits/bills_test.go` (`TestCreateBillInSettledMonthGoesToNextUnsettled`)                                                                                                 |
| Signs            | `internal/api/accounts_test.go` (`TestLinkToBillAndBillLinks`), `web/src/lib/overview.test.ts` (`balanceText`), `web/src/lib/account.test.ts` (`owed amounts`, `startingBalance`)                                                                                                                            |
| Within 1% match  | `internal/money/within_test.go` (`TestWithin`)                                                                                                                                                                                                                                                               |
| Interest         | `internal/money/interest_test.go` (`TestMonthlyInterest`, `TestPredictBalance`, `TestPredictBalanceProperties`), `internal/accounts/predict_test.go`                                                                                                                                                         |
| Loans            | `internal/money/loan_test.go` (`TestBackInterest`, `TestSchedule`, `TestScheduleNeverPaid`, `TestSavingsGrowth`, `TestCompare`, `TestSavingsGrowthOverflow`, `TestCompareOverflow`), `internal/accounts/loan_test.go` (`TestLoanRealSplit`, `TestLoanEstimatedSplitWhenBalanceMissing`, `TestLoanNeverPaid`) |
| Savings          | `internal/money/savings_test.go` (`TestAPYPeriodRate`, `TestPeriodInterest`, `TestImpliedAPY`, `TestMeanRate`), `internal/match/match_test.go` (`TestSameWords`)                                                                                                                                             |
| Finance days     | `internal/financeday/financeday_test.go` (`TestFor`, `TestCurrent`, `TestOnDate`), `web/src/lib/financeday.test.ts`                                                                                                                                                                                          |
| Amounts due      | `internal/accounts/due_test.go` (`TestDueOnFinanceDayBelongsToPrevious`, `TestCoveredBySumOfPayments`, `TestPaymentsCoverOldestFirst`)                                                                                                                                                                       |
| Savings coverage | `internal/accounts/coverage_test.go` (`TestCoverageOf`, `TestCoverageOrder`, `TestShortfallDismiss`, `TestShortfallDismissClearsOnceCovered`)                                                                                                                                                                |
| Pages            | `web/src/lib/money.test.ts`                                                                                                                                                                                                                                                                                  |

Run them:

```sh
go test -race ./internal/money ./internal/months ./internal/financeday
go test -race ./internal/money -run 'TestSplit/odd_cent'
cd web && npm exec --no -- vitest run src/lib/money.test.ts
```

`internal/splits` and `internal/accounts` tests need the database: run `just db` first.
