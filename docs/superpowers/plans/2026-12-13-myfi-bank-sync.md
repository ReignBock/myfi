# myFi Phase 2 (Accounts and Bank Sync) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship phase 2 of myFi: synced and manual accounts, finance days, amounts due with coverage, balance predictions with confirmation, linking transactions to bills and payments with suggestions and auto-confirm, and the screens for them.

**Architecture:** A new `internal/accounts` service owns accounts, transactions, sharing, details, predictions, links and suggestions, in the same style as `internal/splits` (actor-first methods, write and read transactions, `ErrNotFound` for anything the actor cannot see). Pure rules live in small packages with table and property tests: `internal/financeday` (which finance day a due date belongs to), `internal/money` (interest), `internal/match` (suggestion scoring). `internal/simplefin` is the only code that talks to SimpleFIN Bridge, and `internal/secret` the only code that encrypts. A sync scheduler in `internal/accounts` runs each connection daily, on request, and for history backfill, within one request ledger.

**Tech Stack:** as the first version (Go 1.27, pgx v5, goose, oapi-codegen strict server, `rapid`; SvelteKit, openapi-fetch, Vitest, Playwright). Go standard library `crypto/aes` and `crypto/cipher` for encryption. No new runtime dependencies.

**Spec:** `docs/superpowers/specs/2026-12-12-myfi-bank-sync-design.md`, building on `docs/superpowers/specs/2026-12-11-myfi-design.md`.

## Global Constraints

- Everything in the first plan's Global Constraints still holds (`docs/superpowers/plans/2026-12-11-myfi-bill-splitting.md`), including integer cents, no em-dashes or emoji, made-up test people (Jordan, Casey, Riley, Admin Avery), and the public-repository rule.
- "Synced data that anyone can change" is an anti-goal: a synced transaction's date, amount and description, and a synced balance, are never writable through any method or endpoint.
- "A prediction shown as a fact" is an anti-goal: every predicted value carries a `predicted` flag through the service, the API and the pages until confirmed.
- "One person's private account, or any transaction in it, visible to someone it was not shared with", with the one exception of transactions linked to shared bills (design section 6).
- Administrators see no account, transaction, balance or connection status.
- "Finance day" is the only name for that concept in code, API, copy and docs. Never "payday".
- SimpleFIN limits: at most 90 days per request; at most 24 requests per connection per rolling 24 hours; daily sync at a random minute; Sync now at most every 15 minutes and 10 times per day per connection; each window overlaps the last by 5 days.
- The SimpleFIN setup token and access URL are never logged, never returned by the API, never sent to the pages, and stored only encrypted.
- US dollars only: an account in another currency is listed with a note and left out of every total.

## Decisions this plan makes

These settle the design's builder's calls. Each is a Claude's call the owner may revisit.

- **P1 Rates and money:** interest rates are annual basis points (`2499` = 24.99%). All amounts are `money.Cents`. Transaction amounts keep SimpleFIN's sign: positive is money into the account. A card's or loan's balance is stored as SimpleFIN reports it (negative when owed) and shown as "owes" with a positive number.
- **P2 Interest estimate:** monthly interest is `round_half_up(owed × rateBP / 120000)` cents on the balance owed after the period's payment. Lenders differ; this is documented in `internal/money/doc.go` as an estimate. A 0% promotion accrues nothing before its end date.
- **P3 Encryption:** AES-256-GCM, random 12-byte nonce stored before the ciphertext, additional data `"simplefin:" + connection id`. The key is 32 bytes, base64, from `MYFI_ENCRYPTION_KEY` or `MYFI_ENCRYPTION_KEY_FILE`. The setting is optional: without it, manual accounts work and connecting SimpleFIN answers 409 "Bank sync is not set up on this server."
- **P4 Setup token:** decodes to a claim URL that must be `https`, or `http` only for `localhost`, `127.0.0.1` and `::1` (the same rule as `MYFI_PUBLIC_URL`). Claim and account requests time out after 30 seconds.
- **P5 Kind guess:** from the account name, case-insensitive: "card", "credit", "visa", "mastercard", "amex", "discover" give credit card; "loan", "mortgage", "auto" give loan; "saving" gives savings; otherwise a negative balance gives credit card and anything else checking. A new synced account has `kind_confirmed = false` and appears under Needs attention until the owner confirms or changes its kind.
- **P6 Request ledger:** every SimpleFIN request is a row in `simplefin_requests`. A request is allowed when the connection has fewer than 24 rows in the last 24 hours. Sync now is allowed when the last manual request was 15 or more minutes ago and there were fewer than 10 manual requests in the last 24 hours. Backfill uses at most 12 requests per rolling 24 hours, one per scheduler tick, newest window first, and stops when a window returns no transactions for every account or the bank's history ends (an `act.missingdata` error or an empty result two windows in a row).
- **P7 Scheduler:** one goroutine ticks every minute. Each connection has `sync_minute` (random 0 to 1439, set at connect) and runs its daily sync once per install-time-zone day at or after that minute. The window is from the last successful sync's end minus 5 days to now.
- **P8 Pending:** each sync deletes the connection's pending transactions inside the window and inserts the pending ones returned. Posted transactions are upserted by `(account_id, simplefin_id)`; an existing row's fields are overwritten by SimpleFIN's latest values.
- **P9 Balance history:** each sync stores the balance per account per install-time-zone day (`account_balances`, last write of the day wins). "Balance on a finance day" is the latest stored balance on or before that day. Manual accounts derive balances from their confirmed balance and entries.
- **P10 Suggestions:** scoring in `internal/match` (Task 11). A suggestion exists when exactly one target scores at or above the threshold; several targets above it give one suggestion per target, none auto-confirmed. Auto-confirm is offered after 3 confirmed suggestions in a row for the same target and person; a rejection resets the count.
- **P11 Permission keys:** `read:accounts`, `write:accounts`. Sync now and connecting need `write:accounts`.
- **P12 Fake SimpleFIN:** `internal/simplefintest` (a test server with scripted accounts, transactions, errors and a request counter) and `cmd/fake-simplefin` for `just dev` and e2e, on port `9997` (dev) and `9996` (e2e).
- **P13 Overdue handled:** "mark handled" stores `(account_id, due_date)` in `due_handled`; it applies to everyone who sees the account.

