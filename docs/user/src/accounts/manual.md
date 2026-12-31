# Manual accounts and predictions

Add a manual account when SimpleFIN Bridge cannot reach it.

## Add a manual account

1. Open Overview and tap Add a manual account.
2. Enter a Name and choose the Kind.
3. Enter the Starting balance.
4. In Balance is, choose Owed or A credit for a card, loan, or 0% promotion. Choose In the account or Overdrawn for checking or savings.
5. In Balance at the end of, enter the day the balance is from. It starts as yesterday.
6. Tap Add account.

The starting balance includes its own day. An entry dated that day does not change it. Date entries from the next day on.

The account's Transactions list ends with Account added to myFi, dated with the Starting balance's day and showing its amount, so the balance always shows where it starts.

## Add details to a card, loan, or 0% promotion

1. Open the account and tap Add details. Once the account has details, tap the menu button at the top right, then Details and Edit details.
2. Enter the Due day and the other fields for its kind.
3. For a card, choose How you pay it. See below.
4. In Paid from, choose the checking or savings account you pay it from.
5. Tap Save details.

A change of the details starts with the next due date. Past due dates stay as they were.

Amounts due and predictions need these details. Synced cards and loans need them too. The finance day look-ahead takes the payments out of the Paid from account.

How you pay it decides what the finance day lists for a card:

- In full by the due date: what the card owes, once a month, on the finance day before its due date.
- In full every finance day: what the card owes, on every finance day. 0% promotions stay on the due date.
- A set amount each month: that amount for each due date. The rest stays card debt.

## Promotions inside a card

A card can carry 0% promotional balances inside it. Add the purchase with +, then mark it with the gift button in Transactions.

myFi predicts each promotion's remaining balance after each due date. See [0% promotions](promotions.md) for the payoff plan.

## Add a transaction

1. Open the account and tap + at the top right.
2. Enter the Description and the Amount.
3. Choose Deposit or Withdraw, and the Date.
4. Leave Repeat on Never.
5. Tap Add transaction.

The transaction shows in Transactions, marked Added manually. With a date after today, or a Repeat, a deposit is added as expected, and a withdrawal is added as a bill.

On a card, loan, or 0% promotion that owes money, tap Fill in the amount owed to enter a payment of the whole balance. Check it, then tap Add transaction.

To record both sides of a move between two accounts, choose the other account in To account, or in From account for a deposit. myFi adds the opposite amount there on the same day and links the two as a transfer. Money into a card, loan, or 0% promotion is also linked as a payment.

- On a synced checking or savings account, the other side shows as expected until the bank reports it. myFi then puts the bank's transaction in its place and links the two, so the money counts once.
- A bank transaction of another amount is not linked by itself. It is the first suggestion. Accept it, and the transaction you added gets the bank's amount.
- A withdrawal to a synced card, loan, or 0% promotion is linked as a payment.
- A transaction with a date after today, or a Repeat, has no other account.

To change a linked transaction, tap Unlink first. Each side is then changed or deleted on its own.

To change an unlinked one, tap Edit. To remove it, tap Delete and confirm.

## Predictions

A manual card, loan, or 0% promotion gets a predicted balance after each due date.

myFi starts from the last confirmed balance. It adds charges, takes away payments, and adds estimated interest.

The interest estimate is one month of the yearly rate on the amount still owed after the payment, rounded to the nearest cent.

A 0% promotion has no interest before its end date.

Every predicted value shows Estimate until you confirm it.

Manual checking and savings accounts have no predictions. Their transactions set the balance.

## Confirm or adjust a prediction

Open the account. When predictions wait, a line says how many. Tap Review next to it.

- If the lender shows the same balance, tap Confirm.
- If it differs, tap Adjust. Enter the Amount, choose Owed or A credit, and tap Save.

The value becomes the confirmed balance. The next prediction starts from it.

A confirmed balance includes its own day. An entry dated that day does not change it.

## Expected transactions

Add a deposit you expect in the future, on any account you can edit. Money you will pay is a bill. See [Bills](../bills/bills.md).

1. Open the account and tap + at the top right.
2. Enter the Description and the Amount.
3. Choose Deposit and the Date.
4. In Repeat, choose Never, Every month, or Every year.
5. Tap Add expected transaction. With Withdraw, the button reads Add bill.

It shows in Transactions, marked Expected, with its date and how it repeats. It changes no total or amount due. The finance day look-ahead counts it on its date.

A monthly one on the 29th, 30th, or 31st falls on the last day of a shorter month. A yearly one on February 29 falls on February 28 in other years.

To change it, tap Edit. To remove it, tap Delete and confirm.

## Paid another way

If an expected transaction happened without one myFi can link, for example in cash, open it and tap Paid another way. If its date is still to come, myFi asks first, because this cannot be undone.

- Never: it leaves the list.
- Every month or Every year: it moves to its next date.

## History

Open the account, tap the menu button at the top right, then Account History. It lists each change to the account, newest first.

It also lists auto-confirm switches, comments, and rejected suggestions. A change made through an AI app shows the person's name with an AI tag.
