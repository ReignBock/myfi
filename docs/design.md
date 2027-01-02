# myFi design

What myFi is, whom it serves, and the decisions that shape it. This file describes the app as it is today. Change it in the same pull request as the behaviour it describes.

- How to use each screen: `docs/user`.
- Exact money rules, with their tests: `.claude/skills/money-rules/SKILL.md`.
- How screens look and read: `.claude/skills/screen-design/SKILL.md` and `.claude/skills/ui-conventions/SKILL.md`.
- Settings and deployment: `docs/deploy.md`.
- Designs approved but not built: `docs/superpowers/specs`.

Items marked **(open)** were chosen by the builder and may be revisited. Everything else is the owner's decision: ask before changing it.

## 1. Intent

myFi is a self-hosted finance app for one family. It replaces a spreadsheet and visits to each bank's website. It answers:

- How much money is there now?
- What has to be paid before the next time I sit down to do the finances?
- Where do the balances go if we keep to our Spending Budget?
- What do we pay, when, and is it paid?
- Who owes whom for split bills?

Success means the family uses it. When a family member wants a change, the owner builds it. Nobody gets told "that's how it works." Code quality serves that: small changes must be quick and safe to ship.

## 2. Non-goals and anti-goals

**Non-goals**

- Financial advice. myFi shows numbers and warns about dates and shortfalls. It does not say what to do with money. The one exception is a Savings deposit: myFi suggests a larger one when a 0% promotion would be short, and a corrected one when the person moves another amount.
- Moving money. A Savings deposit is a plan and a reminder. The person makes the transfer at the bank.
- Currencies other than US dollars. An account in another currency is listed, shows its amounts in that currency, and counts in no total (open).
- Investments, taxes, spending categories, and money set aside in buckets. A Savings deposit is a planned transfer, not a bucket.
- Learning pay or bills from past transactions. People enter them; myFi matches what arrives.
- Notifications outside the app.
- Import from other finance apps.

**Anti-goals: a failure even if it works**

- The family stops using it because it is slow, clumsy, or confusing.
- Money math wrong by a cent, or a difference that is hidden.
- The same money counted twice.
- An estimate shown as a fact.
- A total that does not open to the transactions behind it.
- Private data shown to someone it was not shared with.
- A problem nobody sees, such as a broken bank connection.
- An amount or a link that changes with no trace and no undo.

## 3. People and sign-in

- Sign-in is OIDC only. myFi has no passwords or tokens of its own. Group membership decides who is a person and who is an administrator, and is checked at every sign-in and on every token that carries groups.
- A person sees their own data and what others share with them. Connecting a bank is optional: a person can use myFi for split bills only.
- An administrator is a separate login with no finances. They list people, relink a sign-in ID, remove and restore access, and see the instance's health and the administrator log. This list, and that a login in both groups gets administrator access only, are open. No administrator page shows an amount.
- People are keyed by the provider's `sub`.
- Removing a person's access keeps their data and history. Their accounts stop syncing. Accounts they shared stay visible to the people they shared them with (open).

## 4. Bills and splits

- A **bill** is something that has to be paid, once or on a repeat. A **split** is an agreement that a group shares a bill, or one transaction. A **transaction** shows that a bill was paid. It never makes a bill by itself. A person can make one from it.

**Two kinds of bill**

- A person enters a bill: a name, an amount, a first due date, a Repeat (Never, Monthly or Yearly) and an account it is paid from. That account can be a card, or left empty. The default paying account of the payer's own Personal panel pays then.
- A card, loan or promotion account with its details has a bill of its own. Its amounts, dates and paid status come from the account (section 8). Nobody creates or deletes it.
- When a loan is both an entered bill and an account, **This is a loan payment** makes them one. The split goes on with the account from the oldest unpaid due date, and the entered bill stops. A month stays on one of the two, so it is owed once. The account's due date is Paid another way in a month that stays on the entered bill, also one paid ahead. A group that splits the account already shares that month as paid. An unpaid month goes from the entered bill when the account has it paid. Nobody can take that mark back while a bill that moved to the account has the month. Once none has it, since the bill or its due date is deleted, Undo gives the month to the account.

