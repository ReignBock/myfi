---
name: ui-conventions
description: Use when writing or changing any words or components a person sees in myFi - labels, buttons, tags, tips, tables, menus, popups, the sidebar, history lines, help pages, the user guide, API descriptions or MCP text. Holds the owner's terms, the copy rules, the tag colours and the component for each pattern.
---

# UI conventions

**Related:** `screen-design` says how to design a screen. [references/components.md](references/components.md) describes each component and screen pattern. Read it before you build or change one.

## Terms

One term, one meaning, everywhere: pages, help pages, `docs/user`, API descriptions, and MCP tool text. The owner chose these. A new one needs the owner's word, and goes in this table. A rename changes what people read. API and MCP field names stay, and the table records the difference.

| Use | Not | Meaning |
| --- | --- | --- |
| Manual | by hand | An account myFi does not sync. |
| Synced | | An account from SimpleFIN Bridge. |
| Added manually | entered by hand, hand-entered | A transaction someone typed. |
| Deposit, Withdraw | Money in, Money out | A typed transaction's Direction, in that order. Withdraw is the default. |
| Never | Once | Repeat for a transaction that does not repeat. The default. |
| Personal, Shared | Mine, Ours | Your accounts alone, or yours plus those shared with you. The API and MCP use `mine` and `ours`. |
| Critical Debt | | Credit cards, plus 0% promotions ending within 3 months. |
| Long Term Debt | | Loans, plus 0% promotions ending later. |
| Estimate | Predicted | The tag on a value myFi worked out. The feature is still a prediction: "predicted balances to confirm". |
| Current balance | Cash right now | The checking and savings total. |
| Allocated on finance day | Due by finance day | What belongs to the current finance day. |
| Balance after allocation | Left after those | Current balance less what is allocated and unpaid. |
| Spending Budget | Spending, Spending amount | What a panel plans to spend each period. The API and MCP use `spendingAmountCents`. |
| Savings deposit | Savings rate, Savings transfer, Contribution | What a person moves into a savings account on every finance day. Rate is the account's APY. Alone, "deposit" is money in. |
| Payoff account | Savings account to use, Paid from | The savings account that pays off a 0% promotion. Paid from is the account its regular payments come out of. |
| Pay off by | Payoff date, Due by, Deadline | The day to have a 0% promotion paid off, as the label of a figure, row or column. In a sentence it is the payoff date. |
| Savings cover | Coverage, Savings check | Whether the payoff account should hold enough on the Pay off by day: Covered, Short $70.40, Unknown, or Pick an account. The API and MCP use `savings-coverage` and `coverage`. |
| Pays off | | The list of 0% promotions on the savings account that pays them off. |
| Another promotion | Hidden promotion | A 0% promotion in a list for someone who cannot see it. |
| Income | Pay source | What pays a person on a schedule, and its screen. One arrival of it is pay. The API and MCP use `paySource`. |
| Bank sync | SimpleFIN Bank Sync | Reading the banks, and the name history gives to what it changed. |
| Paid from | | The account a payment comes out of. |
| Account Settings, Account History, Rate History | Settings, History | Items in an account's menu. |
| Paid another way | Mark handled | Closing an amount paid without a transaction myFi can link. The API and MCP use `handled`. |
| Linked to | Matched | What a transaction belongs to. |
| Undo link, Unlink | Unmatch | Undo link takes back a link myFi made, and any link to an expected deposit or pay. Unlink removes one a person made. |
| Bill | Recurring bill, Expected bill | What a person pays, once or on a schedule. A card, loan or promotion's payment is a bill too. |
| Upcoming, Paid | | The two views of Bills: what is still to pay, and what was paid, by the month it was due. |
| Bills paid, Card payments | | The two totals of Paid. They are never added up. |
| Stopped bills, Older bills | | The two lists in the menu of Bills. Older ones do not repeat and were due before the first month of Paid. |
| Paid on this day | | Under a payment of a card that counts toward no due date. |
| Due date | Occurrence, Instance | One date that a bill is due. |
| Split | Share, Shared bill | How a group divides a bill, one due date, or one transaction. |
| Make a bill | New bill, Create bill | Making a bill whose first payment is the transaction. |
| Split this bill | Share this bill | Splitting a bill with a group from its next due dates on. |
| Split this transaction | Add to a split | Splitting one transaction alone with a group. It makes no bill. |
| Edit split | Change split | Changing a split that is there. Its popup from a transaction or from Splits is titled with the name of what is split. |
| Alert, Warning | Notice, Attention | The two levels of what waits on a person. |
| Edit | Correct | Changing a saved value. |

