# Components and screen patterns

All in `web/src/lib/components/` unless a path is given.

## Page structure

- **`Page`:** one surface per screen, centered, at most 1280px wide (`narrow`: 560px, for a short message). Its header holds the h1 (with `help`, a "?" after it that says what the page is for), the `meta` snippet under it, and the actions at the right. On a phone the surface fills the screen.
- **`Figures`, `Figure`:** the key figures in one bordered row. A figure is a label, a value with cents, and optionally a tag, a note, a link or action, and `help`.
- **`Prompt`:** one line for what waits on the person: its level's icon, what is wrong ("The Dec 20, 2026 payment is overdue"), and its button. The button opens the thing itself. It is greyed when the person is already there. A count at zero stays as a quiet prompt with its button greyed.
- **`PageTabs`:** each tab sets `?tab=`. The first tab sets none. Back returns to the previous tab. A single tab is not shown.
- **`ViewSwitch`:** two views of one screen, such as Personal and Shared, or Upcoming and Paid. It is first among the page's actions. Each view is a link, so the address keeps it.
- **`StepArrow`:** an arrow to the earlier or later month or finance day. With nowhere to go it is greyed.
- **`Section`:** an h2 and its content, with a divider before the next section. `actions` puts buttons at the right of the heading. `help` puts a "?" beside it.
- **`Facts`:** quiet text with a thin rule between the parts. A part that names an account may link to it.
- Overview's tables and Profile's sections go to two columns at 1600px and up. Help prose stops at 72 characters.

## Tables (`table.data`)

- Names are in the text colour and underlined on hover. Amounts are right-aligned with tabular figures.
- A row with several actions has one "..." button, `RowMenu`, named "Actions for <row>". A row with one obvious action may show its button.
- What opens from a row sits in a full-width row under it.

## Transactions

- **`TransactionList`:** one line per transaction: date, name and tags, amount, and an arrow button named "Details for <name>, <date>". A click anywhere on the line opens it. The open row and what is under it share `--surface2`.
- An open row shows, in order: suggestions, the match, the facts, any form, the action buttons, the comments.
- Quick icon buttons (`TipButton`) sit left of the arrow: Promotional purchase on a card, and Split this transaction on unlinked money out (`canSplit`).
- An expected row is dimmed, a link in it too. A bill's due date is such a row: it opens the bill, and is only read as "Split bill" for someone who cannot open it.
- **`MatchRow`:** a linked charge shows the name of its bill or expected transaction. Open, it lists Linked to, Actual description, Expected, Paid and Difference as aligned figures. Then it asks one question: Expect or Keep for a repeating one, Got it for a one-off.
- An action that reverses what a line says (Undo link, Unlink) sits on that line as a `quiet` `Button`.
- **`TransactionViewPicker`:** Count, Month or Finance Day, beside the Transactions heading. The choice stays on the device. Finance Day is left out until finance days are set.

## Buttons, links and tips

- **`Button`, `ButtonLink`:** anything that acts or moves the person on. Names, words inside a sentence, and links that leave myFi are links. On an empty screen the main next step is the primary button.
- **`HelpTip`:** a "?" beside a page title, figure, heading or field. A button shows its own tip through `HelpTip`'s `control` snippet and `Button`'s `describedby`. On a touch screen a "?" shows beside the button. Hover or focus shows a tip. A click keeps it open until a click elsewhere or Escape.
- Tip texts are in `web/src/lib/help.ts`. Parts from the data are marked `value` and show in the accent colour. A figure has its "?" in one place.
- **`TagTip`:** wraps a tag to give it its tip.

## Popups and menus (`Popup`)

- One native `<dialog>` opened with `showModal()`. Escape, a click on the shade, and the X close it.
- It drops down under the button that opened it, right edges lined up. On a phone it is the screen's width less 16px a side.
- The X (`CloseButton`) comes last in the markup, so the first control gets the focus.
- A menu has a `heading` that names what it is about, on the X's line. Its choices are full-width rows, 44px tall.
- A popup with a form or history starts with its `popup-title` h2 on the X's line.
- Its answer can come after it closed, after another one opened, or after the person left. A form calls `lateAnswers` (`web/src/lib/late.ts`): `onsaved` always runs, `ondone` closes the popup only while the form still shows, and a failure goes to `Notice` at the top of the page. `ConfirmDialog` does the same with `about`.
- **`ConfirmDialog`:** for what cannot be undone, and for an offer that follows an action. Make an offer at most once per visit.

