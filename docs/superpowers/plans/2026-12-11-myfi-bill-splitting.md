# myFi First Version (Bill Splitting) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship phase 1 of myFi: bill splitting with month-end settlement, OIDC sign-in, admin basics, the documented API, help pages, an installable phone-first web app, and the full engineering setup, released as a container image.

**Architecture:** One Go binary serves the JSON API (`/api/v1`), the sign-in routes (`/auth`), health endpoints, and the built Svelte pages embedded with `go:embed`. The OpenAPI file is the contract: Go server types and the pages' API client are generated from it. All money math lives in two pure Go packages (`internal/money`, `internal/months`) with table and property tests; the `splits` service applies it to PostgreSQL data.

**Tech Stack:** Go 1.27 (stdlib `net/http` routing, `log/slog`), pgx v5, goose v3 (library, embedded migrations), coreos/go-oidc v3 with `golang.org/x/oauth2`, oapi-codegen v2 (strict server), `pgregory.net/rapid` (tests only); SvelteKit with `adapter-static` and TypeScript, `openapi-typescript` and `openapi-fetch`, Vitest, Playwright; PostgreSQL 17; Nix flake with direnv; `just`; GitHub Actions, semantic-release, ghcr.io.

**Spec:** `docs/superpowers/specs/2026-12-11-myfi-design.md`, with the approved mockup `docs/superpowers/specs/2026-12-11-myfi-visual-direction.html`.

## Global Constraints

- Go module `github.com/ReignBock/myfi`. Image `ghcr.io/reignbock/myfi`. MIT license.
- "Amounts are stored and computed as integer cents. No floating point anywhere money is handled, including the pages."
- Percentages are stored as basis points (`10000` = 100%). Every set of portions adds up to exactly `10000`.
- "No currencies other than US dollars." "The app never recommends financial decisions."
- "No logins, passwords, or API tokens of the app's own. All sign-in is OIDC."
- "An administrator account has no finances at all": it is never a person, and cannot read financial data through the pages or the API.
- "Every screen uses the same documented HTTP API. No hidden endpoints." The OpenAPI file is the contract; CI fails if generated code drifts.
- A split group has 2 to 4 people for splitting; the code enforces a maximum of 4 members.
- Colors: only the design's palette (section 7), with the dark accent adjusted for contrast (decision D9). No gradients, glows, hover lifts, or decorative motion. One radius (8 px), 8-point spacing, system font stack, type scale 12/14/16/20/24 px.
- "Every button and link works. Nothing is shown for features that don't exist yet." No emoji anywhere. Copy follows the AI Marker rules: no em-dashes, no filler.
- Phone layout is designed and tested first. Every async action shows a loading state; data-heavy areas show skeletons.
- The repository is public: no hostnames, internal URLs, GitLab projects, real names, or real financial data. Test people are Jordan, Casey, Riley, and Admin Avery, all made up.
- All development tools come from `flake.nix` (loaded by direnv), except shell, coreutils, and git. npm and Go module dependencies are project dependencies, not tools.
- Container: minimal, non-root, `linux/amd64`, all settings from `MYFI_*` environment variables, each also readable from `MYFI_*_FILE`.
- GitHub Action and base image versions named here were current majors when written. Use each one's latest major at implementation time; Dependabot keeps them current after that.

## Decisions this plan makes

These settle the spec's "builder's call" items. Each is a Claude's call the owner may revisit.

- **D1 Pages:** SvelteKit with `adapter-static` (SPA mode, `ssr = false`, fallback `index.html`). Go embeds `web/build` and serves it: one image.
- **D2 Leftover cents:** each portion gets `floor(amount × bp / 10000)`. The leftover cents go one each to portions ordered by largest discarded remainder (`amount × bp mod 10000`), ties to the lower person ID.
- **D3 Fewest transfers:** among people with a non-zero balance (ordered by person ID), enumerate all set partitions in restricted-growth-string order and take the first one with the most blocks whose balances each sum to zero. Inside each block, the largest debtor pays the largest creditor (ties to lower person ID) until the block is zero. This gives `n − blocks` transfers, the true minimum.
- **D4 Month assignment:** a bill goes to the first unsettled month on or after the month of its date. Settling moves overdue expected bills to the first unsettled month after the settled one.
- **D5 Schedules:** recurring bills are monthly on day 1 to 31; a day past the month's end falls on its last day. Expected bills exist for every period from the start month through the current month (install time zone). A job creates them at start, hourly, and after any recurring bill change. Changing a recurring bill's expected amount affects periods not yet created.
- **D6 Sessions:** server-side, in PostgreSQL. Cookie `__Host-myfi_session` (HttpOnly, Secure, SameSite=Lax) holds 32 random bytes; the table stores their SHA-256. Idle expiry 30 days, absolute 90 days. Unsafe methods with a cookie session require an `Origin` header equal to `MYFI_PUBLIC_URL`'s origin.
- **D7 Permission keys:** `read:splits`, `write:splits`. Admin endpoints accept only an admin cookie session, never a bearer token.
- **D8 Migrations:** goose with embedded SQL, applied on start under goose's PostgreSQL session lock. Forward-only.
- **D9 Dark accent:** `#6366f1` fails WCAG AA on the dark card surface (3.29:1) and under white text (4.47:1). The dark theme uses `#818cf8` (4.92:1 on `#1f2937`, 5.95:1 on `#111827`) and button text `#111827` on it. Light theme colors pass unchanged.
- **D10 Tooling:** `just` for commands; npm for the pages; Redocly CLI for OpenAPI lint and docs; `npm audit --audit-level=high` as the page dependency check; semantic-release with Conventional Commits (squash merges, PR titles checked); API docs on GitHub Pages; the flake lock updated weekly by a scheduled workflow.
- **D11 Details:** bills have a positive amount (1 cent to $999,999,999.99). Bills are soft-deleted so a deleted expected bill is never recreated. Bill types are archived, not deleted. Changing a bill's type without giving portions copies the new type's portions. Editing a bill's date reassigns its month by D4. A new member gets 0% in every bill type. A member can be removed only when they have 0% in every active bill type, no share or payment in bills of unsettled months, and are not the usual payer of an active recurring bill. Admins can restore access they removed. The theme override is stored on the device. Whole-dollar amounts display without `.00` (as in the mockup); others show cents.

## Review Focus

1. **Settling while someone edits:** Jordan opens the settle card, Casey adds a bill, Jordan taps "Mark settled". Expected: 409, nothing recorded, the screen reloads the new figures. Test: Task 17 `TestSettleRejectsStaleVersion`.
2. **Bills dated in a settled month:** a bill dated October after October is settled, or an edit moving a bill's date into October. Expected: the bill lands in the first unsettled month on or after October, never in a settled month. Test: Task 14 `TestCreateBillInSettledMonthGoesToNextUnsettled`, `TestEditDateIntoSettledMonth`.
3. **Amounts typed on a phone:** `$1,234.5`, `1234.`, ` 12 `, `.5`, `-3`, `1.234`, `1e3`, empty. Expected: exact cents or a clear message, never a float. Test: Task 21 `parseDollars` cases.
4. **Shared phone after sign out:** Jordan signs out while offline data is cached, Casey signs in on the same phone. Expected: Casey never sees Jordan's cached data. Test: Task 29 e2e `sign out clears offline data`.
5. **Reading another group by ID:** Riley (not in "House") requests House's month, bills, or history by ID, or a read-only token tries a write. Expected: 404 for the group (its existence is not revealed), 403 for the missing scope. Tests: Task 12 `TestNonMemberGets404` and `TestReadScopeCannotWrite`.

## Branches

Work lands one pull request per milestone, pushed one at a time; the next branch is pushed only after the previous one merges.

| Milestone | Branch | Tasks |
|---|---|---|
| 1 Foundation | `foundation` | 1 to 7 |
| 2 Sign-in and API | `sign-in-and-api` | 8 to 11 |
| 3 Splits API | `splits-api` | 12 to 19 |
| 4 Pages | `pages` | 20 to 29 |
| 5 Release | `release` | 30 to 33 |

## File Structure

```
flake.nix, flake.lock, .envrc, justfile, .golangci.yml, LICENSE
cmd/myfi/main.go                 server entry: config, migrate, jobs, serve
cmd/fake-oidc/main.go            dev and e2e OIDC provider (never in the image)
internal/version/version.go      Version string set by -ldflags
internal/config/                 env and *_FILE loading, validation
internal/money/                  Cents, BasisPoints, Split, Balances, FewestTransfers (pure)
internal/months/                 Month, Assign, DueDate, Overdue (pure)
internal/db/                     Open, Migrate, migrations/*.sql
internal/testdb/                 fresh database per test from a migrated template
internal/httpserver/             router, logging, trusted proxies, security headers, health, static pages
internal/auth/                   Principal, OIDC sign-in, sessions, bearer tokens, middleware
internal/oidctest/               fake OIDC provider used by tests and cmd/fake-oidc
internal/splits/                 groups, bill types, bills, recurring, months, settle, history
internal/admin/                  people, relink, access, health, admin log
internal/api/                    gen/ (generated), server.go (strict handlers), errors.go, apitest/
api/openapi.yaml, api/oapi-codegen.yaml
web/                             SvelteKit app; web/embed.go (package web) embeds web/build
web/src/lib/api/                 schema.d.ts (generated), client.ts
web/src/lib/money.ts, theme.ts, tokens.ts, months.ts
web/src/routes/                  screens; web/src/service-worker.ts
web/e2e/                         Playwright specs
scripts/                         pg.sh, e2e-server.sh, check-playwright.sh
Dockerfile, .github/workflows/, .github/dependabot.yml, .releaserc.json
.claude/skills/                  project skills (Task 32)
```

## Commands (defined by Task 1, extended later)

