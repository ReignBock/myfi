<script lang="ts">
	import type { Snippet } from 'svelte';
	import type { components } from '#lib/api/schema.d.ts';
	import { cardFigures, cardTabs } from '#lib/accountFigures.ts';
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
	type PaymentLink = components['schemas']['PaymentLink'];
	type PromoPlan = components['schemas']['PromoPlan'];
	type Promotion = components['schemas']['Promotion'];
	type Coverage = components['schemas']['SavingsCoverage'];

	// A credit card: Owed, Next due and Last
	// payment, the prompts, then tabs: Transactions, Amounts due, and
	// Promotions when the card carries 0% promotions. Linked payments show
	// in Transactions.
	let {
		account,
		details,
		due,
		payments,
		plans,
		promotions,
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
		payments: PaymentLink[];
		plans: PromoPlan[];
		promotions: Promotion[];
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

	const promos = $derived(plans.filter((p) => p.promotionId != null));
	const tabs = $derived(cardTabs(promos.length > 0));
	const tabLabel = $derived(tabs.find((t) => t.id === tab)?.label ?? 'Transactions');
</script>

<Figures>
	{#each cardFigures(account, due, payments) as f (f.label)}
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
			currency={account.currency}
			{due}
			hasDetails={!!details}
			{editable}
			{today}
			{onchanged}
		/>
	{:else if tab === 'promotions' && promos.length > 0}
		{#if coverageFailure}
			<LoadFailed
				text="Savings cover could not be loaded."
				error={coverageFailure}
				onretry={oncoverage}
			/>
		{/if}
		<div class="promos">
			{#each promos as p (p.promotionId)}
				<PromoPlanCard
					plan={p}
					{today}
					currency={account.currency}
					named
					promotion={promotions.find((x) => x.id === p.promotionId)}
					cover={coverFigure(p, coverage)}
					accountId={account.id}
					{editable}
					onsaved={onchanged}
				/>
			{/each}
		</div>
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
	/* Each promotion is a section with a divider before the next (page
	   system 5.8); two columns at 1600px and up. */
	.promos {
		display: grid;
		grid-template-columns: minmax(0, 560px);
		column-gap: var(--space-5);
	}
	.promos > :global(section + section) {
		margin-top: var(--space-4);
		padding-top: var(--space-4);
		border-top: 1px solid var(--border);
	}
	@media (min-width: 1600px) {
		.promos {
			grid-template-columns: repeat(2, minmax(0, 1fr));
			column-gap: calc(2 * var(--space-5));
		}
		/* The two columns fill the page's width evenly. */
		.promos > :global(section) {
			max-width: none;
		}
		/* A rule midway between the columns, as between stacked promotions. */
		.promos > :global(section:nth-child(even)) {
			margin-left: calc(-1 * var(--space-5));
			padding-left: var(--space-5);
			border-left: 1px solid var(--border);
		}
		.promos > :global(section:nth-child(2)) {
			margin-top: 0;
			padding-top: 0;
			border-top: 0;
		}
	}
</style>
