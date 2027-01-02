# Link transactions and auto-confirm

Link a transaction to the bill it pays, or to a card, loan, or 0% promotion as a payment.

You need edit rights on the transaction's account.

## Link a transaction

1. Open the account and tap the transaction to open it.
2. Tap Link.
3. Under Link to, choose what it is.
4. Choose the bill, account, or matching transaction.
5. Tap Link.

A linked transaction shows a tag for what it is linked to: Bill, Split, Payment, Transfer, Pay, or Planned for one linked to an expected transaction. Open it to see Linked to and the name.

Money in can be linked as A transfer. It can also be An expected transaction, when a transaction you added manually waits for it.

Pending and expected transactions cannot be linked. Link a transaction after it posts.

## Link to a bill

Choose A bill, then the Bill and the Due date. The due date takes its actual amount from its linked transactions. You cannot type the amount while a link exists.

When the bill is not in myFi yet, tap Make a bill on the open transaction. To share the transaction alone, tap Split this transaction on its row. See [Split bills](../bills/splitting.md).

Everyone in the group sees each transaction linked to a split bill: its date, amount, description, and account name. Nothing else from the account is shared.

A bill in a settled month cannot gain or lose links.

## Link a payment

Choose A payment to a card, loan or promotion, then the Account. You need edit rights on both accounts.

On a manual account, the payment shows in that account's Transactions, with a Payment tag and the account it came from. On a synced account, the bank sends its own payment row. Either way, it counts toward covering the amount due.

When you added the same payment manually, myFi links the two if the amounts are within 1%. The money then counts once, with the bank's amount. When several bank transactions fit, or the dates are further apart, up to 7 days, myFi asks in Suggestions. Tap Accept on the one that is the same payment. When the amounts are further apart, link them yourself: tap Link on the bank's transaction and choose An expected transaction.

When the account is in another currency, enter the Amount that arrived, in that currency. The payment counts for that amount. When the bank changes the payment later, myFi unlinks it. Link it again with the new amount that arrived.

## Link a transfer

When both accounts sync, one payment shows twice: out of one account and into the other. Choose A transfer and the Matching transaction. myFi lists matches with the same amount in the other direction, within 3 days. An account in another currency lists every amount in the other direction, since each bank reports its own.

Between two currencies, myFi unlinks the two when the bank later changes its side and you added the other one manually. Correct the amount you added, then link them again.

## Unlink

Tap the transaction to open it, then tap Unlink on its Linked to line. On a bill, tap the due date, then Unlink or Undo link next to the transaction. The transaction goes back to Suggestions, and myFi does not link it automatically again.

A bill whose last transaction you unlink is not paid any more, also a split one. Its amount goes, and nobody owes a share of it. When the link had changed the payer, the earlier one is back.

Unlinking a transaction that was split on its own deletes that split. myFi asks first when the split has a comment or its own percentages.

## Alerts and warnings

Suggestions lists everything that waits for you, alerts first. If it says Some suggestions could not be loaded, tap Try again.

Alert, a red circle:

- A payment or a bill is overdue. For a split bill, only its payer gets the alert.
- A 0% promotion is past its payoff or end date with a balance left.
- A bank did not sync, or is disconnected.

Warning, a yellow triangle:

- A transaction may link to a bill, a payment, a transfer, an expected transaction, or your pay.
- A charge differs from its expected amount.
- Predicted balances wait for you to confirm them.
- Pay has not arrived.
- A 0% payoff date is coming up, or its payoff account does not cover it.
- A Savings deposit should be larger, or is not what you move. See [Savings](savings.md).
- A savings rate may have changed.
- A new account's kind needs checking.
- A card, loan, or promotion has no details.

The button on each line opens the place to handle it. An item goes away once it is handled. Dismiss hides a warning that offers it.

The number beside Overview counts them all. It is red when any is an alert, and yellow otherwise.

## Suggestions

A suggestion is a bank transaction that myFi thinks is one of your bills or a payment to one of your cards, loans, or promotions. It can also be a transfer between your accounts, an expected transaction, or your pay. myFi makes suggestions after each sync and after you add a transaction manually.

To find them:

- On Overview, tap Review beside the number of warnings.
- On a wide screen, tap the arrow beside Overview in the sidebar, then All Suggestions. The number beside it is how many alerts and warnings wait. Until you open the arrow, the number shows beside Overview.
- On an account, tap Review next to the count, such as 2 suggestions waiting.

Each suggestion asks a question, such as Is this your City Utilities bill? The bank transaction is on the left and what it would link to is on the right. On a phone, the transaction is on top.

- A bill shows its due date and total. A split bill also shows its group and your share. Tap its name to open it.
- A payment shows the account, the due date it would count toward, the amount due, and what is paid of it so far.
- A transfer, an expected transaction, or pay shows its date and amount.

Difference says how far apart the two are, such as $35.80 less than the amount due, 9 days apart. For a bill, myFi compares the transaction with the bill's total. For a partly paid amount due, it compares with what is left to pay.

1. Tap Accept to link the transaction. The link is the same as one you make with Link: a bill takes its amount from the transaction, and a payment counts toward the amount due.
2. Tap Reject if it is wrong. A rejected suggestion does not come back.

A charge from the bank usually links on its own to a bill you do not split. See [The finance day](../budget/finance-day.md).

## Auto-confirm

After you accept 3 suggestions in a row for the same split bill or account, myFi asks if it should link to that bill or account automatically.

- Tap Turn on to link matching transactions without asking.
- Or tap Not now.

After Not now, the switch stays offered under Auto-confirm: in the account's Account Settings, or in the bill's menu.

Auto-confirm is yours alone. It links only transactions from accounts you can edit. Others turn it on for themselves.

## Turn auto-confirm on or off later

1. Open the card, loan, or 0% promotion and tap the menu button at the top right, then Account Settings. For a bill, open the bill and tap the menu button, then Auto-confirm.
2. On an account, find Auto-confirm.
3. Tap Turn off. To turn it on again, tap Turn on.

You can always turn it off.

## Undo an automatic link

Every automatic link shows Automatic.

Tap the transaction to open it, then tap Undo link on its Linked to line. The transaction goes back to Suggestions, and myFi does not link it automatically again.
