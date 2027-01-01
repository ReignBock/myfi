<script lang="ts">
	import { untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		billForm,
		billOfTransaction,
		billProblem,
		dateWindow,
		maxName,
		mergeBillForm,
		mergeSums,
		payingAccounts,
		toBillInput,
		validateBill,
		type BillDetail,
		type BillFields,
		type BillFormState,
		type BillSummary,
		type Sums
	} from '#lib/bills.ts';
	import { moneyUnit } from '#lib/money.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { focusProblem } from '#lib/formProblems.ts';
	import { paidFromHelp } from '#lib/help.ts';
	import type { Me } from '#lib/session.ts';
	import BillSplitForm from './BillSplitForm.svelte';
	import Button from './Button.svelte';
	import Field from './Field.svelte';

	// The one form that adds a bill or changes one. A new bill can say that it is
	// already paid, and be split with a group at once. The split of a bill that
	// exists has a form of its own.
	let {
		bill,
		me,
		accounts,
		groups,
		startSplit = false,
		firstGroup = null,
		transaction,
		onsaved,
		onstale,
		onlost,
		ondone,
		oncancel
	}: {
		/** The bill to change. Without one the form adds a bill. */
		bill?: BillDetail;
		me: Me;
		accounts: components['schemas']['Account'][];
		groups: { id: number; name: string }[];
		/** A new bill opens with Split on. */
		startSplit?: boolean;
		firstGroup?: number | null;
		/** A new bill's first payment. It sets the actual amount, and the form starts on it. */
		transaction?: components['schemas']['Transaction'];
		/** saved is undefined when the change took the person's sight of the bill. */
		onsaved: (saved: BillSummary | undefined, form: BillFormState) => Promise<void> | void;
		/**
		 * The bill was changed or deleted elsewhere: runs before the form goes on with what it
		 * is now.
		 */
		onstale?: () => Promise<unknown>;
		/**
		 * Runs when the save failed. True says that the form no longer shows and the
		 * screen has said so. Without it the page's notice says so.
		 */
		onlost?: (err: unknown, fallback: string) => Promise<boolean> | boolean;
		/** Closes the form after onsaved, while it still shows. */
		ondone?: () => void;
		oncancel?: () => void;
	} = $props();

	const uid = $props.id();

	// An answer can come after the form is gone. It goes to the callbacks of the
	// screen the form was opened on, not to those of the one that shows by then.
	const late = lateAnswers(() => bill?.name ?? transaction?.description ?? 'Add bill');
	const told = untrack(() => ({
		saved: onsaved,
		stale: onstale,
		lost: onlost ?? ((err: unknown, fallback: string) => late.lost(err, fallback))
	}));

	// The bill the form shows: a newer one after someone else changed it.
	let base = $state.raw(untrack(() => bill));
	// Someone with no accounts is here to share a bill, once they have a group.
	const start = untrack(() =>
		transaction
			? billOfTransaction(transaction, me.today)
			: billForm(bill ?? null, me.today, startSplit || (accounts.length === 0 && groups.length > 0))
	);
	// The fields of a form, and its amounts in the currency they are in.
	function parts(f: BillFormState, currency = 'USD'): { fields: BillFields; sums: Sums } {
		const { amount, actual, ...fields } = f;
		return { fields, sums: { [currency]: { amount, actual } } };
	}
	const first = untrack(() => {
		const paidFrom = accounts.find((a) => a.id === transaction?.accountId);
		return parts(start, bill?.currency ?? paidFrom?.currency);
	});
	let shown = $state.raw(first);
	let form = $state<BillFields>({ ...first.fields });
	let sums = $state.raw<Sums>(first.sums);
	let errors = $state<Record<string, string>>({});
	let saving = $state(false);
	let formEl = $state<HTMLFormElement>();

	const range = $derived(dateWindow(me.today));
	const meId = $derived(me.person?.id);

	// While a group splits the bill, only its payer picks the account, from the
	// checking and savings accounts a split can be paid from.
	const shared = $derived(base ? !!base.split : form.splitOn);
	const picks = $derived(
		accounts.length > 0 &&
			(base ? base.can.pickPaidFrom : !form.splitOn || !form.split || form.split.payerId === meId)
	);
	const choices = $derived(payingAccounts(accounts, shared, base?.paidFromAccountId ?? null));
	const picked = $derived(
		choices.some((a) => a.id === form.paidFromAccountId) ? form.paidFromAccountId : null
	);

	// The account that pays sets the currency, except of a bill that a group splits.
	// Without an account a bill stays in the one it has.
	const currency = $derived(
		(picks && !base?.split && choices.find((a) => a.id === picked)?.currency) ||
			(base?.currency ?? 'USD')
	);
	const sum = $derived(sums[currency] ?? { amount: '', actual: '' });

	// Groups count in US dollars.
	const foreign = $derived(currency !== 'USD');

	// What was paid follows the amount until the person types another.
	function typeAmount(amount: string) {
		type({ amount, actual: sum.actual === sum.amount ? amount : sum.actual });
	}

	function type(typed: Partial<Sums[string]>) {
		sums = { ...sums, [currency]: { ...sum, ...typed } };
	}

	// Already paid starts from the amount again, in every currency that has one.
	function followAmounts() {
		sums = Object.fromEntries(
			Object.entries(sums).map(([c, { amount }]) => [c, { amount, actual: amount }])
		);
	}

	async function showErrors() {
		const text = await focusProblem(formEl, errors);
		if (text === undefined || errors.top) return;
		errors = { ...errors, top: text };
		await focusProblem(formEl, errors);
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		const filled = { ...form, ...sum };
		errors = validateBill(filled);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		saving = true;
		// An account the person cannot pick goes back as it was shown.
		const pick = picks ? picked : (base?.paidFromAccountId ?? null);
		const body = toBillInput({ ...filled, paidFromAccountId: pick });
		try {
			const saved = base
				? await call(api.PUT('/bills/{billId}', { params: { path: { billId: base.id } }, body }))
				: transaction
					? await call(
							api.POST('/transactions/{transactionId}/bill', {
								params: { path: { transactionId: transaction.id } },
								body
							})
						)
					: await call(api.POST('/bills', { body }));
			await told.saved(saved, filled);
			if (late.shown()) ondone?.();
		} catch (err) {
			if (await told.lost(err, unsaved)) return;
			await fail(err);
			void showErrors();
		} finally {
			saving = false;
		}
	}

	const unsaved = 'The bill could not be saved. Try again.';

	async function fail(err: unknown) {
		if (err instanceof ApiError && err.status === 422) {
			errors = billProblem(err.problem);
			return;
		}
		errors = { top: problemText(err, unsaved) };
		if (!base || !(err instanceof ApiError)) return;
		if (err.status === 409) await takeNew(base);
		else if (err.status === 404) await told.stale?.();
	}

	// Someone else changed the bill: the form takes the new values and keeps what
	// was typed. A refusal for another reason leaves it alone.
	async function takeNew(old: BillDetail) {
		try {
			const fresh = await call(
				api.GET('/bills/{billId}', { params: { path: { billId: old.id } } })
			);
			if (fresh.revision === old.revision) return;
			const next = parts(billForm(fresh, me.today), fresh.currency);
			form = mergeBillForm(form, shown.fields, next.fields);
			sums = mergeSums(sums, shown.sums, next.sums);
			shown = next;
			base = fresh;
			await told.stale?.();
		} catch {
			// The message above still says what happened.
		}
	}

	function focusFirst(el: HTMLElement) {
		el.focus();
	}
