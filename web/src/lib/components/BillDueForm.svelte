<script lang="ts">
	import { onMount, untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { dateWindow, maxComment } from '#lib/billForm.ts';
	import {
		billProblem,
		currentPortions,
		dueForm,
		moneyUnit,
		toDueInput,
		validateDue,
		type BillDetail,
		type BillDue,
		type DueFormState
	} from '#lib/bills.ts';
	import { focusProblem } from '#lib/formProblems.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import PortionsEditor from './PortionsEditor.svelte';

	// Changes one due date of a bill: its date, amounts and comment, and the
	// percentages of its split. It sends only what the person changed.
	let {
		bill,
		due,
		members,
		today,
		onsaved,
		oncancel,
		ongone
	}: {
		bill: BillDetail;
		due: BillDue;
		/** The members of the group that shares the due date, when its split can change. */
		members: components['schemas']['Person'][];
		today: string;
		/** Runs with the bill's ID, the saved due date and the actual amount, when one was typed. */
		onsaved: (billId: number, saved: BillDue, actualCents: number | undefined) => Promise<void>;
		oncancel: () => void;
		/** The bill or its due date was deleted elsewhere. */
		ongone: (billId: number) => Promise<unknown>;
	} = $props();

	const was = untrack(() => dueForm(due, members, today, bill.people));
	let form = $state<DueFormState>($state.snapshot(was) as DueFormState);
	let errors = $state<Record<string, string>>({});
	let saving = $state(false);
	let formEl = $state<HTMLFormElement>();

	const range = $derived(dateWindow(today));
	const unit = $derived(moneyUnit(bill.currency));

	onMount(() => formEl?.querySelector<HTMLElement>('input, textarea')?.focus());

	async function showErrors() {
		const text = await focusProblem(formEl, errors);
		if (text === undefined || errors.top) return;
		errors = { ...errors, top: text };
		await focusProblem(formEl, errors);
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		errors = validateDue(form, was);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		const body = toDueInput(form, was);
		if (Object.keys(body).length === 0) {
			oncancel();
			return;
		}
		saving = true;
		const billId = bill.id;
		try {
			const saved = await call(
				api.PATCH('/bills/{billId}/dues/{scheduledOn}', {
					params: { path: { billId, scheduledOn: due.scheduledOn } },
					body
				})
			);
			await onsaved(billId, saved, body.actualCents ?? undefined);
		} catch (err) {
			errors =
				err instanceof ApiError && err.status === 422
					? billProblem(err.problem)
					: { top: problemText(err, 'The due date could not be saved. Try again.') };
			if (err instanceof ApiError && err.status === 404) await ongone(billId);
			void showErrors();
		} finally {
			saving = false;
		}
	}

	// A new split is for current members only: typing one drops who has left.
	function dropFormer() {
		if (form.portions.some((p) => p.former)) form.portions = currentPortions(form.portions);
	}
</script>

<form novalidate onsubmit={save} aria-busy={saving} bind:this={formEl}>
	{#if errors.top}<p class="top" role="alert" data-problem tabindex="-1">{errors.top}</p>{/if}
	{#if due.can.change}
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
		<Field label="Expected amount" {unit} error={errors.amount}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="text"
					inputmode="decimal"
					autocomplete="off"
					bind:value={form.amount}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		{#if due.transactions.length === 0}
			<Field label="Actual amount" {unit} error={errors.actual}>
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
	{#if due.can.portions && form.portions.length > 0}
		<div oninput={dropFormer}>
			<PortionsEditor
				{members}
				bind:portions={form.portions}
				{errors}
				legend="Split for this due date"
			/>
		</div>
	{/if}
	<div class="buttons">
		<Button variant="secondary" disabled={saving} onclick={oncancel}>Cancel</Button>
		<Button type="submit" needsConnection disabled={saving}>{saving ? 'Saving' : 'Save'}</Button>
	</div>
</form>

<style>
	form {
		display: grid;
		gap: var(--space-3);
		max-width: 480px;
	}
	textarea {
		resize: vertical;
	}
	.top {
		margin: 0;
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--attention);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
</style>
