<script lang="ts">
	import { untrack } from 'svelte';
	import { api, ApiError, call, lateProblem, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { promotionEditOf, promotionUpdateInput, type PromotionEdit } from '#lib/promoPlan.ts';
	import { moneyUnit } from '#lib/money.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { showProblems } from '#lib/formProblems.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import PayoffAccountField from './PayoffAccountField.svelte';

	type Promotion = components['schemas']['Promotion'];
	type PayoffAccount = components['schemas']['PayoffAccount'];

	// One promotion inside a card: its name, its purchase amount, how many
	// days before the end to pay it off, and the savings account that pays it
	// off. myFi estimates the back-interest. onsaved reloads what they decide;
	// ondone closes the form.
	let {
		accountId,
		currency,
		promotion,
		payoffAccount,
		onsaved,
		ondone
	}: {
		accountId: number;
		/** The account's currency, such as USD. */
		currency: string;
		promotion: Promotion;
		/** The payoff account now, when the person sees one. */
		payoffAccount?: PayoffAccount;
		onsaved: () => Promise<void>;
		ondone: () => void;
	} = $props();

	let form = $state<PromotionEdit>(untrack(() => promotionEditOf(promotion)));
	let payoffFrom = $state(untrack(() => String(payoffAccount?.accountId ?? '')));
	let errors = $state<Record<string, string>>({});
	let formEl = $state<HTMLFormElement>();
	const late = lateAnswers(() => promotion.name);
	const unsaved = 'The promotion could not be saved. Try again.';
	let busy = $state(false);

	const showErrors = () => showProblems(formEl, errors, (p) => (errors = p));

	const fields: Record<string, string> = {
		name: 'name',
		purchaseCents: 'purchase',
		payoffDays: 'payoffDays',
		payoffAccountId: 'payoffAccount'
	};

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const r = promotionUpdateInput(form);
		if ('errors' in r) {
			errors = r.errors;
			void showErrors();
			return;
		}
		errors = {};
		busy = true;
		let changed = false;
		try {
			await call(
				api.PATCH('/accounts/{accountId}/promotions/{promotionId}', {
					params: { path: { accountId, promotionId: promotion.id } },
					body: r.update
				})
			);
			changed = true;
			if (payoffFrom !== String(payoffAccount?.accountId ?? '')) {
				await call(
					api.PUT('/accounts/{accountId}/payoff-account', {
						params: { path: { accountId } },
						body: { promotionId: promotion.id, payoffAccountId: Number(payoffFrom) }
					})
				);
			}
			await onsaved();
			if (late.shown()) ondone();
		} catch (err) {
			// The promotion is saved even when its payoff account is refused.
			if (changed) await onsaved();
			const failed = changed ? 'The payoff account could not be saved. Try again.' : unsaved;
			if (late.lost(err, failed)) return;
			const field = err instanceof ApiError ? fields[err.problem.field ?? ''] : undefined;
			errors = field
				? { [field]: problemText(err, failed) }
				: { top: changed ? lateProblem(err, failed) : problemText(err, failed) };
			void showErrors();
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

<form onsubmit={save} novalidate bind:this={formEl} aria-label="Edit promotion: {promotion.name}">
	{@render text('Name', 'name', 'text')}
	{@render text('Purchase amount', 'purchase', 'decimal', moneyUnit(currency))}
	{@render text('Pay off before it ends', 'payoffDays', 'numeric', 'days')}
	{#if currency === 'USD'}
		<PayoffAccountField
			bind:value={payoffFrom}
			current={payoffAccount}
			inline
			error={errors.payoffAccount}
		/>
	{/if}
	{#if errors.top}<p class="error" role="alert" data-problem tabindex="-1">
			{errors.top}
		</p>{/if}
	<div class="buttons">
		<Button variant="secondary" disabled={busy} onclick={ondone}>Cancel</Button>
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
