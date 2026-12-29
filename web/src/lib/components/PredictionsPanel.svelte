<script lang="ts">
	import { tick } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import PredictionList from './PredictionList.svelte';

	type Prediction = components['schemas']['Prediction'];

	// One account's predicted balances, with Confirm and Adjust for people
	// with edit rights (PredictionList). onchanged runs after each, so the
	// page reloads the predictions and the balance.
	let {
		predictions,
		currency,
		promotionNames,
		editable,
		onchanged
	}: {
		predictions: Prediction[];
		/** The account's currency, such as USD. */
		currency: string;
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
	<h2 id="predictions-title" class="popup-title" tabindex="-1" bind:this={heading}>Predictions</h2>
	{#if predictions.length === 0}
		<p class="muted">No predictions to confirm.</p>
	{:else}
		<PredictionList
			{predictions}
			{currency}
			name={whose}
			editable={() => editable}
			onchanged={changed}
		/>
	{/if}
</section>

<style>
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
</style>
