<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Card from '#lib/components/Card.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import SyncNowControl from '#lib/components/SyncNowControl.svelte';
	import { formatDateTime } from '#lib/dates.svelte.ts';
	import { accountGroups } from '#lib/accountList.ts';
	import {
		accountListNote,
		balanceText,
		hiddenAccounts,
		showViews,
		type View
	} from '#lib/overview.ts';

	type Account = components['schemas']['Account'];
	type Connection = components['schemas']['Connection'];

	// Every account the person can see in one view, ours or mine, grouped by
	// kind, each opening its account screen. Their own hidden accounts come
	// last, so they can open one and show it again. SimpleFIN Bank Sync, at
	// the bottom, holds Sync now for the person's own connection.

	let { data }: { data: { view: View } } = $props();

	let accounts = $state<Account[] | null>(null);
	let failure = $state<unknown>(null);

	// The person's open SimpleFIN connection: undefined until read, null when
	// there is none. When the read fails the card stays away; Profile shows
	// the connection and its errors.
	let conn = $state<Connection | null | undefined>(undefined);

	const groups = $derived(accounts ? accountGroups(accounts) : []);
	const hidden = $derived(accounts ? hiddenAccounts(accounts) : []);

	// Each load takes a number; an answer for an older load is dropped.
	let seq = 0;

	$effect(() => {
		const v = data.view;
		untrack(() => void load(v));
	});

	$effect(() => {
		void loadConnection();
	});

	async function loadConnection() {
		try {
			const list = await call(api.GET('/connections'));
			conn = list.find((c) => c.status === 'connected') ?? null;
		} catch {
			// The card stays away.
		}
	}

	// After Sync now, balances and the last synced time may have changed.
	async function synced() {
		await Promise.all([load(data.view, true), loadConnection()]);
	}

	// A quiet load keeps what the page shows while it runs and when it fails.
	async function load(v: View, quiet = false) {
		const s = ++seq;
		if (!quiet) {
			accounts = null;
			failure = null;
		}
		try {
			const list = await call(api.GET('/accounts', { params: { query: { view: v } } }));
			if (s === seq) accounts = list;
		} catch (err) {
			if (s === seq && !quiet) failure = err ?? new Error('The accounts could not be loaded');
		}
	}
</script>

<header class="top">
	<h1>Accounts</h1>
	{#if showViews(data.view, accounts)}
		<nav class="views" aria-label="View">
			<a
				href={resolve('/(app)/accounts?view=mine')}
				aria-current={data.view === 'mine' ? 'page' : undefined}
			>
				Personal
			</a>
			<a href={resolve('/(app)/accounts')} aria-current={data.view === 'ours' ? 'page' : undefined}>
				Shared
			</a>
		</nav>
	{/if}
</header>

<p class="add">
	<ButtonLink href={resolve('/(app)/accounts/new')}>Add a manual account</ButtonLink>
</p>

{#if failure}
	<Card>
		<LoadFailed
			text="The accounts could not be loaded."
			error={failure}
			onretry={() => load(data.view)}
		/>
	</Card>
{:else if !accounts}
	<div class="grid" role="status" aria-label="Loading">
		{#each [1, 2] as n (n)}
			<Card>
				<div class="stack">
					<Skeleton class="short" />
					<Skeleton class="line" />
					<Skeleton class="line" />
				</div>
			</Card>
		{/each}
	</div>
{:else if groups.length === 0 && hidden.length === 0}
	<Card>
		<p class="muted">No accounts yet. Connect your bank on Profile, or add a manual account.</p>
	</Card>
{:else}
	<div class="grid">
		{#each groups as g (g.title)}
			{@const id = `group-${g.title.replace(/\W+/g, '-').toLowerCase()}`}
			<section aria-labelledby={id}>
				<Card>
					<h2 {id}>{g.title}</h2>
					{@render list(g.accounts)}
				</Card>
			</section>
		{/each}
		{#if hidden.length > 0}
			<section aria-labelledby="hidden-title">
				<Card>
					<h2 id="hidden-title">Hidden</h2>
					{@render list(hidden, true)}
				</Card>
			</section>
		{/if}
	</div>
{/if}

{#if conn}
	<section class="bank" aria-labelledby="bank-title">
		<Card>
			<h2 id="bank-title">SimpleFIN Bank Sync</h2>
			<p class="muted">
				{conn.lastSyncedAt
					? `Last synced ${formatDateTime(conn.lastSyncedAt)}.`
					: 'Not synced yet.'}
			</p>
			<SyncNowControl {conn} onsynced={synced} />
		</Card>
	</section>
{:else if conn === null}
	<section class="bank" aria-labelledby="bank-title">
		<Card>
			<h2 id="bank-title">SimpleFIN Bank Sync</h2>
			<p>
				No bank connected. <a href={resolve('/(app)/profile')}>Connect one on Profile</a>.
			</p>
		</Card>
	</section>
{/if}

{#snippet list(items: Account[], isHidden = false)}
	<ul>
		{#each items as a (a.id)}
			<li>
				<span class="name">
					<a href={resolve('/(app)/accounts/[id]', { id: String(a.id) })}>{a.shownName}</a>
					<span class="meta">{accountListNote(a)}</span>
				</span>
				<span class="amount">
					<span>{balanceText(a)}</span>
					{#if isHidden}
						<span class="tag quiet">Hidden</span>
					{:else if a.predicted}
						<span class="tag">Predicted</span>
					{/if}
				</span>
			</li>
		{/each}
	</ul>
{/snippet}

<style>
	h1,
	h2,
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
	.add {
		margin-bottom: var(--space-3);
	}
	.bank {
		display: block;
		margin-top: var(--space-3);
	}
	.bank p:not(:last-child) {
		margin-bottom: var(--space-2);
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
	.stack :global(.line) {
		height: var(--space-5);
	}
	h2 {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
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
	.muted,
	.meta {
		color: var(--muted);
	}
	.meta {
		display: block;
		font-size: var(--text-xs);
		font-weight: 400;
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
	@media (min-width: 768px) {
		.top h1 {
			font-size: var(--text-lg);
		}
	}
	@media (min-width: 1024px) {
		.grid {
			grid-template-columns: 1fr 1fr;
		}
		/* One column of the grid above, so it is no wider than its content. */
		.bank {
			width: calc((100% - var(--space-3)) / 2);
		}
	}
	@media (min-width: 1600px) {
		.grid {
			grid-template-columns: repeat(3, 1fr);
		}
		.bank {
			width: calc((100% - 2 * var(--space-3)) / 3);
		}
	}
</style>
