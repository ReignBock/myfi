<script lang="ts">
	import type { Snippet } from 'svelte';

	// A part of a page that is not a table: a heading, its content, and a
	// divider before the next section. No box. actions are its buttons, at the
	// right of the heading.
	let {
		title,
		id,
		actions,
		children
	}: { title: string; id: string; actions?: Snippet; children: Snippet } = $props();
</script>

<section class="section" aria-labelledby={id}>
	{#if actions}
		<div class="head">
			<h2 {id}>{title}</h2>
			{@render actions()}
		</div>
	{:else}
		<h2 {id}>{title}</h2>
	{/if}
	{@render children()}
</section>

<style>
	.section {
		padding: var(--space-4) 0;
	}
	.section + :global(.section) {
		border-top: 1px solid var(--border);
	}
	.head {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-2) var(--space-3);
		margin-bottom: var(--space-3);
	}
	.head h2 {
		margin-bottom: 0;
	}
	h2 {
		margin-bottom: var(--space-3);
		font-size: var(--text-md);
		font-weight: 600;
	}
</style>
