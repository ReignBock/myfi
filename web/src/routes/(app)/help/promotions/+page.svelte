<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="0% promotions">
	<p>
		A 0% promotion is a promotion account, or a promotion inside a card. myFi plans its payoff and
		warns you before the 0% rate ends.
	</p>

	<h2>Set up a promotion account</h2>
	<ol>
		<li>
			Open the account and tap Add details. Once the account has details, tap the menu button at the
			top right, then Details and Edit details.
		</li>
		<li>Enter the Purchase date and the Purchase amount.</li>
		<li>
			In Pay off this many days before the end, enter the days. Leave it blank to pay it off by the
			end date.
		</li>
		<li>If the lender states the back-interest, enter it in Lender's back-interest figure.</li>
		<li>Tap Save details.</li>
	</ol>

	<h2>Set up a promotion inside a card</h2>
	<p>
		A promotion inside a card starts from its purchase, a charge on the card. On a manual card, add
		the charge first with +.
	</p>
	<ol>
		<li>Open the card. In Transactions, find the purchase.</li>
		<li>
			Tap the gift button beside its amount: Mark transaction as a promotional purchase. The popup
			shows the charge, its date and its amount.
		</li>
		<li>
			Enter the End date, Payment each due date, and Rate after it ends. The Name starts as the
			charge's description, and Still owed today as its amount. Change them if needed.
		</li>
		<li>
			In Pay off this many days before the end, enter the days. Leave it blank to pay it off by the
			end date.
		</li>
		<li>
			If the lender states the back-interest, enter it in Lender's back-interest figure. Leave it
			blank for myFi's estimate.
		</li>
		<li>Tap Save promotion. The charge shows a Promotion tag.</li>
	</ol>

	<h2>Change a promotion's payoff</h2>
	<ol>
		<li>Open the card and tap Promotions.</li>
		<li>Tap Edit payoff on the promotion.</li>
		<li>
			Change the Purchase amount, Pay off this many days before the end, or Lender's back-interest
			figure.
		</li>
		<li>Tap Save payoff.</li>
	</ol>

	<h2>Read the payoff plan</h2>
	<p>Open the account and tap Payoff plan. On a card, tap Promotions. It shows:</p>
	<ul>
		<li>Ends: the day the 0% rate ends.</li>
		<li>Days left: the days until then.</li>
		<li>Pay off by: the end date less the days you entered.</li>
		<li>
			Payoff amount: what is left to pay on that date. It says Paid once the payoff is paid, and No
			payoff date set without payoff days.
		</li>
		<li>Owed today: what the promotion owes now.</li>
		<li>
			Back-interest: the interest the lender charges back to the purchase date if a balance is left
			at the end.
		</li>
	</ul>
	<p>
		Back-interest marked Estimate is interest on the purchase amount at the rate after the
		promotion, from the purchase date to the end date. Marked From the lender, it is the figure you
		entered.
	</p>

	<h2>Pay it off</h2>
	<p>
		On the payoff date, the payoff amount is due in place of that month's payment. It shows as
		Payoff due in Amounts due, on Overview, and on the finance day.
	</p>
	<p>When the payments clear the promotion before the payoff date, no payoff is due.</p>
	<p>
		If you paid a past payoff without a payment myFi can link, tap Amounts due, tap the menu button
		on its payoff row, then Paid another way. The card's own payment due that day stays as it is.
	</p>
	<p>
		For a promotion inside a card, myFi cannot tell which card payments paid the promotion. After
		you pay it off and the payoff date passes, tap Paid another way on its payoff row.
	</p>

	<h2>The warning</h2>
	<p>
		Thirty days before the payoff date, a warning shows at the top of Overview, above your accounts.
		Without payoff days, it starts 30 days before the end date and names what the promotion owes
		today.
	</p>
	<p>
		The warning names the amount to pay, the payoff date, and the back-interest. It also says
		whether savings cover it: "Savings cover it." or, for example, "Savings are $1,199.88 short of
		it." See
		<a href={resolve('/(app)/help/savings')}>Savings</a>. Tap it to open the account.
	</p>
	<p>
		It goes away when the promotion's balance reaches zero. For a promotion inside a card, it goes
		away when you mark its payoff paid another way. If the lender still shows a balance on or after
		the payoff date, confirm that balance to bring the warning back.
	</p>
	<p>
		If the promotion ends with a balance left, the warning says so. Tap Dismiss to hide it for you.
		Everyone who can see the account still sees it until they dismiss it.
	</p>
</HelpTopic>