| Command | Does |
|---|---|
| `just db` | start the local PostgreSQL in `.direnv/postgres` (idempotent) |
| `just gen` | regenerate `internal/api/gen` and `web/src/lib/api/schema.d.ts` |
| `just lint` | gofmt check, golangci-lint, Redocly lint, Prettier, ESLint, svelte-check |
| `just test` | `go test -race ./...` against the local PostgreSQL |
| `just test-web` | Vitest |
| `just e2e` | Playwright, all four projects |
| `just audit` | govulncheck, `npm audit --audit-level=high` |
| `just check` | gen drift check, lint, test, test-web, audit (the CI `check` job) |
| `just dev` | PostgreSQL, fake OIDC on `:9999`, Go server on `:8080`, Vite dev server on `:5173` |

Single tests: `go test -race ./internal/money -run 'TestSplit/odd_cent'`; `npm --prefix web exec vitest run src/lib/money.test.ts -t parseDollars`; `npm --prefix web exec playwright test e2e/splits.spec.ts --project=phone-dark`.

---

## Milestone 1: Foundation

### Task 1: Flake, tooling, and CI skeleton

**Files:**
- Create: `flake.nix`, `flake.lock`, `.envrc`, `justfile`, `.golangci.yml`, `go.mod`, `LICENSE`, `internal/version/version.go`, `internal/version/version_test.go`, `scripts/pg.sh`, `.github/workflows/ci.yml`
- Modify: `.gitignore` (add `web/node_modules/`, `web/build/`, `web/.svelte-kit/`, `web/test-results/`, `web/playwright-report/`)

**Interfaces:**
- Produces: `version.Version string` (default `"dev"`); `just` recipes `db`, `lint`, `test`, and `check` (`check` runs `lint` and `test` for now). Later tasks add the other recipes from the Commands table and extend `check` as their tools arrive; no recipe exists before its tool does. Env from the dev shell: `PGHOST=$PWD/.direnv/postgres`, `PGDATABASE=postgres`, `MYFI_TEST_DATABASE_URL=postgres:///postgres?host=$PWD/.direnv/postgres`, `PLAYWRIGHT_BROWSERS_PATH`, `PLAYWRIGHT_NIX_VERSION`, `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1`.

- [ ] **Step 1:** Write `flake.nix` on `nixos-unstable` with one `devShells.default` (x86_64-linux) holding: `go`, `gopls`, `golangci-lint`, `govulncheck`, `oapi-codegen`, `goose`, `nodejs_24`, `postgresql_17`, `playwright-driver.browsers`, `trivy`, `just`, `resvg`. The shellHook exports the env listed above (`PLAYWRIGHT_NIX_VERSION=${pkgs.playwright-driver.version}`). `.envrc` is `use flake`. Commit `flake.lock`.
- [ ] **Step 2:** Run `direnv allow && go version && just --version`. Expected: Go 1.27.x, just prints a version.
- [ ] **Step 3:** `scripts/pg.sh start|stop`: `initdb` into `.direnv/postgres/data` if missing (`--auth=trust`, `-U postgres`), start with `-k $PGHOST -c listen_addresses=''`. `just db` calls it. Run `just db && psql -c 'select 1'`. Expected: one row.
- [ ] **Step 4:** Write `TestVersionDefault` asserting `version.Version == "dev"`; `go mod init github.com/ReignBock/myfi`; `just test` passes.
- [ ] **Step 5:** `.golangci.yml` (v2 format): enable `gosec`, `errcheck`, `govet`, `staticcheck`, `revive`, `gocritic`, `bodyclose`, `noctx`; formatters `gofmt`, `goimports`. `just lint` passes.
- [ ] **Step 6:** `.github/workflows/ci.yml`: on `pull_request` and `push` to `main`; job `check` uses `actions/checkout@v4`, `cachix/install-nix-action@v31`, `nix-community/cache-nix-action@v6`, then `nix develop --command just db` and `nix develop --command just check`. `LICENSE` is MIT, copyright "2026 ReignBock".
- [ ] **Step 7:** Commit: `chore: add flake, just recipes, and CI check job`.

### Task 2: Splitting a bill (`internal/money`)

**Files:**
- Create: `internal/money/money.go`, `internal/money/split.go`, `internal/money/split_test.go`, `internal/money/doc.go`

**Interfaces:**
- Produces:
  ```go
  type Cents int64
  type BasisPoints int32           // 10000 = 100%
  type PersonID int64
  type Portion struct { Person PersonID; BP BasisPoints }
  type Share struct { Person PersonID; Amount Cents }
  const Whole BasisPoints = 10000
  const MaxBillCents Cents = 99_999_999_999
  var ErrPortions = errors.New("portions must be 0 to 10000 each, one per person, and add up to 10000")
  func ValidatePortions(p []Portion) error
  func Split(amount Cents, p []Portion) ([]Share, error) // shares ordered by Person ascending
  ```

- [ ] **Step 1: Write the failing tests.** Table test `TestSplit` (subtests named as below) and property test `TestSplitProperties` with `rapid`:
  ```go
  {"even", 10000, [{1,5000},{2,5000}], [{1,5000},{2,5000}]},
  {"odd_cent", 1001, [{1,5000},{2,5000}], [{1,501},{2,500}]},        // tie on remainder: lower ID
  {"thirds", 100, [{1,3333},{2,3333},{3,3334}], [{1,33},{2,33},{3,34}]},
  {"largest_remainder", 10, [{1,3500},{2,6500}], [{1,4},{2,6}]},   // 3.5 and 6.5: tie, lower ID gets it
  {"zero_percent", 999, [{1,0},{2,10000}], [{1,0},{2,999}]},
  {"unordered_input", 1001, [{2,5000},{1,5000}], [{1,501},{2,500}]},
  // errors: sum 9999, negative bp, bp > 10000, duplicate person, empty -> ErrPortions;
  // amount 0, -1, MaxBillCents+1 -> error
  ```
  Properties (amount in 1..MaxBillCents, 1 to 4 people, random valid portions): shares sum to amount; each share within 1 cent of `amount×bp/10000`; same input in any order gives the same output.
- [ ] **Step 2:** `go test ./internal/money -run TestSplit`. Expected: FAIL (undefined).
- [ ] **Step 3:** Implement per D2. `doc.go` states the rule in plain words with the `odd_cent` example.
- [ ] **Step 4:** `go test -race ./internal/money`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(money): split bills in integer cents`.

### Task 3: Balances and fewest transfers (`internal/money`)

**Files:**
- Create: `internal/money/settle.go`, `internal/money/settle_test.go`

**Interfaces:**
- Consumes: Task 2 types and `Split`.
- Produces:
  ```go
  type BillSplit struct { Payer PersonID; Amount Cents; Portions []Portion }
  type Balance struct { Person PersonID; Paid, Share, Net Cents } // Net = Paid - Share
  type Transfer struct { From, To PersonID; Amount Cents }
  func Balances(members []PersonID, bills []BillSplit) ([]Balance, error) // one row per member and per bill participant, by Person asc
  func FewestTransfers(b []Balance) ([]Transfer, error) // error if Nets do not sum to 0 or more than 8 non-zero
  ```

- [ ] **Step 1: Write the failing tests.**
  - `TestSpecExample`: Jordan=1 pays 500000 and 21200, Casey=2 pays 1000000, all `[{1,5000},{2,5000}]`. Assert balances `{1, 521200, 760600, -239400}`, `{2, 1000000, 760600, 239400}` and transfers `[{1,2,239400}]`.
  - `TestFewestTransfersTable`: nets `{1:-100, 2:100, 3:-50, 4:50}` gives exactly `[{1,2,100},{3,4,50}]` (two blocks, not three transfers); nets `{1:-300, 2:100, 3:100, 4:100}` gives three transfers from 1 ordered by To; all zero gives empty; member with zero net never appears.
  - `TestFewestTransfersProperties` (rapid, 2 to 4 people, nets summing to 0): applying transfers zeroes every balance; every amount > 0; count equals `nonzero − maxZeroSumBlocks` computed by a brute-force helper in the test; shuffled input order gives identical output.
  - `TestFewestTransfersRejectsUnbalanced`.
- [ ] **Step 2:** `go test ./internal/money -run 'Transfers|SpecExample'`. Expected: FAIL.
- [ ] **Step 3:** Implement per D3. Document the method and tie-breaks in `doc.go`.
- [ ] **Step 4:** `go test -race ./internal/money`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(money): compute balances and the fewest transfers`.

### Task 4: Months and dates (`internal/months`)

**Files:**
- Create: `internal/months/months.go`, `internal/months/months_test.go`

**Interfaces:**
- Produces:
  ```go
  type Month struct { Year int; Month time.Month }
  func Parse(s string) (Month, error)          // "2026-11"
  func (m Month) String() string               // "2026-11"
  func (m Month) Next() Month
  func (m Month) Before(o Month) bool
  func Of(d time.Time) Month                   // d is a date at 00:00 UTC
  func (m Month) FirstDay() time.Time          // UTC date
  func Today(now time.Time, loc *time.Location) time.Time // date in loc, returned as 00:00 UTC
  func Assign(dateMonth Month, settled map[Month]bool) Month // D4
  func DueDate(m Month, dayOfMonth int) time.Time            // D5 clamp
  func Overdue(due, today time.Time, hasActual bool) bool    // !hasActual && today after due
  ```

