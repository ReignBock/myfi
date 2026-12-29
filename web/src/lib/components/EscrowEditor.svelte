<script lang="ts">
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { moneyUnit } from '#lib/bills.ts';
	import { exactMoney } from '#lib/expectedMatch.ts';
	import { parseDollars } from '#lib/money.ts';
	import { lateAnswers } from '#lib/late.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type EscrowEntry = components['schemas']['EscrowEntry'];

	// A loan's escrow amounts, each from a payment date until the next one.
	// Edit rights add, replace (the same date) and remove amounts. onsaved
	// runs after a change, so the page reloads what escrow decides.
	let {
		accountId,
		about,
		currency,
		entries,
		editable,
		today,
		onsaved
	}: {
		accountId: number;
		/** The account's name, for what fails after the form is gone. */
		about: string;
		/** The account's currency, such as USD. */
		currency: string;
		entries: EscrowEntry[];
		editable: boolean;
		today: string;
		onsaved: () => Promise<void>;
	} = $props();

	// The date starts at today; a person may pick another.
	let fromOn = $derived(today);
	let amount = $state('');
	let errors = $state<Record<string, string>>({});
	const late = lateAnswers(() => about);
	let busy = $state<string | null>(null);

	const fields: Record<string, string> = { fromOn: 'fromOn', amountCents: 'amount' };

	const unsaved = 'The escrow could not be saved. Try again.';

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const errs: Record<string, string> = {};
		const on = fromOn;
		if (!on) errs.fromOn = 'Enter the first payment date it applies to.';
		const r = parseDollars(amount);
		if ('error' in r) errs.amount = r.error;
		errors = errs;
		if (Object.keys(errs).length > 0 || 'error' in r) return;
		busy = 'save';
		try {
			await call(
				api.PUT('/accounts/{accountId}/escrow/{fromOn}', {
					params: { path: { accountId, fromOn: on } },
					body: { amountCents: r.cents }
				})
			);
			amount = '';
			fromOn = today;
			await onsaved();
		} catch (err) {
			if (late.lost(err, unsaved)) return;
			const field = err instanceof ApiError ? fields[err.problem.field ?? ''] : undefined;
			const text = problemText(err, unsaved);
			errors = field ? { [field]: text } : { top: text };
		} finally {
			busy = null;
		}
	}

	async function remove(on: string) {
		if (busy) return;
		busy = on;
		errors = {};
		try {
			await call(
				api.DELETE('/accounts/{accountId}/escrow/{fromOn}', {
					params: { path: { accountId, fromOn: on } }
				})
			);
			await onsaved();
		} catch (err) {
			const kept = 'The escrow could not be removed. Try again.';
			if (!late.lost(err, kept)) errors = { top: problemText(err, kept) };
		} finally {
			busy = null;
		}
	}
</script>

{#if entries.length === 0}
	<p class="muted">No escrow.</p>
{:else}
	<ul>
		{#each entries as e (e.fromOn)}
			<li>
				<span>From {formatDate(e.fromOn)}</span>
				<span class="amount">
					{exactMoney(e.amountCents, currency)}
					{#if editable}
						<Button
							variant="secondary"
							needsConnection
							disabled={busy !== null}
							onclick={() => remove(e.fromOn)}
						>
							{busy === e.fromOn ? 'Removing' : 'Remove'}
							<span class="visually-hidden">escrow from {formatDate(e.fromOn)}</span>
						</Button>
					{/if}
				</span>
			</li>
		{/each}
	</ul>
{/if}

{#if editable}
	<form onsubmit={save} novalidate>
		<p class="muted">
			Enter the escrow part of each payment from the statement. A new amount from a later date keeps
			the earlier ones.
		</p>
		<Field label="From payment date" error={errors.fromOn}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="date"
					bind:value={fromOn}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		<Field label="Escrow each payment" unit={moneyUnit(currency)} error={errors.amount}>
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
		{#if errors.top}<p class="error" role="alert">{errors.top}</p>{/if}
		<div class="buttons">
			<Button type="submit" needsConnection disabled={busy !== null}>
				{busy === 'save' ? 'Saving' : 'Save escrow'}
			</Button>
		</div>
	</form>
{/if}

<style>
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	ul {
		margin: 0 0 var(--space-3);
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: var(--space-3);
		padding: var(--space-2) 0;
	}
	li + li {
		border-top: 1px solid var(--border);
	}
	.amount {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		white-space: nowrap;
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.buttons {
		display: flex;
		gap: var(--space-2);
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
