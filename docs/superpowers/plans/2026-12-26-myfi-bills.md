# Bills Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the bill the one record behind private bills, shared bills, and card, loan and promotion payments, with transactions and splits attached to it.

**Architecture:** Today's `bills` rows become `split_entries` and keep their IDs, so settling and history are not rewritten. New tables `bills`, `bill_dues` and `bill_splits` hold the bill, its due dates and the agreement to share it. `internal/bills` holds dates and storage with no rights. `internal/splits` owns splits and entries. `internal/accounts` owns rights, linking, the finance day and the bill operations, because it already imports `splits`. The old API stays until the new screens replace it.

**Tech Stack:** Go, PostgreSQL (pgx, goose), OpenAPI (oapi-codegen, openapi-typescript), Svelte 5, Vitest, Playwright. No new dependency.

**Spec:** `docs/superpowers/specs/2026-12-26-myfi-bills-design.md`. Read it with this plan. Section numbers below are its sections.

## Global Constraints

- Work on branch `feat/bills`. One commit per task, with the title given. Do not push. It becomes one pull request at the end.
- Every commit passes `just check`. Tasks 1, 4 to 9, 11, 12 and 14 also pass `just e2e`. Run them one after the other: both run `npm ci`.
- Outside direnv, run commands as `nix develop path:./nix --command <cmd>`. Run `just db` first.
- Exit code 139 or a SIGSEGV from Node is the known machine fault. Log it as the crash-tracking memory says, then rerun.
- Never write to the owner's databases, `myfi_dev` and `myfi_demo`, and never stop their `just demo`. Copy with `pg_dump`.
- Money is `money.Cents`. No floats. Money tests come before screens.
- Migrations are forward-only. Start with `-- +goose Up`, write no Down, never edit a committed one. Raise the version in `internal/db/migrate_test.go`.
- Lock order: the group's row, then the bill's row, then account rows in ID order.
- Services use `s.now`, `s.today()` and `s.thisMonth()`, never `time.Now()`.
- A person who may not see a bill gets `ErrNotFound`. Rights too low on a visible one give `ErrForbidden`.
- The confidence rules stay: 7 days, 20%, 1%, auto-confirm after three accepted suggestions in a row.
- Card payments cannot be split. Loan and promotion payments can.
- Screens say Bill, Due date, Split, Repeat, Paid from, Paid another way, Not paid yet, Overdue, Paid. They never say "entered bill", "account bill", "split entry" or "recurring bill".
- No em-dashes, no emoji. No real names, hostnames or finances. Test people are Jordan, Casey, Riley and Sam.
- Comments and docs describe the app as it is. Each task removes what it replaces.
- Read the project skill a task names before starting it.

## Review Focus

1. A monthly bill's day changes from the 5th to the 20th after this month's 5th was paid: this month gets no second due date. Pinned in Task 4.
2. One transaction pays two months of a split loan: the entry it is linked to takes at most one amount due, and the next month stays open. Pinned in Task 9.
3. A person can edit the Paid from account but is outside the group that splits the bill: they see "Split bill" with no names, and every change is refused. Pinned in Task 5.
4. A split ends while an entry was moved to a later month by settling: that unpaid entry goes too, and settled months do not change. Pinned in Task 6.
5. Two sync runs, or a sync and an Accept, link two transactions to one due date at the same moment: both links count once and the entry's amount is their total. Pinned in Task 7.

## File Structure

| File | Responsibility |
| --- | --- |
| `internal/db/migrations/00020_split_entries.sql` | Renames only |
| `internal/db/migrations/00021_bills.sql` | New tables; converts recurring and one-time shared bills |
| `internal/db/migrations/00022_private_bills.sql` | Converts expected withdrawals and their matches |
| `internal/db/migrations/00023_account_bills.sql` | Account bills and payment links to a due date |
| `internal/bills/schedule.go` | Dates of a bill, pure |
| `internal/bills/store.go` | Rows of `bills` and `bill_dues`, and making due dates; runs in the caller's transaction, no rights |
| `internal/splits/split.go` | The agreement: set, end, make entries, bring an entry in line |
| `internal/accounts/bills.go` | Bill operations with rights |
| `internal/accounts/bills_read.go` | The Bills list and a bill's page |
| `internal/accounts/bills_link.go` | Linking a transaction to a due date, undo, differences |
| `internal/accounts/bills_account.go` | Bills of loans, cards and promotions; This is a loan payment |
| `internal/api/bills.go`, `internal/mcp/tools_bills.go` | The new operations and tools |
| `web/src/lib/bills.ts` | Page logic: rows, status, form, validation |
| `web/src/routes/(app)/bills/+page.svelte`, `bills/[id]/+page.svelte` | The two screens |
| `web/src/lib/components/BillEditor.svelte`, `BillSplitForm.svelte`, `BillPayments.svelte` | The form, the split, the payments table |

The conversion is three files because each goes with the code that reads it. They run together in one upgrade.

---

### Task 1: Clean start and the before-and-after check

**Files:**
- Commit as it is: the uncommitted `SuggestionQuestion.svelte` change in the working tree
- Create: `scripts/bills-check.sh`, `scripts/bills-check.mjs` (both deleted in Task 14)

