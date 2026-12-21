<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import SyncNowControl from '#lib/components/SyncNowControl.svelte';
	import { formatDateTime } from '#lib/dates.svelte.ts';
	import { accountGroups } from '#lib/accountList.ts';
	import {
		accountListNote,
		balanceText,
		groupTotal,
		hiddenAccounts,
		showViews,
		type View
	} from '#lib/overview.ts';

	type Account = components['schemas']['Account'];
	type Connection = components['schemas']['Connection'];

	// Every account the person can see in one view, ours or mine: one table
	// per kind with the kind's total in its heading, each row opening its
	// account screen. Their own hidden accounts come last, so they can open
	// one and show it again. The header holds the bank sync, with Sync now
	// for the person's own connection, and Add account.

	let { data }: { data: { view: View } } = $props();

	let accounts = $state<Account[] | null>(null);
	let failure = $state<unknown>(null);

	// The person's open SimpleFIN connection: undefined until read, null when
	// there is none. When the read fails the sync stays away; Profile shows
	// the connection and its errors.
	let conn = $state<Connection | null | undefined>(undefined);

	const groups = $derived(accounts ? accountGroups(accounts) : []);
	const hidden = $derived(accounts ? hiddenAccounts(accounts) : []);

	const note = $derived.by(() => {
		if (conn === null) return 'No bank connected';
		if (!conn) return undefined;
		const when = conn.lastSyncedAt ? formatDateTime(conn.lastSyncedAt) : 'not yet';
		const left = conn.syncNowLeft == null ? '' : ` -- ${conn.syncNowLeft} of 10 left in 24 hours`;
		return `Bank sync: ${when}${left}`;
	});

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
			// The sync stays away.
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

<Page title="Accounts" {note} {actions}>
	{#if failure}
		<LoadFailed
			text="The accounts could not be loaded."
			error={failure}
			onretry={() => load(data.view)}
		/>
	{:else if !accounts}
		<div class="stack" role="status" aria-label="Loading">
			{#each [1, 2, 3, 4] as n (n)}
				<Skeleton class="line" />
			{/each}
		</div>
	{:else if groups.length === 0 && hidden.length === 0}
		<p class="muted">No accounts yet.</p>
	{:else}
		<div class="tables">
			{#each groups as g (g.title)}
				{@render table(g.title, g.accounts)}
			{/each}
			{#if hidden.length > 0}
				{@render table('Hidden', hidden, true)}
			{/if}
		</div>
	{/if}
</Page>

{#snippet actions()}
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
	{#if conn}
		<SyncNowControl {conn} onsynced={synced} limit={false} actions={add} />
	{:else}
		{@render add()}
	{/if}
{/snippet}

{#snippet add()}
	<ButtonLink variant="secondary" href={resolve('/(app)/accounts/new')}>Add account</ButtonLink>
{/snippet}

{#snippet table(title: string, items: Account[], isHidden = false)}
	{@const id = `group-${title.replace(/\W+/g, '-').toLowerCase()}`}
	<section aria-labelledby={id}>
		<table class="data">
			<thead>
				<tr>
					<th scope="col" {id}>{title}</th>
					<th scope="col" class="amt">{isHidden ? '' : groupTotal(items).text}</th>
				</tr>
			</thead>
			<tbody>
				{#each items as a (a.id)}
					<tr>
						<td class="desc">
							<a href={resolve('/(app)/accounts/[id]', { id: String(a.id) })}>{a.shownName}</a><span
								class="note"
							>
								{accountListNote(a)}
							</span>
						</td>
						<td class="amt">
							<span>{balanceText(a)}</span>{#if isHidden}<span class="tag quiet">
									Hidden
								</span>{:else if a.predicted}<span class="tag">Predicted</span>{/if}
						</td>
					</tr>
				{/each}
			</tbody>
		</table>
	</section>
{/snippet}

<style>
	.tables {
		display: grid;
		gap: var(--space-5);
	}
	thead th {
		color: var(--text);
		font-size: var(--text-md);
		font-weight: 650;
	}
	thead th.amt {
		font-variant-numeric: tabular-nums;
	}
	.views {
		display: flex;
		align-self: flex-start;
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
	.stack :global(.line) {
		height: var(--space-5);
	}
	.muted {
		margin: 0;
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
</style>