- [ ] **Step 1: Write the failing tests.** `TestParse` (valid `2026-11`; invalid `2026-13`, `2026-1`, `26-11`, empty). `TestAssign`: Oct settled, date month Oct gives Nov; Oct and Nov settled gives Dec; Oct unsettled gives Oct; Sep settled, Oct unsettled, date Sep gives Oct. `TestDueDate`: Feb 2027 day 31 gives 2027-02-28; Feb 2028 day 30 gives 2028-02-29; Nov day 15 gives Nov 15. `TestToday`: `2026-12-01T03:00Z` in `America/New_York` gives 2026-11-30. `TestOverdue`: due Nov 12, today Nov 12 false; today Nov 13 true; with actual false.
- [ ] **Step 2:** `go test ./internal/months`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `go test -race ./internal/months`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(months): month assignment, due dates, and overdue rule`.

### Task 5: Configuration (`internal/config`)

**Files:**
- Create: `internal/config/config.go`, `internal/config/config_test.go`

**Interfaces:**
- Produces:
  ```go
  type OIDC struct { Issuer, ClientID, ClientSecret, GroupsClaim, APIAudience string; UserGroups, AdminGroups []string }
  type Config struct {
      ListenAddr string; PublicURL *url.URL; DatabaseURL string; OIDC OIDC
      TimeZone *time.Location; TrustedProxies []netip.Prefix; LogLevel slog.Level
  }
  func Load(getenv func(string) string, readFile func(string) ([]byte, error)) (Config, error)
  ```
  Variables (all `MYFI_`): `LISTEN_ADDR` (default `:8080`), `PUBLIC_URL` (required, https unless host is `localhost`), `DATABASE_URL` (required), `OIDC_ISSUER`, `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_USER_GROUPS` (comma list, required, non-empty), `OIDC_ADMIN_GROUPS` (comma list, may be empty), `OIDC_GROUPS_CLAIM` (default `groups`), `API_AUDIENCE` (required), `TIMEZONE` (IANA, default `UTC`), `TRUSTED_PROXIES` (comma list of CIDRs or IPs, default empty), `LOG_LEVEL` (`debug|info|warn|error`, default `info`).

- [ ] **Step 1: Write the failing tests.** `TestLoadDefaults`; `TestFileVariant` (`MYFI_OIDC_CLIENT_SECRET_FILE` read, one trailing newline trimmed, works for every variable); `TestBothValueAndFileIsError`; `TestMissingRequiredListsAllMissing` (one error naming every missing variable); `TestBadTimezone`; `TestBadProxyCIDR`; `TestPublicURLMustBeHTTPS`.
- [ ] **Step 2:** `go test ./internal/config`. Expected: FAIL.
- [ ] **Step 3:** Implement. Use the `time/tzdata` import in `cmd/myfi` (Task 7) so the scratch image has zone data.
- [ ] **Step 4:** `go test -race ./internal/config`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(config): load settings from environment and files`.

### Task 6: Database, schema, and test databases

**Files:**
- Create: `internal/db/db.go`, `internal/db/migrations/00001_init.sql`, `internal/db/migrate_test.go`, `internal/testdb/testdb.go`

**Interfaces:**
- Produces:
  ```go
  func db.Open(ctx context.Context, url string) (*pgxpool.Pool, error)
  func db.Migrate(ctx context.Context, pool *pgxpool.Pool) (int64, error) // returns schema version
  func testdb.New(t testing.TB) *pgxpool.Pool // fresh database cloned from a migrated template; dropped in t.Cleanup
  ```
  `testdb.New` reads `MYFI_TEST_DATABASE_URL`. Unset: `t.Skip`, unless `CI` is set, then `t.Fatal`. The template `myfi_template_<schema version>` is created once per process under an advisory lock.

- [ ] **Step 1: Write the schema** `00001_init.sql` (goose `-- +goose Up` only):
  ```sql
  people(id bigserial pk, sub text unique not null, display_name text not null, picture_url text,
         groups text[] not null default '{}', created_at, last_sign_in_at timestamptz, access_removed_at timestamptz)
  sessions(id_hash bytea pk, kind text check (kind in ('person','admin')), person_id bigint null fk people on delete cascade,
           admin_sub text, admin_name text, created_at, last_seen_at, expires_at timestamptz not null)
  admin_log(id bigserial pk, at, admin_sub text, admin_name text, action text, target_person_id bigint null, detail jsonb)
  split_groups(id bigserial pk, name text not null check (length(name) between 1 and 60), created_at)
  group_members(group_id fk, person_id fk, added_at, pk(group_id, person_id))
  bill_types(id bigserial pk, group_id fk, name text not null, archived_at timestamptz, unique(group_id, name))
  bill_type_portions(bill_type_id fk on delete cascade, person_id fk, bp int check (bp between 0 and 10000), pk(bill_type_id, person_id))
  recurring_bills(id bigserial pk, group_id fk, bill_type_id fk, payee text, payer_id fk people, expected_cents bigint check (> 0),
                  day_of_month int check (1..31), start_month date, stopped_at timestamptz)
  bills(id bigserial pk, group_id fk, bill_type_id fk, payee text not null, payer_id fk, bill_date date not null,
        month date not null, expected_cents bigint null, actual_cents bigint null, comment text not null default '',
        recurring_bill_id bigint null fk, period date null, created_at, updated_at, deleted_at timestamptz,
        unique(recurring_bill_id, period), check (expected_cents is not null or actual_cents is not null))
  bill_portions(bill_id fk on delete cascade, person_id fk, bp int, pk(bill_id, person_id))
  settled_months(group_id fk, month date, settled_at timestamptz not null, settled_by fk people, transfers jsonb not null, pk(group_id, month))
  history(id bigserial pk, group_id fk, actor_id bigint null fk people, at timestamptz not null, kind text not null,
          bill_id bigint null, month date null, before jsonb, after jsonb)
  ```
  Write it as complete DDL with `not null` and `default now()` where the outline implies them, and indexes on `bills(group_id, month) where deleted_at is null` and `history(group_id, id desc)`.
- [ ] **Step 2: Write the failing test** `TestMigrateFromEmpty`: on a fresh database (not from the template) `Migrate` returns version 1; a second call returns 1 and changes nothing; table `bills` exists.
- [ ] **Step 3:** `just test`. Expected: FAIL.
- [ ] **Step 4:** Implement `Open` (pgxpool, ping), `Migrate` (goose `Provider` over `stdlib.OpenDBFromPool`, embedded `migrations`, `lock.NewPostgresSessionLocker()`), and `testdb.New`.
- [ ] **Step 5:** `just test`. Expected: PASS.
- [ ] **Step 6:** Commit: `feat(db): schema, embedded migrations, and test databases`.

### Task 7: HTTP server skeleton and entry point

**Files:**
- Create: `internal/httpserver/server.go`, `internal/httpserver/middleware.go`, `internal/httpserver/health.go`, `internal/httpserver/server_test.go`, `cmd/myfi/main.go`

**Interfaces:**
- Consumes: `config.Config`, `db.Open`, `db.Migrate`, `version.Version`.
- Produces:
  ```go
  type Deps struct { Config config.Config; DB *pgxpool.Pool; Logger *slog.Logger; API http.Handler; Auth http.Handler; Pages fs.FS }
  func New(d Deps) http.Handler
  func ClientIP(r *http.Request) netip.Addr // from context, set by the proxy middleware
  ```
  Routes: `GET /healthz` (200 `ok`, no database), `GET /readyz` (200 when the database answers a ping within 2 s, else 503), `/api/` to `API`, `/auth/` to `Auth`, everything else to pages (Task 20; `nil` Pages means 404 until then). Middleware order: recover, trusted proxies (honor `X-Forwarded-For` and `X-Forwarded-Proto` only when the remote address is in `TrustedProxies`), request log (`slog` JSON: method, path, status, duration_ms, client_ip; never query strings or bodies), security headers (`X-Content-Type-Options: nosniff`, `Referrer-Policy: same-origin`, `X-Frame-Options: DENY`, `Strict-Transport-Security: max-age=31536000` when the request is https).
  `main`: `myfi` serves; `myfi version` prints the version. Serve loads config, opens the database, migrates, starts the server, stops on SIGTERM with a 10 s graceful shutdown.

- [ ] **Step 1: Write the failing tests.** `TestHealthz`; `TestReadyzDatabaseDown` (closed pool gives 503); `TestForwardedForIgnoredFromUntrusted`; `TestForwardedForHonoredFromTrusted`; `TestSecurityHeaders`; `TestLogHasNoQueryString`.
- [ ] **Step 2:** `just test`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `just test`, then `go run ./cmd/myfi version`. Expected: PASS; prints `dev`.
- [ ] **Step 5:** Commit: `feat(server): health endpoints, logging, and trusted proxies`. Push branch `foundation` and give the owner the pull request link.

---

## Milestone 2: Sign-in and API

### Task 8: OpenAPI toolchain, error format, and `GET /me`

**Files:**
- Create: `api/openapi.yaml`, `api/oapi-codegen.yaml`, `internal/api/gen/api.gen.go` (generated), `internal/api/server.go`, `internal/api/errors.go`, `internal/api/apitest/apitest.go`, `internal/api/me_test.go`, `internal/auth/principal.go`, `web/package.json` (devDependencies only for now: `openapi-typescript`, `@redocly/cli`), `web/src/lib/api/schema.d.ts` (generated)
- Modify: `justfile` (`gen`, `gen-check`, Redocly lint in `lint`)

**Interfaces:**
- Produces:
  ```go
  // internal/auth
  type Kind int; const (KindPerson Kind = iota + 1; KindAdmin)
  type Via int;  const (ViaSession Via = iota + 1; ViaToken)
  type Principal struct { Kind Kind; Via Via; PersonID money.PersonID; Sub, Name string; Scopes []string }
  func WithPrincipal(ctx context.Context, p Principal) context.Context
  func FromContext(ctx context.Context) (Principal, bool)
  // internal/api
  type Server struct { /* services added by later tasks */ }
  func NewHandler(s *Server, log *slog.Logger) http.Handler // strict handler + scope middleware + problem errors, mounted at /api/v1
  func problem(w http.ResponseWriter, status int, title, detail string) // application/problem+json (RFC 9457)
  // internal/api/apitest
  func New(t *testing.T) *Env                        // fresh DB, Server with all services, httptest server
  func (e *Env) Person(name string) money.PersonID   // inserts a person in a user group
  func (e *Env) As(p money.PersonID) *Client         // requests carry that Principal (ViaSession)
  func (e *Env) AsToken(p money.PersonID, scopes ...string) *Client
  func (e *Env) AsAdmin() *Client
  func (c *Client) Do(method, path string, body any) *Response // Response{Status int; Body []byte}; JSON helpers Decode(&v)
  ```
  OpenAPI 3.0.3. `servers: [{url: /api/v1}]`. Security schemes: `session` (cookie `__Host-myfi_session`) and `bearer` (OAuth2 with scopes `read:splits`, `write:splits`). Every error response uses the `Problem` schema. `GET /me` returns `Me {kind: person|admin, person?: Person{id,name,pictureUrl}, timeZone, today (date)}`, security `read:splits` or session.
  Scope rule (middleware over the strict handler): an operation's required scopes come from `gen.BearerScopes` in the context. `ViaToken` principals must hold them (else 403). `ViaSession` person principals hold both scopes. Operations tagged `admin` require `KindAdmin` + `ViaSession`; all others require `KindPerson`; a mismatch is 403. No principal is 401.

