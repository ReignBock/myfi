# Finance Day Navigation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Built inline on `overview-actions` in one session (the owner approved the design and said to build it).

**Goal:** Arrow buttons between finance days, the upcoming finance day, "Spending Budget", and the balance table in a popup.

**Architecture:** `accounts.FinanceDay` accepts one day past the current one and marks it upcoming. Its balance is the current look-ahead's point on that day, so the two screens cannot disagree. The pages read two new API fields and share one navigation component.

**Tech Stack:** as the earlier phases.

**Spec:** `docs/superpowers/specs/2026-12-23-myfi-finance-day-navigation-design.md`

## Global Constraints

- Integer cents. No em-dashes or emoji. Made-up people only.
- API and MCP field names stay (`spendingAmountCents`, `mine`).
- One commit per task on `overview-actions`; no push.

## Decisions this plan makes

- **N1:** `PanelDay.Upcoming` and `BudgetPanel.upcoming` hold `balance` (the look-ahead point on that day), `toPayCents`, `unknownCount`, `expected` and `predicted`. Absent on other days. `FinanceDay.upcoming` is a boolean.
- **N2:** `PayItem.amountUnknown` is true for a card's regular amount due with no planned payment. Its `amountCents` is then 0. A card that owes nothing today is not listed.
- **N3:** Overdue items and open matches stay on the current day only. The upcoming balance takes them as paid.
- **N4:** The period under review on the upcoming day counts through today only.
- **N5:** `dueItemsThrough` lists amounts due through a given finance day. The look-ahead keeps using `dueItems`, so a card's balance is not taken off twice.
- **N6:** To pay counts what is left on items not covered.

## Review Focus

- A bill already entered for the rest of this period must still come off the upcoming balance (Task 1 test).
- An overdue bill older than the period must come off it too (Task 1 test).
- A bill dated later this period must not count as spent so far (Task 1 test).
- A date past the upcoming period answers 422 on `on`, and the page offers a way back (Tasks 1 and 3).
- A shared panel on the upcoming day follows each viewer's own finance days (existing viewer rule, `days` of the actor).

### Task 1: The upcoming finance day on the server

**Files:** `internal/accounts/{financeday,financeday_bills,financeday_lookahead,due}.go`, `api/openapi.yaml`, `internal/api/budget.go`, `internal/mcp/tools_budget.go`, and their tests.

- [x] `TestUpcomingFinanceDay` in `financeday_test.go`: `Upcoming.Balance` equals the current day's look-ahead point on the same date; items, total, unknown count, period so far; no look-ahead.
- [x] `TestFinanceDayRefusesADayPastTheUpcomingOne`.
- [x] Implement N1 to N6. API and MCP tests read the new fields.
- [x] `go test -race ./internal/accounts ./internal/api ./internal/mcp`; commit.

### Task 2: Spending Budget

- [x] `LabelSpending = "Spending Budget"`; pages, history text, help, guide, API and MCP descriptions, ui-conventions term.
- [x] `budgetNote(spent, amount?)` in `financeDayScreen.ts`: "Not set", "of $700, $85.51 left", "of $700, $40 over", with Vitest; commit.

### Task 3: The screen

- [x] `FinanceDayNav.svelte`: Back to current, two arrow links, menu button beside it. `upcomingFigures(u)` in `financeDayScreen.ts` with Vitest.
- [x] Past, Current and Upcoming tags with tips; the balance popup in `LookAhead.svelte`; `Section` takes `actions`.
- [x] Playwright: arrows, tags, upcoming day, popup. Help and guide. Screenshots at 1920x1080 and 390x844; commit.
