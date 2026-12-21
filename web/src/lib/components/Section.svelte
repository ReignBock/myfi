<script lang="ts">
	import type { Snippet } from 'svelte';

	// A part of a page that is not a table: a heading, its content, and a
	// divider before the next section. No box.
	let { title, id, children }: { title: string; id: string; children: Snippet } = $props();
</script>

<section class="section" aria-labelledby={id}>
	<h2 {id}>{title}</h2>
	{@render children()}
</section>

<style>
	.section {
		padding: var(--space-4) 0;
	}
	.section + :global(.section) {
		border-top: 1px solid var(--border);
	}
	h2 {
		margin-bottom: var(--space-3);
		font-size: var(--text-md);
		font-weight: 600;
	}
</style>
