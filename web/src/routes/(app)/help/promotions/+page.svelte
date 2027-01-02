<!-- Written by web/help.mjs from docs/user/src/accounts/promotions.md. Edit that file, then run just gen. -->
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
			In Pay off before it ends, enter how many days before the end date to pay it off. It starts at
			30. Leave it blank to pay it off by the end date.
		</li>
		<li>In Payoff account, choose the savings account that pays it off.</li>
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
			Enter the End date, Payment each due date, and Rate after it ends. Enter 0 for the payment if
			the lender takes none until the end. The Name starts as the charge's description, and Still
			owed today as its amount. Change them if needed.
		</li>
		<li>
			In Pay off before it ends, enter how many days before the end date to pay it off. It starts at
			30. Leave it blank to pay it off by the end date.
		</li>
		<li>Tap Save promotion. The charge shows a Promotion tag.</li>
		<li>If Promotions asks for it, tap Pick an account and choose the Payoff account.</li>
	</ol>

	<h2>Change a promotion</h2>
	<ol>
		<li>Open the card and tap Promotions.</li>
		<li>Tap Edit promotion on the promotion.</li>
		<li>Change the Name, the Purchase amount, Pay off before it ends, or the Payoff account.</li>
		<li>Tap Save promotion.</li>
	</ol>

	<h2>Choose the payoff account</h2>
	<p>
		The Payoff account is the savings account whose money pays the promotion off. You can choose a
		savings account in US dollars that is not hidden. The promotion's owner has to see it too.
	</p>
	<ul>
		<li>With one savings account, myFi uses it.</li>
		<li>
			With two or more, myFi asks: Pick the savings account that pays this off. Tap Pick an account,
			choose one, and tap Save payoff account.
		</li>
	</ul>
	<p>
		Savings cover reads Pick an account until one is chosen. Then it says whether that account
		should hold enough on the payoff date: Covered, or Short and the amount. See <a
			href={resolve('/(app)/help/savings')}
		>
			Savings
		</a>
		for what it counts. To have more there in time, plan a
		<a href={resolve('/(app)/help/savings')}>Savings deposit</a>.
	</p>

	<h2>Read the payoff plan</h2>
	<p>Open the account and tap Payoff plan. On a card, tap Promotions. It shows:</p>
	<ul>
		<li>Ends: the day the 0% rate ends.</li>
		<li>Days left: the days until then.</li>
		<li>Pay off by: the day to have it paid off. It is the end date less the days you entered.</li>
		<li>
			Payoff amount: what is left to pay on that date, after every payment due before it. An overdue
			payment stays due on its own. It says Paid once the payoff is paid, and No payoff date set
			without payoff days.
		</li>
		<li>Owed today: what the promotion owes now.</li>
		<li>
			Back-interest: the interest the lender charges back to the purchase date if a balance is left
			at the end.
		</li>
	</ul>
	<p>
		myFi estimates the back-interest: interest on the purchase amount at the rate after the
		promotion, from the purchase date to the end date.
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
		Thirty days before the payoff date, a warning shows in Suggestions. Once the payoff date passes
		with a balance left, it is an alert at the top of Overview. Without payoff days, it starts 30
		days before the end date and names what the promotion owes today.
	</p>
	<p>
		The warning names what is left to pay, the payoff date, and the back-interest. What is left is
		the payoff and every overdue payment, so it can be more than the payoff amount. It says how much
		is overdue, and whether the payoff account covers it all: "Rainy Day Savings covers it." or, for
		example, "Rainy Day Savings is $70.40 short of it." See <a
			href={resolve('/(app)/help/savings')}
		>
			Savings
		</a>. Tap it to open the account.
	</p>
	<p>
		It goes away when the promotion's balance reaches zero, or when the payments still to come clear
		it. A payment you missed or did not link keeps the warning. For a promotion inside a card, it
		goes away when you mark its payoff paid another way. If the lender still shows a balance on or
		after the payoff date, confirm that balance to bring the warning back.
	</p>
	<p>
		If the promotion ends with a balance left, the warning says so. Tap Dismiss to hide it for you.
		Everyone who can see the account still sees it until they dismiss it.
	</p>
</HelpTopic>
