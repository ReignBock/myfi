<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { checkingFigures, savingsFigures, type FigureData } from '#lib/accountFigures.ts';
	import Field from '#lib/components/Field.svelte';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';
	import InterestChart from '#lib/components/InterestChart.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Popup from '#lib/components/Popup.svelte';
	import Prompt from '#lib/components/Prompt.svelte';
	import SavingsRate from '#lib/components/SavingsRate.svelte';
	import { exactMoney } from '#lib/expectedMatch.ts';
	import { monthName } from '#lib/months.ts';
	import { checkReasonText } from '#lib/savings.ts';

	type Account = components['schemas']['Account'];
	type Savings = components['schemas']['Savings'];
	type FigureAction = { label: string; onclick: (e: MouseEvent) => void };

	// A savings account: Balance, Rate with
	// Change, and the year's interest with By month, then the prompts and the
	// transactions. No tabs. Change opens the rate form in a popup; By month
	// opens the chart with its year picker and table. A rate check that
	// disagrees with the rate is a prompt. rateForm, from Overview's Update
	// the rate, opens the form when the page loads.
	let {
		account,
		savings,
		failure,
		editable,
		today,
		rateForm,
		onsaved,
		onretry,
		onyear,
		prompts,
		transactions
	}: {
		account: Account;
		savings: Savings | null;
		failure: unknown;
		editable: boolean;
		today: string;
		rateForm: { rate: string; from: string; hint: string } | null;
		onsaved: () => Promise<void>;
		onretry: () => void;
		onyear: (year: number) => void;
		prompts: Snippet;
		transactions: Snippet;
	} = $props();

	let ratePopup = $state<Popup>();
	let chartPopup = $state<Popup>();
	let figures = $state<HTMLElement>();
	// The popup's form mounts again on each open, so it starts fresh.
	let rateOpen = $state(false);
	let initial = $state<typeof rateForm>(null);

	function changeRate(from: HTMLElement, fill: typeof rateForm = null) {
		initial = fill;
		rateOpen = true;
		ratePopup?.open(from);
	}

	onMount(() => {
		if (!rateForm || !editable) return;
		// Wait for the figures, which show once the savings load.
		const stop = $effect.root(() => {
			$effect(() => {
				if (savings && figures) {
					changeRate(figures, rateForm);
					stop();
				}
			});
		});
		return stop;
	});

	const shown = $derived.by((): (FigureData & { action?: FigureAction })[] => {
		if (!savings) return checkingFigures(account).slice(0, 1);
		return savingsFigures(account, savings).map((f) => {
			if (f.label === 'Rate' && editable)
				return {
					...f,
					action: {
						label: 'Change',
						onclick: (e: MouseEvent) => changeRate(e.currentTarget as HTMLElement)
					}
				};
			if (f.label.startsWith('Interest in'))
				return {
					...f,
					action: {
						label: 'By month',
						onclick: (e: MouseEvent) => chartPopup?.open(e.currentTarget as HTMLElement)
					}
				};
			return f;
		});
	});

	const pending = $derived(savings?.months.find((m) => m.pending));
	const warning = $derived(savings?.check.ran && savings.check.differs);
</script>

<div bind:this={figures}>
	<Figures>
		{#each shown as f (f.label)}
			<Figure {...f} />
		{/each}
	</Figures>
</div>
{#if failure}
	<LoadFailed text="The rate and interest could not be loaded." error={failure} {onretry} />
{/if}
{#if savings && warning}
	<Prompt
		text={checkReasonText(savings.check)}
		action="Change"
		popup
		onclick={(e) => changeRate(e.currentTarget as HTMLElement)}
	/>
{/if}
{@render prompts()}
<section class="list" aria-labelledby="transactions-title">
	{@render transactions()}
</section>

<Popup bind:this={ratePopup} label="Rate" onclose={() => (rateOpen = false)}>
	<div class="menu-body">
		<h2 class="popup-title">Rate</h2>
		{#if rateOpen && savings}
			<SavingsRate
				about={account.shownName}
				view="form"
				accountId={account.id}
				rates={savings.rates}
				{editable}
				{today}
				{initial}
				{onsaved}
				ondone={() => ratePopup?.close()}
			/>
		{/if}
	</div>
</Popup>

<Popup bind:this={chartPopup} label="Interest by month" wide>
	<div class="menu-body">
		<h2 class="popup-title">Interest by month</h2>
		{#if savings}
			<div class="chart">
				{#if savings.years.length > 1}
					<Field label="Year">
						{#snippet input({ id })}
							<select
								{id}
								value={savings!.year}
								onchange={(e) => onyear(Number(e.currentTarget.value))}
							>
								{#each savings!.years as y (y)}
									<option value={y}>{y}</option>
								{/each}
							</select>
						{/snippet}
					</Field>
				{/if}
				<p>
					{savings.year}{today.startsWith(`${savings.year}-`) ? ' so far' : ''}:
					<strong>{exactMoney(savings.yearTotalCents, account.currency)}</strong>
					{#if pending}
						<span class="muted">
							{monthName(`${savings.year}-${String(pending.month).padStart(2, '0')}`)} not posted yet
						</span>
					{/if}
				</p>
				{#if savings.yearTotalCents === 0 && !pending}
					<p class="muted">No interest in {savings.year}.</p>
				{:else}
					<InterestChart months={savings.months} year={savings.year} currency={account.currency} />
				{/if}
			</div>
		{/if}
	</div>
</Popup>

<style>
	.list {
		display: grid;
		gap: var(--space-3);
		margin-top: var(--space-5);
		min-width: 0;
		overflow-x: auto;
	}
	h2 {
		margin: 0;
		font-size: var(--text-lg);
	}
	.chart {
		display: grid;
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
</style>
