<script lang="ts">
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type { HelpPart } from '#lib/account.ts';
	import { api, call } from '#lib/api/client.ts';
	import { billNotice } from '#lib/billNotice.svelte.ts';
	import {
		billRows,
		leftToPayThisMonth,
		otherCurrencies,
		overdueTotal,
		statusText,
		type BillRow,
		type BillSummary
	} from '#lib/bills.ts';
	import BillsTabs from '#lib/components/BillsTabs.svelte';
	import Button from '#lib/components/Button.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import Section from '#lib/components/Section.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import WordTag from '#lib/components/WordTag.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { formatCents } from '#lib/money.ts';
	import { formatMoney } from '#lib/overview.ts';
	import { loadMe } from '#lib/session.ts';

	// Every bill the person can see, one row each, on its oldest unpaid due date.
	let { data }: { data: { groups: { id: number; name: string }[]; groupsError: unknown } } =
		$props();

	let bills = $state.raw<BillSummary[] | null>(null);
	let hasAccounts = $state(true);
	let failure = $state<unknown>(null);
	let showPast = $state(false);

	// Said once: the next visit starts without it.
	const notice = billNotice.text;
	billNotice.text = '';

	$effect(() => {
		void load();
	});

	async function load() {
		failure = null;
		try {
			const [list, accounts] = await Promise.all([
				call(api.GET('/bills')),
				call(api.GET('/accounts')).catch(() => null),
				// /me sets how dates show. The list still loads without it.
				loadMe().catch(() => null)
			]);
			hasAccounts = accounts === null || accounts.length > 0;
			bills = list;
		} catch (e) {
			failure = e ?? new Error('The bills could not be loaded');
		}
	}

	const rows = $derived(billRows(bills ?? []));
	const leftElsewhere = $derived(otherCurrencies(bills ?? [], 'leftThisMonthCents'));
	const overdueElsewhere = $derived(otherCurrencies(bills ?? [], 'overdueCents'));

	const leftHelp: HelpPart[] = [
		{
			text: 'What is not paid yet and due by the end of this month, with everything overdue. A split bill counts in full.'
		}
	];
	const overdueHelp: HelpPart[] = [
		{ text: 'What is left to pay of the due dates that have passed.' }
	];

	// A click anywhere on a row opens its bill, as its name does.
	function rowClick(e: MouseEvent, r: BillRow) {
		if ((e.target as Element).closest('a, button')) return;
		if (window.getSelection()?.toString()) return;
		void goto(resolve('/(app)/bills/[id]', { id: String(r.id) }));
	}

	function status(r: BillRow): string {
		if (r.stopped) return 'Stopped';
		if (r.status === null) return 'Nothing due';
		return statusText(r.status, r.paidCents, r.currency);
	}
</script>