**Interfaces:**
- Produces: `scripts/bills-check.sh <git-ref> <out.json>`. It builds the server of `<git-ref>` in a temporary worktree, restores a dump of `myfi_demo` into the database `myfi_bills_check`, starts that server and a fake OIDC provider on free ports, signs in as Jordan and as Casey, writes the totals, and stops only what it started.

- [ ] **Step 1:** Run `just check`, then `just e2e`. Commit the working tree change as `feat: open the bill from a suggestion's question`.
- [ ] **Step 2:** Write `bills-check.mjs`. For each person it writes, with sorted keys: for each group and month `{month, settled, balances, transfers, billCount}`; for the current finance day of each panel `{members, summary, toPayTotal, toPayCount, afterBalance, lowest: {on, balance}}`. It reads `/groups`, `/groups/{id}/months`, `/groups/{id}/months/{month}` and `/finance-day`, none of which this plan removes.
- [ ] **Step 3:** Write `bills-check.sh`. Take the dump once and keep it at `.direnv/bills-check/demo.sql`, so every later run starts from the same data. `cf4ee7a` is the baseline ref.
- [ ] **Step 4:** Run it twice on `cf4ee7a` on the same day and `diff` the two files. Expected: no difference. Both sides of any comparison must run on the same day.
- [ ] **Step 5:** Commit: `test: compare totals before and after a data change`

### Task 2: Shared bill rows become split entries

**Files:**
- Create: `internal/db/migrations/00020_split_entries.sql`
- Modify: SQL in `internal/splits/*.go`, `internal/accounts/*.go`, `internal/admin/*.go`, and tests that insert these rows; `internal/db/migrate_test.go`

**Interfaces:**
- Produces: tables `split_entries` (was `bills`) and `split_entry_portions` (was `bill_portions`); columns `split_entry_portions.entry_id`, `bill_links.entry_id`, `history.entry_id` (each was `bill_id`). Go names do not change in this task.

- [ ] **Step 1:** Write `TestSplitEntriesMigration`: migrate to 19, insert a group, a settled month, a bill with ID 7, its portions, a link and a history row; migrate to 20. Assert `split_entries` has ID 7 with the same amounts, and that the link, the history row and the settled month's transfers are unchanged.
- [ ] **Step 2:** Run `go test ./internal/db -run TestSplitEntriesMigration`. Expected: FAIL, no migration 20.
- [ ] **Step 3:** Write the migration with `alter table ... rename` only, including the sequence, indexes and constraints that carry the old names. Change the SQL that names them.
- [ ] **Step 4:** Run `just check`. Expected: PASS with no API change (`just gen-check` clean).
- [ ] **Step 5:** Commit: `refactor: name shared bill rows split entries`

### Task 3: A bill's dates

**Files:**
- Create: `internal/bills/schedule.go`, `internal/bills/schedule_test.go`

**Interfaces:**
- Consumes: `budget.Repeat(anchor time.Time, repeat string, from, to time.Time) []time.Time`
- Produces:

```go
type Repeat string

const (
	Never   Repeat = "never"
	Monthly Repeat = "monthly"
	Yearly  Repeat = "yearly"
)

// Schedule is when a bill is due. First is its first due date and the day
// its repeats count from. No date is on or after StoppedOn.
type Schedule struct {
	First     time.Time
	Repeat    Repeat
	StoppedOn *time.Time
}

func (s Schedule) Dates(from, to time.Time) []time.Time // both included, in order
func (s Schedule) Next(after time.Time) (time.Time, bool)
// Moved returns s with a new day and repeat, starting after the period of
// lastKept: a monthly bill never gets two due dates in one month, nor a
// yearly one two in a year. A nil lastKept starts at first.
func (s Schedule) Moved(first time.Time, r Repeat, lastKept *time.Time) Schedule
```

- [ ] **Step 1:** Write table tests: monthly from Jan 31, 2027 gives Jan 31, Feb 28, Mar 31, Apr 30; yearly from Feb 29, 2028 gives Feb 28, 2029 and Feb 29, 2032; Never gives one date, and none when `from` is after it; `StoppedOn` Mar 31 leaves out Mar 31; `Moved` to the 20th with `lastKept` Dec 5, 2026 starts Jan 20, 2027; `Moved` with `lastKept` nil starts at `first`.
- [ ] **Step 2:** Run `go test ./internal/bills`. Expected: FAIL, undefined.
- [ ] **Step 3:** Implement. Map `Never` to `budget.NoRepeat` at the call to `budget.Repeat`.
- [ ] **Step 4:** Run it again. Expected: PASS.
- [ ] **Step 5:** Commit: `feat: work out a bill's due dates`

### Task 4: Bills, due dates and splits in the database

**Files:**
- Create: `internal/db/migrations/00021_bills.sql`, `internal/bills/store.go`, `internal/bills/store_test.go`, `internal/splits/split.go`, `internal/splits/split_test.go`
- Modify: `internal/splits/recurring.go`, `billsfor.go`, `links.go`, `bills.go`, `internal/accounts/{links,paidfrom,suggest,financeday_bills}.go`, `internal/db/{migrate,constraints}_test.go`, `cmd/myfi/main.go`

**Interfaces:**
- Consumes: `bills.Schedule`
- Produces, in the database:

