<script lang="ts">
	import HelpTip from './HelpTip.svelte';
	import { onDestroy, tick, untrack } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { moneyUnit } from '#lib/bills.ts';
	import { exactMoney } from '#lib/expectedMatch.ts';
	import {
		comparisonChoices,
		comparisonWinner,
		rateChoice,
		sliderDollars,
		sliderMaxDollars,
		soonerText,
		whatIfQuery,
		type WhatIfQuery
	} from '#lib/loan.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { formatMoney } from '#lib/overview.ts';
	import Field from './Field.svelte';
	import Skeleton from './Skeleton.svelte';

	type LoanComparison = components['schemas']['LoanComparison'];
	type SavingsChoice = components['schemas']['SavingsChoice'];

	// Pay faster or save: paying an extra amount each month on the loan, set
	// against saving it, on the day paying faster ends the loan (fastEndOn).
	// Each side's figure is its savings less what it still owes then. The
	// values are a what-if and are not saved.
	// onchange runs once the slider or typing settles, with the query the
	// loan is loaded again with (empty when a value does not parse, so no old
	// answer stays on screen); the page redraws the whole-loan chart from that
	// answer. The rate starts at the first savings account's rate; the
	// account list fills in an account's rate, and a typed rate reads as
	// Custom rate. While a new answer loads, the old one stays, dimmed.
	let {
		comparison,
		fastEndOn,
		baseEndOn,
		paymentCents,
		currency,
		loading,
		error,
		choices,
		onchange
	}: {
		comparison: LoanComparison | undefined;
		/** The loan's end with the extra amount. */
		fastEndOn: string | undefined;
		baseEndOn: string | undefined;
		/** The regular payment: the slider goes up to 10 times it. */
		paymentCents: number | undefined;
		/** The account's currency, such as USD. */
		currency: string;
		loading: boolean;
		error: string;
		/** The savings accounts with a rate, largest balance first. */
		choices: SavingsChoice[];
		onchange: (query: WhatIfQuery) => void;
	} = $props();

	let extra = $state('');
	const start = comparisonChoices(untrack(() => choices));
	const options = start.options;
	let account = $state<number | 'custom'>(start.accountId ?? 'custom');
	let rate = $state(start.rate);
	let rateInput = $state<HTMLInputElement>();
	let errors = $state<Record<string, string>>({});
	let timer: ReturnType<typeof setTimeout> | undefined;

	const max = $derived(sliderMaxDollars(paymentCents));
	const slid = $derived(sliderDollars(extra, max));

	function changed(wait = 300) {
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
		}, wait);
	}

	function slide(e: Event) {
		extra = `${(e.currentTarget as HTMLInputElement).valueAsNumber}.00`;
		changed(150);
	}

	async function pick() {
		if (account === 'custom') {
			await tick();
			rateInput?.select();
			return;
		}
		rate = options.find((o) => o.accountId === account)?.rate ?? rate;
		changed();
	}

	onDestroy(() => clearTimeout(timer));

	const shown = $derived(comparison && fastEndOn && baseEndOn ? comparison : undefined);
	const winner = $derived(shown ? comparisonWinner(shown) : undefined);
	const sooner = $derived(shown ? soonerText(shown) : null);
	const signed = (c: number) => `${c < 0 ? '-' : ''}${exactMoney(c, currency)}`;
</script>

