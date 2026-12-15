<script lang="ts">
	import { tick } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import Card from './Card.svelte';
	import PredictionList from './PredictionList.svelte';

	type Prediction = components['schemas']['Prediction'];

	// One account's predicted balances, with Confirm and Adjust for people
	// with edit rights (PredictionList). onchanged runs after each, so the
	// page reloads the predictions and the balance.
	let {
		predictions,
		promotionNames,
		editable,
		onchanged
	}: {
		predictions: Prediction[];
		/** Each promotion's name by ID, for predictions of promotions inside a card. */
		promotionNames: Map<number, string>;
		editable: boolean;
		onchanged: () => Promise<void>;
	} = $props();

	let heading = $state<HTMLElement>();

	function whose(p: Prediction): string {
		if (p.promotionId == null) return 'Balance';
		return promotionNames.get(p.promotionId) ?? 'Promotion';
	}

	async function changed() {
		await onchanged();
		// The row is gone; keep focus in this section.
		await tick();
		heading?.focus();
	}
</script>

<section aria-labelledby="predictions-title">
	<Card>
		<h2 id="predictions-title" tabindex="-1" bind:this={heading}>Predictions</h2>
		{#if predictions.length === 0}
			<p class="muted">No predictions to confirm.</p>
		{:else}
			<p class="muted">
				myFi predicts each balance from the last confirmed one. Confirm it, or adjust it to what the
				lender shows.
			</p>
			<PredictionList {predictions} name={whose} editable={() => editable} onchanged={changed} />
		{/if}
	</Card>
</section>

<style>
	p {
		margin: 0;
	}
	h2 {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
	}
	.muted {
		color: var(--muted);
	}
</style>
