<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { accountHistoryText, historyNames } from '#lib/historyText.ts';
	import Button from './Button.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';
	import { formatDateTime } from '#lib/dates.svelte.ts';

	type Entry = components['schemas']['AccountHistoryEntry'];
	type Page = { entries: Entry[]; nextBefore?: number | null };

	// A list of recorded changes, newest first, a page at a time: Profile's
	// Changes and a budget panel's History. fetchPage reads one page. People
	// and accounts are named from the reader's own lists; a failed load of
	// either still shows the changes, with "Someone" or "another account".

	let {
		fetchPage,
		label,
		level = 3,
		version = 0
	}: {
		fetchPage: (before: number | null) => Promise<Page>;
		/** What the list holds, for the loading and error text: "changes" or "history". */
		label: string;
		/** The heading level of each change. */
		level?: 3 | 4;
		version?: number;
	} = $props();

	let entries = $state.raw<Entry[] | null>(null);
	let failure = $state<unknown>(null);
	let nextBefore = $state<number | null>(null);
	let loadingMore = $state(false);
	let moreFailed = $state(false);
	let names = $state.raw<ReadonlyMap<number, string>>(historyNames([], []));
	let accounts = $state.raw<ReadonlyMap<number, string>>(new Map());
	let seq = 0;

	async function load() {
		const s = ++seq;
		failure = null;
		try {
			const [page, people, list] = await Promise.all([
				fetchPage(null),
				call(api.GET('/people')).catch(() => []),
				call(api.GET('/accounts')).catch(() => [])
			]);
			if (s !== seq) return;
			names = historyNames(people, page.entries);
			accounts = new Map(list.map((a) => [a.id, a.shownName]));
			entries = page.entries;
			nextBefore = page.nextBefore ?? null;
		} catch (e) {
			if (s === seq) failure = e ?? new Error(`The ${label} could not be loaded`);
		}
	}

	async function loadMore() {
		if (loadingMore || nextBefore == null || !entries) return;
		const s = seq;
		loadingMore = true;
		moreFailed = false;
		try {
			const page = await fetchPage(nextBefore);
			if (s !== seq || !entries) return;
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

{#if failure != null}
	<LoadFailed text="The {label} could not be loaded." error={failure} onretry={load} />
{:else if entries === null}
	<div class="stack" role="status" aria-label="Loading {label}">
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
			{@const text = accountHistoryText(e, names, 'checking', 'USD', accounts)}
			<li>
				<svelte:element this={`h${level}`} class="title">{text.title}</svelte:element>
				{#if text.changes.length > 0}
					<ul class="changes">
						{#each text.changes as c, i (i)}
							<li>{c}</li>
						{/each}
					</ul>
				{/if}
				<p class="meta"><time datetime={e.at}>{formatDateTime(e.at)}</time></p>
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

<style>
	.title {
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
