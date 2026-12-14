<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { owedKinds, startingBalance } from '#lib/account.ts';
	import Button from '#lib/components/Button.svelte';
	import Card from '#lib/components/Card.svelte';
	import Field from '#lib/components/Field.svelte';
	import { kindLabel } from '#lib/overview.ts';
	import { loadMe } from '#lib/session.ts';

	type Kind = components['schemas']['AccountKind'];

	// A US dollar account kept by hand: its name, kind, and a starting
	// balance on a day. A card, loan or promotion starts from what it owes.
	// Saving opens the new account.

	const kinds: Kind[] = ['checking', 'savings', 'card', 'loan', 'promotion'];

	let name = $state('');
	let kind = $state<Kind>('checking');
	let amount = $state('');
	let date = $state('');
	let errors = $state<Record<string, string>>({});
	let busy = $state(false);

	$effect(() => {
		void loadMe()
			.then((me) => {
				if (!date) date = me.today;
			})
			.catch(() => {
				// The person picks the date.
			});
	});

	const owed = $derived(owedKinds.has(kind));

	// The server's field names, as the form names them.
	const fields: Record<string, string> = {
		name: 'name',
		kind: 'kind',
		startingBalanceCents: 'amount',
		startingOn: 'date'
	};

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const errs: Record<string, string> = {};
		const trimmed = name.trim();
		if (!trimmed) errs.name = 'Enter a name.';
		const balance = startingBalance(kind, amount);
		if ('error' in balance) errs.amount = balance.error;
		if (!date) errs.date = 'Enter a date.';
		errors = errs;
		if (Object.keys(errs).length > 0 || 'error' in balance) return;
		busy = true;
		try {
			const a = await call(
				api.POST('/accounts', {
					body: { name: trimmed, kind, startingBalanceCents: balance.cents, startingOn: date }
				})
			);
			await goto(resolve('/(app)/accounts/[id]', { id: String(a.id) }));
		} catch (err) {
			const field = err instanceof ApiError ? fields[err.problem.field ?? ''] : undefined;
			const text = problemText(err, 'The account could not be added. Try again.');
			errors = { [field ?? 'top']: text };
		} finally {
			busy = false;
		}
	}
</script>

<h1>Add a manual account</h1>

<Card>
	<form onsubmit={submit} novalidate>
		<p class="muted">
			You enter its transactions by hand, or link payments to it. Its balance starts from what you
			enter here.
		</p>
		<Field label="Name" error={errors.name}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="text"
					maxlength="60"
					bind:value={name}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		<Field label="Kind" error={errors.kind}>
			{#snippet input({ id })}
				<select {id} bind:value={kind}>
					{#each kinds as k (k)}
						<option value={k}>{kindLabel(k)}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
		<Field label={owed ? 'Starting amount owed' : 'Starting balance'} error={errors.amount}>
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
		<Field label="Balance date" error={errors.date}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="date"
					bind:value={date}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		{#if errors.top}<p class="error" role="alert">{errors.top}</p>{/if}
		<div class="buttons">
			<a href={resolve('/(app)/overview')}>Cancel</a>
			<Button type="submit" needsConnection disabled={busy}>
				{busy ? 'Adding' : 'Add account'}
			</Button>
		</div>
	</form>
</Card>

<style>
	h1 {
		margin-bottom: var(--space-3);
		font-size: var(--text-md);
	}
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	.buttons {
		display: flex;
		align-items: center;
		gap: var(--space-3);
	}
	.error {
		color: var(--attention);
	}
	@media (min-width: 768px) {
		h1 {
			font-size: var(--text-lg);
		}
	}
</style>
