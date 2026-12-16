<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Link transactions and auto-confirm">
	<p>Link a transaction to a shared bill, or to a card, loan, or 0% promotion as a payment.</p>
	<p>You need edit rights on the transaction's account.</p>

	<h2>Link a transaction</h2>
	<ol>
		<li>Open the account and find the transaction.</li>
		<li>Tap Link.</li>
		<li>Under Link to, choose what it is.</li>
		<li>Choose the bill, account, or matching transaction.</li>
		<li>Tap Link.</li>
	</ol>
	<p>The transaction shows what it is linked to, such as Payment to the card's name.</p>
	<p>Money in can only be linked as A transfer.</p>
	<p>Pending and expected transactions cannot be linked. Link a transaction after it posts.</p>

	<h2>Link to a shared bill</h2>
	<p>Choose A shared bill, then the Group and the Bill. You must be in that group.</p>
	<p>To make a new bill from the transaction, choose A new shared bill and fill in the bill.</p>
	<p>
		The bill's actual amount becomes the total of its linked transactions. Its amount cannot be
		typed while a link exists.
	</p>
	<p>
		The bill shows a Transactions section. Everyone in the group sees each linked transaction: its
		date, amount, description, and account name. Nothing else from the account is shared.
	</p>
	<p>A bill in a settled month cannot gain or lose links.</p>

	<h2>Link a payment</h2>
	<p>
		Choose A payment to a card, loan or promotion, then the Account. You need edit rights on both
		accounts.
	</p>
	<p>The payment shows under Payments on that account. It counts toward covering the amount due.</p>

	<h2>Link a transfer</h2>
	<p>
		When both accounts sync, one payment shows twice: out of one account and into the other. Choose
		A transfer and the Matching transaction. myFi lists matches with the same amount in the other
		direction, within 3 days.
	</p>
	<p>The two are then one transfer.</p>

	<h2>Unlink</h2>
	<p>Tap Unlink next to the link, on the transaction or on the bill.</p>

	<h2>Suggestions</h2>
	<p>After each sync, myFi suggests links for new transactions.</p>
	<ol>
		<li>Tap the suggestions link, such as 2 suggestions, on Overview or on the account screen.</li>
		<li>For each one, tap Accept to link it, or Reject.</li>
	</ol>
	<p>A rejected suggestion does not come back.</p>
	<p>
		A suggestion can also match an expected transaction. Accept it to link the charge. A one-off
		expected transaction leaves the list, and a repeating one moves to its next date. A synced
		money-out charge usually links on its own. See Expected transactions on the finance day page.
	</p>

	<h2>Auto-confirm</h2>
	<p>
		After you accept 3 suggestions in a row for the same bill or account, myFi asks if it should
		link to that bill or account automatically.
	</p>
	<ol>
		<li>Tap Turn on to link matching transactions without asking.</li>
		<li>Or tap Not now.</li>
	</ol>
	<p>After Not now, the switch stays offered under Auto-confirm on the account or the bill.</p>
	<p>
		Auto-confirm is yours alone. It links only transactions from accounts you can edit. Others turn
		it on for themselves.
	</p>

	<h2>Turn auto-confirm on or off later</h2>
	<ol>
		<li>Open the card, loan, or 0% promotion, or a bill from the recurring bill.</li>
		<li>Find Auto-confirm.</li>
		<li>Tap Turn off. To turn it on again, tap Turn on.</li>
	</ol>
	<p>You can always turn it off.</p>

	<h2>Undo an automatic link</h2>
	<p>Every automatic link shows Automatic.</p>
	<p>
		Tap Undo next to it. The transaction goes back to Suggestions, and myFi does not link it
		automatically again.
	</p>
</HelpTopic>
