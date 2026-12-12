<script lang="ts">
	import { untrack } from 'svelte';
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Card from '#lib/components/Card.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import GroupPicker from '#lib/components/GroupPicker.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import {
		billLink,
		formatDay,
		formatDayTime,
		historyText,
		type HistoryEntry
	} from '#lib/historyText.ts';
	import { loadLastGroup } from '#lib/lastGroup.ts';
	import { formatCents } from '#lib/money.ts';
	import { monthLabel } from '#lib/months.ts';
	import { loadMe } from '#lib/session.ts';

	type MonthView = components['schemas']['MonthView'];
	type Group = { id: number; name: string };

	let { data }: { data: { groups: Group[]; groupsError: boolean } } = $props();

	// The group comes from ?group=, else the last group shown on Splits, else
	// the first group.
	const groupParam = $derived(page.url.searchParams.get('group'));
	const group = $derived(
		data.groups.find((g) => String(g.id) === groupParam) ??
			data.groups.find((g) => g.id === loadLastGroup()) ??
			data.groups[0]
	);

	let timeZone = $state('UTC');

	// Settled months, newest first, each with its settlement.
	let settled = $state<MonthView[] | null>(null);
	let settledFailed = $state(false);

	// The change history, newest first, read a page at a time.
	let entries = $state<HistoryEntry[] | null>(null);
	let historyFailed = $state(false);
	let nextBefore = $state<number | null>(null);
	let loadingMore = $state(false);
	let moreFailed = $state(false);
	let names = $state(new Map<number, string>());
	let types = $state(new Map<number, string>());

	// Each group load takes a number; an answer for an older load is dropped.
	let seq = 0;

	$effect(() => {
		const g = group;
		untrack(() => {
			if (g) load(g.id);
		});
	});

	function load(groupId: number) {
		const s = ++seq;
		void loadSettled(groupId, s);
		void loadHistory(groupId, s);
	}

	async function zone() {
		try {
			timeZone = (await loadMe()).timeZone;
		} catch {
			// Times then show in UTC; the sections still load.
		}
	}

	async function loadSettled(groupId: number, s: number) {
		settled = null;
		settledFailed = false;
		try {
			const path = { groupId };
			const [list] = await Promise.all([
				call(api.GET('/groups/{groupId}/months', { params: { path } })),
				zone()
			]);
			const views = await Promise.all(
				list
					.filter((m) => m.settled)
					.map((m) =>
						call(
							api.GET('/groups/{groupId}/months/{month}', {
								params: { path: { groupId, month: m.month } }
							})
						)
					)
			);
			if (s !== seq) return;
			settled = views
				.filter((v) => v.settled)
				.sort((a, b) => (a.month < b.month ? 1 : a.month > b.month ? -1 : 0));
		} catch {
			if (s === seq) settledFailed = true;
		}
	}

	async function loadTypes(groupId: number): Promise<Map<number, string>> {
		try {
			const list = await call(
				api.GET('/groups/{groupId}/bill-types', { params: { path: { groupId } } })
			);
			return new Map(list.map((t) => [t.id, t.name]));
		} catch {
			// Type changes then read "Type changed".
			return new Map();
		}
	}

	function fetchPage(groupId: number, before: number | null) {
		return call(
			api.GET('/groups/{groupId}/history', {
				params: { path: { groupId }, query: before == null ? {} : { before } }
			})
		);
	}

	async function loadHistory(groupId: number, s: number) {
		entries = null;
		historyFailed = false;
		moreFailed = false;
		nextBefore = null;
		try {
			const [first, typeNames] = await Promise.all([
				fetchPage(groupId, null),
				loadTypes(groupId),
				zone()
			]);
			if (s !== seq) return;
			names = new Map(first.people.map((p) => [p.id, p.name]));
			types = typeNames;
			entries = first.entries;
			nextBefore = first.nextBefore;
		} catch {
			if (s === seq) historyFailed = true;
		}
	}

	async function loadMore() {
		if (!group || loadingMore || nextBefore == null || !entries) return;
		const s = seq;
		loadingMore = true;
		moreFailed = false;
		try {
			const next = await fetchPage(group.id, nextBefore);
			if (s !== seq) return;
			names = new Map([...names, ...next.people.map((p) => [p.id, p.name] as const)]);
			entries = [...entries, ...next.entries];
			nextBefore = next.nextBefore;
		} catch {
			if (s === seq) moreFailed = true;
		} finally {
			loadingMore = false;
		}
	}

	const settledMonths = $derived(new Set((settled ?? []).map((v) => v.month)));
	const deletedBills = $derived(
		new Set(
			(entries ?? [])
				.filter((e) => e.kind === 'bill.deleted' && e.billId != null)
				.map((e) => e.billId!)
		)
	);

	function nameIn(v: MonthView, id: number): string {
		return v.people.find((p) => p.id === id)?.name ?? 'Someone';
	}

	// Reopen asks first, in a dialog.
	let reopenDialog = $state<ConfirmDialog>();
	let target = $state<string | null>(null);
	let settledHeading = $state<HTMLElement>();

	function askReopen(e: MouseEvent, month: string) {
		target = month;
		void reopenDialog?.show(e.currentTarget as HTMLElement);
	}

	async function confirmReopen(): Promise<string | void> {
		if (!group || !target) return;
		const groupId = group.id;
		const month = target;
		try {
			await call(
				api.POST('/groups/{groupId}/months/{month}/reopen', {
					params: { path: { groupId, month } }
				})
			);
			load(groupId);
		} catch (err) {
			if (err instanceof ApiError && err.status === 409) {
				load(groupId);
				return err.problem.detail ?? err.problem.title;
			}
			return `${monthLabel(month)} could not be reopened. Try again.`;
		}
	}

	function pickGroup(id: number) {
		void goto(resolve(`/(app)/history?group=${id}`), { reset: false });
	}
