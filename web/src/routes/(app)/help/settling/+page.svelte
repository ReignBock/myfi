<!-- Written by web/help.mjs from docs/user/src/bills/settling.md. Edit that file, then run just gen. -->
<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="Settle a month">
	<h2>What the transfers mean</h2>
	<p>Splits shows who pays whom for the month, such as Jordan pays Casey $2,394.</p>
	<p>
		myFi adds up what each person paid and what each person owes. It shows the fewest payments that
		make everyone even.
	</p>

	<h2>Pay outside the app</h2>
	<p>myFi does not move money. Make the payments yourselves, in cash or by bank transfer.</p>

	<h2>Mark a month settled</h2>
	<ol>
		<li>Make the payments.</li>
		<li>Open Splits and choose the month.</li>
		<li>Tap Mark <em>Month</em> settled, for example Mark March settled.</li>
		<li>Tap Settle.</li>
	</ol>
	<p>Anyone in the group can do this. myFi saves the payments shown at that moment.</p>
	<p>Settle months in order. An earlier month with bills has to be settled first.</p>
	<p>Overdue bills do not block settling. They move to the next month that is not settled.</p>

	<h2>Settled months are locked</h2>
	<p>You cannot add, edit, or delete bills in a settled month.</p>

	<h2>Reopen a month</h2>
	<p>You can reopen only the latest settled month.</p>
	<ol>
		<li>Open History. On a phone, tap your initial at the top right, then History.</li>
		<li>Find the month under Settled months.</li>
		<li>Tap Reopen and confirm.</li>
	</ol>
	<p>
		The month unlocks. Payments that a bank corrected while it was settled get their new amounts.
		History records who settled it and who reopened it.
	</p>
</HelpTopic>
