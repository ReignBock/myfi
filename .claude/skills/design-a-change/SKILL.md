---
name: design-a-change
description: Use when starting any myFi feature, redesign or fix that changes what the app does or shows, when the owner gives a list of review notes, or when a question about how the app should behave is not answered by the code. Covers what to decide alone, what to ask, and what must be true before a change is called done.
---

# Design a change

The owner decides what the family needs. You decide how it is built and how it looks, and you give the reason.

## Take the request

- Text in backticks is exact: its words, capitals and punctuation.
- A list of notes is a list of tasks. Do the clear ones now and report on each. Put proposals and questions at the end of the same report.
- Do what was asked and nothing near it. If something else looks wrong, say so in the report and leave it.
- "Why is this here?" is a question. Answer it, then propose the fix.
- When a request rests on a mistake, say what is mistaken and build what was meant.
- When the owner says something is confusing, the design is wrong, not the reader.

## Decide or ask

| It is about | Do |
| --- | --- |
| Layout, colour, spacing, component, icon | Decide. Give the reason in a line. |
| What the code or `docs/design.md` already answers | Look it up. |
| An item marked (open) in `docs/design.md` | Decide, and update the file. |
| An owner decision in `docs/design.md`, a money rule, an owner term | Ask before changing it. |
| What the family does or wants to see | Ask. |

Ask one question at a time: the one that blocks the design. State the rest as assumptions with your default. Name the account, the screen and the amount it is about, and give your recommendation. Do not ask the owner to choose between visual details.

**A small change** keeps the same information on the same screen, with no new setting and no new stored data. Build it, then show it. **Anything else:** describe the design first, or show a mockup, and build after "build it this way".

## Rules for new behaviour

Check a new feature against each of these before you propose it:

1. **The bank is right.** Synced data is never edited. Anything myFi or a person guessed gives way when the bank's own transaction arrives.
2. **Count money once.** When two records may be the same money, link them. Test the case where the bank's record arrives later.
3. **Link what is certain, ask about the rest, and undo everything.** A person never confirms what is within 1%.
4. **Include synced accounts.** A choice of accounts lists every account that fits. A synced one gets an expected transaction.
5. **Put what waits in one place.** Something that needs a person is an alert or a warning in the server's attention list. Its button opens the exact control.
6. **People differ.** When a habit is the owner's own, make it a setting on that account, and propose the default with your reason. Do not build it in.
7. **Save typing.** Offer the amount, the date and the account myFi already knows. A job done every finance day should take one tap.
8. **Bills round down, pay rounds up** to a finance day.
9. **History belongs to its place.** A new recorded action gets its text in `historyText.ts` and shows where it was made. The sidebar's History shows everything.
10. **No advice and no invented certainty.** An estimate is tagged as one.
11. **The API and AI apps get it too.** Each new operation has an MCP tool or a reason in `internal/mcp/excluded.go`.

## Build it

1. Read `screen-design` and `ui-conventions` for anything visible, `money-rules` for any amount, `openapi-first` for the API, and `feature-end-to-end` for the order of work.
2. Write the money tests before the screen.
3. Change the words everywhere at once: pages, tips, `docs/user` (the in-app help comes from it), API descriptions, MCP text.
4. Update `docs/design.md` when a decision in it changes. Add a new owner term to `ui-conventions`.
5. Remove what the change replaces in the same commit: code, tests, wording, and any mention of how it was before.

## Check it

- Run it on realistic data: `just demo`, then sign in as Jordan. `just demo-reset` replaces the data, so ask first when someone has been using it.
- Try the case the owner will try: a synced account, a shared account, a card with a promotion, nothing set up yet.
- Take full-page screenshots at 1920x1080, then 390x844. Do not save anything in the owner's data while looking.
- Restart the app after a server, API or migration change. Check that the page serves the new text before you say it is live.
- Run `just check` and `just e2e`.

## Hand it over

- One commit per change, with a Conventional Commit title. During a design review the commits collect on one branch, unpushed, until the owner says the design is done. Then it is one pull request.
- Report what changed, what you decided and why, and what you noticed but left alone. Say plainly when a check failed or was skipped.
- The repository is public. Use made-up names and amounts. Never write anything about the owner's home, family or finances.

## Mistakes seen before

| Mistake | Instead |
| --- | --- |
| Left synced accounts out of a list because they cannot be edited | List them and expect the bank's transaction |
| Fixed something the owner had only been told about | Fix what was asked, report the rest |
| Explained a confusing figure with a longer tip | Changed what the figure measures |
| Showed an amount as low because pay had not arrived | Counted expected pay and said so in the note |
| Added a second place to write notes next to comments | One place per purpose |
