<script lang="ts">
	import { tick } from 'svelte';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import type { HelpPart } from '#lib/account.ts';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import {
		billRows,
		dueNote,
		leftToPayThisMonth,
		olderBills,
		otherCurrencies,
		overdueTotal,
		paidSteps,
		plusCurrencies,
		splitText,
		statusText,
		statusWords,
		stoppedBills,
		type BillRow,
		type BillSummary,
		type PaidMonth
	} from '#lib/bills.ts';
	import BillsTabs from '#lib/components/BillsTabs.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import Popup from '#lib/components/Popup.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import StepArrow from '#lib/components/StepArrow.svelte';
	import ViewSwitch from '#lib/components/ViewSwitch.svelte';
	import WordTag from '#lib/components/WordTag.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { formatCents } from '#lib/money.ts';
	import { isMonth, monthLabel } from '#lib/months.ts';
	import { formatMoney } from '#lib/overview.ts';
	import { loadMe } from '#lib/session.ts';

	// Upcoming has every bill the person can see, one row each, on its oldest unpaid due
	// date. Paid (?view=paid) has the paid due dates of one month (&month=).
	let { data }: { data: { groups: { id: number; name: string }[]; groupsError: unknown } } =
		$props();

	let bills = $state.raw<BillSummary[] | null>(null);
	let hasAccounts = $state(true);
	let failure = $state<unknown>(null);

	const view = $derived(page.url.searchParams.get('view') === 'paid' ? 'paid' : 'upcoming');
	const askedMonth = $derived.by(() => {
		const month = page.url.searchParams.get('month');
		return isMonth(month) ? month : null;
	});
	let paid = $state.raw<PaidMonth | null>(null);
	let paidFailure = $state<unknown>(null);
	/** The first and last month to step to, known once a month has loaded. */
	let span = $state.raw<{ first: string; last: string } | null>(null);
	const month = $derived(askedMonth ?? paid?.month ?? null);
	const steps = $derived(month && span ? paidSteps(month, span.first, span.last) : {});

	$effect(() => {
		void load();
	});

	$effect(() => {
		if (view === 'paid') void loadPaid(askedMonth);
		// An answer for a month left meanwhile is dropped.
		return () => paidSeq++;
	});

	let paidSeq = 0;
	async function loadPaid(asked: string | null) {
		const s = ++paidSeq;
		paid = null;
		paidFailure = null;
		try {
			const answer = await call(
				api.GET('/bills/paid', { params: { query: asked ? { month: asked } : {} } })
			);
			if (s !== paidSeq) return;
			paid = answer;
			span = { first: answer.firstMonth, last: answer.lastMonth };
		} catch (e) {
			if (s !== paidSeq) return;
			// An address can name a month from before those the Paid view has.
			if (asked && e instanceof ApiError && e.status === 422) {
				void goto(resolve('/(app)/bills?view=paid'), { replace: true, reset: false });
				return;
			}
			paidFailure = e ?? new Error('The paid bills could not be loaded');
		}
	}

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
	/** The lists in the menu that have a bill. */
	const lists = $derived(
		[
			{ name: 'Stopped bills', day: 'Stopped', bills: stoppedBills(bills ?? []) },
			{ name: 'Older bills', day: 'Due', bills: olderBills(bills ?? []) }
		].filter((l) => l.bills.length > 0)
	);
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

	const paidHelp: HelpPart[] = [
		{
			text: 'What the bills due in this month came to, with loan and promotion payments. A split bill counts in full.'
		}
	];
	const cardHelp: HelpPart[] = [
		{ text: 'Not part of Bills paid, because it can include bills charged to the card.' }
	];

	let popup = $state<Popup>();
	let menuButton = $state<HTMLButtonElement>();
	/** The name of the open list, or null for the menu. */
	let listName = $state<string | null>(null);
	const openList = $derived(lists.find((l) => l.name === listName));

	async function openPanel(name: string | null) {
		listName = name;
		await tick();
		if (menuButton) popup?.open(menuButton);
	}

	const monthHref = (m: string | undefined) => m && resolve(`/(app)/bills?view=paid&month=${m}`);
	const billHref = (id: number) => resolve('/(app)/bills/[id]', { id: String(id) });

	// A click anywhere on a row opens its bill, as its name does.
	function rowClick(e: MouseEvent, href: string) {
		if ((e.target as Element).closest('a, button')) return;
		if (window.getSelection()?.toString()) return;
		// eslint-disable-next-line svelte/no-navigation-without-resolve -- the caller resolves href
		void goto(href);
	}

	function status(r: BillRow): string {
		if (r.status === null) return 'Nothing due';
		return statusText(r.status, r.paidCents, r.currency, r.overdueSince);
	}
