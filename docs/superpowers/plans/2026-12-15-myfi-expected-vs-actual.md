# myFi Phase 5 (Expected Versus Actual) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A synced charge links to its money-out expected transaction on its own and keeps the expected amount beside the actual one. The finance day shows each match in step 3: paid when within 1%, otherwise waiting for Got it, then an offer to change a repeating expected amount.

**Architecture:** A new table `expected_matches` keeps what each expected transaction was when a real one matched it. `internal/accounts` makes matches (automatically after a sync or an expected-transaction change, or by accepting a suggestion), undoes them through the existing unlink, and answers Got it, the amount offer and the note through one new service call. The finance day adds a `matched` step 3 item. One new API operation joins the `link_transaction` MCP tool. The pages show matches on the account screen and in step 3.

**Tech Stack:** as phase 4 (Go 1.27, pgx v5, goose, oapi-codegen strict server, MCP Go SDK, SvelteKit, Vitest, Playwright).

**Spec:** `docs/superpowers/specs/2026-12-15-myfi-expected-vs-actual-design.md`, building on the four earlier designs in the same directory.

## Global Constraints

- Everything in the earlier plans' Global Constraints still holds: integer cents, no em-dashes or emoji, made-up test people (Jordan, Casey, Riley), "expected transaction" as the only name for the concept, nothing specific to the owner's home setup in the repository.
- Read `.claude/skills/money-rules/SKILL.md` before any task that touches amounts. Transactions keep the bank's sign (money out is negative). Amounts shown in step 3 are positive.
- Within 1% means `|actual - expected| * 10000 <= 100 * |expected|`, in integer cents. Exactly 1% is within (design section 5).
- Automatic matching covers money-out expected transactions and posted synced transactions only (design section 3).
- A match is never silent: it shows on its charge and in step 3, marked automatic when myFi made it, and anyone with edit rights on the account can undo it (design anti-goal).
- The expected amount of a repeating expected transaction changes only when a person chooses Change (design anti-goal).
- Every new operation gets an MCP tool or an `internal/mcp/excluded.go` entry with a reason. Every change is recorded in account history, with the AI mark when made through MCP.

## Decisions this plan makes

These settle the design's builder's calls. Each is a Claude's call the owner may revisit.