**Due dates**

- Each due date has its own expected amount, actual amount and status. An unpaid one stays overdue while the next ones carry on.
- The 29th to the 31st fall on the last day of a shorter month. The bill keeps the day it was given, also when its first date is in a shorter month, or its repeat changes there.
- A changed amount, day or Repeat applies from today on, to due dates that nothing pays yet. One due date can be changed or removed alone. A removed one does not come back.
- A person can type an actual amount when no transaction will arrive.
- Stop ends the due dates from today on and keeps the rest. Only a bill with nothing paid can be deleted.

**The Bills screen**

- Upcoming lists each bill once, on its oldest unpaid due date. A bill that is stopped or due once leaves it when nothing is left to pay.
- Paid lists the paid due dates of one month: those that are paid or Paid another way on the bill's own page, with the same amounts and split, and for the same people. Someone who left a group sees no name for what it split before. A due date is in the month it was due, also when it was paid later. One Paid another way without an amount of its own counts at the amount that was due.
- Paid has two totals, Bills paid and Card payments. They are never added up, because a card payment can hold bills charged to that card. Loans and promotions count in Bills paid.
- A payment of a card, or the part of it, that counts toward no due date has a row of its own on the day it was paid, on the card's bill and in Paid. So Card payments has every cent linked to a card once, except part of an amount due that is not paid in full yet, which waits in Upcoming. Loans and promotions have no such row: extra principal is not a bill.
- A month that stays on an entered bill after This is a loan payment is there once: the loan's row shows only to someone who does not see the bill's.
- Paid goes back 12 months, whole months only, because the due dates of cards, loans and promotions do.
- The screen's menu has Stopped bills, each with the day it stopped, and Older bills: those that do not repeat and were due before the first month of Paid. Every bill is in Upcoming, Paid or one of the two.

**Who sees and changes a bill**

- A bill that is not split belongs to its owner. People who can see its Paid from account see it, and people who can edit that account can change it.
- Members of the group see a split bill from the first due date that the group shares: its name, due dates, amounts, comments, split and linked transactions. The split form says so when a due date it covers has a comment. They can all change an entered one. Of an account's bill they can change the split only, and they never see the balance, rate or term.
- Any member can read, change and remove the entry of a transaction split alone, or of a split that ended, while its month is not settled. A due date whose entry a member removed belongs to the owner alone, and no split that is running takes it again.
- Someone who sees the paying account but is not in the group reads "Split bill", the date and the amount.
- The payer alone picks Paid from while a bill is split, and only people who can see that account are told which it is. A new payer starts with their own default paying account. When the split ends, the owner's pick applies again.

**Splits**

- Only the owner of a bill splits it, or moves its split to another group. So the owner is in the group when a split starts. The members can then change the rest of the split, or end it. A split bill becomes the payment of a loan only for the owner of that loan.
- A split group has up to 4 people with equal rights. Its creator is the first member. A person can be in several.
- A bill type has a default percentage per member, which add up to 100%. A split takes them, or has its own.
- A split makes one entry for each due date it covers, through the current month. The entry copies the payer and the percentages. Later changes to the split, the type or the members never change an entry already made (open).
- Ending a split keeps the paid entries and removes the unpaid ones in months that are not settled. The bill goes on as its owner's.
- A transaction that pays no bill can be split alone. Its entry follows the bank's amount until the month is settled. When the bank says that it is no longer money out, or that its account is in another currency than US dollars, the entry goes, also one with a typed amount, and history keeps the amount.
- A card's payment cannot be split, because the purchases on it can. The same money must not be shared twice.
- Only US dollars can be split. A bill's amount never moves from one currency to another as a number. A bill without an account keeps its currency. When it gets an account in another currency, the amount saved with it is in that currency, and its unpaid due dates take that amount.

**Splitting a loan or promotion**

