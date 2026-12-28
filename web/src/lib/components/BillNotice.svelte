<script lang="ts">
	import { billNotice } from '#lib/billNotice.svelte.ts';

	// Says a notice about a bill on the screen that shows, once: the next screen
	// starts without it.
	let said = $state('');

	$effect(() => {
		if (!billNotice.text) return;
		said = billNotice.text;
		billNotice.text = '';
	});
</script>

{#if said}<p role="status">{said}</p>{/if}

<style>
	p {
		margin: 0 0 var(--space-3);
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
	}
</style>
