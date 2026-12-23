# myFi phase 4 design: budgeting and the finance day

Date: 2026-12-15. Builds on `2026-12-11-myfi-design.md` (the first design), `2026-12-12-myfi-bank-sync-design.md` (phase 2) and `2026-12-14-myfi-mcp-design.md` (phase 3). Everything in them still holds unless this document changes it. Section 11 lists the changes.

Marked **(Claude's call)** or **(builder's call)** where the owner did not decide. Everything else is an owner decision.

## 1. Intent

On each finance day the owner does three things today:

- Checks money in against money out for the month in the bank's app, as a gut check on whether they are spending too much.
- Confirms that myFi's predicted balances match the real accounts.
- Pays off every credit card that is not on a 0% promotion.

The bank's app sees one bank and no shared bills. Phase 4 puts the whole picture on one myFi screen: every account, shared bills included, against a spending amount the person sets. It also looks ahead: if the person keeps to their spending amount and their bills arrive as expected, where do their balances end up?

The owner saves for yearly bills by marking the money as going out on its date and spending less beforehand, not by moving money into savings buckets. The look-ahead serves that habit: a yearly bill shows on its date, and the lowest balance before it shows whether current spending leaves enough.

## 2. Goals, non-goals, anti-goals

**Goals**

- One finance-day screen per person, worked top to bottom as a checklist (section 6), with one budget panel for each group of accounts the person can see, grouped by who shares them (section 4).
- Each panel has a **spending amount** per finance-day period, and shows spending against it.
- Pay is entered as a **pay schedule**. myFi does not learn pay from deposits.
- **Expected expenses** for one-off and yearly bills, on their dates.
- A **look-ahead** of each panel's balances for months ahead, with the lowest point and its cause marked.
- Every new operation has an MCP tool or a reason it is left out (phase 3 design, section 8).

**Non-goals**