- The account's owner starts the split. The payer's finance days then decide its due dates for everyone.
- An entry gets the payments linked to its due date, up to the amount due. Money on top of it, such as extra principal, is not shared.
- An entry counts toward settling once its due date is paid in full, or marked Paid another way. Marked so, it shares the amount due. The mark can be taken back until its month is settled. When that makes a payment count for another due date, myFi asks first and names the payment. Marking the same due date again puts the payment back. A mark that would change nothing is refused: the due date is paid, and its payment can count for no other one.
- A typed payment counts on the account at once. Its entry waits until the payment is linked.
- The last payment shares what the account still owes. When what it owes falls, the amount shared goes down only after 7 days, because a bank can report a payment and the balance on different days.
- Two people can pay the same loan. Each payment keeps its due date, and what one person links or unlinks never lowers what the other has paid. One exception: unlinking a payment right after linking it gives the state before the link. A payment that is not needed counts for nobody. When it takes a due date that an unlink left free, it gives that one back once the payment that had it is linked again.
- An entry that an ended split kept stays with its group, and so do its payments, also when a split with another group covers its month. When its payment is unlinked, or its Paid another way mark is taken back, the entry goes and the running split takes the month.
- When the account is removed, no longer has payments, or is no longer in US dollars, the split ends. Its paid and settled entries stay.

**Settling**

- Each month settles with the fewest transfers. Months settle in order. A settled month is locked, and only the latest one can be reopened (open). Settling moves every unpaid entry to the next unsettled month (open).
- The amount of an entry comes from its linked transactions when it has any. It cannot be typed over while a link exists (open). An entry has one payer, so all its linked transactions come from one person's accounts (open). The first linked transaction makes the owner of its account the payer. The link is refused when that person is not in the group. What a person paid stays theirs when the account is removed. When a person unlinks the last transaction, the due date is open again: the amount goes, and the earlier payer is back.
- When a bank corrects the amount of a transaction, its entry follows until the month is settled. So does the due date that a payment of a loan or promotion counts for when the bank corrects its date. In a settled month it follows once the month is reopened.

**Accepted limits**

- **A late payment without finance days.** A due date that has just left the list of 12 months takes payments up to its own date. A later payment for it moves to the next due date.
- **A loan's last payments, linked weeks late.** They can land in another month than when linked in time. $400 paid in November and $5 of interest paid in December can both count for November. The order of linking can matter for part payments, such as $100 and $300 of $400. A refund less than 7 days before an overpaid payoff can leave $1,000 shared instead of $700. The person compares the last months with the bank.
- **A balance that is late.** On the finance day a loan is first synced, or up to 7 days after a refund, the amount shared can follow the older balance.
- **One person's payments go whole, by date.** Payments of $850, $1,850 and $1,000 for two months of $1,850 give the first month $2,700 and the second $1,000.
- **A payment linked again** can count for nobody until a due date opens, when another person's payment has its month or the other person would have paid less. A part payment that moved to another month stays there.
- **A settled month keeps its payment.** When an old unpaid month leaves the list, the later payments move up. A settled month in between keeps the payment it has. Its own payment then counts for nobody, and the next month stays overdue.
- **A payment corrected twice.** A late $1,000 that the bank makes $150 can go to an older month that is open. It stays there when the bank makes it $1,000 again. What that month does not need then counts for nobody.
- **Details corrected after a payment.** A wrong end date removes a payoff that a member split 70% and 30%. When a payment is linked before the date is corrected that day, the payoff comes back with the percentages of its bill's split.
- **The end of a loan compares totals.** With $10 owed in due dates of $4, $4 and $2, unlinking the second $4 moves the $2 to the second due date. The credit is $6 either way.
- **One payment, two records.** $925 typed and $935 from the bank, linked by hand as a payment, count as $1,860. So do a payment and its record more than 7 days apart, and one that waits for an answer in Suggestions. The person accepts the suggestion, or unlinks the payment and links it with An expected transaction, or deletes the typed one.

## 5. Accounts

