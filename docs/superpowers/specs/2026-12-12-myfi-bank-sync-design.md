# myFi phase 2 design: accounts and bank sync

Date: 2026-12-12. Builds on `2026-12-11-myfi-design.md` (the first design). Everything in the first design still holds unless this document changes it. Section 12 lists the changes.

Marked **(Claude's call)** or **(builder's call)** where the owner did not decide. Everything else is an owner decision.

## 1. Intent

Today the owner logs into each bank's website, copies balances and amounts due into a spreadsheet, and uses formulas in it to guess what comes next. The owner is replacing that spreadsheet for three reasons:

- Too much manual entry.
- The predictions are unreliable.
- It shows totals without the transactions behind them: "$X is owed", but not which charges made it up.

Phase 2 answers two questions without visiting any bank site: how much money do we have right now, and how much is due on cards and loans before the next time I sit down to do the finances. Every total opens to the transactions behind it. Shared bills from the first version take their actual amounts from real bank transactions instead of typing.

The spreadsheet is not an input. myFi does not import it and does not copy its formulas.

## 2. Goals, non-goals, anti-goals

**Goals**

- Balances and transactions arrive from the banks through SimpleFIN Bridge, once a day and on request.
- Accounts SimpleFIN cannot reach are added by hand, and myFi predicts what happens to them. The person confirms or corrects every prediction.
- Each card and loan shows what is due, when, and which finance day covers it.
- Every balance and amount due opens to its transactions.
- A synced transaction links to a shared bill or to a card or loan payment, first by confirmed suggestion, later automatically if the person turns that on.

**Non-goals**

- No budgets, categories, recurring-income detection, or balance forecast beyond the next due amounts. Those are phase 3.
- No back-interest estimates, 0% cutoff warnings, or interest paid and still to come. Those are phase 6.
- No savings interest tracking. That is phase 7.
- No notifications (phase 9). Everything shows inside the app.
- No financial recommendations, as in the first design.

**Anti-goals**

- A prediction shown as a fact. Every predicted value is labeled as predicted until the person confirms it.
- A number that cannot be traced to its transactions.
- One person's private account, or any transaction in it, visible to someone it was not shared with. The only exception is a transaction linked to a shared bill (section 6).
- Synced data that anyone can change.
- Silent failure. A broken bank connection or a sync error is always visible.

## 3. SimpleFIN facts this design relies on

Checked 2026-12-12 against `https://www.simplefin.org/protocol.html` (protocol 2.0 draft) and the Bridge developer guide at `https://beta-bridge.simplefin.org/info/developers`.

