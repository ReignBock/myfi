<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { paidFromChoices } from '#lib/account.ts';
	import {
		dayLabel,
		fieldErrors,
		maxPayee,
		recurringForm,
		startMonths,
		toRecurringInput,
		validateRecurring,
		type RecurringForm
	} from '#lib/groupSettings.ts';
	import { formatCents } from '#lib/money.ts';
	import { monthLabel } from '#lib/months.ts';
	import Button from './Button.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Field from './Field.svelte';
	import RecurringPaidFrom from './RecurringPaidFrom.svelte';
	import Skeleton from './Skeleton.svelte';

	type BillType = components['schemas']['BillType'];
	type Person = components['schemas']['Person'];
	type RecurringBill = components['schemas']['RecurringBill'];
	type Account = components['schemas']['Account'];

	// The group's recurring bills. Add and edit in one form below the list;
	// stop after a confirm. Stopped ones are read-only and listed in a closed
	// disclosure. The payer of a running one picks the account they pay it
	// from. types is the page's bill type list, null while it loads.
	let {
		groupId,
		members,
		types,
		currentMonth,
		today,
		meId
	}: {
		groupId: number;
		members: Person[];
		types: BillType[] | null;
		currentMonth: string;
		today: string;
		meId: number | undefined;
	} = $props();

	const uid = $props.id();

	let list = $state<RecurringBill[] | null>(null);
	let failed = $state(false);
	// The form: null when closed; bill null adds one.
	let editing = $state<{ bill: RecurringBill | null } | null>(null);
	let form = $state<RecurringForm | null>(null);
	let errors = $state<Record<string, string>>({});
	let saving = $state(false);
	let formEl = $state<HTMLElement>();
	let opener: HTMLElement | null = null;

	let seq = 0;

	$effect(() => {
		const id = groupId;
		untrack(() => void load(id));
	});

	async function load(id: number) {
		const s = ++seq;
		failed = false;
		try {
			const bills = await call(
				api.GET('/groups/{groupId}/recurring-bills', { params: { path: { groupId: id } } })
			);
			if (s === seq) list = bills;
		} catch {
			if (s === seq) failed = true;
		}
	}

	// The accounts a payer can pick, loaded once the person pays a running
	// bill. Without them the pick shows only the default.
	let accounts = $state<Account[] | null>(null);
	let accountsAsked = false;

	$effect(() => {
		if (accountsAsked || !running.some((r) => r.payerId === meId)) return;
		accountsAsked = true;
		untrack(() => void loadAccounts());
	});

	async function loadAccounts() {
		try {
			accounts = await call(api.GET('/accounts'));
		} catch {
			accounts = [];
		}
	}

	const payFrom = $derived(paidFromChoices(accounts ?? []));

	const running = $derived((list ?? []).filter((r) => !r.stopped));
	const stopped = $derived((list ?? []).filter((r) => r.stopped));
	const activeTypes = $derived((types ?? []).filter((t) => !t.archived));

	// Active types, plus an edit's own type when it is archived: it may stay.
	const typeChoices = $derived.by(() => {
		const choices = activeTypes.map((t) => ({ id: t.id, label: t.name }));
		const own = types?.find((t) => t.id === editing?.bill?.billTypeId);
		if (own?.archived) choices.push({ id: own.id, label: `${own.name} (archived)` });
		return choices;
	});

	const months = $derived(startMonths(currentMonth, today, editing?.bill?.startMonth));

	function typeName(id: number): string {
		return types?.find((t) => t.id === id)?.name ?? 'Bill type';
	}

	function personName(id: number): string {
		return members.find((m) => m.id === id)?.name ?? 'Former member';
	}

	async function open(e: MouseEvent, r: RecurringBill | null) {
		opener = e.currentTarget as HTMLElement;
		editing = { bill: r };
		const payer = members.find((m) => m.id === meId) ?? members[0];
		form = recurringForm(r, {
			billTypeId: activeTypes[0]?.id ?? null,
			payerId: payer?.id ?? null,
			startMonth: currentMonth
		});
		errors = {};
		await tick();
		formEl?.querySelector<HTMLElement>('select, input')?.focus();
	}

	async function close() {
		editing = null;
		form = null;
		errors = {};
		await tick();
		if (opener?.isConnected) opener.focus();
	}

	async function showErrors() {
		await tick();
		formEl?.querySelector<HTMLElement>('[aria-invalid="true"], .top')?.focus();
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (saving || !editing || !form) return;
		errors = validateRecurring(form);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		saving = true;
		const body = toRecurringInput(form);
		const bill = editing.bill;
		try {
			if (bill == null) {
				await call(
					api.POST('/groups/{groupId}/recurring-bills', { params: { path: { groupId } }, body })
				);
			} else {
				await call(
					api.PUT('/groups/{groupId}/recurring-bills/{recurringBillId}', {
						params: { path: { groupId, recurringBillId: bill.id } },
						body
					})
				);
			}
			await load(groupId);
			await close();
		} catch (err) {
			if (err instanceof ApiError && err.status === 422) {
				errors = fieldErrors(err.problem);
			} else if (err instanceof ApiError && err.status === 409) {
				errors = { top: err.problem.detail ?? err.problem.title };
			} else {
				errors = { top: 'The recurring bill could not be saved. Try again.' };
			}
			void showErrors();
		} finally {
			saving = false;
		}
	}

	// Stop asks first, in a dialog.
	let stopDialog = $state<ConfirmDialog>();
	let target = $state<RecurringBill | null>(null);

	function askStop(e: MouseEvent, r: RecurringBill) {
		target = r;
		void stopDialog?.show(e.currentTarget as HTMLElement);
	}

	async function confirmStop(): Promise<string | void> {
		if (!target) return;
		const r = target;
		try {
			await call(
				api.POST('/groups/{groupId}/recurring-bills/{recurringBillId}/stop', {
					params: { path: { groupId, recurringBillId: r.id } }
				})
			);
			if (editing?.bill?.id === r.id) {
				editing = null;
				form = null;
			}
			await load(groupId);
		} catch {
			return 'The recurring bill could not be stopped. Try again.';
		}
	}