- **Kinds:** checking, savings, credit card, loan, 0% promotion. A card can also hold 0% promotions, because some lenders put them inside a card account.
- **Synced:** SimpleFIN Bridge sends balances and transactions. The bank is the source of truth: nobody can edit a synced date, amount, description, or balance. A synced account takes bills and expected deposits, not typed transactions. On any account, a withdrawal with a date to come, or with a Repeat, makes a bill.
- **Manual:** the person enters a starting balance and adds transactions. For a card, loan or promotion myFi predicts the balance after each due date. The person confirms or adjusts it. A prediction is an estimate until then.
- **Both sides of a payment:** a transaction typed on a manual account can name the other account. A manual one gets the opposite transaction, linked. A synced checking or savings account gets an expected transaction, which the bank's own transaction of the same amount replaces when it arrives. A synced card, loan or promotion gets a linked payment. Either way the money counts once.
- **Sync:** once a day at a random minute, and on Sync now, at most every 15 minutes and 10 times a day per connection. SimpleFIN Bridge allows 24 requests a day, 90 days each. A first sync reads back as far as the bank allows, over several days when needed.
- **A savings account** can have one Savings deposit: an amount that goes in on every finance day, from a named checking account. It can be the payoff account of 0% promotions (section 11).
- SimpleFIN sends no due dates, rates, minimum payments, or login page. People enter those.
- **Linked payments** to a manual account show in its Transactions. There is no separate list of payments.
- **Loan types:** mortgage, auto, student, personal, other (open). Escrow is offered on a mortgage only.
- **Removing an account** deletes it, its transactions and its history, and cannot be undone. Transactions linked to a split bill or to a payment on another account stay there as a record. Such a payment of a loan or promotion still counts as made by the person who paid it. A later sync does not bring the account back.

## 6. Sharing and privacy

- Every account is private until its owner shares it with a person, to view or to edit.
- View: see the account and add comments. Edit: also link, confirm, change details, add transactions, and change the bills paid from it. Owner only: the bank connection, sharing, hiding, removing.
- A transaction that a group splits, or that pays a split bill, is visible to the group's members: its date, amount, description and account name. Nothing else from the account is.
- One person connects a joint account and shares it. myFi does not look for the same account connected twice.
- An action that needs both accounts needs edit rights on both (open).

## 7. Finance days

- A finance day is a day of the month on which a person does their finances. It is not a payday. Each person sets their own, and the viewer's own days decide, also on shared accounts.
- An amount due, or a bill's due date, belongs to the last finance day before its date. Pay counts toward the first finance day on or after its date. Bills round down, pay rounds up.
- Income is set up on its own screen, not on the finance day. Pay due on a weekend or a Federal Reserve holiday comes the business day before (the default) or after, or keeps its date. Employers differ, so this is a setting on each income. The holidays are worked out by rule for any year, so nobody has to import a calendar.
- The current finance day is the latest one on or before today. Past days and the next one can be viewed, not changed. Later days are not shown, because most of their amounts would be guesses.
- A past finance day is worked out from today's data. Nothing is stored per finance day except a Savings deposit ticked Done, and nothing has to be marked done (open).

**Panels.** A budget belongs to a group of accounts that exactly the same people can see: Personal, and one per set of people. A panel has a Spending Budget per period, the pay into its accounts, and a default paying account. Anyone with edit rights on all its accounts can change them.

**Spending** is money out of the panel's accounts and charges on its cards, on the day of the purchase. Transfers, card and loan payments, and payments linked to a bill do not count. A possible transfer or bill payment that is not linked is listed for the person to link. A split bill or loan counts as each person's share, under Bills, whoever paid it. The look-ahead follows the cash instead: the panel that pays loses the whole amount, so its balances match the bank (open). A bill that a person marked paid, with a typed amount or Paid another way, is covered and no longer comes off.

**Savings deposits.** What is left of a person's own Savings deposit for the current period is allocated, like an amount due. It raises Allocated on finance day and lowers Balance after allocation until it arrives in savings, when that figure rises again. When a deposit is ticked, or arrives before checking shows it leaving, the figure reads high until the bank catches up. Each deposit is a step in the panel of its From account, after what there is to pay. The step is done when the money arrives, or when the person ticks Done because they moved it. A tick counts for the period that holds its date, so a change of finance days never loses it. A new amount, From account or person removes the ticks (open). A past finance day shows no such step, because nothing stores what the deposit was then.

