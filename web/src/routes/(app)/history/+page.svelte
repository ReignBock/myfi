<script lang="ts">
	import { untrack } from 'svelte';
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import GroupPicker from '#lib/components/GroupPicker.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import PagedHistory from '#lib/components/PagedHistory.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { loadLastGroup } from '#lib/lastGroup.ts';
	import { formatCents } from '#lib/money.ts';
	import { monthLabel } from '#lib/months.ts';
	import { loadMe } from '#lib/session.ts';
	import { formatDate } from '#lib/dates.svelte.ts';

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

	// Goes up when a month is reopened, so the changes load again.
	let version = $state(0);

	// Each group load takes a number; an answer for an older load is dropped.
	let seq = 0;

	$effect(() => {
		const g = group;
		untrack(() => {
			if (g) void loadSettled(g.id, ++seq);
		});
	});

	function reload(groupId: number) {
		void loadSettled(groupId, ++seq);
		version++;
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

	// Every group's bill types, to name them in the changes. A change of type
	// reads only as changed when they cannot be loaded.
	let types = $state.raw<ReadonlyMap<number, string>>(new Map());

	$effect(() => {
		const ids = data.groups.map((g) => g.id);
		void Promise.all(
			ids.map((groupId) =>
				call(api.GET('/groups/{groupId}/bill-types', { params: { path: { groupId } } })).catch(
					() => []
				)
			)
		).then((lists) => (types = new Map(lists.flat().map((t) => [t.id, t.name]))));
	});

	// Everything the person can see: their groups, accounts, finance day panels
	// and profile.
	async function fetchPage(next: string | number | null) {
		const query = next == null ? {} : { cursor: String(next) };
		const p = await call(api.GET('/history', { params: { query } }));
		return { entries: p.entries, people: p.people, next: p.nextCursor ?? null };
	}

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
			reload(groupId);
		} catch (err) {
			if (err instanceof ApiError && err.status === 409) {
				reload(groupId);
				return err.problem.detail ?? err.problem.title;
			}
			return `${monthLabel(month)} could not be reopened. Try again.`;
		}
	}

	function pickGroup(id: number) {
		void goto(resolve(`/(app)/history?group=${id}`), { reset: false });
	}
</script>

<Page title="History">
	{#if data.groupsError}
		<LoadFailed
			text="Groups could not be loaded."
			error={data.groupsError}
			onretry={() => refreshAll()}
		/>
	{:else if group}
		<section class="part" aria-labelledby="settled-title">
			<div class="top">
				<h2 id="settled-title" tabindex="-1" bind:this={settledHeading}>Settled months</h2>
				<GroupPicker groups={data.groups} current={group.id} onpick={pickGroup} always />
			</div>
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

		<ConfirmDialog
			bind:this={reopenDialog}
			title={target ? `Reopen ${monthLabel(target)}?` : ''}
			confirmLabel="Reopen"
			busyLabel="Reopening"
			about={group.name}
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

	<section class="part" aria-labelledby="changes-title">
		<h2 id="changes-title">Changes</h2>
		<PagedHistory {fetchPage} {version} {types} label="changes" places />
	</section>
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
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.line) {
		height: var(--space-5);
	}
	.top {
		display: flex;
		flex-wrap: wrap;
		align-items: baseline;
		justify-content: space-between;
		column-gap: var(--space-4);
	}
</style>