## Copy

- No em-dashes and no emoji. Short sentences, active voice.
- Never join parts with a typed separator such as `--` or `|`. Use `Facts` or tags.
- Titles are in sentence case, except the owner's terms: Critical Debt, Long Term Debt, Spending Budget, Account Settings. The owner's own capitals win over sentence case.
- An owed balance is negative, "-$1,284.10". A credit is positive, "$12". A figure labelled Owed is positive: its label gives the direction. See `money-rules`.
- Write help in `docs/user`, then run `just gen`. It writes the in-app help pages (`web/src/routes/(app)/help/*`) with the same words. Only the help index is written by hand. A new topic goes in the list in `web/help.mjs` and in the index.

## Tags

Every tag is a coloured bubble, never grey, and has a tip. General words are in `web/src/lib/tagHelp.ts`: a new word needs its entry there.

| Tags | Component | Colours |
| --- | --- | --- |
| Account facts | `Tags`, from `accountTags` or `accountHeaderTags` | Kind green, bank rose, Synced blue, Manual teal, Shared by violet, other currency orange, Hidden cyan outline |
| Words about an amount | `WordTag` | Estimate and Expected amber, Overdue red, Not paid yet blue, "$50 paid" teal, Covered green |
| What a transaction is | `.tag` in `TransactionList` | Expected orange, Promotion green, Pending orange-red, Interest and Pay green, Bill and Split purple, Payment blue, Transfer pink, Planned teal, Automatic cyan |
| Which finance day | `Tags`, by tone | Past, Current, Upcoming |
| What a history line did | `HistoryList` | One colour per action. Plain words, so no tip |

- In a table a tag sits left of its amount (`WordTag` with `before`), so amounts line up. In a key figure it follows the value.
- Expected marks a bill's due date, an expected deposit or an expected transfer, which has not happened. Planned marks a real transaction linked to an expected deposit or transfer. One that pays a bill has Bill.
- A status in a column of its own, with a heading, is plain text.
- Colours pass 4.5:1 on their bubble. `tokens.test.ts` checks it, and that `tokens.ts` and `app.css` agree.
- In e2e tests, read a tag with `useInnerText: true`. Its hidden tip is part of its text content.

## Alerts and warnings

The server sets the level (`level` in `/attention`, `internal/accounts/review.go`). `LevelIcon` draws both.

- **Alert**, a red circle: something went wrong or a date passed.
- **Warning**, a yellow triangle: an answer or a check is needed. Suggested links are warnings.
- Suggestions lists all of them, alerts first. Overview names each alert, then has one line with the number of warnings. The number beside Overview counts them all, red with any alert.
- A button opens the exact control, through `attentionHref`.
- The mark sits before the amount on a row that waits, and only for people who can answer.

To add one:

1. Add its kind and level in `internal/accounts/review.go`, only for people who can act on it.
2. Point its button at the exact control in `attentionHref`.
3. It goes away when it is handled. Add Dismiss only when a person can rightly ignore it, and say when it returns. `DismissShortfallWarning` is an example: it returns when the shortfall grows.
4. Add it to the lists in `docs/user`, then run `just gen`.

A new kind of warning is the owner's decision.

## Look

- Tokens in `web/src/app.css` hold every colour, space (4, 8, 16, 24, 32) and text size (12, 14, 16, 20, 24). Add no others. The radius is 8px, 14px for the page surface, and a full pill for tags.
- `--accent` is for actions and the current place. `--needs` is for alerts and `--warning` for warnings. `--attention` is for estimates and form errors.
- The Content Security Policy blocks inline styles. Set a position through the element's `style` object in script. Use no `style` attribute and pass no `--css-prop` to a component.
- Text and background pass WCAG AA in dark and light.