## Review Focus

1. **A partner's private transaction reaching a shared bill:** Casey turns on auto-confirm for the mortgage; Jordan's private checking pays it. Expected: Jordan's transaction is never suggested to Casey or linked by Casey's switch; it links only by Jordan's action or Jordan's switch. Test: Task 11 `TestAutoConfirmOnlyLinksActorsAccounts`, Task 10 `TestLinkNeedsEditOnSourceAccount`.
2. **The same transaction arriving twice:** overlapping windows return a posted transaction again, and a pending one returns as posted with a new ID. Expected: one row each, totals unchanged, no duplicate suggestion. Test: Task 7 `TestSyncOverlapIsIdempotent`, `TestPendingReplacedByPosted`.
3. **Hammering Sync now during backfill:** a new connection with three years of history, and the person pressing Sync now repeatedly. Expected: never more than 24 requests in 24 hours, the button refuses with the next allowed time, backfill resumes later. Test: Task 7 `TestRequestLedgerNeverExceeds24`.
4. **Finance day edges:** a due date on a finance day, a finance day of 31 in February, a due date in the first days of a month before the month's first finance day, no finance days set. Expected: the rules in design section 4. Test: Task 2 table cases.
5. **Removing an account whose transactions settled a month:** Jordan removes a checking account linked to bills in a settled month. Expected: the bills keep their snapshot rows and amounts; the settled month's figures are unchanged. Test: Task 10 `TestRemoveAccountKeepsBillSnapshots`.

## Branches

One pull request per milestone, pushed one at a time after the previous merges. Titles use `feat:` so each milestone releases.

| Milestone | Branch | Tasks |
|---|---|---|
| 1 Foundations | `accounts-foundations` | 1 to 4 |
| 2 Sync | `bank-sync` | 5 to 7 |
| 3 Money and links | `accounts-money` | 8 to 11 |
| 4 API | `accounts-api` | 12 |
| 5 Pages and release | `accounts-pages` | 13 to 17 |

## File Structure

```
internal/db/migrations/00002_accounts.sql    schema for phase 2
internal/financeday/                          FinanceDay rules (pure)
internal/money/interest.go                    interest estimate (pure)
internal/secret/                              AES-GCM box for stored credentials
internal/simplefin/                           Bridge client: claim, accounts, errors
internal/simplefintest/                       scripted fake Bridge for tests
cmd/fake-simplefin/                           fake Bridge for dev and e2e
internal/match/                               suggestion scoring (pure)
internal/accounts/                            service: connections, accounts, sharing, sync,
                                              details, due, predictions, links, suggestions, overview
internal/splits/                              bills gain links and a locked actual
internal/api/accounts*.go, api/openapi.yaml   endpoints
web/src/routes/(app)/overview, accounts, suggestions; profile and bills extended
web/src/lib/financeday.ts                      shared copy of the finance day rule for display
web/e2e/accounts.spec.ts, sync.spec.ts, links.spec.ts
```

---

## Milestone 1: Foundations

### Task 1: Schema

**Files:**
- Create: `internal/db/migrations/00002_accounts.sql`
- Modify: `internal/db/migrate_test.go` (expected version 2), `internal/db/constraints_test.go`

**Interfaces:**
- Produces tables (columns are the contract later tasks use):
  - `simplefin_connections(id, person_id, access_url_enc bytea, sync_minute int 0..1439, last_synced_at, synced_until timestamptz, backfilled_until date, disconnected_at, created_at)`
  - `simplefin_requests(id, connection_id, at, kind text in ('daily','manual','backfill','claim'), ok bool)`
  - `connection_errors(id, connection_id, account_id null, code, message, at, cleared_at)`
  - `accounts(id, owner_id, connection_id null, simplefin_id null, bank_name text, name text, display_name text null, kind text in ('checking','savings','card','loan','promotion'), kind_confirmed bool, currency text, manual bool, hidden bool, created_at, removed_at)` with `unique (connection_id, simplefin_id)` and `check (manual = (connection_id is null))`
  - `account_balances(account_id, day date, balance_cents, available_cents null, primary key (account_id, day))`
  - `transactions(id, account_id, simplefin_id null, posted_on date, amount_cents, description, pending bool, source text in ('synced','manual','expected'), created_by null, created_at)` with `unique (account_id, simplefin_id)`
  - `transaction_comments(id, transaction_id, person_id, body ≤500, at)`
  - `account_shares(account_id, person_id, rights text in ('view','edit'), primary key (account_id, person_id))`
  - `finance_days(person_id, day int 1..31, primary key (person_id, day))`
  - `account_details(account_id primary key, due_day int 1..31, rate_bp int, min_payment_cents null, min_payment_bp null, min_payment_floor_cents null, payment_cents null, term_months null, payoff_on date null, promo_end_on date null, post_promo_rate_bp null)`
  - `promotions(id, account_id, name, purchase_on, end_on, payment_cents, post_promo_rate_bp, created_at)`
  - `planned_payments(account_id, due_on date, amount_cents, primary key (account_id, due_on))`
  - `confirmed_balances(id, account_id, promotion_id null, on_day date, balance_cents, confirmed_by, at)`
  - `due_handled(account_id, due_on, by_person, at, primary key (account_id, due_on))`
  - `bill_links(id, bill_id, transaction_id null references transactions on delete set null, linked_by, automatic bool, snap_posted_on, snap_amount_cents, snap_description, snap_account_name, at)` with `unique (transaction_id)` among non-null
  - `payment_links(id, transaction_id unique, target_account_id, linked_by, automatic bool, at)`
  - `transfer_pairs(out_transaction_id unique, in_transaction_id unique, linked_by, automatic bool, at)`
  - `suggestions(id, transaction_id, person_id, target_kind text in ('bill','payment','transfer','expected'), target_id bigint, score int, state text in ('open','rejected'), at)`
  - `auto_confirm(person_id, target_kind text in ('recurring','account'), target_id, on bool, streak int, primary key (person_id, target_kind, target_id))`
  - `account_history(id, account_id, actor_id null, at, action, before jsonb, after jsonb)`
