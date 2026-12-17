<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Card from '#lib/components/Card.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { sinceQuery } from '#lib/account.ts';
	import { exactDollars } from '#lib/expectedMatch.ts';
	import { formatCents } from '#lib/money.ts';
	import {
		accountNote,
		attentionHref,
		attentionKey,
		balanceAccounts,
		balanceText,
		debtAmountText,
		debtNote,
		dueGroups,
		dueKey,
		dueStatus,
		hiddenAccounts,
		showViews,
		splitAttention,
		type View
	} from '#lib/overview.ts';
	import { dueWhen, warningText } from '#lib/promoPlan.ts';
	import {
		rateWarningDate,
		rateWarningShowsUpdate,
		rateWarningText,
		shortfallText
	} from '#lib/savings.ts';
	import { loadMe } from '#lib/session.ts';
	import { reviewText, transactionCount } from '#lib/suggestions.ts';
	import { setWaiting } from '#lib/waiting.svelte.ts';
	import { formatDateTime } from '#lib/dates.svelte.ts';

	type Overview = components['schemas']['Overview'];
	type Account = components['schemas']['Account'];
	type Attention = components['schemas']['Attention'];
	type DebtGroup = components['schemas']['DebtGroup'];

	// The current balance with the accounts, what is allocated on finance day, what
	// is left after it, and what needs attention, for one view: ours or mine. Every
	// sum comes from the server. Offline, the saved answer shows under the
	// offline banner.

	let { data }: { data: { view: View } } = $props();

	let overview = $state<Overview | null>(null);
	let failure = $state<unknown>(null);
	// Today in the person's zone, for the warning text once a payoff date has
	// passed. Unknown until /me loads.
	let today = $state<string | undefined>(undefined);

	const groups = $derived(overview ? dueGroups(overview.due, overview.financeDaysSet) : []);
	// Checking and savings, under Current balance.
	const cash = $derived(balanceAccounts(overview?.accounts ?? []));
	// Promotion warnings and the shortfall warning show first, above the
	// accounts; the other items stay at the end.
	const attn = $derived(splitAttention(overview?.attention ?? []));

	// The viewer's own hidden accounts. They count in no total and show only
	// in their own list, so the owner can open one and show it again.
	let hidden = $state<Account[]>([]);

	// Each load takes a number; an answer for an older load is dropped.
	let seq = 0;

	$effect(() => {
		const v = data.view;
		untrack(() => void load(v));
	});

	$effect(() => {
		void zone();
		void loadSuggestions();
	});

	async function zone() {
		try {
			const me = await loadMe();
			today = me.today;
		} catch {
			// Times then show in the device's time zone; the overview still loads.
		}
	}

	// A quiet load keeps what the page shows while it runs and when it fails.
	async function load(v: View, quiet = false) {
		const s = ++seq;
		if (!quiet) {
			overview = null;
			failure = null;
		}
		try {
			// The overview leaves hidden accounts out; the account list keeps the
			// viewer's own. When the list fails, the hidden ones just do not show.
			const [o, all] = await Promise.all([
				call(api.GET('/overview', { params: { query: { view: v } } })),
				call(api.GET('/accounts', { params: { query: { view: v } } })).catch(() => [])
			]);
			if (s === seq) {
				overview = o;
				hidden = hiddenAccounts(all);
			}
		} catch (err) {
			if (s === seq && !quiet) failure = err ?? new Error('The overview could not be loaded');
		}
	}

	// How many transactions wait in the suggestions. The Review button shows
	// once they are read; with none it is greyed out.
	let suggestions = $state(0);
	let suggestionsLoaded = $state(false);

	async function loadSuggestions() {
		try {
			const list = await call(api.GET('/suggestions'));
			suggestions = transactionCount(list);
			suggestionsLoaded = true;
			setWaiting(list);
		} catch {
			// The button stays hidden; the suggestions screen shows its own errors.
		}
	}

	// A promotion warning can be dismissed once the promotion has ended, and a
	// rate warning and the shortfall warning any time, for the person who
	// dismisses it only. dismissBusy holds the warning's key.
	let dismissBusy = $state<string | null>(null);
	let dismissError = $state<{ key: string; text: string } | null>(null);

	async function dismiss(item: Attention) {
		if (dismissBusy || item.accountId == null) return;
		const key = attentionKey(item);
		dismissBusy = key;
		dismissError = null;
		try {
			const path = { params: { path: { accountId: item.accountId } } };
			if (item.kind === 'shortfall') {
				await call(api.POST('/savings-coverage/dismiss'));
			} else if (item.kind === 'rate') {
				await call(
					api.POST('/accounts/{accountId}/rate-warning/dismiss', {
						...path,
						body: { transactionId: item.transactionId ?? 0 }
					})
				);
			} else {
				await call(
					api.POST('/accounts/{accountId}/promotion-warning/dismiss', {
						...path,
						body: item.promotionId != null ? { promotionId: item.promotionId } : {}
					})
				);
			}
			await load(data.view, true);
		} catch (err) {
			dismissError = {
				key,
				text: problemText(err, 'The warning could not be dismissed. Try again.')
			};
		} finally {
			dismissBusy = null;
		}
	}
