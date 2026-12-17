<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Card from '#lib/components/Card.svelte';
	import FinanceDayPanel from '#lib/components/FinanceDayPanel.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { loadMe } from '#lib/session.ts';
	import { formatDate } from '#lib/dates.svelte.ts';

	type FinanceDay = components['schemas']['FinanceDay'];

	// One finance day: each budget panel the person can see, Mine first,
	// worked through steps 1 to 4. ?on= opens a past finance day, read-only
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
</script>

<header class="top">
	<h1>
		{fd && status === 'ready' && fd.on ? `Finance day, ${formatDate(fd.on)}` : 'Finance day'}
	</h1>
	{#if fd && status === 'ready' && fd.financeDaysSet}
		<nav class="days" aria-label="Finance days">
			{#if fd.periodStartOn}
				<a href="{resolve('/(app)/finance-day')}?on={fd.periodStartOn}">Earlier</a>
			{/if}
			{#if !fd.lookAheadShown && fd.nextOn}
				<a href="{resolve('/(app)/finance-day')}?on={fd.nextOn}">Later</a>
				<a href={resolve('/(app)/finance-day')}>Current</a>
			{/if}
		</nav>
	{/if}
</header>

{#if status === 'failed'}
	<Card>
		<LoadFailed
			text="The finance day could not be loaded."
			error={failure}
			onretry={() => load(data.on)}
		/>
	</Card>
{:else if status === 'later'}
	<Card>
		<div class="stack">
			<p>That day comes after your current finance day.</p>
			<p><a href={resolve('/(app)/finance-day')}>Open the current finance day</a></p>
		</div>
	</Card>
{:else if status === 'refused'}
	<Card>
		<div class="stack">
			<p>{problemText(failure, 'The finance day could not be shown.')}</p>
			<p><a href={resolve('/(app)/finance-day')}>Open the current finance day</a></p>
		</div>
	</Card>
{:else if status === 'loading' || !fd}
	<div class="stack" role="status" aria-label="Loading">
		{#each [1, 2] as n (n)}
			<Card>
				<div class="stack">
					<Skeleton class="fd-skeleton-short" />
					<Skeleton class="fd-skeleton-line" />
					<Skeleton class="fd-skeleton-line" />
					<Skeleton class="fd-skeleton-line" />
				</div>
			</Card>
		{/each}
	</div>
{:else if !fd.financeDaysSet}
	<Card>
		<div class="stack">
			<p>Set your finance days first. Each finance day reviews what you spent and looks ahead.</p>
			<p><a href={resolve('/(app)/profile')}>Set your finance days in Profile</a></p>
		</div>
	</Card>
{:else if fd.panels.length === 0}
	<Card>
		<div class="stack">
			<p>No accounts yet.</p>
			<p><a href={resolve('/(app)/accounts/new')}>Add a manual account</a></p>
			<p><a href={resolve('/(app)/profile')}>Connect your bank in Profile</a></p>
		</div>
	</Card>
{:else}
	{#if !fd.lookAheadShown}
		<p class="note">A past finance day, worked out from today's data. It is read-only.</p>
	{/if}
	<div class="stack panels">
		{#each fd.panels as panel (panel.members.map((m) => m.id).join(' '))}
			<FinanceDayPanel
				{panel}
				period={fd}
				current={fd.lookAheadShown}
				{selfId}
				{today}
				{accountNames}
				onchanged={reload}
			/>
		{/each}
	</div>
{/if}

<style>
	p {
		margin: 0;
	}
	.top {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		align-items: center;
		gap: var(--space-3);
		margin-bottom: var(--space-3);
	}
	.top h1 {
		font-size: var(--text-md);
	}
	.days {
		display: flex;
		gap: var(--space-3);
		font-size: var(--text-sm);
	}
	.note {
		margin-bottom: var(--space-3);
		color: var(--muted);
		font-size: var(--text-sm);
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
	@media (min-width: 768px) {
		.top h1 {
			font-size: var(--text-lg);
		}
	}
	/* Wide screens put the panels side by side. */
	@media (min-width: 1600px) {
		.panels {
			display: grid;
			grid-template-columns: 1fr 1fr;
			align-items: start;
		}
	}
</style>
