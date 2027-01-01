<script lang="ts">
	import { untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { parsePercent } from '#lib/money.ts';
	import { formatApy, rateDateTaken, rateInput } from '#lib/savings.ts';
	import { lateAnswers } from '#lib/late.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type SavingsRate = components['schemas']['SavingsRate'];

	// A savings account's rate (an APY). view "form" is the form for a new
	// rate, in the Rate popup; initial fills it with the date and myFi's
	// estimate as a hint, as Update the rate on Overview does. view "history"
	// is a table of every rate row, newest first, with Edit and Remove. Edit
	// opens the same form in the row's place; a new date removes the old row
	// after the new one is saved, and a date another row has is refused.
	// onsaved runs after a change, so the page loads again.
	let {
		view,
		accountId,
		about,
		rates,
		editable,
		today,
		initial = null,
		onsaved,
		ondone
	}: {
		view: 'form' | 'history';
		accountId: number;
		/** The account's name, for what fails after the form is gone. */
		about: string;
		rates: SavingsRate[];
		editable: boolean;
		today: string;
		initial?: { rate: string; from: string; hint: string } | null;
		onsaved: () => Promise<void>;
		/** The form view's Cancel, and its save once done: the popup closes. */
		ondone?: () => void;
	} = $props();

	// The form is open on Change rate (null: a new row) or on the row being
	// edited (its date). Closed is undefined.
	let editing = $state<string | null | undefined>(undefined);
	let rate = $state('');
	let fromOn = $state('');
	let hint = $state('');
	let errors = $state<Record<string, string>>({});
	const late = lateAnswers(() => about);
	let busy = $state<string | null>(null);

	// The form view opens on a new row, filled from the address when Update
	// the rate on Overview led here.
	if (untrack(() => view === 'form' && editable))
		untrack(() => open(null, initial?.rate ?? '', initial?.from ?? today, initial?.hint ?? ''));

	function open(row: string | null, r: string, on: string, h = '') {
		editing = row;
		rate = r;
		fromOn = on;
		hint = h;
		errors = {};
	}

	const fields: Record<string, string> = { fromOn: 'fromOn', rateBp: 'rate' };

	const unsaved = 'The rate could not be saved. Try again.';

	async function save(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const errs: Record<string, string> = {};
		const on = fromOn;
		if (!on) errs.fromOn = 'Enter the date the rate took effect.';
		const r = parsePercent(rate);
		if ('error' in r) errs.rate = 'Enter a rate from 0% to 100%, like 4.10.';
		const was = editing ?? null;
		const taken = on ? rateDateTaken(rates, was, on) : null;
		if (taken) errs.fromOn = taken;
		errors = errs;
		if (Object.keys(errs).length > 0 || 'error' in r) return;
		busy = 'save';
		let saved = false;
		try {
			await call(
				api.PUT('/accounts/{accountId}/savings-rates/{fromOn}', {
					params: { path: { accountId, fromOn: on } },
					body: { rateBp: r.bp }
				})
			);
			saved = true;
			if (was && was !== on) {
				await call(
					api.DELETE('/accounts/{accountId}/savings-rates/{fromOn}', {
						params: { path: { accountId, fromOn: was } }
					})
				);
			}
			editing = undefined;
			await onsaved();
			if (view === 'form' && late.shown()) ondone?.();
		} catch (err) {
			if (saved) {
				// The new row is saved; only the old one is left. Show both.
				editing = undefined;
				const text = `The rate from ${formatDate(on)} is saved, but the rate from ${formatDate(was ?? on)} could not be removed. Remove it from the rate history.`;
				if (!late.said(text)) errors = { top: text };
				await onsaved().catch(() => {});
				return;
			}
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
				api.DELETE('/accounts/{accountId}/savings-rates/{fromOn}', {
					params: { path: { accountId, fromOn: on } }
				})
			);
			await onsaved();
		} catch (err) {
			const kept = 'The rate could not be removed. Try again.';
			if (!late.lost(err, kept)) errors = { top: problemText(err, kept) };
		} finally {
			busy = null;
		}
	}