- [ ] **Step 1:** Write `api/openapi.yaml` with info, the two schemes, `Problem`, `Person`, `Me`, and `GET /me`. `api/oapi-codegen.yaml`: package `gen`, generate `models`, `std-http-server`, `strict-server`, `embedded-spec`. `just gen` runs `oapi-codegen -config api/oapi-codegen.yaml api/openapi.yaml` and `npm --prefix web exec openapi-typescript ../api/openapi.yaml -o src/lib/api/schema.d.ts`. `just gen-check` runs `just gen` then `git diff --exit-code -- internal/api/gen web/src/lib/api`.
- [ ] **Step 2: Write the failing tests** in `me_test.go`: `TestMeAsPerson` (200, `kind=person`, name, `timeZone=UTC`); `TestMeAsAdmin` (200, `kind=admin`, no `person`); `TestMeWithoutPrincipal` (401, `Content-Type: application/problem+json`); `TestTokenWithoutScopeIs403`.
- [ ] **Step 3:** `just test`. Expected: FAIL.
- [ ] **Step 4:** Implement the principal context, the scope middleware, `problem`, `Server.GetMe`, and `apitest`.
- [ ] **Step 5:** `just test && just gen-check && just lint`. Expected: PASS, no diff.
- [ ] **Step 6:** Commit: `feat(api): OpenAPI contract, generated server, and GET /me`.

### Task 9: Fake OIDC provider for tests and development

**Files:**
- Create: `internal/oidctest/provider.go`, `internal/oidctest/users.go`, `internal/oidctest/provider_test.go`, `cmd/fake-oidc/main.go`

**Interfaces:**
- Produces:
  ```go
  type User struct { Sub, Name, Picture string; Groups []string }
  var Jordan, Casey, Riley, AdminAvery, Outsider User // Groups: family, family, family, admins, none
  type Provider struct { URL string; /* RSA key, users */ }
  func Start(t testing.TB, users ...User) *Provider        // httptest server
  func NewHandler(issuer string, users []User) http.Handler // used by cmd/fake-oidc
  func (p *Provider) AccessToken(u User, aud string, scopes ...string) string // signed JWT
  func (p *Provider) SetGroupsInIDToken(on bool)            // off: groups only from userinfo
  ```
  Endpoints: discovery, `/authorize` (an HTML list of users, each a link that redirects back with a code; honors `state`, `nonce`, S256 PKCE), `/token` (verifies PKCE), `/jwks`, `/userinfo`. `cmd/fake-oidc -addr :9999 -issuer http://localhost:9999` serves it. Groups `family` and `admins` are the test configuration's user and admin groups.

- [ ] **Step 1: Write the failing tests:** discovery lists the endpoints; a PKCE mismatch at `/token` is 400; `AccessToken` verifies against `/jwks` with `aud` and `scope` claims.
- [ ] **Step 2:** `go test ./internal/oidctest`. Expected: FAIL.
- [ ] **Step 3:** Implement with `crypto/rsa` and `github.com/go-jose/go-jose/v4` (already a dependency of go-oidc).
- [ ] **Step 4:** `go test -race ./internal/oidctest`. Expected: PASS.
- [ ] **Step 5:** Commit: `test(oidc): fake OIDC provider for tests and development`.

### Task 10: Sign-in, sessions, and sign out

**Files:**
- Create: `internal/auth/oidc.go`, `internal/auth/sessions.go`, `internal/auth/middleware.go`, `internal/auth/signin_test.go`, `internal/auth/sessions_test.go`
- Modify: `api/openapi.yaml` (document `GET /auth/login`, `GET /auth/callback`, `POST /auth/logout` with a server URL of `/`), `cmd/myfi/main.go`

**Interfaces:**
- Consumes: `config.OIDC`, `Principal`, `oidctest`.
- Produces:
  ```go
  type Auth struct { /* oidc provider, oauth2 config, pool, cfg */ }
  func New(ctx context.Context, cfg config.Config, pool *pgxpool.Pool) (*Auth, error)
  func (a *Auth) Routes() http.Handler          // /auth/login?return=/path, /auth/callback, /auth/logout
  func (a *Auth) Middleware(next http.Handler) http.Handler // session cookie or bearer -> Principal
  func (a *Auth) DeleteSessionsFor(ctx context.Context, person money.PersonID) error
  ```
  Behavior:
  - Login: random `state`, `nonce`, PKCE verifier stored in cookie `__Host-myfi_login` (HttpOnly, Secure, SameSite=Lax, 10 min) with the return path (must start with `/` and not `//`, else `/`).
  - Callback: state match, code exchange, ID token verified (nonce). Groups from the ID token claim `GroupsClaim`; if absent, from the access token when it is a JWT; if absent, from userinfo. In an admin group: admin session, redirect `/admin` (even if also in a user group). Else in a user group: upsert person by `sub` (name from `name`, then `preferred_username`, then `"Unnamed"`; `picture`; `groups`; `last_sign_in_at`). Person with `access_removed_at` set, or in neither group: no session, redirect `/no-access`.
  - Sessions per D6. Logout deletes the session, expires the cookie, 204.
  - Middleware: a valid session cookie sets a `ViaSession` principal and refreshes `last_seen_at` at most hourly. Bearer handling arrives in Task 11.

- [ ] **Step 1: Write the failing tests** (full flow through `oidctest` and `httptest`, following redirects with a cookie jar): `TestSignInPerson` (Jordan: person row created, cookie set, `/api/v1/me` 200); `TestSignInAdminOnly` (AdminAvery with groups `admins` and `family`: admin session, no person row); `TestOutsiderNoAccess` (redirect `/no-access`, no session); `TestRemovedAccessNoAccess`; `TestGroupsFromUserinfo` (ID token without groups); `TestReturnPathOpenRedirect` (`return=//evil.example` goes to `/`); `TestStateMismatch` (400); `TestLogout` (cookie no longer works); `TestSessionIdleExpiry` (last seen 31 days ago is 401); `TestUnsafeMethodNeedsOrigin` (POST with cookie and no or wrong `Origin` is 403).
- [ ] **Step 2:** `just test`. Expected: FAIL.
- [ ] **Step 3:** Implement with `github.com/coreos/go-oidc/v3/oidc` and `golang.org/x/oauth2`. Wire `Auth` into `cmd/myfi`.
- [ ] **Step 4:** `just test`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(auth): OIDC sign-in with server-side sessions`.

### Task 11: Bearer tokens for the API

**Files:**
- Create: `internal/auth/bearer.go`, `internal/auth/bearer_test.go`
- Modify: `internal/auth/middleware.go`

**Interfaces:**
- Consumes: Task 10 `Auth`, `oidctest.Provider.AccessToken`.
- Produces: `Authorization: Bearer <jwt>` sets a `ViaToken` person principal with `Scopes` from the space-separated `scope` claim. The token is verified with the provider's JWKS (go-oidc `Verifier` with `ClientID = APIAudience`): signature, `iss`, `aud`, `exp`. The `sub` must belong to a person without removed access, else 401. A token never yields an admin principal.

- [ ] **Step 1: Write the failing tests:** `TestBearerReadsMe`; `TestBearerWrongAudience` (401); `TestBearerExpired` (401); `TestBearerUnknownSub` (401); `TestRemovedAccessTokenRejected` (401).
- [ ] **Step 2:** `just test`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `just test`. Expected: PASS.
- [ ] **Step 5 (owner, outside the repo):** With Pocket ID's APIs feature on, request a token with `resource=<API audience>` and confirm its `aud` holds the audience and its `scope` holds the permission keys. If not, stop and report before Milestone 3.
- [ ] **Step 6:** Commit: `feat(auth): accept provider JWT access tokens`. Push branch `sign-in-and-api` after Milestone 1 merges.

---

## Milestone 3: Splits API

Every task here follows the same cycle: add the paths and schemas to `api/openapi.yaml`, `just gen`, write failing `apitest` tests and service tests, implement the service method and the strict handler, `just test && just gen-check`, commit. The service is the only code that touches the tables; handlers only translate.

Shared service interface (`internal/splits/service.go`, created in Task 12):
```go
type Service struct { db *pgxpool.Pool; loc *time.Location; now func() time.Time }
func NewService(db *pgxpool.Pool, loc *time.Location, now func() time.Time) *Service
var ErrNotFound = errors.New("not found")    // also for groups the actor is not in
type ValidationError struct { Field, Message string } // -> 422
type ConflictError struct { Reason string }           // -> 409
```
Every method takes `(ctx, actor money.PersonID, ...)` and first checks the actor is a member of the group involved. Writes run in one transaction that starts with `SELECT ... FROM split_groups WHERE id=$1 FOR UPDATE`, so writes to one group are serialized. `internal/api/errors.go` maps these errors to problems.

### Task 12: Groups, members, and people

**Files:** Create `internal/splits/service.go`, `internal/splits/groups.go`, `internal/splits/groups_test.go`, `internal/api/groups.go`, `internal/api/groups_test.go`. Modify `api/openapi.yaml`.

**Interfaces:**
- Produces:
  ```go
  type Member struct { ID money.PersonID; Name, PictureURL string }
  type Group struct { ID int64; Name string; Members []Member; CurrentMonth months.Month }
  func (s *Service) ListPeople(ctx, actor) ([]Member, error)        // people with access, by name
  func (s *Service) CreateGroup(ctx, actor, name string) (Group, error)
  func (s *Service) ListGroups(ctx, actor) ([]Group, error)
  func (s *Service) GetGroup(ctx, actor, groupID int64) (Group, error)
  func (s *Service) RenameGroup(ctx, actor, groupID int64, name string) (Group, error)
  func (s *Service) AddMember(ctx, actor, groupID int64, p money.PersonID) (Group, error)
  func (s *Service) RemoveMember(ctx, actor, groupID int64, p money.PersonID) (Group, error)
  ```
  `CurrentMonth`: earliest unsettled month with bills on or before today's month, else today's month (install time zone). Paths: `GET /people`, `GET|POST /groups`, `GET|PATCH /groups/{groupId}`, `POST /groups/{groupId}/members`, `DELETE /groups/{groupId}/members/{personId}`. Reads need `read:splits`, writes `write:splits`.

- [ ] **Step 1: Write the failing tests:** `TestCreateGroupCreatorIsMember`; `TestAddMemberGetsZeroInBillTypes` (seed a bill type with SQL); `TestFifthMemberRejected` (422); `TestNonMemberGets404` (Riley reading and writing House); `TestReadScopeCannotWrite` (a `read:splits` token gets 403 on `POST /groups`, a `write:splits` token succeeds); `TestRemoveMemberBlocked` (three subtests per D11, each 409 with a reason naming what blocks it); `TestRemoveLastBlockerThenSucceeds`; `TestAdminCannotListGroups` (403); `TestNameLength` (0 and 61 chars are 422).
- [ ] **Step 2:** `just test`. Expected: FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** `just test && just gen-check`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(splits): groups and members`.