**The look-ahead** runs 12 months (open). It starts from today's checking and savings, adds pay, and takes off amounts due, bills, expected transactions and the Spending Budget. Money out and transfers that a person typed for a later day move on that day. What is typed for a day before the next finance day also comes off After this finance day, and a payment typed ahead still comes off Balance after allocation. For the current period it takes off only what is left of the budget, plus card charges not yet covered by an amount due. It marks the lowest day and its largest item. It is how the family saves for a yearly bill: the bill sits on its date, and the lowest point shows whether there is enough.

In the look-ahead, each finance day moves the viewer's Savings deposits from their From accounts to savings. A promotion's payoff leaves its payoff account, and its regular payments leave its Paid from account. The look-ahead has only what its viewer can see, and section 11 says where Savings cover differs.

## 8. Amounts due

An amount due is a due date of a card's, loan's or promotion's bill.

- A card's payment follows its setting: in full by the due date (the default), in full every finance day, or a set amount each month. A planned payment for one date wins. It can change until that date has passed. People pay cards differently, so this is a setting and not a rule.
- Paid means linked payments, oldest amount first, each cent once. A payment from before the finance day pays a promotion account's payoff when it is certain that the balance of that day does not have it. An uncovered amount past its date stays overdue until it is paid or marked Paid another way.
- **A card's debt counts once.** A card's balance still has what an earlier due date left unpaid, so a later amount due leaves that out. The unpaid past due dates of a card paid in full are one, the newest, overdue since the oldest, as on a card statement. What is overdue is never more than the card owed on the current finance day, or without finance days on its newest past due date, so a payment that is not linked does not leave too much. Paid another way closes all of it, and later payments count for later due dates. A payoff inside the card that is not paid counts once too. A card paid a set amount keeps each due date.
- A change of an account's details starts with the next due date. A change leaves every past due date its date, its amount and its Paid another way mark. Payments go to the oldest due date first, before and after a change.
- A new amount applies from the first due date that is today or later. When that one is paid ahead, the rest of the new amount is due.
- A new due day applies to this month when its date is today or later and this month has had no due date yet. Else it applies from next month.
- A due date older than 12 months is not listed. It still takes the payments dated before the finance day of the next due date, so an old unpaid month never takes a later month's payment. Without finance days it takes those up to its own date. When an open month leaves the list, the later payments move up one due date, for shared ones within the hour.
- The changes of one day are one change. The first details can be corrected on their day, for the past months too, until a due date is marked or a group shares one.
- A payoff is one event. One that has passed and is paid, part-paid or marked stays as it was. Any other gets the new date. When that date has passed too, the payoff is overdue, and takes no payment from a due date that was past before. On a promotion account, the payoff cannot move to the day of a past payment.
- An account that changes its kind starts anew. It has no due date from before its new details, and its marks go. Changing the kind back does not bring them back.
- A 0% promotion is paid off a set number of days before it ends, 30 to start with. The payoff replaces that month's payment. On a promotion account its amount is what is owed less the unpaid due dates before it, so paying everything listed pays exactly what is owed. Every screen shows this one payoff amount. A payment marked Paid another way comes off it, also while the bank's balance does not show the payment yet. The warning and Savings cover name what is left to pay instead: the payoff and the overdue payments. Only payments still to come can clear a warning, never a missed or unlinked one. The warning starts 30 days before the payoff date, and says what the back-interest would be if a balance were left. Back-interest is always an estimate, because lenders do not state it. A promotion's payment may be $0.

## 9. Linking

myFi links what is certain, asks when it is not, and every link can be undone.

| A transaction links to | On its own when | Otherwise |
| --- | --- | --- |
| A bill that is not split | It is a synced charge, the only fit, within 7 days and 20% (open) | Suggested |
| A split bill | The person turned on auto-confirm for that bill, and it is the only fit | Suggested |
| A card, loan or promotion payment | The person turned on auto-confirm for that account, and it is the only fit. It also needs the exact amount or a description linked before | Suggested |
| An expected deposit or transfer | It is the other side of a typed transaction, and the amount is the same | Suggested |
| Pay | It is a synced deposit, the only fit, within 7 days and 20% | Suggested, or asked for on the finance day |

