# myFi alerts and warnings design

Approved by the owner on 2026-12-23. Changes the page system design (2026-12-20): Overview's stack of prompts, the red "!" on transaction rows, and the count beside Overview.

## Goal

Everything that asks a person for something is in one list, and each visit leads to it.

## The two levels

Alert, a red circle: something went wrong or a date passed.

- A payment is overdue.
- A 0% promotion is past its payoff or end date with a balance left.
- Bank sync failed, or the bank is disconnected.

Warning, a yellow triangle: nothing is wrong yet, but it needs an answer or a check.

- A possible link: bill, payment, transfer, expected transaction or pay.
- A charge differs from its expected amount.
- Predicted balances to confirm, one item per account.
- Pay has not arrived.
- A 0% payoff date is coming up, or savings do not cover it.
- A savings rate may have changed.
- A new account's kind to check.
- A card, loan or promotion without details.

## Screens

- Suggestions lists all of them, alerts first. Links are accepted or rejected there. Every other button opens the control that handles the item.
- Overview shows each alert by name, then one line with the number of warnings and Review.
- The number beside Overview counts all of them. It is red with any alert, else yellow.
- Account screens and Finance day keep their prompts, with the same icons. Transaction rows have the yellow triangle.
- An item goes away when it is handled, or dismissed where that was already possible.

## Approaches

- The server's attention list holds every kind, with its level. Picked: the pages, the API and MCP agree on what waits.
- The pages collect the items from each account and the finance day. Dropped: many reads on every screen, and AI clients would not see them.

## Builder's calls

- Suggested links stay in `/suggestions`. The pages add the two lists.
- Only people with edit rights get an item they would have to act on. Hidden accounts bring none of the new kinds.
- A possible link that only Finance day finds is listed once, and not after its suggestion was rejected.
- An overdue payoff its promotion's alert already names is not listed twice.
- Overdue split bills stay on Splits until the bills rework.