- No categories (owner decision). One spending amount is the whole budget. The first design's "categories for reports" is dropped.
- No detection of pay or recurring expenses from history (owner decision for pay; Claude's call for expenses, since expected expenses and recurring bills already cover them).
- No money set aside in buckets ahead of time (owner decision). Saving for a yearly bill is the look-ahead, not a reservation.
- No financial recommendations, as in the first design.
- No notifications. Everything shows inside the app.

**Anti-goals**

- Predicted balances that do not match the real accounts. The owner named this as what would make them stop trusting the screen. That is why confirming balances is the first step, and every predicted value stays labeled as predicted.
- Counting the same money twice: a transfer between the person's own accounts, a card payment, or paying back a share of a split bill counted as spending.
- A total that cannot be opened to the transactions behind it (phase 2 anti-goal, still binding).
- One person's private account or transaction shown to someone it was not shared with.

## 3. The finance-day period

- A **finance-day period** runs from one finance day up to the day before the person's next finance day. Finance days are the ones each person set in phase 2. Pay dates play no part in them.
- The screen for a finance day reviews the period that just ended and looks ahead from that day.
- Until a person sets finance days, the screen asks them to and shows nothing else (Claude's call).

## 4. The budget

> Note (2026-12-23): `2026-12-23-myfi-pay-matching-design.md` changes pay here: a deposit now links to the pay date it fits, and late pay keeps counting for 7 days. Pay is still entered, not learned.

> Note (2026-12-15): The phase 5 design, `2026-12-15-myfi-expected-vs-actual-design.md` (section 9), changes expected expenses here: a matching synced charge no longer only suggests a link, and step 3 of the finance day lists matches.

### Budget panels (owner decision)

A budget belongs to a group of accounts, grouped by who can see them:

- **Mine:** the person's accounts that are not shared with anyone.
- **One panel per set of people:** the accounts shared with exactly that set. Example: one panel for the accounts the owner shares with their spouse, and another for the account shared with the spouse and their child.
- Everyone who can see a panel's accounts sees the same panel on their own finance-day screen. The spouse sees both shared panels next to their own Mine panel.
- Anyone with edit rights on a panel's accounts can change its spending amount, pay, expected expenses and default paying account. People with view rights only see it (owner decision).
- An account moves to another panel when its sharing changes. Its pay sources and expected expenses move with it (Claude's call).
- Each viewer sees a shared panel with their own finance days, as phase 2 does for shared cards (Claude's call). A couple who share finances pick the same days, as phase 2 expects.

Each panel's budget is made of:

- **Pay schedule:** one or more pay sources, each with an amount, the account it arrives in, and a schedule: every week, every two weeks, twice a month on two given days, or monthly on a given day, from a start date (Claude's call on the schedule forms; builder's call to add others). Pay is expected, never assumed received. A synced deposit is not matched to it in this phase (Claude's call).
- **Spending amount:** one amount per finance-day period. It is the same every period until someone with edit rights changes it. A change applies from the current period on (Claude's call).
- **Bills:** what myFi already knows, not entered again:
  - Card, loan and promotion amounts due (phase 2).
  - The person's share of split bills, including recurring bills' expected bills (first design). A share belongs to the panel of the account that pays it: the linked transaction's account, or the account the person picks for that recurring bill, otherwise the person's Mine panel (Claude's call).
  - Expected expenses (below).
- **Expected expenses:** phase 2's expected transactions, extended with a repeat: none, monthly or yearly (Claude's call: one concept, not a second list). An expected transaction becomes the owner's "yearly bill": car insurance, $1,200, every August 2, from checking. Phase 2 already suggests a matching synced transaction for it; a repeating one moves to its next date once matched (Claude's call). One whose date passes unmatched stays listed as overdue on later finance days, like an uncovered amount due, until it is matched or the person marks it handled; the look-ahead keeps subtracting it (Claude's call).

**What counts as spending** (Claude's call on the rules, builder's call on recognizing transfers):

- Money out of the person's own accounts, and charges on their own cards, on the date of the purchase. A card purchase counts when it is made, not when the card is paid.
- Not spending: a transfer between the person's own accounts, a card, loan or promotion payment, a transaction linked to a split bill, a bill payment that matches an expected expense, and paying another person back for a share of a split bill.
- The person's share of each split bill counts once, as a bill, in the period of the bill's date, whoever paid it. Money in and out (step 2) and the look-ahead follow the cash instead: the payer of a split bill loses the full amount, and settlement transfers between people show as money in or out on their own (Claude's call, so predicted balances match the bank).
- A transaction from the person's own account that pays a split bill but is not linked to it is listed under step 2 for the person to link, like an unlinked transfer, so it is not counted as both spending and a share (Claude's call).
- Phase 2 already links transfers and payments. A transaction that looks like a transfer but is not linked is listed under step 2 for the person to mark, so it is never silently counted twice (builder's call on how it is detected).

**Whose spending:** in a shared panel, spending is everyone's spending from that panel's accounts. "Own accounts" in the rules above means the panel's accounts.

## 5. The look-ahead

- One look-ahead per panel. It starts from the panel's cash today: the checking and savings balances in the panel, confirmed or synced. A predicted manual balance is used and labeled as predicted.
- Adds pay on its dates. Subtracts bills on their due dates and expected expenses on their dates.
- Subtracts the spending amount once per period, on the period's first day (Claude's call: a pessimistic simple rule that keeps the lowest point honest).
- Card amounts due follow phase 2: the card's balance on the finance day it belongs to, or the planned payment. Future card balances beyond what is known come from the spending amount, so they are not counted twice (builder's call on the exact rule, with a test for "spending on a card is not subtracted twice").
- **One combined line with a per-account dropdown (owner decision).** The default view is one line for all the panel's cash. A dropdown switches to one account's line, so an account that runs short while the total looks fine is visible.
- For the per-account view, every item needs the account it comes out of or goes into. Pay and expected expenses already name one. A card, loan or promotion gains a "paid from" account in its details. Everything else without its own account, such as a share of a split bill, uses the panel's default paying account (Claude's call). The combined line does not depend on these choices.
- Covers the next 12 months (Claude's call: long enough that every yearly bill shows at least once). Shown finance day by finance day.
- Marks the lowest point with its date and the largest item that day, for example "$318.00 on Aug 2: car insurance".
- Every number in it opens to the items behind it. Every value that comes from a prediction or from pay that has not arrived is labeled as expected.
- No interest is predicted on cash accounts in this phase (savings interest is phase 7).

## 6. The finance-day screen

One screen per finance day. Each budget panel the person can see is worked top to bottom on it (owner chose the checklist layout), Mine first (Claude's call on the order):

1. **Confirm balances:** each manual account in the panel with a prediction waiting. Confirm or Adjust, as in phase 2.
2. **Since the last finance day:** money in and money out across the panel's accounts, and spending against its spending amount, for the period that just ended. Opens to the transactions. Unlinked possible transfers are listed here (section 4).
3. **Pay before the next finance day:** card, loan and promotion amounts due, the person's share of split bills, recurring bills, and expected expenses in the coming period. Each shows whether it is covered, as in phase 2.
4. **Look-ahead:** section 5, with the lowest point at the top.

- The overview links to the current finance day's screen (Claude's call on where).
- Past finance days stay viewable, read-only. They are recomputed from today's data, using the spending amount and pay schedule in effect then, so a transaction linked late shows in its own period. Nothing is stored per finance day (Claude's call: no snapshots).
- A finance day the person skipped does not block the next one. Nothing has to be marked done (Claude's call).
- Each panel's pay schedule, spending amount and default paying account are edited on the panel itself (Claude's call).
- How it looks is refined after deployment, as in phase 2. The first design's visual rules still hold. A rough mockup of the checklist layout exists from the design conversation. It is not an approved mockup.

## 7. Privacy and sharing

- A panel is visible to exactly the people who can see its accounts, with the same view or edit rights. Mine is private to its person.
- Split bills show only the person's share and what the split group already sees.
- Administrators see none of it.

## 8. History

- Changes to a panel's pay schedule, spending amount and default paying account are recorded in a panel history, readable by everyone who can see the panel (Claude's call). Mine panel changes also show in the person's Profile Changes list.
- Changes to expected expenses are recorded in the account's history, as in phase 2.
- Changes made through an AI app carry the "(AI)" mark (phase 3).

## 9. AI access

- Every new operation gets an MCP tool or an entry with a reason in `internal/mcp/excluded.go` (phase 3, section 8).
- An AI app can read the finance-day screen's numbers and the look-ahead, and, with Allow changes on, set the pay schedule, the spending amount and expected expenses (Claude's call on the tool grouping, within the phase 3 target of a few tools).

## 10. Screens and help

- **Finance day** (new): section 6.
- **Overview:** a link to the current finance day.
- **Profile:** a link to the finance-day screen's panels.
- **Account:** expected transactions gain the repeat; cards, loans and promotions gain "paid from".
- **Help and the user guide:** the finance-day screen, the budget, expected expenses, and the look-ahead. Both change together.

## 11. Changes to the earlier designs

- **Phases 4 and 5 merge (owner decision, 2026-12-15).** Budgeting and the finance day review become one phase built around the finance-day screen. Phases after it renumber: expected versus actual for personal spending becomes 5, loans 6, savings 7, notifications 8.
- **First design section 8, budgeting:** categories are dropped. Recurring income is entered as a pay schedule, not detected. Money set aside becomes expected expenses in the look-ahead.
- **First design section 8, finance day review:** categorizing new transactions is dropped with categories.
- **Phase 2, expected transactions:** they gain a repeat, and budgeting uses them as planned.
- **Phase 3 design section 10:** `docs/deploy.md` uses a pre-registered public client, not CIMD; the owner's provider did not offer it (confirmed 2026-12-15).

## 12. Left to the builder

- The database schema.
- How possible transfers that are not linked are detected (section 4).
- The exact rule that keeps card spending from being subtracted twice in the look-ahead (section 5), with tests first (money rules).
- Further pay schedule forms, if any.
- The API operations and MCP tool grouping.
- Where the overview links to the finance-day screen.
