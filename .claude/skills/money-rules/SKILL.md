---
name: money-rules
description: Use when writing or changing code that handles amounts, percentages, bill splits, balances, transfers, or which month a bill belongs to, in Go or in the pages. Gives myFi's exact money rules (integer cents, basis points, leftover cents, fewest transfers, month assignment) and where their tests live.
---

# Money rules

The plan's decisions D2 to D4 fix these rules. They are in `docs/superpowers/plans/2026-12-11-myfi-bill-splitting.md`, section "Decisions this plan makes". Do not change a rule without asking the owner.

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

## Pages

- Read typed amounts with `parseDollars` and show them with `formatCents` (`web/src/lib/money.ts`).
- Read percentages with `parsePercent` and show them with `formatBp`.
- These parse the digit string. Never use `parseFloat`, `Number(...) * 100`, or `toFixed` on money.
- Whole-dollar amounts show without `.00`: 523400 is `$5,234`, 21250 is `$212.50`.

## Tests first

Write the money math test before the screen that shows it.

| Rule | Tests |
| --- | --- |
| D2 | `internal/money/split_test.go` (`TestSplit`, `TestSplitProperties`) |
| D3 | `internal/money/settle_test.go` (`TestFewestTransfersTable`, `TestFewestTransfersProperties`, `TestSpecExample`) |
| D4 | `internal/months/months_test.go` (`TestAssign`), `internal/splits/settle_test.go` (`TestSettleMovesOverdueToNextMonth`), `internal/splits/bills_test.go` (`TestCreateBillInSettledMonthGoesToNextUnsettled`) |
| Pages | `web/src/lib/money.test.ts` |

Run them:

```sh
go test -race ./internal/money ./internal/months
go test -race ./internal/money -run 'TestSplit/odd_cent'
cd web && npm exec --no -- vitest run src/lib/money.test.ts
```

`internal/splits` tests need the database: run `just db` first.
