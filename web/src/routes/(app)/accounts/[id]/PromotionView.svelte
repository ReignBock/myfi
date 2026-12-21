<script lang="ts">
	import type { Snippet } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { promotionFigures, promotionTabs as tabs } from '#lib/accountFigures.ts';
	import DueTable from '#lib/components/DueTable.svelte';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';
	import PageTabs from '#lib/components/PageTabs.svelte';
	import PaymentsTable from '#lib/components/PaymentsTable.svelte';
	import PromoPlanCard from '#lib/components/PromoPlanCard.svelte';

	type Account = components['schemas']['Account'];
	type Details = components['schemas']['AccountDetails'];
	type Due = components['schemas']['Due'];
	type PaymentLink = components['schemas']['PaymentLink'];
	type PromoPlan = components['schemas']['PromoPlan'];
	type CoveragePayoff = components['schemas']['CoveragePayoff'];

	// A 0% promotion account (the page system design, 6.5): Owed, Ends, Pay
	// each month, and Savings cover when savings are tracked, the prompts,
	// then tabs: Transactions, Amounts due, Payments, Payoff plan.
	let {
		account,
		details,
		due,
		payments,
		plans,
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
		payments: PaymentLink[];
		plans: PromoPlan[];
		editable: boolean;
		today: string;
		tab: string;
		onchanged: () => Promise<void>;
		prompts: Snippet;
		transactions: Snippet;
	} = $props();

	const tabLabel = $derived(tabs.find((t) => t.id === tab)?.label ?? 'Transactions');
	const plan = $derived(plans.find((p) => p.promotionId == null) ?? plans[0]);

	// Whether savings cover this promotion's payoff; nothing while savings
	// are not tracked.
	let cover = $state<CoveragePayoff | undefined>();
	$effect(() => {
		const id = account.id;
		void due;
		call(api.GET('/savings-coverage'))
			.then((c) => {
				cover = c.ran
					? c.payoffs.find((p) => p.accountId === id && p.promotionId == null)
					: undefined;
			})
			.catch(() => (cover = undefined));
	});
</script>

<Figures>
	{#each promotionFigures(account, plan, due, cover) as f (f.label)}
		<Figure {...f} />
	{/each}
</Figures>
{@render prompts()}

<PageTabs label="Account views" {tabs} current={tab} />

<section class="panel" aria-label={tabLabel}>
	{#if tab === 'due'}
		<DueTable
			accountId={account.id}
			kind="promotion"
			{due}
			hasDetails={!!details}
			{editable}
			{today}
			{onchanged}
		/>
	{:else if tab === 'payments'}
		<PaymentsTable {payments} />
	{:else if tab === 'plan'}
		{#if plan}
			<PromoPlanCard {plan} {today} />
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