```sql
bills(id, owner_id, account_id null, name, expected_cents null, repeat, first_on,
      stopped_on null, made_through date null, paid_from_account_id null, revision, created_at)
      -- account_id set: a loan's, card's or promotion's bill (Task 9)
bill_dues(id, bill_id, scheduled_on, due_on, expected_cents null, actual_cents null,
      comment, closed_at null, closed_by null, deleted_at null, unique (bill_id, scheduled_on))
      -- closed_at: Paid another way
bill_splits(id, bill_id, group_id, bill_type_id, payer_id, from_on, ended_on null,
      paid_from_account_id null)  -- at most one per bill with ended_on null
bill_split_portions(split_id, person_id, bp)
split_entries: + bill_due_id null unique, - recurring_bill_id, - period
bill_links: + bill_due_id null; exactly one of bill_due_id and entry_id is set
bill_history(id, bill_id, actor_id null, via_ai, at, action, before, after)
suggestions: target kind 'bill' now holds a due date's ID
auto_confirm: target kind 'bill' (a bill's ID) replaces 'recurring'
```

- Produces, in Go:

```go
// internal/bills
type Bill struct {
	ID        int64
	Owner     money.PersonID
	AccountID *int64
	Name      string
	Expected  *money.Cents
	Schedule  Schedule
	MadeThrough *time.Time
	PaidFrom  *int64
	Revision  int64
}
type Due struct {
	ID, BillID       int64 // ID is 0 for a due date not stored yet
	ScheduledOn, On  time.Time
	Expected, Actual *money.Cents
	Comment          string
	Closed           bool // Paid another way
}
func Load(ctx context.Context, q Querier, id int64) (Bill, error) // ErrNotFound
func Lock(ctx context.Context, tx pgx.Tx, id int64) (Bill, error)
func Insert(ctx context.Context, tx pgx.Tx, b Bill) (Bill, error)
func Save(ctx context.Context, tx pgx.Tx, b Bill) (Bill, error) // raises Revision
func Dues(ctx context.Context, q Querier, b Bill, today, from, to time.Time) ([]Due, error)
func MakeDues(ctx context.Context, tx pgx.Tx, b Bill, today, through time.Time) (int, error)
func StoreDue(ctx context.Context, tx pgx.Tx, b Bill, scheduledOn time.Time) (Due, error)
func Reschedule(ctx context.Context, tx pgx.Tx, b Bill, next Schedule, today time.Time) (Bill, error)

// internal/splits
type Split struct {
	ID, BillID, GroupID, BillTypeID int64
	Payer    money.PersonID
	Portions []money.Portion
	FromOn   time.Time
	EndedOn  *time.Time
	PaidFrom *int64
}
type SplitInput struct {
	GroupID, BillTypeID int64
	Payer    money.PersonID
	Portions []money.Portion // nil: the bill type's
	FromOn   time.Time
}
func (s *Service) SetSplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill, in SplitInput) (Split, error)
func (s *Service) EndSplit(ctx context.Context, tx pgx.Tx, actor money.PersonID, b bills.Bill) error
func SplitOf(ctx context.Context, q querier, billID int64) (*Split, error) // the running one, else nil
func (s *Service) MakeEntries(ctx context.Context, tx pgx.Tx, b bills.Bill, sp Split) (int, error)
func (s *Service) SyncEntry(ctx context.Context, tx pgx.Tx, actor *money.PersonID, dueID int64, payer *money.PersonID) error
```

Rules the signatures do not show:

- `made_through` is the last date up to which due dates were made. Null means a converted row: readers and `MakeDues` treat it as `today`, and `MakeDues` then stores the real value. This keeps missed repeats of a late expected withdrawal unmade (section 12).
- `MakeDues` runs through the later of the end of the current month and 7 days after today, so a charge that comes early finds its due date. `MakeEntries` makes entries only through the current month.
- `Reschedule` deletes stored due dates of today or later that have no link, no actual amount, no comment and are not closed, then calls `Schedule.Moved` with the last kept date.
- `SyncEntry` is the only writer of an entry that has a due date. It copies the due date's name, date, expected and actual amount. An entry in a settled month never changes: the call returns a `ConflictError`.
- The conversion follows the table in section 12. A one-time shared bill counts as made from a transaction when it has exactly one link, `account_history` holds a `link` row naming both, and its `bill.created` history row has the same time as that link (one transaction, so `now()` is equal). Every other one-time bill becomes a bill with Repeat Never.
- The API does not change in this task. Handlers turn the auto-confirm kind `recurring` into `bill`, and answer a bill suggestion's `targetId` with its entry's ID, until Task 12.
- A recurring bill's `payer_id` is the owner. Its paid-from pick goes to `bill_splits.paid_from_account_id`.

