# myFi design: bills

Date: 2026-12-26. Approved by the owner. Not built. It changes the app that `docs/design.md` describes. Section 13 lists the changes.

Items marked **(Claude's call)** or **(builder's call)** were not decided by the owner.

## 1. Intent

A bill is why money moves. Today myFi has no such thing. City Utilities exists only inside a split group, the phone bill is an expected transaction on an account, and a car loan payment is worked out from the account's details. A transaction can belong to only one of the three, so a mortgage that is both a loan account and a shared bill always leaves one side unpaid.

This design makes the bill one record. The finance day, linking and Splits all read it.

- A **bill** is the reason. It exists with or without a split or a transaction.
- A **transaction** documents that a bill was paid. It never creates or defines a bill by itself.
- A **split** is an agreement between people about a bill, or about one transaction.

## 2. Goals, non-goals, anti-goals

**Goals**

- One Bills screen lists every bill a person has: entered bills, and the payments of cards, loans and promotions.
- Every bill has its own page: what it costs, when it is due, who splits it, and every past payment.
- Splitting a bill, or ending its split, never changes the bill itself.
- One transaction can pay a loan and count in a split.
- Existing data converts. Settled months keep every cent.

**Non-goals**

- Finding bills in past transactions. A person makes the bill; myFi links what arrives.
- Repeats other than monthly and yearly.
- More than one split on a bill at the same time.
- Expected deposits and income. They stay as they are.

**Anti-goals**

- The same money counted twice: as a bill and as an expected transaction, or as a card payment and as a purchase on that card.
- A group member learning more about a private account than the shared bill needs.
- A finance day total that changes only because the data was converted.

## 3. Terms

| Term | Meaning |
| --- | --- |
| Bill | Something that has to be paid, once or on a repeat. |
| Due date | One date a bill has to be paid by. A monthly bill has one each month. Each has its own expected amount, actual amount and status. |
| Split | An agreement that a group shares a bill, or one transaction, by percentages. |
| Entered bill | A bill a person typed. For this document and the code; screens do not use it. |
| Account bill | The payment of a card, loan or promotion. For this document and the code; screens do not use it. |

"Recurring bill" goes away: a bill has a Repeat of Never, Monthly or Yearly. "Expected transaction" stays only for deposits and transfers. Update the terms table in `ui-conventions`.

## 4. Approaches

1. **One bill record that everything reads (the owner's pick).** Splits and transactions attach to it. It changes the database, the finance day, linking, the API and the pages.
2. **A Bills screen over today's three kinds.** Less work, and it looks similar. Splits and transactions stay the source underneath, which is what the owner asked to change.
3. **Turn everything into split bills.** A private bill would be a split with one member. Every private bill would then need a group, a bill type and a month to settle. Rejected.

## 5. The bill

**An entered bill** has a name, an expected amount, a first due date, a Repeat (Never, Monthly, Yearly), an account it is paid from, and an owner, who is the person who made it. The name and amount are required. Paid from takes any account an expected withdrawal can be on today, cards included, and the finance day counts a bill on a card as it counts that withdrawal today. It may be empty; the finance day then uses the payer's default paying account, as today.

**An account bill** exists for each card, loan and promotion account that has its details filled in. Nobody creates or deletes it. Its name is the account's name. Its amounts, due dates, Paid from and paid status come from the account, by the rules in `docs/design.md` section 8, unchanged. Its page links to the account's settings to change them. A promotion inside a card is part of that card's bill, payoff included.

**An account bill's due dates** are its account's amounts due. For a private one each viewer sees them by their own finance days, as today. For a split one the payer's finance days decide, for everyone in the group **(Claude's call)**.

**Due dates**