</script>

{#snippet details(r: RecurringBill)}
	<div class="what">
		<span class="top-line">
			<span class="name">{r.payee}</span>
			<span>{formatCents(r.expectedCents)}</span>
		</span>
		<span class="meta">{typeName(r.billTypeId)}, usually paid by {personName(r.payerId)}</span>
		<span class="meta">{dayLabel(r.dayOfMonth)}, from {monthLabel(r.startMonth)}</span>
	</div>
{/snippet}

<section aria-labelledby="{uid}-title">
	<h2 id="{uid}-title">Recurring bills</h2>
	<p class="muted">
		Each month a recurring bill adds an expected bill. Whoever pays records the actual amount.
	</p>

	{#if failed}
		<p class="error" role="alert">Recurring bills could not be loaded.</p>
		<div><Button variant="secondary" onclick={() => load(groupId)}>Try again</Button></div>
	{:else if list === null || types === null}
		<div class="stack" role="status" aria-label="Loading">
			<Skeleton class="sk-row" />
			<Skeleton class="sk-row" />
		</div>
	{:else}
		{#if running.length === 0}
			<p class="muted">No recurring bills yet.</p>
		{:else}
			<ul class="list">
				{#each running as r (r.id)}
					<li>
						{@render details(r)}
						{#if r.payerId === meId && accounts}
							<RecurringPaidFrom recurringBillId={r.id} payee={r.payee} choices={payFrom} />
						{/if}
						<div class="row-actions">
							<Button
								variant="secondary"
								needsConnection
								disabled={saving}
								onclick={(e) => open(e, r)}
							>
								<span aria-hidden="true">Edit</span>
								<span class="visually-hidden">Edit {r.payee}</span>
							</Button>
							<Button variant="secondary" needsConnection onclick={(e) => askStop(e, r)}>
								<span aria-hidden="true">Stop</span>
								<span class="visually-hidden">Stop {r.payee}</span>
							</Button>
						</div>
					</li>
				{/each}
			</ul>
		{/if}

		{#if editing && form}
			<form
				class="form"
				novalidate
				onsubmit={save}
				aria-busy={saving}
				aria-labelledby="{uid}-form-title"
				bind:this={formEl}
			>
				<h3 id="{uid}-form-title">
					{editing.bill == null ? 'New recurring bill' : `Edit ${editing.bill.payee}`}
				</h3>
				{#if errors.top}
					<p class="top" role="alert" tabindex="-1">{errors.top}</p>
				{/if}
				<Field label="Bill type" error={errors.billTypeId}>
					{#snippet input({ id, describedby, invalid })}
						<select
							{id}
							bind:value={form!.billTypeId}
							aria-describedby={describedby}
							aria-invalid={invalid}
						>
							{#each typeChoices as t (t.id)}
								<option value={t.id}>{t.label}</option>
							{/each}
						</select>
					{/snippet}
				</Field>
				<Field label="Payee" error={errors.payee}>
					{#snippet input({ id, describedby, invalid })}
						<input
							{id}
							type="text"
							autocomplete="off"
							maxlength={maxPayee}
							bind:value={form!.payee}
							aria-describedby={describedby}
							aria-invalid={invalid}
						/>
					{/snippet}
				</Field>
				<Field label="Usual payer" error={errors.payerId}>
					{#snippet input({ id, describedby, invalid })}
						<select
							{id}
							bind:value={form!.payerId}
							aria-describedby={describedby}
							aria-invalid={invalid}
						>
							{#each members as m (m.id)}
								<option value={m.id}>{m.name}</option>
							{/each}
						</select>
					{/snippet}
				</Field>
				<Field label="Expected amount" error={errors.amount}>
					{#snippet input({ id, describedby, invalid })}
						<input
							{id}
							type="text"
							inputmode="decimal"
							autocomplete="off"
							bind:value={form!.amount}
							aria-describedby={describedby}
							aria-invalid={invalid}
						/>
					{/snippet}
				</Field>
				<div class="with-hint">
					<Field label="Day of month" error={errors.day}>
						{#snippet input({ id, describedby, invalid })}
							<input
								{id}
								type="text"
								inputmode="numeric"
								autocomplete="off"
								maxlength="2"
								bind:value={form!.day}
								aria-describedby={describedby
									? `${describedby} ${uid}-day-hint`
									: `${uid}-day-hint`}
								aria-invalid={invalid}
							/>
						{/snippet}
					</Field>
					<p class="hint" id="{uid}-day-hint">Months without this day use their last day</p>
				</div>
				<Field label="Start month" error={errors.startMonth}>
					{#snippet input({ id, describedby, invalid })}
						<select
							{id}
							bind:value={form!.startMonth}
							aria-describedby={describedby}
							aria-invalid={invalid}
						>
							{#each months as m (m)}
								<option value={m}>{monthLabel(m)}</option>
							{/each}
						</select>
					{/snippet}
				</Field>
				<div class="buttons">
					<Button variant="secondary" disabled={saving} onclick={close}>Cancel</Button>
					<Button type="submit" needsConnection disabled={saving}>
						{saving ? 'Saving' : 'Save recurring bill'}
					</Button>
				</div>
			</form>
		{:else if activeTypes.length === 0}
			<p class="muted">Add a bill type before adding a recurring bill.</p>
		{:else}
			<div><Button needsConnection onclick={(e) => open(e, null)}>Add recurring bill</Button></div>
		{/if}

		{#if stopped.length > 0}
			<details>
				<summary>Stopped recurring bills ({stopped.length})</summary>
				<p class="muted">These make no more expected bills. The bills they made stay.</p>
				<ul class="list">
					{#each stopped as r (r.id)}
						<li>{@render details(r)}</li>
					{/each}
				</ul>
			</details>
		{/if}
	{/if}
</section>

<ConfirmDialog
	bind:this={stopDialog}
	title={target ? `Stop ${target.payee}?` : ''}
	confirmLabel="Stop"
	busyLabel="Stopping"
	onconfirm={confirmStop}
	onclose={() => (target = null)}
>
	{#snippet body()}
		<p>It makes no more expected bills. The bills it already made stay. This cannot be undone.</p>
	{/snippet}
</ConfirmDialog>

<style>
	section,
	.form,
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
	h3 {
		font-size: var(--text-sm);
	}
	.muted,
	.meta,
	.hint {
		color: var(--muted);
	}
	.meta,
	.hint {
		font-size: var(--text-xs);
	}
	.with-hint {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
	}
	.error {
		color: var(--attention);
	}
	.top {
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--attention);
	}
	.list {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.list li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		justify-content: space-between;
		gap: var(--space-2);
		padding-bottom: var(--space-2);
		border-bottom: 1px solid var(--border);
	}
	.what {
		display: flex;
		flex-direction: column;
		flex: 1;
		min-width: 0;
	}
	.top-line {
		display: flex;
		justify-content: space-between;
		gap: var(--space-2);
		font-weight: 600;
	}
	.row-actions,
	.buttons {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-2);
	}
	.form {
		padding: var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
	}
	summary {
		padding: var(--space-2) 0;
		cursor: pointer;
	}
	details[open] > p {
		margin-bottom: var(--space-2);
	}
	.stack :global(.sk-row) {
		height: 44px;
	}
</style>