- [ ] **Step 1:** Write `TestBillsMigration` from version 20 with one row for every shared line of section 12: a running and a stopped recurring bill, a generated entry with a link, a deleted generated entry, an entry moved to a later month, a one-time bill made from a transaction, a one-time bill typed and linked later, a paid-from pick, an auto-confirm switch, an open and a rejected suggestion. Assert each target row, and that every `split_entries` amount, month and portion is unchanged.
- [ ] **Step 2:** Write `store_test.go`: `MakeDues` twice makes no duplicate; a deleted due date is not made again; `made_through` null with a waiting date of Oct 10 and today Dec 26 makes no Nov 10 or Dec 10; `Reschedule` from the 5th to the 20th after the Dec 5 due date was paid gives Jan 20 as the next (Review Focus 1); an untouched later due date takes the new amount and an edited one keeps its own.
- [ ] **Step 3:** Write `split_test.go`: `SetSplit` copies the type's percentages when `Portions` is nil and refuses percentages that do not add up to 100%; a second running split is a `ConflictError`; changing the split does not change an entry already made; `SyncEntry` on a settled entry is a `ConflictError`; a yearly bill makes its entry in the month of its date.
- [ ] **Step 4:** Run `go test ./internal/db ./internal/bills ./internal/splits`. Expected: FAIL.
- [ ] **Step 5:** Write the migration, `store.go` and `split.go`. Rewrite `ListRecurring`, `CreateRecurring`, `UpdateRecurring`, `StopRecurring`, `GenerateDue`, `BillsFor` and `BillsOfRecurring` on the new tables, with the same signatures and API answers. `RecurringBill.ID` is the bill's ID. Update every caller of `recurring_bills` and `recurring_paid_from`.
- [ ] **Step 6:** Run `just check`. Expected: PASS. The API tests for recurring bills pass unchanged.
- [ ] **Step 7:** Run the check script on `cf4ee7a` and on this commit, and `diff`. Expected: no difference.
- [ ] **Step 8:** Commit: `feat: store bills, their due dates and their splits`

### Task 5: Bill operations and who may use them

**Files:**
- Create: `internal/accounts/bills.go`, `internal/accounts/bills_read.go`, `internal/accounts/bills_test.go`
- Modify: `internal/splits/history.go`, `internal/accounts/{history,feed,sharing}.go`

**Interfaces:**
- Consumes: everything Task 4 produces
- Produces:

```go
type BillRights struct{ See, Edit, EditSplit, End, Anonymous bool }
func (s *Service) billRights(ctx context.Context, q querier, actor money.PersonID, b bills.Bill, sp *splits.Split) (BillRights, error)

type BillInput struct {
	Name     string
	Expected money.Cents
	FirstOn  time.Time
	Repeat   bills.Repeat
	PaidFrom *int64
	Actual   *money.Cents       // Already paid
	Split    *splits.SplitInput // nil: not split
}
type DueInput struct {
	On       *time.Time
	Expected *money.Cents
	Actual   *money.Cents
	ClearActual, Closed *bool
	Comment  *string
	Portions []money.Portion // this entry's own percentages
}
type BillStatus string // "notPaid", "overdue", "paid", "closed"
type BillDue struct {
	bills.Due
	Status BillStatus
	Links  []splits.BillLink
	Entry  *splits.Bill // nil when not split
}
type BillView struct {
	bills.Bill
	Kind         string // "bill", "loan", "card", "promotion"
	PaidFromName string
	Split        *splits.Split
	GroupName    string
	Next         *BillDue
	OverdueCount int
	Rights       BillRights
}
func (s *Service) ListBills(ctx context.Context, actor money.PersonID) ([]BillView, error)
func (s *Service) GetBill(ctx context.Context, actor money.PersonID, id int64) (BillView, []BillDue, error)
func (s *Service) CreateBill(ctx context.Context, actor money.PersonID, in BillInput) (BillView, error)
func (s *Service) UpdateBill(ctx context.Context, actor money.PersonID, id int64, in BillInput) (BillView, error)
func (s *Service) StopBill(ctx context.Context, actor money.PersonID, id int64) error
func (s *Service) DeleteBill(ctx context.Context, actor money.PersonID, id int64) error
func (s *Service) UpdateDue(ctx context.Context, actor money.PersonID, id int64, scheduledOn time.Time, in DueInput) (BillDue, error)
func (s *Service) BillHistory(ctx context.Context, actor money.PersonID, id, before int64, limit int) ([]HistoryEntry, error)
```

- [ ] **Step 1:** Write a rights test with one row per line of the table in section 6: owner, account viewer, account editor, group member, outsider who sees the paying account of a split bill, stranger. For each, assert the result of `GetBill`, `UpdateBill` and `UpdateDue`. The outsider who can edit the account gets `Anonymous`, the name `Split bill`, no group, no portions, and `ErrForbidden` on both changes (Review Focus 3). The stranger gets `ErrNotFound` on all three.
- [ ] **Step 2:** Write operation tests: the name takes 1 to 80 characters; the amount 1 cent to $999,999,999.99; `Paid from` must be an account the actor can edit; `UpdateDue` with a typed actual amount while a link exists is a `ConflictError` with the text of `reasonLinkedActual`; `Closed` on a split due date sets the entry's actual amount to the expected one; `DeleteBill` with a payment is a `ConflictError`; `StopBill` keeps paid and overdue due dates; a group member's `GetBill` holds no due date before the split's `FromOn`.
- [ ] **Step 3:** Write a history test: a change made before the split is in the bill's history and not in the group's; one made while split is in both.
- [ ] **Step 4:** Run `go test ./internal/accounts -run 'TestBill'`. Expected: FAIL.
- [ ] **Step 5:** Implement. A bill's history goes to `bill_history` (Task 4). While a bill is split, also write the group's history through `splits`.
- [ ] **Step 6:** Run `just check`. Expected: PASS.
- [ ] **Step 7:** Commit: `feat: create, change and stop bills`

