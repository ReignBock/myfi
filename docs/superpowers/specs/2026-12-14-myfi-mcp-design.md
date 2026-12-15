# myFi MCP server design

Date: 2026-12-14. Builds on `2026-12-11-myfi-design.md` (the first design) and `2026-12-12-myfi-bank-sync-design.md` (phase 2). Everything in those still holds unless this document changes it. Section 10 lists the changes.

Items marked **(Claude's call)** or **(builder's call)** were not decided by the owner. Everything else is an owner decision.

## 1. Intent

Setting up myFi means typing in a lot of detail. For each loan or card that means the kind, the balance, the rate, the payment, the due day, and each 0% promotion with its end date and the rate after it. That detail is already written in the loan agreement or the card terms.

The owner wants an AI to do that typing. The owner gives the document to an AI on their own computer. The AI reads it and creates the account in myFi with its details.

The documents are sensitive, so the owner runs Claude Code with a local model. The document never leaves the owner's computer. myFi receives only the values the AI enters, the same values the person would type.

**Why now.** The owner moved the MCP server ahead of phases 3 to 7 (owner decision, 2026-12-14). Every feature built after it ships with its API and its MCP tools together, so the AI can always do what the app can do.

## 2. Goals, non-goals, anti-goals

**Goals**

- A person connects Claude Code to myFi and asks it to create an account from a loan or card document. The account appears with its details, promotions, and starting balance.
- With changes allowed, the AI can do everything the person can do in the app: bills, groups, settling, accounts, links, suggestions, sharing, and finance days.
- Each person decides, in Profile, whether their AI may connect at all, and whether it may change anything or only read.
- History shows which changes the AI made.
- From this phase on, every new API operation has its MCP tool in the same change, and CI fails when one is missing.

**Non-goals**

- myFi does not receive, store, or read documents. The AI reads the document on the person's computer.
- No AI model inside myFi. myFi does not run or call any model.
- No administrator access through MCP. Administrators have no financial data (first design section 6).
- No support work for specific AI apps beyond Claude Code. Any MCP client that follows the spec and the provider's allowlist works, but Claude Code is the one tested.

**Anti-goals** (failure even if it works)

- A second path into the data. Every tool goes through the same rights checks, validation, money rules, and history as the API.
- An AI that can change things the person did not allow. With changes off, the AI cannot change anything, by any tool.
- A tool list so long or so vague that a local model calls the wrong tool or sends amounts in the wrong unit.

## 3. How the person uses it

1. In myFi, the person opens Profile, finds **AI access**, and turns on **Allow AI access**. To let the AI make changes, they also turn on **Allow changes**.
2. On their computer, they add myFi to Claude Code as a remote MCP server: `claude mcp add --transport http myfi https://<myfi address>/mcp`.
3. On first use, Claude Code opens the browser. The person signs in through the family's sign-in service and approves the access.
4. The person gives Claude Code a loan document and asks it to add the loan. The AI reads the document, shows the values it found, and creates the account.
5. The new account shows on Overview. Its history says it was added through the AI.