</script>

<header class="top">
	<h1>Overview</h1>
	{#if showViews(data.view, overview?.accounts ?? null)}
		<nav class="views" aria-label="View">
			<a
				href={resolve('/(app)/overview?view=mine')}
				aria-current={data.view === 'mine' ? 'page' : undefined}
			>
				Personal
			</a>
			<a href={resolve('/(app)/overview')} aria-current={data.view === 'ours' ? 'page' : undefined}>
				Shared
			</a>
		</nav>
	{/if}
</header>

{#if suggestionsLoaded}
	<section class="suggestions-card" aria-labelledby="suggestions-title">
		<Card>
			<h2 id="suggestions-title">Suggestions</h2>
			{#if suggestions > 0}
				<ButtonLink variant="secondary" href={resolve('/(app)/suggestions')}>
					{reviewText(suggestions)}
				</ButtonLink>
			{:else}
				<Button variant="secondary" disabled>{reviewText(0)}</Button>
			{/if}
		</Card>
	</section>
{/if}

{#if failure}
	<Card>
		<LoadFailed
			text="The overview could not be loaded."
			error={failure}
			onretry={() => load(data.view)}
		/>
	</Card>
{:else if !overview}
	<div class="grid" role="status" aria-label="Loading">
		{#each [1, 2, 3] as n (n)}
			<Card>
				<div class="stack">
					<Skeleton class="short" />
					<Skeleton class="big" />
					<Skeleton class="line" />
					<Skeleton class="line" />
				</div>
			</Card>
		{/each}
	</div>
{:else if overview.accounts.length === 0}
	<div class="grid">
		{@render warnings(attn.warnings)}
		<Card>
			<div class="stack">
				<p>
					{#if hidden.length > 0}
						Every account you can see is hidden.
					{:else}
						{data.view === 'mine'
							? 'You have no accounts of your own yet.'
							: 'You have no accounts yet, and none are shared with you.'}
					{/if}
				</p>
				<p>
					<a href={resolve('/(app)/profile')}>Connect your bank in Profile.</a>
				</p>
				<p>
					<a href={resolve('/(app)/accounts/new')}>Add a manual account</a>
				</p>
			</div>
		</Card>
		{#if hidden.length > 0}
			<section aria-labelledby="accounts-title">
				<Card>
					<h2 id="accounts-title">Accounts</h2>
					{@render hiddenList()}
				</Card>
			</section>
		{/if}
		{@render attention(attn.others)}
	</div>
{:else}
	<div class="grid">
		{@render warnings(attn.warnings)}
		<section aria-labelledby="balance-title">
			<Card>
				<h2 id="balance-title">Current balance</h2>
				<p class="big">{formatCents(overview.cashCents)}</p>
				{@render accountList(cash)}
				{#if hidden.length > 0}{@render hiddenList()}{/if}
				<p class="add"><a href={resolve('/(app)/accounts/new')}>Add a manual account</a></p>
			</Card>
		</section>

		{@render debt(overview.criticalDebt, 'critical-title', 'Critical Debt')}
		{@render debt(overview.longTermDebt, 'longterm-title', 'Long Term Debt')}

		<section aria-labelledby="due-title">
			<Card>
				<h2 id="due-title">
					{#if overview.financeDaysSet}
						<a href={resolve('/(app)/finance-day')}>Allocated on finance day</a>
					{:else}
						Due by date
					{/if}
				</h2>
				{#if !overview.financeDaysSet}
					<p class="muted">
						<a href={resolve('/(app)/profile')}>Set your finance days</a> to see what to pay on each one.
					</p>
				{/if}
				{#if groups.length === 0}
					<p class="muted">Nothing is due.</p>
				{/if}
				{#each groups as g, i (g.title)}
					<h3 id="due-group-{i}">{g.title}</h3>
					<ul aria-labelledby="due-group-{i}">
						{#each g.items as d (dueKey(d))}
							<li>
								<span class="name">
									<a
										href="{resolve('/(app)/accounts/[id]', {
											id: String(d.accountId)
										})}{sinceQuery(d.sinceOn)}"
									>
										{d.accountName}
									</a>
									<span class="meta">{dueWhen(d)}</span>
								</span>
								<span class="amount">
									<span>{formatCents(d.amountCents)}</span>
									{#if d.predicted}<span class="tag">Predicted</span>{/if}
									<span class="meta" class:warn={d.overdue}>{dueStatus(d)}</span>
								</span>
							</li>
						{/each}
					</ul>
				{/each}
				<div class="left">
					<h3 id="left-title">Balance after allocation</h3>
					<p class="big">
						<span>{formatCents(overview.leftAfterCents)}</span>
						{#if overview.leftAfterPredicted}<span class="tag">Predicted</span>{/if}
					</p>
				</div>
			</Card>
		</section>

		{@render attention(attn.others)}
	</div>
{/if}

{#snippet accountList(items: Account[])}
	<ul>
		{#each items as a (a.id)}
			<li>
				<span class="name">
					<a href={resolve('/(app)/accounts/[id]', { id: String(a.id) })}>{a.shownName}</a>
					<span class="meta">{accountNote(a)}</span>
				</span>
				<span class="amount">
					<span>{balanceText(a)}</span>
					{#if a.predicted}<span class="tag">Predicted</span>{/if}
				</span>
			</li>
		{/each}
	</ul>
{/snippet}

<!-- A debt card: its total, then each card, loan and 0% promotion. A
     promotion inside a card opens the card. Not shown without rows. -->
{#snippet debt(group: DebtGroup, id: string, title: string)}
	{#if group.items.length > 0}
		<section aria-labelledby={id}>
			<Card>
				<h2 {id}>{title}</h2>
				<p class="big">
					<span>{formatCents(group.totalCents)}</span>
					{#if group.predicted}<span class="tag">Predicted</span>{/if}
				</p>
				<ul>
					{#each group.items as d (`${d.accountId} ${d.promotionId ?? ''}`)}
						<li>
							<span class="name">
								<a href={resolve('/(app)/accounts/[id]', { id: String(d.accountId) })}>{d.name}</a>
								<span class="meta">{debtNote(d)}</span>
							</span>
							<span class="amount">
								<span>{debtAmountText(d, overview?.accounts ?? [])}</span>
								{#if d.predicted}<span class="tag">Predicted</span>{/if}
							</span>
						</li>
					{/each}
				</ul>
			</Card>
		</section>
	{/if}
{/snippet}

<!-- The viewer's own hidden accounts, each opening the account, where
     "Show account" is. -->
{#snippet hiddenList()}
	<h3 id="hidden-title">Hidden</h3>
	<ul aria-labelledby="hidden-title">
		{#each hidden as a (a.id)}
			<li>
				<span class="name">
					<a href={resolve('/(app)/accounts/[id]', { id: String(a.id) })}>{a.shownName}</a>
					<span class="meta">{accountNote(a)}</span>
				</span>
				<span class="amount">
					<span>{balanceText(a)}</span>
					<span class="tag quiet">Hidden</span>
				</span>
			</li>
		{/each}
	</ul>
{/snippet}

<!-- The promotion warnings and then the shortfall warning, first on the page,
     above the accounts, so a 0% cutoff is impossible to overlook. Highlighted
     in the attention color. -->
{#snippet warnings(items: Overview['attention'])}
	{#if items.length > 0}
		<section class="warnings" aria-labelledby="warnings-title">
			<Card>
				<h2 id="warnings-title">0% promotion warnings</h2>
				<ul>
					{#each items as item (attentionKey(item))}
						{#if item.kind === 'shortfall'}
							{@render shortfall(item)}
						{:else}
							{@render promotion(item)}
						{/if}
					{/each}
				</ul>
			</Card>
		</section>
	{/if}
{/snippet}

<!-- The other items, after the accounts. Each opens its account, or Profile
     for a connection. -->
{#snippet attention(items: Overview['attention'])}
	{#if items.length > 0}
		<section aria-labelledby="attention-title">
			<Card>
				<h2 id="attention-title">Needs attention</h2>
				<ul>
					{#each items as item (attentionKey(item))}
						{@const target = attentionHref(item)}
						{#if item.kind === 'rate'}
							{@render rate(item)}
						{:else}
							<li>
								<span class="name">
									<a
										href={target.to === 'account'
											? resolve('/(app)/accounts/[id]', { id: String(target.id) })
											: resolve('/(app)/profile')}
									>
										{#if item.accountName}<strong>{item.accountName}</strong>{/if}
										{item.message}
									</a>
									<span class="meta">{formatDateTime(item.at)}</span>
								</span>
							</li>
						{/if}
					{/each}
				</ul>
			</Card>
		</section>
	{/if}
{/snippet}

<!-- A promotion warning: what to pay and by when, with the amount on the
     right. Dismiss shows only once the promotion has ended. -->
{#snippet promotion(item: Attention)}
	{@const key = attentionKey(item)}
	<li class="attention">
		<div class="line">
			<span class="name">
				<a href={resolve('/(app)/accounts/[id]', { id: String(item.accountId) })}>
					<strong>{item.promotionName ?? item.message}</strong>
					{#if item.accountName && item.accountName !== (item.promotionName ?? item.message)}
						on {item.accountName}
					{/if}
				</a>
				<span class="meta">{warningText(item, today)}</span>
			</span>
			<span class="amount">
				{#if item.amountUnknown}
					<span class="meta">Amount unknown</span>
				{:else}
					<span>{exactDollars(item.amountCents ?? 0)}</span>
					{#if item.predicted}<span class="tag">Predicted</span>{/if}
				{/if}
			</span>
		</div>
		{#if item.ended}
			<div class="buttons">
				<Button
					variant="secondary"
					needsConnection
					disabled={dismissBusy !== null}
					onclick={() => dismiss(item)}
				>
					{dismissBusy === key ? 'Dismissing' : 'Dismiss'}
				</Button>
			</div>
		{/if}
		{#if dismissError?.key === key}<p class="error" role="alert">{dismissError.text}</p>{/if}
	</li>
{/snippet}

<!-- The shortfall warning: savings fall short of a 0% payoff. It opens the
     savings account the server names, where the coverage list is, in every
     view. Each sentence is Predicted when it rests on an estimate. Dismiss
     hides it for the viewer only, until the total short grows, another payoff
     falls short, or savings cover every payoff again. -->
{#snippet shortfall(item: Attention)}
	{@const key = attentionKey(item)}
	{@const target = attentionHref(item)}
	{@const text = shortfallText(item)}
	<li class="attention">
		<span class="name">
			<a
				href={target.to === 'account'
					? resolve('/(app)/accounts/[id]', { id: String(target.id) })
					: resolve('/(app)/profile')}
			>
				{text.first}
			</a>
			{#if item.predicted}<span class="tag">Predicted</span>{/if}
			{#if text.all}
				{text.all}
				{#if item.totalShortPredicted}<span class="tag">Predicted</span>{/if}
			{/if}
		</span>
		<div class="buttons">
			<Button
				variant="secondary"
				needsConnection
				disabled={dismissBusy !== null}
				onclick={() => dismiss(item)}
			>
				{dismissBusy === key ? 'Dismissing' : 'Dismiss'}
			</Button>
		</div>
		{#if dismissError?.key === key}<p class="error" role="alert">{dismissError.text}</p>{/if}
	</li>
{/snippet}

<!-- A rate warning: the interest suggests the rate changed. Its rate is an
     estimate, and its date is the interest payment's day. Update the rate, for
     people with edit rights, opens Change rate on the period start with the
     estimate as a hint; Dismiss hides this interest payment's warning for
     the viewer only. -->
{#snippet rate(item: Attention)}
	{@const key = attentionKey(item)}
	{@const target = attentionHref(item)}
	{@const href =
		target.to === 'account'
			? `${resolve('/(app)/accounts/[id]', { id: String(target.id) })}${target.query ?? ''}`
			: resolve('/(app)/profile')}
	<li class="attention">
		<span class="name">
			<a href={resolve('/(app)/accounts/[id]', { id: String(item.accountId) })}>
				<strong>{item.accountName}</strong>
			</a>
			<span class="text">
				{rateWarningText(item)}
				<span class="tag">Estimate</span>
			</span>
			<span class="meta">{rateWarningDate(item)}</span>
		</span>
		<div class="buttons">
			{#if rateWarningShowsUpdate(item)}
				<ButtonLink variant="secondary" {href}>Update the rate</ButtonLink>
			{/if}
			<Button
				variant="secondary"
				needsConnection
				disabled={dismissBusy !== null}
				onclick={() => dismiss(item)}
			>
				{dismissBusy === key ? 'Dismissing' : 'Dismiss'}
			</Button>
		</div>
		{#if dismissError?.key === key}<p class="error" role="alert">{dismissError.text}</p>{/if}
	</li>
{/snippet}

<style>
	p {
		margin: 0;
	}
	.top {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: var(--space-3);
		margin-bottom: var(--space-3);
	}
	.top h1 {
		font-size: var(--text-md);
	}
	.views {
		display: flex;
		gap: var(--space-1);
	}
	.views a {
		padding: var(--space-2) var(--space-3);
		border-radius: var(--radius);
		color: var(--muted);
		text-decoration: none;
		font-size: var(--text-sm);
	}
	.views a[aria-current='page'] {
		background: var(--accent);
		color: var(--on-accent);
		font-weight: 600;
	}
	/* As wide as its button, not the page. */
	.suggestions-card {
		display: block;
		width: fit-content;
		margin-bottom: var(--space-3);
	}
	.suggestions-card h2 {
		margin: 0 0 var(--space-2);
	}
	.muted,
	.meta {
		color: var(--muted);
	}
	.meta {
		display: block;
		font-size: var(--text-xs);
		font-weight: 400;
	}
	.warn {
		color: var(--attention);
	}
	.warnings :global(.card) {
		border-color: var(--attention);
	}
	.grid {
		display: grid;
		gap: var(--space-3);
		align-items: start;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.short) {
		width: 40%;
	}
	.stack :global(.big) {
		height: var(--space-5);
	}
	.stack :global(.line) {
		height: var(--space-5);
	}
	h2 {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
	}
	h3 {
		margin: var(--space-3) 0 var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.big {
		margin-bottom: var(--space-2);
		font-size: var(--text-xl);
		font-weight: 700;
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-3);
		padding: var(--space-2) 0;
	}
	li + li {
		border-top: 1px solid var(--border);
	}
	.name {
		font-weight: 600;
	}
	.amount {
		text-align: right;
		white-space: nowrap;
	}
	.tag {
		margin-left: var(--space-2);
		padding: 0 var(--space-2);
		border: 1px solid var(--attention);
		border-radius: var(--radius);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.tag.quiet {
		border-color: var(--border);
		color: var(--muted);
	}
	li.attention {
		display: block;
		padding-left: var(--space-2);
		border-left: 4px solid var(--attention);
	}
	.text {
		display: block;
		font-weight: 400;
	}
	.line {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-3);
	}
	.buttons {
		display: flex;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
	.error {
		margin-top: var(--space-2);
		color: var(--attention);
		font-size: var(--text-sm);
	}
	/* Balance after allocation closes the due card, under a line. */
	.left {
		margin-top: var(--space-3);
		padding-top: var(--space-2);
		border-top: 1px solid var(--border);
	}
	.left .big {
		margin-bottom: 0;
	}
	.add {
		margin-top: var(--space-2);
		font-size: var(--text-sm);
	}
	.big .tag {
		vertical-align: middle;
	}
	@media (min-width: 768px) {
		.top h1 {
			font-size: var(--text-lg);
		}
	}
	@media (min-width: 1024px) {
		.grid {
			grid-template-columns: 1fr 1fr;
		}
	}
	@media (min-width: 1600px) {
		.grid {
			grid-template-columns: repeat(3, 1fr);
		}
	}
</style>
