---
name: openapi-first
description: Use when adding or changing an API operation, request or response field, status code, or access rule in myFi. The OpenAPI file is the contract; this gives the order of work, the security and tag rules the route guard enforces, and the error conventions.
---

# OpenAPI first

Follow this order for every API change.

## Order of work

1. Edit `api/openapi.yaml`: path, operation, schemas, responses.
2. Run `just gen`. It writes `internal/api/gen/api.gen.go` (oapi-codegen, config `api/oapi-codegen.yaml`) and `web/src/lib/api/schema.d.ts` (openapi-typescript). Never edit either file manually.
3. Write failing tests in `internal/api/*_test.go` with `internal/api/apitest`.
4. Implement the method on `*Server` in `internal/api/<area>.go`. It satisfies `gen.StrictServerInterface`.
5. Run `just test`, then `just gen-check`, and commit the generated files with the change.

6. Add the MCP tool: list the operation ID in a tool's `Ops` in `internal/mcp`, or add it to `Excluded` in `internal/mcp/excluded.go` with a reason. `TestEveryOperationHasAToolOrAReason` fails without one of them.

## Operation rules (`loadPolicies` in `internal/api/server.go`)

The route guard reads each operation's tags and security from the embedded spec. It fails closed: the server panics at start on a bad operation.

- Every operation not tagged `admin` or `auth` lists `security` explicitly. Never use `security: []` or an empty requirement.
- List `bearer` at most once per operation.
- An operation not tagged `admin` or `common` is for a person only. The guard never reads the `splits` tag; tag such operations `splits` for the docs. Reads list `bearer: [read:splits]`; changes list `bearer: [write:splits]`. Also list `session: []`.
- Bank accounts, sync, links and the overview are tagged `accounts`: reads list `bearer: [read:accounts]`, changes `bearer: [write:accounts]`, and `session: []`. `TestAccountsPolicies` checks this.
- Tag `common`: a person or an administrator (for example `GET /me`).
- Tag `admin`: an administrator cookie session only. List `session: []` and no `bearer`.
- Tag `auth`: browser redirects served by `internal/auth`. oapi-codegen excludes them; they get no handler here.
- Write `operationId` in camelCase. The Go method is the same name in PascalCase.

## Status codes

- No principal: the guard answers 401 before the request is parsed.
- Wrong kind of account, or a token without the scope: 403.
- A request that does not parse: 400.
- A group the caller is not in answers 404, the same as a missing one. Return `splits.ErrNotFound`; never 403.
- An unknown path, or a known path with a method it lacks: 404, never 405.
- `serviceError` in `internal/api/errors.go` maps the errors of the services `internal/splits`, `internal/admin` and `internal/accounts`. `ErrNotFound` becomes 404. `*ValidationError{Field, Message}` (for example `*splits.ValidationError`) becomes 422 with `field`. `*ConflictError{Reason}` (for example `*splits.ConflictError`) becomes 409. Any other error is logged and answers 500 with no detail.
- `internal/accounts` adds two: `ErrForbidden` (an account the caller can see, with rights too low) is 403, and `*SyncLimitError` is 409 with `nextAllowed`.
- No response schema may hold a credential: `TestNoSecretInAnyResponse` walks every response for names like `token` or `url`.
- Every error body is an RFC 9457 problem (`Problem` schema). List each possible status under `responses` with `$ref: "#/components/responses/Problem"`.

## Handlers

- Handlers only translate. The service in `internal/splits` (or `internal/admin`) owns the data and the rules.
- Get the acting person with `actor(ctx)` (`internal/api/groups.go`), call the service, and return its error unchanged.
- Map generated types to service types in small `to...`/`from...` functions, as in `internal/api/billtypes.go`.
- Do not add `Cache-Control` to API answers. The service worker relies on that for offline reading.

## Tests that guard the contract

- `internal/api/policy_test.go` checks that every generated operation has a policy and that an anonymous request gets 401 on every operation. New operations are covered automatically.
- In `apitest`, use `e.As(person)`, `e.AsToken(person, scopes...)`, `e.AsAdmin()`, and `e.Anonymous()` to test each access rule.

## Commands

```sh
just gen        # regenerate Go and TypeScript from api/openapi.yaml
just gen-check  # fail when generated files differ from the spec
just lint       # includes Redocly lint of api/openapi.yaml
```
