<script lang="ts">
	import type { components } from '#lib/api/schema.d.ts';
	import { formatCents } from '#lib/money.ts';
	import { monthName } from '#lib/months.ts';
	import Avatar from './Avatar.svelte';
	import Button from './Button.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Section from './Section.svelte';

	type MonthView = components['schemas']['MonthView'];
	type Person = components['schemas']['Person'];
	type Blocker = MonthView['settleBlocker'];

	// The month's settlement, a section of Splits: who pays whom, what each
	// person paid and owes as a table, and the action that marks the month
	// settled. moveTo is the month that overdue bills move to. onsettle posts
	// the settlement: it resolves 'done' or 'stale' (the page has reloaded the
	// view), and throws on any other failure.
	let {
		view,
		group,
		people,
		moveTo,
		onsettle
	}: {
		view: MonthView;
		/** The group's name, for what fails after the dialog closed. */
		group: string;
		people: Map<number, Person>;
		moveTo: string;
		onsettle: () => Promise<'done' | 'stale'>;
	} = $props();

	const blockers: Record<Exclude<Blocker, ''>, string> = {
		'an earlier month is not settled': 'An earlier month has to be settled first.',
		'no bills': 'There are no bills to settle yet.',
		'already settled': 'This month is already settled.'
	};

	const headingId = 'settle-title';
	const name = $derived(monthName(view.month));
	const overdue = $derived(view.bills.filter((b) => b.overdue));

	let confirmDialog = $state<ConfirmDialog>();

	function nameOf(id: number): string {
		return people.get(id)?.name ?? 'Someone';
	}

	async function settle(): Promise<string | void> {
		try {
			await onsettle();
		} catch {
			return `${name} could not be settled. Try again.`;
		}
	}

	// After a settlement the button is gone: the section's heading takes the
	// focus, so it reads "<Month> is settled".
	function focusHeading() {
		const h = document.getElementById(headingId);
		if (!h) return;
		h.tabIndex = -1;
		h.focus();
	}
</script>

{#snippet transfer(from: number, to: number, cents: number, verb: string)}
	<div class="transfer">
		<p class="big">{nameOf(from)} {verb} {nameOf(to)} {formatCents(cents)}</p>
		<div class="flow" aria-hidden="true">
			<Avatar name={nameOf(from)} picture={people.get(from)?.pictureUrl} />
			<span class="line"></span>
			<Avatar name={nameOf(to)} picture={people.get(to)?.pictureUrl} />
		</div>
	</div>
{/snippet}

<Section title={view.settled ? `${name} is settled` : `To settle ${name}`} id={headingId}>
	{#if view.settled}
		{#each view.settled.transfers as t, i (i)}
			{@render transfer(t.fromPersonId, t.toPersonId, t.cents, 'paid')}
		{:else}
			<p class="muted">Nobody owed anything.</p>
		{/each}
		<p class="muted by">Marked settled by {view.settled.by.name}.</p>
	{:else}
		{#each view.transfers as t, i (i)}
			{@render transfer(t.fromPersonId, t.toPersonId, t.cents, 'pays')}
		{:else}
			<p class="muted">Nobody owes anything for {name}.</p>
		{/each}
		{#if view.balances.length > 0}
			<table class="data shares">
				<thead>
					<tr>
						<th scope="col">Person</th>
						<th scope="col" class="amt">Paid</th>
						<th scope="col" class="amt">Share</th>
					</tr>
				</thead>
				<tbody>
					{#each view.balances as b (b.personId)}
						<tr>
							<td class="desc">{nameOf(b.personId)}</td>
							<td class="amt">{formatCents(b.paidCents)}</td>
							<td class="amt">{formatCents(b.shareCents)}</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
		{#if view.settleBlocker !== ''}
			<p class="muted by">{blockers[view.settleBlocker]}</p>
		{:else}
			<div class="action">
				<Button
					needsConnection
					onclick={(e) => confirmDialog?.show(e.currentTarget as HTMLElement)}
				>
					Mark {name} settled
				</Button>
			</div>
		{/if}
	{/if}
</Section>

<ConfirmDialog
	bind:this={confirmDialog}
	title="Mark {name} settled?"
	confirmLabel="Settle"
	busyLabel="Settling"
	about={group}
	onconfirm={settle}
	onclose={(returned) => {
		if (!returned) focusHeading();
	}}
>
	{#snippet body()}
		{#if overdue.length > 0}
			<h3>These move to {moveTo}</h3>
			<ul>
				{#each overdue as b (b.entryId)}
					<li>
						<span>{b.name}</span>
						{#if b.expectedCents != null}
							<span class="muted">expected {formatCents(b.expectedCents)}</span>
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
		<h3>Payments</h3>
		{#if view.transfers.length > 0}
			<ul>
				{#each view.transfers as t, i (i)}
					<li>{nameOf(t.fromPersonId)} pays {nameOf(t.toPersonId)} {formatCents(t.cents)}</li>
				{/each}
			</ul>
		{:else}
			<p>Nobody owes anything for {name}.</p>
		{/if}
		<p class="muted">Settle after these payments are made. The bills of {name} then lock.</p>
	{/snippet}
</ConfirmDialog>

<style>
	p {
		margin: 0;
	}
	:global(#settle-title:focus) {
		outline: none;
	}
	.transfer {
		max-width: 480px;
	}
	.transfer + .transfer {
		margin-top: var(--space-2);
	}
	.big {
		font-size: var(--text-xl);
		font-weight: 700;
	}
	.flow {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		margin: var(--space-2) 0 var(--space-3);
	}
	.line {
		position: relative;
		flex: 1;
		height: 2px;
		background: var(--accent);
	}
	.line::after {
		content: '';
		position: absolute;
		right: -2px;
		top: -4px;
		border-left: 8px solid var(--accent);
		border-top: 5px solid transparent;
		border-bottom: 5px solid transparent;
	}
	.muted {
		color: var(--muted);
	}
	.by {
		margin-top: var(--space-3);
	}
	.shares {
		max-width: 480px;
	}
	.action {
		margin-top: var(--space-4);
	}
	/* The confirm dialog's body. */
	h3 {
		margin-top: var(--space-3);
		font-size: var(--text-sm);
	}
	ul {
		margin: var(--space-2) 0 0;
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		justify-content: space-between;
		gap: var(--space-2);
		padding: var(--space-1) 0;
	}
</style>
