<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="The finance day">
	<p>
		The finance day screen reviews the period that just ended and looks ahead from today, for each
		of your finance days.
	</p>

	<h2>Open the finance day</h2>
	<p>
		Tap Finance day in the menu. Overview's Allocated on finance day heading and Profile also open
		it.
	</p>
	<p>Until you set finance days in Profile, the screen asks you to set them.</p>
	<p>
		The screen opens on your current finance day. Tap the arrows at the top to see the one before or
		after. The tag under the title says Past, Current or Upcoming. Tap Back to current to return.
	</p>
	<p>You can make changes on the current finance day only. The others have no look-ahead.</p>
	<p>
		The upcoming finance day shows the balance expected that day, what is due after it, and the
		current period so far. A card without a planned payment shows Not known yet, because its amount
		depends on its balance that day.
	</p>
	<p>
		On the upcoming finance day, In is the money that has arrived plus the pay still expected. Its
		note says how much is still expected. Pay counts toward the first finance day on or after its
		date.
	</p>

	<h2>Budget panels</h2>
	<p>The screen has one tab for each group of accounts you can see, called a panel:</p>
	<ul>
		<li>Personal: your accounts that are not shared with anyone.</li>
		<li>Shared with: the accounts shared with exactly the people it names.</li>
	</ul>
	<p>
		The names under the tabs are the open panel's accounts. Tap one to open it. Everyone who can see
		a panel's accounts sees the same panel, with their own finance days. Hidden accounts are left
		out.
	</p>
	<p>
		You can change a panel when you own or can edit every account in it. Otherwise you can only view
		it.
	</p>

	<h2>Set up a panel</h2>
	<p>Tap the menu button at the top right, then Panel settings.</p>
	<ol>
		<li>Tap Edit.</li>
		<li>Enter the Spending Budget per period. Enter 0 for none.</li>
		<li>Choose the Default paying account.</li>
		<li>Tap Save.</li>
	</ol>
	<p>
		A new Spending Budget counts from the current period on. Since the last finance day compares
		against it from your next finance day.
	</p>
	<p>To add pay, tap the menu button, then Pay.</p>
	<ol>
		<li>Tap Add pay.</li>
		<li>Choose the account it Arrives in, and enter a Name and Each payment.</li>
		<li>Choose the Schedule: Every week, Every two weeks, Twice a month, or Once a month.</li>
		<li>
			Enter the days it needs and the First pay date. Enter the First day without pay when it stops.
		</li>
		<li>Tap Add pay.</li>
	</ol>
	<p>
		Pay shows Expected until it arrives. To change pay, tap ... on its row, then Edit. To stop
		counting it, tap ... and Remove.
	</p>
	<p>
		Tap the menu button, then History, to see each change to its settings and pay, who made it, and
		when. Changes to your Personal panel's settings also show in Profile under Changes.
	</p>

	<h2>Work through a panel</h2>
	<p>A panel shows, from the top:</p>
	<ol>
		<li>
			After this finance day: what stays in checking and savings once everything in Pay before the
			next finance day is paid, with what is left of your Spending Budget and this period's card
			charges taken off. Pay due by today counts. Later pay does not. Lowest point: the look-ahead's
			lowest balance, its date, and the largest item that day.
		</li>
		<li>
			Balances to confirm: tap Review, then Confirm or Adjust on each manual account with a
			prediction waiting.
		</li>
		<li>
			Since the last finance day: In, Out, Spending Budget, and Bills, for the period that just
			ended. Tap one to see what is behind it.
		</li>
		<li>
			Pay before the next finance day: amounts due, your shares of split bills, and expected
			transactions. Each shows Covered, Not covered, or Overdue.
		</li>
		<li>Look-ahead: below.</li>
	</ol>
	<p>
		The Spending Budget counts money out of the panel's accounts and charges on its cards, on the
		day of the purchase. These do not count:
	</p>
	<ul>
		<li>A transfer between two accounts in the panel.</li>
		<li>A card, loan, or 0% promotion payment.</li>
		<li>A transaction linked to a split bill. Your share counts under Bills instead.</li>
		<li>A payment linked to an expected transaction.</li>
	</ul>
	<p>
		Possible transfers and possible bill payments show above Since the last finance day. They count
		as spending until you link them. Tap Link as a transfer or Link to the bill.
	</p>

	<h2>When pay arrives</h2>
	<p>
		After each sync, a deposit links to its pay date on its own. It fits when it is in the same
		account, within 7 days of the date, and within 20% of the amount. It then shows a Pay tag and
		counts toward the finance day of its pay date.
	</p>
	<p>
		myFi suggests the link instead when more than one deposit or pay date fits, when it may be a
		transfer, and for a deposit you typed. Accept the suggestion to link it.
	</p>
	<p>Late pay stays in the expected balance for 7 days. The current finance day asks about it:</p>
	<ul>
		<li>Tap Choose the deposit, then Link beside the one it came in as.</li>
		<li>Tap Not coming if it will not arrive. The balances stop counting it.</li>
	</ul>
	<p>To remove a link, tap the deposit on the account to open it, then tap Undo link.</p>

	<h2>Expected transactions</h2>
	<p>An expected transaction is a bill you know is coming, such as car insurance every August 2.</p>
	<ol>
		<li>Open the account it comes out of and tap + at the top right.</li>
		<li>Enter the Description, the Amount, and the Date.</li>
		<li>In Repeat, choose Never, Every month, or Every year.</li>
		<li>
			Tap Add expected transaction. On a manual account, tap Add transaction, with a date after
			today or a Repeat other than Never.
		</li>
	</ol>
	<p>
		After each sync, a synced charge that fits an expected transaction links to it on its own. It
		fits when it is on the same account, is money out, is within 7 days of the date, and is within
		20% of the amount. A one-off expected transaction leaves the list. A repeating one moves to its
		next date.
	</p>
	<p>
		These stay suggestions: a charge that also fits a split bill, a payment, or another expected
		transaction; a charge when another unlinked transaction in the account fits the same expected
		transaction; a money-in expected transaction; and a transaction you typed into a manual account.
		Accept the suggestion to link it.
	</p>
	<p>
		On the account, a linked charge shows the expected transaction's name. Tap it to open it. It
		shows Linked to, the bank's own words under Actual description, then Expected, Paid, and the
		Difference. An Automatic mark shows when myFi made the link.
	</p>
	<p>
		A yellow triangle on a transaction means it waits for you: a suggestion to accept or reject, or
		a charge more than 1% off that needs your answer.
	</p>
	<p>
		A charge within 1% of the expected amount counts as paid. If it is more than 1% off, Pay before
		the next finance day lists it with the difference.
	</p>
	<ul>
		<li>
			For a repeating expected transaction, myFi asks what to expect next time. Tap Expect, such as
			Expect $1,284.00, to use the amount you paid. Tap Keep, such as Keep $1,200.00, to leave it.
		</li>
		<li>For a one-off expected transaction, tap Got it.</li>
	</ul>
	<p>
		Expect, Keep, and Got it need edit rights on the account. They apply to everyone who sees the
		account.
	</p>
	<p>To say why the amounts differ, open the account, tap the charge, and add a comment.</p>
	<p>
		To remove a link, tap the charge on the account to open it, then tap Undo link. The expected
		transaction comes back as it was, and the charge returns to the suggestions.
	</p>
	<p>
		If you paid it without a charge myFi can link, tap Paid another way on it. A one-off one leaves
		the list. A repeating one moves to its next date.
	</p>
	<p>
		An expected transaction whose date passes shows Overdue in Pay before the next finance day until
		it is linked or marked paid another way. The look-ahead keeps counting it.
	</p>

	<h2>Paid from</h2>
	<p>Every payment in the look-ahead comes out of one account. Choose which:</p>
	<ul>
		<li>
			A card, loan, or 0% promotion: open it, tap the menu button at the top right, then Details and
			Edit details. Choose Paid from, and tap Save details.
		</li>
		<li>
			A recurring bill you pay: open the group's settings, find Recurring bills, choose Paid from
			under the bill, and tap Save.
		</li>
		<li>
			Everything else, such as your share of a split bill: the panel's Default paying account.
		</li>
	</ul>
	<p>Paid from lists the checking and savings accounts you can edit.</p>
	<p>
		When someone you share a card with picks an account you cannot see, it stays. As the card's
		owner, choose None in Paid from, tick Also clear a paying account that only someone you share
		with can see, and tap Save details.
	</p>

	<h2>The look-ahead</h2>
	<p>
		The look-ahead shows where the panel's cash goes over the next 12 months. It starts from today's
		checking and savings balances. Then, on each date, it:
	</p>
	<ul>
		<li>Adds pay.</li>
		<li>Takes away amounts due, split bills, and expected transactions.</li>
		<li>
			Takes away the Spending Budget on the first day of each period. For the current period it
			takes away what is left of it, and card charges you have made but not paid yet.
		</li>
	</ul>
	<p>
		Lowest point at the top of the panel shows the lowest balance, its date, and the largest item
		that day. The chart marks it.
	</p>
	<p>
		In Line, choose All accounts or one account. Tap Balance at each finance day to open a table of
		them. Tap a finance day to see the items behind it.
	</p>
	<p>
		Values that come from pay or expected transactions show Expected. Values from predictions show
		Estimate.
	</p>
</HelpTopic>
