# myFi finance day: moving between days, the upcoming day, Spending Budget

Date: 2026-12-23. Approved by the owner. Changes the finance day screen of `2026-12-15-myfi-budgeting-design.md` (section 6) and `2026-12-20-myfi-page-system-design.md` (6.9). Everything else in them holds.

## Why

The Earlier, Later and Current links read as text, not controls. The person cannot see the finance day that comes next, so they cannot prepare for it. "Spending" does not say it is measured against a budget.

## Moving between days

- Two arrow buttons replace Earlier and Later. Each one's tip and accessible name give the date it opens.
- "Back to current" shows only on another day, left of the arrows, so the arrows never move.
- A tag by the title says Past, Current or Upcoming. It replaces the "Read-only" note.
- The right arrow is greyed on the upcoming day. This is an exception to hiding a control that does nothing: hiding it would move the other arrow.

## The upcoming finance day

- Only the finance day after the current one. Any later day still answers 422 on `on`.
- Read-only, like a past day.
- Figures: the expected balance that day, and the total to pay.
- Since the last finance day: the current period so far. Pay counts toward the first finance day on or after its date (owner, 2026-12-23). In is what arrived plus the pay still expected, since `2026-12-23-myfi-pay-matching-design.md` matches deposits to pay.
- Pay before the next finance day: what falls due in the period after it. An amount that depends on a card's future balance says "Not known yet". It is left out of the total, and the total's note says so.
- The look-ahead stays on the current day only.

## Spending Budget

- "Spending Budget" replaces "Spending" and "Spending amount" in the pages, help, user guide, API descriptions and MCP text. API and MCP field names stay.
- The review row's note: "of $700, $85.51 left", "of $700, $40 over", or "Not set".

## After this finance day (owner, 2026-12-23)

Changes plan decision B9 of `2026-12-15-myfi-budgeting.md`, which took the whole amount off on the period's first day.

- The look-ahead takes off only what is left of the current period's Spending Budget. Money spent from checking has already left the balance.
- Card charges made since the finance day come off too, as "Card charges this period", unless the card's next amount due already holds them. Then they come off with it, on its due date. Later periods still take the whole budget off.
- The figure After this finance day is that balance less everything listed in Pay before the next finance day. Pay due by today counts. Later pay does not.

## Balance at each finance day

- A button at the right of the Look-ahead heading opens a popup table of dates and balances. A date opens the items behind it.

## Approaches

1. **The next finance day only (chosen).** Most of its amounts are known.
2. Any day in the year ahead. Rejected: most amounts would be guesses, and the look-ahead covers it.

## Left to the builder

How the server marks an amount not known yet, and how the upcoming day reads its amounts due.