- A transaction is in at most one of `bill_links`, `payment_links` or `transfer_pairs` (enforced in the service, Task 10; the constraint test documents it).

- [ ] **Step 1:** Write `TestMigrateFromEmpty` expecting version 2 and the new tables; add constraint cases in `constraints_test.go`: synced account without connection rejected, manual account with connection rejected, `finance_days.day` 0 and 32 rejected, `account_shares.rights` 'owner' rejected, duplicate `(account_id, simplefin_id)` rejected.
- [ ] **Step 2:** `go test ./internal/db`. Expected: FAIL.
- [ ] **Step 3:** Write the migration (foreign keys `on delete restrict` except where named).
- [ ] **Step 4:** `go test -race ./internal/db`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(db): accounts, transactions, links, and sync tables`.

### Task 2: Finance days (`internal/financeday`)

**Files:**
- Create: `internal/financeday/financeday.go`, `internal/financeday/financeday_test.go`, `web/src/lib/financeday.ts`, `web/src/lib/financeday.test.ts`

**Interfaces:**
- Produces:
  ```go
  type Days []int // 1..31, sorted, unique
  func Parse(days []int) (Days, error)                   // error on empty is not an error: empty Days is valid
  func OnDate(day int, year int, month time.Month) time.Time // clamps 29..31 to the month's last day
  func For(due time.Time, d Days) (time.Time, bool)     // last finance day strictly before due; false when d is empty
  func Current(today time.Time, d Days) (time.Time, bool) // latest finance day on or before today
  ```
  `financeday.ts` exports `financeDayFor(due: string, days: number[]): string | null` with the same cases (display only; the server decides).

- [ ] **Step 1: Write the failing tests** `TestFor` (days 1 and 15): due Dec 10 gives Dec 1; due Dec 15 gives Dec 1; due Dec 16 gives Dec 15; due Dec 1 gives Nov 15; days `[31]`, due Mar 1 gives Feb 28 (Feb 29 in 2028); days `[30]`, due Feb 28 gives Jan 30; empty days gives false. `TestCurrent`: today Dec 12 with days 1 and 15 gives Dec 1; today Dec 15 gives Dec 15. `TestParse` rejects 0, 32, duplicates. Mirror the `For` table in `financeday.test.ts`.
- [ ] **Step 2:** `go test ./internal/financeday` and `cd web && npm exec --no -- vitest run src/lib/financeday.test.ts`. Expected: FAIL.
- [ ] **Step 3:** Implement. Dates are calendar dates at 00:00 UTC, like `internal/months`.
- [ ] **Step 4:** Run both. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(financeday): which finance day pays each due date`.

### Task 3: Interest estimate (`internal/money`)

**Files:**
- Create: `internal/money/interest.go`, `internal/money/interest_test.go`; Modify: `internal/money/doc.go`

**Interfaces:**
- Produces:
  ```go
  type RateBP int32 // annual, 2499 = 24.99%
  func MonthlyInterest(owed Cents, rate RateBP) (Cents, error) // owed >= 0; rate 0..10000
  func PredictBalance(lastConfirmed Cents, charges, payments Cents, rate RateBP, accrues bool) Cents
  ```
  `PredictBalance` returns `lastConfirmed + charges − payments + interest(owed after payments)` when `accrues`, else without interest; owed is never negative.

