<script lang="ts">
	import { untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { moneyUnit } from '#lib/bills.ts';
	import { formatMoney } from '#lib/overview.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import {
		chargePromotionForm,
		promotionFromCharge,
		type ChargePromotionForm
	} from '#lib/promoPlan.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';

	type Transaction = components['schemas']['Transaction'];

	// Makes a 0% promotion from a charge on a card. The charge already holds
	// the purchase date and amount, so they show as values; the form asks
	// only what it does not hold. The name starts as the charge's
	// description, and what is still owed as its whole amount. onsaved runs
	// after the promotion is added, then ondone closes the form while it still
	// shows, as oncancel does.
	let {
		accountId,
		currency,
		charge,
		onsaved,
		ondone,
		oncancel
	}: {
		accountId: number;
		/** The account's currency, such as USD. */
		currency: string;
		charge: Transaction;
		onsaved: () => void;
		ondone: () => void;
		oncancel: () => void;
	} = $props();

	let form = $state<ChargePromotionForm>(untrack(() => chargePromotionForm(charge)));
	let errors = $state<Record<string, string>>({});
	let busy = $state(false);
	const late = lateAnswers(() => charge.description);
	const told = untrack(() => onsaved);
	const unsaved = 'The promotion could not be added. Try again.';

	const fields: Record<string, keyof ChargePromotionForm> = {
		name: 'name',
		endOn: 'endOn',
		paymentCents: 'payment',
		postPromoRateBp: 'postRate',
		balanceCents: 'owed',
		payoffDays: 'payoffDays'
	};

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const r = promotionFromCharge(charge, form);
		if ('errors' in r) {
			errors = r.errors;
			return;
		}
		errors = {};
		busy = true;
		try {
			await call(
				api.POST('/accounts/{accountId}/promotions', {
					params: { path: { accountId } },
					body: r.body
				})
			);
			told();
			if (late.shown()) ondone();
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
	key: keyof ChargePromotionForm,
	type = 'text',
	mode?: 'decimal' | 'numeric',
	unit?: string
)}
	<Field {label} inline {unit} error={errors[key]}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				{type}
				inputmode={mode}
				bind:value={form[key]}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>
{/snippet}

<section aria-labelledby="promo-charge-title">
	<h2 id="promo-charge-title" class="popup-title">Promotional purchase</h2>
	<h3>Purchase</h3>
	<dl>
		<div class="row">
			<dt>Charge</dt>
			<dd>{charge.description}</dd>
		</div>
		<div class="row">
			<dt>Bought</dt>
			<dd>{formatDate(charge.postedOn)}</dd>
		</div>
		<div class="row">
			<dt>Amount</dt>
			<dd>{formatMoney(-charge.amountCents, currency)}</dd>
		</div>
	</dl>
	<form onsubmit={save} novalidate>
		<h3>Promotion</h3>
		{@render text('Name', 'name')}
		{@render text('End date', 'endOn', 'date')}
		{@render text('Payment each due date', 'payment', 'text', 'decimal', moneyUnit(currency))}
		{@render text('Rate after it ends', 'postRate', 'text', 'decimal', '%')}
		{@render text('Still owed today', 'owed', 'text', 'decimal', moneyUnit(currency))}
		<h3>Payoff</h3>
		{@render text('Pay off before it ends', 'payoffDays', 'text', 'numeric', 'days')}
		{#if errors.top}<p class="error" role="alert">{errors.top}</p>{/if}
		<div class="buttons">
			<Button variant="secondary" disabled={busy} onclick={oncancel}>Cancel</Button>
			<Button type="submit" needsConnection disabled={busy}>
				{busy ? 'Saving' : 'Save promotion'}
			</Button>
		</div>
	</form>
</section>

<style>
	section {
		min-width: min(32rem, 100%);
	}
	h3 {
		margin: var(--space-3) 0 var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.04em;
	}
	dl {
		margin: 0;
	}
	.row {
		display: grid;
		grid-template-columns: 12rem minmax(0, 1fr);
		column-gap: var(--space-3);
		align-items: baseline;
		padding: var(--space-2) 0;
		border-top: 1px solid var(--border);
	}
	dt {
		color: var(--muted);
		font-size: var(--text-sm);
	}
	dd {
		margin: 0;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.buttons {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
	.error {
		margin: 0;
		color: var(--attention);
		font-size: var(--text-sm);
	}
	@media (max-width: 480px) {
		.row {
			grid-template-columns: minmax(0, 1fr) auto;
		}
	}
</style>