### Task 6: Split a bill, end a split, split a transaction

**Files:**
- Modify: `internal/accounts/bills.go`, `internal/splits/split.go`, `internal/accounts/links.go`
- Test: `internal/accounts/bills_split_test.go`

**Interfaces:**
- Produces:

```go
func (s *Service) SplitBill(ctx context.Context, actor money.PersonID, billID int64, in splits.SplitInput) (BillView, error) // sets or changes
func (s *Service) EndBillSplit(ctx context.Context, actor money.PersonID, billID int64) (BillView, error)
func (s *Service) SetSplitPaidFrom(ctx context.Context, actor money.PersonID, billID int64, accountID *int64) error // the payer only
func (s *Service) SplitTransaction(ctx context.Context, actor money.PersonID, txID int64, in splits.SplitInput) (splits.Bill, error)
func (s *Service) UnsplitTransaction(ctx context.Context, actor money.PersonID, txID int64) error
```

- [ ] **Step 1:** Write the tests:
  - Splitting $138.40 at 50/50 from Dec 21 makes one December entry of $69.20 each.
  - Ending it after December was paid keeps December, and the bill has no entry in January.
  - An unpaid November entry that settling moved to December goes when the split ends, and November's stored transfers do not change (Review Focus 4).
  - A new payer clears `paid_from_account_id`; ending the split brings back the owner's pick.
  - A payer outside the group is a `ValidationError` on `payerId`.
  - `SplitTransaction` on a transaction that pays a bill is a `ConflictError`, `This transaction pays a bill. Split the bill instead.`
  - `SplitTransaction` makes an entry with no due date and no bill, and `UnsplitTransaction` removes it, unless its month is settled.
- [ ] **Step 2:** Run `go test ./internal/accounts -run 'TestSplit|TestEndSplit|TestUnsplit'`. Expected: FAIL.
- [ ] **Step 3:** Implement. `SplitTransaction` replaces the body of `CreateBillFrom`, which stays as a thin caller until Task 12.
- [ ] **Step 4:** Run `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat: split a bill or a transaction`

### Task 7: Private bills replace expected withdrawals, and linking

**Files:**
- Create: `internal/db/migrations/00022_private_bills.sql`, `internal/accounts/bills_link.go`, `internal/accounts/bills_link_test.go`
- Modify: `internal/accounts/{suggest,match,expected,manual,otherside,links,readers,review}.go` and their tests, `api/openapi.yaml`, `internal/api/accounts.go`, `web/src/lib/components/TransactionList.svelte`, e2e specs

**Interfaces:**
- Consumes: `bills.StoreDue`, `splits.SyncEntry`, `billRights`
- Produces:

```go
func (s *Service) LinkToDue(ctx context.Context, actor money.PersonID, txID, billID int64, scheduledOn time.Time) error
func (s *Service) linkToDueTx(ctx context.Context, tx pgx.Tx, actor *money.PersonID, txID, acct, dueID int64, automatic bool) error // nil actor: myFi
func (s *Service) CreateBillFromTransaction(ctx context.Context, actor money.PersonID, txID int64, in BillInput) (BillView, error)
func (s *Service) AnswerDifference(ctx context.Context, actor money.PersonID, txID int64, in MatchUpdate) error
```

- `bill_links` gains `acknowledged_by`, `acknowledged_at` and `amount_answer`, copied from `expected_matches`.
- `Suggestion` gains `BillID *int64`. A private bill's suggestion has no `groupId`, so the old question shows its name without a link until Task 12.
- **The account page until Task 12.** `Transactions` adds the bills paid from the account as rows with source `expected`: each unpaid stored due date, then the next one. The contract's `Transaction` gains optional `billId` and `scheduledOn`. These rows have `id` 0, so `TransactionList` keys them by `billId` and `scheduledOn`, and shows no Edit, Delete or Paid another way on them. `addExpected` answers with such a row when it made a bill. Remove the e2e steps that edit an expected withdrawal; Task 11 tests the same things on the bill's page.

- [ ] **Step 1:** Write `TestPrivateBillsMigration` from version 21: a one-off and a monthly expected withdrawal, a late monthly one waiting since October, past matches with an answer and an acknowledgement, an expected deposit, and an expected withdrawal with `other_side_id`. Assert: the first three are bills with Repeat Never, Monthly and Monthly; the late one has one open due date in October and `made_through` null; matches became links with the same amounts and answers; the last two did not change; matched transactions keep `budget_bill`.
- [ ] **Step 2:** Move the money-out cases of `match_test.go` and `suggest_test.go` to due dates. Keep each case and its numbers: links alone within 7 days and 20% as the only fit, suggests with two fits, paid within 1%, asks above it, undo gives the due date back, a rejected suggestion does not return. Add: a split bill never links alone without its switch; a transaction can pay a due date 5 days before the month starts.
- [ ] **Step 3:** Add `TestConcurrentLinks`: two goroutines link -$60 and -$78.40 to one split due date. Assert two links and an entry of $138.40 (Review Focus 5).
- [ ] **Step 4:** Add: `AddExpected` with a negative amount and no other account makes a bill with Repeat Never and answers its due date; with another account it stays an expected transaction. Update the function's comment to match.
- [ ] **Step 5:** Run `go test ./internal/db ./internal/accounts`. Expected: FAIL.
- [ ] **Step 6:** Implement. `billCandidates` and the money-out half of `expectedCandidates` become one `dueCandidates`. `matchExpected` keeps deposits only.
- [ ] **Step 7:** Run `just check`. Expected: PASS.
- [ ] **Step 8:** Commit: `feat: link transactions to bills`

