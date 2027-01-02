<!-- Written by web/help.mjs from docs/user/src/budget/finance-day.md. Edit that file, then run just gen. -->
<script lang="ts">
	import { resolve } from '$app/paths';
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
	<p>Pay is set up on <a href={resolve('/(app)/help/income')}>Income</a>.</p>
	<p>
		Tap the menu button, then History, to see each change to its settings, who made it, and when.
	</p>

	<h2>Work through a panel</h2>
	<p>A panel shows, from the top:</p>
	<ol>
		<li>
			After this finance day: what stays in checking and savings once everything in Pay before the
			next finance day is paid, with your Savings deposits, what is left of your Spending Budget,
			this period's card charges, and money out you added for a day before the next finance day
			taken off. Pay due by today counts. Later pay does not. A Savings deposit comes off until it
			arrives in savings, so the figure rises again then. Lowest point: the look-ahead's lowest
			balance, its date, and the largest item that day.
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
			Pay before the next finance day: each card, loan, and 0% promotion payment, and each bill. A
			split bill also shows your share. Covered means that it is paid.
		</li>
		<li>Savings deposits: what to move into savings. See below.</li>
		<li>Look-ahead: below.</li>
	</ol>
	<p>
		The Spending Budget counts money out of the panel's accounts and charges on its cards, on the
		day of the purchase. These do not count:
	</p>
	<ul>
		<li>A transfer between two accounts in the panel.</li>
		<li>A card, loan, or 0% promotion payment.</li>
		<li>
			A payment linked to a bill. It counts under Bills instead, and a split bill counts as your
			share.
		</li>
	</ul>
	<p>
		Possible transfers and possible bill payments show above Since the last finance day. They count
		as spending until you link them. Tap Link as a transfer or Link to the bill.
	</p>

	<h2>Move your Savings deposits</h2>
	<p>
		Savings deposits lists each <a href={resolve('/(app)/help/savings')}>Savings deposit</a> you make
		from the panel's accounts, such as Move $200.00 to Rainy Day Savings.
	</p>
	<ol>
		<li>Move the money at your bank.</li>
		<li>Tap Done. The money is then not set aside any more.</li>
		<li>If you tapped it by mistake, tap Undo.</li>
	</ol>
	<p>
		When the bank shows the money in savings, the line says Arrived, also without Done. When a part
		arrives, it says what is still to move, such as Move $50.00 to Rainy Day Savings, with $50.00 of
		$200.00 left. Interest and pay do not count.
	</p>
	<p>
		Only you see your Savings deposits here. The next finance day lists each whole deposit, without
		Done. A past finance day does not list them.
	</p>
	<p>
		If your bank takes the money out days before it arrives in savings, the deposit stays set aside
		until then. Tap Done to stop that.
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

	<h2>When a bill is paid</h2>
	<p>
		After each sync, a charge links to its bill on its own when that bill is the only fit. It fits
		when it comes out of the bill's account, within 7 days of the due date and within 20% of the
		amount.
	</p>
	<p>
		A split bill is suggested instead, until you turn on Auto-confirm. See <a
			href={resolve('/(app)/help/linking')}
		>
			Link transactions and auto-confirm
		</a>.
	</p>
	<p>
		A charge within 1% of the expected amount counts as paid. When it is further off, Pay before the
		next finance day lists it with the difference:
	</p>
	<ul>
		<li>
			For a bill that repeats, tap Expect, such as Expect $1,284.00, to expect what you paid from
			now on. Tap Keep, such as Keep $1,200.00, to leave the amount.
		</li>
		<li>For a bill that does not repeat, tap Got it.</li>
	</ul>
	<p>
		On the account, a linked charge shows the bill's name. Open it to see the bank's own words under
		Actual description, then Expected, Paid, and the Difference. A yellow triangle means that it
		waits for your answer.
	</p>
	<p>To remove a link, open the charge on the account and tap Undo link.</p>
	<p>
		If no charge will arrive, see <a href={resolve('/(app)/help/bills')}>Bills</a>. An overdue bill
		stays in the list and in the look-ahead until it is paid.
	</p>

	<h2>Expected transactions</h2>
	<p>
		An expected transaction is a deposit you know is coming, or a transfer the bank has not reported
		yet. Money you have to pay is a bill.
	</p>
	<p>
		A deposit that fits an expected one is suggested. Accept the suggestion to link it. See <a
			href={resolve('/(app)/help/manual')}
		>
			Manual accounts and predictions
		</a> to add one.
	</p>

	<h2>Paid from</h2>
	<p>Every payment in the look-ahead comes out of one account. Choose which:</p>
	<ul>
		<li>
			A card, loan, or 0% promotion: open it, tap the menu button at the top right, then Details and
			Edit details. Choose Paid from, and tap Save details. When a group splits the payment, the
			person who pays it chooses instead: open its bill, tap the menu button, then Paid from.
		</li>
		<li>
			A bill: open it, tap the menu button at the top right, then Edit. Choose Paid from, and tap
			Save. For a split bill, only the person who pays it can choose.
		</li>
		<li>
			Everything else, such as a bill with no account of its own: the panel's Default paying
			account.
		</li>
	</ul>
	<p>
		Paid from lists the checking and savings accounts you can edit. A bill you do not split can also
		come out of a card.
	</p>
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
		<li>
			Takes away amounts due, bills, and expected transactions. A 0% promotion's payoff comes out of
			its Payoff account.
		</li>
		<li>Moves your Savings deposits into savings on each finance day.</li>
		<li>Moves the withdrawals and transfers you typed for a later day.</li>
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
		Values that come from pay, bills, or expected transactions show Expected. Values from
		predictions show Estimate.
	</p>
</HelpTopic>
