<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		detailsFormOf,
		detailsLines,
		detailsToInput,
		paidFromChoices,
		parsePayoffDays,
		type DetailsForm
	} from '#lib/account.ts';
	import { formatBp, formatCents, parseDollars, parsePercent } from '#lib/money.ts';
	import {
		promotionEditOf,
		promotionSettingsText as promoSettings,
		promotionUpdateInput,
		type PromotionEdit
	} from '#lib/promoPlan.ts';
	import Button from './Button.svelte';
	import Card from './Card.svelte';
	import Field from './Field.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type Kind = components['schemas']['AccountKind'];
	type Details = components['schemas']['AccountDetails'];
	type Promotion = components['schemas']['Promotion'];
	type Account = components['schemas']['Account'];

	// What SimpleFIN never supplies for a card, loan or promotion account, and
	// a card's 0% promotions. Everyone who can see the account reads them;
	// only edit rights get Edit details, Add a promotion and Edit payoff. Paid from is the
	// checking or savings account the payments come out of in the look-ahead;
	// only the owner can clear one picked by someone whose account they cannot
	// see. onsaved runs after a change, so the page reloads what the details
	// decide.
	let {
		accountId,
		kind,
		details,
		promotions,
		editable,
		owner,
		today,
		onsaved,
		bare = false,
		startEditing = false,
		ondone
	}: {
		accountId: number;
		kind: Kind;
		details: Details | undefined;
		promotions: Promotion[];
		editable: boolean;
		owner: boolean;
		today: string;
		onsaved: () => Promise<void>;
		/** Without the card frame, inside a popup. */
		bare?: boolean;
		/** Opens with the form showing, for someone with edit rights. */
		startEditing?: boolean;
		/** Runs after a save or Cancel, in place of moving the focus to the heading. */
		ondone?: () => void;
	} = $props();

	let editing = $state(false);
	let form = $state<DetailsForm>(detailsFormOf('card'));
	let errors = $state<Record<string, string>>({});
	let busy = $state(false);
	let heading = $state<HTMLElement>();

	// The server's field names, as the form names them.
	const formFields: Record<string, keyof DetailsForm> = {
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
		lenderBackInterestCents: 'lender',
		originalCents: 'original',
		firstPaymentOn: 'firstPaymentOn',
		loanType: 'loanType',
		paidFromAccountId: 'paidFrom'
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

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const r = detailsToInput(kind, form);
		if ('errors' in r) {
			errors = r.errors;
			return;
		}
		errors = {};
		busy = true;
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
			await onsaved();
			await done();
		} catch (err) {
			const field = err instanceof ApiError ? formFields[err.problem.field ?? ''] : undefined;
			const text = problemText(err, 'The details could not be saved. Try again.');
			errors = field ? { [field]: text } : { top: text };
		} finally {
			busy = false;
		}
	}

	// A promotion inside a card.
	let adding = $state(false);
	const blankPromo = {
		name: '',
		purchaseOn: '',
		endOn: '',
		payment: '',
		postRate: '',
		owed: '',
		purchase: '',
		payoffDays: '',
		lender: ''
	};
	let promo = $state({ ...blankPromo });
	let promoErrors = $state<Record<string, string>>({});
	let promoBusy = $state(false);

	function startPromotion() {
		promo = { ...blankPromo, purchaseOn: today };
		promoErrors = {};
		adding = true;
	}

	async function addPromotion(e: SubmitEvent) {
		e.preventDefault();
		if (promoBusy) return;
		const errs: Record<string, string> = {};
		const name = promo.name.trim();
		if (!name) errs.name = 'Enter a name.';
		if (!promo.purchaseOn) errs.purchaseOn = 'Enter the purchase date.';
		if (!promo.endOn) errs.endOn = 'Enter the end date.';
		const payment = parseDollars(promo.payment);
		if ('error' in payment) errs.payment = payment.error;
		const rate = parsePercent(promo.postRate);
		if ('error' in rate) errs.postRate = rate.error;
		const owed = parseDollars(promo.owed);
		if ('error' in owed) errs.owed = owed.error;
		const purchase = parseDollars(promo.purchase);
		if ('error' in purchase) errs.purchase = purchase.error;
		// Blank payoff days pay it off by the end date; a blank lender's
		// figure lets myFi estimate the back-interest.
		const days = promo.payoffDays.trim() ? parsePayoffDays(promo.payoffDays) : null;
		if (days && 'error' in days) errs.payoffDays = days.error;
		const lender = promo.lender.trim() ? parseDollars(promo.lender) : null;
		if (lender && 'error' in lender) errs.lender = lender.error;
		promoErrors = errs;
		if (
			Object.keys(errs).length > 0 ||
			'error' in payment ||
			'error' in rate ||
			'error' in owed ||
			'error' in purchase ||
			(days && 'error' in days) ||
			(lender && 'error' in lender)
		)
			return;
		promoBusy = true;
		try {
			await call(
				api.POST('/accounts/{accountId}/promotions', {
					params: { path: { accountId } },
					body: {
						name,
						purchaseOn: promo.purchaseOn,
						endOn: promo.endOn,
						paymentCents: payment.cents,
						postPromoRateBp: rate.bp,
						balanceCents: owed.cents,
						purchaseCents: purchase.cents,
						...(days ? { payoffDays: days.days } : {}),
						...(lender ? { lenderBackInterestCents: lender.cents } : {})
					}
				})
			);
			adding = false;
			await onsaved();
		} catch (err) {
			const field = err instanceof ApiError ? promoFields[err.problem.field ?? ''] : undefined;
			const text = problemText(err, 'The promotion could not be added. Try again.');
			promoErrors = field ? { [field]: text } : { top: text };
		} finally {
			promoBusy = false;
		}
	}

	// The server's promotion field names, as the forms name them.
	const promoFields: Record<string, string> = {
		name: 'name',
		purchaseOn: 'purchaseOn',
		endOn: 'endOn',
		paymentCents: 'payment',
		postPromoRateBp: 'postRate',
		balanceCents: 'owed',
		purchaseCents: 'purchase',
		payoffDays: 'payoffDays',
		lenderBackInterestCents: 'lender'
	};

	// The payoff settings of one promotion inside the card.
	let editingPromo = $state<number | null>(null);
	let promoEdit = $state<PromotionEdit>({ purchase: '', payoffDays: '', lender: '' });
	let promoEditErrors = $state<Record<string, string>>({});
	let promoEditBusy = $state(false);

	function startPromoEdit(p: Promotion) {
		promoEdit = promotionEditOf(p);
		promoEditErrors = {};
		editingPromo = p.id;
	}

	async function savePromoEdit(e: SubmitEvent, promotionId: number) {
		e.preventDefault();
		if (promoEditBusy) return;
		const r = promotionUpdateInput(promoEdit);
		if ('errors' in r) {
			promoEditErrors = r.errors;
			return;
		}
		promoEditErrors = {};
		promoEditBusy = true;
		try {
			await call(
				api.PATCH('/accounts/{accountId}/promotions/{promotionId}', {
					params: { path: { accountId, promotionId } },
					body: r.update
				})
			);
			editingPromo = null;
			await onsaved();
		} catch (err) {
			const field = err instanceof ApiError ? promoFields[err.problem.field ?? ''] : undefined;
			const text = problemText(err, 'The payoff settings could not be saved. Try again.');
			promoEditErrors = field ? { [field]: text } : { top: text };
		} finally {
			promoEditBusy = false;
		}
	}