</script>

<form novalidate onsubmit={save} aria-busy={saving} bind:this={formEl}>
	{#if errors.top}<p class="top" role="alert" data-problem tabindex="-1">{errors.top}</p>{/if}

	<Field label="Name" error={errors.name}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				autocomplete="off"
				maxlength={maxName}
				bind:value={form.name}
				aria-describedby={describedby}
				aria-invalid={invalid}
				{@attach focusFirst}
			/>
		{/snippet}
	</Field>

	<Field label="Amount" unit={moneyUnit(currency)} error={errors.amount}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				inputmode="decimal"
				autocomplete="off"
				bind:value={() => sum.amount, typeAmount}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>

	<div class="pair">
		<Field label="Due date" error={errors.date}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="date"
					min={range.first}
					max={range.last}
					bind:value={form.date}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		<Field label="Repeat" error={errors.repeat}>
			{#snippet input({ id, describedby, invalid })}
				<select {id} bind:value={form.repeat} aria-describedby={describedby} aria-invalid={invalid}>
					<option value="never">Never</option>
					<option value="monthly">Monthly</option>
					<option value="yearly">Yearly</option>
				</select>
			{/snippet}
		</Field>
	</div>

	{#if picks}
		<Field label="Paid from" help={paidFromHelp} error={errors.paidFromAccountId}>
			{#snippet input({ id, describedby, invalid })}
				<select
					{id}
					bind:value={() => picked, (v) => (form.paidFromAccountId = v)}
					aria-describedby={describedby}
					aria-invalid={invalid}
				>
					<option value={null}>
						{base?.ownerName ? `${base.ownerName}'s` : 'Your'} default paying account
					</option>
					{#each choices as a (a.id)}
						<option value={a.id}>{a.shownName}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
	{/if}

	{#if !base && !transaction}
		<label class="switch">
			<input type="checkbox" bind:checked={form.paid} onchange={followAmounts} />
			Already paid
		</label>
		{#if form.paid}
			<Field label="Actual amount" unit={moneyUnit(currency)} error={errors.actual}>
				{#snippet input({ id, describedby, invalid })}
					<input
						{id}
						type="text"
						inputmode="decimal"
						autocomplete="off"
						bind:value={() => sum.actual, (actual) => type({ actual })}
						aria-describedby={describedby}
						aria-invalid={invalid}
					/>
				{/snippet}
			</Field>
		{/if}
	{/if}

	{#if !base}
		<div>
			<label class="switch">
				<input
					type="checkbox"
					bind:checked={form.splitOn}
					disabled={foreign}
					aria-describedby={foreign ? `${uid}-foreign` : undefined}
				/>
				Split with {groups.length === 1 ? groups[0]!.name : 'a group'}
			</label>
			{#if foreign}<p class="why" id="{uid}-foreign">
					Only a bill in US dollars can be split.
				</p>{/if}
		</div>
		{#if form.splitOn}
			<BillSplitForm
				bind:split={form.split}
				{groups}
				{meId}
				{firstGroup}
				{errors}
				optional
				disabled={saving}
			/>
		{/if}
	{/if}

	<div class="actions">
		{#if oncancel}
			<Button variant="secondary" disabled={saving} onclick={oncancel}>Cancel</Button>
		{/if}
		<Button type="submit" needsConnection disabled={saving}>{saving ? 'Saving' : 'Save'}</Button>
	</div>
</form>

<style>
	form {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-3);
	}
	.top {
		margin: 0;
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--attention);
	}
	.pair {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: var(--space-3);
	}
	/* A narrow phone has no room for a whole date beside a list. */
	@media (max-width: 389px) {
		.pair {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	.switch {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 44px;
		cursor: pointer;
	}
	.switch input {
		width: 20px;
		height: 20px;
		margin: 0;
		accent-color: var(--accent);
	}
	.switch:has(input:disabled) {
		color: var(--muted);
		cursor: default;
	}
	.why {
		margin: 0;
		color: var(--muted);
		font-size: var(--text-sm);
	}
	/* On phones Save stays in reach: it sticks to the bottom, above the tab bar and its raised Add. */
	.actions {
		position: sticky;
		bottom: calc(64px + env(safe-area-inset-bottom));
		display: flex;
		justify-content: flex-end;
		gap: var(--space-2);
		padding: var(--space-2) 0 var(--space-4);
		background: var(--bg);
	}
	/* In a popup there is no tab bar to clear. */
	:global(dialog) .actions {
		bottom: 0;
		padding-bottom: var(--space-2);
		background: var(--surface);
	}
	.actions :global(button[type='submit']) {
		flex: 1;
	}
	@media (min-width: 768px) {
		.actions,
		:global(dialog) .actions {
			position: static;
			padding-bottom: var(--space-2);
			background: none;
		}
		.actions :global(button[type='submit']) {
			flex: 0 0 auto;
			min-width: 120px;
		}
	}
</style>