</script>

{#snippet form()}
	<form onsubmit={save} novalidate>
		<Field label="Rate (APY)" unit="%" error={errors.rate}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="text"
					inputmode="decimal"
					bind:value={rate}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		{#if hint}<p class="muted hint">{hint}</p>{/if}
		<Field label="From" error={errors.fromOn}>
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
		<div class="buttons">
			<Button
				variant="secondary"
				disabled={busy !== null}
				onclick={() => {
					editing = undefined;
					if (view === 'form') ondone?.();
				}}
			>
				Cancel
			</Button>
			<Button type="submit" needsConnection disabled={busy !== null}>
				{busy === 'save' ? 'Saving' : 'Save rate'}
			</Button>
		</div>
	</form>
{/snippet}

{#if view === 'form'}
	{#if editable && editing === null}
		{@render form()}
	{/if}
	{#if errors.top}<p class="error" role="alert">{errors.top}</p>{/if}
{:else}
	{#if rates.length === 0}
		<p class="muted">No rate yet.</p>
	{:else}
		<table>
			<caption class="visually-hidden">Rate history</caption>
			<thead>
				<tr>
					<th scope="col">From</th>
					<th scope="col">Rate (APY)</th>
					{#if editable}<th scope="col"><span class="visually-hidden">Actions</span></th>{/if}
				</tr>
			</thead>
			<tbody>
				{#each rates as r (r.fromOn)}
					{#if editing === r.fromOn}
						<tr>
							<td colspan={editable ? 3 : 2}>{@render form()}</td>
						</tr>
					{:else}
						<tr>
							<th scope="row">{formatDate(r.fromOn)}</th>
							<td>{formatApy(r.rateBp)}</td>
							{#if editable}
								<td>
									<div class="buttons">
										<Button
											variant="secondary"
											disabled={busy !== null}
											onclick={() => open(r.fromOn, rateInput(r.rateBp), r.fromOn)}
										>
											Edit
											<span class="visually-hidden">the rate from {formatDate(r.fromOn)}</span>
										</Button>
										<Button
											variant="secondary"
											needsConnection
											disabled={busy !== null}
											onclick={() => remove(r.fromOn)}
										>
											{busy === r.fromOn ? 'Removing' : 'Remove'}
											<span class="visually-hidden">the rate from {formatDate(r.fromOn)}</span>
										</Button>
									</div>
								</td>
							{/if}
						</tr>
					{/if}
				{/each}
			</tbody>
		</table>
	{/if}
	{#if errors.top}<p class="error" role="alert">{errors.top}</p>{/if}
{/if}

<style>
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	/* The same table as Interest earned's, with the buttons at the right. */
	table {
		width: 100%;
		border-collapse: collapse;
		font-size: var(--text-sm);
	}
	th,
	td {
		padding: var(--space-2);
		border-bottom: 1px solid var(--border);
		text-align: left;
		vertical-align: middle;
		white-space: nowrap;
	}
	/* The form in an edited row wraps as usual. */
	td[colspan] {
		white-space: normal;
	}
	th[scope='row'] {
		font-weight: 400;
	}
	thead th {
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	td:last-child .buttons {
		flex-wrap: nowrap;
		justify-content: flex-end;
	}
	/* On a phone the cells and the buttons take less room, so Edit and
	   Remove stay on one line beside the date and the rate. */
	@media (max-width: 767px) {
		th,
		td {
			padding-right: var(--space-1);
			padding-left: var(--space-1);
		}
		td:last-child .buttons :global(button) {
			padding-right: var(--space-2);
			padding-left: var(--space-2);
		}
	}
	/* Narrower than any common phone, they stack instead of overflowing. */
	@media (max-width: 359px) {
		td:last-child .buttons {
			flex-wrap: wrap;
		}
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.error {
		margin-top: var(--space-2);
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
