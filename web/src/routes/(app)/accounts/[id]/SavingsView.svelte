<script lang="ts">
	import { onMount, type Snippet } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type { components } from '#lib/api/schema.d.ts';
	import { checkingFigures, savingsFigures, type FigureData } from '#lib/accountFigures.ts';
	import Field from '#lib/components/Field.svelte';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';
	import InterestChart from '#lib/components/InterestChart.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import PaysOffTable from '#lib/components/PaysOffTable.svelte';
	import Popup from '#lib/components/Popup.svelte';
	import Prompt from '#lib/components/Prompt.svelte';
	import SavingsDepositForm from '#lib/components/SavingsDepositForm.svelte';
	import SavingsRate from '#lib/components/SavingsRate.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { accountHref } from '#lib/hrefs.ts';
	import { exactMoney } from '#lib/money.ts';
	import { monthName } from '#lib/months.ts';
	import { checkReasonText } from '#lib/savings.ts';
	import { depositStopped } from '#lib/savingsDeposit.ts';

	type Account = components['schemas']['Account'];
	type Savings = components['schemas']['Savings'];
	type Coverage = components['schemas']['SavingsCoverage'];
	type FigureAction = { label: string; onclick: (e: MouseEvent) => void };

	// A savings account: Balance, Rate with
	// Change, the year's interest with By month, and the Savings deposit with
	// Change, then the prompts, the promotions it pays off and the
	// transactions. No tabs. Each Change opens its form in a popup; By month
	// opens the chart with its year picker and table. A rate check that
	// disagrees with the rate is a prompt, and so is a deposit that does not
	// count, with what makes it count. rateForm, from Overview's Update
	// the rate, opens the form when the page loads.
	let {
		account,
		savings,
		failure,
		coverage,
		coverageFailure,
		oncoverage,
		editable,
		today,
		rateForm,
		onsaved,
		onretry,
		onyear,
		onchanged,
		onsettings,
		prompts,
		transactions
	}: {
		account: Account;
		savings: Savings | null;
		failure: unknown;
		coverage: Coverage | 'loading' | undefined;
		coverageFailure: unknown;
		/** Loads the coverage again. */
		oncoverage: () => void;
		editable: boolean;
		today: string;
		rateForm: { rate: string; from: string; hint: string } | null;
		onsaved: () => Promise<void>;
		onretry: () => void;
		onyear: (year: number) => void;
		/** Reloads the page after the deposit changed. */
		onchanged: () => Promise<void>;
		/** Opens Account Settings. */
		onsettings: (e: MouseEvent) => void;
		prompts: Snippet;
		transactions: Snippet;
	} = $props();

	let ratePopup = $state<Popup>();
	let chartPopup = $state<Popup>();
	let depositPopup = $state<Popup>();
	let figures = $state<HTMLElement>();
	// Each popup's form mounts again on each open, so it starts fresh.
	let rateOpen = $state(false);
	let depositOpen = $state(false);
	let initial = $state<typeof rateForm>(null);

	function changeRate(from: HTMLElement, fill: typeof rateForm = null) {
		initial = fill;
		rateOpen = true;
		ratePopup?.open(from);
	}

	function changeDeposit(e: MouseEvent) {
		depositOpen = true;
		depositPopup?.open(e.currentTarget as HTMLElement);
	}

	const stopped = $derived(
		depositStopped(savings?.deposit, {
			currency: account.currency,
			hidden: account.hidden,
			editable
		})
	);
	const fixLabels = {
		'finance-days': 'Set finance days',
		deposit: 'Change',
		from: 'Open account',
		account: 'Open settings'
	};
	function fix(e: MouseEvent) {
		if (stopped?.fix === 'deposit') changeDeposit(e);
		else if (stopped?.fix === 'account') onsettings(e);
		else if (stopped?.fix === 'finance-days') void goto(resolve('/(app)/profile'));
		else if (savings?.deposit?.fromAccountId != null)
			void goto(accountHref(savings.deposit.fromAccountId));
	}

	const paysOff = $derived(
		coverage === 'loading'
			? []
			: (coverage?.accounts.find((a) => a.accountId === account.id)?.payoffs ?? [])
	);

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
			if (f.label === 'Savings deposit' && editable)
				return { ...f, action: { label: 'Change', onclick: changeDeposit } };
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
{#if stopped}
	<Prompt
		text={stopped.text}
		action={stopped.fix && fixLabels[stopped.fix]}
		popup={stopped.fix === 'deposit' || stopped.fix === 'account'}
		onclick={fix}
	/>
{/if}
{@render prompts()}
{#if coverageFailure}
	<LoadFailed
		text="The promotions it pays off could not be loaded."
		error={coverageFailure}
		onretry={oncoverage}
	/>
{:else if coverage === 'loading'}
	<div class="list" role="status" aria-label="Loading"><Skeleton class="pays-off" /></div>
{:else if paysOff.length > 0}
	<div class="list"><PaysOffTable payoffs={paysOff} /></div>
{/if}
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

<Popup bind:this={depositPopup} label="Savings deposit" onclose={() => (depositOpen = false)}>
	<div class="menu-body">
		<h2 class="popup-title">Savings deposit</h2>
		{#if depositOpen && savings}
			{const d = $derived(savings.deposit)}
			<SavingsDepositForm
				accountId={account.id}
				about={account.shownName}
				exists={!!d}
				amountCents={d?.amountCents}
				fromAccountId={d?.fromAccountId}
				personName={d && !d.mine ? d.person.name : undefined}
				onsaved={onchanged}
				ondone={() => depositPopup?.close()}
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
	/* As large as the heading of the transactions. */
	.list :global(h2) {
		font-size: var(--text-lg);
	}
	/* As tall as the heading and a table of one promotion. */
	.list :global(.pays-off) {
		height: 192px;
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
