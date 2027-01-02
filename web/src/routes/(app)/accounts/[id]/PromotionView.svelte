<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { promotionFigures, promotionTabs as tabs } from '#lib/accountFigures.ts';
	import DueTable from '#lib/components/DueTable.svelte';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import PageTabs from '#lib/components/PageTabs.svelte';
	import PromoPlanCard from '#lib/components/PromoPlanCard.svelte';
	import { coverFigure } from '#lib/savingsDeposit.ts';

	type Account = components['schemas']['Account'];
	type Details = components['schemas']['AccountDetails'];
	type Due = components['schemas']['Due'];
	type PromoPlan = components['schemas']['PromoPlan'];
	type Coverage = components['schemas']['SavingsCoverage'];

	// A 0% promotion account: Owed, Ends, Pay
	// each month, and Savings cover when it has a payoff account, the prompts,
	// then tabs: Transactions, Amounts due, Payoff plan.
	let {
		account,
		details,
		due,
		plans,
		coverage,
		coverageFailure,
		oncoverage,
		editable,
		today,
		tab,
		onchanged,
		prompts,
		transactions
	}: {
		account: Account;
		details: Details | undefined;
		due: Due[];
		plans: PromoPlan[];
		coverage: Coverage | 'loading' | undefined;
		coverageFailure: unknown;
		/** Loads the coverage again. */
		oncoverage: () => void;
		editable: boolean;
		today: string;
		tab: string;
		onchanged: () => Promise<void>;
		prompts: Snippet;
		transactions: Snippet;
	} = $props();

	const tabLabel = $derived(tabs.find((t) => t.id === tab)?.label ?? 'Transactions');
	const plan = $derived(plans.find((p) => p.promotionId == null) ?? plans[0]);
	const cover = $derived(plan && coverFigure(plan, coverage));
</script>

<Figures>
	{#each promotionFigures(account, plan, due, cover) as f (f.label)}
		<Figure {...f} />
	{/each}
</Figures>
{#if coverageFailure}
	<LoadFailed
		text="Savings cover could not be loaded."
		error={coverageFailure}
		onretry={oncoverage}
	/>
{/if}
{@render prompts()}

<PageTabs label="Account views" {tabs} current={tab} />

<section class="panel" aria-label={tabLabel}>
	{#if tab === 'due'}
		<DueTable
			accountId={account.id}
			kind="promotion"
			currency={account.currency}
			{due}
			hasDetails={!!details}
			{editable}
			{today}
			{onchanged}
		/>
	{:else if tab === 'plan'}
		{#if plan}
			<PromoPlanCard {plan} {today} currency={account.currency} />
		{:else}
			<p class="muted">Add the details to see the payoff plan.</p>
		{/if}
	{:else}
		{@render transactions()}
	{/if}
</section>

<style>
	.panel {
		display: grid;
		gap: var(--space-4);
		padding-top: var(--space-4);
		min-width: 0;
		overflow-x: auto;
	}
	.muted {
		margin: 0;
		color: var(--muted);
	}
</style>
