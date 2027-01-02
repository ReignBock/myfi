<!-- Written by web/help.mjs from docs/user/src/accounts/linking.md. Edit that file, then run just gen. -->
<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Link transactions and auto-confirm">
	<p>Link a transaction to the bill it pays, or to a card, loan, or 0% promotion as a payment.</p>
	<p>You need edit rights on the transaction's account.</p>

	<h2>Link a transaction</h2>
	<ol>
		<li>Open the account and tap the transaction to open it.</li>
		<li>Tap Link.</li>
		<li>Under Link to, choose what it is.</li>
		<li>Choose the bill, account, or matching transaction.</li>
		<li>Tap Link.</li>
	</ol>
	<p>
		A linked transaction shows a tag for what it is linked to: Bill, Split, Payment, Transfer, Pay,
		or Planned for one linked to an expected transaction. Open it to see Linked to and the name.
	</p>
	<p>
		Money in can be linked as A transfer. It can also be An expected transaction, when a transaction
		you added manually waits for it.
	</p>
	<p>Pending and expected transactions cannot be linked. Link a transaction after it posts.</p>

	<h2>Link to a bill</h2>
	<p>
		Choose A bill, then the Bill and the Due date. The due date takes its actual amount from its
		linked transactions. You cannot type the amount while a link exists.
	</p>
	<p>
		When the bill is not in myFi yet, tap Make a bill on the open transaction. To share the
		transaction alone, tap Split this transaction on its row. See <a
			href={resolve('/(app)/help/splitting')}
		>
			Split bills
		</a>.
	</p>
	<p>
		Everyone in the group sees each transaction linked to a split bill: its date, amount,
		description, and account name. Nothing else from the account is shared.
	</p>
	<p>A bill in a settled month cannot gain or lose links.</p>

	<h2>Link a payment</h2>
	<p>
		Choose A payment to a card, loan or promotion, then the Account. You need edit rights on both
		accounts.
	</p>
	<p>
		On a manual account, the payment shows in that account's Transactions, with a Payment tag and
		the account it came from. On a synced account, the bank sends its own payment row. Either way,
		it counts toward covering the amount due.
	</p>
	<p>
		When you added the same payment manually, myFi links the two if the amounts are within 1%. The
		money then counts once, with the bank's amount. When several bank transactions fit, or the dates
		are further apart, up to 7 days, myFi asks in Suggestions. Tap Accept on the one that is the
		same payment. When the amounts are further apart, link them yourself: tap Link on the bank's
		transaction and choose An expected transaction.
	</p>
	<p>
		When the account is in another currency, enter the Amount that arrived, in that currency. The
		payment counts for that amount. When the bank changes the payment later, myFi unlinks it. Link
		it again with the new amount that arrived.
	</p>

	<h2>Link a transfer</h2>
	<p>
		When both accounts sync, one payment shows twice: out of one account and into the other. Choose
		A transfer and the Matching transaction. myFi lists matches with the same amount in the other
		direction, within 3 days. An account in another currency lists every amount in the other
		direction, since each bank reports its own.
	</p>
	<p>
		Between two currencies, myFi unlinks the two when the bank later changes its side and you added
		the other one manually. Correct the amount you added, then link them again.
	</p>

	<h2>Unlink</h2>
	<p>
		Tap the transaction to open it, then tap Unlink on its Linked to line. On a bill, tap the due
		date, then Unlink or Undo link next to the transaction. The transaction goes back to
		Suggestions, and myFi does not link it automatically again.
	</p>
	<p>
		A bill whose last transaction you unlink is not paid any more, also a split one. Its amount
		goes, and nobody owes a share of it. When the link had changed the payer, the earlier one is
		back.
	</p>
	<p>
		Unlinking a transaction that was split on its own deletes that split. myFi asks first when the
		split has a comment or its own percentages.
	</p>

	<h2>Alerts and warnings</h2>
	<p>
		Suggestions lists everything that waits for you, alerts first. If it says Some suggestions could
		not be loaded, tap Try again.
	</p>
	<p>Alert, a red circle:</p>
	<ul>
		<li>A payment or a bill is overdue. For a split bill, only its payer gets the alert.</li>
		<li>A 0% promotion is past its payoff or end date with a balance left.</li>
		<li>A bank did not sync, or is disconnected.</li>
	</ul>
	<p>Warning, a yellow triangle:</p>
	<ul>
		<li>
			A transaction may link to a bill, a payment, a transfer, an expected transaction, or your pay.
		</li>
		<li>A charge differs from its expected amount.</li>
		<li>Predicted balances wait for you to confirm them.</li>
		<li>Pay has not arrived.</li>
		<li>A 0% payoff date is coming up, or its payoff account does not cover it.</li>
		<li>
			A Savings deposit should be larger, or is not what you move. See <a
				href={resolve('/(app)/help/savings')}
			>
				Savings
			</a>.
		</li>
		<li>A savings rate may have changed.</li>
		<li>A new account's kind needs checking.</li>
		<li>A card, loan, or promotion has no details.</li>
	</ul>
	<p>
		The button on each line opens the place to handle it. An item goes away once it is handled.
		Dismiss hides a warning that offers it.
	</p>
	<p>
		The number beside Overview counts them all. It is red when any is an alert, and yellow
		otherwise.
	</p>

	<h2>Suggestions</h2>
	<p>
		A suggestion is a bank transaction that myFi thinks is one of your bills or a payment to one of
		your cards, loans, or promotions. It can also be a transfer between your accounts, an expected
		transaction, or your pay. myFi makes suggestions after each sync and after you add a transaction
		manually.
	</p>
	<p>To find them:</p>
	<ul>
		<li>On Overview, tap Review beside the number of warnings.</li>
		<li>
			On a wide screen, tap the arrow beside Overview in the sidebar, then All Suggestions. The
			number beside it is how many alerts and warnings wait. Until you open the arrow, the number
			shows beside Overview.
		</li>
		<li>On an account, tap Review next to the count, such as 2 suggestions waiting.</li>
	</ul>
	<p>
		Each suggestion asks a question, such as Is this your City Utilities bill? The bank transaction
		is on the left and what it would link to is on the right. On a phone, the transaction is on top.
	</p>
	<ul>
		<li>
			A bill shows its due date and total. A split bill also shows its group and your share. Tap its
			name to open it.
		</li>
		<li>
			A payment shows the account, the due date it would count toward, the amount due, and what is
			paid of it so far.
		</li>
		<li>A transfer, an expected transaction, or pay shows its date and amount.</li>
	</ul>
	<p>
		Difference says how far apart the two are, such as $35.80 less than the amount due, 9 days
		apart. For a bill, myFi compares the transaction with the bill's total. For a partly paid amount
		due, it compares with what is left to pay.
	</p>
	<ol>
		<li>
			Tap Accept to link the transaction. The link is the same as one you make with Link: a bill
			takes its amount from the transaction, and a payment counts toward the amount due.
		</li>
		<li>Tap Reject if it is wrong. A rejected suggestion does not come back.</li>
	</ol>
	<p>
		A charge from the bank usually links on its own to a bill you do not split. See <a
			href={resolve('/(app)/help/finance-day')}
		>
			The finance day
		</a>.
	</p>

	<h2>Auto-confirm</h2>
	<p>
		After you accept 3 suggestions in a row for the same split bill or account, myFi asks if it
		should link to that bill or account automatically.
	</p>
	<ul>
		<li>Tap Turn on to link matching transactions without asking.</li>
		<li>Or tap Not now.</li>
	</ul>
	<p>
		After Not now, the switch stays offered under Auto-confirm: in the account's Account Settings,
		or in the bill's menu.
	</p>
	<p>
		Auto-confirm is yours alone. It links only transactions from accounts you can edit. Others turn
		it on for themselves.
	</p>

	<h2>Turn auto-confirm on or off later</h2>
	<ol>
		<li>
			Open the card, loan, or 0% promotion and tap the menu button at the top right, then Account
			Settings. For a bill, open the bill and tap the menu button, then Auto-confirm.
		</li>
		<li>On an account, find Auto-confirm.</li>
		<li>Tap Turn off. To turn it on again, tap Turn on.</li>
	</ol>
	<p>You can always turn it off.</p>

	<h2>Undo an automatic link</h2>
	<p>Every automatic link shows Automatic.</p>
	<p>
		Tap the transaction to open it, then tap Undo link on its Linked to line. The transaction goes
		back to Suggestions, and myFi does not link it automatically again.
	</p>
</HelpTopic>