- When a person links or types a payment, its other side within 1% is matched too, if nothing else fits. The typed one gets the bank's amount.
- A record that is already linked as a payment is suggested as the other side of a typed one when several records within 1% fit it, or when the two are up to 7 days apart but too far to link on their own. Nothing is paired without that answer. A payment typed without the other account is asked about only when the amounts are the same.
- A charge within 1% of the bill it pays is paid. Nothing to tap. A larger difference waits for one answer: what to expect next time, or Got it for a one-off. A split bill offers its new amount after any difference.
- A repeating amount changes only when a person says so.
- Pending transactions are never linked. Banks change them when they post (open).
- A transaction links whole, never in part, and to one due date (open). Several can pay one due date.
- A transaction links to a bill only in the bill's currency. A payment or transfer is suggested only between accounts of one currency. By hand it can cross currencies.
- A payment to an account in another currency counts for what arrived there, in that currency. A linked transfer says how much, or else the person does. When a bank corrects such a payment, myFi unlinks it, because the typed amount no longer holds.
- When a bank corrects a payment, what it paid follows. One that is no longer money out is unlinked by myFi. Once a day myFi looks for links that still differ from the bank.
- A transaction whose link a person removed is not linked by itself again. It goes back to the suggestions. A rejected suggestion does not return.
- Pay that has not arrived counts for 7 days after its date, then stops.

## 10. Attention

- An **alert** (red circle) means something went wrong or a date passed: an overdue payment or bill, a promotion past its date with a balance, a sync that failed, a bank that is disconnected.
- A **warning** (yellow triangle) means an answer or a check is needed: a possible link, a different amount, a balance to confirm, late pay, a payoff coming up, a payoff account that will not cover it, a Savings deposit to raise or correct, a rate that may have changed, missing details.
- Suggestions lists all of them. When what the finance day asks cannot be worked out, Suggestions and Overview say that a part is missing, with Try again, and never that nothing waits. Overview names the alerts and counts the warnings. Each button opens the control that handles the item.
- The server builds the list, so the pages, the API and AI apps agree on it.
- Payoff, shortfall and rate warnings go to everyone who can see the account, and each person dismisses them for themselves. A suggested Savings deposit goes to the person whose deposit it is. Without a deposit it goes to each person who can edit the savings account and has finance days. Only people who can edit a promotion are asked for its payoff account. Bank problems and a new account's kind go to the owner of the account. Every other item goes only to people who can edit the account.
- **One item per problem.** The shortfall warning is one item for all the promotions that are short. It leaves out a promotion that a suggested raise stands for, and one whose own 30-day warning says what its payoff account lacks. Both stay out after that item is dismissed: the person has answered for them.
- **A dismissed shortfall** comes back when it grows. The dismissal keeps what each promotion was short. It holds while every promotion in today's shortfall was short then, and today's total is at most what those same promotions were short then. A promotion that is covered or paid since then counts for nothing, so it never hides another that grew. The dismissal clears when nothing at all is short.
- **A dismissed raise** holds while the total short does not grow and each promotion it stands for was short then. A dismissed correction holds while the amount moved stays the same.
- An overdue split bill is an alert for its payer alone. An overdue bill that is not split is one for its owner and the people who can edit its account.

## 11. Loans and savings

- A loan's page splits each payment into principal, interest and escrow, from real balances where they exist and from the rate where they do not. It shows interest paid and to come, and every payment to the end of the loan.
- Pay faster or save compares both choices on the day paying faster ends the loan, with the same money spent every month. It compares money in hand on one date and guesses nothing after it. Taxes are left out.
- A savings rate is typed as an APY with the date it took effect. On a synced account a person marks the bank's interest payment once, and myFi recognizes the later ones. From the newest one it works out the rate the bank paid, and warns when that differs from the typed rate by more than 0.10 points. On a manual account each interest payment is marked, and no check runs.

**The payoff account.** Each 0% promotion in US dollars is paid off from one savings account, never from several.

