<script lang="ts">
	import { untrack } from 'svelte';
	import { navigating } from '$app/state';
	import { billNotice, withLine, type BillLine } from '#lib/billNotice.svelte.ts';

	// Says what there is to say about other bills on the screen that shows, once:
	// the next screen starts without it.
	// On the way to another screen a line waits, as this one is about to go.
	let said = $state.raw<BillLine[]>([]);

	$effect(() => {
		const lines = billNotice.lines;
		if (lines.length === 0 || navigating.to !== null) return;
		said = lines.reduce(
			withLine,
			untrack(() => said)
		);
		billNotice.lines = [];
	});
</script>

{#if said.length > 0}
	<div role="status">
		{#each said as line (line.bill)}<p>{line.text}</p>{/each}
	</div>
{/if}

<style>
	div {
		display: grid;
		gap: var(--space-1);
		margin-bottom: var(--space-3);
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
	}
	p {
		margin: 0;
	}
</style>
