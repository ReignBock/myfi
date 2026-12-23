<script lang="ts">
	import TagTip from '#lib/components/TagTip.svelte';
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';
	import Page from '#lib/components/Page.svelte';
	import Prompt from '#lib/components/Prompt.svelte';
	import { overviewFigures } from '#lib/accountFigures.ts';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { sinceQuery } from '#lib/account.ts';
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
	import { reviewText, transactionCount, waitingText } from '#lib/suggestions.ts';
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
	// Each figure's label opens its table, or the finance day screen.
	const figureLinks = $derived([
		'#cash',
		overview?.financeDaysSet ? resolve('/(app)/finance-day') : '#due',
		'#due',
		'#critical',
		'#longterm'
	]);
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

<Page
	title="Overview"
	actions={showViews(data.view, overview?.accounts ?? null) ? views : undefined}
>
	{#if failure}
		<LoadFailed
			text="The overview could not be loaded."
			error={failure}
			onretry={() => load(data.view)}
		/>
	{:else if !overview}
		<div class="stack" role="status" aria-label="Loading">
			<Skeleton class="big" />
			{#each [1, 2, 3] as n (n)}
				<Skeleton class="line" />
			{/each}
		</div>
	{:else}
		{#if overview.accounts.length > 0}
			<Figures>
				{#each overviewFigures(overview) as f, i (f.label)}
					<Figure {...f} href={figureLinks[i]} />
				{/each}
			</Figures>
		{/if}

		<div class="prompts">
			{#if suggestionsLoaded}
				<section aria-label="Suggestions">
					<Prompt quiet={suggestions === 0}>
						{#snippet body()}
							<p>
								{waitingText(suggestions)}
							</p>
						{/snippet}
						{#snippet actions()}
							{#if suggestions > 0}
								<ButtonLink variant="secondary" href={resolve('/(app)/suggestions')}>
									{reviewText(suggestions)}
								</ButtonLink>
							{:else}
								<Button variant="secondary" disabled>{reviewText(0)}</Button>
							{/if}
						{/snippet}
					</Prompt>
				</section>
			{/if}
			{#if attn.warnings.length > 0}
				<section class="prompts" aria-label="0% promotion warnings">
					{#each attn.warnings as item (attentionKey(item))}
						{#if item.kind === 'shortfall'}
							{@render shortfall(item)}
						{:else}
							{@render promotion(item)}
						{/if}
					{/each}
				</section>
			{/if}
			{#if attn.others.length > 0}
				<section class="prompts" aria-label="Needs attention">
					{#each attn.others as item (attentionKey(item))}
						{#if item.kind === 'rate'}
							{@render rate(item)}
						{:else}
							{@render other(item)}
						{/if}
					{/each}
				</section>
			{/if}
		</div>

		{#if overview.accounts.length === 0}
			<div class="empty">
				<p>
					{#if hidden.length > 0}
						Every account you can see is hidden.
					{:else}
						{data.view === 'mine'
							? 'You have no accounts of your own yet.'
							: 'You have no accounts yet, and none are shared with you.'}
					{/if}
				</p>
				<div class="starts">
					<ButtonLink href={resolve('/(app)/profile')}>Connect your bank in Profile</ButtonLink>
					<ButtonLink variant="secondary" href={resolve('/(app)/accounts/new')}>
						Add a manual account
					</ButtonLink>
				</div>
			</div>
			{#if hidden.length > 0}
				<div class="tables">
					<section aria-labelledby="cash-title">
						<table class="data">
							<thead><tr><th scope="col" id="cash-title" colspan="2">Accounts</th></tr></thead>
							<tbody>{@render hiddenRows()}</tbody>
						</table>
					</section>
				</div>
			{/if}
		{:else}
			<div class="tables">
				<section id="cash" aria-labelledby="cash-title">
					<table class="data">
						<thead>
							<tr>
								<th scope="col" id="cash-title">Current balance</th>
								<th scope="col" class="amt">{formatCents(overview.cashCents)}</th>
							</tr>
						</thead>
						<tbody>
							{#each cash as a (a.id)}
								<tr>
									<td class="desc">
										<a href={resolve('/(app)/accounts/[id]', { id: String(a.id) })}>
											{a.shownName}
										</a><span class="note">{accountNote(a)}</span>
									</td>
									<td class="amt">
										<span>{balanceText(a)}</span>{#if a.predicted}<TagTip tag="Estimate">
												<span class="tag">Estimate</span>
											</TagTip>{/if}
									</td>
								</tr>
							{/each}
							{@render hiddenRows()}
						</tbody>
					</table>
				</section>

				{@render debt(overview.criticalDebt, 'critical', 'Critical Debt')}
				{@render debt(overview.longTermDebt, 'longterm', 'Long Term Debt')}

				<section id="due" aria-labelledby="due-title">
					<table class="data">
						<thead>
							<tr>
								<th scope="col" id="due-title" colspan="2">
									{#if overview.financeDaysSet}
										<a href={resolve('/(app)/finance-day')}>Allocated on finance day</a>
									{:else}
										Due by date
									{/if}
								</th>
								<th scope="col" class="amt">
									{formatCents(overview.cashCents - overview.leftAfterCents)}
								</th>
							</tr>
						</thead>
						{#if groups.length === 0}
							<tbody><tr><td colspan="3" class="muted">Nothing is due.</td></tr></tbody>
						{/if}
						{#each groups as g, i (g.title)}
							<tbody aria-labelledby="due-group-{i}">
								<tr class="group">
									<th scope="colgroup" colspan="3" id="due-group-{i}">{g.title}</th>
								</tr>
								{#each g.items as d (dueKey(d))}
									<tr>
										<td class="desc">
											<a
												href="{resolve('/(app)/accounts/[id]', {
													id: String(d.accountId)
												})}{sinceQuery(d.sinceOn)}"
											>
												{d.accountName}
											</a><span class="note">{dueWhen(d)}</span>
										</td>
										<td class:warn={d.overdue} class="status">{dueStatus(d)}</td>
										<td class="amt">
											<span>{formatCents(d.amountCents)}</span>{#if d.predicted}<TagTip
													tag="Estimate"
												>
													<span class="tag">Estimate</span>
												</TagTip>{/if}
										</td>
									</tr>
								{/each}
							</tbody>
						{/each}
						<tfoot>
							<tr>
								<th scope="row" colspan="2" id="left-title">Balance after allocation</th>
								<td class="amt">
									<span>
										{formatCents(overview.leftAfterCents)}
									</span>{#if overview.leftAfterPredicted}<TagTip tag="Estimate">
											<span class="tag">Estimate</span>
										</TagTip>{/if}
								</td>
							</tr>
						</tfoot>
					</table>
				</section>
			</div>
		{/if}
	{/if}
</Page>

{#snippet views()}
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
{/snippet}

<!-- The viewer's own hidden accounts, each opening the account, where
     "Show account" is. -->
{#snippet hiddenRows()}
	{#each hidden as a (a.id)}
		<tr>
			<td class="desc">
				<a href={resolve('/(app)/accounts/[id]', { id: String(a.id) })}>{a.shownName}</a><span
					class="note"
				>
					{accountNote(a)}
				</span>
			</td>
			<td class="amt"><span>{balanceText(a)}</span><span class="tag quiet">Hidden</span></td>
		</tr>
	{/each}
{/snippet}

<!-- A debt table: its total in the heading, then each card, loan and 0%
     promotion. A promotion inside a card opens the card. Not shown without
     rows. -->
{#snippet debt(group: DebtGroup, id: string, title: string)}
	{#if group.items.length > 0}
		<section {id} aria-labelledby="{id}-title">
			<table class="data">
				<thead>
					<tr>
						<th scope="col" id="{id}-title">{title}</th>
						<th scope="col" class="amt">
							{formatCents(-group.totalCents)}{#if group.predicted}<TagTip tag="Estimate">
									<span class="tag">Estimate</span>
								</TagTip>{/if}
						</th>
					</tr>
				</thead>
				<tbody>
					{#each group.items as d (`${d.accountId} ${d.promotionId ?? ''}`)}
						<tr>
							<td class="desc">
								<a href={resolve('/(app)/accounts/[id]', { id: String(d.accountId) })}>
									{d.name}
								</a><span class="note">{debtNote(d)}</span>
							</td>
							<td class="amt">
								<span>{debtAmountText(d, overview?.accounts ?? [])}</span>{#if d.predicted}<TagTip
										tag="Estimate"
									>
										<span class="tag">Estimate</span>
									</TagTip>{/if}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		</section>
	{/if}
{/snippet}

<!-- A promotion warning: what to pay and by when, with the amount. Dismiss
     shows only once the promotion has ended. -->
{#snippet promotion(item: Attention)}
	{@const key = attentionKey(item)}
	<Prompt>
		{#snippet body()}
			<p>
				<a href={resolve('/(app)/accounts/[id]', { id: String(item.accountId) })}>
					<strong>
						{item.promotionName ?? item.message}
					</strong>{#if item.accountName && item.accountName !== (item.promotionName ?? item.message)}{` on ${item.accountName}`}{/if}
				</a>:
				{warningText(item, today)}
				{#if !item.amountUnknown && item.predicted}<TagTip tag="Estimate">
						<span class="tag">Estimate</span>
					</TagTip>{/if}
			</p>
			{#if dismissError?.key === key}<p class="error" role="alert">{dismissError.text}</p>{/if}
		{/snippet}
		{#snippet actions()}
			{#if item.ended}
				<Button
					variant="secondary"
					needsConnection
					disabled={dismissBusy !== null}
					onclick={() => dismiss(item)}
				>
					{dismissBusy === key ? 'Dismissing' : 'Dismiss'}
				</Button>
			{:else}
				<ButtonLink
					variant="secondary"
					href={resolve('/(app)/accounts/[id]', { id: String(item.accountId) })}
				>
					Open
				</ButtonLink>
			{/if}
		{/snippet}
	</Prompt>
{/snippet}

<!-- The shortfall warning: savings fall short of a 0% payoff. It opens the
     savings account the server names, in every view. Each sentence is
     Estimate when it rests on a prediction. Dismiss hides it for the viewer
     only, until the total short grows, another payoff falls short, or
     savings cover every payoff again. -->
{#snippet shortfall(item: Attention)}
	{@const key = attentionKey(item)}
	{@const target = attentionHref(item)}
	{@const text = shortfallText(item)}
	<Prompt>
		{#snippet body()}
			<p>
				<a
					href={target.to === 'account'
						? resolve('/(app)/accounts/[id]', { id: String(target.id) })
						: resolve('/(app)/profile')}
				>
					{text.first}
				</a>
				{#if item.predicted}<TagTip tag="Estimate"><span class="tag">Estimate</span></TagTip>{/if}
				{#if text.all}
					{text.all}
					{#if item.totalShortPredicted}<TagTip tag="Estimate">
							<span class="tag">Estimate</span>
						</TagTip>{/if}
				{/if}
			</p>
			{#if dismissError?.key === key}<p class="error" role="alert">{dismissError.text}</p>{/if}
		{/snippet}
		{#snippet actions()}
			<Button
				variant="secondary"
				needsConnection
				disabled={dismissBusy !== null}
				onclick={() => dismiss(item)}
			>
				{dismissBusy === key ? 'Dismissing' : 'Dismiss'}
			</Button>
		{/snippet}
	</Prompt>
{/snippet}

<!-- A rate warning: the interest suggests the rate changed. Its rate is an
     estimate, and its date is the interest payment's day. Update the rate, for
     people with edit rights, opens the rate form on the period start with the
     estimate as a hint; Dismiss hides this interest payment's warning for
     the viewer only. -->
{#snippet rate(item: Attention)}
	{@const key = attentionKey(item)}
	{@const target = attentionHref(item)}
	{@const href =
		target.to === 'account'
			? `${resolve('/(app)/accounts/[id]', { id: String(target.id) })}${target.query ?? ''}`
			: resolve('/(app)/profile')}
	<Prompt>
		{#snippet body()}
			<p>
				<a href={resolve('/(app)/accounts/[id]', { id: String(item.accountId) })}>
					<strong>{item.accountName}</strong>
				</a>:
				{rateWarningText(item)}
				<TagTip tag="Estimate"><span class="tag">Estimate</span></TagTip>
				<span class="muted">{rateWarningDate(item)}</span>
			</p>
			{#if dismissError?.key === key}<p class="error" role="alert">{dismissError.text}</p>{/if}
		{/snippet}
		{#snippet actions()}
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
		{/snippet}
	</Prompt>
{/snippet}

<!-- Any other item: its message, opening its account, or Profile for a
     connection. -->
{#snippet other(item: Attention)}
	{@const target = attentionHref(item)}
	{@const href =
		target.to === 'account'
			? resolve('/(app)/accounts/[id]', { id: String(target.id) })
			: resolve('/(app)/profile')}
	<Prompt>
		{#snippet body()}
			<p>
				<a {href}>
					{#if item.accountName}<strong>{item.accountName}</strong>{/if}
					{item.message}
				</a>
				<span class="muted">{formatDateTime(item.at)}</span>
			</p>
		{/snippet}
		{#snippet actions()}
			<ButtonLink variant="secondary" {href}>Open</ButtonLink>
		{/snippet}
	</Prompt>
{/snippet}

<style>
	.starts {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.prompts {
		display: grid;
		gap: var(--space-2);
	}
	.prompts:not(:empty) {
		margin-top: var(--space-4);
	}
	section.prompts {
		margin-top: 0;
	}
	.tables {
		display: grid;
		gap: var(--space-5);
		margin-top: var(--space-5);
		align-items: start;
	}
	thead th {
		color: var(--text);
		font-size: var(--text-md);
		font-weight: 650;
	}
	thead th a {
		color: inherit;
	}
	tr.group th {
		padding-top: var(--space-3);
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
		text-transform: uppercase;
		letter-spacing: 0.04em;
	}
	tfoot th,
	tfoot td {
		border-top: 2px solid var(--border);
		font-weight: 650;
	}
	tfoot th {
		text-align: left;
	}
	.status {
		color: var(--muted);
		font-size: var(--text-sm);
	}
	.warn {
		color: var(--attention);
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
		background: var(--surface2);
		color: var(--text);
		font-weight: 600;
	}
	.stack {
		display: grid;
		gap: var(--space-3);
	}
	.stack :global(.big) {
		height: 96px;
	}
	.stack :global(.line) {
		height: var(--space-5);
	}
	.empty {
		display: grid;
		gap: var(--space-2);
		margin-top: var(--space-4);
	}
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	.tag {
		margin-left: var(--space-2);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.tag.quiet {
		color: var(--muted);
	}
	.error {
		margin-top: var(--space-1);
		color: var(--attention);
		font-size: var(--text-sm);
	}
	/* Wide screens: two columns of tables. */
	@media (min-width: 1600px) {
		.tables {
			grid-template-columns: 1fr 1fr;
		}
	}
</style>