- **Per account:** `id`, `name`, `conn_id`, `currency`, `balance`, optional `available-balance`, `balance-date`, optional `extra`. Each connection names its institution.
- **Per transaction:** `id`, `posted` (0 while pending), `amount` (positive is money in), `description`, optional `transacted_at`, optional `pending`, optional `extra`. There are no payee or memo fields.
- **Not provided:** statement balance, statement date, due date, minimum payment, credit limit, interest rate, loan term. A bank may put some of these in `extra`, but nothing promises it.
- **Access:** the person creates a setup token in SimpleFIN Bridge. The app claims it once with `POST` and receives an access URL that contains credentials. `GET /accounts` takes `start-date`, `end-date`, `pending=1`, `account`, `balances-only=1` and `version=2`.
- **Limits:** a request covers at most 90 days. Bridge expects 24 requests or fewer per day per access URL, and disables access that keeps going over. History depth varies by bank. Bridge asks apps to sync at a random minute and to overlap each window by about 5 days.
- **Errors:** responses carry a list of errors with a `code` and a message meant for the person. A broken bank sign-in is `con.auth`. HTTP 402 means payment is required, and 403 means access was revoked or the credentials are wrong.
- **Currency:** myFi handles US dollars only (first design). An account in any other currency is listed with a note and not counted in any total (Claude's call).

## 4. People and finance days

- Phase 2 is per person. Each person connects their own SimpleFIN Bridge account and adds their own manual accounts. A person who connects nothing can still see what others share with them and use shared bills as before.
- **Finance day:** a day of the month on which a person sits down and does their finances. Each person picks one or more. Pay dates play no part.
- A card or loan payment belongs to the person's **last finance day strictly before its due date**. A payment due on a finance day belongs to the one before it. Example with finance days on the 1st and 15th: due on the 10th belongs to the 1st; due on the 15th belongs to the 1st; due on the 16th belongs to the 15th.
- A finance day on the 29th to 31st falls on the last day of shorter months (Claude's call).
- Each person sets their own finance days. A couple who share finances pick the same days themselves. When a person views a shared card or loan, myFi uses the viewer's own finance days.
- Until a person sets finance days, the overview lists amounts due by due date and asks them to set their finance days (Claude's call).
- "Finance day" is the one name for this concept in the app, the docs, and the API. It replaces "payday" everywhere in the later phases.

## 5. Accounts

> Note (2026-12-15): The phase 5 design, `2026-12-15-myfi-expected-vs-actual-design.md` (section 9), changes expected transactions here: a synced charge links to its expected transaction on its own and keeps the expected amount on the match, instead of a confirmed suggestion removing it.

### Kinds

Every account is one of: checking, savings, credit card, loan, or 0% deferred-interest promotion. Each kind can be **synced** or **manual**.

- **Synced:** the balance and transactions come from SimpleFIN. The kind is guessed from the bank's data and the person confirms or changes it on first sync (builder's call on the guess).
- **Manual:** the person enters a starting balance and date. Its transactions are entered by hand or arrive by linking (section 7).

### Details for cards, loans and promotions

SimpleFIN never supplies these, so each card, loan or promotion has a details section the person fills in once, synced or manual:

- Card: due day of month, interest rate, minimum payment (Claude's call: a fixed amount or a percentage of the balance with a floor, builder's call on exactly which forms).
- Loan: due day of month, interest rate, payment amount, term or payoff date.

> Note (2026-12-15): The phase 6 design, `2026-12-15-myfi-loans-design.md` (section 9), changes details, amounts due and predictions here: loans gain escrow amounts with dates, an original amount and a first payment date; promotions gain a purchase amount, payoff days and a lender's back-interest figure; a promotion's amount due on its payoff date is its predicted remaining balance; and a manual loan's payments lower its balance by the payment minus escrow.

> Note (2026-12-16): The phase 7 design, `2026-12-16-myfi-savings-design.md` (section 9), changes details and Needs attention here: savings accounts gain rate rows (a rate and the date it took effect) and an interest-payment pick, and Needs attention gains the savings shortfall warning and the rate warning.
- 0% promotion: due day of month, payment amount, promotion end date, the rate after the promotion (stored for phase 6, not used in phase 2).
- **Promotion inside a card:** a card can also carry one or more 0% promotional balances, because some promotions sit inside an ordinary card account (owner decision: the owner has both kinds). Each has its own remaining balance, payment amount, purchase date, end date, and the rate after the promotion. SimpleFIN reports only the card's total, so a promotion's remaining balance is predicted (its last confirmed balance minus its payment at each due date) and confirmed or adjusted like any prediction (Claude's call).
- Any card can have a **planned payment** for a given finance day. The owner pays cards in full, so the default amount due for a card is its whole current balance. When that is not possible, the person enters the amount they plan to pay that time.

### Amount due

- Card: the planned payment if one is set, otherwise the card's balance on the finance day the payment belongs to. The amount is fixed on that finance day: charges after it belong to the next one (Claude's call, matching the owner's habit of paying the balance when doing the finances).
- Loan and 0% promotion: the payment amount from its details.
- Card with promotions inside it: the card's balance outside its promotions, plus each promotion's payment amount, unless a planned payment is set (Claude's call).
- Each amount due has its real due date and the finance day it belongs to. Once its due date passes, the next month's amount due takes its place.
- **Covered:** an amount due is covered when payments linked to it since its finance day add up to at least the amount (Claude's call). Example: the balance on the 1st is $500 and the card is due on the 10th; a $500 payment on the 5th covers it, and a $100 charge on the 6th belongs to the next finance day.
- An amount due that passes its due date uncovered stays listed as overdue on every later finance day until it is covered or the person marks it handled (Claude's call).

### Predictions for manual accounts

- A manual card, loan or promotion gets a predicted balance after each due date: the last confirmed balance, plus linked or hand-entered charges, minus linked or hand-entered payments, plus predicted interest.
- Fixed-rate loans and cards predict interest from the rate. A 0% promotion predicts no interest before its end date.
- Interest math is integer cents with a documented rounding rule, and has table-driven tests before any screen shows it (first design, money rules). The method is the builder's call. It is an estimate, because lenders calculate differently.
- Each prediction is shown as "Predicted" with two actions: **Confirm** (the value becomes the confirmed balance) and **Adjust** (the person enters the real value, which becomes the confirmed balance). An unconfirmed prediction is never used as a confirmed value.
- Manual checking and savings accounts have no predictions. Their balances change only by hand-entered or linked transactions and by the person's corrections.

### Expected transactions

A person with edit rights can add expected future transactions to an account: an amount, a date, a description. They show in the account's list, marked as expected. In phase 2 they change no total, amount due, or coverage; budgeting (phase 3) uses them (Claude's call). An expected transaction that matches a later synced one is suggested as its match, and confirming removes the expected one (Claude's call).

## 6. Privacy and sharing

- Every account is private to its owner by default. Some accounts are never shared.
- The owner can share an account with chosen people, with **view** or **edit** rights per person.
- **Never editable by anyone:** data that came from SimpleFIN: a synced transaction's date, amount and description, and a synced balance.
- **View rights:** see the account, its transactions and details, and add comments on transactions.
- **Edit rights** also allow: adding, changing and removing expected transactions; adding other notes about a transaction (categories arrive in phase 3); linking transactions to bills and payments; renaming the account (the bank's own name stays visible next to it); editing card, loan and promotion details and planned payments; for manual accounts, confirming or adjusting predictions and adding or fixing hand-entered transactions.
- **Owner only:** the SimpleFIN connection, sharing and rights, hiding or closing the account, and removing it from myFi. The SimpleFIN connection always belongs to one person, even for a joint bank account.
- **Joint bank accounts:** one person connects each joint account and shares it with the others (owner decision). myFi does not look for the same account connected twice.
- **Linked to a shared bill:** a transaction linked to a shared bill is visible to every member of that bill's split group, with its date, amount, description and the account's name, even when the account is private. Nothing else from the account is shared.
- Administrators still see no financial data (first design). That includes accounts, transactions, balances and connection status.
- Edits to details, expected transactions, links and predictions are recorded in a change history like bills, readable by everyone who can see the account (Claude's call).

## 7. Linking transactions

A synced transaction can be linked to a shared bill, or to a card, loan or promotion as a payment. Linking works the same way for both.

### Bills

- Linking a synced transaction to a shared bill makes it the bill's actual amount. The split and "who pays whom" follow as in the first version, with no typing.
- A person can link a transaction to an existing bill, such as a recurring bill's expected bill for that period, or create a new shared bill from it. The original first design already planned the second: marking a synced transaction as a shared bill replaces typing it in.
- A transaction links whole, to one bill or one payment, never in part (Claude's call). Splitting one bank transaction across several bills is out of scope.
- A bill can have more than one linked transaction; its actual amount is their total, and it cannot be typed over while a link exists (Claude's call). Removing the links lets the person enter the actual amount by hand again.
- Linking proposes the account's owner as the bill's payer, and the person can change it (Claude's call). All of a bill's linked transactions must come from accounts with the same owner, because a bill has one payer (Claude's call).
- **Who can link:** only a person with edit rights on the transaction's account can link it, see suggestions for it, or have it linked automatically. Linking a transaction to a bill also needs membership of that bill's split group (Claude's call, from the privacy anti-goal). No one can publish another person's private transaction to a group.
- The bill shows a transactions section with each linked transaction: date, amount, description and the account's name.
- A bill in a settled month cannot gain or lose links, as with any other bill change (first design).
- A bill with no link works as before: someone enters the actual amount by hand.

### Payments to cards, loans and promotions

- Linking a synced transaction to a card, loan or promotion records it as a payment: the target shows the payment, where the money came from, and whether its finance-day amount is covered.
- Linking a payment needs edit rights on both accounts. Anyone who can see the card or loan sees the linked payment and the paying account's name, like a bill link (Claude's call).
- For a manual target, the linked payment is an exact figure, so the prediction only estimates interest and new charges.
- When both accounts are synced, the payment appears twice: out of one account and into the other. Linking the two marks them as one transfer, so no total counts it twice (Claude's call). Such a pair is suggested only when the amounts match and the dates are close (builder's call on the window).

### Suggestions and auto-confirm

- After each sync, myFi suggests links for new transactions. Signals: the description, an amount range around the expected amount, and a date window around the due date (builder's call on the method). Card payments often name the card in their description.
- The person confirms or rejects each suggestion.
- Each recurring shared bill and each card, loan or promotion has its own **auto-confirm** switch. With it on, matching suggestions link without asking. This is the owner's decision: trust is built with confirmations first, then automation.
- The switch is set per person: it only links transactions from accounts that person can edit, and each person turns it on for themselves (Claude's call, from the privacy anti-goal). Turning it on for the mortgage never links a partner's transactions unless the partner turns it on too.
- myFi offers the switch once that bill's or account's suggestions have been confirmed several times in a row (Claude's call; builder's call on the count).
- Every automatic link shows on its bill or account as automatic, and anyone with edit rights can undo it. Undoing returns the transaction to the suggestions.
- Pending transactions are never linked or suggested. A transaction becomes linkable when it posts, because banks often change it when it posts (Claude's call).

## 8. Sync

- Each person's SimpleFIN connection syncs once a day at a random minute.
- **Sync now:** a button usable at most once every 15 minutes and 10 times a day per connection. It shows when it can next be used.
- **First connection:** pulls all the history each bank offers, in 90-day steps, newest first. When that needs more requests than the daily limit leaves, it continues on later days while the daily sync and the button keep working. All requests for one connection stay at or under 24 a day (builder's call on the split).
- Each sync overlaps the previous window by about 5 days, as Bridge asks, and updates transactions it has already seen.
- Pending transactions are included, marked as pending. A bank that does not report them has none.
- Every SimpleFIN error, and every connection that stopped working, shows under **Needs attention** with SimpleFIN's own message and what to do. HTTP 402 and 403 get their own plain explanations.
- **Disconnect:** the owner can disconnect a SimpleFIN connection. Its accounts and history stay, stop syncing, and say so under Needs attention.

## 9. Screens

What each screen shows is decided here. How it looks is refined after deployment, in a design tool (owner decision). The first design's visual rules still hold.

- **Overview:**
  - **Views:** "Ours" (the person's own accounts and every account shared with them) and "Mine" (only their own).
  - **Cash right now:** the total of checking and savings balances, each with when it last synced.
  - **Due by finance day:** everything that belongs to the current finance day (the latest finance day on or before today), plus anything overdue, each with its real due date and whether it is covered. Covered items stay in the list, marked covered (Claude's call).
  - **Left after those:** cash right now minus the uncovered amounts in that list (Claude's call).
  - **Account list:** each account's balance, with predicted values labeled.
  - **Needs attention.**
- **Account:** its balance, transactions (synced, pending, hand-entered, expected), details, payments and their coverage, predictions with Confirm and Adjust, and sharing (owner only).
- **Card or loan due amount:** opens to the transactions since the last payment.
- **Suggestions:** links waiting for confirmation.
- **Bill (first version screen, extended):** a transactions section.
- **Profile (extended):** finance days, the SimpleFIN connection, and Sync now.
- **Help (extended):** connecting SimpleFIN Bridge, manual accounts and predictions, finance days, linking and auto-confirm, sharing.

A rough sketch of the overview exists from the design conversation. It is not an approved mockup.

## 10. Removing data

- **Removing an account:** deletes it and its transactions, except transactions linked to shared bills. Those stay on their bills as a record: date, amount, description and the account's name at the time.
- **A person's access removed by an administrator:** their accounts and history stay, syncing stops, and their shared accounts stay visible to the people they were shared with (Claude's call, matching the first design's "keeps their history").

## 11. Security and the deployment contract

- The SimpleFIN access URL contains credentials. It is stored encrypted, with authenticated encryption (builder's call on the method).
- The key comes from a new setting, with the `*_FILE` form like other secrets (Claude's call). The deployment guide documents it, including that losing the key means reconnecting every SimpleFIN connection (Claude's call).
- The setup token and access URL are never shown again after claiming, never logged, and never sent to the pages or the API.
- New API permission keys cover accounts and sync (builder's call on names, for example `read:accounts` and `write:accounts`). The first design's API rules hold: every screen uses the API, and a token sees exactly what its person sees.
- Offline: the installed app shows the last loaded overview and accounts, marked as possibly out of date. Sync now and every edit need a connection (Claude's call, as in the first version).
- Calls to SimpleFIN Bridge go out from the server. The deployment guide says which outbound access the server needs (Claude's call).

## 12. Changes to the first design

- **Finance day replaces payday.** Section 3's goal "a review every payday" becomes "a review on each finance day". Phase 3's "each person sets their own pay schedule" becomes finance days, set in phase 2. Phase 4 becomes the **finance day review**.
- **Matching may run automatically.** Phase 5 said nothing matches silently. Auto-confirm (section 7) loosens that by the owner's choice: the person turns it on per bill or account, and every automatic link stays visible and can be undone.
- **Part of phase 6 moves into phase 2:** card, loan and promotion details, amounts due, and balance predictions with confirmation. Phase 6 keeps the back-interest estimate, the warnings before each 0% cutoff, and interest paid so far and still to come.
- **Phase order confirmed by the owner (2026-12-12):** 2 accounts and bank sync, 3 budgeting, 4 finance day review, 5 expected versus actual for personal spending, 6 loans, 7 savings, 8 MCP server, 9 notifications.

## 13. Left to the builder

- The database schema.
- How the account kind is guessed on first sync.
- The interest prediction method and its rounding rule, documented and tested.
- The suggestion method: signals, amount range, date window, and the count of confirmations before auto-confirm is offered.
- How history backfill shares the daily request limit with the daily sync and Sync now.
- How a pending transaction is matched to its posted version.
- The encryption method for access URLs, and the setting's name.
- Permission key names for accounts and sync.

## 14. Links to the bank (owner, 2026-12-23)

- Each account can hold the address of the bank's login page. Anyone with edit rights sets it in Account Settings, on synced and manual accounts. The account's header links to it as Log in.
- SimpleFIN has no field for a login page. It may send the bank's website (`org_url`). Without a saved login page, the header links to that as Bank website. Every sync refreshes it.
- Only https addresses are kept, without a user name or password in them.
- A saved login page applies to one account, not to every account at the bank, so edit rights on a shared account change nothing on the owner's others (Claude's call).