- The 29th to the 31st fall on the last day of a shorter month and return to their day after it.
- Each due date is separate. An unpaid one stays overdue until it is paid or marked Paid another way, while the next ones carry on. Today a repeating expected transaction waits on its oldest date.
- Its status is one of: Not paid yet, Overdue, Paid, Paid another way.
- A person can type an actual amount on a due date with no transaction. This covers a bill paid from an account myFi does not hold.
- A changed amount, day or Repeat applies to due dates with no actual amount, no link and a date of today or later. Earlier ones keep what they had.
- A person can change the expected amount or date of one due date alone.
- One due date of an entered bill can be removed, such as a month that is skipped. It must have no link and no actual amount, not be marked Paid another way, and not count in a settled month. It takes its split entry with it, does not come back, and cannot be undone, so a confirm step says what goes. A bill that does not repeat has one due date: it is stopped or deleted instead **(Claude's call)**.
- Stopping a bill ends its later due dates. Paid and overdue ones stay. A bill with no payment, no actual amount and no split entry can be deleted; any other can only be stopped **(Claude's call)**.
- A bill that does not repeat can be deleted while it is unpaid, and its split entry goes with it if the entry's month is not settled. While it is paid, Delete is refused, and the refusal says what to undo first: unlink the transaction, clear the actual amount, or both. Then Delete works, for a private bill and for any member of a split one **(Claude's call)**.

Due dates that hold something are stored, as is every one up to today. Later ones are worked out from the bill, and stored when something first attaches to them **(builder's call on the storage)**.

## 6. Who sees and changes a bill

| Person | Sees | Can change |
| --- | --- | --- |
| Owner of an entered bill | Everything | Everything |
| Someone who can view the Paid from account, bill not split | The bill, its due dates and its payments | Nothing |
| Someone who can edit the Paid from account, bill not split | The same | The bill and its due dates |
| Someone outside the group who can see the account a split bill is paid from | "Split bill", the date and the amount, with no names, as today | Nothing |
| Member of the group that splits it | Name, Repeat, due dates, amounts and split, from the split's first due date on. Its linked transactions as today: date, amount, description, account name | An entered bill: name, amount, Repeat, due dates and the split. An account bill: the split only |

- Members have equal rights over a shared entered bill, as they have today over a recurring bill.
- They have the same rights over a split entry that no running split governs: the split of a transaction, and a due date of a split that ended. Any member reads, changes and removes it from Splits while its month is not settled, also a member who cannot open the account or the bill behind it. A change can also clear the typed actual amount, and then the entry is unpaid again **(Claude's call)**.
- An alert, a link or a history line that would name a bill the reader cannot open names the entry instead, or says "Split bill". It holds no ID of the bill **(Claude's call)**.
- Paid from is shown only to people who can see that account. While a bill is split, the payer alone picks it, as today. A new payer starts from their own default paying account. When the split ends, the owner's own pick applies again **(Claude's call)**.
- Splitting a loan or promotion bill shows the group the payment, never the balance, rate, term or other payments. The confirm step before its first split says so **(Claude's call)**.
- Only the bill's owner, or a person with edit rights on the Paid from account, can end a bill that is no longer split. A member who leaves the group loses sight of the bill, unless another row gives it to them.

## 7. The split

**On a bill.** A split has a group, a bill type, a percentage per member that adds up to 100%, a payer, and the first due date it covers. The percentages start from the bill type and can be changed for this bill.

- It makes one **split entry** for each due date it covers. Splits and settling count entries.
- An entry copies the payer and percentages when it is made. Later changes to the split, the bill type or the members never change an entry already made. One entry's bill type, percentages and payer can be changed alone, while its month is not settled. A linked transaction decides the payer, so then the payer cannot be typed. Another bill type brings its own percentages **(Claude's call)**.
- Entries are made through the current month, as recurring bills are today.
- When the bank corrects the amount of a linked transaction, the entry and everyone's part follow until the month is settled. An amount that a person typed stays.
- Ending the split keeps every entry with an actual amount and removes the unpaid ones in months that are not settled. The bill goes on as a private bill of its owner.
- A due date whose entry a member removed is the owner's alone. No split that is running takes it, of this group or another. A split that the owner starts later takes it when its start covers the date. What refuses or skips such a date never names the other group **(Claude's call)**.
- A bill that does not repeat has one due date, and its split follows it. When the date moves, the split's start moves with it **(Claude's call)**.
- It works the other way too. A new payer, bill type or percentages on the split of such a bill changes its entry, while the due date is unpaid and its month is not settled. Once it is paid, the split is not changed there: the refusal points to the due date, where the entry can be corrected. A linked transaction still decides the payer, and a settled month must be reopened first **(Claude's call)**.
- The payer is a member. The first linked transaction makes its account's owner the entry's payer, as today, so the credit goes to the person whose money it was. The link is refused when that person is not in the group.

**On a transaction.** A withdrawal or charge that pays no bill can be split alone, such as a dinner. It makes one entry with the transaction's amount and date, and no bill. The entry has a name and a comment that a person can type. The name starts as the bank's description and the comment starts empty. The transaction on the account keeps the bank's words **(Claude's call)**. When the bank corrects its amount, the entry follows until the month is settled, with the same percentages. An amount that a person typed stays, and so does the entry's amount once the account is in another currency. A transaction that is no longer money out is not split any more: its entry goes, also with a typed amount, and history keeps that amount in a line by myFi. An entry in a settled month stays. A transaction that pays a bill cannot be split itself: its button reads Split this bill and opens the bill's split.

**Settling** keeps every rule it has: fewest transfers, months in order, settled months locked, only the latest reopened, and unpaid entries moved to the next unsettled month. A settled entry keeps its amount whatever happens to the bill or account later. A transaction that pays an entry in a settled month cannot be unlinked from it, as today.

**Loans and promotions in a split**

- An entry's actual amount is the total of the transactions linked to its due date, up to the amount due. A link belongs to one due date and is never spread over two **(Claude's call)**. The account's own rules for what is paid and overdue stay as they are.
- Money paid beyond the amount due, such as extra principal, is not shared **(Claude's call)**. It is the payer's choice, and the group agreed to share the payment.
- The last payment of a loan, or the payoff of a promotion, is what the account still owes. Linking a payment late does not change the entry's amount. The exception is several last payments that are all linked weeks late: myFi can then count one for another month. When the balance stays overpaid for 7 days, the amount paid too much leaves the entry **(Claude's call)**.
- An entry counts toward settling once its due date is paid in full or marked Paid another way. A part payment waits. Paid another way uses the amount due.
- A payment typed on the account counts toward its due date while the bank has yet to report the other side. The bill lists it and reads Paid once the amount is reached. The entry waits until the payment is linked **(Claude's call)**.
- Linking the bank's record by hand also takes the place of the expected other side, so the money counts once. The two can be up to 7 days apart, and of several the nearest is the one. It works whichever comes first, the typed payment or the link. A bank posts on or after the day a person pays. So a payment typed after the bank's record was linked is matched with that record when its date is up to 7 days before the record's, or up to 3 days after: this week's payment is not taken for last week's record. After an unlink, the same two are matched first when the bank's record is linked again and they are up to 7 days apart, also when the amount is within 1% by then. When one typed payment and one bank record for that account are within 1% of each other, the two are matched, whichever comes first, and the typed payment gets the bank's amount. A record of the exact amount comes before one within 1%, then the nearest day decides. With several within 1%, or one further off, nothing is matched alone: the picker offers them first, and so do the suggestions. Between two currencies the typed amount is what arrived, and it stays **(Claude's call)**.
- When the bank corrects the amount of a transfer in one currency, the side that a person typed follows it, and history says so. When the money no longer went that way, myFi unlinks the two, also when both sides come from a bank.
- Between two currencies nobody can work out the side that a person typed. When the bank corrects the other side, or puts the two in two currencies, myFi unlinks the transfer, so the person can correct their side. History has both amounts from before and after, counted from the last correction that left the transfer in place.
- When the bank corrects the amount of a payment, the due date and its entry follow until the month is settled. A payment that is no longer money out is unlinked by myFi. So is one whose money in the bank of the account paid reported and now puts at 0 or less, and one that the bank's new currency for an account puts between two currencies **(Claude's call)**.
- When the bank corrects a payment between two currencies, what a person said arrived no longer holds, so myFi unlinks the payment. The money in that the other account's bank reports still holds, until that bank says that nothing arrived. As soon as a settled month is reopened, its payments and the transactions split alone in it follow what the banks corrected meanwhile, also when a bank is disconnected by then. Once a day myFi looks for every payment, transfer and split transaction that still differs from its bank, so a correction that failed is made within a day.
- Settling fixes the entry's amount. A transaction linked to a due date in a settled month cannot be unlinked, and its money is not counted toward another entry.
- When the account is removed, or its kind or details change so that it has no payments, the split ends. Its entries stay as a record under the bill's name.

