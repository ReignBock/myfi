<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Add and change bills">
	<h2>Add a bill</h2>
	<ol>
		<li>Tap Add, or Add bill on Splits.</li>
		<li>Enter the amount, the payee, and the bill type.</li>
		<li>Choose who paid and the date.</li>
		<li>Add a comment if you want to. Tap Save.</li>
	</ol>
	<p>The bill appears in Splits, in the month of its date.</p>
	<p>If that month is already settled, the bill goes to the earliest month that is not settled.</p>

	<h2>Change the split for one bill</h2>
	<p>Each bill starts with the percentages of its bill type.</p>
	<p>
		To use other percentages for one bill, check Change split for this bill. Enter a percentage for
		each person. The percentages add up to 100.
	</p>

	<h2>Edit or delete a bill</h2>
	<ol>
		<li>Open Splits and choose the month.</li>
		<li>Tap the bill.</li>
		<li>Change the fields and tap Save. Or tap Delete and confirm.</li>
	</ol>
	<p>You can edit or delete a bill only while its month is not settled.</p>

	<h2>Who changed what</h2>
	<p>myFi records every change. It saves who made it, when, and the values before and after.</p>
	<p>
		Everyone in the group can read these records under Changes in History. A line with several
		changes opens to show each value before and after.
	</p>
	<p>
		Changes also cover groups, members, bill types, and recurring bills. A change made through an AI
		app shows the person's name with an AI tag.
	</p>
</HelpTopic>
