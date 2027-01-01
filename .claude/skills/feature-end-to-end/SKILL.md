---
name: feature-end-to-end
description: Use when building a myFi feature that spans the database, the API, and a screen, or when adding or fixing an end-to-end (Playwright) test. Gives the order of work from migration to e2e and the rules of the e2e harness (four parallel projects on one database, one uniquely named group per test).
---

# A feature, end to end

Build in this order. Each step has its tests before the next step starts. Use the `openapi-first` skill for step 3 and the `money-rules` skill for any amount.

## Server

1. **Migration.** Add `internal/db/migrations/<next number>_<name>.sql`, five digits, starting with `-- +goose Up`. Write no `-- +goose Down`, and never edit a committed migration. Raise the expected version in `internal/db/migrate_test.go`. Add constraint tests to `internal/db/constraints_test.go` when the migration adds checks.
2. **Service.** Groups, bill types, split entries and settling are in `internal/splits`. Accounts, bills, finance days and links are in `internal/accounts` (bills in `bills*.go`). `internal/bills` holds the bill records, their schedule and their currency. Each is a `Service`, and only a service touches the tables.
   - Every request method takes `(ctx, actor money.PersonID, ...)`. Background jobs, such as making due dates, have no actor.
   - Wrap a write in `s.write(ctx, actor, groupID, func(tx pgx.Tx) error {...})`. It locks the group's `split_groups` row and checks membership, so writes to one group are serialized. A write that needs more locks the group first, then the bill, then the accounts.
   - Wrap a read in `s.read(...)`: one read-only REPEATABLE READ snapshot with the membership check. Use `s.snapshot(...)` when no group is involved.
   - In `internal/accounts`, use `s.writeAccount(ctx, actor, accountID, rights, fn)` and `s.readAccount(...)`. They check the actor's rights. Too few rights on a visible account is `accounts.ErrForbidden`.
   - Return `splits.ErrNotFound` (missing or not a member), `*splits.ValidationError` (422), or `*splits.ConflictError` (409).
   - Use the service clock and zone (`s.now`, `s.today()`, `s.thisMonth()`), never `time.Now()`.
   - Test it in `internal/splits/*_test.go` with `newFixture(t)` (`internal/splits/groups_test.go`): a fresh database from `testdb.New(t)` and a clock fixed at 2026-11-15 12:00 UTC.
3. **API.** Edit `api/openapi.yaml`, `just gen`, write `apitest` tests in `internal/api/*_test.go`, then the strict handler.
4. **MCP.** Give the new operation a tool in `internal/mcp`, or add it to `internal/mcp/excluded.go` with a reason. `TestEveryOperationHasAToolOrAReason` enforces it.
5. Run `just db` once, then `just test && just gen-check`.

## Pages

6. **Logic in a module.** Put parsing, validation, and formatting in `web/src/lib/<name>.ts` with `web/src/lib/<name>.test.ts` beside it (Vitest, Node environment). Run `just test-web`.
7. **Screen.** Read `screen-design` and `ui-conventions` first. Person routes live in `web/src/routes/(app)/`, administrator routes in `web/src/routes/admin/`, shared parts in `web/src/lib/components/`. Call the API through `api` and `call` from `#lib/api/client.ts`; never `fetch` an API path directly. Every async load shows a loading state (`Skeleton.svelte`) and an error state (`LoadFailed.svelte`).

## End to end (Playwright)

8. Add or extend a spec in `web/e2e/<area>.spec.ts`. Run `just e2e`.

Harness rules:

- Import `test` and `expect` from `./fixtures`, not from `@playwright/test`. The fixture fails a test on any console error or uncaught exception.
- Four projects run every spec in parallel: `phone-dark`, `phone-light`, `desktop-dark`, `desktop-light` (all Chromium). They share one database (`myfi_e2e`, recreated at each run by `scripts/e2e-server.sh`).
- So every test makes its own group. Use `seedGroup(page, browser, info, '<test name>')` from `./seed`; it appends the project name. A group made another way must also carry `info.project.name`.
- Never depend on data from another test. Assert only on what your own group holds.
- Add `test.afterEach(closeSeeds)` in a spec that uses `seedGroup` or `signInOther`.
- Sign in with `signIn(page, user)` from `./helpers`. Test users: `Jordan`, `Casey`, `Riley`, `Sam`, `Admin Avery`, `Outsider`.
- A test that changes one person's own data (a bank connection, finance days) signs in with `signInNew(page, info, '<test name>')`: a new family member named for the test, the project, and the retry. The fake Bridge on `simplefinURL` (`./constants`) hands out setup tokens at `GET /setup-token`, served from `web/e2e/simplefin-seed.json`.
- Seed through the API with `addBill`, `addMonthlyBill`, and `ok(...)` from `./seed`. Send `headers: origin` on unsafe requests.
- Skip a test on a project only when the behavior differs by layout: `test.skip(!info.project.name.startsWith('phone'), '<why>')`.
- `@playwright/test` must equal the flake's Playwright version. `just e2e` checks this with `scripts/check-playwright.sh`.

Run part of the suite, or read a failure:

```sh
cd web && npm exec --no -- playwright test e2e/bills.spec.ts --project=phone-dark
cd web && PW_TEST_HTML_REPORT_OPEN=never npm exec --no -- playwright test --reporter=html; npm exec --no -- playwright show-report
cd web && npm exec --no -- playwright trace open test-results/<test>/trace.zip
```

Traces are kept for failed tests only. Locally the reporter is `list`, so `show-report` needs the `--reporter=html` run first. In CI, a failed run uploads the `playwright-report` artifact with the HTML report and `web/test-results/`.

## Done

Run `just check` and `just e2e` before you commit.
