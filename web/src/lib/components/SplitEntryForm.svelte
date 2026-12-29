<script lang="ts" module>
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { loadMe } from '#lib/session.ts';
	import type { SplitEntryDetail } from '#lib/splitEntry.ts';

	/** All the form needs, read before it shows. */
	export type OpenEntry = {
		detail: SplitEntryDetail;
		members: components['schemas']['Person'][];
		types: components['schemas']['BillType'][];
		today: string;
	};

	export async function readEntry(groupId: number, entryId: number): Promise<OpenEntry> {
		const path = { params: { path: { groupId } } };
		const [detail, group, types, me] = await Promise.all([
			call(
				api.GET('/groups/{groupId}/entries/{entryId}', { params: { path: { groupId, entryId } } })
			),
			call(api.GET('/groups/{groupId}', path)),
			call(api.GET('/groups/{groupId}/bill-types', path)),
			loadMe()
		]);
		return { detail, members: group.members, types, today: me.today };
	}
</script>

<script lang="ts">
	import { untrack } from 'svelte';
	import { ApiError, problemText } from '#lib/api/client.ts';
	import { dateWindow, maxComment, maxName } from '#lib/bills.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { focusProblem } from '#lib/formProblems.ts';
	import { formatBp, formatCents } from '#lib/money.ts';
	import { monthName } from '#lib/months.ts';
	import {
		entryForm,
		entryProblem,
		toEntryInput,
		validateEntry,
		type EntryFormState
	} from '#lib/splitEntry.ts';
	import Button from './Button.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import EntrySplitFields from './EntrySplitFields.svelte';
	import Facts from './Facts.svelte';
	import Field from './Field.svelte';

	// A payment in a group's month that no running split of a bill holds: the split
	// of one transaction, or a due date of a split that ended. Any member of the
	// group changes or removes it while its month is not settled. The server says
	// what can change; the rest shows as it is.
	let {
		open,
		onsaved,
		ondone,
		oncancel
	}: {
		open: OpenEntry;
		/**
		 * Runs after a change with the month it counts in and what the form opened, and after a
		 * removal.
		 */
		onsaved: (month: string, saved: OpenEntry) => Promise<void> | void;
		/** Closes the form after that, while it still shows. */
		ondone: (month: string) => void;
		oncancel: () => void;
	} = $props();

	// The form keeps what it opened with, so a late reload changes nothing typed.
	const mine = untrack(() => open);
	const { detail, members, types, today } = mine;
	const { entry, can } = detail;
	const was = entryForm(detail, members, today);
	const changes = can.change || can.payer || can.text || can.amount;

	let form = $state<EntryFormState>(structuredClone(was));
	let errors = $state<Record<string, string>>({});
	let saving = $state(false);
	let formEl = $state<HTMLFormElement>();
	let removeDialog = $state<ConfirmDialog>();
	let amountEl = $state<HTMLInputElement>();
	const late = lateAnswers(() => entry.name);
	const told = untrack(() => onsaved);
	const range = dateWindow(today);

	const nameOf = (id: number) => detail.people.find((p) => p.id === id)?.name ?? 'Someone';

	async function showErrors() {
		const text = await focusProblem(formEl, errors);
		if (text === undefined || errors.top) return;
		errors = { ...errors, top: text };
		await focusProblem(formEl, errors);
	}

	const path = { params: { path: { groupId: entry.groupId, entryId: entry.entryId } } };

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		errors = validateEntry(form, was);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		const body = toEntryInput(form, was);
		if (Object.keys(body).length === 0) {
			oncancel();
			return;
		}
		saving = true;
		try {
			const saved = await call(api.PATCH('/groups/{groupId}/entries/{entryId}', { ...path, body }));
			await finish(saved.entry.month);
		} catch (err) {
			if (late.lost(err, unsaved)) return;
			errors =
				err instanceof ApiError && err.status === 422
					? entryProblem(err.problem)
					: { top: problemText(err, unsaved) };
			void showErrors();
		} finally {
			saving = false;
		}
	}

	const unsaved = 'The bill could not be saved. Try again.';

	async function finish(month: string) {
		await told(month, mine);
		if (late.shown()) ondone(month);
	}

	function clearAmount() {
		form.amount = '';
		amountEl?.focus();
	}

	async function remove(): Promise<string | void> {
		try {
			await call(api.DELETE('/groups/{groupId}/entries/{entryId}', path));
		} catch (err) {
			// Someone else removed it: the result is the same.
			if (!(err instanceof ApiError && err.status === 404))
				return problemText(err, 'The bill could not be removed. Try again.');
		}
		await finish(entry.month);
	}
</script>

