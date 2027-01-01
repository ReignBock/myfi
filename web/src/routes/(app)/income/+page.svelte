<script lang="ts">
	import { resolve } from '$app/paths';
	import { paidFromChoices } from '#lib/account.ts';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Facts from '#lib/components/Facts.svelte';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import PagedHistory from '#lib/components/PagedHistory.svelte';
	import PaySourceForm from '#lib/components/PaySourceForm.svelte';
	import Popup from '#lib/components/Popup.svelte';
	import RowMenu from '#lib/components/RowMenu.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { incomeHelp } from '#lib/help.ts';
	import { withSource } from '#lib/historyText.ts';
	import { incomeFigures, scheduleDays } from '#lib/income.ts';
	import { formatCents } from '#lib/money.ts';
	import { loadMe } from '#lib/session.ts';
	import { refreshWaiting } from '#lib/waiting.svelte.ts';

	type Income = components['schemas']['Income'];
	type Source = components['schemas']['IncomeSource'];
	type Account = components['schemas']['Account'];

	// Every pay source into the accounts the person can see, the next to pay
	// first. Changing one needs edit rights on its account. Late pay is asked
	// about on the finance day, not here.

	let income = $state.raw<Income | null>(null);
	let cash = $state.raw<Account[]>([]);
	let today = $state('');
	let failure = $state<unknown>(null);

	const figures = $derived(income ? incomeFigures(income) : []);
	const anyEditable = $derived(income?.sources.some((s) => s.canEdit) ?? false);

	$effect(() => {
		void load();
	});

	// The latest load's number: an older answer never replaces a newer one.
	let latest = 0;

	// A quiet load keeps what the page shows while it runs and when it fails.
	async function load(quiet = false) {
		const loadId = ++latest;
		if (!quiet) {
			income = null;
			failure = null;
		}
		try {
			const [got, me, accounts] = await Promise.all([
				call(api.GET('/income')),
				loadMe(),
				call(api.GET('/accounts'))
			]);
			if (loadId !== latest) return;
			today = me.today;
			cash = paidFromChoices(accounts);
			income = got;
		} catch (err) {
			if (!quiet && loadId === latest) failure = err ?? new Error('The income could not be loaded');
		}
	}

	type View = 'menu' | 'history' | 'add' | 'edit';
	const viewLabel: Record<View, string> = {
		menu: 'Income menu',
		history: 'Income history',
		add: 'Add income',
		edit: 'Edit income'
	};
	let popup = $state<Popup>();
	let view = $state<View | null>(null);
	let editing = $state.raw<Source | null>(null);

	function open(v: View, from: HTMLElement, source: Source | null = null) {
		view = v;
		editing = source;
		popup?.open(from);
	}

	async function saved() {
		popup?.close();
		await changed();
	}

	// A change can link deposits or suggest links, which changes the number waiting.
	async function changed() {
		await load(true);
		void refreshWaiting();
	}

	async function historyPage(next: string | number | null) {
		const query = next == null ? {} : { before: Number(next) };
		const page = await call(api.GET('/income/history', { params: { query } }));
		return {
			entries: page.entries.map((e) => withSource(e, 'panel')),
			next: page.nextBefore ?? null
		};
	}

	let removing = $state.raw<Source | null>(null);
	let removeDialog = $state<ConfirmDialog>();

	async function remove(): Promise<string | void> {
		if (!removing) return;
		const paySourceId = removing.paySource.id;
		try {
			await call(api.DELETE('/pay-sources/{paySourceId}', { params: { path: { paySourceId } } }));
		} catch (e) {
			return problemText(e, 'The income could not be removed. Try again.');
		}
		await changed();
	}

	const rowActions = (s: Source) => [
		{ label: 'Edit', onclick: (from: HTMLElement) => open('edit', from, s) },
		{
			label: 'Remove',
			needsConnection: true,
			onclick: (from: HTMLElement) => {
				removing = s;
				removeDialog?.show(from);
			}
		}
	];

	const accountHref = (id: number) => resolve('/(app)/accounts/[id]', { id: String(id) });
</script>