**Card payments cannot be split** (owner decision). Split the purchase instead: the group shares what was bought, and the same money cannot be shared once as a purchase and again in the card's payment.

**Only US dollars can be split** **(Claude's call)**. Groups count in US dollars, so a new split of a bill, a transaction or a loan in another currency is refused. A split that a group already has can still change.

**A transaction links to a bill only in the same currency** **(Claude's call)**. This holds by hand, for a suggestion and for auto-confirm. A bill with a running split is in US dollars, with all its due dates. So is a bill that never had a Paid from account. One that has none any more keeps the currency of its last one. A due date keeps the currency its amounts were entered in. One that a group shared stays in US dollars after its entry goes, when it has a payment, a link or a typed amount. One that is not paid any more goes back to the bill's currency. Any other bill is in the currency of its Paid from account. Links that exist stay and can be removed.

**An amount and its currency are one value** **(Claude's call)**. A number never moves from one currency to another. The one exception is a bank that corrects the currency of an account: the numbers of the account and of its bills stay, under the right currency.

- A due date goes to another currency when its entry is removed, when its amount or payment is taken away, or when the bill gets another account. Its expected amount is then the bill's expected amount, which is in the new currency. Its old number goes nowhere: not to the bill, and not to a group's entry.
- When a person gives a bill an account in another currency, the amount saved with it is in that currency. Every unpaid due date takes it, overdue ones and those with an amount of their own too. Paid due dates keep their currency and amounts.
- A bill without an account keeps its currency, whatever else a person saves. It is the same when the account is removed, is not shared any more, or is taken off the bill. Only an account in another currency changes it.
- A new split changes no currency: only a bill in US dollars can have one.
- An expected amount typed in the same save that makes a due date unpaid is refused when that puts the due date in another currency. The reason says to save that first.
- A bill stays in US dollars when its split ends. If its own Paid from account is in another currency by then, the bill lets go of that account.
- A payment in another currency than the bill does not offer to become the bill's amount. A new amount for the bill leaves a due date in another currency alone.

**One debt, two records.** Today a mortgage can be a recurring shared bill and a loan account. Conversion cannot tell that they are the same, so it leaves two bills. An entered bill's menu has **This is a loan payment**, which picks a loan or promotion account. The bill's split moves to that account's bill from its oldest unpaid due date, and the entered bill stops. Every month that stays there, paid or not shared, also one from before the oldest unpaid due date, stays out of each split of the account's bill for good, so nobody pays it twice. A due date that someone moved into another month still counts for the month it was due in. When a member moves the bill, one that they do not see stays on it. A month is owed once: when a month stays on the entered bill, because another group or the owner alone still has it there, the account's due date in that month is marked Paid another way. Past entries and links stay as they are **(Claude's call)**.

## 8. Linking

The confidence rules do not change. Only what a transaction links to does.

| A transaction links to | On its own when | Otherwise |
| --- | --- | --- |
| A private entered bill | It is a synced charge, the only fit, within 7 days and 20% | Suggested |
| A split entered bill | The person turned on auto-confirm for that bill, and it is the only fit | Suggested |
| An account bill | The person turned on auto-confirm for that account, it is the only fit, and the amount is exact or the description was linked before | Suggested |

- A link marks one due date. Several transactions can pay one due date. A split bill's payments all come from one person's accounts, as today.
- A payment to a split loan from a second person links and counts for nobody when the due dates open to it are paid. It is refused when the oldest one open to it has another person's payment, unless all payments can go by date with it. A payment that was linked to the loan before is never refused: it passes that due date by, or counts for nobody **(Claude's call)**.
- What a person's payments pay of a split loan is the total they pay of the amounts due: for each due date their payments on it, at most its amount. It never gets less because of what the other person links, unlinks or has corrected. A person's own unlink, or a correction to a lower amount, takes away only what that payment paid. One that counts for nobody takes a due date that comes free, and gives it back when the payment that had it is linked again. A new payment never takes it **(Claude's call)**.
- A payment that is linked again takes back the due date it was unlinked from, on that loan. A payment that got that due date since without a person's link gives it up: one that counted for nobody does so again, and one that moved there goes back to the due date it came from. A payment that a person linked there since keeps it, and so does one that its owner unlinked and linked again since. So does one that moved there, when its owner would pay less without it, in total or in months paid in full. The returning payment then goes to the oldest due date open to it, or counts for nobody **(Claude's call, Ruling CI)**.
- Each payment of a split loan keeps the due date it has. After a link, an unlink, a correction and a new month alike, all go by date instead when nobody has less that way: no two people meet on a due date, and each person's payments pay at least as much of the amounts due as they do where they are. This is so for one person's payments too. While the amounts due are the same, a month that is paid then stays paid: a correction of 1 cent or a new payment does not open it again **(Claude's call, Ruling CJ)**. At the end of a loan the balance lowers the last amounts due. There a payment can still go by date to an older due date for the same total, as it does when each payment is linked on its day. Money beyond an entry's amount counts for nobody, so a payment that is no longer needed can count for nobody too.
- When the last payment leaves a split due date, its entry gets back the payer it had before. On an entered bill the amount stays after a person unlinks, and so does the payer until the amount goes too **(Claude's call)**.
- A payment that is taken away and linked again can pay the due date it paid before, also after the finance days changed. Several payments can be unlinked and linked again in any order: while nothing changed the loan since but unlinks and links of those payments, they pay what they paid before, and the due dates have the amounts they had. A payment that its owner linked again on the way has its due date by a person's link from then on **(Claude's call)**.
- A transaction still links whole, to one bill. For a split mortgage that one link pays the due date, lowers the loan and fills the entry.
- A member can link a transaction of their own account by hand to an unpaid entry of a split that ended, though they cannot open its bill. Link offers the entry by its name and its group. The bill's present name stays hidden **(Claude's call)**.
- A linked transaction carries the kind of what it pays: a bill, private or split, has the bill's words and tag. A transaction split alone is a split. "Expected transaction" is only for deposits and transfers. The link says whether its bill can be split, and never says so for a card **(Claude's call)**.
- A payment or a transfer is suggested, and links on its own, only between accounts of one currency. The same number in two currencies is not the same money. By hand it links across currencies **(Claude's call)**.
- A payment counts for what arrived, in the currency of the account it pays. Between two currencies the person types that amount, unless a linked transfer has it. The two amounts of a transfer between two currencies may differ, since each bank says its own **(Claude's call)**.
- History keeps the amount of a payment as it was linked, and what arrived when that is in another currency. A correction by the bank is a line by myFi on both accounts, with the values before and after. Someone who sees one of the two accounts reads that side's amount.
- The 1% rule, the question after a larger difference, undo, and rejected suggestions work as today for private bills. A split bill offers its new amount after any difference, as today.
- The question reads "Is this your City Utilities bill?" for every entered bill. The name opens the bill's page. For an account bill it stays "Is this a payment to Car loan?".
- A transaction that matches nothing offers **Make a bill**. The form opens with the name, amount, date and account filled in and Repeat on Monthly. Saving links the transaction to the first due date.

**Expected transactions that stay:** deposits, and the expected side of a transfer or payment typed on another account. Typing a future withdrawal on an account makes a bill with Repeat on Never, unless it names another account as its other side **(Claude's call)**.

## 9. Screens

**Navigation (Claude's call).** Bills joins the sidebar between Income and Finance day, with Splits indented under it. Splits is a screen of daily use, so it shows until the person closes the arrow. The phone tab bar has five places and is full: Bills takes the place of Splits, and tabs at the top of the screen switch between Bills and Splits.

**Bills**

```
Bills                                                   [Add bill]

Left to pay this month        Overdue
$252.50                       $187.50

Bill            Due            Expected   Paid from        Split              Status
Student loan    Dec 18, 2026    $187.50   Everyday                            Overdue
Phone           Dec 30, 2026        $65   Everyday                            Not paid yet
Rent            Jan 1, 2027      $1,850   Everyday         Household 50/50    Not paid yet
Car loan        Jan 5, 2027     $430.33   Everyday                            Not paid yet
Car insurance   Dec 21, 2027     $1,200   Bills Checking                      Not paid yet
```

- One row per bill, on its oldest unpaid due date, overdue first and then by date. A bill with more than one overdue date shows how many.
- Stopped bills and paid one-time bills are under Past bills, closed at first.
- On a phone a row stacks: name and amount, then due date and status, then the split.

**A bill**

```
City Utilities                                  [Split this bill] [...]
Monthly on the 21st | Paid from Bills Checking

Due               Expected       Last paid
Jan 21, 2027      $138.40        $138.40

Split   Household, Jordan 50%, Casey 50%, Jordan pays         [Edit]

Payments
Due             Expected    Actual     Transaction                     Status
Jan 21, 2027    $138.40                                                Not paid yet
Dec 21, 2026    $138.40     $138.40    CITY UTILITIES, Dec 21, 2026    Paid
```

- The menu has Edit, Stop or Delete, Auto-confirm and History.
- Opening a payment row shows its transactions, comments, actual amount, Paid another way, and this month's percentages when it is split.
- An account bill shows the same page without Edit and Stop, and with a link to the account. A card's has no Split this bill.

**Add bill** is one form: name, amount, due date, Repeat, Paid from, and Split with a group, which is off at first. When on, it shows group, bill type, payer and percentages. The phone's middle button opens it. "Already paid" adds an actual amount, so a shared cost paid in cash still takes one form. For a person who has a group and no accounts in myFi, Split is on at first and Paid from is hidden **(Claude's call)**.

**Splits** keeps its month view, totals and Settle up. Its rows are the entries. A row opens its bill, or its transaction for a transaction split. Recurring bills leave group settings; bill types stay there. The month says to which month Settle up moves its unpaid entries **(Claude's call)**.

**An account** still lists its upcoming bills with its transactions, dimmed and tagged Expected. A row opens the bill. The due dates of a split bill are listed too, on the account that its payer picked to pay them from. A person who sees the account and cannot open the bill reads "Split bill", the date and the amount, with no link. These rows are for reading: they change no balance, total or look-ahead **(Claude's call)**.

## 10. Finance day, look-ahead and Overview

- Amounts due, shared bills and expected withdrawals become one list, Bills to pay. Each due date appears once.
- Which finance day a due date belongs to, whose panel pays, what counts as a person's share, and what counts as spending all stay as `docs/design.md` section 7 says.
- An entered bill that is both split and paid from a visible account lands in that account's panel, as a shared bill does today.
- A split loan or promotion bill takes the whole payment from the paying panel and counts each member's share under Bills, like any shared bill. The account still counts the payment toward its balance.
- An overdue entered bill is an alert, like an overdue card payment, for the owner and people who can edit its account. For a split bill it goes to the payer alone. This settles the (open) item in `docs/design.md` section 10 that left overdue shared bills out **(Claude's call)**.

## 11. API, AI apps and history

- New operations: list, read, create, change, stop and delete a bill; change one due date; set and end a split on a bill; split a transaction and undo it. They replace the recurring bill, group bill and paid-from operations. The expected transaction operations accept deposits and transfers only.
- Changing the API breaks its current shape. No instance is deployed, so no old shape is kept.
- MCP: `list_bills`, `get_bill`, `save_bill` and `save_split` replace `save_recurring_bill` and the bill parts of `get_group` and `save_budget`. `get_month` and `set_month_settled` stay.
- Each bill has its own history. The group's history shows changes made to a bill while it is split, and never earlier ones. A bill split with a due date already paid gives two lines there: one for the bill, and one that reads as its payment **(Claude's call)**. Records made before this change stay readable where they are.

## 12. Converting existing data

| Today | Becomes |
| --- | --- |
| Recurring bill | A monthly bill owned by its payer, with a split from its start month. Stopped ones stay stopped. The payer's paid-from pick becomes Paid from |
| Bill made by a recurring bill | A due date of that bill, and its split entry |
| One-time shared bill made from a transaction and still linked to it alone | A split on that transaction. The history records which bills were made this way |
| Any other one-time shared bill | A bill with Repeat Never, its due date and its entry |
| Expected withdrawal with no other side | A private bill owned by the account's owner, paid from that account. Its past matches become paid due dates, with their expected and actual amounts. The date it waits on now becomes its one open due date, and dates it missed between then and today are not made, so no total changes. Dates once marked Paid another way stay in the account's history only |
| Expected deposit, or one side of a transfer | Unchanged |
| Card, loan and promotion payments | Account bills. Their links, planned payments and handled dates stay |
| Auto-confirm for a recurring bill, comments, open and rejected suggestions | Move to the bill or due date they belong to |

- Months, settlements, percentages, actual amounts and links keep their exact values. A deleted bill stays deleted, and its due date is not made again.
- The migration is one forward step with a test on data that holds every row of the table.
- **The check that decides it:** on the demo data, every month's totals and transfers, each panel's finance day totals, and the look-ahead's lowest point are the same before and after, apart from differences this document asks for. Each difference is listed in the pull request.

## 13. Changes to `docs/design.md`

- **Section 4, Shared bills,** is replaced by sections 5 to 7 here.
- **Section 5:** a future withdrawal typed on an account makes a bill.
- **Section 6:** what a split shows a group.
- **Sections 7 and 8:** one list of bills on the finance day. An amount due is a card's, loan's or promotion's bill.
- **Section 9:** the linking table.
- **Section 10:** overdue bills are alerts.
- **Section 2:** the non-goal on learning bills from past transactions stays.

The approved savings deposits design still holds. Its "expected expenses" are bills, and a promotion's payoff is paid from its payoff account. Whichever is built second updates the other's wording.

## 14. Order of work

One branch and one pull request, in stages that each pass every check:

1. The bill, due date and split records, the conversion and its tests. Splits works as before on top of them.
2. Private bills, linking, and the finance day on the new records. Expected withdrawals go.
3. Account bills, splitting loans and promotions, and This is a loan payment.
4. The Bills screen, the bill page, Add bill, navigation, and links from every place that names a bill.
5. MCP tools, in-app help, `docs/user`, the demo data and `docs/design.md`. Then delete this file and its plan.

## 15. Left to the builder

- Table and package names, and how due dates are stored, within section 5.
- Whether bills live in `internal/splits`, `internal/accounts` or a package of their own.
- Empty, loading and error states, and the exact words of messages.
- Tests: money tests come before the screens. Cover the split mortgage from bank transaction to settled month, a payment larger than the amount due, a due date on the 31st, a split ended halfway through a month, and a viewer who may not see the paying account.
