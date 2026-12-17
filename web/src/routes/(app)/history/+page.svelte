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
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { billLink, historyText, latestBillMonths, type HistoryEntry } from '#lib/historyText.ts';
	import { loadLastGroup } from '#lib/lastGroup.ts';
	import { formatCents } from '#lib/money.ts';
	import { monthLabel } from '#lib/months.ts';
	import { loadMe } from '#lib/session.ts';
	import { formatDate, formatDateTime } from '#lib/dates.svelte.ts';

	type MonthSummary = components['schemas']['MonthSummary'];
	type Group = { id: number; name: string };

	let { data }: { data: { groups: Group[]; groupsError: unknown } } = $props();

	// The group comes from ?group=, else the last group shown on Splits, else
	// the first group.
	const groupParam = $derived(page.url.searchParams.get('group'));
	const group = $derived(
		data.groups.find((g) => String(g.id) === groupParam) ??
			data.groups.find((g) => g.id === loadLastGroup()) ??
			data.groups[0]
	);

	// Settled months, newest first, each with its settlement. Only the newest
	// can be reopened.
	let settled = $state<MonthSummary[] | null>(null);
	let settledFailure = $state<unknown>(null);

	// The change history, newest first, read a page at a time.
	let entries = $state<HistoryEntry[] | null>(null);
	let historyFailure = $state<unknown>(null);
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

	// /me sets the time zone and date format the dates and times show in.
	async function zone() {
		try {
			await loadMe();
		} catch {
			// Times then show in the device's time zone; the sections still load.
		}
	}

	async function loadSettled(groupId: number, s: number) {
		settled = null;
		settledFailure = null;
		try {
			const [list] = await Promise.all([
				call(api.GET('/groups/{groupId}/months', { params: { path: { groupId } } })),
				zone()
			]);
			if (s !== seq) return;
			// Newest first, as the server lists them.
			settled = list.filter((m) => m.settled && m.settledAt && m.settledBy != null);
		} catch (err) {
			if (s === seq) settledFailure = err;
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
		historyFailure = null;
		moreFailed = false;
		loadingMore = false;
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
		} catch (err) {
			if (s === seq) historyFailure = err;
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
			// A page for an earlier group load is dropped and leaves the new state alone.
			if (s === seq) loadingMore = false;
		}
	}

	const deletedBills = $derived(
		new Set(
			(entries ?? [])
				.filter((e) => e.kind === 'bill.deleted' && e.billId != null)
				.map((e) => e.billId!)
		)
	);

	// Older entries of a bill link to the month the bill is in now.
	const latestMonths = $derived(latestBillMonths(entries ?? []));

	function nameIn(v: MonthSummary, id: number): string {
		return v.people?.find((p) => p.id === id)?.name ?? 'Someone';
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
		<LoadFailed
			text="Groups could not be loaded."
			error={data.groupsError}
			onretry={() => refreshAll()}
		/>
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
				{#if settledFailure != null}
					<LoadFailed
						text="Settled months could not be loaded."
						error={settledFailure}
						onretry={() => loadSettled(group.id, seq)}
					/>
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
						{#each settled as v, i (v.month)}
							<li>
								<h3>{monthLabel(v.month)}</h3>
								<p class="muted">
									Settled by {nameIn(v, v.settledBy!)} on {formatDate(v.settledAt!)}
								</p>
								{#each v.transfers ?? [] as t, n (n)}
									<p>
										{nameIn(v, t.fromPersonId)} paid {nameIn(v, t.toPersonId)}
										{formatCents(t.cents)}
									</p>
								{:else}
									<p>Nobody owed anything.</p>
								{/each}
								{#if i === 0}
									<div class="action">
										<Button
											variant="secondary"
											needsConnection
											onclick={(e) => askReopen(e, v.month)}
										>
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
				{#if historyFailure != null}
					<LoadFailed
						text="The change history could not be loaded."
						error={historyFailure}
						onretry={() => loadHistory(group.id, seq)}
					/>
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
							{@const link = billLink(e, deletedBills, latestMonths)}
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
