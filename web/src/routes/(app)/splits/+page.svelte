<script lang="ts">
	import { untrack } from 'svelte';
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import BillRow from '#lib/components/BillRow.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import Card from '#lib/components/Card.svelte';
	import GroupPicker from '#lib/components/GroupPicker.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import MonthPicker from '#lib/components/MonthPicker.svelte';
	import SettlementCard from '#lib/components/SettlementCard.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { formatCents, formatDifference, formatSplit } from '#lib/money.ts';
	import { isMonth, monthLabel, monthName, nextMonth } from '#lib/months.ts';
	import { saveLastGroup } from '#lib/lastGroup.ts';
	import { formatDate } from '#lib/dates.svelte.ts';

	type MonthView = components['schemas']['MonthView'];
	type MonthSummary = components['schemas']['MonthSummary'];
	type Group = { id: number; name: string };

	let { data }: { data: { groups: Group[]; groupsError: unknown } } = $props();

	// The group and month come from the address. A missing or unknown value
	// falls back to the first group and its current month, replacing the address.
	let lost = $state<number[]>([]);
	const groups = $derived(data.groups.filter((g) => !lost.includes(g.id)));
	const groupParam = $derived(page.url.searchParams.get('group'));
	const monthParam = $derived(page.url.searchParams.get('month'));
	const group = $derived(groups.find((g) => String(g.id) === groupParam));
	const month = $derived(isMonth(monthParam) ? monthParam : null);

	let view = $state<MonthView | null>(null);
	// The error of the last failed load, or null.
	let failure = $state<unknown>(null);
	let months = $state<MonthSummary[] | null>(null);
	let monthsFailed = $state(false);
	// A short note when the address named a group the person cannot open.
	let notice = $state<{ groupId: number; text: string } | null>(null);
	// Shown after a settle found the month changed.
	let changed = $state(false);

	// Each load takes a number; an answer for an older load is dropped.
	let seq = 0;

	// The query for a group and month. Both values are safe as they are: an ID
	// and a month already checked as YYYY-MM.
	function query(id: number, m?: string): string {
		return m ? `group=${id}&month=${m}` : `group=${id}`;
	}

	function replace(id: number, m?: string) {
		void goto(resolve(`/(app)/splits?${query(id, m)}`), { replace: true, reset: false });
	}

	function gone(e: unknown): boolean {
		return e instanceof ApiError && (e.status === 403 || e.status === 404);
	}

	// The tab bar's Add link opens the group shown here.
	$effect(() => {
		if (group) saveLastGroup(group.id);
	});

	$effect(() => {
		const args = [groups, groupParam, group, month] as const;
		untrack(() => route(...args));
	});

	function route(list: Group[], param: string | null, g: Group | undefined, m: string | null) {
		if (data.groupsError || list.length === 0) return;
		if (!g) {
			const first = list[0]!;
			if (param !== null) {
				notice = {
					groupId: first.id,
					text: `That group is not available. This shows ${first.name}.`
				};
			}
			replace(first.id);
			return;
		}
		if (!m) {
			void openCurrentMonth(g);
			return;
		}
		void load(g, m);
	}

	// The person left the group or it is gone: reload the groups and fall back.
	async function lose(g: Group) {
		lost = [...lost, g.id];
		await refreshAll();
	}

	async function openCurrentMonth(g: Group) {
		const s = ++seq;
		view = null;
		failure = null;
		try {
			const full = await call(
				api.GET('/groups/{groupId}', { params: { path: { groupId: g.id } } })
			);
			if (s !== seq) return;
			replace(g.id, full.currentMonth);
		} catch (e) {
			if (s !== seq) return;
			if (gone(e)) await lose(g);
			else failure = e;
		}
	}

	async function loadMonths(groupId: number, s: number) {
		months = null;
		monthsFailed = false;
		try {
			const list = await call(
				api.GET('/groups/{groupId}/months', { params: { path: { groupId } } })
			);
			if (s === seq) months = list;
		} catch {
			if (s === seq) monthsFailed = true;
		}
	}

	function fetchView(groupId: number, m: string): Promise<MonthView> {
		return call(
			api.GET('/groups/{groupId}/months/{month}', { params: { path: { groupId, month: m } } })
		);
	}

	async function load(g: Group, m: string) {
		const s = ++seq;
		view = null;
		failure = null;
		changed = false;
		void loadMonths(g.id, s);
		try {
			const v = await fetchView(g.id, m);
			if (s === seq) view = v;
		} catch (e) {
			if (s !== seq) return;
			if (gone(e)) await lose(g);
			else failure = e;
		}
	}

	function retry() {
		if (group && month) void load(group, month);
		else if (group) void openCurrentMonth(group);
	}

	function pickMonth(m: string) {
		if (!group || m === month) return;
		changed = false;
		notice = null;
		void goto(resolve(`/(app)/splits?${query(group.id, m)}`), { reset: false });
	}

	function pickGroup(id: number) {
		changed = false;
		notice = null;
		void goto(resolve(`/(app)/splits?${query(id)}`), { reset: false });
	}

	async function settle(): Promise<'done' | 'stale'> {
		const v = view!;
		const g = group!;
		const s = seq;
		try {
			const settled = await call(
				api.POST('/groups/{groupId}/months/{month}/settle', {
					params: { path: { groupId: g.id, month: v.month } },
					body: { version: v.version }
				})
			);
			if (s === seq) {
				view = settled;
				changed = false;
				void loadMonths(g.id, s);
			}
			return 'done';
		} catch (e) {
			// A changed or already settled month: show the month as it is now.
			if (!(e instanceof ApiError) || e.status !== 409) throw e;
			try {
				const fresh = await fetchView(g.id, v.month);
				if (s === seq) {
					view = fresh;
					changed = true;
					void loadMonths(g.id, s);
				}
			} catch (err) {
				if (s === seq) {
					view = null;
					failure = err;
				}
			}
			return 'stale';
		}
	}

	const people = $derived(new Map((view?.people ?? []).map((p) => [p.id, p])));

	// Overdue bills move to the first unsettled month after this one.
	const moveTo = $derived.by(() => {
		if (!view) return '';
		const settled = new Set((months ?? []).filter((x) => x.settled).map((x) => x.month));
		let n = nextMonth(view.month);
		while (settled.has(n)) n = nextMonth(n);
		return monthName(n);
	});

	const monthChoices = $derived.by(() => {
		if (!months || !month) return null;
		const all = new Set([month, ...months.map((x) => x.month)]);
		return [...all].sort().reverse();
	});