</script>

{#snippet upcomingTable(list: BillRow[])}
	{const sources = $derived(list.some((r) => r.paidFrom))}
	{const amounts = $derived(list.some((r) => r.amountCents != null))}
	<table class="data">
		<thead>
			<tr>
				<th scope="col">Bill</th>
				<th scope="col" class="wide">Due</th>
				{#if amounts}<th scope="col" class="amt">
						<span class="wide">Expected</span><span class="phone"> Amount </span>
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
				<tr onclick={(e) => rowClick(e, billHref(r.id))}>
					<td class="desc">
						<a href={billHref(r.id)}>{r.name}</a>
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

{#snippet paidTable(list: PaidMonth['bills'])}
	<table class="data">
		<thead>
			<tr>
				<th scope="col" class="wide">Due</th>
				<th scope="col">Bill</th>
				<th scope="col" class="amt">Paid</th>
				<th scope="col" class="wide">Split</th>
			</tr>
		</thead>
		<tbody>
			{#each list as d, i (i)}
				{const payment = $derived(d.paymentNumber ? `&payment=${d.paymentNumber}` : '')}
				{const href = $derived(`${billHref(d.billId)}?due=${d.scheduledOn}${payment}`)}
				{const split = $derived(d.split ? splitText(d.split) : '')}
				<tr onclick={(e) => rowClick(e, href)}>
					<td class="date wide">{formatDate(d.dueOn)}</td>
					<td class="desc">
						<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- billHref resolves it -->
						<a {href}>{d.name}</a>
						{#if dueNote(d)}<span class="note">{dueNote(d)}</span>{/if}
						{#if d.status === 'handled'}<span class="note">{statusWords.handled}</span>{/if}
						<span class="phone lines">
							<span>{formatDate(d.dueOn)}</span>
							{#if split}<span>{split}</span>{/if}
						</span>
					</td>
					<td class="amt">
						{#if d.paidCents != null}
							{#if d.predicted}<WordTag tag="Estimate" before />{/if}{formatMoney(
								d.paidCents,
								d.currency
							)}
						{/if}
					</td>
					<td class="wide">{split}</td>
				</tr>
			{/each}
		</tbody>
	</table>
{/snippet}

{#snippet add()}
	<ButtonLink href={resolve('/(app)/add')}>Add bill</ButtonLink>
{/snippet}

{#snippet actions()}
	<ViewSwitch
		current={view}
		views={[
			{ id: 'upcoming', label: 'Upcoming', href: resolve('/(app)/bills') },
			{ id: 'paid', label: 'Paid', href: resolve('/(app)/bills?view=paid') }
		]}
	/>
	{@render add()}
	{#if lists.length > 0}
		<button
			type="button"
			class="menu-button"
			bind:this={menuButton}
			aria-label="Bills menu"
			aria-haspopup="dialog"
			onclick={() => void openPanel(null)}
		>
			<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
				<path d="M4 6h16M4 12h16M4 18h16" stroke="currentColor" stroke-width="2" />
			</svg>
		</button>
	{/if}
{/snippet}

{#snippet loading()}
	<div class="stack" role="status" aria-label="Loading">
		<Skeleton class="figures" />
		{#each [1, 2, 3, 4] as n (n)}<Skeleton class="line" />{/each}
	</div>
{/snippet}

<BillsTabs current="bills" />
<Page title="Bills" actions={bills && bills.length > 0 ? actions : undefined}>
	{#if failure != null}
		<LoadFailed text="The bills could not be loaded." error={failure} onretry={load} />
	{:else if bills === null}
		{@render loading()}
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
	{:else if view === 'paid'}
		<nav class="months" aria-label="Month" data-sveltekit-reset="false">
			<StepArrow
				to="earlier"
				href={monthHref(steps.earlier)}
				label="Earlier month, {monthLabel(steps.earlier ?? '')}"
				title={monthLabel(steps.earlier ?? '')}
			/>
			<h2 aria-live="polite">{month ? monthLabel(month) : ''}</h2>
			<StepArrow
				to="later"
				href={monthHref(steps.later)}
				label="Later month, {monthLabel(steps.later ?? '')}"
				title={monthLabel(steps.later ?? '')}
			/>
		</nav>
		{#if paidFailure != null}
			<LoadFailed
				text="The paid bills could not be loaded."
				error={paidFailure}
				onretry={() => loadPaid(askedMonth)}
			/>
		{:else if paid === null}
			{@render loading()}
		{:else if paid.bills.length === 0}
			<p class="muted">No paid bills in {monthLabel(paid.month)}.</p>
		{:else}
			<Figures>
				<Figure
					label="Bills paid"
					value={formatCents(paid.billsPaid.totalCents)}
					note={plusCurrencies(paid.billsPaid.otherCurrencies)}
					help={paidHelp}
				/>
				{#if paid.cardPayments}
					<Figure
						label="Card payments"
						value={formatCents(paid.cardPayments.totalCents)}
						note={plusCurrencies(paid.cardPayments.otherCurrencies)}
						help={cardHelp}
					/>
				{/if}
			</Figures>
			<div class="list">{@render paidTable(paid.bills)}</div>
		{/if}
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
		{#if rows.length > 0}
			<div class="list">{@render upcomingTable(rows)}</div>
		{:else}
			<p class="muted">Every bill is paid or stopped.</p>
		{/if}
	{/if}
	<Popup
		bind:this={popup}
		label={openList?.name ?? 'Bills menu'}
		heading={openList ? undefined : 'Bills'}
	>
		{#if !openList}
			<ul class="menu-list">
				{#each lists as l (l.name)}
					<li>
						<button type="button" onclick={() => void openPanel(l.name)}>{l.name}</button>
					</li>
				{/each}
			</ul>
		{:else}
			<div class="menu-body">
				<h2 class="popup-title">{openList.name}</h2>
				<table class="data">
					<thead>
						<tr><th scope="col">Bill</th><th scope="col">{openList.day}</th></tr>
					</thead>
					<tbody>
						{#each openList.bills as b (b.id)}
							<tr onclick={(e) => rowClick(e, billHref(b.id))}>
								<td class="desc"><a href={billHref(b.id)}>{b.name}</a></td>
								<td class="date">{formatDate(b.on)}</td>
							</tr>
						{/each}
					</tbody>
				</table>
			</div>
		{/if}
	</Popup>
</Page>

<style>
	p {
		margin: 0;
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
	.months {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		margin-bottom: var(--space-3);
	}
	/* As wide as the longest month, so the arrows keep their place. */
	.months h2 {
		min-width: 10.5rem;
		font-size: var(--text-lg);
		font-weight: 600;
		text-align: center;
	}
	/* The table's own heading row already keeps clear of the title. */
	.popup-title {
		margin-bottom: 0;
	}
	table.data td.desc .note {
		display: block;
		margin-left: 0;
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.muted {
		padding: var(--space-4) 0;
		color: var(--muted);
	}
	tbody tr {
		cursor: pointer;
	}
	td {
		overflow-wrap: anywhere;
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
	/* A small screen beside the sidebar has no room for the columns either. */
	@media (max-width: 1023px) {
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