### Task 8: The finance day, look-ahead and alerts read bills

Read `money-rules` first.

**Files:**
- Modify: `internal/accounts/{financeday,financeday_bills,financeday_lookahead,review,overview}.go`, `internal/splits/billsfor.go`, `internal/budget/lookahead.go`, and their tests

**Interfaces:**
- Consumes: `bills.Dues`, `BillStatus`
- Produces: `PayItem.Kind` is `due` for loans, cards and promotions and `bill` for every other bill; `PayItem.BillID *int64`; `budget.ItemBill` covers private bills; `KindAttentionBill = "bill"`, level alert.

- [ ] **Step 1:** Change `financeday_test.go` cases that use expected withdrawals to private bills and keep every total. Add: a private bill and a shared bill on the same account each appear once; a monthly bill unpaid in October and November counts twice; a bill whose Paid from is a card counts as that card's expected charge does today.
- [ ] **Step 2:** Add attention tests: an overdue private bill gives the owner and people who can edit its account an alert; an overdue split bill gives only its payer one; it goes when the due date is paid or closed.
- [ ] **Step 3:** Run `go test ./internal/accounts -run 'TestFinanceDay|TestLookAhead|TestAttention'`. Expected: FAIL.
- [ ] **Step 4:** Implement. `placeBills` takes private bills too, so one function decides whose panel pays.
- [ ] **Step 5:** Run `just check`, then the check script on `cf4ee7a` and this commit. Expected: `diff` is empty, or shows only a difference this design asks for. Write each one in the commit message.
- [ ] **Step 6:** Commit: `feat: one list of bills on the finance day`

### Task 9: Loan, card and promotion payments are bills

Read `money-rules` first.

**Files:**
- Create: `internal/db/migrations/00023_account_bills.sql`, `internal/accounts/bills_account.go`, `internal/accounts/bills_account_test.go`
- Modify: `internal/accounts/{details,accounts,links,due,suggest,bills_read}.go`

**Interfaces:**
- Consumes: `dueItemsThrough`, `linkPaymentTx`, `SetSplit`, `SyncEntry`
- Produces:

```go
func (s *Service) ensureAccountBill(ctx context.Context, tx pgx.Tx, accountID int64) (bills.Bill, error)
func (s *Service) accountDues(ctx context.Context, q querier, viewer money.PersonID, b bills.Bill, sp *splits.Split) ([]BillDue, error)
func (s *Service) MoveBillToAccount(ctx context.Context, actor money.PersonID, billID, accountID int64) (BillView, error)
```

- Migration 23: a `bills` row with `account_id` for each card, loan and promotion account that has details; `payment_links.bill_due_id null`. Due dates of an account bill are stored only while it is split.
- `accountDues` uses the viewer's finance days, or the payer's while split.
- `linkPaymentTx` on a split account sets `bill_due_id` to the oldest due date not paid in full, then calls `SyncEntry`.
- Entry amount: the sum of that due date's links, at most the amount due. It is set only once the sum reaches the amount due or the due date is handled; until then the entry has no actual amount.

- [ ] **Step 1:** Write the split mortgage test. A $1,850 loan payment, split 50/50, Jordan pays. One transaction of -$1,850 linked as a payment covers the due date, lowers the loan's predicted balance as before, and gives an entry of $1,850. Settle the month: Casey owes Jordan $925. Unlinking is then a `ConflictError`.
- [ ] **Step 2:** Add: -$2,000 gives an entry of $1,850. -$3,700 gives December $1,850 and leaves January open (Review Focus 2). -$900 leaves the entry with no actual amount, and a second -$950 fills it. Paid another way gives $1,850. Casey and Jordan with different finance days get the same entry.
- [ ] **Step 3:** Add: splitting a card's bill is a `ConflictError`, `A card payment cannot be split. Split the purchase instead.` A group member's view of a split loan holds no balance, rate, term or earlier payment. Removing the account ends the split and keeps the entries. Changing an account's kind to checking does the same.
- [ ] **Step 4:** Add `MoveBillToAccount`: the split moves from the next unpaid due date, the old bill stops, past entries and links do not change, the finance day counts the payment once, and it needs edit rights on both. A card as the target is a `ValidationError` on `accountId`.
- [ ] **Step 5:** Run `go test ./internal/db ./internal/accounts -run 'TestAccountBill|TestMoveBill|Migration'`. Expected: FAIL.
- [ ] **Step 6:** Implement.
- [ ] **Step 7:** Run `just check`, then the check script against `cf4ee7a`. Expected: as in Task 8.
- [ ] **Step 8:** Commit: `feat: loan, card and promotion payments are bills`

### Task 10: The API

Read `openapi-first` first.

**Files:**
- Modify: `api/openapi.yaml`, `internal/mcp/excluded.go`; generated files
- Create: `internal/api/bills_v2_test.go` (Task 12 renames it `bills_test.go`), handlers in `internal/api/bills.go`