{#snippet table(list: BillRow[], past: boolean)}
	{const sources = $derived(list.some((r) => r.paidFrom))}
	{const amounts = $derived(list.some((r) => r.amountCents != null))}
	<table class="data">
		<thead>
			<tr>
				<th scope="col">Bill</th>
				<th scope="col" class="wide">Due</th>
				{#if amounts}<th scope="col" class="amt">
						<span class="wide">{past ? 'Amount' : 'Expected'}</span><span class="phone">
							Amount
						</span>
					</th>{/if}
				{#if sources}<th scope="col" class="wide">Paid from</th>{/if}
				<th scope="col" class="wide">Split</th>
				<th scope="col" class="wide">Status</th>
			</tr>
		</thead>
		<tbody>
			{#each list as r (r.id)}
				{const stands = $derived(status(r))}
				{const late = $derived(r.status === 'overdue')}
				{const many = $derived(r.overdueCount > 1 ? `${r.overdueCount} due dates` : '')}
				<tr onclick={(e) => rowClick(e, r)}>
					<td class="desc">
						<a href={resolve('/(app)/bills/[id]', { id: String(r.id) })}>{r.name}</a>
						<span class="phone lines">
							<span>
								{#if r.dueOn}{formatDate(r.dueOn)},{/if}
								<span class={{ late }}>{stands}{many ? `, ${many}` : ''}</span>
							</span>
							{#if r.split}<span>{r.split}</span>{/if}
						</span>
					</td>
					<td class="date wide">{r.dueOn ? formatDate(r.dueOn) : ''}</td>
					{#if amounts}<td class="amt">
							{#if r.amountCents != null}
								{#if r.predicted}<WordTag tag="Estimate" before />{/if}{formatMoney(
									r.amountCents,
									r.currency
								)}
							{/if}
						</td>{/if}
					{#if sources}<td class="wide">{r.paidFrom}</td>{/if}
					<td class="wide">{r.split}</td>
					<td class={['wide', { late }]}>
						{stands}{#if many}<span class="many">{many}</span>{/if}
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
{/snippet}

{#snippet add()}
	<ButtonLink href={resolve('/(app)/add')}>Add bill</ButtonLink>
{/snippet}

<BillsTabs current="bills" />
<Page title="Bills" actions={bills && bills.length > 0 ? add : undefined}>
	{#if notice}<p class="notice" role="status">{notice}</p>{/if}

	{#if failure != null}
		<LoadFailed text="The bills could not be loaded." error={failure} onretry={load} />
	{:else if bills === null}
		<div class="stack" role="status" aria-label="Loading">
			<Skeleton class="figures" />
			{#each [1, 2, 3, 4] as n (n)}<Skeleton class="line" />{/each}
		</div>
	{:else if bills.length === 0}
		<div class="empty">
			{#if hasAccounts}
				<p>
					Add what you pay on a schedule, such as rent or a phone bill. myFi then shows when each is
					due and whether it is paid.
				</p>
				<div class="buttons">{@render add()}</div>
			{:else}
				<p>Add a bill you share with others, or connect your accounts first.</p>
				<div class="buttons">
					{#if data.groups.length === 0 && !data.groupsError}
						<ButtonLink href={resolve('/(app)/groups/new')}>Create a group</ButtonLink>
						<ButtonLink variant="secondary" href={resolve('/(app)/add')}>Add bill</ButtonLink>
					{:else}
						{@render add()}
					{/if}
					<ButtonLink variant="secondary" href={resolve('/(app)/accounts')}>Accounts</ButtonLink>
				</div>
			{/if}
		</div>
	{:else}
		<Figures>
			<Figure
				label="Left to pay this month"
				value={formatCents(leftToPayThisMonth(bills))}
				note={leftElsewhere}
				help={leftHelp}
			/>
			<Figure
				label="Overdue"
				value={formatCents(overdueTotal(bills))}
				note={overdueElsewhere}
				overdue={overdueTotal(bills) > 0 || overdueElsewhere != null}
				help={overdueHelp}
			/>
		</Figures>
		{#if rows.current.length > 0}
			<div class="list">{@render table(rows.current, false)}</div>
		{:else}
			<p class="muted">Every bill is paid or stopped.</p>
		{/if}
		{#if rows.past.length > 0}
			<Section title="Past bills" id="past-title">
				{#snippet actions()}
					<Button variant="secondary" expanded={showPast} onclick={() => (showPast = !showPast)}>
						{showPast ? 'Hide' : `Show ${rows.past.length}`}
					</Button>
				{/snippet}
				{#if showPast}{@render table(rows.past, true)}{/if}
			</Section>
		{/if}
	{/if}
</Page>

<style>
	p {
		margin: 0;
	}
	.notice {
		margin-bottom: var(--space-3);
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
	}
	.stack {
		display: grid;
		gap: var(--space-3);
	}
	.stack :global(.figures) {
		height: 80px;
	}
	.stack :global(.line) {
		height: var(--space-5);
	}
	.empty {
		display: grid;
		gap: var(--space-3);
		max-width: 480px;
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.list {
		padding: var(--space-3) 0;
	}
	.muted {
		padding: var(--space-4) 0;
		color: var(--muted);
	}
	tbody tr {
		cursor: pointer;
	}
	.late {
		color: var(--attention);
		font-weight: 600;
	}
	.many {
		display: block;
		font-size: var(--text-xs);
		font-weight: 400;
	}
	.phone {
		display: none;
	}
	.lines {
		color: var(--muted);
		font-size: var(--text-xs);
	}
	@media (max-width: 767px) {
		.wide {
			display: none;
		}
		.phone {
			display: inline;
		}
		.lines {
			display: grid;
			gap: var(--space-1);
			margin-top: var(--space-1);
		}
		tbody td {
			vertical-align: top;
		}
		/* A tap anywhere on the row opens it. The link alone is 24px tall, the least for a target. */
		td.desc a {
			display: inline-flex;
			align-items: center;
			min-height: var(--space-4);
		}
	}
</style>
