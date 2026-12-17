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
		differenceText,
		groupSuggestions,
		questionParts,
		targetText,
		type SuggestionGroup
	} from '#lib/suggestions.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { setWaiting } from '#lib/waiting.svelte.ts';

	type Suggestion = components['schemas']['Suggestion'];
	type Bill = components['schemas']['Bill'];

	// Links waiting for the person: one entry per transaction, and in it one
	// question per proposed target, with the transaction and the target side
	// by side, how far apart they are, and Accept and Reject. Only transactions of accounts the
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
	// The bills accepted, for their recurring bills, by ID.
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
			setWaiting(got);
			items = groupSuggestions(got).map((g) => ({
				kind: 'transaction',
				key: `t${g.transactionId}`,
				group: g
			}));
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
		setWaiting(next);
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
			setWaiting(next);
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

	// The target side of a question: its title, what its amount is, and the
	// line under its name.
	const sideTitle: Record<Suggestion['targetKind'], string> = {
		bill: 'Bill',
		payment: 'Payment',
		transfer: 'Transfer',
		expected: 'Expected transaction'
	};
	const amountLabel: Record<Suggestion['targetKind'], string> = {
		bill: 'Total',
		payment: 'Amount due',
		transfer: 'Money in',
		expected: 'Amount'
	};

	function targetMeta(s: Suggestion): string {
		const on = s.targetOn ? formatDate(s.targetOn) : '';
		switch (s.targetKind) {
			case 'bill':
				return [s.groupName, on].filter(Boolean).join(', ');
			case 'payment':
				return on ? `Due ${on}` : 'No amount due left open';
			default:
				return on;
		}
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
					<div class="stack">
						{#each g.targets as s (s.id)}
							{@const diff = differenceText(s)}
							<article aria-labelledby="s{s.id}-title">
								<Card>
									{@const q = questionParts(s)}
									<h2 id="s{s.id}-title">
										{q.before}<span class="target">{q.name}</span>{q.after}
									</h2>
									<div class="sides">
										<section class="side" aria-labelledby="s{s.id}-tx">
											<h3 id="s{s.id}-tx">Bank transaction</h3>
											<p class="name">{g.description}</p>
											<p class="meta">
												{formatDate(g.postedOn)},
												<a href={resolve('/(app)/accounts/[id]', { id: String(g.accountId) })}>
													{g.accountName}
												</a>
											</p>
											<dl>
												<div>
													<dt>Amount</dt>
													<dd>{formatCents(g.amountCents)}</dd>
												</div>
											</dl>
										</section>
										<section class="side" aria-labelledby="s{s.id}-target">
											<h3 id="s{s.id}-target">{sideTitle[s.targetKind]}</h3>
											<p class="name">{s.targetName}</p>
											<p class="meta">{targetMeta(s)}</p>
											{#if s.targetAmountCents != null}
												<dl>
													<div>
														<dt>{amountLabel[s.targetKind]}</dt>
														<dd>
															{formatCents(
																s.targetKind === 'expected' && g.amountCents < 0
																	? -s.targetAmountCents
																	: s.targetAmountCents
															)}
														</dd>
													</div>
													{#if s.targetKind === 'payment' && (s.paidCents ?? 0) > 0}
														<div>
															<dt>Paid so far</dt>
															<dd>{formatCents(s.paidCents ?? 0)}</dd>
														</div>
													{/if}
													{#if s.targetKind === 'bill' && s.shareCents != null}
														<div>
															<dt>Your share</dt>
															<dd>{formatCents(s.shareCents)}</dd>
														</div>
													{/if}
												</dl>
											{/if}
										</section>
									</div>
									{#if diff}<p class="diff">{diff}</p>{/if}
									<div class="buttons">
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
									</div>
								</Card>
							</article>
						{/each}
						{#if error?.transactionId === g.transactionId}
							<p class="error" role="alert">{error.text}</p>
						{/if}
					</div>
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
	/* The bill's or account's name, so it never reads as part of the question. */
	.target {
		color: var(--accent);
		font-weight: 600;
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
	.sides {
		display: grid;
		grid-template-columns: 1fr;
		gap: var(--space-3);
		margin-top: var(--space-3);
	}
	.side {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		padding: var(--space-3);
		border: 1px solid var(--border);
		border-radius: var(--radius);
	}
	h3 {
		margin: 0;
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.name {
		font-weight: 600;
		overflow-wrap: anywhere;
	}
	.meta {
		color: var(--muted);
		font-size: var(--text-sm);
	}
	dl {
		margin: 0;
	}
	dl div {
		display: flex;
		justify-content: space-between;
		gap: var(--space-2);
	}
	dt {
		color: var(--muted);
		font-size: var(--text-sm);
	}
	dd {
		margin: 0;
		font-weight: 600;
		white-space: nowrap;
	}
	.diff {
		margin-top: var(--space-3);
		font-weight: 600;
	}
	.sides + .buttons,
	.diff + .buttons {
		margin-top: var(--space-3);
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
		.sides {
			grid-template-columns: 1fr 1fr;
		}
	}
</style>
