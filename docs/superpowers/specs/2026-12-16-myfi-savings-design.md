# myFi phase 7 design: savings

Date: 2026-12-16. Builds on `2026-12-11-myfi-design.md` (the first design), `2026-12-12-myfi-bank-sync-design.md` (phase 2), `2026-12-14-myfi-mcp-design.md` (phase 3), `2026-12-15-myfi-budgeting-design.md` (phase 4), `2026-12-15-myfi-expected-vs-actual-design.md` (phase 5) and `2026-12-15-myfi-loans-design.md` (phase 6). Everything in them still holds unless this document changes it. Section 9 lists the changes.

Items marked **(Claude's call)** or **(builder's call)** were not decided by the owner. Everything else is an owner decision. The approved mockup is `.superpowers/brainstorm/5852-1797427324/content/savings-page.html` (not committed); section 6 describes it.

## 1. Intent

The owner keeps money in a high-yield savings account, synced through the bank connection. Once a month they check its balance and rate. The rate matters because it decides between paying a loan down faster and saving. When the bank changes the rate, the answer can change.

The owner also uses savings to pay off 0% promotions before the back-interest hits (phase 6). Before each payoff date they move money out of savings to pay it.

Phase 7 makes that monthly check unnecessary. myFi does four things:
- keeps the rate and its history;
- shows the interest earned each month;
- warns when the interest the bank paid suggests the rate changed;
- warns early when savings will not cover the 0% payoffs.

## 2. Goals, non-goals, anti-goals

**Goals**

- Each savings account has a rate the person types, with the date it took effect, and a history of past rates.
- myFi finds the bank's monthly interest payment among synced transactions, after the person picks it once, and shows interest earned each month and for the year so far.
- myFi works out the rate the bank actually paid each month. It warns when that rate differs from the typed rate.
- myFi checks whether savings cover every remaining 0% payoff, in date order, and warns as soon as one is short.
- The phase 6 pay-faster-or-save comparison uses the savings rate.

**Non-goals**

- Reading rates from the bank. SimpleFIN Bridge sends balances and transactions, not rates.
- Estimating the rate with no typed rate. The owner chose to type the rate and get a warning.
- Savings goals, transfers, and future deposits in the coverage check.
- Taxes. The yearly interest total is a figure to read, not a tax form.
- Notifications outside the app (phase 8).

**Anti-goals**

- A figure that looks exact but is not. Every estimate is labeled as one (first design).
- Advice. The app never recommends a financial decision (first design, section 2). The rate warning asks the person to check the rate. It never says to move money.
- A coverage check that counts money not yet saved.

## 3. The rate and its history

- **Which accounts:** every account of kind savings, synced or manual (phase 2 kinds) (Claude's call). The rate is optional. An account without one shows no rate features.
- **What is typed:** the APY, as the bank shows it (Claude's call). myFi does its math in APY terms: the rate check compares APYs, and the comparison compounds monthly at the rate the APY gives (section 7). The screen shows the APY.
- **Setting it:** a person with edit rights on the account types the APY and the date it took effect, from the savings account's screen (**Change rate**). Each change adds a row. Rows can be corrected or removed, like phase 6 escrow entries (Claude's call).
- **Current rate:** the row with the latest date on or before today. Days before the first row have no typed rate.
- **Rate history:** the screen lists every row, newest first.
- **The comparison:** the loan page's pay-faster-or-save comparison starts with the current savings rate filled in. The person can still type a different rate as a what-if, and the typed rate is not saved (phase 6). With more than one savings account that has a rate, the comparison offers a choice of account. It starts on the one with the largest balance (Claude's call).

## 4. Interest earned and the rate warning

**Finding the interest payment**

