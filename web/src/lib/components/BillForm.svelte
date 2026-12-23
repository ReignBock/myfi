<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { dateWindow, maxComment, maxPayee, typePortions, type FormState } from '#lib/billForm.ts';
	import { formatCents } from '#lib/money.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import PortionsEditor from './PortionsEditor.svelte';

	type BillType = components['schemas']['BillType'];
	type Person = components['schemas']['Person'];

	// The add and edit bill form. Fields in order: amount, payee, bill type,
	// paid by, date, comment, and "Change split for this bill". The page owns
	// the state, the checks, and saving; onsave runs on submit.
	//
	//   members     the group's members, for the split
	//   payers      who may be picked as payer (members, plus a former payer)
	//   types       the bill types to offer, most used first
	//   errors      messages by field; `top` shows above the form
	//   expected    an expected bill's expected amount, in cents
	//   lockedAmount  why the amount cannot be typed: it shows read-only with this note
	//   actions     more buttons beside Save, such as Delete
	let {
		form = $bindable(),
		members,
		payers,
		types,
		errors,
		saving,
		amountLabel = 'Amount',
		expected,
		lockedAmount,
		focusAmount = false,
		disabled = false,
		onsave,
		actions
	}: {
		form: FormState;
		members: Person[];
		payers: Person[];
		types: { type: BillType; label: string }[];
		errors: Record<string, string>;
		saving: boolean;
		amountLabel?: string;
		expected?: number;
		lockedAmount?: string;
		focusAmount?: boolean;
		disabled?: boolean;
		onsave: () => void;
		actions?: Snippet;
	} = $props();

	const range = $derived(dateWindow(form.today));

	function focusOnMount(el: HTMLElement) {
		el.focus();
	}

	function typeOf(id: number | null): BillType | undefined {
		return types.find((t) => t.type.id === id)?.type;
	}

	// The split follows the bill type until the person changes it.
	function typeChanged() {
		if (!form.overrideSplit) form.portions = typePortions(typeOf(form.billTypeId), members);
	}

	// Turning the change off restores the type's split.
	function overrideChanged() {
		if (!form.overrideSplit) form.portions = typePortions(typeOf(form.billTypeId), members);
	}

	function submit(e: SubmitEvent) {
		e.preventDefault();
		if (!saving && !disabled) onsave();
	}
</script>

<form novalidate onsubmit={submit} aria-busy={saving}>
	{#if errors.top}
		<p class="top" role="alert" tabindex="-1">{errors.top}</p>
	{/if}

	{#if expected != null}
		<p class="expected">Expected {formatCents(expected)}</p>
	{/if}
	<Field label={amountLabel} unit="$" error={errors.amount}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				inputmode="decimal"
				autocomplete="off"
				bind:value={form.amount}
				readonly={!!lockedAmount}
				aria-describedby={[lockedAmount && `${id}-locked`, describedby].filter(Boolean).join(' ') ||
					undefined}
				aria-invalid={invalid}
				{@attach focusAmount && !lockedAmount && focusOnMount}
			/>
			{#if lockedAmount}<p class="locked" id="{id}-locked">{lockedAmount}</p>{/if}
		{/snippet}
	</Field>

	<Field label="Payee" error={errors.payee}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				autocomplete="off"
				maxlength={maxPayee}
				bind:value={form.payee}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>

	<Field label="Bill type" error={errors.billTypeId}>
		{#snippet input({ id, describedby, invalid })}
			<select
				{id}
				bind:value={form.billTypeId}
				onchange={typeChanged}
				aria-describedby={describedby}
				aria-invalid={invalid}
			>
				{#each types as t (t.type.id)}
					<option value={t.type.id}>{t.label}</option>
				{/each}
			</select>
		{/snippet}
	</Field>

	<Field label="Paid by" error={errors.payerId}>
		{#snippet input({ id, describedby, invalid })}
			<select {id} bind:value={form.payerId} aria-describedby={describedby} aria-invalid={invalid}>
				{#each payers as p (p.id)}
					<option value={p.id}>{p.name}</option>
				{/each}
			</select>
		{/snippet}
	</Field>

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

	<label class="switch">
		<input type="checkbox" bind:checked={form.overrideSplit} onchange={overrideChanged} />
		Change split for this bill
	</label>
	{#if form.overrideSplit}
		<PortionsEditor {members} bind:portions={form.portions} {errors} />
	{/if}

	<div class="actions">
		{@render actions?.()}
		<Button type="submit" needsConnection disabled={saving || disabled}>
			{saving ? 'Saving' : 'Save'}
		</Button>
	</div>
</form>

<style>
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
	.top {
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--attention);
	}
	.expected {
		color: var(--muted);
		margin-bottom: calc(var(--space-2) * -1);
	}
	textarea {
		resize: vertical;
	}
	input[readonly] {
		background: var(--bg);
		color: var(--muted);
	}
	.locked {
		color: var(--muted);
		font-size: var(--text-sm);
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
	/* On phones Save stays in reach: it sticks to the bottom, above the tab bar. */
	.actions {
		position: sticky;
		bottom: calc(var(--space-5) + var(--space-4) + env(safe-area-inset-bottom));
		display: flex;
		justify-content: flex-end;
		gap: var(--space-2);
		padding: var(--space-2) 0;
		background: var(--surface);
	}
	.actions :global(button[type='submit']) {
		flex: 1;
	}
	@media (min-width: 768px) {
		.actions {
			position: static;
			bottom: auto;
		}
		.actions :global(button[type='submit']) {
			flex: 0 0 auto;
			min-width: 120px;
		}
	}
</style>
