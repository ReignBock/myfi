<script lang="ts">
	import { untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { promotionEditOf, promotionUpdateInput, type PromotionEdit } from '#lib/promoPlan.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';

	type Promotion = components['schemas']['Promotion'];

	// The payoff settings of one promotion inside a card: its purchase
	// amount, how many days before the end to pay it off, and the lender's
	// back-interest figure. onsaved reloads what they decide; oncancel closes
	// the form.
	let {
		accountId,
		promotion,
		onsaved,
		oncancel
	}: {
		accountId: number;
		promotion: Promotion;
		onsaved: () => Promise<void>;
		oncancel: () => void;
	} = $props();

	let form = $state<PromotionEdit>(untrack(() => promotionEditOf(promotion)));
	let errors = $state<Record<string, string>>({});
	let busy = $state(false);

	const fields: Record<string, keyof PromotionEdit> = {
		purchaseCents: 'purchase',
		payoffDays: 'payoffDays',
		lenderBackInterestCents: 'lender'
	};

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const r = promotionUpdateInput(form);
		if ('errors' in r) {
			errors = r.errors;
			return;
		}
		errors = {};
		busy = true;
		try {
			await call(
				api.PATCH('/accounts/{accountId}/promotions/{promotionId}', {
					params: { path: { accountId, promotionId: promotion.id } },
					body: r.update
				})
			);
			await onsaved();
		} catch (err) {
			const field = err instanceof ApiError ? fields[err.problem.field ?? ''] : undefined;
			const text = problemText(err, 'The payoff settings could not be saved. Try again.');
			errors = field ? { [field]: text } : { top: text };
		} finally {
			busy = false;
		}
	}
</script>

{#snippet text(
	label: string,
	key: keyof PromotionEdit,
	mode: 'decimal' | 'numeric' = 'decimal',
	unit?: '$' | '%'
)}
	<Field {label} inline {unit} error={errors[key]}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				inputmode={mode}
				bind:value={form[key]}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>
{/snippet}

<form onsubmit={save} novalidate aria-label="Payoff settings: {promotion.name}">
	{@render text('Purchase amount', 'purchase', 'decimal', '$')}
	{@render text('Pay off this many days before the end', 'payoffDays', 'numeric')}
	{@render text("Lender's back-interest figure", 'lender', 'decimal', '$')}
	{#if errors.top}<p class="error" role="alert">{errors.top}</p>{/if}
	<div class="buttons">
		<Button variant="secondary" disabled={busy} onclick={oncancel}>Cancel</Button>
		<Button type="submit" needsConnection disabled={busy}>
			{busy ? 'Saving' : 'Save payoff'}
		</Button>
	</div>
</form>

<style>
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		padding-top: var(--space-2);
	}
	.buttons {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-2);
	}
	.error {
		margin: 0;
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
