<!-- Written by web/help.mjs from docs/user/src/bills/bills.md. Edit that file, then run just gen. -->
<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Bills">
	<p>
		Bills lists what you pay: the bills you add, and the payments of your cards, loans, and 0%
		promotions. Tap a bill to open it.
	</p>
	<ul>
		<li>Upcoming has every bill you still pay, with overdue ones first.</li>
		<li>Paid has what was paid, one month at a time. See What was paid below.</li>
	</ul>

	<h2>Add a bill</h2>
	<ol>
		<li>Tap + on a phone, or Add bill on Bills.</li>
		<li>Enter the Name, the Amount, and the Due date.</li>
		<li>In Repeat, choose Never, Monthly, or Yearly.</li>
		<li>In Paid from, choose the account it comes out of.</li>
		<li>If you paid it already, check Already paid.</li>
		<li>
			To share it, check Split with, followed by your group's name. With several groups it reads
			Split with a group. See <a href={resolve('/(app)/help/splitting')}>Split bills</a>.
		</li>
		<li>Tap Save.</li>
	</ol>
	<p>
		To make a bill from a transaction, open the transaction and tap Make a bill. The transaction
		pays the first due date.
	</p>
	<p>A bill on the 29th, 30th, or 31st is due on the last day of a shorter month.</p>
	<p>
		You do not add a bill for a card, loan, or 0% promotion. Its bill comes from the details of its
		account.
	</p>

	<h2>Pay a bill</h2>
	<p>
		myFi does not move money. Pay the bill as you always do. When the bank reports the payment, myFi
		links it to the due date or suggests the link. See <a href={resolve('/(app)/help/linking')}>
			Link transactions and auto-confirm
		</a>.
	</p>
	<p>
		Until then the due date shows Not paid yet, or Overdue once its date passes. Each due date is
		paid on its own.
	</p>
	<p>
		If no payment will arrive in myFi, open the bill and tap the due date under Payments. Then do
		one of these:
	</p>
	<ul>
		<li>To enter what you paid, tap Edit, fill in Actual amount, and tap Save.</li>
		<li>To count it as paid without an amount, tap Paid another way.</li>
	</ul>
	<p>
		Undo Paid another way takes it back. When a payment then counts for another due date, myFi names
		it and asks first. To put the payment back, mark the same due date Paid another way again.
	</p>
	<p>When a group shares the due date and its month is settled, reopen the month first.</p>

	<h2>What was paid</h2>
	<p>
		On Bills, tap Paid. The arrows go to an earlier or later month. A bill is in the month it was
		due, even when you paid it later.
	</p>
	<ul>
		<li>Bills paid is the total of the month, with loan and promotion payments.</li>
		<li>
			Card payments is the total paid to your cards. It can include bills charged to a card, so the
			two are not added together. A payment for no due date, such as one on a finance day, is in the
			month you paid it.
		</li>
	</ul>
	<p>
		Paid has about the last 12 months. For an older payment of a bill that repeats, open the bill
		from Upcoming, or from Stopped bills. For an older bill that does not repeat, open the menu on
		Bills and tap Older bills.
	</p>

	<h2>When the amount differs</h2>
	<p>
		When you paid more or less than expected on a bill that repeats, myFi asks what it should expect
		from now on. Paid and overdue due dates keep their amounts. The amount of a card, loan, or 0%
		promotion comes from its account, so myFi does not ask.
	</p>
	<p>For a bill you do not split, a difference of up to 1% counts as paid.</p>
	<p>To say why it differs, tap Edit on the due date and write a Comment.</p>

	<h2>Change a bill</h2>
	<ol>
		<li>Open the bill, tap the menu button at the top right, then Edit.</li>
		<li>Change the fields and tap Save.</li>
	</ol>
	<p>Paid and overdue due dates stay as they are.</p>
	<p>
		To change one due date only, tap it under Payments, then Edit. To skip it, tap Remove. A due
		date you remove does not come back.
	</p>
	<p>
		The amount and dates of a card, loan, or 0% promotion come from its account. Tap the link to its
		details at the top of the bill.
	</p>

	<h2>Stop or delete a bill</h2>
	<p>Open the bill's menu and tap Stop or Delete. The menu shows the one that fits.</p>
	<ul>
		<li>
			Stop ends the due dates from today on. What is paid or overdue stays. A stopped bill cannot
			start again.
		</li>
		<li>Delete removes a bill with nothing paid.</li>
	</ul>
	<p>To find a stopped bill, open the menu on Bills and tap Stopped bills.</p>

	<h2>Who changed what</h2>
	<p>
		Open the bill's menu and tap History. Each line says who made the change, when, and the values
		before and after.
	</p>
	<p>
		History in the sidebar lists the changes to everything you can see. On a phone, tap your initial
		at the top right, then History. A change made through an AI app shows an AI tag.
	</p>
</HelpTopic>
