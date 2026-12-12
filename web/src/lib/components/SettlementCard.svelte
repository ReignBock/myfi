<script lang="ts">
	import type { components } from '#lib/api/schema.d.ts';
	import { formatCents } from '#lib/money.ts';
	import { monthName } from '#lib/months.ts';
	import Avatar from './Avatar.svelte';
	import Button from './Button.svelte';
	import Card from './Card.svelte';

	type MonthView = components['schemas']['MonthView'];
	type Person = components['schemas']['Person'];
	type Blocker = MonthView['settleBlocker'];

	// Who pays whom for the month, what each person paid and owes, and the
	// action that marks the month settled. moveTo is the month that overdue
	// bills move to. onsettle posts the settlement: it resolves 'done' or
	// 'stale' (the page has reloaded the view), and throws on any other failure.
	let {
		view,
		people,
		moveTo,
		onsettle
	}: {
		view: MonthView;
		people: Map<number, Person>;
		moveTo: string;
		onsettle: () => Promise<'done' | 'stale'>;
	} = $props();

	const blockers: Record<Exclude<Blocker, ''>, string> = {
		'an earlier month is not settled': 'An earlier month has to be settled first.',
		'no bills': 'There are no bills to settle yet.',
		'already settled': 'This month is already settled.'
	};

	const name = $derived(monthName(view.month));
	const overdue = $derived(view.bills.filter((b) => b.overdue));

	let dialog = $state<HTMLDialogElement>();
	let opener = $state<HTMLElement>();
	let settledHeading = $state<HTMLElement>();
	let open = $state(false);
	let busy = $state(false);
	let failed = $state(false);

	function nameOf(id: number): string {
		return people.get(id)?.name ?? 'Someone';
	}

	function show(e: MouseEvent) {
		opener = e.currentTarget as HTMLElement;
		failed = false;
		open = true;
		dialog?.showModal();
	}

	function closed() {
		open = false;
		// After a settlement the button is gone: focus the settled heading.
		if (opener?.isConnected) opener.focus();
		else settledHeading?.focus();
	}

	async function confirm() {
		busy = true;
		failed = false;
		try {
			await onsettle();
			dialog?.close();
		} catch {
			failed = true;
		} finally {
			busy = false;
		}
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

<Card>
	{#if view.settled}
		<h2 class="k" tabindex="-1" bind:this={settledHeading}>{name} is settled</h2>
		{#each view.settled.transfers as t, i (i)}
			{@render transfer(t.fromPersonId, t.toPersonId, t.cents, 'paid')}
		{:else}
			<p class="none">Nobody owed anything.</p>
		{/each}
		<p class="by">Marked settled by {view.settled.by.name}.</p>
	{:else}
		<h2 class="k">To settle {name}</h2>
		{#each view.transfers as t, i (i)}
			{@render transfer(t.fromPersonId, t.toPersonId, t.cents, 'pays')}
		{:else}
			<p class="none">Nobody owes anything for {name}.</p>
		{/each}
		{#if view.balances.length > 0}
			<div class="shares">
				{#each view.balances as b (b.personId)}
					<p>
						<span>{nameOf(b.personId)} paid / share</span>
						{formatCents(b.paidCents)} / {formatCents(b.shareCents)}
					</p>
				{/each}
			</div>
		{/if}
		{#if view.settleBlocker !== ''}
			<p class="blocker">{blockers[view.settleBlocker]}</p>
		{:else}
			<div class="action">
				<Button onclick={show}>Mark {name} settled</Button>
			</div>
		{/if}
	{/if}
</Card>

<dialog
	bind:this={dialog}
	aria-labelledby="settle-title"
	onclose={closed}
	oncancel={(e) => {
		if (busy) e.preventDefault();
	}}
>
	{#if open}
		<h2 id="settle-title">Mark {name} settled?</h2>
		{#if overdue.length > 0}
			<h3>These move to {moveTo}</h3>
			<ul>
				{#each overdue as b (b.id)}
					<li>
						<span>{b.payee}</span>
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
		{#if failed}
			<p class="error" role="alert">{name} could not be settled. Try again.</p>
		{/if}
		<div class="buttons">
			<Button variant="secondary" disabled={busy} onclick={() => dialog?.close()}>Cancel</Button>
			<Button disabled={busy} onclick={confirm}>{busy ? 'Settling' : 'Settle'}</Button>
		</div>
	{/if}
</dialog>

<style>
	p {
		margin: 0;
	}
	.k {
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 400;
		text-transform: uppercase;
		letter-spacing: 0.06em;
	}
	.k:focus {
		outline: none;
	}
	.transfer {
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
	.none,
	.blocker,
	.by {
		margin-top: var(--space-2);
		color: var(--muted);
	}
	.shares {
		display: grid;
		grid-template-columns: 1fr 1fr;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
	.shares span {
		display: block;
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.action {
		display: grid;
		margin-top: var(--space-3);
	}
	dialog {
		width: min(400px, calc(100vw - 2 * var(--space-3)));
		padding: var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
	}
	dialog::backdrop {
		background: rgb(0 0 0 / 0.6);
	}
	dialog h3 {
		margin-top: var(--space-3);
		font-size: var(--text-sm);
	}
	dialog ul {
		margin: var(--space-2) 0 0;
		padding: 0;
		list-style: none;
	}
	dialog li {
		display: flex;
		justify-content: space-between;
		gap: var(--space-2);
		padding: var(--space-1) 0;
	}
	dialog > p {
		margin-top: var(--space-3);
	}
	.muted {
		color: var(--muted);
	}
	.error {
		color: var(--attention);
	}
	.buttons {
		display: flex;
		justify-content: flex-end;
		gap: var(--space-2);
		margin-top: var(--space-3);
	}
</style>