- **E1 Storage:** `expected_matches(transaction_id bigint primary key references transactions on delete cascade, account_id bigint not null references accounts on delete restrict, expected_id bigint null references transactions on delete set null, description text not null, expected_on date not null, expected_cents bigint not null, repeat text not null, repeat_anchor date, automatic bool not null, matched_by bigint null references people on delete restrict, at timestamptz not null default now(), acknowledged_by bigint null references people on delete restrict, acknowledged_at timestamptz, amount_answer text null check in ('changed', 'kept'), note text null check (char_length(note) between 1 and 500))`. `expected_cents` keeps the bank's sign. `expected_id` names the repeating expected transaction that moved on; a one-off one is deleted as today, so its `expected_id` is null. `matched_by` null means myFi. Migration `00006_expected_matches.sql`. `transactions.budget_bill` stays and is still set on a match. No install exists, so nothing is carried over.
- **E2 Within:** `money.Within(actual, expected money.Cents, bp money.BasisPoints) bool` with the Global Constraints formula on absolute values. Callers pass `money.BasisPoints(100)` as the constant `accounts.matchToleranceBP`.
- **E3 Match state**, derived, never stored: `paid` (within 1%), `different` (not within, not acknowledged), `offer` (acknowledged, repeating, `expected_id` still exists, no `amount_answer`), `done` (acknowledged and nothing left to answer). Constants `MatchPaid`, `MatchDifferent`, `MatchOffer`, `MatchDone`. `offer` applies only to the newest match by match order; a money-in match is always `done`.
- **E4 Automatic match:** in `suggestOne`, after the per-person candidate lists are built and before auto-confirm: when `t.Source == SourceSynced`, `t.Amount < 0`, the transaction was never undone, and the union of every editor's candidates is exactly one candidate of kind `expected`, and no other posted, unlinked, unmatched transaction of the account fits that expected transaction (same sign, at most `expectedDays` days, within `rangeBP`), myFi matches it as `automatic = true`, `matched_by = null`. An open suggestion for that same expected transaction does not block it (unlike auto-confirm's `prior` rule); a rejected one does, because rejected candidates are never offered again.
- **E5 Triggers:** after `AddExpected` and after `UpdateEntry` on an expected transaction commit, `suggestFor` runs over the account's posted, unlinked, unmatched synced transactions from the last `suggestDays` days that fall within `expectedDays` of the expected transaction's date. Failures are logged, as `suggestQuietly` does.
- **E6 Accepting a suggestion** of kind `expected` creates the same match with `automatic = false`, `matched_by` = the actor, for hand-entered and synced transactions alike.
- **E7 Undo:** `unlinkTransaction` also removes a match. It needs edit rights on the account. A one-off expected transaction is inserted again from the match (description, date, amount, `repeat = 'none'`); a repeating one whose row still exists moves back to `expected_on` (its amount stays as it is now). A repeating one that was deleted since is inserted again with its stored repeat and anchor, unless an earlier undo already brought it back (same account, description, repeat and anchor): that copy moves back to the earlier of its date and `expected_on`. Only the newest match of a repeating expected transaction, by match order (`at`, then `transaction_id`), can be undone: an older one is a ConflictError "Undo the later match first." `budget_bill` is cleared. History records `unlink` (ActionUnlink) with `linkRecord{Kind: "expected", Automatic: …}`, so `readUndone` keeps the charge from matching on its own again, and it returns to the suggestions.
- **E8 One write for the rest:** `UpdateMatch(ctx, actor, txID int64, in MatchUpdate) error` with `MatchUpdate{Acknowledge bool; Amount *string /* "change" or "keep" */; Note *string; ClearNote bool}`. Edit rights on the account; view rights get ErrForbidden, no rights ErrNotFound. Acknowledge on a `paid` match is a ValidationError on `acknowledge`; on an acknowledged one it does nothing. Amount needs the match acknowledged (earlier or in the same call), a repeating expected transaction whose row still exists, and no earlier answer: otherwise a ConflictError. An amount answer on any but the newest match, and Got it or an amount answer on a money-in match, is a ConflictError. `change` sets the expected transaction's amount to the match's actual amount. A note is trimmed, 1 to 500 characters; an empty one is a ValidationError, ClearNote removes it. History actions: `match.acknowledged`, `match.amount` (before and after amount), `match.note`.
- **E9 Step 3:** a new `PayItem` kind `PayMatched = "matched"` with `Match *ExpectedMatch`. It is listed when its `expected_on` falls in the step's period (the same `inComing` test expected items use), or on any later finance day while its state is `different` or `offer`. `Amount` is the actual amount, positive. `Covered` is true. Overdue sorting is unchanged; `different` and `offer` items sort with overdue ones at the top. The expected date decides which period a match belongs to.
- **E10 API:** `PATCH /transactions/{transactionId}/match` (`updateMatch`, tag `accounts`, `write:accounts`, `session`), body `{acknowledge?: boolean, amount?: "change" | "keep", note?: string | null}` (null clears), 204. `Transaction` gains `match: ExpectedMatch` (optional) with `description`, `expectedOn`, `expectedCents` (bank sign), `differenceCents` (actual minus expected, bank sign), `repeat`, `automatic`, `state`, `undoable`, `note`. `undoable` is true when `unlinkTransaction` can undo the match: every one-off match, and the newest match of a repeating expected transaction by match order (`laterMatchSQL`, as E7); the pages hide Undo link when it is false. `LinkSummary.kind` gains `expected` (targetName is the description). `PayItem.kind` gains `matched` with `match`. `PayItem.refKind` becomes optional: a matched item has no look-ahead item to point to.
- **E11 MCP:** `link_transaction` gains `updateMatch` in its Ops and an action `match` with `acknowledge`, `amount` and `note` arguments. The tool count stays 27.
- **E12 Pages:** page logic in `web/src/lib/expectedMatch.ts` (`differenceText(match)` gives "$84.00 more" or "$12.00 less"; `amountQuestion(match)` gives "Change next month's expected amount to $X?" for monthly and "next year's" for yearly). Component `web/src/lib/components/MatchRow.svelte` serves the account screen and step 3.

## Review Focus