- [ ] **Step 1: Write the failing tests** `TestMonthlyInterest`: `{100000, 2499}` gives `2083` (1000 × 24.99% / 12 = 20.825, half up); `{0, 2499}` gives 0; `{100000, 0}` gives 0; rate 10001 and owed −1 give errors. `TestPredictBalance`: `{841200, 0, 33430, 600, true}` gives `811809` (807770 owed after payment, interest 4039 from 4038.85 half up); same with `accrues=false` gives `807770`; payment larger than balance gives 0. Property: result never negative; `accrues=false` never exceeds `accrues=true`.
- [ ] **Step 2:** `go test ./internal/money -run 'Interest|PredictBalance'`. Expected: FAIL.
- [ ] **Step 3:** Implement per P2 with integer math (`owed × rate` fits in int64 for owed ≤ `MaxBillCents`). Document the estimate in `doc.go`.
- [ ] **Step 4:** `go test -race ./internal/money`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(money): monthly interest estimate`.

### Task 4: Encryption key and box (`internal/secret`, `internal/config`)

**Files:**
- Create: `internal/secret/secret.go`, `internal/secret/secret_test.go`
- Modify: `internal/config/config.go`, `internal/config/config_test.go`, `docs/deploy.md` (settings table, a key generation command, outbound access to SimpleFIN Bridge)

**Interfaces:**
- Produces:
  ```go
  type Box struct{ /* unexported */ }
  func New(key []byte) (*Box, error)                         // exactly 32 bytes
  func (b *Box) Seal(plain []byte, aad string) []byte
  func (b *Box) Open(sealed []byte, aad string) ([]byte, error)
  // config.Config gains EncryptionKey []byte (nil when unset)
  ```

- [ ] **Step 1: Write the failing tests** `TestSealOpen` round trip; `TestOpenWrongAAD` and `TestOpenTampered` fail; `TestSealNonceDiffers` (two seals differ); `TestNewRejectsShortKey`. Config: `TestEncryptionKeyOptional`, `TestEncryptionKeyBase64` (32 bytes), `TestEncryptionKeyWrongLength` (error names the setting, never the value), `_FILE` form. `TestDeployDocListsEverySetting` then fails until the doc lists it.
- [ ] **Step 2:** `go test ./internal/secret ./internal/config`. Expected: FAIL.
- [ ] **Step 3:** Implement per P3. The doc gains `head -c 32 /dev/urandom | base64` and a line that losing the key means reconnecting every SimpleFIN connection.
- [ ] **Step 4:** `just test`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(config): encryption key for stored bank credentials`.

## Milestone 2: Sync

### Task 5: SimpleFIN client (`internal/simplefin`, `internal/simplefintest`)

**Files:**
- Create: `internal/simplefin/client.go`, `internal/simplefin/client_test.go`, `internal/simplefintest/server.go`, `cmd/fake-simplefin/main.go`

**Interfaces:**
- Produces:
  ```go
  type Client struct { HTTP *http.Client }               // 30 s timeout by default
  func (c *Client) Claim(ctx context.Context, setupToken string) (accessURL string, err error)
  type Query struct { Start, End time.Time; Pending, BalancesOnly bool; Accounts []string }
  func (c *Client) Accounts(ctx context.Context, accessURL string, q Query) (Set, error)
  type Set struct { Accounts []Account; Errors []Error; Connections []Connection }
  type Account struct { ID, ConnID, Name, Currency string; Balance money.Cents; Available *money.Cents; BalanceDate time.Time; Transactions []Transaction }
  type Transaction struct { ID string; Posted time.Time; Pending bool; Amount money.Cents; Description string }
  type Connection struct { ID, Name, OrgID string }
  type Error struct { Code, Message, ConnID, AccountID string }
  var ErrPaymentRequired, ErrAccessRevoked, ErrTokenUsed, ErrBadSetupToken error
  // simplefintest
  func NewServer(t testing.TB) *Server  // Server.SetupToken(), AddAccount, AddTransaction, AddError, Status(code), Requests() int
  ```

- [ ] **Step 1: Write the failing tests:** `TestClaim` (fake returns access URL; second claim gives `ErrTokenUsed` from 403); `TestClaimRejectsHTTPRemote` (`http://bank.example` token gives `ErrBadSetupToken`; `http://127.0.0.1:port` allowed); `TestAccountsParses` ("1234.56" gives 123456 cents, "-0.5" gives −50, "12.345" is an error); query params `version=2`, `start-date`, `end-date`, `pending=1`; 402 gives `ErrPaymentRequired`; 403 gives `ErrAccessRevoked`; `errlist` codes kept; `TestAccessURLNeverInErrors` (every returned error's text lacks the URL's user and password).
- [ ] **Step 2:** `go test ./internal/simplefin`. Expected: FAIL.
- [ ] **Step 3:** Implement. Parse decimal strings to cents exactly (no floats); more than 2 decimals is an error. Read both `errlist` and the deprecated `errors`. `cmd/fake-simplefin` serves `simplefintest` data from a JSON seed file given by `-seed`.
- [ ] **Step 4:** `go test -race ./internal/simplefin ./internal/simplefintest`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(simplefin): Bridge client and fake server`.

### Task 6: Accounts service: connections, accounts, sharing

**Files:**
- Create: `internal/accounts/service.go`, `connections.go`, `accounts.go`, `sharing.go`, `history.go`, and `_test.go` files beside them

**Interfaces:**
- Consumes: Tasks 1, 4, 5; `money.PersonID`; `splits.ValidationError`-style errors (define `accounts.ErrNotFound`, `*ValidationError`, `*ConflictError` with the same shapes, and map them in `internal/api/errors.go` in Task 12).
- Produces:
  ```go
  type Rights string // "owner", "edit", "view"
  type View string   // "ours", "mine"
  func NewService(db *pgxpool.Pool, box *secret.Box, sf *simplefin.Client, loc *time.Location, now func() time.Time) *Service
  func (s *Service) Connect(ctx, actor money.PersonID, setupToken string) (Connection, error)
  func (s *Service) Disconnect(ctx, actor, connID int64) error
  func (s *Service) ListAccounts(ctx, actor, v View) ([]Account, error)
  func (s *Service) GetAccount(ctx, actor, id int64) (Account, error) // Account.Rights is the actor's rights
  func (s *Service) CreateManual(ctx, actor, in ManualInput) (Account, error)
  func (s *Service) UpdateAccount(ctx, actor, id int64, in AccountUpdate) (Account, error) // display name, kind (owner), hidden (owner)
  func (s *Service) RemoveAccount(ctx, actor, id int64) error
  func (s *Service) Share(ctx, actor, id int64, person money.PersonID, r Rights) error // r "view"/"edit"; "" removes
  func (s *Service) Comment(ctx, actor, txID int64, body string) (Comment, error)
  ```
  Helpers every later task uses: `rightsOn(ctx, q, actor, accountID) (Rights, error)` returning `ErrNotFound` when the actor has none; `writeAccount(ctx, actor, id, need Rights, fn)` locking the account row.

- [ ] **Step 1: Write the failing tests:** `TestConnectStoresOnlyCiphertext` (the stored bytes never contain the access URL; `Connect` with no box gives `ConflictError` "Bank sync is not set up on this server."); `TestPrivateByDefault` (Casey gets `ErrNotFound` for Jordan's account); `TestOursAndMine` (Ours = own + shared with me; Mine = own); `TestViewCannotEdit`, `TestEditCannotShare`; `TestCommentWithViewRights`; `TestSyncedFieldsReadOnly` (no input type carries amount, date, description, or balance for synced data); `TestOtherCurrencyNotInTotals` placeholder asserted in Task 8; `TestAdminSeesNothing` (an admin principal has no person ID and every method gives `ErrNotFound`); `TestAccountHistoryRecordsEdits`.
- [ ] **Step 2:** `go test ./internal/accounts`. Expected: FAIL.
- [ ] **Step 3:** Implement. `Connect` claims the token, seals the access URL with AAD `"simplefin:<id>"` (insert the row first to get the ID, in one transaction), sets a random `sync_minute`, and runs no sync itself (the scheduler starts it within a minute). `RemoveAccount` is completed in Task 10 (links); here it marks `removed_at` and deletes transactions with no links.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): connections, accounts, and sharing`.

