<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { dateWindow } from '#lib/billForm.ts';
	import {
		billForm,
		billProblem,
		maxName,
		mergeBillForm,
		payingAccounts,
		toBillInput,
		validateBill,
		type BillDetail,
		type BillFormState,
		type BillSummary
	} from '#lib/bills.ts';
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
		onsaved,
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
		/** saved is undefined when the change took the person's sight of the bill. */
		onsaved: (saved: BillSummary | undefined, form: BillFormState) => Promise<void> | void;
		oncancel?: () => void;
	} = $props();

	// The bill the form shows: a newer one after someone else changed it.
	let base = $state.raw(untrack(() => bill));
	const start = untrack(() => billForm(bill ?? null, me.today, accounts.length > 0 && !startSplit));
	let shown = $state.raw<BillFormState>(start);
	let form = $state<BillFormState>({ ...start });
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

	// What was paid follows the amount until the person types another.
	function typeAmount(value: string) {
		if (form.actual === form.amount) form.actual = value;
		form.amount = value;
	}

	async function showErrors() {
		await tick();
		formEl?.querySelector<HTMLElement>('[aria-invalid="true"], .top')?.focus();
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		errors = validateBill(form);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		saving = true;
		// An account the person cannot pick goes back as it was shown.
		const pick = picks ? picked : (base?.paidFromAccountId ?? null);
		const body = toBillInput({ ...form, paidFromAccountId: pick });
		try {
			const saved = base
				? await call(api.PUT('/bills/{billId}', { params: { path: { billId: base.id } }, body }))
				: await call(api.POST('/bills', { body }));
			await onsaved(saved, form);
		} catch (err) {
			await fail(err);
			void showErrors();
		} finally {
			saving = false;
		}
	}

	async function fail(err: unknown) {
		if (err instanceof ApiError && err.status === 422) {
			errors = billProblem(err.problem);
			return;
		}
		errors = { top: problemText(err, 'The bill could not be saved. Try again.') };
		if (base && err instanceof ApiError && err.status === 409) await takeNew(base);
	}

	// Someone else changed the bill: the form takes the new values and keeps what
	// was typed. A refusal for another reason leaves it alone.
	async function takeNew(old: BillDetail) {
		try {
			const fresh = await call(
				api.GET('/bills/{billId}', { params: { path: { billId: old.id } } })
			);
			if (fresh.revision === old.revision) return;
			const next = billForm(fresh, me.today, accounts.length > 0);
			form = mergeBillForm(form, shown, next);
			shown = next;
			base = fresh;
		} catch {
			// The message above still says what happened.
		}
	}

	function focusFirst(el: HTMLElement) {
		el.focus();
	}
</script>

<form novalidate onsubmit={save} aria-busy={saving} bind:this={formEl}>
	{#if errors.top}<p class="top" role="alert" tabindex="-1">{errors.top}</p>{/if}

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

	<Field label="Amount" unit="$" error={errors.amount}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				inputmode="decimal"
				autocomplete="off"
				bind:value={() => form.amount, typeAmount}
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
		<Field label="Paid from" error={errors.paidFromAccountId}>
			{#snippet input({ id, describedby, invalid })}
				<select
					{id}
					bind:value={() => picked, (v) => (form.paidFromAccountId = v)}
					aria-describedby={describedby}
					aria-invalid={invalid}
				>
					<option value={null}>Your default paying account</option>
					{#each choices as a (a.id)}
						<option value={a.id}>{a.shownName}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
	{/if}

	{#if !base}
		<label class="switch">
			<input
				type="checkbox"
				bind:checked={form.paid}
				onchange={() => (form.actual = form.paid ? form.amount : '')}
			/>
			Already paid
		</label>
		{#if form.paid}
			<Field label="Actual amount" unit="$" error={errors.actual}>
				{#snippet input({ id, describedby, invalid })}
					<input
						{id}
						type="text"
						inputmode="decimal"
						autocomplete="off"
						bind:value={form.actual}
						aria-describedby={describedby}
						aria-invalid={invalid}
					/>
				{/snippet}
			</Field>
		{/if}

		<label class="switch">
			<input type="checkbox" bind:checked={form.splitOn} />
			Split with {groups.length === 1 ? groups[0]!.name : 'a group'}
		</label>
		{#if form.splitOn}
			<BillSplitForm
				bind:split={form.split}
				{groups}
				{meId}
				{firstGroup}
				{errors}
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
