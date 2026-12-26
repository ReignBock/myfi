<script lang="ts">
	import type { Fact } from '#lib/facts.ts';

	// Small facts about a line above or beside them, such as a date, an
	// account and an amount: quiet text with a thin rule between them. A fact
	// with an href opens what it names. block puts them on a line of their own.
	let { facts, block = false }: { facts: Fact[]; block?: boolean } = $props();
</script>

<!-- eslint-disable svelte/no-navigation-without-resolve -- the caller resolves every href -->
<span class={['facts', { block }]}>
	<span class="list">
		{#each facts as f, i (i)}
			<span class="fact">
				{#if typeof f === 'string'}{f}{:else}<a href={f.href}>{f.text}</a>{/if}
			</span>
		{/each}
	</span>
</span>

<!-- eslint-enable svelte/no-navigation-without-resolve -->

<style>
	/* The clip hides the rule before the first fact of each line. */
	.facts {
		display: inline-block;
		max-width: 100%;
		overflow: hidden;
		vertical-align: bottom;
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.block {
		display: block;
	}
	.list {
		display: flex;
		flex-wrap: wrap;
		row-gap: var(--space-1);
		margin-left: calc(-1 * var(--space-2) - 1px);
	}
	.fact {
		padding: 0 var(--space-2);
		border-left: 1px solid color-mix(in srgb, var(--muted) 50%, var(--border));
		line-height: 1.4;
		overflow-wrap: anywhere;
	}
	.fact a {
		color: inherit;
	}
</style>
