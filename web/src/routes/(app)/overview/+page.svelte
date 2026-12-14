<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Card from '#lib/components/Card.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import SyncNowControl from '#lib/components/SyncNowControl.svelte';
	import { dueSince, sinceQuery } from '#lib/account.ts';
	import { formatDayTime } from '#lib/historyText.ts';
	import { formatCents } from '#lib/money.ts';
	import { shortDate } from '#lib/months.ts';
	import {
		accountNote,
		attentionKey,
		balanceText,
		cashAccounts,
		dueGroups,
		dueStatus,
		type View
	} from '#lib/overview.ts';
	import { loadMe } from '#lib/session.ts';

	type Overview = components['schemas']['Overview'];
	type Connection = components['schemas']['Connection'];
	type Due = components['schemas']['Due'];

	// Cash right now, what is due by finance day, what is left after it, the
	// accounts, and what needs attention, for one view: ours or mine. Every
	// sum comes from the server. Offline, the saved answer shows under the
	// offline banner and Sync now is disabled.

	let { data }: { data: { view: View } } = $props();

	let overview = $state<Overview | null>(null);
	let failure = $state<unknown>(null);
	let timeZone = $state('UTC');

	// The person's open SimpleFIN connection, for Sync now. None when they
	// have not connected or it failed to load: Profile has the details.
	let conn = $state<Connection | null>(null);

	// Where each amount due opens its account: since the newest payment, else
	// the due date before it. The link shows once that is known.
	let sinces = $state<Record<string, string | null>>({});
	const dueKey = (d: Due) => `${d.accountId} ${d.dueOn}`;

	const groups = $derived(overview ? dueGroups(overview.due, overview.financeDaysSet) : []);
	const cash = $derived(overview ? cashAccounts(overview.accounts) : []);

	// Each load takes a number; an answer for an older load is dropped.
	let seq = 0;

	$effect(() => {
		const v = data.view;
		untrack(() => void load(v));
	});

	$effect(() => {
		void zone();
		void loadConnection();
	});

	async function zone() {
		try {
			timeZone = (await loadMe()).timeZone;
		} catch {
			// Times then show in UTC; the overview still loads.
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
			const o = await call(api.GET('/overview', { params: { query: { view: v } } }));
			if (s === seq) {
				overview = o;
				void loadSinces(o.due, s);
			}
		} catch (err) {
			if (s === seq && !quiet) failure = err ?? new Error('The overview could not be loaded');
		}
	}

	// One read of payments and amounts due per account in the due list.
	async function loadSinces(due: Due[], s: number) {
		const next: Record<string, string | null> = {};
		const ids = [...new Set(due.map((d) => d.accountId))];
		await Promise.all(
			ids.map(async (accountId) => {
				const path = { params: { path: { accountId } } };
				const [payments, list] = await Promise.all([
					call(api.GET('/accounts/{accountId}/payments', path)).catch(() => []),
					call(api.GET('/accounts/{accountId}/due', path)).catch(() => [])
				]);
				for (const d of due) {
					if (d.accountId === accountId) next[dueKey(d)] = dueSince(payments, list, d.dueOn);
				}
			})
		);
		if (s === seq) sinces = next;
	}

	async function loadConnection() {
		try {
			const list = await call(api.GET('/connections'));
			conn = list.find((c) => c.status === 'connected') ?? null;
		} catch {
			// Sync now stays hidden; Profile shows the connection and its errors.
		}
	}

	// After Sync now, the overview and the last synced time may have changed.
	async function synced() {
		await Promise.all([load(data.view, true), loadConnection()]);
	}
</script>

<header class="top">
	<h1>Overview</h1>
	<nav class="views" aria-label="View">
		<a href={resolve('/(app)/overview')} aria-current={data.view === 'ours' ? 'page' : undefined}>
			Ours
		</a>
		<a
			href={resolve('/(app)/overview?view=mine')}
			aria-current={data.view === 'mine' ? 'page' : undefined}
		>
			Mine
		</a>
	</nav>
</header>

