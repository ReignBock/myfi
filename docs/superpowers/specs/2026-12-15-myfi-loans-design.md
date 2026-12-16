# myFi phase 6 design: loans

Date: 2026-12-15. Builds on `2026-12-11-myfi-design.md` (the first design), `2026-12-12-myfi-bank-sync-design.md` (phase 2), `2026-12-14-myfi-mcp-design.md` (phase 3), `2026-12-15-myfi-budgeting-design.md` (phase 4) and `2026-12-15-myfi-expected-vs-actual-design.md` (phase 5). Everything in them still holds unless this document changes it. Section 9 lists the changes.

Marked **(Claude's call)** or **(builder's call)** where the owner did not decide. Everything else is an owner decision.

## 1. Intent

Phase 2 stores cards, loans and 0% promotions with their details, amounts due and predicted balances. Phase 6 answers two questions the owner has about them.

**0% promotions.** The owner has a 0% loan that comes as a credit card, for 36 months. The minimum payments do not clear it in time, and any balance left at the end brings all 36 months of interest at once. The owner pays the minimum until 2 or 3 months before the end, then pays off the rest. myFi should plan that payoff, show it coming in the look-ahead, warn in time, and show what missing it would cost.

**Fixed-rate loans.** The owner has a motorcycle loan and a mortgage. The loan's page should show where each payment goes and what the loan costs in interest, so the owner can decide whether paying it down faster beats saving the money.

## 2. Goals, non-goals, anti-goals

**Goals**

- A payoff date for each 0% promotion, set as a number of days before it ends, used by the look-ahead and a warning.
- A back-interest estimate for each 0% promotion, which the person can replace with the lender's figure.
- For fixed-rate loans: each payment split into principal, interest and escrow; interest paid so far and still to come; a chart of every payment to the end of the loan; and a pay-faster-or-save comparison.

**Non-goals**

