<script lang="ts">
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { page } from '$app/state';
	import FinanceDayNav from '#lib/components/FinanceDayNav.svelte';
	import FinanceDayPanel from '#lib/components/FinanceDayPanel.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import PageTabs from '#lib/components/PageTabs.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import Tags from '#lib/components/Tags.svelte';
	import { panelTabs } from '#lib/financeDayScreen.ts';
	import { currentTab } from '#lib/tabs.ts';
	import { loadMe } from '#lib/session.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { refreshWaiting } from '#lib/waiting.svelte.ts';
	import type { Tag } from '#lib/overview.ts';

	type FinanceDay = components['schemas']['FinanceDay'];

	// One finance day: a tab for each budget panel the person can see, Personal
	// first. ?on= opens a past finance day or the upcoming one, read-only
	// and without the look-ahead. The header stays while another day loads, so
	// the arrows keep their place and the focus. Until the person sets finance days, the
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

	// An answer here can settle something in the number waiting.
	async function reload() {
		await load(data.on, true);
		void refreshWaiting();
	}

	// The open panel: ?tab= names it, the first by default.
	const tabs = $derived(fd ? panelTabs(fd.panels, selfId) : []);
	const tab = $derived(
		currentTab(
			page.url,
			tabs.map((t) => t.id)
		)
	);
	const open = $derived(fd?.panels[tabs.findIndex((t) => t.id === tab)]);

	// The header shows the finance day read last, also while another loads.
	const headed = $derived(
		(status === 'ready' || status === 'loading') && fd?.financeDaysSet && fd.on ? fd : null
	);

	// The lines under the title: which finance day this is, and the open
	// panel's accounts.
	const dayTag = $derived.by((): Tag => {
		if (fd?.lookAheadShown) return { text: 'Current', tone: 'current' };
		if (fd?.upcoming) return { text: 'Upcoming', tone: 'upcoming' };
		return { text: 'Past', tone: 'past' };
	});
	const accountsLine = $derived(
		open?.accounts.length ? open.accounts.map((a) => a.shownName).join(', ') : 'No accounts'
	);

	let panelView = $state<FinanceDayPanel>();
	let menuButton = $state<HTMLButtonElement>();
</script>

<Page
	title={headed?.on ? `Finance day, ${formatDate(headed.on)}` : 'Finance day'}
	meta={headed ? headLines : undefined}
	actions={headed ? headActions : undefined}
>
	{#if status === 'failed'}
		<LoadFailed
			text="The finance day could not be loaded."
			error={failure}
			onretry={() => load(data.on)}
		/>
	{:else if status === 'later'}
		<div class="stack">
			<p>That day comes after your next finance day.</p>
			<p>
				<ButtonLink variant="secondary" href={resolve('/(app)/finance-day')}>
					Open the current finance day
				</ButtonLink>
			</p>
		</div>
	{:else if status === 'refused'}
		<div class="stack">
			<p>{problemText(failure, 'The finance day could not be shown.')}</p>
			<p>
				<ButtonLink variant="secondary" href={resolve('/(app)/finance-day')}>
					Open the current finance day
				</ButtonLink>
			</p>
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
			<p>
				<ButtonLink href={resolve('/(app)/profile')}>Set your finance days in Profile</ButtonLink>
			</p>
		</div>
	{:else if fd.panels.length === 0 || !open}
		<div class="stack">
			<p>No accounts yet.</p>
			<div class="starts">
				<ButtonLink href={resolve('/(app)/profile')}>Connect your bank in Profile</ButtonLink>
				<ButtonLink variant="secondary" href={resolve('/(app)/accounts/new')}>
					Add a manual account
				</ButtonLink>
			</div>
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

{#snippet headLines()}
	<Tags tags={[dayTag]} label="Finance day" start />
	{#if open}<p class="accounts">{accountsLine}</p>{/if}
{/snippet}

{#snippet headActions()}
	{#if fd}
		<FinanceDayNav
			earlier={fd.periodStartOn}
			later={fd.upcoming ? undefined : fd.nextOn}
			current={fd.lookAheadShown}
		/>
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
	.starts {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	p {
		margin: 0;
	}
	.accounts {
		color: var(--muted);
		font-size: var(--text-sm);
		overflow-wrap: anywhere;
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