{#if conn}
	<div class="sync">
		<p class="muted">
			{conn.lastSyncedAt
				? `Last synced ${formatDayTime(conn.lastSyncedAt, timeZone)}.`
				: 'Not synced yet.'}
		</p>
		<SyncNowControl {conn} {timeZone} onsynced={synced} />
	</div>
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
	<Card>
		<div class="stack">
			<p>
				{data.view === 'mine'
					? 'You have no accounts of your own yet.'
					: 'You have no accounts yet, and none are shared with you.'}
			</p>
			<p>
				<a href={resolve('/(app)/profile')}>Connect your bank in Profile.</a>
			</p>
			<p>
				<a href={resolve('/(app)/accounts/new')}>Add a manual account</a>
			</p>
		</div>
	</Card>
{:else}
	<div class="grid">
		<section aria-labelledby="cash-title">
			<Card>
				<h2 id="cash-title">Cash right now</h2>
				<p class="big">{formatCents(overview.cashCents)}</p>
				<ul>
					{#each cash as a (a.id)}
						<li>
							<span class="name">
								<a href={resolve('/(app)/accounts/[id]', { id: String(a.id) })}>{a.shownName}</a>
								<span class="meta">
									{a.lastSyncedAt ? `Synced ${formatDayTime(a.lastSyncedAt, timeZone)}` : 'Manual'}
								</span>
							</span>
							<span class="amount">
								<span>{balanceText(a)}</span>
								{#if a.predicted}<span class="tag">Predicted</span>{/if}
							</span>
						</li>
					{/each}
				</ul>
			</Card>
		</section>

		<section aria-labelledby="due-title">
			<Card>
				<h2 id="due-title">
					{overview.financeDaysSet ? 'Due by finance day' : 'Due by date'}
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
						{#each g.items as d (`${d.accountId} ${d.dueOn}`)}
							<li>
								<span class="name">
									{#if dueKey(d) in sinces}
										<a
											href="{resolve('/(app)/accounts/[id]', {
												id: String(d.accountId)
											})}{sinceQuery(sinces[dueKey(d)] ?? null)}"
										>
											{d.accountName}
										</a>
									{:else}
										{d.accountName}
									{/if}
									<span class="meta">Due {shortDate(d.dueOn)}</span>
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
			</Card>
		</section>

		<section aria-labelledby="left-title">
			<Card>
				<h2 id="left-title">Left after those</h2>
				<p class="big">
					<span>{formatCents(overview.leftAfterCents)}</span>
					{#if overview.leftAfterPredicted}<span class="tag">Predicted</span>{/if}
				</p>
				<p class="muted">Cash right now minus what is due and not yet paid.</p>
			</Card>
		</section>

		<section aria-labelledby="accounts-title">
			<Card>
				<h2 id="accounts-title">Accounts</h2>
				<ul>
					{#each overview.accounts as a (a.id)}
						<li>
							<span class="name">
								<a href={resolve('/(app)/accounts/[id]', { id: String(a.id) })}>{a.shownName}</a>
								<span class="meta">
									{accountNote(a)}
								</span>
							</span>
							<span class="amount">
								<span>{balanceText(a)}</span>
								{#if a.predicted}<span class="tag">Predicted</span>{/if}
							</span>
						</li>
					{/each}
				</ul>
				<p class="add"><a href={resolve('/(app)/accounts/new')}>Add a manual account</a></p>
			</Card>
		</section>

		{#if overview.attention.length > 0}
			<section aria-labelledby="attention-title">
				<Card>
					<h2 id="attention-title">Needs attention</h2>
					<ul>
						{#each overview.attention as item (attentionKey(item))}
							<li>
								<span class="name">
									{#if item.accountName}<strong>{item.accountName}</strong>{/if}
									{item.message}
									<span class="meta">{formatDayTime(item.at, timeZone)}</span>
								</span>
							</li>
						{/each}
					</ul>
				</Card>
			</section>
		{/if}
	</div>
{/if}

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
	.sync {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin-bottom: var(--space-3);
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
</style>
