# myFi pay matching: linking deposits to pay

Date: 2026-12-23. Approved by the owner. Changes `2026-12-15-myfi-budgeting-design.md`, which said a synced deposit is not matched to pay (sections 2 and 4), and the upcoming day of `2026-12-23-myfi-finance-day-navigation-design.md`. Everything else in them holds. myFi still does not learn pay from deposits: the person enters it.

## Why

The upcoming finance day showed pay twice over: In had what arrived, and Expected pay had every pay date, arrived or not. Pay a day late left the expected balance at once, so the balance dropped by a whole paycheck.

## Rules

1. **Automatic link.** A synced deposit links to a pay date when it is in the pay's account, within 7 days of the date, and within 20% of the amount. The link can be undone.
2. **Unclear, so myFi asks.** When more than one deposit or pay date fits, it is a suggestion on the transaction. So is a deposit typed on a manual account, and one that may be a transfer from another of the person's accounts.
3. **Late pay.** Pay that has not arrived counts in the expected balance for 7 days after its date, then stops. The current finance day asks about it until someone picks its deposit or says it is not coming.
4. **One In row.** In on the upcoming day is what arrived plus the pay still expected, with a note for the expected part. The Expected pay row is gone.
5. **Finance day.** A linked deposit counts toward the finance day of its pay date, not of the day it arrived. Pay due on the 1st that arrives on the 2nd stays with the 1st.

## Builder's calls

- A deposit at most 3 days from a pay date rules out dates further away. Otherwise weekly pay always fits two dates.
- A deposit that fits a pay date but is not linked yet stands for that pay. The balance does not count both.
- Pay added today asks only about dates from 7 days before it was added.
- Pay marked not coming is suggested, not linked, if its deposit arrives after all.
- Moving a schedule's days closes the nearest past date, so an answered one is not asked again.
- The prompt offers at most 5 deposits.
- The Pay tag shares the Interest tag's green. Both are money in.

## Approaches

1. **Match to entered pay, ask when unclear (chosen).** It uses the rules expected transactions already have.
2. Mark every pay date received by hand. Rejected: one more thing to do each payday.
3. Learn pay from the bank's descriptions. Rejected: the owner decided pay is entered.
