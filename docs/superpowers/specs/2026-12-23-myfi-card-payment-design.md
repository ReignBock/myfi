# myFi: how a card is paid

Date: 2026-12-23. The owner approved the setting and its three choices. Changes "Amounts due and coverage" in `2026-12-12-myfi-bank-sync-design.md` and the look-ahead of `2026-12-15-myfi-budgeting-design.md` (section 5) for cards.

## Why

A card has one amount due a month, on the finance day before its due date. Someone who pays the card off every finance day does not see it on the others, and After this finance day reads too high until the payment syncs. Someone who carries a balance sees the whole balance as about to leave checking.

## The setting

"How you pay it", in a card's Details:

- **In full by the due date.** The default, and how every card worked before.
- **In full every finance day.** A finance day without a due date of the card lists its balance that day too.
- **A set amount each month.** Each due date asks for that amount, never more than is owed.

## Rules

- The extra finance day payment is an amount due dated the finance day. It is never overdue: the real due date still is the deadline. It cannot be planned or marked paid another way.
- It leaves out what 0% promotions owe and their payments. Those stay on the due date.
- What is unpaid of it comes off the card's next amount due, so the same money is not asked for twice.
- With this choice, the look-ahead takes the next amount due off on its finance day, not its due date.
- With a set amount, the rest stays card debt. The look-ahead takes the amount off each due date until today's balance outside promotions is paid. New charges are not taken off, since the Spending Budget covers them in later periods.
- A planned payment for one due date wins over the setting.
- The viewer's finance days decide. Without any, every finance day reads as by the due date.

## Approaches

1. **One setting per card (chosen).** It decides when the money leaves and how much.
2. No setting, all charges on the due date. Rejected: the card stays missing from the other finance days.

## Builder's calls

- Earlier finance days do not list their extra payment afterwards; the payment itself shows in Transactions.
- Leaving the setting out of a details change keeps it.
