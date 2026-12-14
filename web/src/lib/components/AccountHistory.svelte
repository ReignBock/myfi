<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { accountHistoryText, formatDayTime } from '#lib/historyText.ts';
	import Card from './Card.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';

	type Entry = components['schemas']['AccountHistoryEntry'];
	type Kind = components['schemas']['AccountKind'];

	// An account's change history, newest first, for everyone who can see the
	// account. It loads again when version changes, so a change made on the
	// page shows here too. A failed load of the people's names still shows
	// the history, with "Someone" for a name it lacks.

	let {
		accountId,
		kind,
		currency,
		timeZone,
		version = 0
	}: {
		accountId: number;
		kind: Kind;
		currency: string;
		timeZone: string;
		version?: number;
	} = $props();

	let entries = $state<Entry[] | null>(null);
	let failure = $state<unknown>(null);
	let names = $state(new Map<number, string>());
	let seq = 0;

	$effect(() => {
		const id = accountId;
		void version;
		untrack(() => void load(id));
	});

	async function load(id: number) {
		const s = ++seq;
		failure = null;
		try {
			const [list, people] = await Promise.all([
				call(api.GET('/accounts/{accountId}/history', { params: { path: { accountId: id } } })),
				call(api.GET('/people')).catch(() => [])
			]);
			if (s !== seq) return;
			const m = new Map<number, string>(people.map((p) => [p.id, p.name]));
			for (const e of list) if (e.actor && !m.has(e.actor.id)) m.set(e.actor.id, e.actor.name);
			names = m;
			entries = [...list].reverse();
		} catch (e) {
			if (s === seq) failure = e ?? new Error('The history could not be loaded');
		}
	}
</script>

<h2 id="history-title">History</h2>
{#if failure != null}
	<LoadFailed
		text="The history could not be loaded."
		error={failure}
		onretry={() => load(accountId)}
	/>
{:else if entries === null}
	<div class="stack" role="status" aria-label="Loading history">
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
			{@const text = accountHistoryText(e, names, kind, currency)}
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
{/if}

<style>
	h2 {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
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
</style>