**Interfaces:**
- Consumes: the service methods of Tasks 5 to 9
- Produces, all tagged `accounts` with `read:accounts` or `write:accounts`:

| Operation | Path |
| --- | --- |
| `listBills`, `addBill` | `GET`, `POST /bills` |
| `readBill`, `changeBill`, `removeBill` | `GET`, `PUT`, `DELETE /bills/{billId}` |
| `stopBill` | `POST /bills/{billId}/stop` |
| `changeBillDue` | `PATCH /bills/{billId}/dues/{scheduledOn}` |
| `splitBill`, `endBillSplit` | `PUT`, `DELETE /bills/{billId}/split` |
| `setSplitPaidFrom` | `PUT /bills/{billId}/split/paid-from` |
| `moveBillToAccount` | `POST /bills/{billId}/account` |
| `listBillHistory` | `GET /bills/{billId}/history` |
| `addBillFromTransaction` | `POST /transactions/{transactionId}/bill` |
| `splitTransaction`, `unsplitTransaction` | `PUT`, `DELETE /transactions/{transactionId}/split` |

- Schemas `BillSummary`, `BillDetail`, `BillDue`, `BillSplit`, `BillInput`, `BillDueInput`, `BillSplitInput`. `BillDetail.kind` is `bill`, `loan`, `card` or `promotion`. `linkTransaction` takes `{kind: "bill", billId, scheduledOn}` beside its old form. `Suggestion` gains `billId`. A month's bill gains `billId` and `transactionId`.
- `addBill` with `split` set lets a person with no accounts share a bill, so it needs no account.

- [ ] **Step 1:** Edit the contract and run `just gen`.
- [ ] **Step 2:** Write one `apitest` per operation: the success, 404 for a stranger, 403 for a viewer, 422 with its `field`, and 409 for each `ConflictError` named in Tasks 5 to 9.
- [ ] **Step 3:** Run `go test ./internal/api -run TestBill`. Expected: FAIL.
- [ ] **Step 4:** Write the handlers. They only translate. Exclude each new operation in `excluded.go` with the reason `Task 13 gives it a tool.`
- [ ] **Step 5:** Run `just check`. Expected: PASS.
- [ ] **Step 6:** Commit: `feat: add the bills API`

### Task 11: The Bills screens

Read `screen-design`, `ui-conventions` and `svelte-core-bestpractices` first. Section 9 has the sketches.

**Files:**
- Create: `web/src/lib/bills.ts`, `web/src/lib/bills.test.ts`, the three components and `bills/+page.svelte` from File Structure, `web/e2e/bills-screen.spec.ts`
- Modify: `web/src/routes/(app)/bills/[id]/+page.svelte` (now a bill), `add/+page.svelte`, `web/src/lib/components/{nav.ts,Sidebar,TabBar,TopBar}.svelte`, `web/src/lib/tagHelp.ts`

**Interfaces:**
- Consumes: the operations of Task 10
- Produces:

```ts
export type BillRow = { id: number; name: string; dueOn: string | null; expectedCents: number | null; paidFrom: string; split: string; status: BillStatus; overdueCount: number };
export function billRows(list: BillSummary[]): { current: BillRow[]; past: BillRow[] }; // overdue first, then by date, then name
export function leftToPayThisMonth(list: BillSummary[], today: string): number;
export function overdueTotal(list: BillSummary[]): number;
export function splitText(s: BillSplit): string; // "Household 50/50"
export function billForm(b: BillDetail | null, today: string, hasAccounts: boolean): BillFormState; // Split on at first when !hasAccounts
export function validateBill(f: BillFormState): Record<string, string>;
export function toBillInput(f: BillFormState): BillInput;
```

- The route is `/bills/{id}` with no `?group=` or `?month=`.
- The old one-entry form, `BillForm.svelte`, stays in use from Splits only until Task 12.

- [ ] **Step 1:** Write `bills.test.ts` for every function, with the rows of the section 9 sketch. `leftToPayThisMonth` on that sketch with today Dec 26, 2026 is Student loan plus Phone, $252.50.
- [ ] **Step 2:** Correct the sketch in section 9 of the design to $252.50: its $2,482.17 does not match its rows.
- [ ] **Step 3:** Run `just test-web`. Expected: FAIL. Implement `bills.ts`. Run it again. Expected: PASS.
- [ ] **Step 4:** Build the screens and navigation. On the phone, Bills takes the place of Splits in the tab bar, and `PageTabs` at the top of both screens switches between Bills and Splits. In the sidebar, Splits is a child of Bills.
- [ ] **Step 5:** Splitting a loan or promotion for the first time asks first, with the text `The group will see this payment's name, date and amount. It will not see the balance or the rate.`
- [ ] **Step 6:** Write e2e tests: add a private monthly bill and see it in the list; edit its amount, change one due date, stop it; turn on its auto-confirm once it is split; split it and see the entry in Splits; end the split and find the bill still there; a person with no accounts adds an already paid shared bill in one form; mark a due date Paid another way; This is a loan payment; the phone's tabs.
- [ ] **Step 7:** Run `just check`, then `just e2e`. Expected: PASS.
- [ ] **Step 8:** Look at both screens on a copy of the demo data, at 1920x1080 and 390x844, in dark and light. Fix what fails the questions at the end of `screen-design`.
- [ ] **Step 9:** Commit: `feat: add the Bills screens`

