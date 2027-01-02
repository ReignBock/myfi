<script lang="ts">
	import { onMount, tick, untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { showProblems } from '#lib/formProblems.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { centsToInput } from '#lib/money.ts';
	import {
		depositChoices,
		depositInput,
		startingFrom,
		type DepositForm
	} from '#lib/savingsDeposit.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';

	type Account = components['schemas']['Account'];

	// The Savings deposit of a savings account: how much each finance day, and the
	// checking account it comes from. A cleared amount removes the deposit there is. The
	// deposit becomes that of the person who saves it. problem is a refusal to start
	// with, by field. onsaved reloads what the deposit decides, then ondone closes the
	// form while it still shows.
	let {
		accountId,
		about,
		exists,
		amountCents,
		fromAccountId,
		personName,
		problem = {},
		onsaved,
		ondone
	}: {
		accountId: number;
		/** The savings account's name, for what fails after the form is gone. */
		about: string;
		/** Whether the account has a deposit now. */
		exists: boolean;
		amountCents?: number;
		fromAccountId?: number;
		/** Who makes the deposit now, when it is someone else. */
		personName?: string;
		problem?: Record<string, string>;
		onsaved: () => Promise<void> | void;
		ondone: () => void;
	} = $props();

	let form = $state<DepositForm>(
		untrack(() => ({ amount: amountCents != null ? centsToInput(amountCents) : '', from: '' }))
	);
	let errors = $state<Record<string, string>>(untrack(() => problem));
	let choices = $state.raw<Account[] | null>(null);
	let failure = $state<unknown>(null);
	let busy = $state(false);
	let formEl = $state<HTMLFormElement>();
	const late = lateAnswers(() => about);
	const removes = $derived(exists && form.amount.trim() === '');

	onMount(() => void load());

	async function load() {
		failure = null;
		try {
			const [accounts, day] = await Promise.all([
				call(api.GET('/accounts')),
				call(api.GET('/finance-day'))
			]);
			choices = depositChoices(accounts);
			form.from = startingFrom(choices, fromAccountId, day.panels, accountId);
		} catch (e) {
			failure = e;
			return;
		}
		await tick();
		if (Object.keys(errors).length > 0) return void showErrors();
		formEl?.querySelector<HTMLElement>('input')?.focus();
	}

	const showErrors = () => showProblems(formEl, errors, (p) => (errors = p));
	const fields: Record<string, keyof DepositForm> = {
		amountCents: 'amount',
		fromAccountId: 'from'
	};

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const input = depositInput(form, exists);
		errors = 'errors' in input ? (input.errors as Record<string, string>) : {};
		if ('errors' in input) return void showErrors();
		const path = { params: { path: { accountId } } };
		busy = true;
		try {
			if ('set' in input) {
				await call(api.PUT('/accounts/{accountId}/savings-deposit', { ...path, body: input.set }));
			} else {
				// One that is gone already is removed too.
				await call(api.DELETE('/accounts/{accountId}/savings-deposit', path)).catch((err) => {
					if (!(err instanceof ApiError && err.status === 404)) throw err;
				});
			}
			await onsaved();
			if (late.shown()) ondone();
		} catch (err) {
			const unsaved = 'The Savings deposit could not be saved. Try again.';
			if (late.lost(err, unsaved)) return;
			const field = err instanceof ApiError ? fields[err.problem.field ?? ''] : undefined;
			errors = { [field ?? 'top']: problemText(err, unsaved) };
			void showErrors();
		} finally {
			busy = false;
		}
	}
</script>

{#if failure}
	<LoadFailed text="Your accounts could not be loaded." error={failure} onretry={load} />
{:else if !choices}
	<div class="loading" role="status" aria-label="Loading">
		<Skeleton />
		<Skeleton />
		<Skeleton />
	</div>
{:else}
	<form onsubmit={save} novalidate bind:this={formEl}>
		{#if errors.top}<p class="error" role="alert" data-problem tabindex="-1">{errors.top}</p>{/if}
		<Field
			label="Amount each finance day"
			unit="$"
			error={errors.amount}
			note={personName && !removes
				? `${personName} makes this deposit now. Saving makes it yours.`
				: undefined}
		>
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
		<Field label="From account" error={errors.from}>
			{#snippet input({ id, describedby, invalid })}
				<select
					{id}
					bind:value={form.from}
					disabled={choices!.length === 0}
					aria-describedby={describedby}
					aria-invalid={invalid}
				>
					{#if form.from === ''}
						<option value="">
							{choices!.length > 0 ? 'Choose an account' : 'No checking account yet'}
						</option>
					{/if}
					{#each choices! as a (a.id)}
						<option value={String(a.id)}>{a.shownName}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
		<div class="buttons">
			<Button variant="secondary" disabled={busy} onclick={ondone}>Cancel</Button>
			<Button type="submit" needsConnection disabled={busy}>
				{#if busy}{removes ? 'Removing' : 'Saving'}{:else}{removes
						? 'Remove deposit'
						: 'Save deposit'}{/if}
			</Button>
		</div>
	</form>
{/if}

<style>
	form,
	.loading {
		display: grid;
		gap: var(--space-3);
	}
	/* As tall as the form, so the popup does not grow once it loads. */
	.loading :global(.skeleton) {
		height: 44px;
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.error {
		margin: 0;
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