### Task 13: Bill types

**Files:** Create `internal/splits/billtypes.go`, `internal/splits/billtypes_test.go`, `internal/api/billtypes.go`. Modify `api/openapi.yaml`.

**Interfaces:**
- Produces:
  ```go
  type BillType struct { ID, GroupID int64; Name string; Portions []money.Portion; Archived bool; UseCount int }
  func (s *Service) ListBillTypes(ctx, actor, groupID int64) ([]BillType, error) // active first, by UseCount desc then name
  func (s *Service) CreateBillType(ctx, actor, groupID int64, name string, p []money.Portion) (BillType, error)
  func (s *Service) UpdateBillType(ctx, actor, id int64, name string, p []money.Portion) (BillType, error)
  func (s *Service) ArchiveBillType(ctx, actor, id int64) error
  ```
  Portions must name exactly the current members (`money.ValidatePortions` plus the member check), else 422. API percentages are integers in basis points (`bp`). Paths: `GET|POST /groups/{groupId}/bill-types`, `PUT /groups/{groupId}/bill-types/{billTypeId}`, `POST /groups/{groupId}/bill-types/{billTypeId}/archive`.

- [ ] **Step 1: Write the failing tests:** `TestBillTypePortionsMustTotal10000`; `TestBillTypePortionsMustMatchMembers`; `TestUpdateDoesNotChangeExistingBills` (seed a bill with SQL, update type, bill portions unchanged); `TestArchivedHiddenFromActiveOrder`; `TestDuplicateNameIs409`.
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(splits): bill types with default percentages`.

### Task 14: Bills and change records

**Files:** Create `internal/splits/bills.go`, `internal/splits/history.go` (writing only), `internal/splits/bills_test.go`, `internal/api/bills.go`. Modify `api/openapi.yaml`.

**Interfaces:**
- Consumes: `money.ValidatePortions`, `money.MaxBillCents`, `months.Assign`, `months.Overdue`, `months.Today`.
- Produces:
  ```go
  type Bill struct {
      ID, GroupID, BillTypeID int64; BillTypeName, Payee, Comment string; Payer money.PersonID
      Date time.Time; Month months.Month; Expected, Actual *money.Cents; RecurringBillID *int64
      Portions []money.Portion; Overdue bool; Revision int64; UpdatedAt time.Time
  }
  type BillInput struct { BillTypeID int64; Payee string; Payer money.PersonID; Date time.Time; Actual *money.Cents; Comment string; Portions []money.Portion }
  func (s *Service) CreateBill(ctx, actor, groupID int64, in BillInput) (Bill, error) // Actual required; Portions nil copies the type
  func (s *Service) UpdateBill(ctx, actor, billID int64, in BillInput) (Bill, error)  // D11 rules; Expected never changes here
  func (s *Service) DeleteBill(ctx, actor, billID int64) error                         // soft delete
  func (s *Service) record(ctx context.Context, tx pgx.Tx, e Event) error              // history row
  type Event struct { GroupID int64; Actor *money.PersonID; Kind string; BillID *int64; Month *months.Month; Before, After any }
  ```
  Every write to a bill (update, soft delete, restore) increments `bills.revision` in the same statement; the month Version in Task 16 hashes `id:revision`, because `updated_at` is the transaction start time and cannot tell two updates in one transaction apart.
  Kinds: `bill.created`, `bill.updated`, `bill.deleted` (Task 17 adds `month.settled`, `month.reopened`). `Before` and `After` are the bill as JSON (`null` for create and delete respectively). Payee 1 to 80 chars; comment up to 500; payer must be a member; amounts 1 to `MaxBillCents`. A bill in a settled month cannot be edited or deleted (409 "month is settled"). Paths: `POST /groups/{groupId}/bills`, `PUT|DELETE /groups/{groupId}/bills/{billId}`. Amounts in the API are integer cents (`actualCents`, `expectedCents`).

- [ ] **Step 1: Write the failing tests:** `TestCreateBillCopiesTypePortions`; `TestCreateBillOverridePortions`; `TestCreateBillInSettledMonthGoesToNextUnsettled` (insert `settled_months` row for Oct, date Oct 20 lands in Nov); `TestEditDateIntoSettledMonth` (Nov bill edited to Oct 3 stays out of Oct: Nov); `TestEditInSettledMonthIs409`; `TestChangeTypeWithoutPortionsCopiesNewType`; `TestEveryChangeRecorded` (create, update, delete give three history rows with actor and before/after); `TestAmountBounds` (0, -1, `MaxBillCents+1` are 422); `TestPayerMustBeMember`.
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(splits): shared bills with change records`.

### Task 15: Recurring bills and expected bills

**Files:** Create `internal/splits/recurring.go`, `internal/splits/recurring_test.go`, `internal/api/recurring.go`. Modify `api/openapi.yaml`, `cmd/myfi/main.go`.

**Interfaces:**
- Consumes: `months.DueDate`, `months.Assign`, `record`.
- Produces:
  ```go
  type RecurringBill struct { ID, GroupID, BillTypeID int64; Payee string; Payer money.PersonID; Expected money.Cents; DayOfMonth int; StartMonth months.Month; Stopped bool }
  type RecurringInput struct { BillTypeID int64; Payee string; Payer money.PersonID; Expected money.Cents; DayOfMonth int; StartMonth months.Month }
  func (s *Service) ListRecurring(ctx, actor, groupID int64) ([]RecurringBill, error)
  func (s *Service) CreateRecurring(ctx, actor, groupID int64, in RecurringInput) (RecurringBill, error)
  func (s *Service) UpdateRecurring(ctx, actor, id int64, in RecurringInput) (RecurringBill, error)
  func (s *Service) StopRecurring(ctx, actor, id int64) error
  func (s *Service) GenerateDue(ctx context.Context) (created int, err error)
  func (s *Service) RunGenerator(ctx context.Context, every time.Duration) // logs errors, stops with ctx
  ```
  Per D5. Generated bills: `expected_cents` set, `actual_cents` null, portions copied from the type, `bill_date = DueDate(period, day)`, month by `Assign`, history `bill.created` with a null actor. Recording the actual is `UpdateBill` with `Actual` set. Create and update call `GenerateDue` after commit. `main` runs `RunGenerator(ctx, time.Hour)`. Paths: `GET|POST /groups/{groupId}/recurring-bills`, `PUT /groups/{groupId}/recurring-bills/{id}`, `POST /groups/{groupId}/recurring-bills/{id}/stop`.

- [ ] **Step 1: Write the failing tests** (fixed `now`): `TestGenerateCreatesEachPeriodThroughCurrentMonth` (start Sep, now Nov 5: three bills); `TestGenerateIsIdempotent`; `TestDeletedExpectedBillNotRecreated`; `TestDay31InFebruary`; `TestUpdateExpectedAffectsOnlyNewPeriods`; `TestStoppedGeneratesNothing`; `TestExpectedWithoutActualIsOverdueAfterDate` (Nov 12 due, now Nov 13).
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(splits): recurring bills create expected bills`.

### Task 16: Month view and month list

**Files:** Create `internal/splits/monthview.go`, `internal/splits/monthview_test.go`, `internal/api/months.go`. Modify `api/openapi.yaml`.

**Interfaces:**
- Consumes: `money.Balances`, `money.FewestTransfers`.
- Produces:
  ```go
  type MonthView struct {
      Month months.Month; Settled *Settlement; Bills []Bill; Balances []money.Balance; Transfers []money.Transfer
      Version string; CanSettle bool; SettleBlocker string; CanReopen bool
  }
  type Settlement struct { At time.Time; By Member; Transfers []money.Transfer }
  type MonthSummary struct { Month months.Month; Settled bool; BillCount, OverdueCount int }
  func (s *Service) GetMonth(ctx, actor, groupID int64, m months.Month) (MonthView, error)
  func (s *Service) ListMonths(ctx, actor, groupID int64) ([]MonthSummary, error) // months with bills or settled, newest first
  ```
  Bills ordered overdue first, then by date descending, then ID. Balances use only bills with an actual amount. For a settled month, `Transfers` are the recorded ones. `Version` is hex SHA-256 over the month, its settled state, and each bill's `id:revision` in ID order. `SettleBlocker` is one of: `""`, `"an earlier month is not settled"`, `"no bills"`, `"already settled"`. `CanReopen` is true only for the latest settled month. Paths: `GET /groups/{groupId}/months`, `GET /groups/{groupId}/months/{month}` (`month` is `YYYY-MM`, 422 otherwise).

- [ ] **Step 1: Write the failing tests:** `TestMonthViewSpecExample` (the three mockup bills, electric expected 18000 actual 21200: transfer Jordan to Casey 239400, electric shows both amounts); `TestExpectedWithoutActualExcludedFromBalances`; `TestVersionChangesOnEdit`; `TestSettleBlockedByEarlierMonth`; `TestListMonthsNewestFirst`; `TestBadMonthIs422`.
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(splits): month view with settlement figures`.