- The savings screen asks the person to pick the bank's interest payment from the account's recent incoming transactions, once. After that, myFi marks matching transactions on that account as interest on its own: incoming, with the same description pattern. How they match is the builder's call; phase 5's matching (`internal/match`) is a starting point.
- The person can change the pick or clear it (**Change**). Marking a transaction never changes the synced transaction itself (phase 2: synced data is never writable).
- On a manual savings account, the person picks the interest transactions the same way, one at a time (Claude's call).

**Interest earned**

- The screen shows a bar for each month of the current year, labeled with its amount. The bars use one color, and a table view lists the same figures.
- It shows the total for the year so far. A month whose interest has not posted yet shows as pending (dashed in the mockup). Earlier years are available on request (Claude's call).
- The figures are real amounts from transactions, not estimates.

**The rate warning (synced accounts only)**

- **Only the newest interest payment is checked** (Claude's call), so setting things up never fills Needs attention with old months.
- After each interest payment posts, myFi works out the rate the bank paid. It divides the interest by the account's average daily balance over the days since the previous interest payment, then works out the APY that daily compounding at that rate gives. It compares that to the typed APY for those days, weighted by the days each rate was in effect (Claude's call). The result is an estimate and is labeled as one.
- **The margin:** if the two differ by more than 0.10 percentage points (10 basis points), a warning appears in Needs attention: "The rate may have changed. November's interest suggests about 3.85%, not 4.10%." It has **Update the rate** and **Dismiss** (Claude's call, accepted by the owner).
- **Not enough data:** no warning when any day of the period has no typed rate, no earlier interest payment to measure from, or missing daily balances for more than a few days of the period (builder's call on the exact cut-off). The screen says why the check did not run.
- **Clearing it:** the warning goes away when the person adds a rate row covering that period, or dismisses it. A dismissal covers that one interest payment only. The next month's payment is checked again (Claude's call).
- It shows to everyone who can see the account, like the rest of Needs attention (phase 6).

## 5. Do savings cover the 0% payoffs?

- **The payoffs:** every 0% promotion the viewer can see that still has a balance, with the phase 6 payoff amount and payoff date. A promotion without payoff days uses its end date and its predicted balance on that date (phase 6). A promotion already paid off, or whose payoff is marked handled, is left out.
- **The savings:** the whole current balance of every savings account the viewer can see, added together. No reserve is held back (owner decision). No future interest or deposits are counted (Claude's call, accepted by the owner).
- **The check:** payoffs in date order, each taken from what is left after the ones before. Each is marked **Covered** with what is left after it, or **Short by $X**. What is left never goes below zero, so a payoff after a short one is short by its own full amount (Claude's call). The list ends with the total of all payoffs next to the savings total.
- **Estimates:** a payoff amount that is predicted (phase 6) is labeled as predicted, and so is any Covered or Short result that depends on it.
- **The warning:** if any payoff is short, one warning appears in Needs attention right away, not 30 days out. It names the first short payoff, and the total short when more than one is short (Claude's call). For example: "Savings are $1,199.88 short of the Furnace promo payoff on Jan 20, 2028." It uses the attention color (yellow), like the phase 6 warning (owner decision: early warning is the point).
- **Clearing it:** the warning goes away on its own once savings cover every payoff. Dismissing it hides it until the total short grows or another payoff becomes short (Claude's call).
- **Money in transit:** after the person moves money out of savings for a payoff, and before the payment posts or the payoff is marked handled, the check can show a brief false shortfall. That is accepted (owner decision); the person marks the payoff handled or dismisses the warning.
- **The phase 6 payoff warning** (30 days out) also says whether savings cover that payoff.
- **No savings accounts:** the check does not run, and no shortfall warning appears (Claude's call). The phase 6 warnings are unchanged.

## 6. The savings account screen

Top to bottom, as in the approved mockup:

1. **Balance**, and "Earning X% since <date>" with **Change rate**.
2. **Do savings cover the 0% payoffs?** The list from section 5. It shows only when the viewer can see at least one promotion with a balance.
3. **Interest earned:** the monthly bars and the year's total. Hover shows a bar's amount, and **Show as table** gives the same figures.
4. **Rate history.**
5. **Interest payment:** the transaction myFi treats as interest, with **Change**.

The Overview's Needs attention shows the shortfall warning and the rate warning (section 4 and section 5). The phone layout comes first (first design). The exact layout is the builder's call.

## 7. Math rules

- All money is integer cents; rates are basis points (first design, money rules), with table tests before any screen shows them.
- Rate rows store basis points, 0 to 10000, like other rates (phase 2).
- The implied daily rate is interest ÷ (average daily balance × days). The implied APY is (1 + daily rate)^365 − 1, rounded half up to a basis point (Claude's call).
- **The comparison (phase 6):** savings compound monthly at (1 + APY)^(1/12) − 1, in place of the yearly rate ÷ 12. A rate typed in the comparison is read as an APY too (Claude's call). The average daily balance uses the stored daily balances; how a missing day is filled is the builder's call.
- The coverage check is plain subtraction in cents, in payoff-date order. Ties on the same date go in account name order (Claude's call).

## 8. Privacy, history, AI access, help

- Everything follows the account's sharing: only people who can see the account see its rate, interest and warnings, and only editors change the rate or the interest pick (phase 2).
- The coverage check uses only accounts and promotions the viewer can see. Two family members can see different results (Claude's call).
- History records rate changes and changes to the interest pick, like other details changes (phase 2).
- Every new API operation gets an MCP tool or a reason in `excluded.go` (project rule). The AI can read the rate, its history, interest earned and the coverage check. Changing the rate or the interest pick needs Allow changes (phase 3).
- Help and the user guide cover the rate, the interest pick, the rate warning and the coverage check, with the same words in both (project rule).

## 9. Changes to the earlier designs

- **First design, section 8:** phase 7 is built as this design describes.
- **Phase 2, details:** savings accounts gain rate rows (rate and the date it took effect) and an interest-payment pick.
- **Phase 2, Needs attention:** gains the savings shortfall warning and the rate warning.
- **Phase 6, the comparison:** starts with the savings rate (section 3), not an empty field, and reads every savings rate as an APY (section 7).
- **Phase 6, the payoff warning:** also says whether savings cover the payoff.

## 10. Left to the builder

- How the interest payment's pattern is stored and matched, and how a person corrects a wrong match.
- How rate rows and the interest pick are stored, and which API operations and MCP tools cover them.
- How a missing daily balance is filled when averaging, and how many missing days stop the rate check.
- The exact layout of the savings screen and its chart on a phone.
