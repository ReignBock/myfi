<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { api, ApiError, call, lateProblem, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		cardPayments,
		detailGroups,
		detailsFormOf,
		detailsToInput,
		loanTypeNames,
		paidFromChoices,
		type DetailsForm
	} from '#lib/account.ts';
	import { moneyUnit } from '#lib/money.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { showProblems } from '#lib/formProblems.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import PayoffAccountField from './PayoffAccountField.svelte';

	type Kind = components['schemas']['AccountKind'];
	type Details = components['schemas']['AccountDetails'];
	type Account = components['schemas']['Account'];
	type PayoffAccount = components['schemas']['PayoffAccount'];

	// What SimpleFIN never supplies for a card, loan or promotion account, as
	// groups of labels and values. Everyone who can see the account reads
	// them; only edit rights get Edit details, which turns each value into an
	// input in place. Paid from is the
	// checking or savings account the payments come out of in the look-ahead;
	// only the owner can clear one picked by someone whose account they cannot
	// see. A US dollar promotion also has its payoff account here, the savings
	// account that pays it off. onsaved runs after a change, so the page
	// reloads what the details decide.
	let {
		accountId,
		about,
		currency,
		kind,
		details,
		payoffAccount,
		editable,
		owner,
		onsaved,
		startEditing = false,
		ondone
	}: {
		accountId: number;
		/** The account's name, for what fails after the form is gone. */
		about: string;
		/** The account's currency, such as USD. */
		currency: string;
		kind: Kind;
		details: Details | undefined;
		/** A promotion's payoff account now, when the person sees one. */
		payoffAccount?: PayoffAccount;
		editable: boolean;
		owner: boolean;
		onsaved: () => Promise<void>;
		/** Opens with the form showing, for someone with edit rights. */
		startEditing?: boolean;
		/** Runs after a save or Cancel, in place of moving the focus to the heading. */
		ondone?: () => void;
	} = $props();

	let editing = $state(false);
	let form = $state<DetailsForm>(detailsFormOf('card'));
	let payoffFrom = $state('');
	let errors = $state<Record<string, string>>({});
	let formEl = $state<HTMLFormElement>();
	const late = lateAnswers(() => about);
	let busy = $state(false);
	let heading = $state<HTMLElement>();

	// The server's field names, as the form names them.
	const formFields: Record<string, string> = {
		dueDay: 'dueDay',
		rateBp: 'rate',
		minPaymentCents: 'minAmount',
		minPaymentBp: 'minPercent',
		minPaymentFloorCents: 'minFloor',
		paymentCents: 'payment',
		termMonths: 'term',
		payoffOn: 'payoffOn',
		promoEndOn: 'promoEndOn',
		postPromoRateBp: 'postRate',
		purchaseOn: 'purchaseOn',
		purchaseCents: 'purchase',
		payoffDays: 'payoffDays',
		originalCents: 'original',
		firstPaymentOn: 'firstPaymentOn',
		loanType: 'loanType',
		cardPayment: 'cardPayment',
		paidFromAccountId: 'paidFrom',
		payoffAccountId: 'payoffAccount'
	};

	// The person's accounts name the paying account and give its choices.
	// Until they load, or when they fail, the details show without it.
	let accounts = $state<Account[] | null>(null);
	let clearUnseen = $state(false);

	$effect(() => {
		untrack(() => void loadAccounts());
	});

	async function loadAccounts() {
		try {
			accounts = await call(api.GET('/accounts'));
		} catch {
			accounts = null;
		}
	}

	const nameOf = (id: number) => accounts?.find((a) => a.id === id)?.shownName;
	const groups = $derived(
		details ? detailGroups(kind, details, currency, nameOf, payoffAccount?.name) : []
	);

	// The choices, plus the saved account when it is not one of them, so an
	// unchanged form saves it unchanged.
	const paidFromOptions = $derived.by(() => {
		const list = paidFromChoices(accounts ?? []).filter((a) => a.id !== accountId);
		const saved = details?.paidFromAccountId;
		if (saved != null && !list.some((a) => a.id === saved)) {
			list.push(...(accounts ?? []).filter((a) => a.id === saved));
		}
		return list.map((a) => ({ id: a.id, name: a.shownName }));
	});

	function edit() {
		form = detailsFormOf(kind, details);
		payoffFrom = String(payoffAccount?.accountId ?? '');
		errors = {};
		clearUnseen = false;
		editing = true;
	}

	async function done() {
		editing = false;
		if (ondone) return ondone();
		await tick();
		heading?.focus();
	}

	if (untrack(() => startEditing && editable)) edit();

	const showErrors = () => showProblems(formEl, errors, (p) => (errors = p));
	const unsaved = 'The details could not be saved. Try again.';

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const r = detailsToInput(kind, form);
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
				api.PUT('/accounts/{accountId}/details', {
					params: { path: { accountId } },
					body:
						owner && clearUnseen && form.paidFrom === ''
							? { ...r.details, paidFromClear: true }
							: r.details
				})
			);
			changed = true;
			if (payoffFrom !== String(payoffAccount?.accountId ?? '')) {
				await call(
					api.PUT('/accounts/{accountId}/payoff-account', {
						params: { path: { accountId } },
						body: { payoffAccountId: Number(payoffFrom) }
					})
				);
			}
			await onsaved();
			if (late.shown()) await done();
		} catch (err) {
			// The details are saved even when the payoff account is refused.
			if (changed) await onsaved();
			const failed = changed ? 'The payoff account could not be saved. Try again.' : unsaved;
			if (late.lost(err, failed)) return;
			const field = err instanceof ApiError ? formFields[err.problem.field ?? ''] : undefined;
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
	key: keyof DetailsForm,
	type = 'text',
	mode = 'decimal',
	unit?: string
)}
	<Field {label} inline {unit} error={errors[key]}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				{type}
				inputmode={type === 'text' ? (mode as 'decimal' | 'numeric') : undefined}
				bind:value={form[key]}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>
{/snippet}

