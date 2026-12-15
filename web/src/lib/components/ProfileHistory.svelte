<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { accountHistoryText, formatDayTime, historyNames } from '#lib/historyText.ts';
	import Button from './Button.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';

	type Entry = components['schemas']['AccountHistoryEntry'];

	// The signed-in person's own changes, newest first, a page at a time:
	// finance days and the AI switches. Only this person's rows come back.

	let { timeZone, version = 0 }: { timeZone: string; version?: number } = $props();

	let entries = $state<Entry[] | null>(null);
	let failure = $state<unknown>(null);
	let nextBefore = $state<number | null>(null);
	let loadingMore = $state(false);
	let moreFailed = $state(false);
	let names = $state<ReadonlyMap<number, string>>(historyNames([], []));

	function fetchPage(before: number | null) {
		return call(
			api.GET('/profile/history', { params: { query: before == null ? {} : { before } } })
		);
	}

	async function load() {
		failure = null;
		try {
			const [page, people] = await Promise.all([
				fetchPage(null),
				call(api.GET('/people')).catch(() => [])
			]);
			names = historyNames(people, page.entries);
			entries = page.entries;
			nextBefore = page.nextBefore ?? null;
		} catch (e) {
			failure = e ?? new Error('The changes could not be loaded');
		}
	}

	async function loadMore() {
		if (loadingMore || nextBefore == null || !entries) return;
		loadingMore = true;
		moreFailed = false;
		try {
			const page = await fetchPage(nextBefore);
			names = historyNames(
				[...names].map(([id, name]) => ({ id, name })),
				page.entries
			);
			entries = [...entries, ...page.entries];
			nextBefore = page.nextBefore ?? null;
		} catch {
			moreFailed = true;
		} finally {
			loadingMore = false;
		}
	}

	// It loads again when version changes, so a change made on the page shows.
	$effect(() => {
		void version;
		untrack(() => void load());
	});
</script>

<section aria-labelledby="profile-changes-title">
	<h2 id="profile-changes-title">Changes</h2>
	{#if failure != null}
		<LoadFailed text="The changes could not be loaded." error={failure} onretry={load} />
	{:else if entries === null}
		<div class="stack" role="status" aria-label="Loading changes">
			{#each [1, 2, 3] as n (n)}
				<Skeleton class="short" />
				<Skeleton class="line" />
			{/each}
		</div>
	{:else if entries.length === 0}
		<p class="muted">No changes yet.</p>
	{:else}
		<ul class="list">
			{#each entries as e (e.id)}
				{@const text = accountHistoryText(e, names, 'checking')}
				<li>
					<h3>{text.title}</h3>
					{#if text.changes.length > 0}
						<ul class="changes">
							{#each text.changes as c, i (i)}
								<li>{c}</li>
							{/each}
						</ul>
					{/if}
					<p class="meta"><time datetime={e.at}>{formatDayTime(e.at, timeZone)}</time></p>
				</li>
			{/each}
		</ul>
		{#if moreFailed}
			<p class="error" role="alert">More changes could not be loaded.</p>
		{/if}
		{#if nextBefore != null}
			<div class="action">
				<Button variant="secondary" disabled={loadingMore} onclick={loadMore}>
					{loadingMore ? 'Loading' : moreFailed ? 'Try again' : 'Load more'}
				</Button>
			</div>
		{/if}
	{/if}
</section>

<style>
	h2 {
		margin-bottom: var(--space-2);
	}
	h3 {
		margin: 0;
		font-size: var(--text-sm);
	}
	p {
		margin: 0;
	}
	.muted,
	.meta {
		color: var(--muted);
	}
	.meta {
		font-size: var(--text-xs);
	}
	.error {
		margin-top: var(--space-3);
		color: var(--attention);
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		margin-top: var(--space-3);
	}
	.stack :global(.short) {
		width: 40%;
	}
	.stack :global(.line) {
		height: var(--space-5);
	}
	.list {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.list > li {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		padding: var(--space-3) 0;
		border-bottom: 1px solid var(--border);
	}
	.list > li:last-child {
		border-bottom: none;
		padding-bottom: 0;
	}
	.changes {
		margin: 0;
		padding-left: var(--space-3);
	}
	.action {
		display: grid;
		margin-top: var(--space-3);
		justify-items: start;
	}
</style>
