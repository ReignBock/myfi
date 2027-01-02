---
name: screen-design
description: Use when designing, adding, reworking or reviewing a myFi screen, section, popup, form, table, tip or prompt, or when deciding how to show a figure, a date, a status, a comparison or a transaction. Also use when a screen looks cluttered, reads like notes, or repeats itself.
---

# Screen design

A myFi screen shows account details, not someone's notes about them. A person opens it, sees the number that matters, does the one thing it asks for, and leaves. People lose track of long pages and many steps, so nothing has to be remembered from one screen to the next.

The owner is not a web designer and has handed over the visual design. Decide, and give the reason. Wording the owner gives in backticks is exact.

**Related:** `ui-conventions` has the terms and the components. `design-a-change` has the way of working. `docs/design.md` has what the app does.

## The order of a screen

1. The name, one line of facts under it, and the actions at the right.
2. The key figures: at most five.
3. What waits on the person: one line and one button each.
4. The main list, for an account its transactions.
5. Everything else is one tap away: a tab, a popup, or the menu.

Ask what a person opens the screen for. If a part does not serve that, move it out of the main view. A savings account leads with its balance, its rate and its transactions. The rate history is in the menu.

## Give every piece of information a form

| What it is | Form |
| --- | --- |
| The number the screen is about | A key figure: label, value, short note |
| A fact about a thing: its kind, bank, or state | A coloured tag with a tip |
| Several values that belong together | Labels and values, aligned |
| Similar items | A table |
| Small facts about one item: date, account, amount | `Facts`: quiet text with thin rules between |
| What a figure or a button means | A tip |
| Something that waits on the person | A prompt, and an entry in Suggestions |
| How a feature works | The help page and `docs/user` |

A plain line of text is not a form. This was rejected in review, and so was every screen like it:

```
Due Dec 20, 2026 -- $150.00 -- from Bills Checking
Rainy Day Savings has $1,200.00 and needs $1,270.40 by Jan 20, 2028 to pay off the Sofa.
```

This replaced it: a table row with a date, a name and an amount, and a figure "Savings cover: Short $70.40" with the account's name under it.

Sentences a screen may have: an empty state, an error, a warning the person acts on, and a question that confirms something.

## Numbers and dates

- In a table, tags and marks go to the left of an amount, so amounts line up.
- What you owe is negative and what you have is positive. A figure labelled Owed is positive.
- A date shows the month, day and year in the format the person chose, through `formatDate`. An axis with little room is the only place for less.
- Anything myFi worked out carries the Estimate tag. Something that has not happened yet is dimmed and carries Expected.
- Say what happened, not what the software calls it: "Account added to myFi", not "Starting balance".
- Show a figure once per screen. If two sections hold the same data, remove one. A tab does not repeat the key figures above it.
- Name the thing. "from Rainy Day Savings", not "from savings". "The Car insurance bill", not "the expected transaction".
- A comparison must match what a person would really do. Compare both sides on the same day with the same money spent, and guess nothing after that. If a fair comparison is not possible, show less.

## Controls

- Something that acts or moves the person on is a button with a visible background. Names of accounts, bills and groups are links.
- Name a button for what it does, with its object: "Split this transaction", "Edit". Not "Correct", not "Manage".
- Earlier and later are arrow buttons that keep their place.
- What a row is often used for is an icon button on the row. The rest is inside the open row or the "..." menu.
- Settings go behind the menu button. Something used rarely stays off the main screens.
- Hide a control that never applies here. Grey one that does nothing right now, when hiding it would move its neighbours or make a count vanish.
- Every popup has an X. On a phone it may be the only way out.
- One form instead of two that are nearly the same. The date and Repeat decide whether a transaction is expected.
- Start each field on the usual answer. Put its unit inside the box. Fill in missing cents.
- Offer to fill in what myFi already knows, such as the amount owed. Never ask for it again.
- Use a slider when the person is exploring, next to a field for the exact value.
- Load the next part of a long list as the person scrolls. A button appears only when loading failed.
- Show a popup when all of its content is ready, not piece by piece.
- Prefer undo to a confirmation. Confirm only what cannot be undone.

## Tips

One short sentence that says what the number counts or what the button does. The parts that come from the data are in the accent colour.

- A second sentence needs a reason: a number the person needs, or something they would otherwise get wrong.
- Never suggest an effect that does not happen. "myFi counts it in your plans" read as a change to the balance.
- When a tip needs a paragraph, the feature is confusing. Change the feature or its name first.
- Figures, headings and fields have a "?". A button shows its tip on hover and focus.

## Before you show it

Take full-page screenshots at 1920x1080, then 390x844, and answer each:

1. Is the first thing I read the most important number?
2. Is there a sentence I can delete, or a figure shown twice?
3. Would any line look at home in a terminal? Give it a form from the table.
4. Do dates and amounts line up all the way down each column?
5. Does each button say what happens, and does each prompt open the exact control?
6. Is every word in the terms table of `ui-conventions`?
7. Is there empty space on a wide screen, or a cut-off name on a narrow one?
8. Is something odd only because of the demo data? Say so, and fix the data.
