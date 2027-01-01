<script lang="ts">
	import WordTag from './WordTag.svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { owedInput, parseOwed, predictionLabel } from '#lib/account.ts';
	import { moneyUnit } from '#lib/money.ts';
	import { lateAnswers } from '#lib/late.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type Prediction = components['schemas']['Prediction'];

	// Predicted balances, each labeled Estimate until someone confirms it.
	// Where editable allows, each has Confirm, which stores the predicted
	// value as the confirmed balance, and Adjust, which stores the amount
	// typed instead, owed or a credit. Both post a confirmation for the
	// prediction's day to its own account. onchanged runs after each, so the
	// page reloads what the confirmation changed.
	let {
		predictions,
		currency,
		name,
		editable,
		onchanged
	}: {
		predictions: Prediction[];
		/** The account's currency, such as USD. */
		currency: string;
		/** What the row is a balance of: the account, or a promotion in it. */
		name: (p: Prediction) => string;
		editable: (p: Prediction) => boolean;
		onchanged: () => Promise<void>;
	} = $props();

	const keyOf = (p: Prediction) => `${p.accountId} ${p.promotionId ?? 'a'} ${p.onDay}`;

	let adjusting = $state<string | null>(null);
	let amount = $state('');
	let credit = $state(false);
	let fieldError = $state('');
	const late = lateAnswers();
	let busy = $state<string | null>(null);
	let error = $state<{ key: string; text: string } | null>(null);

	function startAdjust(p: Prediction) {
		adjusting = keyOf(p);
		({ amount, credit } = owedInput(p.balanceCents));
		fieldError = '';
		error = null;
	}

	async function send(p: Prediction, balanceCents: number) {
		const [key, about] = [keyOf(p), name(p)];
		if (busy) return;
		busy = key;
		error = null;
		try {
			await call(
				api.POST('/accounts/{accountId}/confirmations', {
					params: { path: { accountId: p.accountId } },
					body: {
						onDay: p.onDay,
						balanceCents,
						...(p.promotionId != null ? { promotionId: p.promotionId } : {})
					}
				})
			);
			adjusting = null;
			await onchanged();
		} catch (e) {
			const unsaved = 'The balance could not be confirmed. Try again.';
			if (!late.lost(e, unsaved, about)) error = { key, text: problemText(e, unsaved) };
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

<ul>
	{#each predictions as p (keyOf(p))}
		{const key = $derived(keyOf(p))}
		<li>
			<div class="row">
				<span class="name">
					{name(p)}
					<span class="meta">On {formatDate(p.onDay)}</span>
				</span>
				<span class="amount">
					<WordTag tag="Estimate" before />
					<span>{predictionLabel(p, currency)}</span>
				</span>
			</div>
			{#if editable(p)}
				{#if adjusting === key}
					<form onsubmit={(e) => saveAdjust(e, p)} novalidate>
						<Field label="Amount" unit={moneyUnit(currency)} error={fieldError}>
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
						<Button variant="secondary" disabled={busy !== null} onclick={() => startAdjust(p)}>
							Adjust
						</Button>
					</div>
				{/if}
			{/if}
			{#if error?.key === key}<p class="error" role="alert">{error.text}</p>{/if}
		</li>
	{/each}
</ul>

<style>
	p {
		margin: 0;
	}
	.meta {
		display: block;
		color: var(--muted);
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
	.row {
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
