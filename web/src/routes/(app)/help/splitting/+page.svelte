<script lang="ts">
	import HelpTopic from '#lib/components/HelpTopic.svelte';
</script>

<HelpTopic title="How bills are split">
	<h2>Bill types</h2>
	<p>Every bill has a bill type, such as Mortgage or Repairs.</p>
	<p>
		A bill type sets a default percentage for each person in the group. The percentages add up to
		100.
	</p>
	<p>
		Set them in group settings, under Bill types. On Splits, tap the menu button at the top right,
		then Group settings.
	</p>

	<h2>Changes to a bill type</h2>
	<p>A new bill copies the percentages of its bill type.</p>
	<p>Later changes to the bill type do not change bills you already added.</p>
	<p>
		To stop using a bill type, tap Archive next to it. Bills that use it keep it, but it cannot
		change, and new bills cannot use it. Archived bill types are listed under Archived bill types.
	</p>

	<h2>Cents that do not divide evenly</h2>
	<p>myFi works in whole cents. Sometimes a bill does not divide evenly.</p>
	<p>First, each person gets their share rounded down. That leaves a few cents over.</p>
	<p>
		Each leftover cent goes to a different person. The shares closest to rounding up get them first.
	</p>
	<p>The same bill always splits the same way.</p>

	<h2>Examples</h2>
	<p>Jordan and Casey split a $10.01 bill 50/50. Each share is $5.005, so they tie.</p>
	<p>
		One of them gets $5.01 and the other gets $5.00. The same person gets the extra cent every time.
	</p>
	<p>
		Jordan, Casey, and Riley split a $1.00 bill 33.33%, 33.33%, and 33.34%. Each share rounds down
		to 33 cents, which leaves 1 cent.
	</p>
	<p>Riley's share is closest to rounding up, so Riley pays 34 cents.</p>
</HelpTopic>