### Task 7: Sync engine

**Files:**
- Create: `internal/accounts/sync.go`, `internal/accounts/sync_test.go`
- Modify: `cmd/myfi/main.go` (construct the service; start `RunScheduler`)

**Interfaces:**
- Produces:
  ```go
  func (s *Service) SyncNow(ctx, actor money.PersonID, connID int64) (SyncResult, error) // ConflictError carries NextAllowed
  func (s *Service) RunScheduler(ctx context.Context, tick time.Duration)
  func (s *Service) syncOnce(ctx context.Context, connID int64, kind string) error // daily, manual, backfill
  type SyncResult struct { NextAllowed time.Time; Added, Updated int }
  func (s *Service) NeedsAttention(ctx, actor) ([]Attention, error) // errors, unconfirmed kinds, disconnected
  ```

- [ ] **Step 1: Write the failing tests** with `simplefintest` and a fake clock: `TestDailySyncAtSyncMinute`; `TestSyncOverlapIsIdempotent` (two syncs over overlapping windows give one row per transaction); `TestPendingReplacedByPosted` (pending "abc" then posted "xyz" with the same amount: one posted row, no pending); `TestSyncNowLimits` (second call within 15 minutes refused with `NextAllowed`; the 11th in a day refused); `TestRequestLedgerNeverExceeds24` (backfill of 3 years plus 10 manual plus daily over 3 simulated days never has more than 24 rows in any 24 hours, and backfill completes); `TestBackfillNewestFirst`; `TestErrorsShownAndCleared` (`con.auth` appears in `NeedsAttention`, clears after a clean sync); `TestPaymentRequiredAndRevoked` (402 and 403 recorded with plain messages); `TestNewAccountNeedsKindConfirm` (kind guessed per P5); `TestDisconnectedStopsSyncing`; `TestAccessRemovedStopsSyncing` (an administrator removes the owner's access: accounts stay visible to people they were shared with, no more syncs); `TestLogsNeverContainAccessURL` (capture slog output through a full sync with an error).
- [ ] **Step 2:** `go test ./internal/accounts -run Sync`. Expected: FAIL.
- [ ] **Step 3:** Implement per P6 to P9. Each connection's sync holds a PostgreSQL advisory lock on its ID so two servers never sync it at once.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): daily sync, sync now, and history backfill`.

## Milestone 3: Money and links

### Task 8: Details, amounts due, coverage, and the overview

**Files:**
- Create: `internal/accounts/details.go`, `due.go`, `overview.go`, `financedays.go`, and tests

**Interfaces:**
- Produces:
  ```go
  func (s *Service) SetFinanceDays(ctx, actor, days []int) error
  func (s *Service) FinanceDays(ctx, actor) ([]int, error)
  func (s *Service) SetDetails(ctx, actor, accountID int64, in Details) error          // edit rights
  func (s *Service) AddPromotion(ctx, actor, accountID int64, in PromotionInput) (Promotion, error)
  func (s *Service) SetPlannedPayment(ctx, actor, accountID int64, dueOn time.Time, amount *money.Cents) error // nil removes
  func (s *Service) MarkHandled(ctx, actor, accountID int64, dueOn time.Time) error
  type Due struct { AccountID int64; DueOn, FinanceDay time.Time; HasFinanceDay bool; Amount, Paid money.Cents; Covered, Overdue, Predicted bool }
  func (s *Service) DueFor(ctx, actor, accountID int64) ([]Due, error)
  type Overview struct { Cash money.Cents; Due []Due; LeftAfter money.Cents; Accounts []Account; Attention []Attention; FinanceDaysSet bool }
  func (s *Service) Overview(ctx, actor, v View) (Overview, error)
  ```

- [ ] **Step 1: Write the failing tests** (design section 5 examples as cases): `TestCardDueIsBalanceOnFinanceDay` (balance $500 on Dec 1, due Dec 10, $100 charge Dec 6: amount 50000); `TestCoveredBySumOfPayments` (a $500 payment on Dec 5 covers it); `TestPlannedPaymentReplacesBalance`; `TestCardWithPromotion` (balance outside promotions plus each promotion's payment); `TestLoanDueIsPaymentAmount`; `TestOverdueCarriesForward` and `TestMarkHandledClearsOverdue`; `TestDueOnFinanceDayBelongsToPrevious`; `TestOverviewCurrentFinanceDay` (today Dec 12, days 1 and 15: lists items belonging to Dec 1 plus overdue, covered ones marked); `TestLeftAfterSubtractsUncovered`; `TestViewerFinanceDaysOnSharedCard` (Jordan and Casey see different finance days for the same card); `TestNoFinanceDaysListsByDueDate`; `TestOtherCurrencyNotInTotals`; `TestHiddenAccountNotInTotals` (hidden by its owner: left out of lists and totals for everyone); `TestCashCountsCheckingAndSavingsOnly`.
- [ ] **Step 2:** `go test ./internal/accounts -run 'Due|Overview|Finance|Promotion|Planned'`. Expected: FAIL.
- [ ] **Step 3:** Implement on `financeday` and P9 balance history. Paid counts payment links (Task 10) dated on or after the finance day; until Task 10 lands, tests insert `payment_links` rows directly.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): finance days, amounts due, and the overview`.

### Task 9: Manual accounts and predictions

**Files:**
- Create: `internal/accounts/manual.go`, `predict.go`, `expected.go`, and tests

**Interfaces:**
- Produces:
  ```go
  func (s *Service) AddEntry(ctx, actor, accountID int64, in EntryInput) (Transaction, error)     // manual accounts only; edit rights
  func (s *Service) UpdateEntry / DeleteEntry(ctx, actor, txID int64, ...)                      // manual and expected only
  func (s *Service) AddExpected(ctx, actor, accountID int64, in EntryInput) (Transaction, error) // any account; edit rights
  type Prediction struct { AccountID int64; PromotionID *int64; OnDay time.Time; Balance money.Cents; LastConfirmed money.Cents; LastConfirmedOn time.Time }
  func (s *Service) Predictions(ctx, actor, accountID int64) ([]Prediction, error)
  func (s *Service) Confirm(ctx, actor, accountID int64, promotionID *int64, onDay time.Time, balance money.Cents) error // Adjust is Confirm with the person's value
  ```

- [ ] **Step 1: Write the failing tests:** `TestPredictionAfterDueDate` (manual loan $8,412.00 confirmed Nov 1, payment $334.30 linked, rate 6.00%: predicted value per Task 3); `TestPromotionNoInterestBeforeEnd`; `TestPromotionInsideCardPredicted`; `TestConfirmMakesConfirmed` and `TestAdjustUsesPersonsValue`; `TestUnconfirmedNeverUsedAsConfirmed` (a second prediction builds on the last confirmed value, not the last prediction); `TestManualCheckingHasNoPrediction`; `TestEntriesRejectedOnSyncedAccount`; `TestExpectedChangesNoTotals`; `TestViewRightsCannotConfirm`.
- [ ] **Step 2:** `go test ./internal/accounts -run 'Predict|Confirm|Entry|Expected'`. Expected: FAIL.
- [ ] **Step 3:** Implement. A prediction exists for each due date after the last confirmed balance, up to today; `Overview` and `DueFor` mark values from predictions `Predicted: true`.
- [ ] **Step 4:** `go test -race ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): manual accounts and confirmed predictions`.

### Task 10: Linking transactions

**Files:**
- Create: `internal/accounts/links.go`, `links_test.go`
- Modify: `internal/splits/bills.go` (actual locked while linked; links listed on a bill), `internal/splits/bills_test.go`

**Interfaces:**
- Consumes: `splits.Service` for bill rules (settled months, membership, payer).
- Produces:
  ```go
  func (s *Service) LinkToBill(ctx, actor, txID, groupID, billID int64) error
  func (s *Service) CreateBillFrom(ctx, actor, txID, groupID int64, in splits.BillInput) (splits.Bill, error) // Actual comes from the transaction
  func (s *Service) LinkPayment(ctx, actor, txID, targetAccountID int64) error
  func (s *Service) LinkTransfer(ctx, actor, outTxID, inTxID int64) error
  func (s *Service) Unlink(ctx, actor, txID int64) error
  // splits
  type BillLink struct { PostedOn time.Time; Amount money.Cents; Description, AccountName string; Automatic bool; TransactionID *int64 }
  func (s *Service) BillLinks(ctx, actor, groupID, billID int64) ([]BillLink, error)
  func (s *Service) SetLinkedActual(ctx context.Context, tx pgx.Tx, groupID, billID int64) error // actual = sum of links; nil when none
  ```

- [ ] **Step 1: Write the failing tests:** `TestLinkNeedsEditOnSourceAccount`; `TestLinkToBillNeedsGroupMembership`; `TestLinkSetsActualAndSplit` (settlement uses the linked amount); `TestTwoLinksSumActual`; `TestLinksFromOneOwnerOnly`; `TestActualLockedWhileLinked` (`UpdateBill` with a different actual gives `ConflictError`); `TestUnlinkRestoresManualEntry`; `TestNoLinkInSettledMonth`; `TestPendingCannotLink`; `TestTransactionLinksOnce` (already linked gives `ConflictError`); `TestGroupSeesLinkedTransactionOnly` (Casey sees the linked transaction and account name, and `ErrNotFound` for the account); `TestPaymentNeedsEditOnBoth`; `TestTransferNotCountedTwice` (cash and due totals unchanged by a linked pair); `TestCreateBillFromTransaction`; `TestRemoveAccountKeepsBillSnapshots` (settled month figures unchanged, snapshot keeps the account's name).
- [ ] **Step 2:** `go test ./internal/accounts ./internal/splits -run 'Link|Snapshot|Locked|Transfer|CreateBillFrom'`. Expected: FAIL.
- [ ] **Step 3:** Implement. Writes that touch a bill take the group lock (`splits` write helper) and then the account lock, always in that order. Snapshots are written at link time and refreshed with the account's name at removal.
- [ ] **Step 4:** `just test`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): link transactions to bills, payments, and transfers`.

