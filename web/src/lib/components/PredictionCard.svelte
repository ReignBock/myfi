<script lang="ts">
	import { tick } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { owedInput, parseOwed, predictionLabel } from '#lib/account.ts';
	import { shortDate } from '#lib/months.ts';
	import Button from './Button.svelte';
	import Card from './Card.svelte';
	import Field from './Field.svelte';

	type Prediction = components['schemas']['Prediction'];

	// Predicted balances, each labeled Predicted until someone confirms it.
	// With edit rights each has Confirm, which stores the predicted value as
	// the confirmed balance, and Adjust, which stores the amount typed instead,
	// owed or a credit. Both post a confirmation for the prediction's day.
	// onchanged runs after each, so the page reloads the predictions and the
	// balance.
	let {
		accountId,
		predictions,
		promotionNames,
		editable,
		onchanged
	}: {
		accountId: number;
		predictions: Prediction[];
		/** Each promotion's name by ID, for predictions of promotions inside a card. */
		promotionNames: Map<number, string>;
		editable: boolean;
		onchanged: () => Promise<void>;
	} = $props();

	const keyOf = (p: Prediction) => `${p.promotionId ?? 'a'} ${p.onDay}`;

	let adjusting = $state<string | null>(null);
	let amount = $state('');
	let credit = $state(false);
	let fieldError = $state('');
	let busy = $state<string | null>(null);
	let error = $state<{ key: string; text: string } | null>(null);
	let heading = $state<HTMLElement>();

	function whose(p: Prediction): string {
		if (p.promotionId == null) return 'Balance';
		return promotionNames.get(p.promotionId) ?? 'Promotion';
	}

	function startAdjust(p: Prediction) {
		adjusting = keyOf(p);
		({ amount, credit } = owedInput(p.balanceCents));
		fieldError = '';
		error = null;
	}

	async function send(p: Prediction, balanceCents: number) {
		const key = keyOf(p);
		if (busy) return;
		busy = key;
		error = null;
		try {
			await call(
				api.POST('/accounts/{accountId}/confirmations', {
					params: { path: { accountId } },
					body: {
						onDay: p.onDay,
						balanceCents,
						...(p.promotionId != null ? { promotionId: p.promotionId } : {})
					}
				})
			);
			adjusting = null;
			await onchanged();
			// The row is gone; keep focus in this section.
			await tick();
			heading?.focus();
		} catch (e) {
			error = { key, text: problemText(e, 'The balance could not be confirmed. Try again.') };
		} finally {
			busy = null;
		}
	}

	function saveAdjust(e: SubmitEvent, p: Prediction) {
		e.preventDefault();
		const r = parseOwed(amount, credit);
		if ('error' in r) {
			fieldError = r.error;
			return;
		}
		fieldError = '';
		void send(p, r.cents);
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
			<ul>
				{#each predictions as p (keyOf(p))}
					{@const key = keyOf(p)}
					<li>
						<div class="line">
							<span class="name">
								{whose(p)}
								<span class="meta">On {shortDate(p.onDay)}</span>
							</span>
							<span class="amount">
								<span>{predictionLabel(p)}</span>
								<span class="tag">Predicted</span>
							</span>
						</div>
						{#if editable}
							{#if adjusting === key}
								<form onsubmit={(e) => saveAdjust(e, p)} novalidate>
									<Field label="Amount" error={fieldError}>
										{#snippet input({ id, describedby, invalid })}
											<input
												{id}
												type="text"
												inputmode="decimal"
												bind:value={amount}
												aria-describedby={describedby}
												aria-invalid={invalid}
											/>
										{/snippet}
									</Field>
									<Field label="Balance is">
										{#snippet input({ id })}
											<select
												{id}
												value={credit ? 'credit' : 'owed'}
												onchange={(e) => (credit = e.currentTarget.value === 'credit')}
											>
												<option value="owed">Owed</option>
												<option value="credit">A credit</option>
											</select>
										{/snippet}
									</Field>
									<div class="buttons">
										<Button
											variant="secondary"
											disabled={busy === key}
											onclick={() => (adjusting = null)}
										>
											Cancel
										</Button>
										<Button type="submit" needsConnection disabled={busy === key}>
											{busy === key ? 'Saving' : 'Save'}
										</Button>
									</div>
								</form>
							{:else}
								<div class="buttons">
									<Button
										needsConnection
										disabled={busy !== null}
										onclick={() => send(p, p.balanceCents)}
									>
										{busy === key ? 'Confirming' : 'Confirm'}
									</Button>
									<Button
										variant="secondary"
										disabled={busy !== null}
										onclick={() => startAdjust(p)}
									>
										Adjust
									</Button>
								</div>
							{/if}
						{/if}
						{#if error?.key === key}<p class="error" role="alert">{error.text}</p>{/if}
					</li>
				{/each}
			</ul>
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
	.muted,
	.meta {
		color: var(--muted);
	}
	.meta {
		display: block;
		font-size: var(--text-xs);
		font-weight: 400;
	}
	ul {
		margin: var(--space-2) 0 0;
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		padding: var(--space-2) 0;
	}
	li + li {
		border-top: 1px solid var(--border);
	}
	.line {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-3);
	}
	.name {
		font-weight: 600;
	}
	.amount {
		text-align: right;
		white-space: nowrap;
	}
	.tag {
		margin-left: var(--space-2);
		padding: 0 var(--space-2);
		border: 1px solid var(--attention);
		border-radius: var(--radius);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