1. **Two charges fit one expected transaction:** two $50.00 charges three days apart and one expected $50.00. Expected: neither links on its own; both are suggestions. Test: Task 2 `TestTwoChargesFitOneExpectedStaySuggestions`.
2. **A charge fits a split bill and an expected transaction:** Expected: no automatic match; it stays a suggestion for both. Test: Task 2 `TestChargeFittingBillAndExpectedStaysSuggestion`.
3. **Undo of an automatic yearly match:** Expected: the expected transaction returns to its matched date, the charge never matches on its own again, and history shows myFi then the person. Test: Task 2 `TestUndoAutomaticYearlyMatch`.
4. **The 1% boundary:** expected $120.00; $121.20 is paid, $121.21 is different, and the same below it ($118.80 paid, $118.79 different). Test: Task 1 `TestWithin` and Task 3 `TestMatchStates`.
5. **A shared account with a view-only person:** Casey edits, Riley views. Expected: both see the match in step 3; Riley's Got it is 403; Casey's Got it clears it for Riley too. Test: Task 3 `TestGotItIsSharedAndNeedsEditRights`.

## Branches

One pull request per milestone, pushed one at a time after the previous one merges. Titles use `feat:`.

| Milestone | Branch | Tasks |
|---|---|---|
| 1 Matching core | `expected-matches` (carries the design and this plan) | 1 to 3 |
| 2 Screens | `expected-vs-actual-screens` | 4 to 6 |

## File Structure

```
internal/db/migrations/00006_expected_matches.sql   expected_matches (E1)
internal/money/within.go                            Within (E2)
internal/accounts/match.go                          ExpectedMatch, states, automatic match, undo, UpdateMatch
internal/accounts/suggest.go, expected.go, links.go hooks: E4 to E7
internal/accounts/financeday.go                     PayMatched items (E9)
internal/api/accounts.go (or a new match.go)        updateMatch, Transaction.match (E10)
internal/mcp/tools_accounts.go                      link_transaction action match (E11)
web/src/lib/expectedMatch.ts, components/MatchRow.svelte
web/src/routes/(app)/help/finance-day, docs/user/src/budget/finance-day.md
```

---

## Milestone 1: Matching core

### Task 1: Schema and the 1% rule

**Files:**
- Create: `internal/db/migrations/00006_expected_matches.sql`, `internal/money/within.go`, `internal/money/within_test.go`
- Modify: `internal/db/migrate_test.go` (expected version 6), `internal/admin/admin.go` (`hasDataSQL` names `expected_matches`, which references people), `.claude/skills/money-rules/SKILL.md` (one line: the 1% match rule and where its test lives)

**Interfaces:**
- Produces: the E1 table; `money.Within(actual, expected money.Cents, bp money.BasisPoints) bool`.

- [ ] **Step 1:** Write `TestWithin` as a table: expected -12000 with actual -12000, -12043, -12120 (true), -12121 (false), -11880 (true), -11879 (false); expected 0 with actual 0 (true) and -1 (false). Write `TestMigrateFromEmpty` expecting version 6, and `TestMatchNoteLength` (an insert with a 501-character note fails, an empty note fails).
- [ ] **Step 2:** `go test ./internal/money ./internal/db ./internal/admin`. Expected: FAIL.
- [ ] **Step 3:** Write the migration and `Within`.
- [ ] **Step 4:** `go test -race ./internal/money ./internal/db ./internal/admin`. Expected: PASS, with `TestHasDataSQLNamesEveryRestrictingTable` green.
- [ ] **Step 5:** Commit: `feat(db): expected matches and the 1% rule`.

### Task 2: Making and undoing matches (`internal/accounts`)

**Files:**
- Create: `internal/accounts/match.go`, `internal/accounts/match_test.go`
- Modify: `suggest.go` (`suggestOne` E4, `suggestAfterSync` skips matched transactions, `matchExpected` writes the match row, takes `actor *money.PersonID` and `automatic bool`), `expected.go` (E5 after `AddExpected`), `manual.go` (E5 after `UpdateEntry` on an expected transaction), `links.go` (`linksOf` reports a match; `Unlink` E7), `accounts.go` (`Transaction.Match *ExpectedMatch`, read with the transaction list)