### Task 11: Suggestions and auto-confirm (`internal/match`)

**Files:**
- Create: `internal/match/match.go`, `match_test.go`, `internal/accounts/suggest.go`, `suggest_test.go`

**Interfaces:**
- Produces:
  ```go
  // match (pure)
  type Candidate struct { Kind string; ID int64; Name string; Expected money.Cents; Low, High money.Cents; On time.Time; PastDescriptions []string }
  type Txn struct { Amount money.Cents; On time.Time; Description string }
  func Score(t Txn, c Candidate) int // 0..100
  const Threshold = 60
  // accounts
  func (s *Service) Suggestions(ctx, actor) ([]Suggestion, error)
  func (s *Service) Accept(ctx, actor, suggestionID int64) error
  func (s *Service) Reject(ctx, actor, suggestionID int64) error
  func (s *Service) SetAutoConfirm(ctx, actor, targetKind string, targetID int64, on bool) error // ConflictError until streak >= 3
  func (s *Service) suggestAfterSync(ctx context.Context, connID int64) error
  ```
  Score: amount within the candidate's range gives 40 (exact expected amount 50); date within 7 days of `On` gives 20 (same day 30); a description word (3+ letters, case-insensitive) shared with the name or an exact match with a past linked description gives 20 (past match 30). Recurring bills: range is ±20% of expected. Payments: range is 1 cent to the amount due; transfers: exact opposite amount within 3 days.

