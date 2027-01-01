<script lang="ts">
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { owedKinds, startingBalance } from '#lib/account.ts';
	import { addDays } from '#lib/days.ts';
	import Button from '#lib/components/Button.svelte';
	import Field from '#lib/components/Field.svelte';
	import Page from '#lib/components/Page.svelte';
	import { lateAnswers } from '#lib/late.ts';
	import { onScreen } from '#lib/onScreen.ts';
	import { kindLabel } from '#lib/overview.ts';
	import { loadMe } from '#lib/session.ts';
	import { accountHref } from '#lib/hrefs.ts';

	type Kind = components['schemas']['AccountKind'];

	// A manual US dollar account: its name, kind, and a starting
	// balance at the end of a day. A card, loan or promotion starts from what
	// it owes, or its credit; checking or savings from its balance, or what it
	// is overdrawn. The day defaults to yesterday, so entries dated today, as
	// they default to, change the balance. Saving opens the new account.

	const kinds: Kind[] = ['checking', 'savings', 'card', 'loan', 'promotion'];

	let name = $state('');
	let kind = $state<Kind>('checking');
	let amount = $state('');
	// A card, loan or promotion in credit, or an overdrawn checking or savings
	// account. Choosing another kind starts it over.
	let flipped = $state(false);
	let date = $state('');
	let errors = $state<Record<string, string>>({});
	let busy = $state(false);
	const here = onScreen();
	const late = lateAnswers();

	$effect(() => {
		void loadMe()
			.then((me) => {
				if (!date) date = addDays(me.today, -1);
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

	const unsaved = 'The account could not be added. Try again.';

	async function submit(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const errs: Record<string, string> = {};
		const trimmed = name.trim();
		if (!trimmed) errs.name = 'Enter a name.';
		const balance = startingBalance(kind, amount, flipped);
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
			if (here()) await goto(accountHref(a.id));
		} catch (err) {
			if (late.lost(err, unsaved, trimmed)) return;
			const field = err instanceof ApiError ? fields[err.problem.field ?? ''] : undefined;
			const text = problemText(err, unsaved);
			errors = { [field ?? 'top']: text };
		} finally {
			busy = false;
		}
	}
</script>

<Page title="Add a manual account">
	<form onsubmit={submit} novalidate>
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
				<select {id} bind:value={kind} onchange={() => (flipped = false)}>
					{#each kinds as k (k)}
						<option value={k}>{kindLabel(k)}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
		<Field label="Starting balance" unit="$" error={errors.amount}>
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
		<Field label="Balance is">
			{#snippet input({ id })}
				<select
					{id}
					value={flipped ? 'flipped' : 'usual'}
					onchange={(e) => (flipped = e.currentTarget.value === 'flipped')}
				>
					<option value="usual">{owed ? 'Owed' : 'In the account'}</option>
					<option value="flipped">{owed ? 'A credit' : 'Overdrawn'}</option>
				</select>
			{/snippet}
		</Field>
		<Field label="Balance at the end of" error={errors.date}>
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
			<ButtonLink variant="secondary" href={resolve('/(app)/overview')}>Cancel</ButtonLink>
			<Button type="submit" needsConnection disabled={busy}>
				{busy ? 'Adding' : 'Add account'}
			</Button>
		</div>
	</form>
</Page>

<style>
	p {
		margin: 0;
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
		max-width: 480px;
	}
	.buttons {
		display: flex;
		align-items: center;
		gap: var(--space-3);
	}
	.error {
		color: var(--attention);
	}
</style>