### Task 12: Every place that names a bill, and the old API goes

**Files:**
- Modify: `web/src/routes/(app)/{splits,suggestions,finance-day,overview,accounts/[id],groups/[id]/settings}/+page.svelte`, `web/src/lib/components/{SuggestionQuestion,TransactionList,MatchRow,LinkPicker,FinanceDayPanel,EntryForm,HistoryList,AttentionItem}.svelte`, `web/src/lib/{suggestions,historyText,attention,overview}.ts`, `api/openapi.yaml`, `internal/api/*`, `internal/splits/*`, e2e specs
- Delete: `RecurringEditor.svelte`, `RecurringPaidFrom.svelte`, `BillForm.svelte`, `web/src/lib/billForm.ts`, `internal/splits/recurring.go`, `internal/accounts/paidfrom.go` except `checkPaidFrom`, `internal/api/recurring.go`, and their tests once their cases exist elsewhere

- [ ] **Step 1:** Change the pages. A row in Splits opens its bill, or its transaction for a split transaction. The question's name links to `/bills/{billId}`. An account lists its upcoming bills, dimmed and tagged Expected. A transaction in no link offers Make a bill and Split this transaction; one that pays a bill offers Split this bill. An overdue bill's alert button opens the due date on the bill's page.
- [ ] **Step 2:** Add history texts for the bill actions in `historyText.ts`, with tests.
- [ ] **Step 3:** Remove these operations from the contract, with their handlers and tests: `createBill`, `updateBill`, `deleteBill`, `getBill`, `listRecurringBills`, `createRecurringBill`, `updateRecurringBill`, `stopRecurringBill`, `getRecurringPaidFrom`, `setRecurringPaidFrom`, `createBillFromTransaction`, and the old `bill` form of `linkTransaction`. `addExpected` takes deposits and entries with another account only.
- [ ] **Step 4:** Rename what is left: `splits.Bill` becomes `splits.Entry`.
- [ ] **Step 5:** Run `grep -rniE "recurring[ -]?bill|recurringBill" --include=*.go --include=*.ts --include=*.svelte --include=*.yaml internal cmd api web/src web/e2e web/demo`. Expected: only history record names that old rows still use, each with a comment that says so.
- [ ] **Step 6:** Run `just check`, then `just e2e`. Expected: PASS.
- [ ] **Step 7:** Commit: `feat!: replace recurring bills with bills`

### Task 13: AI tools

**Files:**
- Create: `internal/mcp/tools_bills.go`, `internal/mcp/tools_bills_test.go`
- Modify: `internal/mcp/{registry,excluded,tools_splits,tools_read,tools_budget,tools_accounts}.go`

**Interfaces:**
- Produces: `list_bills` (`listBills`), `get_bill` (`readBill`, `listBillHistory`), `save_bill` (`addBill`, `changeBill`, `stopBill`, `removeBill`, `changeBillDue`, `addBillFromTransaction`, `moveBillToAccount`), `save_split` (`splitBill`, `endBillSplit`, `setSplitPaidFrom`, `splitTransaction`, `unsplitTransaction`). `save_recurring_bill` and the paid-from part of `save_budget` go.

- [ ] **Step 1:** Write tests: amounts are text such as `"138.40"`; a person without Allow changes cannot call `save_bill` or `save_split`; `get_bill` on a split loan as a group member holds no balance or rate.
- [ ] **Step 2:** Remove the Task 10 exclusions and run `go test ./internal/mcp`. Expected: FAIL, including `TestEveryOperationHasAToolOrAReason`.
- [ ] **Step 3:** Implement and run `just check`. Expected: PASS.
- [ ] **Step 4:** Commit: `feat: give AI apps the bills tools`

### Task 14: Help, demo data and the design document

**Files:**
- Modify: `web/src/routes/(app)/help/{bills,expected,splitting,linking,finance-day,loans}/+page.svelte` and the same pages in `docs/user/src`, `docs/user/src/SUMMARY.md`, `web/demo/import.mjs`, `docs/design.md`, `CLAUDE.md`, `.claude/skills/{ui-conventions,money-rules,feature-end-to-end}/SKILL.md`
- Delete: `scripts/bills-check.*`, the bills design, this plan

- [ ] **Step 1:** Rewrite the help pages and the user guide together. `Recurring bills and expected amounts` becomes `Bills`. Cover: add a bill, Repeat, split and end a split, split a transaction, This is a loan payment, Paid another way, what a group sees.
- [ ] **Step 2:** Change the demo import to `/bills`. Add a loan payment split with Casey. The importer runs on a new database named `myfi_bills_demo`, never on `myfi_demo`.
- [ ] **Step 3:** Update `docs/design.md` as section 13 lists, and the terms table in `ui-conventions`. In the savings deposits design, change "expected expenses" to "bills".
- [ ] **Step 4:** Run the check script on `cf4ee7a` and `HEAD` for the last time and keep the differences for the pull request. Drop `myfi_bills_check` and `myfi_bills_demo`, then delete the scripts.
- [ ] **Step 5:** Delete the design and this plan, and remove bills from "Approved, not built" in `CLAUDE.md`.
- [ ] **Step 6:** Run `just check`, `just e2e` and `just site`. Expected: PASS.
- [ ] **Step 7:** Commit: `docs: describe bills`