- [ ] **Step 1: Write the failing tests:** `TestScoreTable` (exact amount, same day, past description gives 100; amount outside range gives at most 60 and is not auto-linked); `TestSuggestionOnlyForEditors` (Casey with view rights on Jordan's checking sees no suggestion); `TestAutoConfirmOnlyLinksActorsAccounts` (Casey's switch on the mortgage never links Jordan's transaction); `TestAutoConfirmOfferedAfterThree` and `TestRejectResetsStreak`; `TestAutoLinksMarkedAutomaticAndUndoable` (undo returns it to suggestions); `TestTwoCandidatesNeverAuto`; `TestExpectedMatchRemovesExpected`; `TestNoSuggestionForPending`.
- [ ] **Step 2:** `go test ./internal/match ./internal/accounts -run 'Score|Suggest|Auto'`. Expected: FAIL.
- [ ] **Step 3:** Implement; `suggestAfterSync` runs at the end of each successful sync.
- [ ] **Step 4:** `go test -race ./internal/match ./internal/accounts`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(accounts): link suggestions and auto-confirm`.

## Milestone 4: API

### Task 12: Accounts API

**Files:**
- Modify: `api/openapi.yaml`, `internal/api/server.go` (Server gains `Accounts *accounts.Service`), `internal/api/errors.go`, `internal/api/policy_test.go`
- Create: `internal/api/accounts.go`, `sync.go`, `links.go`, `overview.go`, and tests; regenerate `internal/api/gen` and `web/src/lib/api/schema.d.ts`

**Interfaces:**
- Produces operations, tag `accounts`, security `cookie` or bearer with `read:accounts` (GET) / `write:accounts` (others):
  `GET /overview?view=ours|mine`, `GET /accounts?view=`, `POST /accounts` (manual), `GET|PATCH|DELETE /accounts/{id}`, `PUT /accounts/{id}/shares/{personId}`, `PUT /accounts/{id}/details`, `POST /accounts/{id}/promotions`, `PUT /accounts/{id}/planned-payments/{dueOn}`, `POST /accounts/{id}/handled/{dueOn}`, `GET /accounts/{id}/transactions?cursor=`, `POST /accounts/{id}/entries`, `PATCH|DELETE /entries/{id}`, `POST /accounts/{id}/expected`, `GET /accounts/{id}/predictions`, `POST /accounts/{id}/confirmations`, `POST /transactions/{id}/comments`, `POST /transactions/{id}/links` (body: bill, payment or transfer target), `DELETE /transactions/{id}/links`, `POST /transactions/{id}/bills` (create bill from it), `GET /suggestions`, `POST /suggestions/{id}/accept|reject`, `PUT /auto-confirm/{kind}/{id}`, `GET|PUT /me/finance-days`, `GET /connections`, `POST /connections` (setup token), `DELETE /connections/{id}`, `POST /connections/{id}/sync`, `GET /attention`; `GET /groups/{g}/bills/{b}` gains `links`.
  Every amount is `integer` cents; every predicted value has a sibling `predicted: boolean`. No schema has an access URL or setup token in a response.

- [ ] **Step 1: Write the failing tests:** `TestAccountsPolicies` (every new operation has the right key; read-only token cannot write); `TestAdminGets403OnAccounts`; `TestPrivateAccountIs404`; `TestNoSecretInAnyResponse` (walk every response schema: no field named like `access`, `token`, `url` from a connection); `TestSyncNowConflictHasNextAllowed` (409 body includes `nextAllowed`); handler tests per operation following `bills_test.go`.
- [ ] **Step 2:** `go test ./internal/api`. Expected: FAIL.
- [ ] **Step 3:** Edit the OpenAPI file, `just gen`, implement handlers (translate only), wire in `cmd/myfi/main.go`. Update `docs/deploy.md` OIDC steps with the two new permission keys.
- [ ] **Step 4:** `just check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(api): accounts, sync, links, and overview endpoints`.

## Milestone 5: Pages and release

### Task 13: Profile: finance days and bank connection

**Files:**
- Modify: `web/src/routes/(app)/profile/+page.svelte` (and its load); Create: `web/src/lib/components/FinanceDays.svelte`, `ConnectBank.svelte`, Vitest beside them; `web/e2e/sync.spec.ts`; `scripts/e2e-server.sh` (start `cmd/fake-simplefin` on 9996 with `web/e2e/simplefin-seed.json`)

- [ ] **Step 1: Write the failing e2e** `connect a bank and sync now`: Jordan pastes the fake setup token, sees "Connected", presses Sync now, sees the next allowed time and the button disabled; `finance days save`: picks 1 and 15, reload keeps them. Vitest: finance days picker rejects duplicates and allows 29 to 31 with the "last day in shorter months" note.
- [ ] **Step 2:** `just e2e` (sync spec). Expected: FAIL.
- [ ] **Step 3:** Implement. The setup token field is a password-type input cleared after submit.
- [ ] **Step 4:** `just e2e` and `just test-web`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(web): finance days and bank connection in profile`.

### Task 14: Overview screen

**Files:**
- Create: `web/src/routes/(app)/overview/+page.svelte`, `+page.ts`; Modify: navigation (Sidebar, tab bar), `web/e2e/accounts.spec.ts`

- [ ] **Step 1: Write the failing e2e** `overview totals`: seeded checking 410255 and 131763, savings 100000, card owing 128410 due on the 18th: Cash `$6,420.18`, the card listed under the current finance day with its due date, Left after equals cash minus uncovered; Ours versus Mine changes the list; a predicted value shows "Predicted"; a `con.auth` error shows under Needs attention; `overview offline` (after one load, going offline shows the cached overview marked as possibly out of date, and Sync now is disabled). On phone and desktop, dark and light (the four projects).
- [ ] **Step 2:** `just e2e`. Expected: FAIL.
- [ ] **Step 3:** Implement with existing components and skeletons. Amounts by `formatCents`. Overview becomes the landing screen after sign-in for people with any account, else Splits stays (decided in the page load).
- [ ] **Step 4:** `just e2e`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(web): overview of cash and amounts due`.

### Task 15: Account screen

**Files:**
- Create: `web/src/routes/(app)/accounts/[id]/+page.svelte`, `+page.ts`, `web/src/lib/components/TransactionList.svelte`, `PredictionCard.svelte`, `DetailsForm.svelte`, `ShareForm.svelte`; e2e in `accounts.spec.ts`

- [ ] **Step 1: Write the failing e2e:** `card due opens to its transactions` (charges since the last payment listed); `confirm and adjust a prediction` (manual loan); `share with view then edit` (Casey can comment with view, cannot edit details; with edit can); `synced transaction has no edit control`; `add a manual account and an entry`.
- [ ] **Step 2:** `just e2e`. Expected: FAIL.
- [ ] **Step 3:** Implement. Pending rows show "Pending"; expected rows show "Expected".
- [ ] **Step 4:** `just e2e`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(web): account screen`.

### Task 16: Suggestions, links, and bill transactions

**Files:**
- Create: `web/src/routes/(app)/suggestions/+page.svelte`, `web/src/lib/components/LinkPicker.svelte`; Modify: the bill edit screen (`web/src/routes/(app)/bills/...`) to show its transactions section and the locked actual; `web/e2e/links.spec.ts`

- [ ] **Step 1: Write the failing e2e:** `accept a bill suggestion` (Jordan accepts the electric suggestion; the bill shows the transaction with account name; Casey sees it on the bill and cannot open the account); `auto-confirm offered after three`; `undo an automatic link`; `link a card payment` (coverage shows covered); `create a bill from a transaction`.
- [ ] **Step 2:** `just e2e`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `just e2e`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(web): suggestions and linked transactions`.

### Task 17: Help, docs, and design updates

**Files:**
- Create: help pages under `web/src/routes/(app)/help/` for connecting a bank, manual accounts and predictions, finance days, linking and auto-confirm, sharing
- Modify: `web/e2e/help.spec.ts`, `docs/deploy.md` (if not complete), `README.md` (one line on bank sync and the encryption key), `CLAUDE.md` (status, package map entries for the new packages, commands for `fake-simplefin`), `docs/superpowers/specs/2026-12-11-myfi-design.md` (section 3 goal and section 8 phase list per the phase 2 design section 12, with a pointer to it), `.claude/skills/money-rules/SKILL.md` (interest estimate and finance day rule)

- [ ] **Step 1:** Extend `help.spec.ts`: each new help page opens from the help index and has a title. Expected: FAIL.
- [ ] **Step 2:** Write the pages (short sentences, instructions, no em-dashes, no emoji) and the doc updates.
- [ ] **Step 3:** `just check` and `just e2e`. Expected: PASS.
- [ ] **Step 4:** Commit: `docs: bank sync help, deployment, and design updates`.
