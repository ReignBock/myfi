<script lang="ts">
	import TagTip from '#lib/components/TagTip.svelte';
	import { untrack, type Snippet } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { loanFigures, loanTabs as tabs } from '#lib/accountFigures.ts';
	import DueTable from '#lib/components/DueTable.svelte';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import LoanSchedule from '#lib/components/LoanSchedule.svelte';
	import PageTabs from '#lib/components/PageTabs.svelte';
	import PayFasterOrSave from '#lib/components/PayFasterOrSave.svelte';
	import PaymentSplitBar from '#lib/components/PaymentSplitBar.svelte';
	import PaymentsTable from '#lib/components/PaymentsTable.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { exactDollars } from '#lib/expectedMatch.ts';
	import type { WhatIfQuery } from '#lib/loan.ts';

	type Loan = components['schemas']['Loan'];
	type Details = components['schemas']['AccountDetails'];
	type Due = components['schemas']['Due'];
	type PaymentLink = components['schemas']['PaymentLink'];

	// A loan's screen under its header (the page system design, 6.3): the
	// key figures, the latest payment's split, then the tabs. Transactions is
	// the page's list, passed in. Pay faster or save loads the loan again
	// with the typed extra and rate; nothing is saved.
	let {
		accountId,
		loan,
		loanError,
		details,
		due,
		payments,
		editable,
		today,
		tab,
		onchanged,
		onretry,
		prompts,
		transactions
	}: {
		accountId: number;
		loan: Loan | undefined;
		loanError: unknown;
		details: Details | undefined;
		due: Due[];
		payments: PaymentLink[];
		editable: boolean;
		today: string;
		tab: string;
		onchanged: () => Promise<void>;
		onretry: () => void;
		prompts: Snippet;
		transactions: Snippet;
	} = $props();

	const tabLabel = $derived(tabs.find((t) => t.id === tab)?.label ?? 'Transactions');

	const past = $derived((loan?.payments ?? []).filter((p) => !p.future));
	const latest = $derived(past.findLast((p) => p.paidCents > 0));

	let whatIfQuery = $state<WhatIfQuery>({});
	let whatIfLoan = $state<Loan | null>(null);
	let whatIfBusy = $state(false);
	let whatIfError = $state('');
	let whatIfSeq = 0;

	// A loan loaded again (after an escrow change, say) works out the
	// what-if again.
	$effect(() => {
		if (loan) untrack(() => whatIfQuery.extraCents != null && void loadWhatIf(whatIfQuery));
	});

	async function loadWhatIf(query: WhatIfQuery) {
		const s = ++whatIfSeq;
		whatIfQuery = query;
		whatIfError = '';
		if (query.extraCents == null) {
			whatIfLoan = null;
			whatIfBusy = false;
			return;
		}
		whatIfBusy = true;
		try {
			const l = await call(
				api.GET('/accounts/{accountId}/loan', { params: { path: { accountId }, query } })
			);
			if (s === whatIfSeq) whatIfLoan = l;
		} catch (e) {
			if (s !== whatIfSeq) return;
			whatIfLoan = null;
			whatIfError = problemText(e, 'The comparison could not be worked out. Try again.');
		} finally {
			if (s === whatIfSeq) whatIfBusy = false;
		}
	}
</script>

{#if loan && details}
	<Figures>
		{#each loanFigures(loan, details) as f (f.label)}
			<Figure {...f} />
		{/each}
	</Figures>
	{#if latest}
		<section class="latest" aria-label="Latest payment, {formatDate(latest.on)}">
			<p>
				<span class="muted">Latest payment, {formatDate(latest.on)}</span>
				<strong>{exactDollars(latest.paidCents)}</strong>
				{#if latest.estimated}<TagTip tag="Estimate"><span class="tag">Estimate</span></TagTip>{/if}
			</p>
			<PaymentSplitBar split={latest} legend />
		</section>
	{/if}
{:else if details && loanError}
	<LoadFailed text="The loan could not be loaded." error={loanError} {onretry} />
{/if}

{@render prompts()}

<PageTabs label="Account views" {tabs} current={tab} />

<section class="panel" aria-label={tabLabel}>
	{#if tab === 'due'}
		<DueTable {accountId} kind="loan" {due} hasDetails={!!details} {editable} {today} {onchanged} />
	{:else if tab === 'payments'}
		<PaymentsTable {payments} />
	{:else if tab === 'schedule' || tab === 'compare'}
		{#if !loan}
			<p class="muted">Add the details to see the whole loan.</p>
		{:else if loan.neverPaid}
			<p class="muted">At this payment the loan is never paid off.</p>
		{:else if tab === 'schedule'}
			<LoanSchedule payments={loan.payments} withTable />
		{:else}
			<PayFasterOrSave
				comparison={whatIfLoan?.comparison}
				fastEndOn={whatIfLoan?.endOn}
				baseEndOn={loan.endOn}
				loading={whatIfBusy}
				error={whatIfError}
				choices={loan.savingsChoices}
				onchange={loadWhatIf}
			/>
			{#if whatIfBusy}
				<p class="muted" role="status">Updating the chart.</p>
			{:else if whatIfLoan && whatIfQuery.extraCents != null}
				<p class="muted">With {exactDollars(whatIfQuery.extraCents)} extra each month.</p>
			{/if}
			<div class:updating={whatIfBusy} aria-busy={whatIfBusy}>
				<LoanSchedule payments={(whatIfLoan ?? loan).payments} />
			</div>
		{/if}
	{:else}
		{@render transactions()}
	{/if}
</section>

<style>
	.latest {
		display: grid;
		gap: var(--space-2);
		margin-top: var(--space-4);
	}
	.latest p {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		gap: var(--space-2);
		margin: 0;
	}
	.muted {
		margin: 0;
		color: var(--muted);
	}
	.tag {
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.panel {
		display: grid;
		gap: var(--space-3);
		padding-top: var(--space-4);
		min-width: 0;
		overflow-x: auto;
	}
	.updating {
		opacity: 0.5;
	}
</style>
