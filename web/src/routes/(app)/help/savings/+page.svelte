<!-- Written by web/help.mjs from docs/user/src/accounts/savings.md. Edit that file, then run just gen. -->
<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Savings">
	<p>
		A savings account shows its balance, its rate, the interest it earned, and its Savings deposit.
		Pays off lists the 0% promotions it pays off. Estimates, and amounts that rest on a prediction,
		are marked Estimate.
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

	<h2>Plan a Savings deposit</h2>
	<p>
		A Savings deposit is what you move into a savings account on every finance day. myFi plans it
		and reminds you. You move the money at your bank.
	</p>
	<ol>
		<li>
			Set your finance days first. See <a href={resolve('/(app)/help/finance-days')}>
				Finance days
			</a>.
		</li>
		<li>Open the savings account. Under Savings deposit, tap Change.</li>
		<li>Enter the Amount each finance day, and choose the From account, a checking account.</li>
		<li>Tap Save deposit.</li>
		<li>
			If you added the same money before, as a transfer, an expected deposit or a bill that repeats,
			delete it. Else the look-ahead counts the money twice.
		</li>
	</ol>
	<p>To stop, tap Change, clear the amount, and tap Remove deposit.</p>
	<p>
		A savings account has one Savings deposit, on the finance days of the person who saved it last.
		If you save a change to someone else's, it becomes yours.
	</p>
	<p>
		A line says so when the deposit does not count, for example because one of its accounts is
		hidden. If you can fix it, the line has a button.
	</p>
	<p>
		On each finance day, move the money and tap Done. See <a
			href={resolve('/(app)/help/finance-day')}
		>
			The finance day
		</a>.
	</p>

	<h2>See what the account pays off</h2>
	<p>
		Each 0% promotion has a Payoff account: the savings account that pays it off. See <a
			href={resolve('/(app)/help/promotions')}
		>
			0% promotions
		</a> to choose it.
	</p>
	<p>Pays off lists the account's promotions, earliest first:</p>
	<ul>
		<li>Pay off by: the day to have the promotion paid off.</li>
		<li>Covered: the account should hold enough on that day.</li>
		<li>Short, with an amount: the account should be that much short on that day.</li>
		<li>Unknown: myFi cannot work out the amount to pay off.</li>
		<li>Another promotion: one that you cannot see. Its money is taken too.</li>
	</ul>
	<p>
		myFi starts from the balance now and adds each Savings deposit through that day. It takes out
		the bills and payments that leave the account, then each promotion in turn. Future interest is
		not counted.
	</p>
	<p>The whole balance counts. Keep an emergency fund in another account.</p>
	<p>
		Covered is about the payoff date only. The account may still run low for some days before a
		deposit arrives. To see that, open the finance day and choose the account in the look-ahead's
		Line.
	</p>

	<h2>When myFi suggests another deposit</h2>
	<p>Suggestions can show one of these for a savings account:</p>
	<ul>
		<li>
			"Raise the Rainy Day Savings deposit to $235.00 to cover 2 promotions." It is the smallest
			deposit that is enough, in steps of $5.
		</li>
		<li>
			"Your deposits to Rainy Day Savings look like $150.00 each finance day, not $200.00." The same
			amount went in during each of your last 3 finance day periods.
		</li>
	</ul>
	<p>
		Tap Accept to change the Savings deposit, then change the transfer at your bank. When myFi does
		not know the From account, Accept opens the form: choose one and tap Save deposit.
	</p>
	<p>
		Tap Dismiss to hide the suggestion for you. The first comes back when the promotions are more
		short or another one becomes short. The second comes back when the amount you move changes.
	</p>
	<p>
		You can get these without a Savings deposit too. Accept then sets your first one. Once there is
		a deposit, only the person who makes it gets them.
	</p>
	<p>
		A promotion that has to be paid off before your next finance day cannot be helped by a larger
		deposit. Move extra money yourself.
	</p>

	<h2>The shortfall warning</h2>
	<p>
		When a larger deposit is not suggested, a warning says, for example, "Rainy Day Savings is
		$1,199.88 short of the Furnace promo payoff on Jan 20, 2028." With more than one, it adds the
		total, for example "In all, 2 promotions are $1,699.88 short." Tap the warning to open the
		savings account.
	</p>
	<p>
		A promotion with a warning of its own is not in it. See <a
			href={resolve('/(app)/help/promotions')}
		>
			0% promotions
		</a>.
	</p>
	<p>
		Tap Dismiss to hide it for you. It comes back when the promotions that are still short lack
		more, or another one becomes short.
	</p>

	<h2>After you move money for a payoff</h2>
	<p>
		Savings cover can read Short until the lender's balance shows the payment. myFi then suggests no
		larger deposit for up to 30 days. If it still reads Short after the payoff date, mark the payoff
		paid another way. See <a href={resolve('/(app)/help/promotions')}>0% promotions</a>.
	</p>
	<p>
		You can also add the payment before you make it. From another account than the Payoff account,
		it counts only when its date is on or before the payoff date, and not for a promotion inside a
		card.
	</p>

	<h2>Compare with the loan page</h2>
	<p>
		On a loan, Pay faster or save starts with Savings rate (APY), taken from your savings account.
		With two or more savings accounts, pick one in Savings account. You can change the rate. Nothing
		you type is saved.
	</p>
</HelpTopic>