</script>

<h1>History</h1>

{#if data.groupsError}
	<Card>
		<p class="lead">Groups could not be loaded.</p>
		<Button variant="secondary" onclick={() => refreshAll()}>Try again</Button>
	</Card>
{:else if !group}
	<Card>
		<p class="lead">Create a group to start splitting bills</p>
		<ButtonLink href={resolve('/(app)/groups/new')}>Create a group</ButtonLink>
	</Card>
{:else}
	<p class="sub">{group.name}</p>
	<GroupPicker groups={data.groups} current={group.id} onpick={pickGroup} />

	<div class="grid">
		<section aria-labelledby="settled-title">
			<Card>
				<h2 id="settled-title" tabindex="-1" bind:this={settledHeading}>Settled months</h2>
				{#if settledFailed}
					<p class="lead">Settled months could not be loaded.</p>
					<Button variant="secondary" onclick={() => loadSettled(group.id, seq)}>Try again</Button>
				{:else if settled === null}
					<div class="stack" role="status" aria-label="Loading settled months">
						<Skeleton class="short" />
						<Skeleton class="line" />
						<Skeleton class="short" />
						<Skeleton class="line" />
					</div>
				{:else if settled.length === 0}
					<p class="muted">No months are settled yet.</p>
				{:else}
					<ul class="list">
						{#each settled as v (v.month)}
							<li>
								<h3>{monthLabel(v.month)}</h3>
								<p class="muted">
									Settled by {v.settled!.by.name} on {formatDay(v.settled!.at, timeZone)}
								</p>
								{#each v.settled!.transfers as t, i (i)}
									<p>
										{nameIn(v, t.fromPersonId)} paid {nameIn(v, t.toPersonId)}
										{formatCents(t.cents)}
									</p>
								{:else}
									<p>Nobody owed anything.</p>
								{/each}
								{#if v.canReopen}
									<div class="action">
										<Button variant="secondary" onclick={(e) => askReopen(e, v.month)}>
											<span aria-hidden="true">Reopen</span>
											<span class="visually-hidden">Reopen {monthLabel(v.month)}</span>
										</Button>
									</div>
								{/if}
							</li>
						{/each}
					</ul>
				{/if}
			</Card>
		</section>

		<section aria-labelledby="changes-title">
			<Card>
				<h2 id="changes-title">Changes</h2>
				{#if historyFailed}
					<p class="lead">The change history could not be loaded.</p>
					<Button variant="secondary" onclick={() => loadHistory(group.id, seq)}>Try again</Button>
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
							{@const text = historyText(e, names, types)}
							{@const link = billLink(e, settledMonths, deletedBills)}
							<li>
								<h3>
									{#if link}
										<a
											href="{resolve('/(app)/bills/[id]', {
												id: String(link.billId)
											})}?group={group.id}&month={link.month}"
										>
											{text.title}
										</a>
									{:else}
										{text.title}
									{/if}
								</h3>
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
			</Card>
		</section>
	</div>

	<ConfirmDialog
		bind:this={reopenDialog}
		title={target ? `Reopen ${monthLabel(target)}?` : ''}
		confirmLabel="Reopen"
		busyLabel="Reopening"
		onconfirm={confirmReopen}
		onclose={(returned) => {
			target = null;
			// After a reopen the button is gone: focus the section heading.
			if (!returned) settledHeading?.focus();
		}}
	>
		{#snippet body()}
			<p>Its bills can be changed again, and it must be settled again.</p>
		{/snippet}
	</ConfirmDialog>
{/if}

<style>
	h1 {
		margin-bottom: var(--space-1);
	}
	h2:focus {
		outline: none;
	}
	h3 {
		font-size: var(--text-sm);
	}
	p {
		margin: 0;
	}
	.lead {
		margin: var(--space-2) 0 var(--space-3);
	}
	.sub {
		margin-bottom: var(--space-3);
		color: var(--muted);
		font-size: var(--text-xs);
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
	.grid {
		display: grid;
		gap: var(--space-3);
		align-items: start;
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
	}
	@media (min-width: 768px) {
		.grid {
			grid-template-columns: 1fr 2fr;
		}
		.action {
			justify-items: start;
		}
	}
</style>
