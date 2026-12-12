<script lang="ts">
	import { onMount } from 'svelte';
	import { api, ApiError, call, loginURL } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import Card from '#lib/components/Card.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { formatDayTime } from '#lib/historyText.ts';
	import { loadMe } from '#lib/session.ts';

	type Entry = components['schemas']['AdminLogEntry'];
	type Page = components['schemas']['AdminLogPage'];
	type Person = components['schemas']['AdminPerson'];

	const what: Record<Entry['action'], string> = {
		'person.relinked': 'Sign-in ID changed',
		'person.access_removed': 'Access removed',
		'person.access_restored': 'Access restored'
	};

	let entries = $state<Entry[] | null>(null);
	let nextBefore = $state<number | null>(null);
	let names = $state(new Map<number, string>());
	let timeZone = $state('UTC');
	let error = $state('');
	let loadingMore = $state(false);

	async function first() {
		error = '';
		entries = null;
		try {
			const me = await loadMe();
			timeZone = me.timeZone;
			const [log, people] = await Promise.all([
				call<Page>(api.GET('/admin/log', { params: { query: { limit: 50 } } })),
				call<Person[]>(api.GET('/admin/people')).catch(() => [] as Person[])
			]);
			names = new Map(people.map((p) => [p.id, p.name]));
			entries = log.entries;
			nextBefore = log.nextBefore;
		} catch (err) {
			if (err instanceof ApiError && err.status === 401) return location.assign(loginURL());
			error = err instanceof Error ? err.message : 'The log could not be loaded.';
		}
	}

	async function more() {
		if (loadingMore || nextBefore === null) return;
		loadingMore = true;
		error = '';
		try {
			const log = await call<Page>(
				api.GET('/admin/log', { params: { query: { before: nextBefore, limit: 50 } } })
			);
			entries = [...(entries ?? []), ...log.entries];
			nextBefore = log.nextBefore;
		} catch (err) {
			if (err instanceof ApiError && err.status === 401) return location.assign(loginURL());
			error = err instanceof Error ? err.message : 'More entries could not be loaded.';
		} finally {
			loadingMore = false;
		}
	}

	function target(e: Entry): string {
		if (e.targetPersonId === null) return 'A deleted person';
		return names.get(e.targetPersonId) ?? `Person ${e.targetPersonId}`;
	}

	onMount(first);
</script>

<h2>Log</h2>
{#if error && !entries}
	<p class="error" role="alert">The log could not be loaded: {error}</p>
	<Button onclick={first}>Try again</Button>
{:else if !entries}
	<div class="stack" aria-busy="true">
		<Skeleton class="row" /><Skeleton class="row" /><Skeleton class="row" />
	</div>
{:else if entries.length === 0}
	<p>No administrator actions are recorded yet.</p>
{:else}
	<ul class="stack">
		{#each entries as e (e.id)}
			<li>
				<Card>
					<p class="what">{what[e.action]} for {target(e)}</p>
					<p class="meta">By {e.adminName}</p>
					<p class="meta">{formatDayTime(e.at, timeZone)}</p>
				</Card>
			</li>
		{/each}
	</ul>
	{#if error}
		<p class="error" role="alert">{error}</p>
	{/if}
	{#if nextBefore !== null}
		<div class="more">
			<Button variant="secondary" disabled={loadingMore} onclick={more}>
				{loadingMore ? 'Loading' : 'Load more'}
			</Button>
		</div>
	{/if}
{/if}

<style>
	h2 {
		margin: 0 0 var(--space-3);
		font-size: var(--text-lg);
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.row) {
		height: 72px;
	}
	p {
		margin: 0;
	}
	.what {
		font-weight: 600;
	}
	.meta {
		color: var(--muted);
		font-size: var(--text-sm);
	}
	.more {
		margin-top: var(--space-3);
	}
	.error {
		margin-top: var(--space-3);
		color: var(--attention);
	}
</style>
