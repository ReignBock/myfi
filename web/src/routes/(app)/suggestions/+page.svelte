<script lang="ts">
	import { tick } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import Button from '#lib/components/Button.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import Prompt from '#lib/components/Prompt.svelte';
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

	// Links waiting for the person: one table row per proposed target, with
	// the transaction on the left, the question and the target on the right,
	// how far apart they are, and Reject and Accept. Only transactions of
	// accounts the person can edit get suggestions. After an Accept that makes
	// auto-confirm available, the transaction's rows give way to the offer to
	// switch it on, a prompt above the table.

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

	// What a target's amount is, in the line under its question.
	const amountLabel: Record<Suggestion['targetKind'], string> = {
		bill: 'Total',
		payment: 'Amount due',
		transfer: 'Money in',
		expected: 'Amount',
		pay: 'Amount'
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

	// The line under a question: where and when the target is, its amount,
	// what is paid of a payment, and the person's share of a bill.
	function targetNote(s: Suggestion, g: SuggestionGroup): string {
		const parts = [targetMeta(s)];
		if (s.targetAmountCents != null) {
			const cents =
				s.targetKind === 'expected' && g.amountCents < 0
					? -s.targetAmountCents
					: s.targetAmountCents;
			parts.push(`${amountLabel[s.targetKind]} ${formatCents(cents)}`);
			if (s.targetKind === 'payment' && (s.paidCents ?? 0) > 0) {
				parts.push(`Paid so far ${formatCents(s.paidCents ?? 0)}`);
			}
			if (s.targetKind === 'bill' && s.shareCents != null) {
				parts.push(`Your share ${formatCents(s.shareCents)}`);
			}
		}
		return parts.filter(Boolean).join(' -- ');
	}

	const offers = $derived(items.filter((i): i is Offer => i.kind === 'offer'));
	const groups = $derived(items.flatMap((i) => (i.kind === 'transaction' ? [i.group] : [])));
</script>

<Page title="Suggestions">
	{#if failure}
		<LoadFailed text="The suggestions could not be loaded." error={failure} onretry={load} />
	{:else if !list}
		<div class="stack" role="status" aria-label="Loading">
			{#each [1, 2, 3] as n (n)}
				<Skeleton class="sk" />
			{/each}
		</div>
	{:else}
		{#if offers.length > 0}
			<div class="prompts">
				{#each offers as o (o.key)}
					<section aria-labelledby="{o.key}-title">
						<Prompt>
							{#snippet body()}
								<p>
									<strong id="{o.key}-title" tabindex="-1">Link {o.name} automatically?</strong>
									{#if o.on}
										<span role="status">Auto-confirm is on for {o.name}.</span>
									{:else}
										<span>
											From now on, a matching transaction from an account you can edit links to {o.name}
											without asking.
										</span>
									{/if}
								</p>
								{#if o.error}<p class="error" role="alert">{o.error}</p>{/if}
							{/snippet}
							{#snippet actions()}
								{#if o.on}
									<Button variant="secondary" onclick={() => dismiss(o)}>Done</Button>
								{:else}
									<Button variant="secondary" disabled={o.busy} onclick={() => dismiss(o)}>
										Not now
									</Button>
									<Button needsConnection disabled={o.busy} onclick={() => turnOn(o)}>
										{o.busy ? 'Turning on' : 'Turn on'}
									</Button>
								{/if}
							{/snippet}
						</Prompt>
					</section>
				{/each}
			</div>
		{/if}
		{#if groups.length === 0}
			<p class="muted">No suggestions waiting.</p>
		{:else}
			<table class="data">
				<thead>
					<tr>
						<th scope="col">Transaction</th>
						<th scope="col" class="amt">Amount</th>
						<th scope="col">Suggested link</th>
						<th scope="col">Difference</th>
						<th scope="col"><span class="visually-hidden">Actions</span></th>
					</tr>
				</thead>
				<tbody>
					{#each groups as g (g.transactionId)}
						{#each g.targets as s (s.id)}
							{@const q = questionParts(s)}
							<tr aria-labelledby="s{s.id}-title">
								<td class="desc tx">
									<span class="name">{g.description}</span><span class="note">
										{formatDate(g.postedOn)} --
										<a href={resolve('/(app)/accounts/[id]', { id: String(g.accountId) })}>
											{g.accountName}
										</a>
									</span>
								</td>
								<td class="amt">{formatCents(g.amountCents)}</td>
								<td class="desc question">
									<span id="s{s.id}-title" class="name">
										{q.before}<span class="target">{q.name}</span>{q.after}
									</span><span class="note">{targetNote(s, g)}</span>
								</td>
								<td class="diff">{differenceText(s)}</td>
								<td class="buttons">
									<div>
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
								</td>
							</tr>
						{/each}
						{#if error?.transactionId === g.transactionId}
							<tr class="below">
								<td colspan="5"><p class="error" role="alert">{error.text}</p></td>
							</tr>
						{/if}
					{/each}
				</tbody>
			</table>
		{/if}
	{/if}
</Page>

<!-- A row button's label, named for its suggestion for screen readers. -->
{#snippet named(text: string, row: string)}
	<span aria-hidden="true">{text}</span>
	<span class="visually-hidden">{text} {row}</span>
{/snippet}

<style>
	p {
		margin: 0;
	}
	strong:focus {
		outline: none;
	}
	/* The bill's or account's name, so it never reads as part of the question. */
	.target {
		color: var(--accent);
		font-weight: 600;
	}
	.name {
		font-weight: 500;
		overflow-wrap: anywhere;
	}
	.muted {
		color: var(--muted);
	}
	.stack,
	.prompts {
		display: grid;
		gap: var(--space-3);
	}
	.prompts {
		margin-bottom: var(--space-4);
	}
	.stack :global(.sk) {
		height: var(--space-5);
	}
	td.diff {
		color: var(--muted);
	}
	td.buttons > div {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--space-2);
	}
	tr.below > td {
		padding-top: 0;
	}
	tbody tr:has(+ tr.below) > td {
		border-bottom: none;
	}
	.error {
		margin-top: var(--space-2);
		color: var(--attention);
		font-size: var(--text-sm);
	}
	/* On a phone a row stacks: the transaction and its amount on top, then
	   the question, how far apart they are, and the buttons. */
	@media (max-width: 767px) {
		thead {
			position: absolute;
			width: 1px;
			height: 1px;
			overflow: hidden;
			clip-path: inset(50%);
		}
		tbody tr {
			display: grid;
			grid-template-columns: minmax(0, 1fr) auto;
			border-bottom: 1px solid var(--border);
		}
		tbody td {
			border-bottom: none;
		}
		td.question,
		td.diff,
		td.buttons,
		tr.below > td {
			grid-column: 1 / -1;
		}
		td.question,
		td.diff {
			padding-top: 0;
		}
	}
</style>
