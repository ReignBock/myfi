<script lang="ts">
	import { tick } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import Card from '#lib/components/Card.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { formatCents } from '#lib/money.ts';
	import {
		afterAccept,
		afterReject,
		autoConfirmKey,
		groupSuggestions,
		targetText,
		type SuggestionGroup
	} from '#lib/suggestions.ts';
	import { formatDate } from '#lib/dates.svelte.ts';

	type Suggestion = components['schemas']['Suggestion'];
	type Bill = components['schemas']['Bill'];

	// Links waiting for the person: one entry per transaction, with each
	// proposed target and Accept and Reject. Only transactions of accounts the
	// person can edit get suggestions. After an Accept that makes auto-confirm
	// available, the entry turns into the offer to switch it on.

	type Offer = {
		kind: 'offer';
		key: string;
		target: { kind: 'recurring' | 'account'; id: number };
		name: string;
		on: boolean;
		busy: boolean;
		error: string;
	};
	type Item = { kind: 'transaction'; key: string; group: SuggestionGroup } | Offer;

	let list = $state<Suggestion[] | null>(null);
	let items = $state<Item[]>([]);
	let failure = $state<unknown>(null);
	// The bills suggested, for their dates and recurring bills, by ID.
	let bills = $state<Record<number, Bill>>({});
	// The suggestion being accepted or rejected, and the last refusal.
	let busy = $state<number | null>(null);
	let rejecting = $state(false);
	let error = $state<{ transactionId: number; text: string } | null>(null);

	let seq = 0;

	$effect(() => {
		void load();
	});

	async function load() {
		const s = ++seq;
		list = null;
		failure = null;
		try {
			const got = await call(api.GET('/suggestions'));
			if (s !== seq) return;
			list = got;
			items = groupSuggestions(got).map((g) => ({
				kind: 'transaction',
				key: `t${g.transactionId}`,
				group: g
			}));
			void loadBills(got, s);
		} catch (e) {
			if (s === seq) failure = e;
		}
	}

	async function getBill(s: Suggestion): Promise<Bill | undefined> {
		if (s.targetKind !== 'bill' || s.groupId == null) return undefined;
		if (bills[s.targetId]) return bills[s.targetId];
		const b = await call(
			api.GET('/groups/{groupId}/bills/{billId}', {
				params: { path: { groupId: s.groupId, billId: s.targetId } }
			})
		);
		bills[b.id] = b;
		return b;
	}

	// Bill dates tell apart two bills with the same payee. Without them the
	// suggestion still shows.
	async function loadBills(got: Suggestion[], s: number) {
		const one = new Map(got.filter((x) => x.targetKind === 'bill').map((x) => [x.targetId, x]));
		await Promise.all(
			[...one.values()].map((x) => (s === seq ? getBill(x).catch(() => undefined) : undefined))
		);
	}

	// The items after the list changed: each transaction keeps its place with
	// what is left of its targets, the accepted one turns into its offer or
	// goes, and offers stay.
	function rebuild(next: Suggestion[], done: number, offer: Offer | null): Item[] {
		const groups = new Map(groupSuggestions(next).map((g) => [g.transactionId, g]));
		const out: Item[] = [];
		for (const item of items) {
			if (item.kind === 'offer') {
				out.push(item);
			} else if (item.group.transactionId === done) {
				if (offer) out.push(offer);
			} else {
				const g = groups.get(item.group.transactionId);
				if (g) out.push({ ...item, group: g });
			}
		}
		return out;
	}

	// The offer an accepted suggestion earns, or null: its switch must be
	// offered and still off. A failure to read it only skips the offer.
	async function offerFor(s: Suggestion): Promise<Offer | null> {
		try {
			const bill = await getBill(s);
			const target = autoConfirmKey(s, bill?.recurringBillId);
			if (!target) return null;
			const sw = await call(
				api.GET('/auto-confirm/{targetKind}/{targetId}', {
					params: { path: { targetKind: target.kind, targetId: target.id } }
				})
			);
			if (!sw.offered || sw.on) return null;
			return {
				kind: 'offer',
				key: `o${s.transactionId}`,
				target,
				name: s.targetName,
				on: false,
				busy: false,
				error: ''
			};
		} catch {
			return null;
		}
	}

	async function accept(s: Suggestion) {
		if (busy !== null || !list) return;
		busy = s.id;
		rejecting = false;
		error = null;
		try {
			await call(
				api.POST('/suggestions/{suggestionId}/accept', {
					params: { path: { suggestionId: s.id } }
				})
			);
		} catch (e) {
			error = {
				transactionId: s.transactionId,
				text: problemText(e, 'The suggestion could not be accepted. Try again.')
			};
			busy = null;
			return;
		}
		const offer = await offerFor(s);
		const next = afterAccept(list, s);
		items = rebuild(next, s.transactionId, offer);
		list = next;
		busy = null;
		if (offer) {
			await tick();
			document.getElementById(`${offer.key}-title`)?.focus();
		}
	}

	async function reject(s: Suggestion) {
		if (busy !== null || !list) return;
		busy = s.id;
		rejecting = true;
		error = null;
		try {
			await call(
				api.POST('/suggestions/{suggestionId}/reject', {
					params: { path: { suggestionId: s.id } }
				})
			);
			const next = afterReject(list, s);
			items = rebuild(next, -1, null);
			list = next;
		} catch (e) {
			error = {
				transactionId: s.transactionId,
				text: problemText(e, 'The suggestion could not be rejected. Try again.')
			};
		} finally {
			busy = null;
		}
	}

	async function turnOn(o: Offer) {
		if (o.busy) return;
		o.busy = true;
		o.error = '';
		try {
			await call(
				api.PUT('/auto-confirm/{targetKind}/{targetId}', {
					params: { path: { targetKind: o.target.kind, targetId: o.target.id } },
					body: { on: true }
				})
			);
			o.on = true;
		} catch (e) {
			o.error = problemText(e, 'Auto-confirm could not be turned on. Try again.');
		} finally {
			o.busy = false;
		}
	}

	function dismiss(o: Offer) {
		items = items.filter((i) => i.key !== o.key);
	}

	function billDate(s: Suggestion): string {
		const b = s.targetKind === 'bill' ? bills[s.targetId] : undefined;
		return b ? `, ${formatDate(b.date)}` : '';
	}
