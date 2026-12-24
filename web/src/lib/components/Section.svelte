<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { HelpPart } from '#lib/account.ts';
	import HelpTip from './HelpTip.svelte';

	// A part of a page that is not a table: a heading, its content, and a
	// divider before the next section. No box. actions are its buttons, at the
	// right of the heading. help puts a "?" after the heading.
	let {
		title,
		id,
		actions,
		help,
		children
	}: {
		title: string;
		id: string;
		actions?: Snippet;
		help?: HelpPart[];
		children: Snippet;
	} = $props();
</script>

<section class="section" aria-labelledby={id}>
	{#if actions || help}
		<div class="head">
			<div class="title">
				<h2 {id}>{title}</h2>
				{#if help}<HelpTip label={title} parts={help} inline />{/if}
			</div>
			{@render actions?.()}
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
	.title {
		display: flex;
		align-items: center;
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
