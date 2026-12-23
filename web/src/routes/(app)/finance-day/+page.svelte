<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { page } from '$app/state';
	import FinanceDayPanel from '#lib/components/FinanceDayPanel.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import PageTabs from '#lib/components/PageTabs.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { panelTabs } from '#lib/financeDayScreen.ts';
	import { currentTab } from '#lib/tabs.ts';
	import { loadMe } from '#lib/session.ts';
	import { formatDate } from '#lib/dates.svelte.ts';

	type FinanceDay = components['schemas']['FinanceDay'];

	// One finance day: a tab for each budget panel the person can see, Personal
	// first. ?on= opens a past finance day, read-only
	// and without the look-ahead. Until the person sets finance days, the
	// page asks for them and shows nothing else.

	let { data }: { data: { on: string | null } } = $props();

	let fd = $state.raw<FinanceDay | null>(null);
	let status = $state<'loading' | 'ready' | 'failed' | 'later' | 'refused'>('loading');
	let failure = $state<unknown>(null);
	let selfId = $state<number | undefined>(undefined);
	let today = $state('');
	let accountNames = $state.raw<ReadonlyMap<number, string>>(new Map());

	let seq = 0;

	$effect(() => {
		const on = data.on;
		untrack(() => void load(on));
	});

	// A quiet load keeps what the page shows while it runs and when it fails.
	// The panels show once the person is known too: their names are left out
	// of panel titles, today starts the pay form, and history shows their times.
	// The caller's accounts name the other half of a possible transfer outside
	// a panel; without them it reads "another account".
	async function load(on: string | null, quiet = false) {
		const s = ++seq;
		if (!quiet) {
			status = 'loading';
			failure = null;
		}
		try {
			const [got, me, list] = await Promise.all([
				call(api.GET('/finance-day', { params: { query: on ? { on } : {} } })),
				loadMe(),
				call(api.GET('/accounts')).catch(() => [])
			]);
			if (s !== seq) return;
			fd = got;
			selfId = me.person?.id;
			today = me.today;
			accountNames = new Map(list.map((a) => [a.id, a.shownName]));
			status = 'ready';
		} catch (e) {
			if (s !== seq || quiet) return;
			failure = e;
			if (e instanceof ApiError && e.status === 422) {
				status = e.problem.field === 'on' ? 'later' : 'refused';
			} else {
				status = 'failed';
			}
		}
	}

	const reload = () => load(data.on, true);

	// The open panel: ?tab= names it, the first by default.
	const tabs = $derived(fd ? panelTabs(fd.panels, selfId) : []);
	const tab = $derived(
		currentTab(
			page.url,
			tabs.map((t) => t.id)
		)
	);
	const open = $derived(fd?.panels[tabs.findIndex((t) => t.id === tab)]);

	// The line under the title: the open panel's accounts, and Read-only on
	// a past finance day.
	const note = $derived.by(() => {
		if (!fd || status !== 'ready' || !open) return undefined;
		const accounts =
			open.accounts.length === 0 ? 'No accounts' : open.accounts.map((a) => a.shownName).join(', ');
		return fd.lookAheadShown ? accounts : `Read-only -- ${accounts}`;
	});

	let panelView = $state<FinanceDayPanel>();
	let menuButton = $state<HTMLButtonElement>();
</script>

<Page
	title={fd && status === 'ready' && fd.on ? `Finance day, ${formatDate(fd.on)}` : 'Finance day'}
	{note}
	actions={fd && status === 'ready' && fd.financeDaysSet ? headActions : undefined}
>
	{#if status === 'failed'}
		<LoadFailed
			text="The finance day could not be loaded."
			error={failure}
			onretry={() => load(data.on)}
		/>
	{:else if status === 'later'}
		<div class="stack">
			<p>That day comes after your current finance day.</p>
			<p><a href={resolve('/(app)/finance-day')}>Open the current finance day</a></p>
		</div>
	{:else if status === 'refused'}
		<div class="stack">
			<p>{problemText(failure, 'The finance day could not be shown.')}</p>
			<p><a href={resolve('/(app)/finance-day')}>Open the current finance day</a></p>
		</div>
	{:else if status === 'loading' || !fd}
		<div class="stack" role="status" aria-label="Loading">
			<Skeleton class="fd-skeleton-short" />
			<Skeleton class="fd-skeleton-line" />
			<Skeleton class="fd-skeleton-line" />
			<Skeleton class="fd-skeleton-line" />
		</div>
	{:else if !fd.financeDaysSet}
		<div class="stack">
			<p>Set your finance days first.</p>
			<p><a href={resolve('/(app)/profile')}>Set your finance days in Profile</a></p>
		</div>
	{:else if fd.panels.length === 0 || !open}
		<div class="stack">
			<p>No accounts yet.</p>
			<p><a href={resolve('/(app)/accounts/new')}>Add a manual account</a></p>
			<p><a href={resolve('/(app)/profile')}>Connect your bank in Profile</a></p>
		</div>
	{:else}
		{#if tabs.length > 1}
			<PageTabs label="Panels" {tabs} current={tab} />
		{/if}
		{#key tab}
			<FinanceDayPanel
				bind:this={panelView}
				panel={open}
				period={fd}
				current={fd.lookAheadShown}
				{selfId}
				{today}
				{accountNames}
				onchanged={reload}
			/>
		{/key}
	{/if}
</Page>

{#snippet headActions()}
	{#if fd}
		<nav class="days" aria-label="Finance days">
			{#if fd.periodStartOn}
				<a href="{resolve('/(app)/finance-day')}?on={fd.periodStartOn}">Earlier</a>
			{/if}
			{#if !fd.lookAheadShown && fd.nextOn}
				<a href="{resolve('/(app)/finance-day')}?on={fd.nextOn}">Later</a>
				<a href={resolve('/(app)/finance-day')}>Current</a>
			{/if}
		</nav>
		{#if open}
			<button
				type="button"
				class="menu-button"
				bind:this={menuButton}
				aria-label="Panel menu"
				aria-haspopup="dialog"
				onclick={() => menuButton && panelView?.openMenu(menuButton)}
			>
				<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
					<path d="M4 6h16M4 12h16M4 18h16" stroke="currentColor" stroke-width="2" />
				</svg>
			</button>
		{/if}
	{/if}
{/snippet}

<style>
	p {
		margin: 0;
	}
	.days {
		display: flex;
		align-items: center;
		gap: var(--space-3);
		font-size: var(--text-sm);
	}
	.days:empty {
		display: none;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	.stack :global(.fd-skeleton-short) {
		width: 40%;
	}
	.stack :global(.fd-skeleton-line) {
		height: var(--space-5);
	}
</style>