**Interfaces:**
- Consumes: `money.Within`, the E1 table.
- Produces: `type ExpectedMatch struct{ Description string; ExpectedOn time.Time; Expected, Actual, Difference money.Cents; Repeat string; Automatic bool; State string; Note *string; ExpectedID *int64 }` (amounts in the bank's sign, `Difference = Actual - Expected`); the constants of E3; `ActionMatchAcknowledged = "match.acknowledged"`, `ActionMatchAmount = "match.amount"`, `ActionMatchNote = "match.note"`; `linkExpected = "expected"` as a `linkRecord.Kind`.

- [ ] **Step 1:** Write the tests, each with made-up data and exact cents:
  - `TestSyncedChargeMatchesOnItsOwn`: Jordan's checking has expected car insurance -$1,200.00 yearly on 2027-08-02; a synced -$1,284.00 posts 2027-08-03. After the sync the charge has a match (`Automatic`, state `different`, `Difference` -8400), the expected transaction is on 2028-08-02, `budget_bill` is set, there are no suggestions, and history has `expected.matched` with a null actor.
  - `TestTwoChargesFitOneExpectedStaySuggestions` (Review Focus 1).
  - `TestChargeFittingBillAndExpectedStaysSuggestion` (Review Focus 2).
  - `TestMoneyInAndHandEnteredStaySuggestions`: an expected +$300.00 refund and a matching synced +$300.00 stay a suggestion; a hand-entered -$50.00 on a manual account against an expected -$50.00 stays a suggestion; accepting it makes a match with `Automatic` false.
  - `TestAddingExpectedMatchesAnEarlierCharge`: the charge synced first, then Jordan adds the expected transaction; the charge matches at once.
  - `TestUndoAutomaticYearlyMatch` (Review Focus 3), and `TestUndoOneOffRestoresIt`, `TestUndoOlderMatchIsAConflict`.
- [ ] **Step 2:** `go test ./internal/accounts -run 'Match|Undo|Expected'`. Expected: FAIL.
- [ ] **Step 3:** Implement E4 to E7. The automatic match calls `matchExpected` in its own transaction; a refused match (the expected transaction went meanwhile) stores the suggestion instead, as `autoLink` does.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS, with every phase 2 and phase 4 suggestion test still green.
- [ ] **Step 5:** Commit: `feat(accounts): match expected transactions on their own`.

### Task 3: Got it, the amount offer, notes, and step 3 (`internal/accounts`)

**Files:**
- Modify: `match.go` (`UpdateMatch`, E8), `financeday.go` (E9), `match_test.go`, `financeday_test.go`

**Interfaces:**
- Consumes: Task 2's `ExpectedMatch` and states.
- Produces: `type MatchUpdate struct{ Acknowledge bool; Amount *string; Note *string; ClearNote bool }`; `func (s *Service) UpdateMatch(ctx context.Context, actor money.PersonID, txID int64, in MatchUpdate) error`; `PayMatched = "matched"` and `PayItem.Match *ExpectedMatch`.

- [ ] **Step 1:** Write the tests:
  - `TestMatchStates`: expected -$120.00 with actual -$121.20 is `paid` and Acknowledge is a ValidationError on `acknowledge`; -$121.21 is `different`, then `offer` after Acknowledge, then `done` after Amount "keep".
  - `TestChangeSetsTheRepeatingAmount`: Amount "change" on the car insurance match sets the 2028 expected transaction to -$1,284.00 and records `match.amount`; a second answer is a ConflictError; Amount on a one-off match is a ConflictError.
  - `TestGotItIsSharedAndNeedsEditRights` (Review Focus 5).
  - `TestMatchNote`: set, change, clear; 501 characters is a ValidationError.
  - `TestStep3ListsMatches`: on the finance day whose period holds 2027-08-02, step 3 has a `matched` item with Amount $1,284.00 and `Covered`; a `paid` match is listed only in its own period; a `different` one is still listed on the next two finance days, and gone after Acknowledge and an answer.
- [ ] **Step 2:** `go test ./internal/accounts -run 'Match|Step3|GotIt|Change'`. Expected: FAIL.
- [ ] **Step 3:** Implement E8 and E9.
- [ ] **Step 4:** `go test -race ./internal/accounts`, then `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): acknowledge matches and list them on the finance day`.

---

## Milestone 2: Screens

### Task 4: API and MCP

**Files:**
- Modify: `api/openapi.yaml` (E10), `internal/api` (handler and mapping), `internal/mcp/tools_accounts.go` (E11) and its test; run `just gen`

**Interfaces:**
- Consumes: `UpdateMatch`, `ExpectedMatch`, `PayMatched`.
- Produces: operation `updateMatch`; schemas `ExpectedMatch`, `MatchUpdateInput`; generated `web/src/lib/api/schema.d.ts`.

- [ ] **Step 1:** Write API tests: `TestUpdateMatch` (204; 403 for view rights; 404 for no rights; 409 for a second amount answer; 422 for acknowledging a paid match; 400 for an unknown amount value), `TestTransactionShowsMatch` (fields of E10 with bank signs), `TestFinanceDayListsMatched`. Write `TestLinkTransactionMatchAction` in the MCP tests, needing Allow changes. `TestEveryOperationHasAToolOrAReason` must pass.
- [ ] **Step 2:** `go test ./internal/api ./internal/mcp`. Expected: FAIL.
- [ ] **Step 3:** Add the operation and schemas, `just gen`, the handler, and the MCP action.
- [ ] **Step 4:** `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(api): update expected matches`.

### Task 5: The pages

**Files:**
- Create: `web/src/lib/expectedMatch.ts`, `web/src/lib/expectedMatch.test.ts`, `web/src/lib/components/MatchRow.svelte`, `web/e2e/expected-match.spec.ts`
- Modify: the account screen's transaction list (`web/src/routes/(app)/accounts/[id]/+page.svelte` or the component it uses), `web/src/lib/components/FinanceDayPanel.svelte` (step 3), `web/src/lib/financeDayScreen.ts` if step 3 items are shaped there, `web/e2e/simplefin-seed.json` if the e2e needs a seeded charge

**Interfaces:**
- Consumes: the generated `ExpectedMatch` and `PayItem` types; `PATCH /transactions/{id}/match`; `DELETE` unlink.

- [ ] **Step 1:** Write Vitest cases: `differenceText` gives "$84.00 more" for actual -128400 and expected -120000, "$12.00 less" for -10800 against -12000, and "" for paid; `amountQuestion` gives "Change next year's expected amount to $1,284.00?" for yearly and "Change next month's expected amount to $121.50?" for monthly. Write the e2e `a different amount waits for Got it`: a seeded synced charge matches an expected transaction on its own; step 3 shows "Paid $1,284.00", "expected $1,200.00", "$84.00 more" and Automatic; Got it shows the question; Keep removes it; the account screen shows the match with Undo link, and Undo link brings the expected transaction back. Write `a paid match needs no tap`.
- [ ] **Step 2:** `cd web && npm exec --no -- vitest run src/lib/expectedMatch.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Build `MatchRow.svelte` (both amounts, the difference, the Automatic mark, Got it and Undo link for editors only, the question with Change and Keep, the note with a loading state on every save) and use it in both places, matching the mockup chosen in the design conversation (step 3 row: "Paid $1,284.00, expected $1,200.00, $84.00 more").
- [ ] **Step 4:** `just check` and `just e2e`. Expected: PASS in all four projects.
- [ ] **Step 5:** Commit: `feat(web): expected versus actual on the finance day and account screen`.

### Task 6: Help, user guide, and docs

**Files:**
- Modify: `web/src/routes/(app)/help/finance-day/+page.svelte` and `docs/user/src/budget/finance-day.md` together (the Expected transactions section: automatic matching, what stays a suggestion, Got it, Change or Keep, the note, Undo link); `CLAUDE.md` (Status: phase 5 design and plan; package map: `internal/accounts` gains expected matches); `docs/superpowers/specs/2026-12-11-myfi-design.md` section 8 (phase 5 points to the new design); `docs/superpowers/specs/2026-12-12-myfi-bank-sync-design.md` section 5 and `docs/superpowers/specs/2026-12-15-myfi-budgeting-design.md` section 4 (a dated note pointing to the phase 5 design for the changes it lists in its section 9)

- [ ] **Step 1:** Write the help and guide text as instructions only (project rule), the same words in both.
- [ ] **Step 2:** `just site`. Expected: the guide builds.
- [ ] **Step 3:** `just check`. Expected: PASS.
- [ ] **Step 4:** Commit: `docs: expected versus actual in the help and designs`.