{#snippet choice(label: string, key: keyof DetailsForm, options: [string, string][])}
	<Field {label} inline error={errors[key]}>
		{#snippet input({ id, describedby, invalid })}
			<select {id} bind:value={form[key]} aria-describedby={describedby} aria-invalid={invalid}>
				{#each options as [value, name] (value)}
					<option {value} disabled={value === '' && key === 'loanType'}>{name}</option>
				{/each}
			</select>
		{/snippet}
	</Field>
{/snippet}

{#snippet paidFrom()}
	<Field label="Paid from" inline error={errors.paidFrom}>
		{#snippet input({ id, describedby, invalid })}
			<select {id} bind:value={form.paidFrom} aria-describedby={describedby} aria-invalid={invalid}>
				<option value="">None</option>
				{#each paidFromOptions as a (a.id)}
					<option value={String(a.id)}>{a.name}</option>
				{/each}
			</select>
		{/snippet}
	</Field>
	{#if owner && form.paidFrom === ''}
		<label class="check">
			<input type="checkbox" bind:checked={clearUnseen} />
			Also clear a paying account that only someone you share with can see
		</label>
	{/if}
{/snippet}

<section aria-labelledby="details-title">
	<h2 id="details-title" class="popup-title" tabindex="-1" bind:this={heading}>Details</h2>
	{#if editing}
		<form onsubmit={save} novalidate bind:this={formEl}>
			<fieldset>
				<legend>Payment</legend>
				{@render text('Due day', 'dueDay', 'text', 'numeric')}
				{#if kind === 'card'}
					{@render choice('Minimum set as', 'minForm', [
						['amount', 'A fixed amount'],
						['percent', 'A percentage of the balance']
					])}
					{#if form.minForm === 'amount'}
						{@render text('Minimum payment', 'minAmount', 'text', 'decimal', moneyUnit(currency))}
					{:else}
						{@render text('Minimum percentage', 'minPercent', 'text', 'decimal', '%')}
						{@render text('Never less than', 'minFloor', 'text', 'decimal', moneyUnit(currency))}
					{/if}
					{@render choice('How you pay it', 'cardPayment', cardPayments)}
					{#if form.cardPayment === 'amount'}
						{@render text('Amount each month', 'payment', 'text', 'decimal', moneyUnit(currency))}
					{/if}
				{:else}
					{@render text('Payment', 'payment', 'text', 'decimal', moneyUnit(currency))}
				{/if}
				{@render paidFrom()}
			</fieldset>
			{#if kind !== 'promotion'}
				<fieldset>
					<legend>Interest</legend>
					{@render text('Interest rate', 'rate', 'text', 'decimal', '%')}
				</fieldset>
			{/if}
			{#if kind === 'loan'}
				<fieldset>
					<legend>Loan</legend>
					<!-- Only a mortgage offers escrow. -->
					{@render choice('Type', 'loanType', [
						['', 'Choose a type'],
						...Object.entries(loanTypeNames)
					])}
					{@render text('Original amount', 'original', 'text', 'decimal', moneyUnit(currency))}
					{@render text('First payment date', 'firstPaymentOn', 'date')}
					{@render choice('Loan ends by', 'endForm', [
						['term', 'A term in months'],
						['payoff', 'A payoff date']
					])}
					{#if form.endForm === 'term'}
						{@render text('Term', 'term', 'text', 'numeric', 'months')}
					{:else}
						{@render text('Payoff date', 'payoffOn', 'date')}
					{/if}
				</fieldset>
			{/if}
			{#if kind === 'promotion'}
				<fieldset>
					<legend>Promotion</legend>
					{@render text('Purchase date', 'purchaseOn', 'date')}
					{@render text('Purchase amount', 'purchase', 'text', 'decimal', moneyUnit(currency))}
					{@render text('Promotion end date', 'promoEndOn', 'date')}
					{@render text('Rate after the promotion', 'postRate', 'text', 'decimal', '%')}
				</fieldset>
				<fieldset>
					<legend>Payoff</legend>
					{@render text('Pay off before it ends', 'payoffDays', 'text', 'numeric', 'days')}
					{#if currency === 'USD'}
						<PayoffAccountField
							bind:value={payoffFrom}
							current={payoffAccount}
							inline
							error={errors.payoffAccount}
						/>
					{/if}
				</fieldset>
			{/if}
			{#if errors.top}<p class="error" role="alert" data-problem tabindex="-1">
					{errors.top}
				</p>{/if}
			<div class="buttons">
				<Button variant="secondary" disabled={busy} onclick={done}>Cancel</Button>
				<Button type="submit" needsConnection disabled={busy}>
					{busy ? 'Saving' : 'Save details'}
				</Button>
			</div>
		</form>
	{:else}
		{#if details}
			{#each groups as g (g.title)}
				<h3>{g.title}</h3>
				<dl>
					{#each g.rows as r (r.label)}
						<div class="row">
							<dt>{r.label}</dt>
							<dd class={{ unset: r.unset }}>{r.value}</dd>
						</div>
					{/each}
				</dl>
			{/each}
		{:else}
			<p class="muted">No details yet.</p>
		{/if}
		{#if editable}
			<div class="buttons">
				<Button variant="secondary" onclick={edit}>Edit details</Button>
			</div>
		{/if}
	{/if}
</section>

<style>
	section {
		min-width: min(28rem, 100%);
	}
	p {
		margin: 0;
	}
	h3,
	legend {
		margin: var(--space-3) 0 var(--space-1);
		padding: 0;
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.04em;
	}
	h3:first-of-type {
		margin-top: 0;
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
	dd.unset {
		color: var(--muted);
		font-weight: 400;
	}
	.muted {
		color: var(--muted);
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	fieldset {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin: 0;
		padding: 0;
		border: 0;
	}
	fieldset:first-of-type legend {
		margin-top: 0;
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--space-2);
		margin-top: var(--space-3);
	}
	.check {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		margin-left: calc(12rem + var(--space-3));
		font-size: var(--text-sm);
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
	@media (max-width: 480px) {
		.row {
			grid-template-columns: minmax(0, 1fr) auto;
		}
		dd {
			text-align: right;
		}
		.check {
			margin-left: 0;
		}
	}
</style>
