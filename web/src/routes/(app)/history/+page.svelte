<script lang="ts">
	import { untrack } from 'svelte';
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import GroupPicker from '#lib/components/GroupPicker.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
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

<Page title="History" note={group?.name}>
	{#if data.groupsError}
		<LoadFailed
			text="Groups could not be loaded."
			error={data.groupsError}
			onretry={() => refreshAll()}
		/>
	{:else if !group}
		<div class="empty">
			<p>Create a group to start splitting bills</p>
			<div><ButtonLink href={resolve('/(app)/groups/new')}>Create a group</ButtonLink></div>
		</div>
	{:else}
		<GroupPicker groups={data.groups} current={group.id} onpick={pickGroup} />

		<section class="part" aria-labelledby="settled-title">
			<h2 id="settled-title" tabindex="-1" bind:this={settledHeading}>Settled months</h2>
			{#if settledFailure != null}
				<LoadFailed
					text="Settled months could not be loaded."
					error={settledFailure}
					onretry={() => loadSettled(group.id, seq)}
				/>
			{:else if settled === null}
				<div class="stack" role="status" aria-label="Loading settled months">
					<Skeleton class="line" />
					<Skeleton class="line" />
				</div>
			{:else if settled.length === 0}
				<p class="muted">No months are settled yet.</p>
			{:else}
				<table class="data">
					<thead>
						<tr>
							<th scope="col">Month</th>
							<th scope="col">Transfers</th>
							<th scope="col" class="act"><span class="visually-hidden">Actions</span></th>
						</tr>
					</thead>
					<tbody>
						{#each settled as v, i (v.month)}
							<tr>
								<td class="desc">
									<span class="name">{monthLabel(v.month)}</span><span class="note">
										Settled by {nameIn(v, v.settledBy!)} on {formatDate(v.settledAt!)}
									</span>
								</td>
								<td>
									{#each v.transfers ?? [] as t, n (n)}
										<p>
											{nameIn(v, t.fromPersonId)} paid {nameIn(v, t.toPersonId)}
											{formatCents(t.cents)}
										</p>
									{:else}
										<p>Nobody owed anything.</p>
									{/each}
								</td>
								<td class="reopen">
									{#if i === 0}
										<Button
											variant="secondary"
											needsConnection
											onclick={(e) => askReopen(e, v.month)}
										>
											<span aria-hidden="true">Reopen</span>
											<span class="visually-hidden">Reopen {monthLabel(v.month)}</span>
										</Button>
									{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
			{/if}
		</section>

		<section class="part" aria-labelledby="changes-title">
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
						<Skeleton class="line" />
					{/each}
				</div>
			{:else if entries.length === 0}
				<p class="muted">No changes yet.</p>
			{:else}
				<table class="data">
					<thead>
						<tr>
							<th scope="col">When</th>
							<th scope="col">Change</th>
						</tr>
					</thead>
					<tbody>
						{#each entries as e (e.id)}
							{@const text = historyText(e, names, types)}
							{@const link = billLink(e, deletedBills, latestMonths)}
							<tr>
								<td class="date"><time datetime={e.at}>{formatDateTime(e.at)}</time></td>
								<td class="desc">
									{#if link}
										<a
											href="{resolve('/(app)/bills/[id]', {
												id: String(link.billId)
											})}?group={group.id}&month={link.month}"
										>
											{text.title}
										</a>
									{:else}
										<span class="name">{text.title}</span>
									{/if}
									{#if text.changes.length > 0}
										<ul class="changes">
											{#each text.changes as c, i (i)}
												<li>{c}</li>
											{/each}
										</ul>
									{/if}
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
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
</Page>

<style>
	h2 {
		margin-bottom: var(--space-3);
		font-size: var(--text-md);
		font-weight: 600;
	}
	h2:focus {
		outline: none;
	}
	p {
		margin: 0;
	}
	.part {
		padding: var(--space-4) 0;
	}
	.part:first-of-type {
		padding-top: 0;
	}
	.part + .part {
		border-top: 1px solid var(--border);
	}
	.empty {
		display: grid;
		gap: var(--space-3);
	}
	.muted {
		color: var(--muted);
	}
	.name {
		font-weight: 500;
	}
	table.data td {
		vertical-align: top;
	}
	td.reopen {
		width: 1%;
		text-align: right;
		white-space: nowrap;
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
	.changes {
		margin: var(--space-1) 0 0;
		padding-left: var(--space-3);
	}
	.action {
		margin-top: var(--space-3);
	}
</style>
