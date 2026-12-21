<script lang="ts">
	import type { Snippet } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { cardFigures, cardTabs } from '#lib/accountFigures.ts';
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

	// A credit card (the page system design, 6.4): Owed, Next due and Paid
	// from, the prompts, then tabs: Transactions, Amounts due, Payments, and
	// Promotions when the card carries 0% promotions.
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

	const promos = $derived(plans.filter((p) => p.promotionId != null));
	const tabs = $derived(cardTabs(promos.length > 0));
	const tabLabel = $derived(tabs.find((t) => t.id === tab)?.label ?? 'Transactions');

	// The name of the account it is paid from; one the person cannot see
	// reads as not set.
	let paidFrom = $state<string | undefined>();
	$effect(() => {
		const id = details?.paidFromAccountId;
		paidFrom = undefined;
		if (id == null) return;
		call(api.GET('/accounts'))
			.then((list) => (paidFrom = list.find((a) => a.id === id)?.shownName))
			.catch(() => {});
	});
</script>

<Figures>
	{#each cardFigures(account, due, paidFrom) as f (f.label)}
		<Figure {...f} />
	{/each}
</Figures>
{@render prompts()}

<PageTabs label="Account views" {tabs} current={tab} />

<section class="panel" aria-label={tabLabel}>
	{#if tab === 'due'}
		<DueTable
			accountId={account.id}
			kind="card"
			{due}
			hasDetails={!!details}
			{editable}
			{today}
			{onchanged}
		/>
	{:else if tab === 'payments'}
		<PaymentsTable {payments} />
	{:else if tab === 'promotions' && promos.length > 0}
		{#each promos as p (p.promotionId)}
			<PromoPlanCard plan={p} {today} named />
		{/each}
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
</style>
