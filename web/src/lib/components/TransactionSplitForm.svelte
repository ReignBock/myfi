<script lang="ts">
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		billProblem,
		maxComment,
		maxName,
		transactionName,
		validateSplit,
		type SplitFormState
	} from '#lib/bills.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { focusProblem } from '#lib/formProblems.ts';
	import { toTransactionSplit, validateTransactionSplit } from '#lib/splitEntry.ts';
	import { untrack } from 'svelte';
	import BillSplitForm from './BillSplitForm.svelte';
	import Button from './Button.svelte';
	import Field from './Field.svelte';

	// Splits one transaction with a group, without a bill. The name and comment are
	// the group's: the transaction on the account keeps the bank's words.
	let {
		transaction,
		ownerId,
		groups,
		onsaved,
		ondone,
		oncancel
	}: {
		transaction: Pick<components['schemas']['Transaction'], 'id' | 'description'>;
		/** The account's owner, who paid. */
		ownerId: number;
		/** The person's groups that the owner is in. */
		groups: { id: number; name: string }[];
		onsaved: () => Promise<void> | void;
		/** Closes the form after that, while it still shows. */
		ondone: () => void;
		oncancel: () => void;
	} = $props();

	let name = $state(untrack(() => transactionName(transaction.description)));
	let comment = $state('');
	let split = $state<SplitFormState | null>(null);
	let errors = $state<Record<string, string>>({});
	let saving = $state(false);
	let formEl = $state<HTMLFormElement>();
	const late = lateAnswers(() => transaction.description);
	const told = untrack(() => onsaved);
	const unsaved = 'The split could not be saved. Try again.';

	async function showErrors() {
		const text = await focusProblem(formEl, errors);
		if (text === undefined || errors.top) return;
		errors = { ...errors, top: text };
		await focusProblem(formEl, errors);
	}

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (saving) return;
		errors = { ...validateTransactionSplit(name, comment), ...validateSplit(split) };
		if (!split || Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		saving = true;
		try {
			await call(
				api.PUT('/transactions/{transactionId}/split', {
					params: { path: { transactionId: transaction.id } },
					body: toTransactionSplit(name, comment, split)
				})
			);
			await told();
			if (late.shown()) ondone();
		} catch (err) {
			if (late.lost(err, unsaved)) return;
			errors =
				err instanceof ApiError && err.status === 422
					? billProblem(err.problem)
					: { top: problemText(err, unsaved) };
			void showErrors();
		} finally {
			saving = false;
		}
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
				bind:value={name}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>
	<BillSplitForm
		bind:split
		{groups}
		meId={ownerId}
		{errors}
		thing="transaction"
		disabled={saving}
	/>
	<Field label="Comment" error={errors.comment}>
		{#snippet input({ id, describedby, invalid })}
			<textarea
				{id}
				rows="2"
				maxlength={maxComment}
				bind:value={comment}
				aria-describedby={describedby}
				aria-invalid={invalid}></textarea>
		{/snippet}
	</Field>
	<div class="buttons">
		<Button variant="secondary" disabled={saving} onclick={oncancel}>Cancel</Button>
		<Button type="submit" needsConnection disabled={saving}>{saving ? 'Saving' : 'Save'}</Button>
	</div>
</form>

<style>
	form {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-3);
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
		justify-content: flex-end;
		gap: var(--space-2);
	}
</style>
