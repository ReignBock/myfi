<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Recurring bills and expected amounts">
	<h2>Recurring bills</h2>
	<p>A recurring bill is a bill that comes every month, such as the mortgage.</p>
	<p>Add one in group settings, under Recurring bills. Choose Add recurring bill. Then fill in:</p>
	<ul>
		<li>Bill type</li>
		<li>Payee</li>
		<li>Usual payer</li>
		<li>Expected amount</li>
		<li>Day of month</li>
		<li>Start month</li>
	</ul>
	<p>Each month myFi adds a bill with the expected amount.</p>
	<p>
		To end a recurring bill, tap Stop next to it. It makes no more expected bills. The bills it
		already made stay.
	</p>

	<h2>Expected and actual amounts</h2>
	<p>The expected amount is what you plan to pay. The actual amount is what the bill cost.</p>
	<p>
		When the real bill arrives, open the bill in Splits. Enter the actual amount in Actual amount
		and tap Save.
	</p>
	<p>
		Splits shows both amounts and the difference. The split and the settlement use the actual
		amount.
	</p>

	<h2>Explain a difference</h2>
	<p>Use the Comment field to say why the actual amount differs.</p>
	<p>Everyone in the group sees the comment next to the bill.</p>

	<h2>Update the expected amount</h2>
	<p>
		When the actual amount differs, myFi asks if you want to use it as the expected amount from now
		on. Tap Yes or No.
	</p>
	<p>Bills already added keep their expected amounts.</p>

	<h2>Overdue bills</h2>
	<p>
		A bill with no actual amount shows Overdue after its date. An overdue bill does not count toward
		settlement.
	</p>
	<p>Enter its actual amount to include it.</p>
</HelpTopic>
