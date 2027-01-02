<!-- Written by web/help.mjs from docs/user/src/accounts/finance-days.md. Edit that file, then run just gen. -->
<script lang="ts">
	import { resolve } from '$app/paths';
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Finance days">
	<p>A finance day is a day of the month when you sit down and do your finances.</p>
	<p>
		Each bill, and each card, loan, and 0% promotion payment, belongs to one of your finance days.
	</p>

	<h2>Set your finance days</h2>
	<ol>
		<li>Open Profile and find Finance days.</li>
		<li>Tap Add a finance day and choose the day.</li>
		<li>Add more days the same way. To drop one, tap Remove.</li>
		<li>Tap Save finance days.</li>
	</ol>
	<p>Profile lists each change to your finance days under Changes.</p>
	<p>A finance day on the 29th, 30th, or 31st falls on the last day in shorter months.</p>
	<p>
		Each person sets their own finance days. A shared card or loan uses the finance days of the
		person looking at it.
	</p>

	<h2>Which finance day a payment belongs to</h2>
	<p>A payment belongs to your last finance day before its due date.</p>
	<p>A payment due on a finance day belongs to the finance day before it.</p>
	<p>With finance days on the 1st and the 15th:</p>
	<ul>
		<li>Due on the 10th belongs to the 1st.</li>
		<li>Due on the 15th belongs to the 1st.</li>
		<li>Due on the 16th belongs to the 15th.</li>
	</ul>

	<h2>Choose which transactions show</h2>
	<p>An account's transactions have a dropdown at the top:</p>
	<ul>
		<li>Count: the newest transactions, as many per page as you enter. It starts at 20.</li>
		<li>Month: one month. It starts on the current month.</li>
		<li>
			Finance Day: from a finance day to the day before the next one. It starts on the current
			finance day.
		</li>
	</ul>
	<p>
		Tap the arrows to see an earlier or later month or finance day. Tap Back to current to return.
	</p>
	<p>Finance Day shows once you set your finance days. Each device keeps its own choice.</p>

	<h2>Allocated on finance day</h2>
	<p>
		Overview lists what belongs to your current finance day, under Allocated on finance day. The
		current finance day is your latest one on or before today.
	</p>
	<p>Each item shows its due date, its amount, and where it stands:</p>
	<ul>
		<li>Covered: payments linked since its finance day add up to the amount.</li>
		<li>An amount such as $50 paid: part of it is paid.</li>
		<li>Not paid yet.</li>
		<li>Overdue: its due date passed and it is not covered.</li>
	</ul>
	<p>
		Covered items stay in the list. Overdue items stay at the top until they are covered or marked
		paid another way.
	</p>
	<p>
		A card paid in full has one overdue item, however many months you missed. Its amount is never
		more than the card owed on your current finance day. It shows since when it is overdue, and Paid
		another way closes all of it. A card paid a set amount, a loan and a 0% promotion have an item
		for each due date.
	</p>
	<p>Until you set finance days, Overview lists amounts due by due date, under Due by date.</p>
	<p>
		Your <a href={resolve('/(app)/help/savings')}>Savings deposits</a> come after them. Each shows what
		is still to move. A deposit that arrived, or that you marked Done, takes nothing more.
	</p>

	<h2>The amount due</h2>
	<ul>
		<li>
			A card: its balance on the finance day. Charges after that day belong to the next one, and so
			does what an earlier amount due still has to pay.
		</li>
		<li>A loan or 0% promotion: the payment amount from its details.</li>
		<li>
			A card with promotions inside it: its balance outside the promotions, plus each promotion's
			payment.
		</li>
	</ul>
	<p>Tap an item to see the account's transactions since the last payment.</p>

	<h2>Plan a smaller card payment</h2>
	<ol>
		<li>Open the card and tap Amounts due.</li>
		<li>Tap the menu button on the amount's row, then Plan a payment.</li>
		<li>Enter the Planned payment and tap Save plan.</li>
	</ol>
	<p>
		The planned payment becomes the amount due. You can plan until the due date has passed. To go
		back to the whole balance, tap Pay the full amount.
	</p>

	<h2>Paid another way</h2>
	<p>
		If you paid an overdue amount without a payment myFi can link, open the account and tap Amounts
		due. Tap the menu button on its row, then Paid another way. It is no longer due. Undo on its row
		takes it back. When a payment then counts for another due date, myFi names it and asks first. To
		put the payment back, mark the same due date Paid another way again.
	</p>

	<h2>Balance after allocation</h2>
	<p>
		Balance after allocation is Current balance minus what is due and not yet paid, and minus your
		Savings deposits still to make. A payment you added for a later day still comes off. A Savings
		deposit comes off until it arrives in savings, so the figure rises again then.
	</p>
	<p>Current balance is the total of your checking and savings balances.</p>
</HelpTopic>