- A person with edit rights on the promotion chooses it: a US dollar savings account, not hidden, that they and the promotion's owner can see.
- Nobody has to choose when the owner sees only one such account. Every viewer then gets the same one. With two or more, myFi asks someone who can edit the promotion and sees at least two of them. While a group splits the promotion, it asks only when the payer sees one of them. Anyone else has nothing to do, and sees no Savings cover until an account is chosen.
- A chosen account that is hidden, or that the owner can no longer see, counts as not chosen until that changes back (open).
- Someone who cannot see the payoff account sees no Savings cover for the promotion.
- While a group splits a promotion account, its payer pays the payoff. When the payer cannot see the payoff account, the payoff leaves the payer's own Paid from account and Savings cover does not show (open).

**The Savings deposit**

- It is set with Change beside its figure on the savings account's page, not in Account Settings.
- It belongs to the person who set it last and repeats on that person's finance days, because it is a transfer one person makes. So everyone who sees the account gets the same dates and the same answer. Only that person has it allocated, and as a step.
- Money in to the savings account counts toward the period it arrives in, from any account. Interest, pay and refunds that are linked do not count.
- It counts nothing while its savings account or its From account is hidden or not in US dollars, or while its person has no finance days or no access to myFi (open). It counts again once that is put right. Savings cover then errs low.
- It ends, with a line in the account's history, when one of the two accounts is removed or changes its kind, or when its person can no longer edit the savings account or see the From account. So hiding one's own account only pauses one's own deposit. An owner who hides an account ends the deposit that another person makes into or out of it. Removing the savings account leaves no line, because its history goes with it.

**Savings cover** says whether the payoff account should hold enough on a promotion's payoff date: Covered, or Short and the amount.

- It starts from the balance today. It adds the deposits still to come and takes out the other money that leaves the account, both through that date. Then it takes the promotions in date order. A short one leaves nothing for the next until more comes in.
- The other money is the amounts due and later payments whose Paid from is the account, the bills paid from it, expected money out on it, and money out typed on it for a later day. The Spending Budget and anything without a Paid from do not count, also when the account is the panel's default paying account. The look-ahead does take those from it.
- A payment that is linked to a promotion account comes off its payoff once. While the lender's balance is unchanged since before the payment, the payment is on its way and comes off. The lender's first balance cannot show that, and neither can unchanged balances once the lender lists the payment itself: both are doubt. A balance that fell by at least the payment has it. Anything else is doubt, and so is a balance that a person types: the payoff then stays whole. A Short that is wrong goes away with the next balances, but a Covered that is wrong can cost back-interest. In doubt myFi suggests no raise for up to 30 days.
- A payment that is typed on a manual promotion account for a later day, and that the bank reports sooner, comes off the payoff from the day it left.
- A payment typed for a later day is the same money as what it pays. From another account than the payoff account it lowers the payoff only when it is dated through the payoff date, and never for a promotion inside a card.
- A typed transfer that the bank has yet to report closes the allocation. Savings cover still counts it as to come.
- The whole balance counts, so an emergency fund belongs in another account. Savings interest never counts, so the check errs low.
- It counts a promotion that a viewer cannot see, or it would say Covered when it is not. That viewer reads "Another promotion" with its date and amount.
- It answers for the payoff date alone. An account that runs below 0 for some days before a deposit arrives shows in the look-ahead, not as Short: a larger deposit would not help a bill due before the next finance day.
- An overdue payment of a promotion counts on its payoff account only. The look-ahead still takes it from the Paid from account, so the two can differ by that payment.

**Suggested deposits**

- **Raise:** the smallest deposit, in steps of $5, that covers every promotion a deposit can help. One to pay off before the next finance day stays short.
- **Correct:** the last 3 periods each brought exactly the same amount, and it is not the deposit. It looks only at periods that began on or after the day the deposit was last set and the day its person last changed their finance days. Older periods say nothing about the deposit on these days.
- No correction lowers a deposit while a promotion is short already. Else a correction stays, even when the corrected deposit leaves a promotion short. It says what is really moved, and without it Savings cover would count money that does not come. A raise then says what is needed. While habit and need differ, the two take turns, at least 3 periods apart.

**Accepted limits**