{#snippet facts()}
	<dl>
		{#if !can.amount}
			{#if entry.actualCents != null}
				<div>
					<dt>Amount</dt>
					<dd>{formatCents(entry.actualCents)}</dd>
				</div>
			{/if}
			<div>
				<dt>Date</dt>
				<dd>{formatDate(entry.date)}</dd>
			</div>
		{/if}
		{#if entry.expectedCents != null}
			<div>
				<dt>Expected</dt>
				<dd>{formatCents(entry.expectedCents)}</dd>
			</div>
		{/if}
		{#if !can.change}
			<div>
				<dt>Bill type</dt>
				<dd>{entry.billTypeName}</dd>
			</div>
			<div>
				<dt>Split</dt>
				<dd>{entry.portions.map((p) => `${nameOf(p.personId)} ${formatBp(p.bp)}`).join(', ')}</dd>
			</div>
		{/if}
		{#if !can.payer}
			<div>
				<dt>Paid by</dt>
				<dd>{nameOf(entry.payerId)}</dd>
			</div>
		{/if}
		{#if !can.text && entry.comment}
			<div>
				<dt>Comment</dt>
				<dd>{entry.comment}</dd>
			</div>
		{/if}
		{#each detail.transactions as t, i (i)}
			<div>
				<dt>Transaction</dt>
				<dd>
					{t.description ?? 'Payment'}
					<Facts
						facts={[
							...(can.amount || detail.transactions.length > 1 ? [formatDate(t.postedOn)] : []),
							...(t.accountName ? [t.accountName] : []),
							...(detail.transactions.length > 1 ? [formatCents(t.amountCents)] : [])
						]}
						block
					/>
				</dd>
			</div>
		{/each}
	</dl>
{/snippet}

{#if detail.settled}
	<p class="notice">
		{monthName(entry.month)} is settled. Reopen it in History to change this bill.
	</p>
{/if}
{#if !changes && !can.remove}
	{@render facts()}
{:else}
	<form novalidate onsubmit={save} aria-busy={saving} bind:this={formEl}>
		{#if errors.top}<p class="top" role="alert" data-problem tabindex="-1">{errors.top}</p>{/if}
		{@render facts()}
		{#if can.text}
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
					/>
				{/snippet}
			</Field>
		{/if}
		{#if can.amount}
			<div class="pair">
				<div class="amount">
					<Field label="Amount" unit="$" error={errors.amount}>
						{#snippet input({ id, describedby, invalid })}
							<input
								{id}
								bind:this={amountEl}
								type="text"
								inputmode="decimal"
								autocomplete="off"
								bind:value={form.amount}
								aria-describedby={describedby}
								aria-invalid={invalid}
							/>
						{/snippet}
					</Field>
					{#if form.amount.trim() !== ''}
						<Button variant="quiet" disabled={saving} onclick={clearAmount}>
							<span aria-hidden="true">Clear</span>
							<span class="visually-hidden">Clear the amount</span>
						</Button>
					{/if}
				</div>
				<Field label="Date" error={errors.date}>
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
			</div>
		{/if}
		<EntrySplitFields
			bind:split={form}
			{members}
			{types}
			people={detail.people}
			change={can.change}
			payer={can.payer}
			{errors}
			legend="Split"
		/>
		{#if can.text}
			<Field label="Comment" error={errors.comment}>
				{#snippet input({ id, describedby, invalid })}
					<textarea
						{id}
						rows="2"
						maxlength={maxComment}
						bind:value={form.comment}
						aria-describedby={describedby}
						aria-invalid={invalid}></textarea>
				{/snippet}
			</Field>
		{/if}
		<div class="buttons">
			<Button variant="secondary" disabled={saving} onclick={oncancel}>Cancel</Button>
			{#if can.remove}
				<Button
					variant="secondary"
					needsConnection
					disabled={saving}
					onclick={(e) => removeDialog?.show(e.currentTarget as HTMLElement)}
				>
					Remove
				</Button>
			{/if}
			{#if changes}
				<Button type="submit" needsConnection disabled={saving}>
					{saving ? 'Saving' : 'Save'}
				</Button>
			{/if}
		</div>
	</form>
{/if}

<ConfirmDialog
	bind:this={removeDialog}
	title="Remove this from {monthName(entry.month)}?"
	confirmLabel="Remove"
	busyLabel="Removing"
	about={entry.name}
	onconfirm={remove}
>
	{#snippet body()}
		<p>
			{entry.name}{entry.actualCents != null ? `, ${formatCents(entry.actualCents)},` : ''} is no longer
			split. Its name, comment and percentages in Splits are deleted. This cannot be undone.
		</p>
	{/snippet}
</ConfirmDialog>

<style>
	form {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
	.notice,
	.top {
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
	}
	.top {
		color: var(--attention);
	}
	dl {
		display: grid;
		grid-template-columns: max-content minmax(0, 1fr);
		gap: var(--space-2) var(--space-4);
		margin: 0;
		font-size: var(--text-sm);
	}
	dl > div {
		display: grid;
		grid-column: 1 / -1;
		grid-template-columns: subgrid;
	}
	dt {
		color: var(--muted);
	}
	dd {
		margin: 0;
		overflow-wrap: anywhere;
	}
	.pair {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		gap: var(--space-3);
	}
	/* A narrow phone has no room for a whole date beside the amount. */
	@media (max-width: 389px) {
		.pair {
			grid-template-columns: minmax(0, 1fr);
		}
	}
	/* Clear sits under its field, so the two fields keep one line. */
	.amount {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		justify-items: start;
	}
	.amount > :global(:first-child) {
		width: 100%;
	}
	textarea {
		resize: vertical;
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--space-2);
	}
</style>