The help pages and the user guide get a page for this, "Connect an AI app", with these steps (Claude's call).

## 4. The switches

Both switches live in Profile under **AI access**. Each person has their own. (Owner decision; the section and switch names are Claude's call.)

- **Allow AI access**, off until the person turns it on. While it is off, myFi refuses every MCP request made with that person's token, with a message that says to turn it on in Profile.
- **Allow changes**, off until the person turns it on, and shown only while AI access is on. While it is off, the AI can only read. Tools that change anything are not listed and are refused if called.
- A switch change takes effect on the next MCP request. myFi reads the switches on every request, so it never waits for a token to expire (Claude's call).
- Turning AI access off does not delete anything. Turning it on again restores the earlier Allow changes setting (Claude's call).
- The switches are changed only in the app, never through MCP or a token (Claude's call). An AI cannot grant itself access.
- The switches govern MCP only. API tokens from the device code flow (first design section 6) keep working as before (Claude's call). Section 9 explains why.

## 5. Sign-in and authorization

This follows the current MCP specification, revision 2026-07-28, and the first design's "Required standards".

- myFi serves MCP over Streamable HTTP at `/mcp`, on the same port and address as the app.
- myFi publishes OAuth 2.0 Protected Resource Metadata (RFC 9728) for `/mcp`. It names the OIDC provider as the authorization server and lists the scopes the tools need. An unauthenticated request gets `401` with a `WWW-Authenticate` header that points at the metadata.
- Clients register through Client ID Metadata Documents. Claude Code uses its own metadata document and a loopback redirect. The owner turns on CIMD in Pocket ID and adds Claude Code's client URL to the allowlist (first design section 6). myFi does not offer Dynamic Client Registration.

  **Note (2026-12-15):** the build uses the fallback below, one pre-registered public client, not CIMD (budgeting design section 11). `docs/deploy.md` already gives those steps.

- **Gate before the MCP work.** The first plan task confirms with the owner's Pocket ID that a CIMD client gets a JWT whose `aud` is the MCP resource and whose `scope` holds the permission keys. If Pocket ID grants API permissions only to clients registered ahead of time, the fallback is one pre-registered public client for MCP, which Claude Code names with `claude mcp add --client-id` (Claude's call). Only the sign-in step, the `claude mcp add` command, and the deploy steps change. Everything else in this design stays.
- The token is a JWT access token. myFi checks it the same way as API tokens: signature against the provider's keys, `iss`, `aud`, `exp`, and the permission keys. Its audience is the MCP resource. That is the canonical `/mcp` URL that MCP clients send as `resource` (builder's call: a new setting, or one derived from `MYFI_PUBLIC_URL`).
- The token always acts as one person and sees exactly what they see. Groups are checked as for any sign-in, so a person removed from the user groups or by an administrator loses MCP access too.
- An administrator login gets `403` from `/mcp`.
- Permission keys: MCP reuses `read:splits`, `write:splits`, `read:accounts`, and `write:accounts` (Claude's call). A write tool needs both the write key and Allow changes. Either one alone is not enough.

## 6. Tools

The tool list is designed for a local model: few tools, plain names, and descriptions that say exactly what each one does and what units it takes.

- **Coverage.** Together, the tools can do everything the API can do for a person. Each tool calls the same service functions the API handlers call. Tools never write SQL of their own (Claude's call).
- **Setup first.** One tool creates a manual account with everything a document gives in a single call: name, kind, starting balance and its date, details (due day, rate, payment, term, promotion fields), and promotions inside a card. Creating a loan from a document must not take a chain of calls (Claude's call). The API gains the same operation, so the tool is not a hidden path. It runs in one database transaction: if any part is refused, nothing is created, and the error names the part (Claude's call).
- **Read before write.** Read tools return the IDs that write tools take, with names beside them, so the model can say what it is about to change.
- **Money in tools.** Tools take and return amounts as decimal dollar strings such as `"1234.56"`, and rates as percent strings such as `"12.99"`. myFi parses them exactly to cents and basis points, with the same rules as the pages. Tools never use floating point. A value with more than 2 decimals for dollars, or more than 2 for a percent, is refused with a message that says why (Claude's call). Each tool description says which way the sign goes.
- **Errors.** A refused call returns the same message the API gives, in plain words, so the model can fix the input and retry. Validation errors name the field.
- **Hints.** Read tools are marked read-only. Tools that delete or settle are marked destructive, so the AI app can ask the person before calling them.
- **Grouping and naming** are the builder's call, within the rules above. A target of about 25 tools or fewer.

## 7. History

- Every change made through MCP shows in history, including changes that history does not record today (owner decision, 2026-12-14). Each record carries the person and a mark that it came through the AI (owner decision).
- Today history records bills, settled and reopened months, and account changes. This phase adds records for the rest, whether the change came from the app or the AI, so history stays one record of what happened (Claude's call):
  - Groups: creating and renaming a group, adding and removing members, bill types, and recurring bills. These show under Changes in the group's History, like bills.
  - Accounts: auto-confirm turned on or off, and comments added. These show in the account's History.
  - Finance days and AI access, which belong to one person: shown in one Changes list at the bottom of Profile (plan decision M11 moved this from a short history under Finance days, because AI access changes belong in the same list).
- Accepting or rejecting a suggestion already records the link it makes. A rejection adds a record too (Claude's call).
- History screens show the mark next to the person's name, for example "Jordan (AI)" (Claude's call on wording).
- The mark is set by the server from how the request arrived, never from anything the AI sends.
- The admin log is unchanged, since administrators have no MCP access.

## 8. Building future features

- Every new API operation for people ships with its MCP tool, or is listed with a reason in one file of operations that MCP leaves out (Claude's call). CI fails when an operation is in neither.
- The feature-end-to-end and openapi-first skills gain an MCP step in their order of work.
- Each tool gets tests: rights, the switches, history marking, and amount parsing.

## 9. Security

- The switches are checked on the server for every request. Hiding tools is a convenience, not the control.
- A token for MCP and a token for the API are separate audiences. A token for one is refused by the other.
- Device code API tokens skip the switches on purpose. The switches control an AI app the person connects through the browser. A person who mints an API token by hand has made that choice themselves. Making the switches cover API tokens too is a later choice (Claude's call).
- Bank access URLs and setup tokens never pass through MCP. Connecting and disconnecting a bank stay in the app (Claude's call): the setup token is a credential that should not go through an AI, and undoing a disconnect needs a new setup token. The AI can list connections and use Sync now.
- Rate limits are the builder's call. They must not get in the way of a setup session that makes a few dozen calls in a minute.

## 10. Changes to the earlier designs

- First design section 8 (phases): the MCP server moves from phase 8 to phase 3. Budgeting, finance day review, expected versus actual, loans, and savings become phases 4 to 8. Notifications stay last.
- First design section 6 (MCP server): the switches in section 4 and the history mark in section 7 are added.
- History (first design section 5, phase 2 design section 6): it gains the records listed in section 7 for groups, members, bill types, recurring bills, auto-confirm, comments, finance days, and rejected suggestions.
- First design section 10 (checks): CI gains the MCP coverage check from section 8.
- Deployment contract (first design section 9): no new required settings beyond the MCP audience, if the builder chooses a setting. `docs/deploy.md` gains the provider steps: turn on CIMD, allowlist Claude Code, and register the MCP resource with its permission keys.

  **Note (2026-12-15):** the build uses one pre-registered public client, not CIMD (budgeting design section 11). `docs/deploy.md` already gives those steps.

## 11. Left to the builder

- The MCP Go library, or a hand-written handler. The official Go SDK is the default choice.
- How the MCP audience is configured (section 5).
- Tool names, grouping, and exact descriptions (section 6).
- Where the switches and the history mark are stored.
- Rate limits (section 9).
- How the Pocket ID steps are checked before the MCP work starts, as phase 1 did for the APIs feature.