</script>

{#snippet text(label: string, key: keyof DetailsForm, type = 'text', mode = 'decimal')}
	<Field {label} error={errors[key]}>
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

<section aria-labelledby="details-title">
	{#if bare}{@render body()}{:else}<Card>{@render body()}</Card>{/if}
</section>

{#snippet body()}
	<h2 id="details-title" tabindex="-1" bind:this={heading}>Details</h2>
	{#if editing}
		<form onsubmit={save} novalidate>
			{#if kind === 'loan'}
				<!-- The type comes first: only a mortgage offers escrow. -->
				<Field label="Type" error={errors.loanType}>
					{#snippet input({ id, describedby, invalid })}
						<select
							{id}
							bind:value={form.loanType}
							aria-describedby={describedby}
							aria-invalid={invalid}
						>
							<option value="" disabled>Choose a type</option>
							<option value="mortgage">Mortgage</option>
							<option value="auto">Auto</option>
							<option value="student">Student</option>
							<option value="personal">Personal</option>
							<option value="other">Other</option>
						</select>
					{/snippet}
				</Field>
			{/if}
			{@render text('Due day', 'dueDay', 'text', 'numeric')}
			{#if kind === 'card' || kind === 'loan'}
				{@render text('Interest rate', 'rate')}
			{/if}
			{#if kind === 'card'}
				<Field label="Minimum set as">
					{#snippet input({ id })}
						<select {id} bind:value={form.minForm}>
							<option value="amount">A fixed amount</option>
							<option value="percent">A percentage of the balance</option>
						</select>
					{/snippet}
				</Field>
				{#if form.minForm === 'amount'}
					{@render text('Minimum payment', 'minAmount')}
				{:else}
					{@render text('Minimum percentage', 'minPercent')}
					{@render text('Never less than', 'minFloor')}
				{/if}
			{:else}
				{@render text('Payment', 'payment')}
			{/if}
			{#if kind === 'loan'}
				<Field label="Loan ends by">
					{#snippet input({ id })}
						<select {id} bind:value={form.endForm}>
							<option value="term">A term in months</option>
							<option value="payoff">A payoff date</option>
						</select>
					{/snippet}
				</Field>
				{#if form.endForm === 'term'}
					{@render text('Term in months', 'term', 'text', 'numeric')}
				{:else}
					{@render text('Payoff date', 'payoffOn', 'date')}
				{/if}
				{@render text('Original amount', 'original')}
				{@render text('First payment date', 'firstPaymentOn', 'date')}
			{/if}
			{#if kind === 'promotion'}
				{@render text('Promotion end date', 'promoEndOn', 'date')}
				{@render text('Rate after the promotion', 'postRate')}
				{@render text('Purchase date', 'purchaseOn', 'date')}
				{@render text('Purchase amount', 'purchase')}
				{@render text('Pay off this many days before the end', 'payoffDays', 'text', 'numeric')}
				{@render text("Lender's back-interest figure", 'lender')}
			{/if}
			<Field label="Paid from" error={errors.paidFrom}>
				{#snippet input({ id, describedby, invalid })}
					<select
						{id}
						bind:value={form.paidFrom}
						aria-describedby={describedby}
						aria-invalid={invalid}
					>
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
			{#if errors.top}<p class="error" role="alert">{errors.top}</p>{/if}
			<div class="buttons">
				<Button variant="secondary" disabled={busy} onclick={done}>Cancel</Button>
				<Button type="submit" needsConnection disabled={busy}>
					{busy ? 'Saving' : 'Save details'}
				</Button>
			</div>
		</form>
	{:else}
		{#if details}
			{#each detailsLines(kind, details, nameOf) as line (line)}<p>{line}</p>{/each}
		{:else}
			<p class="muted">No details yet. Amounts due and predictions need them.</p>
		{/if}
		{#if editable}
			<div class="buttons">
				<Button variant="secondary" onclick={edit}>Edit details</Button>
			</div>
		{/if}
	{/if}

	{#if kind === 'card'}
		<h3>Promotions inside this card</h3>
		{#if promotions.length === 0}
			<p class="muted">None.</p>
		{:else}
			<ul>
				{#each promotions as p (p.id)}
					<li>
						<span class="name">
							{p.name}
							<span class="meta">
								Bought {formatDate(p.purchaseOn)}, ends {formatDate(p.endOn)}, then {formatBp(
									p.postPromoRateBp
								)}
							</span>
						</span>
						<span class="amount">
							Owes {formatCents(Math.max(0, -p.balanceCents))}
							<span class="meta">
								Confirmed {formatDate(p.balanceOn)}, pays {formatCents(p.paymentCents)}
							</span>
						</span>
						<span class="meta full">{promoSettings(p)}</span>
						{#if editable}
							{#if editingPromo === p.id}
								<form class="full" onsubmit={(e) => savePromoEdit(e, p.id)} novalidate>
									{#snippet editField(label: string, key: keyof PromotionEdit, mode = 'decimal')}
										<Field {label} error={promoEditErrors[key]}>
											{#snippet input({ id, describedby, invalid })}
												<input
													{id}
													type="text"
													inputmode={mode as 'decimal' | 'numeric'}
													bind:value={promoEdit[key]}
													aria-describedby={describedby}
													aria-invalid={invalid}
												/>
											{/snippet}
										</Field>
									{/snippet}
									{@render editField('Purchase amount', 'purchase')}
									{@render editField(
										'Pay off this many days before the end',
										'payoffDays',
										'numeric'
									)}
									{@render editField("Lender's back-interest figure", 'lender')}
									{#if promoEditErrors.top}
										<p class="error" role="alert">{promoEditErrors.top}</p>
									{/if}
									<div class="buttons">
										<Button
											variant="secondary"
											disabled={promoEditBusy}
											onclick={() => (editingPromo = null)}
										>
											Cancel
										</Button>
										<Button type="submit" needsConnection disabled={promoEditBusy}>
											{promoEditBusy ? 'Saving' : 'Save payoff'}
										</Button>
									</div>
								</form>
							{:else}
								<div class="buttons full">
									<Button variant="secondary" onclick={() => startPromoEdit(p)}>
										Edit payoff for {p.name}
									</Button>
								</div>
							{/if}
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
		{#if editable}
			{#if adding}
				<form onsubmit={addPromotion} novalidate>
					{#snippet promoField(
						label: string,
						key: keyof typeof promo,
						type = 'text',
						mode?: 'decimal' | 'numeric'
					)}
						<Field {label} error={promoErrors[key]}>
							{#snippet input({ id, describedby, invalid })}
								<input
									{id}
									{type}
									inputmode={mode}
									bind:value={promo[key]}
									aria-describedby={describedby}
									aria-invalid={invalid}
								/>
							{/snippet}
						</Field>
					{/snippet}
					{@render promoField('Promotion name', 'name')}
					{@render promoField('Purchase date', 'purchaseOn', 'date')}
					{@render promoField('End date', 'endOn', 'date')}
					{@render promoField('Payment each due date', 'payment', 'text', 'decimal')}
					{@render promoField('Rate after it ends', 'postRate', 'text', 'decimal')}
					{@render promoField('Still owed today', 'owed', 'text', 'decimal')}
					{@render promoField('Purchase amount', 'purchase', 'text', 'decimal')}
					{@render promoField(
						'Pay off this many days before the end',
						'payoffDays',
						'text',
						'numeric'
					)}
					{@render promoField("Lender's back-interest figure", 'lender', 'text', 'decimal')}
					{#if promoErrors.top}<p class="error" role="alert">{promoErrors.top}</p>{/if}
					<div class="buttons">
						<Button variant="secondary" disabled={promoBusy} onclick={() => (adding = false)}>
							Cancel
						</Button>
						<Button type="submit" needsConnection disabled={promoBusy}>
							{promoBusy ? 'Adding' : 'Add promotion'}
						</Button>
					</div>
				</form>
			{:else}
				<div class="buttons">
					<Button variant="secondary" onclick={startPromotion}>Add a promotion</Button>
				</div>
			{/if}
		{/if}
	{/if}
{/snippet}

<style>
	p {
		margin: 0;
	}
	h2 {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
	}
	h3 {
		margin: var(--space-3) 0 var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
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
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-3);
		padding: var(--space-2) 0;
	}
	li + li {
		border-top: 1px solid var(--border);
	}
	.name {
		font-weight: 600;
	}
	.amount {
		text-align: right;
	}
	.full {
		flex-basis: 100%;
	}
	.check {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-sm);
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