- Notifications outside the app (phase 8).
- Savings rates and their history (phase 7). Until then the comparison takes a rate the person types.
- Variable-rate loans, refinancing, and amortization rules beyond a fixed monthly rate (Claude's call).
- Taxes: mortgage interest deductions and tax on savings interest are not counted.

**Anti-goals**

- A figure that looks exact but is not. Every estimate is labeled as one (first design).
- A missed 0% cutoff. The warning must be impossible to overlook on the first page after sign-in.

## 3. 0% promotions: the payoff plan

This applies to every 0% promotion: a promotion account and a promotion inside a card (phase 2).

- **Pay off before the end:** each promotion has an optional number of days, set by a person with edit rights: "pay it off X days before the promotion ends." The **payoff date** is the end date minus X days.
- **The payoff is an amount due (Claude's call):** on the payoff date the promotion's amount due is its predicted remaining balance on that date, in place of that month's payment. It behaves like every amount due (phase 2): linked payments cover it, it can be marked handled, the Overview lists it under due by finance day, and a card's amount due includes it. Because it is one amount due, the look-ahead (phase 4) subtracts it once, from the account it is paid from (phase 4 decision B7: the card's paying account, else the panel's default). Before the payoff date the payment amount is due on each due date, as today. After it, nothing more is due for that promotion.
- **No payoff needed:** when the payments alone bring the predicted balance to zero before the payoff date (or the end date with no X), there is no payoff item and no warning (Claude's call).
- **No X set:** there is no payoff item in the look-ahead, and the warning counts from the end date instead (Claude's call).
- The payoff item is labeled as predicted, like every predicted value (phase 4).

## 4. 0% promotions: the warning

- It starts 30 days before the payoff date, or before the end date when no X is set.
- It shows at the top of Needs attention on the Overview, highlighted in the attention color (yellow). The Overview is the first page after sign-in for anyone with accounts; Splits users without accounts have no promotions.
- It names the promotion, the amount to pay (the predicted balance), the payoff date, and the back-interest estimate if a balance were left at the end.
- It goes away when the promotion's balance reaches zero (confirmed or synced).
- **After the end date with a balance left (Claude's call):** the warning stays and changes to say the promotion ended with a balance, so back-interest is likely charged, with the estimate. It stays until the balance reaches zero or the person dismisses it.
- **The balance it uses (Claude's call):** the predicted remaining balance (phase 2). A promotion with no confirmed balance yet (for example one inside a synced card) starts from its purchase amount, minus the payments linked to it or due on past due dates, and is labeled predicted. A warning always shows an amount.
- It shows to everyone who can see the promotion's account, like the rest of Needs attention (Claude's call).

## 5. 0% promotions: back-interest

- **The estimate:** interest on the purchase amount at the post-promotion rate, from the purchase date to the end date (first design, section 8). It is labeled an estimate, with the method in one line.
- **Purchase amount and date:** a promotion needs its original purchase amount, and a promotion account needs a purchase date too (phase 2 stores the date only for promotions inside a card). The person enters them in the details (Claude's call: lenders charge on the original amount, not the current balance).
- **The lender's figure:** the person can enter the lender's own back-interest figure. When it is set, myFi shows it instead of the estimate, marked "from the lender".
- The promotion's screen shows the back-interest figure, the end date, the days left, the payoff date and the predicted balance on it, all the time, not only during the warning (Claude's call, accepted by the owner).

## 6. Fixed-rate loans: the loan page

This applies to accounts of kind loan (phase 2): the owner's motorcycle loan and mortgage.

**Escrow**
- A loan can have an escrow amount per payment, copied from the statement. It changes over time (usually once a year), so each amount has a "from" date and the history is kept. A loan without escrow shows no escrow anywhere.
- The loan's payment amount in its details stays the full statement payment, escrow included. That full amount is what is due, what the look-ahead subtracts, and what a linked payment covers (Claude's call).
- Only the payment minus escrow lowers the loan's balance. This holds everywhere: manual loan predictions and confirmations (phase 2) take escrow off each linked or hand-entered payment before subtracting it, so predictions agree with the loan page (Claude's call).

**Start of the loan (Claude's call)**
- A loan's details gain its original amount and first payment date. Both are needed for the whole-loan chart and for interest paid before myFi saw the loan.
- Months before myFi has real payments are worked out from the schedule (original amount, rate, payment) and labeled estimates. Without these two fields, the chart and interest paid so far start at the first payment myFi has, and the page says so.

**End of the loan (Claude's call)**
- The end comes from the schedule worked out from the current balance, rate and payment to the loan. That drives the last bar, interest still to come, and the baseline for "how much sooner".
- When it differs from the term or payoff date in the details by a month or more, the page shows both, so the person can see the loan is ahead of or behind its stated term.

**Each payment's split**
- The latest payment shows a colored bar split three ways: principal, interest and escrow, each with its amount in a label.
- Earlier payments each have a thinner bar of their own, newest first, so the shift toward principal shows over time. An extra payment shows as extra principal.
- **Where the split comes from (Claude's call):** for a real payment, interest is the payment minus escrow minus how much the loan's balance went down; the balance comes from the bank for a synced loan and from confirmed balances for a manual one. Where a balance is missing for a payment, the split is worked out from the rate and is labeled an estimate.

**Interest**
- Interest paid so far: the total of the real payments' interest, with the number of payments.
- Interest still to come: from the current balance, the rate and the payment to the loan, to the payoff. Labeled an estimate.

**The whole-loan chart**
- At the bottom of the page: one thin bar per payment from the first payment to the last, each split into principal, interest and escrow, side by side so together they read as a graph.
- A line marks today. Bars after it are lighter and are estimates. Hovering or tapping a bar shows its month and split.
- Past bars use the real splits; future bars follow the schedule at the current payment and escrow.

**Pay faster or save?**
- The person types an extra amount per month and a savings rate (phase 7 will fill the rate in from savings).
- One side shows the interest saved and how much sooner the loan ends with the extra amount.
- The other side shows what saving the same amount each month, at that rate, would earn.
- **A fair comparison (Claude's call):** both sides run to the loan's current end (without the extra). On the pay-faster side, once the shorter loan is paid off, its whole freed payment to the loan plus the extra is saved each month at the same rate until that end. The page shows each side's money in savings at that end and the difference, so the person compares money in hand on the same date.
- Both are labeled estimates; taxes are not counted.
- **The whole-loan chart redraws** for the extra amount: the shorter loan, with the extra going to principal.
- The typed amounts are not saved (Claude's call): it is a what-if.

**Colors:** principal, interest and escrow use three fixed categorical colors from the visual design, checked for color-blind separation, and every segment has a text label or legend entry, so nothing depends on color alone (Claude's call).

## 7. Math rules

- All math is integer cents with a documented rounding rule, with table tests before any screen shows it (first design, money rules).
- Monthly interest is the balance times the yearly rate divided by 12, rounded half up to the cent (Claude's call, matching `money.MonthlyInterest` from phase 2).
- Back-interest is simple interest on the purchase amount for the days from purchase to end, at the post-promotion rate, on a 365-day year (Claude's call; lenders differ, so it is an estimate).
- Savings earnings in the comparison compound monthly at the typed yearly rate divided by 12 (Claude's call).

## 8. Privacy, history, AI access, help

- Everything follows the account's sharing: only people who can see the account see its pages, and only editors change its settings (phase 2).
- History records changes to the payoff days, purchase amount, lender's figure and escrow amounts, like other details changes (phase 2).
- Every new API operation gets an MCP tool or a reason in `excluded.go` (project rule). The AI can read the payoff plan, the back-interest figure and the loan's interest figures; changing settings needs Allow changes (phase 3).
- Help and the user guide cover the payoff plan, the warning, back-interest, escrow, the loan page and the comparison, in both places (project rule).

## 9. Changes to the earlier designs

- **Phase 2, details:** promotions gain a purchase amount, an optional payoff-days setting and an optional lender's back-interest figure; promotion accounts gain a purchase date; loans gain escrow amounts with dates, an original amount and a first payment date.
- **Phase 2, amounts due:** a promotion's amount due on its payoff date is its predicted remaining balance (section 3), and nothing is due after it.
- **Phase 2, predictions:** a manual loan's payments lower its balance by the payment minus escrow (section 6).
- **Phase 4, the look-ahead:** follows from the amounts due above; no separate rule.
- **First design, section 8:** phase 6 is built as this design describes.

> Note (2026-12-16): The phase 7 design, `2026-12-16-myfi-savings-design.md` (section 9), changes the loan comparison and the payoff warning: the comparison starts with the savings rate (an APY), and the payoff warning says whether savings cover the payoff.

## 10. Left to the builder

- How the payoff days, purchase amount, lender's figure and escrow history are stored and shown in the details forms.
- How a payment's real split is found when payments and balance changes do not line up one to one (a synced loan whose balance updates on a different day than the payment posts).
- The exact layout of the loan page and the chart's size on a phone.
- Which API operations and MCP tools cover the new settings and reads.
