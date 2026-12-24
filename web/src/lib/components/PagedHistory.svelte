<script lang="ts" module>
	import type { HistoryEntry } from '#lib/historyText.ts';

	/** One page of history. next reads the page after it; null on the last. */
	export type HistoryPage = {
		entries: HistoryEntry[];
		/** Names the entries' people, when the page brings its own. */
		people?: { id: number; name: string }[];
		next: string | number | null;
	};
</script>

<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import { billLinks, historyRows, type HistoryNames } from '#lib/historyText.ts';
	import { loadMe } from '#lib/session.ts';
	import Button from './Button.svelte';
	import HistoryList from './HistoryList.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';

	// A history, newest first, a page at a time as the person scrolls:
	// every place that shows one passes how its pages are read. People and accounts are named from the
	// reader's own lists; a failed load of either still shows the changes,
	// with "Someone" or "another account". It loads again when version
	// changes, so a change made on the page shows.

	let {
		fetchPage,
		label,
		version = 0,
		places = false,
		types
	}: {
		fetchPage: (next: string | number | null) => Promise<HistoryPage>;
		/** What the list holds, for the loading and error text: "changes" or "history". */
		label: string;
		version?: number;
		/** Show where each change was made. */
		places?: boolean;
		/** Bill type names by ID. */
		types?: ReadonlyMap<number, string>;
	} = $props();

	let entries = $state.raw<HistoryEntry[] | null>(null);
	let failure = $state<unknown>(null);
	let next = $state<string | number | null>(null);
	let loadingMore = $state(false);
	let moreFailed = $state(false);
	let people = $state.raw<ReadonlyMap<number, string>>(new Map());
	let accounts = $state.raw<ReadonlyMap<number, string>>(new Map());
	let selfId = $state<number>();
	let seq = 0;

	const names = $derived<HistoryNames>({ people, accounts, types, selfId });
	const rows = $derived(historyRows(entries ?? [], names));
	const links = $derived(billLinks(entries ?? []));

	function named(list: { id: number; name: string }[]): [number, string][] {
		return list.map((p) => [p.id, p.name]);
	}

	async function load() {
		const s = ++seq;
		failure = null;
		loadingMore = false;
		moreFailed = false;
		try {
			// /me also sets the time zone and the date format the times show in.
			const [page, everyone, list, me] = await Promise.all([
				fetchPage(null),
				call(api.GET('/people')).catch(() => []),
				call(api.GET('/accounts')).catch(() => []),
				loadMe().catch(() => null)
			]);
			if (s !== seq) return;
			people = new Map([...named(everyone), ...named(page.people ?? [])]);
			accounts = new Map(list.map((a) => [a.id, a.shownName]));
			selfId = me?.person?.id;
			entries = page.entries;
			next = page.next;
		} catch (e) {
			if (s === seq) failure = e ?? new Error(`The ${label} could not be loaded`);
		}
	}

	async function loadMore() {
		if (loadingMore || next == null || !entries) return;
		const s = seq;
		loadingMore = true;
		moreFailed = false;
		try {
			const page = await fetchPage(next);
			if (s !== seq || !entries) return;
			people = new Map([...people, ...named(page.people ?? [])]);
			entries = [...entries, ...page.entries];
			next = page.next;
		} catch {
			if (s === seq) moreFailed = true;
		} finally {
			// A page for an earlier load is dropped and leaves the new state alone.
			if (s === seq) loadingMore = false;
		}
	}

	// Loads the next page when the end of the list comes within a screen or so
	// of view. In a popup, which scrolls inside itself, it is when it shows.
	function whenNear(end: HTMLElement) {
		const watch = new IntersectionObserver(
			(seen) => {
				if (seen.some((x) => x.isIntersecting)) void loadMore();
			},
			{ rootMargin: '0px 0px 600px 0px' }
		);
		watch.observe(end);
		return () => watch.disconnect();
	}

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
			<Skeleton class="line" />
		{/each}
	</div>
{:else if entries.length === 0}
	<p class="muted">No changes yet.</p>
{:else}
	<HistoryList {rows} {places} {links} />
	{#if moreFailed}
		<p class="error" role="alert">More changes could not be loaded.</p>
		<div class="action">
			<Button variant="secondary" onclick={loadMore}>Try again</Button>
		</div>
	{:else if loadingMore}
		<div class="stack more" role="status" aria-label="Loading more {label}">
			<Skeleton class="line" />
			<Skeleton class="line" />
		</div>
	{:else if next != null}
		<!-- Made anew after each page, so a page too short to fill the screen loads the next. -->
		<div class="end" {@attach whenNear}></div>
	{/if}
{/if}

<style>
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	.error {
		margin-top: var(--space-3);
		color: var(--attention);
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.line) {
		height: var(--space-5);
	}
	.more {
		margin-top: var(--space-3);
	}
	.end {
		height: 1px;
	}
	.action {
		margin-top: var(--space-3);
	}
</style>
