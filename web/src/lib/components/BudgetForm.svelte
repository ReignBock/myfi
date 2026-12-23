<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import { centsToInput } from '#lib/billForm.ts';
	import { spendingInput } from '#lib/financeDayScreen.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';

	// A panel's spending amount and default paying account. Saving replaces
	// both at once, so both are always sent. A new spending amount applies
	// from the start of the current finance-day period.
	let {
		members,
		spendingAmountCents,
		defaultAccountId,
		cash,
		onsaved,
		oncancel
	}: {
		members: number[];
		spendingAmountCents: number | undefined;
		defaultAccountId: number | undefined;
		/** The panel's checking and savings accounts, the choices for the default. */
		cash: { id: number; shownName: string }[];
		onsaved: () => Promise<void>;
		oncancel: () => void;
	} = $props();

	let amount = $state(
		untrack(() => (spendingAmountCents != null ? centsToInput(spendingAmountCents) : ''))
	);
	let account = $state(untrack(() => (defaultAccountId != null ? String(defaultAccountId) : '')));
	let amountError = $state('');
	let message = $state('');
	let busy = $state(false);

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		message = '';
		const r = spendingInput(amount);
		if ('error' in r) {
			amountError = r.error;
			return;
		}
		amountError = '';
		busy = true;
		try {
			await call(
				api.PUT('/budgets', {
					body: {
						members,
						spendingAmountCents: r.cents,
						defaultAccountId: account === '' ? null : Number(account)
					}
				})
			);
			await onsaved();
		} catch (err) {
			message = problemText(err, 'The settings could not be saved. Try again.');
		} finally {
			busy = false;
		}
	}
</script>

<form onsubmit={save} novalidate>
	<Field label="Spending amount per period" unit="$" error={amountError}>
		{#snippet input({ id, describedby, invalid })}
			<input
				{id}
				type="text"
				inputmode="decimal"
				bind:value={amount}
				aria-describedby={describedby}
				aria-invalid={invalid}
			/>
		{/snippet}
	</Field>
	<Field label="Default paying account">
		{#snippet input({ id })}
			<select {id} bind:value={account}>
				<option value="">None</option>
				{#each cash as a (a.id)}
					<option value={String(a.id)}>{a.shownName}</option>
				{/each}
			</select>
		{/snippet}
	</Field>
	<p class="muted">
		The default paying account pays what has no account of its own, such as a share of a split bill.
	</p>
	{#if message}<p class="error" role="alert">{message}</p>{/if}
	<div class="buttons">
		<Button variant="secondary" disabled={busy} onclick={oncancel}>Cancel</Button>
		<Button type="submit" needsConnection disabled={busy}>{busy ? 'Saving' : 'Save'}</Button>
	</div>
</form>

<style>
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
		font-size: var(--text-sm);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
