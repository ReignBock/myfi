<script lang="ts">
	import type { Snippet } from 'svelte';

	// A row of key figures in one outlined strip, a list named Key figures.
	// On a phone they fold into two columns, the first across both.
	let { children }: { children: Snippet } = $props();
</script>

<ul class="figures" aria-label="Key figures">{@render children()}</ul>

<style>
	/* The 1px gaps over the border colour draw the lines between figures. */
	.figures {
		margin: 0;
		padding: 0;
		list-style: none;
		display: grid;
		grid-auto-columns: minmax(0, 1fr);
		grid-auto-flow: column;
		gap: 1px;
		overflow: hidden;
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--border);
	}
	.figures > :global(*) {
		background: var(--surface);
	}
	/* A phone: two columns; with an odd count the first figure takes a row. */
	@media (max-width: 1023px) {
		.figures {
			grid-template-columns: 1fr 1fr;
			grid-auto-flow: row;
		}
		.figures > :global(:first-child:nth-last-child(odd)) {
			grid-column: 1 / -1;
		}
	}
</style>