### Task 17: Settle and reopen

**Files:** Create `internal/splits/settle.go`, `internal/splits/settle_test.go`. Modify `internal/api/months.go`, `api/openapi.yaml`.

**Interfaces:**
- Produces:
  ```go
  func (s *Service) SettleMonth(ctx, actor, groupID int64, m months.Month, version string) (MonthView, error)
  func (s *Service) ReopenMonth(ctx, actor, groupID int64, m months.Month) (MonthView, error)
  ```
  Settle, inside the locked transaction: recompute the view; `version` mismatch is 409 `"the month changed; review it again"`; a non-empty `SettleBlocker` is 409 with it. Move overdue expected bills to the first unsettled month after `m` (each move recorded as `bill.updated`). Insert `settled_months` with the transfers. Record `month.settled` with the transfers in `After`. Reopen: only the latest settled month (else 409); delete the row; record `month.reopened` with the old settlement in `Before`; bills stay in their months. Paths: `POST /groups/{groupId}/months/{month}/settle` (body `{version}`), `POST /groups/{groupId}/months/{month}/reopen`.

- [ ] **Step 1: Write the failing tests:** `TestSettleRecordsTransfers`; `TestSettleRejectsStaleVersion`; `TestSettleMovesOverdueToNextMonth`; `TestSettledMonthLocked` (create, edit, delete in it all 409 or redirected per Task 14); `TestReopenOnlyLatest`; `TestReopenKeepsBillMonths`; `TestConcurrentSettleAndAdd` (two goroutines: one settles, one adds a bill dated in the month; afterwards either the bill is in the next month or the settle failed with 409, never a settled month whose recorded transfers ignore a bill in it).
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(splits): settle and reopen months`.

### Task 18: History

**Files:** Modify `internal/splits/history.go`, `api/openapi.yaml`. Create `internal/splits/history_test.go`, `internal/api/history.go`.

**Interfaces:**
- Produces:
  ```go
  type HistoryEntry struct { ID int64; At time.Time; Actor *Member; Kind string; BillID *int64; Month *months.Month; Before, After json.RawMessage }
  func (s *Service) ListHistory(ctx, actor, groupID int64, before int64, limit int) ([]HistoryEntry, error) // newest first; before=0 means latest; limit 1..100, default 50
  ```
  Path: `GET /groups/{groupId}/history?before=&limit=`. A null `Actor` means the recurring bill created it.

- [ ] **Step 1: Write the failing tests:** `TestHistoryNewestFirstAndPaged`; `TestHistoryHidesOtherGroups`; `TestSystemEntriesHaveNoActor`.
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(splits): change history endpoint`.

### Task 19: Admin basics

**Files:** Create `internal/admin/admin.go`, `internal/admin/admin_test.go`, `internal/api/admin.go`. Modify `api/openapi.yaml`, `cmd/myfi/main.go`.

**Interfaces:**
- Consumes: `auth.Auth.DeleteSessionsFor`, `version.Version`.
- Produces:
  ```go
  type Actor struct { Sub, Name string }
  type PersonRow struct { ID money.PersonID; Name, Sub string; LastSignIn *time.Time; Groups []string; AccessRemoved bool }
  type Health struct { Version string; DatabaseOK bool; SchemaVersion int64 }
  type LogEntry struct { ID int64; At time.Time; Admin Actor; Action string; Target *money.PersonID; Detail json.RawMessage }
  func New(pool *pgxpool.Pool, sessions SessionDeleter) *Service
  func (s *Service) ListPeople(ctx) ([]PersonRow, error)
  func (s *Service) Relink(ctx, by Actor, id money.PersonID, newSub string) error
  func (s *Service) RemoveAccess(ctx, by Actor, id money.PersonID) error // also deletes their sessions
  func (s *Service) RestoreAccess(ctx, by Actor, id money.PersonID) error
  func (s *Service) Health(ctx) Health
  func (s *Service) Log(ctx, before int64, limit int) ([]LogEntry, error)
  ```
  Relink: if another person has `newSub` and belongs to no group, delete that empty person first; if they belong to a group, 409. Every change writes `admin_log` (`person.relinked`, `person.access_removed`, `person.access_restored`). Responses never include amounts, bills, or group contents. Paths (tag `admin`): `GET /admin/people`, `POST /admin/people/{id}/relink`, `POST /admin/people/{id}/remove-access`, `POST /admin/people/{id}/restore-access`, `GET /admin/health`, `GET /admin/log`.

