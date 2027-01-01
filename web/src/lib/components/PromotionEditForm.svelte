<script lang="ts">
	import { untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { promotionEditOf, promotionUpdateInput, type PromotionEdit } from '#lib/promoPlan.ts';
	import { moneyUnit } from '#lib/money.ts';
	import { lateAnswers } from '#lib/late.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';

	type Promotion = components['schemas']['Promotion'];

	// One promotion inside a card: its name, its purchase amount and how
	// many days before the end to pay it off. myFi estimates
	// the back-interest. onsaved reloads what they decide; oncancel closes
	// the form.
	let {
		accountId,
		currency,
		promotion,
		onsaved,
		oncancel
	}: {
		accountId: number;
		/** The account's currency, such as USD. */
		currency: string;
		promotion: Promotion;
		onsaved: () => Promise<void>;
		oncancel: () => void;
	} = $props();

	let form = $state<PromotionEdit>(untrack(() => promotionEditOf(promotion)));
	let errors = $state<Record<string, string>>({});
	const late = lateAnswers(() => promotion.name);
	const unsaved = 'The promotion could not be saved. Try again.';
	let busy = $state(false);

	const fields: Record<string, keyof PromotionEdit> = {
		name: 'name',
		purchaseCents: 'purchase',
		payoffDays: 'payoffDays'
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
			if (late.lost(err, unsaved)) return;
			const field = err instanceof ApiError ? fields[err.problem.field ?? ''] : undefined;
			const text = problemText(err, unsaved);
			errors = field ? { [field]: text } : { top: text };
		} finally {
			busy = false;
		}
	}
</script>

{#snippet text(
	label: string,
	key: keyof PromotionEdit,
	mode: 'decimal' | 'numeric' | 'text' = 'decimal',
	unit?: string
)}
	<Field {label} inline {unit} error={errors[key]}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				inputmode={mode}
				maxlength={key === 'name' ? 60 : undefined}
				bind:value={form[key]}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>
{/snippet}

<form onsubmit={save} novalidate aria-label="Edit promotion: {promotion.name}">
	{@render text('Name', 'name', 'text')}
	{@render text('Purchase amount', 'purchase', 'decimal', moneyUnit(currency))}
	{@render text('Pay off before it ends', 'payoffDays', 'numeric', 'days')}
	{#if errors.top}<p class="error" role="alert">{errors.top}</p>{/if}
	<div class="buttons">
		<Button variant="secondary" disabled={busy} onclick={oncancel}>Cancel</Button>
		<Button type="submit" needsConnection disabled={busy}>
			{busy ? 'Saving' : 'Save promotion'}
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