<div class="stack">
	<div class="extra">
		<Field label="Extra each month" unit={moneyUnit(currency)} error={errors.extra}>
			{#snippet input({ id, describedby, invalid })}
				<input
					{id}
					type="text"
					inputmode="decimal"
					bind:value={extra}
					oninput={() => changed()}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
		<div class="slider">
			<input
				type="range"
				min="0"
				{max}
				step="5"
				value={slid}
				oninput={slide}
				aria-label="Slide the extra amount"
				aria-valuetext={exactMoney(Math.round(slid * 100), currency)}
			/>
			<span class="ends" aria-hidden="true">
				<span>{formatMoney(0, currency)}</span><span>{formatMoney(max * 100, currency)}</span>
			</span>
		</div>
	</div>
	<div class="rate">
		{#if options.length > 0}
			<Field
				label="Savings account"
				help={[
					{
						text: 'Used only for this comparison: its rate is what saving the extra would earn. No money moves.'
					}
				]}
			>
				{#snippet input({ id })}
					<select {id} bind:value={account} onchange={pick}>
						{#each options as o (o.accountId)}
							<option value={o.accountId}>{o.label}</option>
						{/each}
						<option value="custom">Custom rate</option>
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
					bind:this={rateInput}
					bind:value={rate}
					oninput={() => {
						account = rateChoice(rate, options, account === 'custom' ? null : account);
						changed();
					}}
					aria-describedby={describedby}
					aria-invalid={invalid}
				/>
			{/snippet}
		</Field>
	</div>

	{#if error}
		<p class="error" role="alert">{error}</p>
	{:else if shown && winner && fastEndOn}
		<div class={['versus', { updating: loading }]} aria-busy={loading}>
			<section class={{ win: winner.side === 'fast' }} aria-labelledby="fast-title">
				<div class="head">
					<h3 id="fast-title">Pay faster</h3>
					<HelpTip
						label="Pay faster"
						parts={[
							{
								text: 'The extra goes to the loan each month until it is paid off. On that day nothing is owed, and savings hold what the last, smaller payment left over. Taxes are not counted.'
							}
						]}
					/>
				</div>
				<p class="by">Savings less owed on {formatDate(fastEndOn)}</p>
				<p class="total">
					<strong>{signed(winner.fast)}</strong>
					{#if winner.side === 'fast'}<span class="more">
							{exactMoney(winner.byCents, currency)} more
						</span>{/if}
				</p>
				<dl>
					<div>
						<dt>Owed</dt>
						<dd>{exactMoney(0, currency)}</dd>
					</div>
					<div>
						<dt>In savings</dt>
						<dd>{exactMoney(shown.fastSavingsCents, currency)}</dd>
					</div>
					<div>
						<dt>Loan interest saved</dt>
						<dd>{exactMoney(shown.interestSavedCents, currency)}</dd>
					</div>
					<div>
						<dt>Sooner by</dt>
						<dd>{sooner ?? 'Same month'}</dd>
					</div>
				</dl>
			</section>
			<span class="vs" aria-hidden="true">vs</span>
			<section class={{ win: winner.side === 'save' }} aria-labelledby="save-title">
				<div class="head">
					<h3 id="save-title">Save instead</h3>
					<HelpTip
						label="Save instead"
						parts={[
							{
								text: 'The regular payment goes to the loan, and the extra goes to savings each month at the savings rate. Taxes are not counted.'
							}
						]}
					/>
				</div>
				<p class="by">Savings less owed on {formatDate(fastEndOn)}</p>
				<p class="total">
					<strong>{signed(winner.save)}</strong>
					{#if winner.side === 'save'}<span class="more">
							{exactMoney(winner.byCents, currency)} more
						</span>{/if}
				</p>
				<dl>
					<div>
						<dt>Owed</dt>
						<dd>{exactMoney(shown.saveOwedCents, currency)}</dd>
					</div>
					<div>
						<dt>In savings</dt>
						<dd>{exactMoney(shown.saveSavingsCents, currency)}</dd>
					</div>
					<div>
						<dt>Savings interest earned</dt>
						<dd>{exactMoney(shown.interestEarnedCents, currency)}</dd>
					</div>
					<div>
						<dt>Savings rate</dt>
						<dd>{rate.trim() ? `${rate.trim()}%` : ''}</dd>
					</div>
				</dl>
			</section>
		</div>
	{:else if loading}
		<div class="loading" role="status" aria-label="Loading">
			<Skeleton class="block" />
			<Skeleton class="block" />
		</div>
	{/if}
</div>

<style>
	p {
		margin: 0;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
		max-width: 960px;
	}
	.extra {
		display: grid;
		grid-template-columns: 12rem minmax(0, 1fr);
		align-items: end;
		gap: var(--space-4);
	}
	.slider {
		display: grid;
		gap: var(--space-1);
	}
	.slider input {
		width: 100%;
		height: 44px;
		margin: 0;
		accent-color: var(--accent);
	}
	.ends {
		display: flex;
		justify-content: space-between;
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.rate {
		display: grid;
		grid-template-columns: repeat(2, minmax(0, 1fr));
		align-items: end;
		gap: var(--space-4);
	}
	.versus {
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
		align-items: stretch;
		gap: var(--space-3);
		transition: opacity 150ms ease-out;
	}
	.versus.updating {
		opacity: 0.6;
	}
	.versus section {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		padding: var(--space-4);
		border: 1px solid var(--border);
		border-radius: var(--radius);
	}
	.versus section.win {
		border-color: var(--accent);
		box-shadow: inset 0 0 0 1px var(--accent);
	}
	.head {
		display: flex;
		align-items: center;
		gap: var(--space-1);
	}
	h3 {
		margin: 0;
		font-size: var(--text-md);
	}
	.by {
		margin-top: var(--space-2);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.total {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: var(--space-2);
	}
	.total strong {
		font-size: var(--text-xl);
		font-variant-numeric: tabular-nums;
	}
	.win .total strong {
		color: var(--accent);
	}
	.more {
		padding: 0 var(--space-2);
		border: 1px solid var(--accent);
		border-radius: var(--radius);
		color: var(--accent);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	dl {
		display: grid;
		gap: var(--space-1);
		margin: var(--space-3) 0 0;
		padding-top: var(--space-3);
		border-top: 1px solid var(--border);
	}
	dl div {
		display: flex;
		justify-content: space-between;
		gap: var(--space-3);
		font-size: var(--text-sm);
	}
	dt {
		color: var(--muted);
	}
	dd {
		margin: 0;
		font-variant-numeric: tabular-nums;
	}
	.vs {
		align-self: center;
		color: var(--muted);
		font-size: var(--text-sm);
		font-weight: 600;
	}
	.loading {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: var(--space-3);
	}
	.loading :global(.block) {
		height: 176px;
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
	@media (max-width: 640px) {
		.extra,
		.rate,
		.versus {
			grid-template-columns: minmax(0, 1fr);
		}
		.vs {
			justify-self: center;
		}
	}
</style>