</script>

{#if data.groupsError}
	<h1>Splits</h1>
	<Card>
		<LoadFailed
			text="Groups could not be loaded."
			error={data.groupsError}
			onretry={() => refreshAll()}
		/>
	</Card>
{:else if groups.length === 0}
	<h1>Splits</h1>
	<Card>
		<p class="lead">Create a group to start splitting bills</p>
		<ButtonLink href={resolve('/(app)/groups/new')}>Create a group</ButtonLink>
	</Card>
{:else}
	<header class="top">
		<div>
			<h1>
				<span class="visually-hidden">Splits: </span>{#if group}<a
						class="settings"
						href={resolve('/(app)/groups/[id]/settings', { id: String(group.id) })}
					>
						{group.name}<span class="visually-hidden">, group settings</span>
					</a>{/if}
			</h1>
			{#if month}
				<p class="sub">{monthLabel(month)}</p>
			{/if}
		</div>
		{#if group && month}
			<MonthPicker
				{month}
				months={monthChoices}
				failed={monthsFailed}
				onpick={pickMonth}
				onretry={() => loadMonths(group.id, seq)}
			/>
		{/if}
	</header>
	{#if group}
		<GroupPicker {groups} current={group.id} onpick={pickGroup} />
	{/if}

	{#if notice && group?.id === notice.groupId}
		<p class="notice" role="status">{notice.text}</p>
	{/if}

	{#if failure != null}
		<Card>
			<LoadFailed text="This month could not be loaded." error={failure} onretry={retry} />
		</Card>
	{:else if !view || !group}
		<div class="grid" role="status" aria-label="Loading">
			<Card>
				<div class="stack">
					<Skeleton class="short" />
					<Skeleton class="big" />
					<Skeleton class="line" />
					<Skeleton class="button" />
				</div>
			</Card>
			<Card>
				<div class="stack">
					<Skeleton class="short" />
					<Skeleton class="line" />
					<Skeleton class="line" />
					<Skeleton class="line" />
				</div>
			</Card>
		</div>
	{:else}
		{#if changed}
			<p class="notice" role="status">Something changed. Check the new amounts.</p>
		{/if}
		<div class="grid">
			<SettlementCard {view} {people} {moveTo} onsettle={settle} />
			<section class="bills" aria-labelledby="bills-title">
				<Card>
					<div class="sect">
						<h2 id="bills-title">Shared bills</h2>
						{#if !view.settled}
							<a href="{resolve('/(app)/add')}?group={group.id}">Add bill</a>
						{/if}
					</div>
					{#if view.bills.length === 0}
						<p class="muted">No bills in {monthName(view.month)}.</p>
					{:else}
						<ul class="phone-only">
							{#each view.bills as b (b.id)}
								<li><BillRow bill={b} payer={people.get(b.payerId)} /></li>
							{/each}
						</ul>
						<table class="desktop-only">
							<thead>
								<tr>
									<th>Bill</th>
									<th>Paid by</th>
									<th>Split</th>
									<th class="r">Expected</th>
									<th class="r">Actual</th>
								</tr>
							</thead>
							<tbody>
								{#each view.bills as b (b.id)}
									{@const difference = formatDifference(b.actualCents, b.expectedCents)}
									<tr>
										<td>
											<a
												href="{resolve('/(app)/bills/[id]', {
													id: String(b.id)
												})}?group={b.groupId}&month={b.month}"
											>
												{b.payee}
											</a>
											<span class="meta">{b.billTypeName}, {formatDate(b.date)}</span>
											{#if b.comment}
												<span class="note">{b.comment}</span>
											{/if}
										</td>
										<td>{people.get(b.payerId)?.name ?? 'Unknown'}</td>
										<td>{formatSplit(b.portions)}</td>
										<td class="r muted">
											{b.expectedCents != null ? formatCents(b.expectedCents) : 'n/a'}
										</td>
										<td class="r">
											{#if b.actualCents != null}
												{formatCents(b.actualCents)}
											{/if}
											{#if difference}
												<span class="diff">{difference}</span>
											{/if}
											{#if b.overdue}
												<span class="diff">Overdue</span>
											{:else if b.actualCents == null}
												<span class="muted">Not entered</span>
											{/if}
										</td>
									</tr>
								{/each}
							</tbody>
						</table>
					{/if}
				</Card>
			</section>
		</div>
	{/if}
{/if}

<style>
	p {
		margin: 0;
	}
	.lead {
		margin-bottom: var(--space-3);
	}
	.top {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: var(--space-3);
		margin-bottom: var(--space-3);
	}
	.top h1 {
		font-size: var(--text-md);
	}
	.settings {
		color: inherit;
		text-underline-offset: 4px;
	}
	.sub,
	.muted,
	.meta {
		color: var(--muted);
	}
	.sub,
	.meta {
		font-size: var(--text-xs);
	}
	.notice {
		margin-bottom: var(--space-3);
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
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
	}
	.stack :global(.short) {
		width: 40%;
	}
	.stack :global(.big) {
		height: var(--space-4);
	}
	.stack :global(.line) {
		height: var(--space-5);
	}
	.stack :global(.button) {
		height: 44px;
	}
	.sect {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		margin-bottom: var(--space-2);
	}
	.sect h2 {
		font-size: var(--text-sm);
	}
	.sect a {
		font-weight: 600;
		text-decoration: none;
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li + li {
		border-top: 1px solid var(--border);
	}
	table {
		width: 100%;
		border-collapse: collapse;
	}
	th {
		padding: var(--space-2);
		border-bottom: 1px solid var(--border);
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
		text-align: left;
	}
	td {
		padding: var(--space-2);
		border-bottom: 1px solid var(--border);
		vertical-align: top;
	}
	td a {
		color: var(--text);
		font-weight: 600;
	}
	td .meta,
	td .note,
	td .diff {
		display: block;
	}
	.r {
		text-align: right;
	}
	.note {
		margin-top: var(--space-2);
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.diff {
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.desktop-only {
		display: none;
	}
	@media (min-width: 768px) {
		.phone-only {
			display: none;
		}
		.desktop-only {
			display: table;
		}
		.top h1 {
			font-size: var(--text-lg);
		}
	}
	@media (min-width: 1024px) {
		.grid {
			grid-template-columns: 320px 1fr;
		}
	}
</style>
