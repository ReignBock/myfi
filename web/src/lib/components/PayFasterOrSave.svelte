<script lang="ts">
	import TagTip from './TagTip.svelte';
	import { onDestroy, untrack } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { exactDollars } from '#lib/expectedMatch.ts';
	import {
		comparisonChoices,
		comparisonText,
		differenceText,
		whatIfQuery,
		type WhatIfQuery
	} from '#lib/loan.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import Field from './Field.svelte';
	import Skeleton from './Skeleton.svelte';

	type LoanComparison = components['schemas']['LoanComparison'];
	type SavingsChoice = components['schemas']['SavingsChoice'];

	// Pay faster or save: an extra amount each month and a savings rate. The
	// values are a what-if and are not saved. onchange runs 300 ms after
	// typing stops, with the query the loan is loaded again with (empty when a
	// value does not parse, so no old answer stays on screen); the page
	// redraws the whole-loan chart from that answer. Both sides are money in
	// savings on the loan's current end date (baseEndOn). The rate starts at
	// the first savings account's rate; with two or more, a choice of account
	// fills it in. A typed rate is a what-if too.
	let {
		comparison,
		fastEndOn,
		baseEndOn,
		loading,
		error,
		choices,
		onchange
	}: {
		comparison: LoanComparison | undefined;
		/** The loan's end with the extra amount. */
		fastEndOn: string | undefined;
		baseEndOn: string | undefined;
		loading: boolean;
		error: string;
		/** The savings accounts with a rate, largest balance first. */
		choices: SavingsChoice[];
		onchange: (query: WhatIfQuery) => void;
	} = $props();

	let extra = $state('');
	const start = comparisonChoices(untrack(() => choices));
	const options = start.options;
	let account = $state(start.accountId);
	let rate = $state(start.rate);
	let errors = $state<Record<string, string>>({});
	let timer: ReturnType<typeof setTimeout> | undefined;

	function typed() {
		clearTimeout(timer);
		timer = setTimeout(() => {
			const r = whatIfQuery(extra, rate);
			if ('errors' in r) {
				errors = r.errors;
				onchange({});
				return;
			}
			errors = {};
			onchange(r.query);
		}, 300);
	}

	onDestroy(() => clearTimeout(timer));

	const parsed = $derived(whatIfQuery(extra, rate));
	const extraGiven = $derived('query' in parsed && parsed.query.extraCents != null);
</script>

<div class="stack">
	<div class="inputs">
		<Field label="Extra each month" unit="$" error={errors.extra}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="text"
					inputmode="decimal"
					bind:value={extra}
					oninput={typed}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		{#if options.length >= 2}
			<Field label="Savings account">
				{#snippet input({ id })}
					<select
						{id}
						bind:value={account}
						onchange={() => {
							rate = options.find((o) => o.accountId === account)?.rate ?? rate;
							typed();
						}}
					>
						{#each options as o (o.accountId)}
							<option value={o.accountId}>{o.label}</option>
						{/each}
					</select>
				{/snippet}
			</Field>
		{/if}
		<Field label="Savings rate (APY)" unit="%" error={errors.rate}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="text"
					inputmode="decimal"
					bind:value={rate}
					oninput={typed}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
	</div>

	{#if loading}
		<div class="stack" role="status" aria-label="Loading">
			<Skeleton class="line" />
			<Skeleton class="line" />
			<Skeleton class="line" />
		</div>
	{:else if error}
		<p class="error" role="alert">{error}</p>
	{:else if comparison && fastEndOn && baseEndOn}
		<div class="sides">
			<section aria-labelledby="fast-title">
				<h3 id="fast-title">Pay faster</h3>
				<p>
					{comparisonText(comparison, fastEndOn)}
					<TagTip tag="Estimate"><span class="tag">Estimate</span></TagTip>
				</p>
				<p>
					In savings by {formatDate(baseEndOn)}:
					<strong>{exactDollars(comparison.fastSideCents)}</strong>
					<TagTip tag="Estimate"><span class="tag">Estimate</span></TagTip>
				</p>
			</section>
			<section aria-labelledby="save-title">
				<h3 id="save-title">Save instead</h3>
				<p>
					Saving the extra amount each month at the savings rate, plus what the smaller last regular
					payment leaves over.
				</p>
				<p>
					In savings by {formatDate(baseEndOn)}:
					<strong>{exactDollars(comparison.saveSideCents)}</strong>
					<TagTip tag="Estimate"><span class="tag">Estimate</span></TagTip>
				</p>
			</section>
		</div>
		<p>
			<strong>{differenceText(comparison, baseEndOn)}</strong>
			<TagTip tag="Estimate"><span class="tag">Estimate</span></TagTip>
		</p>
		<p class="muted">
			Pay faster saves the whole freed payment once the loan is paid off. Taxes are not counted.
		</p>
	{:else if extraGiven}
		<p class="muted">
			The chart shows the loan with the extra amount. Enter a savings rate to compare.
		</p>
	{:else}
		<p class="muted">
			{options.length > 0
				? 'Enter an extra amount each month to compare. The rate comes from the savings account. Neither is saved.'
				: 'Enter an extra amount each month and a savings rate to compare. They are not saved.'}
		</p>
	{/if}
</div>

<style>
	p {
		margin: 0;
	}
	h3 {
		margin-bottom: var(--space-1);
		font-size: var(--text-sm);
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.line) {
		height: var(--space-4);
	}
	.inputs {
		display: grid;
		gap: var(--space-2);
	}
	.sides {
		display: grid;
		gap: var(--space-3);
	}
	.sides section {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		padding: var(--space-2);
		border: 1px solid var(--border);
		border-radius: var(--radius);
	}
	.muted {
		color: var(--muted);
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
	.tag {
		margin-left: var(--space-2);
		padding: 0 var(--space-2);
		border: 1px solid var(--attention);
		border-radius: var(--radius);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
		vertical-align: middle;
	}
	@media (min-width: 480px) {
		.inputs,
		.sides {
			grid-template-columns: 1fr 1fr;
		}
	}
</style>
