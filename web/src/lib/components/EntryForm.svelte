<script lang="ts">
	import { untrack } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { entryInput, type EntryForm, type OtherAccount, type payoffEntry } from '#lib/account.ts';
	import { moneyUnit } from '#lib/money.ts';
	import { lateAnswers } from '#lib/late.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';

	type EntryInput = components['schemas']['EntryInput'];

	// A transaction added manually: what it was, how much, in or out, and when.
	// An expected one, whose initial form has a repeat, also asks how it
	// repeats.
	// payoff, on an account that owes, adds a button that fills in a payment of
	// all of it; a description already typed stays.
	// others gives the accounts that can be on the other side of what is typed
	// now, none when it takes no other side; the chosen one goes to onsubmit.
	// onsubmit sends it and returns nothing when it saved, or the message to
	// show; the page's notice shows it when the form is gone. A saved new entry
	// clears the form; oncancel, when given, adds a Cancel button.
	let {
		initial,
		currency,
		submitLabel,
		busyLabel,
		clearOnSave = false,
		payoff = null,
		others,
		onsubmit,
		oncancel
	}: {
		initial: EntryForm;
		/** What the account is in. */
		currency: string;
		/** The button's words, which can follow what is typed. */
		submitLabel: string | ((form: EntryForm) => string);
		busyLabel: string;
		clearOnSave?: boolean;
		payoff?: { fill: NonNullable<ReturnType<typeof payoffEntry>>; owed: string } | null;
		others?: (form: EntryForm) => OtherAccount[];
		onsubmit: (input: EntryInput, otherAccountId?: number) => Promise<string | void>;
		oncancel?: () => void;
	} = $props();

	// The form starts from initial and is the person's from then on.
	let form = $state<EntryForm>(untrack(() => ({ ...initial })));
	const choices = $derived(others?.(form) ?? []);
	// The account picked on the other side. One the form no longer offers,
	// after a new direction or date, counts as none.
	let picked = $state<number | null>(null);
	const otherId = $derived(choices.some((a) => a.id === picked) ? picked : null);
	let errors = $state<Record<string, string>>({});
	let message = $state('');
	let busy = $state(false);
	const late = lateAnswers();

	function fillPayoff() {
		if (!payoff) return;
		const { description, ...rest } = payoff.fill;
		form = { ...form, ...rest, description: form.description.trim() || description };
		errors = {};
	}

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		message = '';
		const r = entryInput(form);
		if ('errors' in r) {
			errors = r.errors;
			return;
		}
		errors = {};
		busy = true;
		try {
			const failed = await onsubmit(r.input, otherId ?? undefined);
			if (failed) {
				if (!late.said(failed, r.input.description)) message = failed;
			} else if (clearOnSave) {
				form = { ...initial, date: form.date };
				picked = null;
			}
		} finally {
			busy = false;
		}
	}
</script>

<form class="entry" onsubmit={submit} novalidate>
	{#if payoff}
		<div>
			<Button variant="secondary" onclick={fillPayoff}>Fill in the {payoff.owed} owed</Button>
		</div>
	{/if}
	<Field label="Description" error={errors.description}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				maxlength="200"
				bind:value={form.description}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>
	<div class="row">
		<Field label="Amount" unit={moneyUnit(currency)} error={errors.amount}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="text"
					inputmode="decimal"
					bind:value={form.amount}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		<Field label="Direction">
			{#snippet input({ id })}
				<select {id} bind:value={form.direction}>
					<option value="in">Deposit</option>
					<option value="out">Withdraw</option>
				</select>
			{/snippet}
		</Field>
		<Field label="Date" error={errors.date}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="date"
					bind:value={form.date}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		{#if form.repeat !== undefined}
			<Field label="Repeat">
				{#snippet input({ id })}
					<select {id} bind:value={form.repeat}>
						<option value="none">Never</option>
						<option value="monthly">Every month</option>
						<option value="yearly">Every year</option>
					</select>
				{/snippet}
			</Field>
		{/if}
		{#if choices.length > 0}
			<Field label={form.direction === 'out' ? 'To account' : 'From account'}>
				{#snippet input({ id })}
					<select {id} bind:value={() => otherId, (v) => (picked = v)}>
						<option value={null}>None</option>
						{#each choices as a (a.id)}
							<option value={a.id}>{a.shownName}</option>
						{/each}
					</select>
				{/snippet}
			</Field>
		{/if}
	</div>
	{#if message}<p class="error" role="alert">{message}</p>{/if}
	<div class="buttons">
		{#if oncancel}
			<Button variant="secondary" disabled={busy} onclick={oncancel}>Cancel</Button>
		{/if}
		<Button type="submit" needsConnection disabled={busy}>
			{busy ? busyLabel : typeof submitLabel === 'string' ? submitLabel : submitLabel(form)}
		</Button>
	</div>
</form>

<style>
	.entry {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.row {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-2);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--space-2);
	}
	.error {
		margin: 0;
		color: var(--attention);
		font-size: var(--text-sm);
	}
	@media (min-width: 768px) {
		.row {
			grid-template-columns: 1fr 1fr 1fr;
		}
	}
</style>
