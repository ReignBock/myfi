<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Savings">
	<p>
		A savings account shows its balance, the rate it earns, the interest it earned, and whether it
		covers your 0% payoffs. Estimates are marked Estimate. Amounts that rest on a prediction are
		marked Predicted.
	</p>
	<h2>Set the rate</h2>
	<p>The rate is the APY the bank shows.</p>
	<ol>
		<li>Open the savings account. Under the balance, find Earning, or No rate set.</li>
		<li>Tap Change rate.</li>
		<li>In Rate (APY), enter the rate the bank shows, like 4.10.</li>
		<li>In From, pick the date the rate took effect.</li>
		<li>Tap Save rate.</li>
	</ol>
	<p>
		A rate from a later date keeps the earlier ones. To replace the rate on a date, save a new one
		with the same date.
	</p>
	<h2>Correct or remove a rate</h2>
	<ol>
		<li>Find Rate history. It lists every rate, newest first.</li>
		<li>Tap Correct next to a rate, change the rate or the date, and tap Save rate.</li>
		<li>To delete a rate, tap Remove next to it.</li>
	</ol>
	<p>
		If you move a rate onto a date that already has a rate, myFi refuses and tells you to correct
		that one instead.
	</p>
	<h2>Pick the interest payment</h2>
	<p>
		myFi needs to know which transactions are interest. On a synced account, you pick the bank's
		interest payment once.
	</p>
	<ol>
		<li>Find Interest payment.</li>
		<li>Tap Pick the payment.</li>
		<li>Choose the bank's interest payment from the list of recent money in.</li>
		<li>Tap Use this one.</li>
	</ol>
	<p>
		myFi then marks the transactions like it as interest. Interest payment shows the words it
		matches and the latest match. Tap Change to pick another payment. Tap Clear to remove the pick.
	</p>
	<h2>Correct a match</h2>
	<p>Find the transaction in the transaction list.</p>
	<ol>
		<li>To count a transaction as interest, tap Mark as interest.</li>
		<li>To stop counting one, tap Not interest. This also overrides the pick.</li>
	</ol>
	<p>A pending transaction cannot be marked. Mark it after it posts.</p>
	<h2>Mark interest on a manual account</h2>
	<p>
		A manual account has no pick. Tap Mark as interest on each interest payment in the transaction
		list. Tap Not interest to undo one.
	</p>
	<h2>Read the interest earned</h2>
	<p>Find Interest earned. It shows the interest for one year and the year's total.</p>
	<ol>
		<li>Point at a bar, or tap it, to read its month and amount.</li>
		<li>A dashed bar is a month whose interest has not posted yet.</li>
		<li>Tap Show as table to read every month as a row. Tap Hide table to close it.</li>
		<li>To see an earlier year, pick it in Year.</li>
	</ol>
	<h2>The rate warning</h2>
	<p>
		When a synced account's interest payment does not fit the rate you entered, a warning shows on
		Overview. It reads, for example, "The rate may have changed. November's interest suggests about
		3.85%, not 4.10%." The figure is marked Estimate.
	</p>
	<ol>
		<li>
			If the bank's rate changed, tap Update the rate. Only people who can edit the account see it.
		</li>
		<li>
			Change rate opens with the date filled in. myFi's estimate shows as a hint, not as the rate.
		</li>
		<li>Enter the APY the bank shows and tap Save rate.</li>
	</ol>
	<p>
		If the rate has not changed, tap Dismiss. It hides the warning for that interest payment only,
		for you.
	</p>
	<p>
		Under the rate on the account, a line says whether the newest interest payment was checked, and
		why not when it was not.
	</p>
	<h2>Do savings cover the 0% payoffs?</h2>
	<p>
		Find Do savings cover the 0% payoffs? on the account. It lists each payoff in date order. Each
		one says Covered, with what is left after it, or Short by an amount. A result that rests on a
		predicted amount is marked Predicted.
	</p>
	<p>The check counts:</p>
	<ul>
		<li>
			The whole balance of the savings accounts in US dollars you can see, except hidden ones.
		</li>
		<li>Payoffs in US dollars. A promotion in another currency is left out.</li>
		<li>No future interest and no future deposits.</li>
	</ul>
	<p>
		A payoff whose amount is not known is marked Not counted. The total under the list, All payoffs,
		adds the known amounts and says how many are not known.
	</p>
	<h2>The shortfall warning</h2>
	<p>
		When savings fall short of a payoff, the yellow warnings card on Overview says, for example,
		"Savings are $1,199.88 short of the Furnace promo payoff on Jan 20, 2028." When more than one
		payoff is short, it adds the total, for example "In all, savings are $1,699.88 short." Each
		sentence is marked Predicted when it rests on a predicted amount. Tap the warning to open a
		savings account with the coverage list.
	</p>
	<p>
		Tap Dismiss to hide it for you. It comes back when the total short grows, when another payoff
		becomes short, or after savings covered every payoff.
	</p>
	<p>
		The 30-day warning for a payoff says "Savings cover it." or, for example, "Savings are $1,199.88
		short of it." Without payoff days it says "Savings cover the balance predicted for" the end
		date, or that savings are an amount short of that balance.
	</p>
	<h2>After you move money for a payoff</h2>
	<p>
		The shortfall can show until the payment posts. When you have moved the money out of savings for
		a payoff, do one of these:
	</p>
	<ol>
		<li>
			On the payoff item, tap Mark handled. See <a href={resolve('/(app)/help/promotions')}>
				0% promotions
			</a>.
		</li>
		<li>Or tap Dismiss on the shortfall warning.</li>
	</ol>
	<h2>Compare with the loan page</h2>
	<p>
		On a loan, Pay faster or save? starts with Savings rate (APY), taken from your savings account.
		With two or more savings accounts, pick one in Savings account. You can change the rate. Nothing
		you type is saved.
	</p>
</HelpTopic>
