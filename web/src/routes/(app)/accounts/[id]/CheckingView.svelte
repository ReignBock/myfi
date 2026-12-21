<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { checkingFigures } from '#lib/accountFigures.ts';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';

	type Account = components['schemas']['Account'];

	// A checking account (the page system design, 6.6): its figures, the
	// prompts, then its transactions. No tabs.
	let {
		account,
		prompts,
		transactions
	}: { account: Account; prompts: Snippet; transactions: Snippet } = $props();
</script>

<Figures>
	{#each checkingFigures(account) as f (f.label)}
		<Figure {...f} />
	{/each}
</Figures>
{@render prompts()}
<section class="list" aria-labelledby="transactions-title">
	<h2 id="transactions-title">Transactions</h2>
	{@render transactions()}
</section>

<style>
	.list {
		display: grid;
		gap: var(--space-3);
		margin-top: var(--space-5);
		min-width: 0;
		overflow-x: auto;
	}
	h2 {
		margin: 0;
		font-size: var(--text-lg);
	}
</style>
