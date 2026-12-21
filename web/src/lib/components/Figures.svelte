<script lang="ts">
	import type { Snippet } from 'svelte';

	// A row of key figures in one outlined strip. On a phone they fold into
	// two columns, the first across both.
	let { children }: { children: Snippet } = $props();
</script>

<div class="figures">{@render children()}</div>

<style>
	.figures {
		display: grid;
		grid-auto-columns: minmax(0, 1fr);
		grid-auto-flow: column;
		border: 1px solid var(--border);
		border-radius: var(--radius);
	}
	.figures > :global(* + *) {
		border-left: 1px solid var(--border);
	}
	@media (max-width: 767px) {
		.figures {
			grid-template-columns: 1fr 1fr;
			grid-auto-flow: row;
		}
		.figures > :global(*) {
			border-left: none;
		}
		.figures > :global(:first-child) {
			grid-column: 1 / -1;
		}
		.figures > :global(:nth-child(n + 2)) {
			border-top: 1px solid var(--border);
		}
		.figures > :global(:nth-child(odd):not(:first-child)) {
			border-left: 1px solid var(--border);
		}
	}
</style>
