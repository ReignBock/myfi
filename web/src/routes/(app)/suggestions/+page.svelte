<script lang="ts">
	import { tick } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import AttentionItem from '#lib/components/AttentionItem.svelte';
	import Button from '#lib/components/Button.svelte';
	import Facts from '#lib/components/Facts.svelte';
	import LevelIcon from '#lib/components/LevelIcon.svelte';
	import Section from '#lib/components/Section.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import Prompt from '#lib/components/Prompt.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import SuggestionQuestion from '#lib/components/SuggestionQuestion.svelte';
	import { lateAnswers } from '#lib/late.ts';
	import { byLevel } from '#lib/attention.ts';
	import { formatMoney } from '#lib/money.ts';
	import { attentionKey } from '#lib/overview.ts';
	import { loadMe } from '#lib/session.ts';
	import {
		afterAccept,
		afterReject,
		autoConfirmKey,
		differenceText,
		groupSuggestions,
		targetText,
		type SuggestionGroup
	} from '#lib/suggestions.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { focusAfter } from '#lib/focusAfter.ts';
	import { setAttention, setWaiting } from '#lib/waiting.svelte.ts';
	import { accountHref } from '#lib/hrefs.ts';

	type Suggestion = components['schemas']['Suggestion'];
	type Attention = components['schemas']['Attention'];

	// Everything waiting for the person: the alerts, then the warnings, each
	// with a button that opens where it is handled. The links waiting are the
	// last warnings, answered here: one table row per proposed target, with
	// the transaction on the left, the question and the target on the right,
	// how far apart they are, and Reject and Accept. Only transactions of
	// accounts the person can edit get suggestions. After an Accept that makes
	// auto-confirm available, the transaction's rows give way to the offer to
	// switch it on, a prompt above the table.

	type Offer = {
		kind: 'offer';
		key: string;
		target: { kind: 'bill' | 'account'; id: number };
		name: string;
		on: boolean;
		busy: boolean;
		error: string;
	};
	type Item = { kind: 'transaction'; key: string; group: SuggestionGroup } | Offer;

	let list = $state<Suggestion[] | null>(null);
	let attention = $state.raw<Attention[]>([]);
	// What the finance day asks could not be worked out, so this is not all that waits.
	let incomplete = $state(false);
	const levels = $derived(byLevel(attention));
	let today = $state<string | undefined>(undefined);
	let items = $state<Item[]>([]);
	let failure = $state<unknown>(null);
	// The suggestion being accepted or rejected, and the last refusal.
	let busy = $state<number | null>(null);
	let rejecting = $state(false);
	let error = $state<{ transactionId: number; text: string } | null>(null);

	const late = lateAnswers();
	let seq = 0;
	// Each read of the alerts and warnings takes a number; an older answer is dropped.
	let attentionSeq = 0;

	$effect(() => {
		void load();
	});

	async function load() {
		const s = ++seq;
		const a = ++attentionSeq;
		list = null;
		failure = null;
		try {
			const [got, waiting] = await Promise.all([
				call(api.GET('/suggestions')),
				call(api.GET('/attention')),
				loadMe()
					.then((me) => (today = me.today))
					.catch(() => undefined)
			]);
			if (s !== seq) return;
			list = got;
			if (a === attentionSeq) {
				keepAttention(waiting);
			}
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

	function keepAttention(got: components['schemas']['AttentionList']) {
		attention = got.items;
		incomplete = got.incomplete;
		setAttention(got.items);
	}

	// An answer here can settle an alert or a warning, or bring one: a payment
	// linked covers an amount due, a charge linked can differ from what was
	// expected. A failure keeps the list.
	async function reloadAttention() {
		const a = ++attentionSeq;
		try {
			const got = await call(api.GET('/attention'));
			if (a !== attentionSeq) return;
			keepAttention(got);
		} catch {
			// The list stays as it was.
		}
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
			const target = autoConfirmKey(s);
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

	/** Says it under the transaction, or in the page's notice when the person has left. */
	function failed(s: Suggestion, e: unknown, fallback: string) {
		if (late.lost(e, fallback, s.description)) return;
		error = { transactionId: s.transactionId, text: problemText(e, fallback) };
	}

	/** What moves the focus on once the row of a suggestion, or an offer, is gone. */
	const leaving = (titleId: string) =>
		focusAfter(document.getElementById(titleId)?.closest('[data-item]') ?? undefined);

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
			failed(s, e, 'The suggestion could not be accepted. Try again.');
			busy = null;
			return;
		}
		const offer = await offerFor(s);
		const next = afterAccept(list, s);
		const moveFocus = leaving(`s${s.id}-title`);
		items = rebuild(next, s.transactionId, offer);
		list = next;
		setWaiting(next);
		busy = null;
		void reloadAttention();
		if (offer) {
			await tick();
			document.getElementById(`${offer.key}-title`)?.focus();
		} else await moveFocus();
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
			const moveFocus = leaving(`s${s.id}-title`);
			items = rebuild(next, -1, null);
			list = next;
			setWaiting(next);
			void reloadAttention();
			void moveFocus();
		} catch (e) {
			failed(s, e, 'The suggestion could not be rejected. Try again.');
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
			const unsaved = 'Auto-confirm could not be turned on. Try again.';
			if (!late.lost(e, unsaved, o.name)) o.error = problemText(e, unsaved);
		} finally {
			o.busy = false;
		}
	}

	function dismiss(o: Offer) {
		const moveFocus = leaving(`${o.key}-title`);
		items = items.filter((i) => i.key !== o.key);
		void moveFocus();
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
	function targetFacts(s: Suggestion, g: SuggestionGroup): string[] {
		const parts = [targetMeta(s)];
		if (s.targetAmountCents != null) {
			const cents =
				s.targetKind === 'expected' && g.amountCents < 0
					? -s.targetAmountCents
					: s.targetAmountCents;
			parts.push(`${amountLabel[s.targetKind]} ${formatMoney(cents, s.currency)}`);
			if (s.targetKind === 'payment' && (s.paidCents ?? 0) > 0) {
				parts.push(`Paid so far ${formatMoney(s.paidCents ?? 0, s.currency)}`);
			}
			if (s.targetKind === 'bill' && s.shareCents != null) {
				parts.push(`Your share ${formatMoney(s.shareCents, s.currency)}`);
			}
		}
		return parts.filter(Boolean);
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
						<Prompt tone="offer">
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
		{#if incomplete}
			<LoadFailed text="Some suggestions could not be loaded." error={null} onretry={load} />
		{:else if groups.length === 0 && attention.length === 0}
			<p class="muted">No suggestions waiting.</p>
		{/if}
		{#if levels.alerts.length > 0}
			<Section title="Alerts" id="alerts">{@render rows(levels.alerts)}</Section>
		{/if}
		{#if levels.warnings.length > 0 || groups.length > 0}
			<Section title="Warnings" id="warnings">
				{@render rows(levels.warnings)}
				{#if groups.length > 0}{@render links()}{/if}
			</Section>
		{/if}
	{/if}
</Page>

{#snippet rows(list: Attention[])}
	{#each list as item (attentionKey(item))}
		<AttentionItem {item} {today} row onchanged={reloadAttention} />
	{/each}
{/snippet}

{#snippet links()}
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
					<tr aria-labelledby="s{s.id}-title" data-item>
						<td class="desc tx">
							<LevelIcon level="warning" />
							<span class="name">{g.description}</span><Facts
								facts={[
									formatDate(g.postedOn),
									{
										text: g.accountName,
										href: accountHref(g.accountId)
									}
								]}
								block
							/>
						</td>
						<td class="amt">{formatMoney(g.amountCents, g.currency)}</td>
						<td class="desc question">
							<span id="s{s.id}-title" class="name">
								<SuggestionQuestion suggestion={s} />
							</span><Facts facts={targetFacts(s, g)} block />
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
{/snippet}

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
	/* The warning triangle before the transaction. */
	td.tx :global(svg) {
		margin-right: var(--space-1);
	}
	td.buttons > div {
		display: flex;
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
	@media (max-width: 1023px) {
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