</script>

<h1>Suggestions</h1>
<p class="lead">
	Links myFi found for your transactions. Accept one to link it, or reject it so it never comes
	back.
</p>

{#if failure}
	<Card>
		<LoadFailed text="The suggestions could not be loaded." error={failure} onretry={load} />
	</Card>
{:else if !list}
	<div class="stack" role="status" aria-label="Loading">
		{#each [1, 2, 3] as n (n)}
			<Card>
				<div class="stack">
					<Skeleton class="sk" />
					<Skeleton class="sk" />
				</div>
			</Card>
		{/each}
	</div>
{:else if items.length === 0}
	<Card><p>No suggestions waiting.</p></Card>
{:else}
	<ul class="stack">
		{#each items as item (item.key)}
			<li>
				{#if item.kind === 'offer'}
					<section aria-labelledby="{item.key}-title">
						<Card>
							<div class="stack">
								<h2 id="{item.key}-title" tabindex="-1">Link {item.name} automatically?</h2>
								{#if item.on}
									<p role="status">Auto-confirm is on for {item.name}.</p>
									<div class="buttons">
										<Button variant="secondary" onclick={() => dismiss(item)}>Done</Button>
									</div>
								{:else}
									<p>
										From now on, a matching transaction from an account you can edit links to {item.name}
										without asking.
									</p>
									{#if item.error}<p class="error" role="alert">{item.error}</p>{/if}
									<div class="buttons">
										<Button variant="secondary" disabled={item.busy} onclick={() => dismiss(item)}>
											Not now
										</Button>
										<Button needsConnection disabled={item.busy} onclick={() => turnOn(item)}>
											{item.busy ? 'Turning on' : 'Turn on'}
										</Button>
									</div>
								{/if}
							</div>
						</Card>
					</section>
				{:else}
					{@const g = item.group}
					<article aria-labelledby="{item.key}-title">
						<Card>
							<div class="line">
								<h2 id="{item.key}-title">{g.description}</h2>
								<span class="amount">{formatCents(g.amountCents)}</span>
							</div>
							<p class="meta">
								{formatDate(g.postedOn)},
								<a href={resolve('/(app)/accounts/[id]', { id: String(g.accountId) })}>
									{g.accountName}
								</a>
							</p>
							<ul class="targets">
								{#each g.targets as s (s.id)}
									<li>
										<span>{targetText(s)}{billDate(s)}</span>
										<span class="buttons">
											<Button
												variant="secondary"
												needsConnection
												disabled={busy !== null}
												onclick={() => reject(s)}
											>
												{#if busy === s.id && rejecting}Rejecting{:else}{@render named(
														'Reject',
														targetText(s)
													)}{/if}
											</Button>
											<Button needsConnection disabled={busy !== null} onclick={() => accept(s)}>
												{#if busy === s.id && !rejecting}Accepting{:else}{@render named(
														'Accept',
														targetText(s)
													)}{/if}
											</Button>
										</span>
									</li>
								{/each}
							</ul>
							{#if error?.transactionId === g.transactionId}
								<p class="error" role="alert">{error.text}</p>
							{/if}
						</Card>
					</article>
				{/if}
			</li>
		{/each}
	</ul>
{/if}

<!-- A row button's label, named for its suggestion for screen readers. -->
{#snippet named(text: string, row: string)}
	<span aria-hidden="true">{text}</span>
	<span class="visually-hidden">{text} {row}</span>
{/snippet}

<style>
	h1 {
		margin-bottom: var(--space-2);
	}
	h2 {
		margin: 0;
		font-size: var(--text-md);
	}
	h2:focus {
		outline: none;
	}
	p {
		margin: 0;
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.lead {
		margin-bottom: var(--space-3);
		color: var(--muted);
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	.stack :global(.sk) {
		height: var(--space-5);
	}
	.line {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-3);
	}
	.amount {
		font-weight: 600;
		white-space: nowrap;
	}
	.meta {
		color: var(--muted);
		font-size: var(--text-sm);
	}
	.targets {
		margin-top: var(--space-3);
	}
	.targets li {
		display: flex;
		flex-wrap: wrap;
		justify-content: space-between;
		align-items: center;
		gap: var(--space-2);
		padding: var(--space-2) 0;
		border-top: 1px solid var(--border);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--space-2);
	}
	.error {
		margin-top: var(--space-2);
		color: var(--attention);
		font-size: var(--text-sm);
	}
	@media (min-width: 768px) {
		.stack {
			max-width: 640px;
		}
	}
</style>