<Page title="Income" help={incomeHelp} actions={income ? actions : undefined}>
	{#if failure}
		<LoadFailed
			text="The income could not be loaded."
			error={failure}
			onretry={() => void load()}
		/>
	{:else if !income}
		<div class="stack" role="status" aria-label="Loading">
			{#each [1, 2, 3] as n (n)}<Skeleton class="line" />{/each}
		</div>
	{:else if income.sources.length === 0}
		{#if cash.length > 0}
			<p class="muted">No income yet.</p>
		{:else}
			<div class="stack">
				<p>Pay arrives in a checking or savings account. Add one first.</p>
				<p><ButtonLink href={resolve('/(app)/accounts/new')}>Add account</ButtonLink></p>
			</div>
		{/if}
	{:else}
		<Figures>
			{#each figures as f (f.label)}<Figure {...f} />{/each}
		</Figures>
		<table class="data">
			<thead>
				<tr>
					<th scope="col">Income</th>
					<th scope="col" class="wide">Schedule</th>
					<th scope="col" class="wide">Arrives in</th>
					<th scope="col">Next pay</th>
					<th scope="col" class="amt">Amount</th>
					{#if anyEditable}
						<th scope="col" class="act"><span class="visually-hidden">Actions</span></th>
					{/if}
				</tr>
			</thead>
			<tbody>
				{#each income.sources as s (s.paySource.id)}
					{const ps = $derived(s.paySource)}
					{const account = $derived({ text: s.accountName, href: accountHref(ps.accountId) })}
					<tr>
						<td class="desc">
							<span class="name">{ps.name}</span>
							<span class="under"><Facts facts={[scheduleDays(ps), account]} block /></span>
						</td>
						<td class="wide">{scheduleDays(ps)}</td>
						<td class="wide"><a href={account.href}>{account.text}</a></td>
						<td>
							{#if s.next}
								{formatDate(s.next.on)}
								{#if s.next.plannedOn}
									<span class="moved">Moved from {formatDate(s.next.plannedOn)}</span>
								{/if}
							{:else}
								<span class="muted">Ended</span>
							{/if}
						</td>
						<td class="amt">{formatCents(ps.amountCents)}</td>
						{#if anyEditable}
							<td class="act">
								{#if s.canEdit}<RowMenu label="Actions for {ps.name}" items={rowActions(s)} />{/if}
							</td>
						{/if}
					</tr>
				{/each}
			</tbody>
		</table>
	{/if}
</Page>

{#snippet actions()}
	{#if cash.length > 0}
		<Button popup needsConnection onclick={(e) => open('add', e.currentTarget as HTMLElement)}>
			Add income
		</Button>
	{/if}
	<button
		type="button"
		class="menu-button"
		aria-label="Income menu"
		aria-haspopup="dialog"
		onclick={(e) => open('menu', e.currentTarget)}
	>
		<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
			<path d="M4 6h16M4 12h16M4 18h16" stroke="currentColor" stroke-width="2" />
		</svg>
	</button>
{/snippet}

<Popup
	bind:this={popup}
	wide={view !== null && view !== 'menu'}
	label={view ? viewLabel[view] : 'Income menu'}
	heading={view === 'menu' ? 'Income' : undefined}
	onclose={() => {
		view = null;
		editing = null;
	}}
>
	{#if view === 'menu'}
		<ul class="menu-list">
			<li>
				<button
					type="button"
					onclick={() => {
						view = 'history';
						popup?.focus();
					}}
				>
					History
				</button>
			</li>
		</ul>
	{:else if view}
		<div class="menu-body">
			<h2 class="popup-title">{viewLabel[view]}</h2>
			{#if view === 'history'}
				<PagedHistory fetchPage={historyPage} label="history" />
			{:else}
				<PaySourceForm
					source={editing?.paySource}
					{cash}
					{today}
					onsaved={saved}
					oncancel={() => popup?.close()}
				/>
			{/if}
		</div>
	{/if}
</Popup>

<ConfirmDialog
	bind:this={removeDialog}
	title="Remove {removing?.paySource.name ?? 'income'}?"
	confirmLabel="Remove"
	busyLabel="Removing"
	about={removing?.paySource.name}
	onconfirm={remove}
>
	{#snippet body()}
		<p>The look-ahead stops counting this pay. Deposits already linked to it stay linked.</p>
	{/snippet}
</ConfirmDialog>

<style>
	p {
		margin: 0;
	}
	.stack {
		display: grid;
		justify-items: start;
		gap: var(--space-3);
	}
	.stack :global(.line) {
		width: 100%;
		height: var(--space-5);
	}
	.muted {
		color: var(--muted);
	}
	.name {
		font-weight: 500;
	}
	/* A long name breaks, so the row's menu stays on the screen. */
	.desc {
		overflow-wrap: anywhere;
	}
	table {
		margin-top: var(--space-5);
	}
	.moved {
		display: block;
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.wide {
		display: none;
	}
	@media (min-width: 1024px) {
		.wide {
			display: table-cell;
		}
		.under {
			display: none;
		}
	}
</style>
