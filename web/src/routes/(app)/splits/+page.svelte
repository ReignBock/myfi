<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import BillsTabs from '#lib/components/BillsTabs.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import GroupPicker from '#lib/components/GroupPicker.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import MonthPicker from '#lib/components/MonthPicker.svelte';
	import Facts from '#lib/components/Facts.svelte';
	import Page from '#lib/components/Page.svelte';
	import Popup from '#lib/components/Popup.svelte';
	import Section from '#lib/components/Section.svelte';
	import Settlement from '#lib/components/Settlement.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import SplitEntryForm, { readEntry, type OpenEntry } from '#lib/components/SplitEntryForm.svelte';
	import { formatCents, formatDifference, formatSplit } from '#lib/money.ts';
	import { isMonth, monthName } from '#lib/months.ts';
	import { saveLastGroup } from '#lib/lastGroup.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { popupOpen } from '#lib/popup.ts';
	import { entryQuery } from '#lib/splitEntry.ts';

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
	const entryId = $derived(Number(page.url.searchParams.get('entry')) || null);

	let view = $state<MonthView | null>(null);
	// The group that view is of.
	let viewGroup = $state<number | null>(null);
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

	// A form that splits a bill starts with the group shown here.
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
			// An address that names a payment may leave its month out.
			const id = entryId;
			const shown = id
				? await call(
						api.GET('/groups/{groupId}/entries/{entryId}', {
							params: { path: { groupId: g.id, entryId: id } }
						})
					).catch((e: unknown) => {
						if (gone(e)) return null;
						throw e;
					})
				: null;
			if (s !== seq) return;
			if (id && shown) {
				void goto(resolve(`/(app)/splits?${entryQuery(g.id, id, shown.entry.month)}`), {
					replace: true,
					reset: false
				});
				return;
			}
			const full = await call(
				api.GET('/groups/{groupId}', { params: { path: { groupId: g.id } } })
			);
			if (s !== seq) return;
			if (id) notice = { groupId: g.id, text: gonePayment };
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
			if (s !== seq) return;
			viewGroup = g.id;
			view = v;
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

	function billHref(id: number, due?: string): string {
		return `${resolve('/(app)/bills/[id]', { id: String(id) })}${due ? `?due=${due}` : ''}`;
	}

	/**
	 * What a row opens: its bill at the due date, or for one transaction split alone that
	 * transaction on its account. Someone who can open neither gets a form for the
	 * payment, over this page.
	 */
	function rowHref(b: MonthView['bills'][number]): string {
		if (b.billId != null) return billHref(b.billId, b.scheduledOn);
		if (b.accountId != null)
			return `${resolve('/(app)/accounts/[id]', { id: String(b.accountId) })}?transaction=${b.transactionId}`;
		return resolve(`/(app)/splits?${entryQuery(b.groupId, b.entryId, b.month)}`);
	}

	// The payment that ?entry= names, in a popup under its row. Closing it takes it
	// out of the address, and an address that names another one, or none, closes it.
	const gonePayment = 'That bill is no longer split.';
	let entryPopup = $state<Popup>();
	let opened = $state.raw<OpenEntry | null>(null);
	/** The month to show once the popup is closed. */
	let nextMonthShown: string | null = null;

	const shownView = $derived(view !== null && viewGroup === group?.id && view.month === month);
	$effect(() => {
		const [g, id, ready] = [group, entryId, shownView];
		untrack(() => {
			if (opened && !named(opened)) entryPopup?.close();
			if (g && id && ready) void openEntry(g.id, id);
		});
	});

	/** Whether the address still names the payment that the popup holds. */
	function named(o: OpenEntry): boolean {
		const { groupId, entryId: id } = o.detail.entry;
		return group?.id === groupId && entryId === id;
	}

	async function openEntry(groupId: number, id: number) {
		const shows = () => opened !== null && named(opened) && !!entryPopup?.isOpen();
		if (shows()) return;
		const still = () => group?.id === groupId && entryId === id;
		let read: OpenEntry;
		try {
			read = await readEntry(groupId, id);
		} catch (e) {
			if (!still()) return;
			notice = {
				groupId,
				text: gone(e) ? gonePayment : 'The bill could not be loaded. Try again.'
			};
			replace(groupId, month ?? undefined);
			return;
		}
		// Another read of the same payment can have opened it.
		if (!still() || shows()) return;
		if (popupOpen()) {
			replace(groupId, month ?? undefined);
			return;
		}
		const { billId, scheduledOn } = read.detail.entry;
		if (billId != null) {
			// eslint-disable-next-line svelte/no-navigation-without-resolve -- billHref resolves it
			void goto(billHref(billId, scheduledOn), { replace: true });
			return;
		}
		notice = null;
		// The rows as they are, for the focus after this one is removed.
		const rows = (view?.bills ?? []).map((b) => b.entryId);
		nextRow = rows[rows.indexOf(id) + 1] ?? rows.at(-2) ?? null;
		opened = read;
		await tick();
		const from = document.getElementById(`entry-${id}`) ?? document.getElementById('bills-title');
		from?.scrollIntoView({ block: 'nearest' });
		if (from) entryPopup?.open(from);
	}

	/** Reads the month again after a save. A popup that goes on to another month does without. */
	async function entrySaved(m: string, saved: OpenEntry) {
		const { groupId } = saved.detail.entry;
		if (group?.id !== groupId || !view || (m !== month && opened === saved)) return;
		const s = seq;
		void loadMonths(groupId, s);
		const fresh = await fetchView(groupId, view.month).catch(() => null);
		if (fresh && s === seq) view = fresh;
	}

	/** Closes the popup after a save, on the month that the payment counts in now. */
	function entryDone(m: string) {
		nextMonthShown = m;
		entryPopup?.close();
	}

	// The row after the open one, or the last one before it.
	let nextRow: number | null = null;

	function entryClosed() {
		const [was, m, next] = [opened, nextMonthShown, nextRow];
		opened = null;
		nextMonthShown = null;
		if (!was || !group) return;
		if (named(was)) replace(group.id, m ?? month ?? undefined);
		void keepFocus(was.detail.entry.entryId, next);
	}

	/** After a removal, whose row is gone: the focus goes to the next row, or the heading. */
	async function keepFocus(id: number, next: number | null) {
		await tick();
		if (document.activeElement !== document.body) return;
		const row = (n: number | null) => document.getElementById(`entry-${n}`);
		const heading = document.getElementById('bills-title');
		if (heading) heading.tabIndex = -1;
		(row(id) ?? row(next) ?? heading)?.focus();
	}

	const people = $derived(new Map((view?.people ?? []).map((p) => [p.id, p])));

	// Where overdue bills go when the month is settled.
	const moveTo = $derived(view?.moveTo ? monthName(view.moveTo) : '');

	const monthChoices = $derived.by(() => {
		if (!months || !month) return null;
		const all = new Set([month, ...months.map((x) => x.month)]);
		return [...all].sort().reverse();
	});

	// The group's menu: its settings, used rarely.
	let menu = $state<Popup>();
	let menuButton = $state<HTMLButtonElement>();