## Fields (`Field`)

- `unit` shows `$` before the value, and `%`, `days`, `months` or another currency's code after it. `moneyUnit` gives the unit of an amount. The label does not repeat the unit. A day of the month has none.
- A field for an amount fills in the cents when it loses focus. Forms fill amounts with `centsToInput`.

## History (`HistoryList`, through `PagedHistory`)

- One layout on the History screen, Account History, a finance day panel and Profile. Each place shows its own changes. The sidebar's History shows everything, with where each change was made.
- Lines sit under Today, Yesterday or the date: time, action tag, name, the change, who. One change shows on the line. Several open a Before and After table.
- A new recorded action needs its case in `web/src/lib/historyText.ts`. Without it the line reads "Other details".
- **`ScrollMore`:** loads the next part of any paged list on scrolling. Try again shows only after a failed load.

## Account screen

- The header line: sync status (`SyncStatus`) on a synced account, then tags, then the link to the bank: "Log in" for a saved login page, else "Bank website". The status says Synced, so there is no Synced tag.
- At the right, `+` and then the menu button.
- `+` opens one form (`EntryForm`). On a manual account a date after today, or a Repeat, makes the transaction expected (`entryTarget`). On a synced account it always is. Money out that has not happened makes a bill.
- On an account that owes, the form offers "Fill in the $1,284.10 owed" (`payoffEntry`).
- On a manual account the form can name the other side, To account or From account (`otherSideChoices`). Manual and synced accounts are both listed. An expected or repeating transaction cannot name one.
- The menu: Account Settings (needs edit rights), Account History, Rate History on savings, Details on a debt, Escrow on a mortgage.
- **`DetailsForm`** holds a debt's details. **`DueTable`** is the Amounts due tab of a debt. **`PromoPlanCard`** is the Payoff plan tab of a 0% promotion and each promotion on a card's Promotions tab: a change shows in both. **`PaymentSplitBar`** splits a loan payment. **`AttentionItem`** is one alert or warning. A suggested Savings deposit has Accept, which saves it at once, or opens its form filled in when it has no From account. An answered item leaves at once.
- A savings account's figures are Balance, Rate, the year's interest and Savings deposit. Each Change opens its form in a popup. The deposit's is `SavingsDepositForm`: clearing the amount removes the deposit. A prompt says why a deposit does not count, with the button that fixes it.
- **`PaysOffTable`** is the Pays off list of a savings account, between the prompts and the transactions. It shows only with a promotion in it.
- **`PayoffAccountField`** is the choice of payoff account in a form. **`PayoffAccountPrompt`** asks for it where nobody has chosen, and opens a popup with that field alone.
- Savings cover is a figure on a 0% promotion account, and the last row of `PromoPlanCard` for a promotion on a card. Its note names the payoff account. It holds its place while it loads.
- A card's Next due leaves out 0% promotion payoffs. Amounts due lists them.

## Finance day

- `FinanceDayNav`: two `StepArrow`s left of the menu button. Back to current shows left of them, so the arrows keep their place. A Past, Current or Upcoming tag sits under the title.
- One tab per panel, with its accounts under the tabs.
- **`DepositSteps`** lists the viewer's own Savings deposits after Pay before the next finance day: "Move $200.00 to Rainy Day Savings", with Done, then Undo. After a part arrives it says what is still to move, with "$50.00 of $200.00 left". Once the money arrives it says Arrived and has no button. Only the current finance day has the buttons.
- The menu button opens Panel settings and History for the open panel.
- Balance at each finance day is a button at the right of the Look-ahead heading. It opens a table.

## Income

- `PaySourceForm` adds or edits income in a popup, with the next pay dates under its fields. The server works them out (`/income/dates`).
- On a phone the schedule and the account go under the name.
- The menu button opens the history of income. Late pay is asked about on the finance day.

## Navigation

- **Sidebar:** a link with sub-links has an arrow button. Sub-links are hidden until it is opened, or until one of them is the current page. Splits, under Bills, always shows until the arrow closes it. A long name ends in an ellipsis. The current page is a raised row with a 3px accent edge. Groups are managed on Profile. With two or more, they also show under Splits.
- **Phone:** a top bar with "myFi" and the person's initial, which opens Profile, Income, History and Help. A bottom bar with Overview, Accounts, Add, Finance day and Bills. Tabs at the top of Bills and Splits switch between the two.
- The number waiting shows on Overview in both, and in the sidebar while Overview is closed.
