<!-- Written by web/help.mjs from docs/user/src/accounts/savings.md. Edit that file, then run just gen. -->
<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Savings">
	<p>
		A savings account shows its balance, the rate it earns, the interest it earned, and whether it
		covers your 0% payoffs. Estimates, and amounts that rest on a prediction, are marked Estimate.
	</p>

	<h2>Set the rate</h2>
	<p>The rate is the APY the bank shows.</p>
	<ol>
		<li>Open the savings account. Under Rate, tap Change.</li>
		<li>In Rate (APY), enter the rate the bank shows, like 4.10.</li>
		<li>In From, pick the date the rate took effect.</li>
		<li>Tap Save rate.</li>
	</ol>
	<p>
		A rate from a later date keeps the earlier ones. To replace the rate on a date, save a new one
		with the same date.
	</p>

	<h2>Edit or remove a rate</h2>
	<ol>
		<li>
			Tap the menu button at the top right, then Rate History. It lists every rate, newest first.
		</li>
		<li>Tap Edit next to a rate, change the rate or the date, and tap Save rate.</li>
		<li>To delete a rate, tap Remove next to it.</li>
	</ol>
	<p>
		If you move a rate onto a date that already has a rate, myFi refuses and tells you to edit that
		one instead.
	</p>

	<h2>Track the interest payment</h2>
	<p>myFi needs to know which transactions are interest. On a synced account:</p>
	<ol>
		<li>In the transaction list, tap Mark as interest on the bank's interest payment.</li>
		<li>myFi asks Track similar transactions as interest? Tap Track them.</li>
	</ol>
	<p>
		myFi then counts deposits with the same words as interest. To stop, tap the menu button at the
		top right, then Account Settings, then Stop tracking interest.
	</p>

	<h2>Change what counts as interest</h2>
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
	<p>Interest in shows the year's total. Under it, tap By month to see each month.</p>
	<ol>
		<li>Point at a bar, or tap it, to read its month and amount.</li>
		<li>A dashed bar is a month whose interest has not posted yet.</li>
		<li>Tap Show as table to read every month as a row. Tap Hide table to close it.</li>
		<li>To see an earlier year, pick it in Year.</li>
	</ol>

	<h2>The rate warning</h2>
	<p>
		When a synced account's interest payment does not fit the rate you entered, a warning shows in
		Suggestions. It reads, for example, "The rate may have changed. November's interest suggests
		about 3.85%, not 4.10%." The figure is marked Estimate.
	</p>
	<ol>
		<li>
			If the bank's rate changed, tap Update the rate. Only people who can edit the account see it.
		</li>
		<li>
			The rate form opens with the date filled in. myFi's estimate shows as a hint, not as the rate.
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

	<h2>The shortfall warning</h2>
	<p>
		When savings fall short of a payoff, a warning in Suggestions says, for example, "Savings are
		$1,199.88 short of the Furnace promo payoff on Jan 20, 2028." When more than one payoff is
		short, it adds the total, for example "In all, savings are $1,699.88 short." Each sentence is
		marked Estimate when it rests on a predicted figure. Tap the warning to open a savings account.
	</p>
	<p>The check counts:</p>
	<ul>
		<li>
			The whole balance of the savings accounts in US dollars you can see, except hidden ones.
		</li>
		<li>
			Payoffs in US dollars, with their overdue payments. A promotion in another currency is left
			out.
		</li>
		<li>No future interest and no future deposits.</li>
	</ul>
	<p>
		Tap Dismiss to hide it for you. It comes back when the total short grows, when another payoff
		becomes short, or after savings covered every payoff.
	</p>
	<p>
		The 30-day warning for a payoff says "Savings cover it." or, for example, "Savings are $1,199.88
		short of it." Without payoff days it says "Savings cover the balance predicted for" the end
		date, or that savings are an amount short of that balance.
	</p>
	<p>
		A 0% promotion account's Savings cover figure says Covered or Short and the amount. Under it are
		the payoff date and the savings accounts the check counts.
	</p>

	<h2>After you move money for a payoff</h2>
	<p>
		The shortfall can show until the payment posts. When you have moved the money out of savings for
		a payoff, do one of these:
	</p>
	<ol>
		<li>
			Mark the payoff item paid another way. See <a href={resolve('/(app)/help/promotions')}>
				0% promotions
			</a>.
		</li>
		<li>Or tap Dismiss on the shortfall warning.</li>
	</ol>

	<h2>Compare with the loan page</h2>
	<p>
		On a loan, Pay faster or save starts with Savings rate (APY), taken from your savings account.
		With two or more savings accounts, pick one in Savings account. You can change the rate. Nothing
		you type is saved.
	</p>
</HelpTopic>