</script>

<BillsTabs current="splits" />
<Page title={group?.name ?? 'Splits'} actions={group && month ? headActions : undefined}>
	{#if data.groupsError}
		<LoadFailed
			text="Groups could not be loaded."
			error={data.groupsError}
			onretry={() => refreshAll()}
		/>
	{:else if groups.length === 0}
		<p class="muted lead">No groups yet.</p>
		<ButtonLink href={resolve('/(app)/groups/new')}>Create a group</ButtonLink>
	{:else}
		{#if group}
			<GroupPicker {groups} current={group.id} onpick={pickGroup} />
		{/if}

		{#if notice && group?.id === notice.groupId}
			<p class="notice" role="status">{notice.text}</p>
		{/if}

		{#if failure != null}
			<LoadFailed text="This month could not be loaded." error={failure} onretry={retry} />
		{:else if !view || !group}
			<div class="stack" role="status" aria-label="Loading">
				<Skeleton class="short" />
				<Skeleton class="big" />
				{#each [1, 2, 3, 4] as n (n)}
					<Skeleton class="line" />
				{/each}
			</div>
		{:else}
			{#if changed}
				<p class="notice" role="status">Something changed. Check the new amounts.</p>
			{/if}
			<Settlement {view} group={group.name} {people} {moveTo} onsettle={settle} />
			<Section title="Shared bills" id="bills-title">
				{#if view.bills.length === 0}
					<p class="muted">No bills in {monthName(view.month)}.</p>
				{:else}
					<table class="data">
						<thead>
							<tr>
								<th scope="col">Bill</th>
								<th scope="col" class="wide">Paid by</th>
								<th scope="col" class="wide">Split</th>
								<th scope="col" class="amt wide">Expected</th>
								<th scope="col" class="amt">Actual</th>
							</tr>
						</thead>
						<tbody>
							{#each view.bills as b (b.entryId)}
								{const difference = $derived(formatDifference(b.actualCents, b.expectedCents))}
								{const payer = $derived(people.get(b.payerId)?.name ?? 'Unknown')}
								<tr>
									<td class="desc">
										<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- rowHref resolves it -->
										<a id="entry-{b.entryId}" href={rowHref(b)}>{b.name}</a><span class="note">
											<Facts facts={[b.billTypeName, formatDate(b.date)]} />
										</span><span class="note phone">
											<Facts facts={[payer, formatSplit(b.portions)]} />
										</span>
										{#if b.comment}
											<span class="comment">{b.comment}</span>
										{/if}
									</td>
									<td class="wide">{payer}</td>
									<td class="wide">{formatSplit(b.portions)}</td>
									<td class="amt wide muted">
										{b.expectedCents != null ? formatCents(b.expectedCents) : 'n/a'}
									</td>
									<td class="amt">
										{#if b.actualCents != null}
											{formatCents(b.actualCents)}
										{/if}
										{#if b.expectedCents != null}
											<span class="sub phone">expected {formatCents(b.expectedCents)}</span>
										{/if}
										{#if difference}
											<span class="sub diff">{difference}</span>
										{/if}
										{#if b.overdue}
											<span class="sub diff">Overdue</span>
										{:else if b.actualCents == null}
											<span class="sub muted">Not entered</span>
										{/if}
									</td>
								</tr>
							{/each}
						</tbody>
					</table>
				{/if}
			</Section>
		{/if}
	{/if}
</Page>

<Popup bind:this={entryPopup} label={opened?.detail.entry.name ?? 'Split'} onclose={entryClosed}>
	{#key opened}{#if opened}
			<div class="menu-body">
				<h2 class="popup-title">{opened.detail.entry.name}</h2>
				<SplitEntryForm
					open={opened}
					onsaved={entrySaved}
					ondone={entryDone}
					oncancel={() => entryPopup?.close()}
				/>
			</div>
		{/if}{/key}
</Popup>

{#snippet headActions()}
	{#if group && month}
		<MonthPicker
			{month}
			months={monthChoices}
			failed={monthsFailed}
			onpick={pickMonth}
			onretry={() => loadMonths(group.id, seq)}
		/>
		{#if view && !view.settled}
			<ButtonLink variant="secondary" href="{resolve('/(app)/add')}?group={group.id}">
				Add bill
			</ButtonLink>
		{/if}
		<button
			type="button"
			class="menu-button"
			bind:this={menuButton}
			aria-label="Group menu"
			aria-haspopup="dialog"
			onclick={() => menuButton && menu?.open(menuButton)}
		>
			<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
				<path d="M4 6h16M4 12h16M4 18h16" stroke="currentColor" stroke-width="2" />
			</svg>
		</button>
		<Popup bind:this={menu} label="Group menu" heading={group.name}>
			<ul class="menu-list">
				<li>
					<a href={resolve('/(app)/groups/[id]/settings', { id: String(group.id) })}>
						Group settings
					</a>
				</li>
			</ul>
		</Popup>
	{/if}
{/snippet}

<style>
	p {
		margin: 0;
	}
	.lead {
		margin-bottom: var(--space-3);
	}
	.muted {
		color: var(--muted);
	}
	.notice {
		margin-bottom: var(--space-3);
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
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
	tbody td {
		vertical-align: top;
	}
	.sub,
	.comment {
		display: block;
		font-size: var(--text-xs);
	}
	.comment {
		margin-top: var(--space-2);
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--muted);
	}
	.diff {
		color: var(--attention);
		font-weight: 600;
	}
	.phone {
		display: none;
	}
	@media (max-width: 767px) {
		.wide {
			display: none;
		}
		.phone {
			display: block;
		}
		.sub.phone {
			color: var(--muted);
		}
	}
</style>