- **Money on its way.** When the bank shows the money leaving the From account days before it arrives in savings, the deposit stays allocated until it arrives or the person ticks Done.
- **A record that waits for an answer.** A bank record that fits a typed transfer stands for it until a person answers, also a record from the period before. So nothing counts twice, but the deposit can ask for too much. One tap clears it.
- **A changed typed amount.** When someone changes the expected amount of a typed transfer so that the bank's record is more than 20% away, they said it is another amount. Both count until a person links them (open). The step can then close too early. Savings cover counts only what arrived.
- **A transfer that repeats.** Once the bank reports the first date of a repeating typed transfer, its later dates count beside the Savings deposit in the savings account's look-ahead. That line is too high until the person deletes the repeat. The deposit replaces it.

## 12. History

- Every change to shared or financial data records who made it, when, and the values before and after. Display settings and dismissed warnings are not recorded. A change made through an AI app is marked AI.
- A recorded amount keeps the currency it was in then. An older record without one is in US dollars when nothing in the database is in another currency. Otherwise it is in US dollars when it belongs to a manual account in dollars, or to a bill that the record says is paid from one. Any other says that its currency is not known. Amounts of groups and panels are always in US dollars.
- An account, a bill, a group and a panel each show their own changes. A group sees the changes made to a bill while it is split, and none from before. Profile shows changes to the person's finance days and AI switches. History in the sidebar shows everything the person can see.
- A change of a payoff account or a Savings deposit is in the history of the promotion's account or the savings account. A reader who cannot see the other account learns that there is one, as for Paid from, and never which one.
- A link to a bill that is not split, or to pay, that myFi makes by itself names myFi. One made through a person's auto-confirm, or for the other side of a transaction they typed, names that person.

## 13. API and AI apps

- `api/openapi.yaml` is the contract. Every screen uses the same documented API.
- An API token is a JWT from the OIDC provider and always acts as one person.
- MCP at `/mcp` is a second front for the same services, with the same rights, validation and history. Every API operation has a tool, or a reason in `internal/mcp/excluded.go`.
- Each person has two switches, Allow AI access and Allow changes, both off at first. Only the app changes them, and they are read on every request. They cover `/mcp` only: an API token a person gets for their own script skips them on purpose (open). A token for one is refused by the other.
- Tools take dollars and percentages as text, such as "1234.56", so a model cannot get the unit wrong. There are few tools, with plain names.
- Setup tokens and bank addresses with credentials never pass through MCP. myFi does not read documents or run a model.
- AI apps sign in with one public client registered ahead of time. Client ID Metadata Documents were the first choice, but the provider in use did not offer them.

## 14. Technology

- **Go** holds the data, the money math and the API. **Svelte** with TypeScript makes the pages, an installable web app. Go compiled to WebAssembly was rejected: it adds megabytes to the first load.
- **PostgreSQL** is the only state. Migrations only go forward and run at start.
- One image serves both. It runs as a non-root user, reads its settings from environment variables (secrets also from `*_FILE`), listens on one HTTP port with health and readiness endpoints, and writes structured logs to standard output. TLS ends at the reverse proxy.
- Bank access addresses are sealed with `MYFI_ENCRYPTION_KEY`. They are never logged, shown, or sent through the API.
- The Content Security Policy blocks inline styles. No component library is used, because most set them.
- Offline, the app shows the last data it loaded and says so. A new release clears that data, because its pages can read another shape. Changes need a connection.

## 15. Checks on every pull request

- Formatting and linting: `golangci-lint` with `gosec`, Prettier, ESLint, `svelte-check`, Redocly.
- Go tests with the race detector and a real PostgreSQL. Money math has table tests and property tests, written before the screen that shows it.
- Vitest for page logic. Playwright on phone and desktop sizes, dark and light.
- Generated code matches `api/openapi.yaml`. Every API operation has an MCP tool or a reason.
- CodeQL, `govulncheck` on the source and on the binary in the image, `npm audit` on the shipped packages, and Trivy on the image.
- The check and end-to-end jobs run inside `nix develop`, so their tools match the development shell. The npm Playwright version matches the browsers from nixpkgs.
- Pull requests are squash merged. The title decides the release, which publishes a tag, the image and the documentation site.