- [ ] **Step 1: Write the failing tests:** `TestPersonCannotUseAdminAPI` (403); `TestAdminCannotReadFinances` (admin session on every non-admin path in the generated route list gets 403: iterate the embedded spec's paths); `TestRelinkMovesData`; `TestRelinkOntoUsedSubIs409`; `TestRemoveAccessEndsSessions`; `TestAdminActionsLogged`.
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(admin): people, relink, access, health, and log`. Push branch `splits-api` after Milestone 2 merges.

---

## Milestone 4: Pages

### Task 20: Pages scaffold, serving, and test harness

**Files:**
- Create: `web/` SvelteKit project (`svelte.config.js`, `vite.config.ts`, `tsconfig.json`, `eslint.config.js`, `.prettierrc`, `playwright.config.ts`, `src/app.html`, `src/routes/+layout.ts`, `src/lib/api/client.ts`), `web/embed.go`, `internal/httpserver/pages.go`, `internal/httpserver/pages_test.go`, `scripts/e2e-server.sh`, `scripts/check-playwright.sh`, `web/e2e/smoke.spec.ts`
- Modify: `justfile` (`test-web`, `e2e`, `dev`; web lint and `svelte-check` in `lint`; `npm audit` in `audit`), `.github/workflows/ci.yml` (job `e2e`)

**Interfaces:**
- Produces:
  ```ts
  // web/src/lib/api/client.ts
  export const api = createClient<paths>({ baseUrl: '/api/v1', credentials: 'same-origin' })
  export class ApiError extends Error { status: number; problem: { title: string; detail?: string } }
  export async function call<T>(p: Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T> // throws ApiError; 401 sends the browser to /auth/login?return=<current path>
  ```
  ```go
  // web/embed.go
  package web
  //go:embed all:build
  var Build embed.FS
  // internal/httpserver/pages.go: serve files from Pages; unknown paths without a file extension get index.html (no-cache); hashed assets under /_app/immutable get Cache-Control: public, max-age=31536000, immutable
  ```
  `+layout.ts`: `export const ssr = false; export const prerender = false`. `svelte.config.js`: `adapter-static` with `fallback: 'index.html'`; `kit.csp` mode `hash` with `default-src 'self'`, `img-src 'self' https: data:`, `connect-src 'self'`. `@playwright/test` is pinned to the exact `PLAYWRIGHT_NIX_VERSION`; `scripts/check-playwright.sh` fails when they differ and runs first in `just e2e`. Playwright projects: `phone-dark`, `phone-light` (Pixel 7 viewport), `desktop-dark`, `desktop-light` (1280×800), each with its `colorScheme`. `scripts/e2e-server.sh`: fresh database `myfi_e2e`, `cmd/fake-oidc` on `:9999`, `npm run build`, `go run ./cmd/myfi` on `:8080` with `MYFI_PUBLIC_URL=http://localhost:8080`, `MYFI_OIDC_USER_GROUPS=family`, `MYFI_OIDC_ADMIN_GROUPS=admins`. Playwright `webServer` runs it.

- [ ] **Step 1: Write the failing tests:** Go `TestSPAFallback` (`/splits` serves index.html), `TestAssetsImmutable`, `TestUnknownAPIPathIsJSON404` (not index.html); e2e `smoke.spec.ts`: home page loads with title "myFi", no console errors.
- [ ] **Step 2:** `just test && just e2e`. Expected: FAIL.
- [ ] **Step 3:** Implement. Wire `web.Build` (sub-FS `build`) into `cmd/myfi`.
- [ ] **Step 4:** `just check && just e2e`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(web): SvelteKit app served by the Go server`.

### Task 21: Design tokens, layout, and money formatting

**Files:** Create `web/src/lib/tokens.ts`, `web/src/lib/tokens.test.ts`, `web/src/app.css`, `web/src/lib/theme.ts`, `web/src/lib/theme.test.ts`, `web/src/lib/money.ts`, `web/src/lib/money.test.ts`, `web/src/lib/months.ts`, `web/src/lib/months.test.ts`, `web/src/lib/components/` (`AppShell.svelte`, `TabBar.svelte`, `Sidebar.svelte`, `Card.svelte`, `Button.svelte`, `Skeleton.svelte`, `Avatar.svelte`, `Field.svelte`)

**Interfaces:**
- Produces:
  ```ts
  export const themes: { dark: Tokens; light: Tokens } // bg, surface, surface2, border, text, muted, accent, onAccent, attention
  export function contrast(a: string, b: string): number
  export type ThemeChoice = 'system' | 'dark' | 'light'
  export function resolveTheme(choice: ThemeChoice, prefersLight: boolean): 'dark' | 'light' // system: light only when the device prefers light
  export function loadThemeChoice(): ThemeChoice; export function saveThemeChoice(c: ThemeChoice): void // localStorage 'myfi.theme'
  export function formatCents(c: number): string   // 523400 -> "$5,234"; 21250 -> "$212.50"; -1 -> "-$0.01"
  export function parseDollars(s: string): { cents: number } | { error: string }
  export function formatBp(bp: number): string     // 5000 -> "50%"; 3333 -> "33.33%"
  export function parsePercent(s: string): { bp: number } | { error: string }
  export function monthLabel(m: string): string    // "2026-11" -> "November 2026"
  ```
  Token values: dark `bg #111827, surface #1f2937, surface2 #374151, border #374151, text #f3f4f6, muted #9ca3af, accent #818cf8, onAccent #111827, attention #f59e0b`; light `bg #f9fafb, surface #ffffff, surface2 #f3f4f6, border #e5e7eb, text #111827, muted #6b7280, accent #4f46e5, onAccent #ffffff, attention #b45309`. CSS custom properties from the tokens; `--radius: 8px`; spacing 4/8/16/24/32; type 12/14/16/20/24 at weights 400/600/700; font `Inter, system-ui, -apple-system, "Segoe UI", sans-serif` (no font download). `AppShell`: bottom `TabBar` (Splits, Add, History, Profile) under 768 px, `Sidebar` (Splits, History, Profile, then the person's groups) at 768 px and up, as in the mockup.

- [ ] **Step 1: Write the failing tests:**
  - `tokens.test.ts`: for both themes, `text`, `muted`, `accent`, `attention` on `bg` and on `surface`, and `onAccent` on `accent`, each `>= 4.5`.
  - `money.test.ts` `parseDollars`: `"5000"`→500000, `"$1,234.5"`→123450, `"1234."`→123400, `" 12 "`→1200, `".5"`→50, `"0.01"`→1; errors for `""`, `"-3"`, `"1.234"`, `"1e3"`, `"12,34"`, `"0"`, `"1000000000"` (over the maximum), `"abc"`. `formatCents` cases above plus `100000000` → `"$1,000,000"`. `parsePercent`: `"50"`→5000, `"33.33"`→3333, errors for `"33.333"`, `"101"`, `"-1"`.
  - `theme.test.ts`: `resolveTheme('system', false)` is dark, `('system', true)` light, explicit choices win.
- [ ] **Step 2:** `just test-web`. Expected: FAIL.
- [ ] **Step 3:** Implement. Parsing works on the digit string only: no `Number()` or `parseFloat` on a money string.
- [ ] **Step 4:** `just test-web && just lint`. Expected: PASS.
- [ ] **Step 5:** Commit: `feat(web): design tokens, app shell, and money formatting`.

### Task 22: Landing, no access, and Profile

**Files:** Create `web/src/routes/+page.svelte` (landing), `web/src/routes/no-access/+page.svelte`, `web/src/routes/profile/+page.svelte`, `web/src/lib/session.ts`, `web/e2e/signin.spec.ts`, `web/e2e/helpers.ts`

**Interfaces:**
- Produces: `helpers.ts` `signIn(page, user: 'Jordan'|'Casey'|'Riley'|'Admin Avery'|'Outsider')` clicks through the fake provider. `session.ts` `loadMe(): Promise<Me>` (cached for the page's life), `signOut(): Promise<void>` (POST `/auth/logout`, then Task 29's cache clear, then go to `/`).
  Landing (calls `/me` without `call`, so a 401 does not redirect): signed out shows "myFi" and a "Sign in" button to `/auth/login`; signed in as a person goes to `/splits`; as an admin to `/admin`. No access: "You don't have access to myFi. Ask the person who runs it to add you." and a "Sign in with another account" button. Profile: picture or initials, name, the person's groups (link to each group's settings), theme choice (System, Dark, Light), Help link, Sign out.

- [ ] **Step 1: Write the failing e2e tests:** `person lands on splits`; `outsider sees no access`; `admin lands on admin`; `theme override persists after reload`; `sign out returns to landing`.
- [ ] **Step 2 to 5:** `just e2e` fails, implement, passes, commit `feat(web): landing, no-access, and profile pages`.

### Task 23: Splits screen

**Files:** Create `web/src/routes/splits/+page.svelte`, `web/src/lib/components/SettlementCard.svelte`, `web/src/lib/components/BillRow.svelte`, `web/src/lib/components/MonthPicker.svelte`, `web/src/lib/components/GroupPicker.svelte`, `web/e2e/splits.spec.ts`

**Interfaces:**
- Consumes: `GET /groups`, `GET /groups/{id}/months`, `GET /groups/{id}/months/{month}`, `POST .../settle`.
- Produces: route `/splits?group=<id>&month=<YYYY-MM>`; defaults to the first group and its `currentMonth`. No groups: a card "Create a group to start splitting bills" with a button to `/groups/new` (Task 25).
  Layout follows the mockup: header (group name, month label, month pill opening `MonthPicker`); `SettlementCard` ("To settle November", one line per transfer "Jordan pays Casey $2,394" with avatars, each member's paid / share, "Mark November settled" button, or "November is settled" with the recorded transfers, or the `SettleBlocker` text with the button hidden); "Shared bills" with "Add bill"; `BillRow` per bill (payer avatar, payee, type, split, date, amount; expected amount and the `+$32` difference in the attention color; comment with the attention left border; "Overdue" label for overdue bills; tap opens `/bills/<id>`). Desktop shows the bill table from the mockup. Skeletons while loading. Mark settled opens a confirm dialog listing overdue bills first ("These move to December") and the transfers, then POSTs with the view's `version`; a 409 reloads the view and shows "Something changed. Check the new amounts." 

- [ ] **Step 1: Write the failing e2e tests** (seed through the API in `beforeEach` as Jordan and Casey): `shows the spec example settlement` (text `Jordan pays Casey $2,394`, `$5,212 / $7,606`); `difference and comment shown in attention color` (computed color equals the theme's attention); `settle moves overdue bills and locks the month`; `stale settle shows the changed message` (Casey adds a bill through the API after Jordan's page loaded); `skeleton shows while loading` (route delayed).
- [ ] **Step 2 to 5:** fail, implement, pass on all four projects, commit `feat(web): splits screen with settlement card`.

### Task 24: Add and edit bill

**Files:** Create `web/src/routes/add/+page.svelte`, `web/src/routes/bills/[id]/+page.svelte`, `web/src/lib/components/BillForm.svelte`, `web/src/lib/components/PortionsEditor.svelte`, `web/src/lib/billForm.ts`, `web/src/lib/billForm.test.ts`, `web/e2e/bills.spec.ts`

**Interfaces:**
- Consumes: bill, bill type, and recurring endpoints; `parseDollars`, `parsePercent`.
- Produces: `billForm.ts` `defaults(me: Me, group: Group, types: BillType[]): FormState` (today in the install time zone, payer = me, first active type by use count) and `validate(s: FormState): Record<string,string>` (field messages). Add bill fields in order: amount (numeric keyboard, `inputmode="decimal"`), payee, bill type, paid by, date, comment, and "Change split for this bill" revealing `PortionsEditor` (one percent field per member, live total, must reach 100%). Save shows a loading state and returns to the bill's month on `/splits`. Edit bill: same form; for an expected bill shows "Expected $180" and the actual amount field; after saving an actual that differs, offers "Use $212 as the expected amount from now on?" with Yes (PUT recurring) and No. Delete with a confirm. A settled month's bill shows read-only with "November is settled. Reopen it in History to change this bill." 

- [ ] **Step 1: Write the failing tests:** Vitest `defaults` picks the most used type; `validate` rejects portions not totaling 100% and bad amounts. E2e: `add bill on phone in four taps after amount` (amount, payee, Save; lands on splits with the bill); `override split for one bill`; `record actual and accept new expected amount`; `settled bill is read-only`.
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(web): add and edit bills`.

### Task 25: Group settings

**Files:** Create `web/src/routes/groups/new/+page.svelte`, `web/src/routes/groups/[id]/settings/+page.svelte`, `web/src/lib/components/MemberList.svelte`, `web/src/lib/components/BillTypeEditor.svelte`, `web/src/lib/components/RecurringEditor.svelte`, `web/e2e/groups.spec.ts`

**Interfaces:**
- Consumes: group, people, bill type, and recurring endpoints.
- Produces: New group: name field, Create, then settings. Settings sections: name; members (add from `GET /people` not already in the group, up to 4; remove with confirm; a 409 shows the server's reason); bill types (name and a percent per member; archive); recurring bills (type, payee, usual payer, expected amount, day of month 1 to 31 with the note "Months without this day use their last day", start month; stop). Reached from the group name on the Splits header and from Profile.

- [ ] **Step 1: Write the failing e2e tests:** `create group, add Casey, add Mortgage 50/50, add recurring mortgage`; `new member shows 0% and a prompt to update bill types`; `remove blocked member shows reason`.
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(web): group settings`.

### Task 26: History screen

**Files:** Create `web/src/routes/history/+page.svelte`, `web/src/lib/historyText.ts`, `web/src/lib/historyText.test.ts`, `web/e2e/history.spec.ts`

**Interfaces:**
- Consumes: `GET /groups/{id}/months`, `GET /groups/{id}/history`, `POST .../reopen`.
- Produces: `historyText(e: HistoryEntry, names: Map<number,string>): { title: string; changes: string[] }` (for example "Casey changed Electric" with `Amount $180 to $212`; `null` actor reads "Recurring bill"). Screen: settled months list (month, settled by and when, transfers; "Reopen" on the latest only, with confirm), then change history with "Load more".

- [ ] **Step 1: Write the failing tests:** Vitest `historyText` for each kind and a field-by-field diff; e2e `reopen latest month` and `older months have no reopen button`.
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(web): history screen`.

### Task 27: Admin pages

**Files:** Create `web/src/routes/admin/+layout.svelte`, `web/src/routes/admin/+page.svelte` (people), `web/src/routes/admin/health/+page.svelte`, `web/src/routes/admin/log/+page.svelte`, `web/e2e/admin.spec.ts`

**Interfaces:**
- Consumes: Task 19 endpoints.
- Produces: an admin shell (no finance tabs) with People, Health, Log, Sign out, and the notice "This is an administrator login. To use your own finances, sign in with your family account." People: name, sign-in ID, last sign-in, groups, actions Relink (asks for the new sign-in ID), Remove access, Restore access, each with confirm. Health: version, database status. Log: newest first, Load more.

- [ ] **Step 1: Write the failing e2e tests:** `admin removes and restores access` (Riley's next sign-in shows no access, then works); `admin pages show no amounts` (no `$` on any admin page); `person visiting /admin sees not found`.
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(web): admin pages`.

### Task 28: Help pages

**Files:** Create `web/src/routes/help/+page.svelte` and one route per topic under `web/src/routes/help/`, `web/e2e/help.spec.ts`

**Interfaces:**
- Produces: topics and the facts each must state, in plain language for family members:
  - `install`: add myFi to the home screen on iPhone and Android; it opens full screen.
  - `bills`: add a bill, change the split for one bill, edit or delete a bill, every change is recorded with who made it.
  - `splitting`: bill types and their default percentages; when cents don't divide evenly, the extra cent goes to whoever's share was closest to rounding up, and the same bill always splits the same way.
  - `expected`: recurring bills, expected and actual amounts, the comment for a difference, overdue bills.
  - `settling`: what the transfers mean, paying outside the app, marking a month settled, settled months are locked, reopening the latest month.
  - `offline`: what works without a connection and what does not.
  Linked from Profile. No emoji, no em-dashes, short sentences.

- [ ] **Step 1: Write the failing e2e test:** every help link from `/help` opens a page with an `h1`; no page contains an em-dash or an emoji (regex over `document.body.innerText`).
- [ ] **Step 2 to 5:** fail, implement, pass, commit `docs(web): help pages for family members`.

### Task 29: Installable app and offline reading

**Files:** Create `web/static/manifest.webmanifest`, `web/static/icon.svg`, `web/static/icon-192.png`, `web/static/icon-512.png`, `web/static/icon-maskable-512.png`, `web/static/apple-touch-icon.png`, `web/src/service-worker.ts`, `web/src/lib/offline.ts`, `web/src/lib/components/OfflineBanner.svelte`, `web/e2e/offline.spec.ts`
- Modify: `web/src/app.html` (title "myFi", description "Shared bills for one family, settled monthly.", theme-color per scheme, manifest and icon links), `web/src/lib/session.ts`

**Interfaces:**
- Produces: manifest `name "myFi"`, `display "standalone"`, `background_color #111827`, `theme_color #111827`, `start_url "/splits"`. Icon: the letters "mF" in `#818cf8` on `#111827`, 8 px-equivalent radius; PNGs rendered with `resvg` and committed. Service worker: precache the build's assets; `GET /api/v1/*` is network-first, storing each successful response in cache `myfi-api` with its time; offline it returns the cached response with header `X-Myfi-Saved-At`. `offline.ts`: `savedAt` store set from that header; `online` store from `navigator.onLine` and events; `clearOfflineData()` deletes `myfi-api`. `OfflineBanner`: "You're offline. Showing what was saved at 3:42 PM. It may be out of date." Write buttons are disabled while offline with "Needs a connection". `signOut` calls `clearOfflineData()` before navigating.

- [ ] **Step 1: Write the failing e2e tests** (Chromium projects): `shows saved splits offline with banner`; `save is disabled offline`; `sign out clears offline data` (Jordan loads splits, signs out, goes offline, Casey's context on the same browser storage cannot read Jordan's cached month).
- [ ] **Step 2 to 5:** fail, implement, pass, commit `feat(web): installable app with offline reading`. Push branch `pages` after Milestone 3 merges.

---

## Milestone 5: Release

### Task 30: Container image and deployment docs

**Files:** Create `Dockerfile`, `.dockerignore`, `docs/deploy.md`. Modify `.github/workflows/ci.yml` (job `image`).

**Interfaces:**
- Produces: multi-stage `Dockerfile`: `node:24` builds `web/build` (`npm ci && npm run build`); `golang:1` builds with `CGO_ENABLED=0`, `-trimpath`, `-ldflags "-s -w -X github.com/ReignBock/myfi/internal/version.Version=${VERSION}"`; final stage `gcr.io/distroless/static-debian13:nonroot`, `USER nonroot`, `EXPOSE 8080`, `ENTRYPOINT ["/myfi"]`. CI job `image` builds for `linux/amd64` with `docker/build-push-action@v6` (no push), then `nix develop -c trivy image --exit-code 1 --severity HIGH,CRITICAL --ignore-unfixed`. `docs/deploy.md` (steps only): every `MYFI_*` setting with default and meaning, the `_FILE` form, the OIDC client setup (redirect URL `<public URL>/auth/callback`, the API resource and its permission keys, user and admin groups), the reverse proxy requirement, health endpoints, image tags, and backup and restore with `pg_dump -Fc` and `pg_restore --clean`.

- [ ] **Step 1:** Write `TestDeployDocListsEverySetting` in `internal/config`: every variable `Load` reads appears in `docs/deploy.md`. Run it. Expected: FAIL.
- [ ] **Step 2:** Write the Dockerfile and docs.
- [ ] **Step 3:** `just test`. Expected: PASS. Push the branch; the CI `image` job builds the image and Trivy passes.
- [ ] **Step 4:** Commit: `build: container image and deployment guide`.

### Task 31: Security scanning and dependency updates

**Files:** Create `.github/workflows/codeql.yml`, `.github/dependabot.yml`, `.github/workflows/flake-update.yml`, `.github/workflows/pr-title.yml`

**Interfaces:**
- Produces: CodeQL for `go` and `javascript-typescript` on pull requests, `main`, and weekly. Dependabot weekly for `gomod` (`/`), `npm` (`/web`, ignoring `@playwright/test`, which follows the flake), `github-actions` (`/`), `docker` (`/`). `flake-update.yml`: weekly `DeterminateSystems/update-flake-lock` opening a PR; when it changes Playwright, the same PR bumps `@playwright/test` (the `check-playwright` step fails until it does). `pr-title.yml`: `amannn/action-semantic-pull-request@v5` requires Conventional Commit titles.

- [ ] **Step 1:** Push the branch; confirm in the PR that `check`, `e2e`, `image`, CodeQL, and the PR title check run and pass. Expected: all green.
- [ ] **Step 2:** Commit: `ci: CodeQL, Dependabot, flake updates, and PR title check`.

### Task 32: Claude Code skills

**Files:** Create `.claude/skills/money-rules/SKILL.md`, `.claude/skills/openapi-first/SKILL.md`, `.claude/skills/feature-end-to-end/SKILL.md`, `.claude/skills/SOURCES.md`, and one directory per adopted external skill.

**Interfaces:**
- Produces: the tools used most in Tasks 1 to 31: Go tests, golangci-lint, Svelte, Playwright, goose migrations, oapi-codegen, the Nix flake, GitHub Actions, the release process. For each, look for a skill published by the tool's maintainers or by Anthropic; read it in full; adopt it only then, recording source URL, version or commit, and date in `SOURCES.md`. Where none exists and the tool needs project-specific guidance, write a project skill. Always write the three project skills: `money-rules` (D2, D3, D4, integer cents, basis points, where the tests live, "tests before screens"), `openapi-first` (edit `api/openapi.yaml`, `just gen`, implement the strict handler, `just gen-check`), `feature-end-to-end` (the Milestone 3 cycle, then the page, Vitest, and e2e on four projects).

- [ ] **Step 1:** Survey and record findings in `SOURCES.md`, including tools with no reputable skill.
- [ ] **Step 2:** Write the project skills. Each `SKILL.md` has `name` and a `description` that says when to use it.
- [ ] **Step 3:** Commit: `docs: Claude Code skills for myFi`.

### Task 33: Releases, repository files, and owner settings

**Files:** Create `.releaserc.json`, `.github/workflows/release.yml`, `README.md`, `CONTRIBUTING.md`, `SECURITY.md`. Modify `CLAUDE.md` (commands, package map, money rules pointer; status: first version built).

**Interfaces:**
- Produces: `release.yml` on push to `main` after `ci` succeeds (`workflow_run`): `nix develop -c npx --yes semantic-release` with `.releaserc.json` plugins `commit-analyzer`, `release-notes-generator`, `github` (no npm publish); when a release is made, build and push `ghcr.io/reignbock/myfi` with `docker/metadata-action@v5` tags `{{version}}`, `{{major}}.{{minor}}`, `{{major}}`, `latest`, and `VERSION` build arg; build API docs with `redocly build-docs api/openapi.yaml` and publish with `actions/deploy-pages@v4`. `README.md`: what myFi does, running it (image, settings link to `docs/deploy.md`, OIDC requirements), API docs link. `CONTRIBUTING.md`: install Nix with flakes and direnv, `direnv allow`, the Commands table, Conventional Commit titles. `SECURITY.md`: report privately through GitHub's private vulnerability reporting.

- [ ] **Step 1:** Run `nix develop -c npx --yes semantic-release --dry-run --no-ci` locally on the branch. Expected: it computes the next version without errors.
- [ ] **Step 2:** Commit: `ci: automated releases, images, and API docs`. Push branch `release` after Milestone 4 merges.
- [ ] **Step 3 (owner, in GitHub settings):** allow squash merging only, with the PR title as the commit message; add a ruleset on `main` requiring pull requests and the checks `check`, `e2e`, `image`, `CodeQL`, and the PR title check; turn on secret scanning with push protection, Dependabot alerts, and private vulnerability reporting; set Pages to deploy from GitHub Actions; allow Actions to create pull requests (for the flake update).
- [ ] **Step 4:** After merge, confirm the release: a `v1.0.0` GitHub release, image tags `1.0.0`, `1.0`, `1`, `latest`, and the API docs page. Expected: all four tags listed on the package page.
