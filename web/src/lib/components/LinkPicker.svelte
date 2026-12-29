<script lang="ts">
	import { untrack } from 'svelte';
	import { api, call, problemText } from '#lib/api/client.ts';
	import { lateAnswers } from '#lib/late.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { canEdit, owedKinds } from '#lib/account.ts';
	import { cutShort } from '#lib/cutShort.ts';
	import type { BillDue, BillSummary } from '#lib/bills.ts';
	import {
		billChoiceText,
		billWhen,
		dueChoiceText,
		dueStands,
		entryChoiceText,
		entryWhen,
		linkBills,
		linkDues,
		linkGroups,
		linkKinds,
		nearestBill,
		nearestDue,
		otherSideText,
		transferDays,
		transferMatches,
		transferSince,
		type LinkKind
	} from '#lib/links.ts';
	import { moneyUnit } from '#lib/bills.ts';
	import { parseDollars } from '#lib/money.ts';
	import { formatMoney } from '#lib/overview.ts';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import Skeleton from './Skeleton.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type Transaction = components['schemas']['Transaction'];
	type Account = components['schemas']['Account'];
	type EntryToLink = components['schemas']['EntryToLink'];
	type LinkInput = components['schemas']['LinkInput'];
	type Suggestion = components['schemas']['Suggestion'];

	// Links one transaction manually: to a due date of a bill, to a payment a group kept from a
	// split that ended, to a card, loan or promotion the person can edit as a payment, or as a
	// transfer with the matching transaction on another account the person can edit. An
	// expected other side of a transaction added manually comes before them. The lists offer
	// only what the person may link; the server checks again and its refusal shows as it is.
	// onlinked runs after a link: it closes the picker.
	let {
		transaction: t,
		ownerId,
		currency,
		otherSides = [],
		onlinked,
		oncancel
	}: {
		transaction: Transaction;
		ownerId: number;
		/** What the transaction's account is in. */
		currency: string;
		/** The suggestions that this is the other side of one added manually. */
		otherSides?: Suggestion[];
		onlinked: () => void | Promise<void>;
		oncancel: () => void;
	} = $props();

	const labels: Record<LinkKind, string> = {
		expected: 'An expected transaction',
		bill: 'A bill',
		payment: 'A payment to a card, loan or promotion',
		transfer: 'A transfer'
	};

	const uid = $props.id();
	const kinds = $derived(linkKinds(t.amountCents, otherSides.length > 0));
	let kind = $state<LinkKind>(untrack(() => kinds[0]!));

	// What the lists hold, loaded when a kind first needs them. null while loading.
	let bills = $state.raw<BillSummary[] | null>(null);
	let entries = $state.raw<EntryToLink[]>([]);
	let dues = $state.raw<BillDue[] | null>(null);
	let accounts = $state<Account[] | null>(null);
	let matches = $state<{ row: Transaction; account: Account }[] | null>(null);
	let failure = $state<unknown>(null);
	let duesFailure = $state<unknown>(null);

	// The bill or the entry chosen.
	type Choice = { billId: number } | { entryId: number };
	let choice = $state.raw<Choice | null>(null);
	let scheduledOn = $state<string | null>(null);
	let targetAccountId = $state<number | null>(null);
	let otherId = $state<number | null>(null);
	let suggestionId = $state<number | null>(untrack(() => otherSides[0]?.id ?? null));
	let arrived = $state('');
	let arrivedError = $state('');

	let busy = $state(false);
	let error = $state('');

	let seq = 0;
	const late = lateAnswers(() => t.description);

	$effect(() => {
		untrack(() => void choose(kind));
	});

	async function loadAccounts(): Promise<Account[]> {
		if (accounts) return accounts;
		const list = (await call(api.GET('/accounts'))).filter(
			(a) => a.id !== t.accountId && canEdit(a.rights)
		);
		accounts = list;
		return list;
	}

	async function choose(k: LinkKind) {
		const s = ++seq;
		failure = null;
		error = '';
		if (k === 'expected') return;
		try {
			if (k === 'bill') {
				if (!bills) {
					// Groups count in US dollars.
					const [all, groups, kept] = await Promise.all([
						call(api.GET('/bills')),
						call(api.GET('/groups')),
						currency === 'USD' ? call(api.GET('/entries-to-link')) : []
					]);
					if (s !== seq) return;
					const theirs = new Set(linkGroups(groups, ownerId).map((g) => g.id));
					entries = kept.filter((e) => theirs.has(e.groupId));
					bills = linkBills(all, groups, ownerId, currency);
				}
				if (choice) {
					if ('billId' in choice && !dues) await pickBill(choice.billId, s);
					return;
				}
				const first = nearestBill(t, bills)?.id;
				if (first != null) await pickBill(first, s);
				else if (entries[0]) choice = { entryId: entries[0].entryId };
			} else if (k === 'payment') {
				const list = (await loadAccounts()).filter((a) => owedKinds.has(a.kind));
				if (s !== seq) return;
				targetAccountId ??= list[0]?.id ?? null;
			} else {
				if (!matches) await loadMatches(s);
			}
		} catch (e) {
			if (s === seq) failure = e;
		}
	}

	async function pickBill(id: number, s = ++seq) {
		choice = { billId: id };
		duesFailure = null;
		dues = null;
		scheduledOn = null;
		try {
			const b = await call(api.GET('/bills/{billId}', { params: { path: { billId: id } } }));
			if (s !== seq) return;
			dues = linkDues(b.dues, currency);
			scheduledOn = nearestDue(t, dues)?.scheduledOn ?? null;
		} catch (e) {
			if (s === seq) duesFailure = e;
		}
	}

	function pick(value: string) {
		const [kind, id] = value.split('-');
		if (kind === 'bill') return void pickBill(Number(id));
		seq++;
		choice = { entryId: Number(id) };
	}

	const value = $derived(
		!choice ? null : 'billId' in choice ? `bill-${choice.billId}` : `entry-${choice.entryId}`
	);
	// What tells the choice apart, shown under a box that is too narrow for it.
	const when = $derived.by(() => {
		const c = choice;
		if (!c || !bills) return null;
		if ('entryId' in c) {
			const entry = entries.find((e) => e.entryId === c.entryId);
			return entry ? entryWhen(entry) : null;
		}
		const bill = bills.find((b) => b.id === c.billId);
		return bill ? billWhen(bill, bills) : null;
	});

	const due = $derived(dues?.find((d) => d.scheduledOn === scheduledOn));

	// The text that the bill's box shows, and whether each box cuts its text off.
	const chosen = $derived.by(() => {
		const c = choice;
		if (!c) return null;
		if ('entryId' in c) {
			const entry = entries.find((e) => e.entryId === c.entryId);
			return entry ? entryChoiceText(entry) : null;
		}
		const bill = bills?.find((b) => b.id === c.billId);
		return bill ? billChoiceText(bill, bills ?? []) : null;
	});
	let billCut = $state(false);
	let dueCut = $state(false);
	let matchCut = $state(false);

	// The most pages read per account when looking for the other half.
	const maxPages = 5;

	async function loadMatches(s: number) {
		const list = await loadAccounts();
		const since = transferSince(t.postedOn);
		const found = await Promise.all(
			list.map(async (account) => {
				const rows: Transaction[] = [];
				let cursor: string | undefined;
				for (let i = 0; i < maxPages; i++) {
					const page = await call(
						api.GET('/accounts/{accountId}/transactions', {
							params: {
								path: { accountId: account.id },
								query: { since, ...(cursor ? { cursor } : {}) }
							}
						})
					);
					rows.push(...page.transactions);
					cursor = page.nextCursor;
					if (!cursor) break;
				}
				return transferMatches(t, rows, account.currency === currency).map((row) => ({
					row,
					account
				}));
			})
		);
		if (s !== seq) return;
		// Another currency offers more than the one that fits, so it comes last.
		const other = (m: { account: Account }) => Number(m.account.currency !== currency);
		matches = found.flat().sort((a, b) => other(a) - other(b));
		// One in another currency is a guess, so it waits for the person to choose it.
		otherId = matches.find((m) => !other(m))?.row.id ?? null;
	}

	const payTargets = $derived((accounts ?? []).filter((a) => owedKinds.has(a.kind)));
	// The account paid, when it is a payment and in another currency than the transaction.
	const abroad = $derived(
		kind === 'payment'
			? payTargets.find((a) => a.id === targetAccountId && a.currency !== currency)
			: undefined
	);

	// What arrived in one currency says nothing about another.
	function pickTarget(id: number | null) {
		const currencyOf = (a: number | null) => payTargets.find((x) => x.id === a)?.currency;
		if (currencyOf(id) !== currencyOf(targetAccountId)) arrived = arrivedError = '';
		targetAccountId = id;
	}

	function linkBody(): { id: number; body: LinkInput } | null {
		switch (kind) {
			case 'bill':
				if (choice && 'entryId' in choice) {
					const { entryId } = choice;
					const groupId = entries.find((e) => e.entryId === entryId)?.groupId;
					if (groupId == null) return null;
					return { id: t.id, body: { kind: 'entry', groupId, entryId } };
				}
				if (!choice || scheduledOn == null) return null;
				return { id: t.id, body: { kind: 'bill', billId: choice.billId, scheduledOn } };
			case 'payment':
				if (targetAccountId == null) return null;
				if (abroad) {
					const p = parseDollars(arrived);
					if ('error' in p) return null;
					return { id: t.id, body: { kind: 'payment', targetAccountId, arrivedCents: p.cents } };
				}
				return { id: t.id, body: { kind: 'payment', targetAccountId } };
			case 'transfer':
				if (otherId == null) return null;
				// The link starts from the money out.
				return t.amountCents < 0
					? { id: t.id, body: { kind: 'transfer', inTransactionId: otherId } }
					: { id: otherId, body: { kind: 'transfer', inTransactionId: t.id } };
			default:
				return null;
		}
	}

	function linkRequest(): (() => Promise<unknown>) | null {
		if (kind === 'expected') {
			const id = suggestionId;
			if (id == null) return null;
			const path = { params: { path: { suggestionId: id } } };
			return () => call(api.POST('/suggestions/{suggestionId}/accept', path));
		}
		const req = linkBody();
		if (!req) return null;
		const path = { params: { path: { transactionId: req.id } }, body: req.body };
		return () => call(api.POST('/transactions/{transactionId}/links', path));
	}

	const unlinked = 'The transaction could not be linked. Try again.';
	const told = untrack(() => onlinked);

	async function link(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		arrivedError = '';
		if (abroad) {
			const p = parseDollars(arrived);
			if ('error' in p) {
				arrivedError = p.error;
				return;
			}
		}
		const request = linkRequest();
		if (!request) return;
		busy = true;
		error = '';
		try {
			await request();
		} catch (err) {
			busy = false;
			if (!late.lost(err, unlinked)) error = problemText(err, unlinked);
			return;
		}
		try {
			await told();
		} finally {
			busy = false;
		}
	}

	const match = $derived(matches?.find((m) => m.row.id === otherId));

	/** What tells matches of one account apart. */
	function matchWhen(m: { row: Transaction; account: Account }): string {
		return `${formatDate(m.row.postedOn)}, ${formatMoney(m.row.amountCents, m.account.currency)}`;
	}

	function matchText(m: { row: Transaction; account: Account }): string {
		return `${m.account.shownName}: ${m.row.description}, ${matchWhen(m)}`;
	}
</script>

<div class="picker">
	<fieldset>
		<legend>Link to</legend>
		{#each kinds as k (k)}
			<label class="choice">
				<input
					type="radio"
					name="link-kind-{uid}"
					value={k}
					bind:group={kind}
					onchange={() => void choose(k)}
				/>
				{labels[k]}
			</label>
		{/each}
	</fieldset>

	<form onsubmit={link} novalidate>
		{#if failure != null}
			<div role="alert">
				<LoadFailed
					text="The choices could not be loaded."
					error={failure}
					onretry={() => void choose(kind)}
				/>
			</div>
		{:else if kind === 'expected'}
			<Field label="Expected transaction">
				{#snippet input({ id })}
					<select {id} bind:value={suggestionId}>
						{#each otherSides as s (s.id)}
							<option value={s.id}>{otherSideText(s, currency)}</option>
						{/each}
					</select>
				{/snippet}
			</Field>
		{:else if kind === 'bill'}
			{#if !bills}
				<div role="status" aria-label="Loading"><Skeleton class="line" /></div>
			{:else if bills.length === 0 && entries.length === 0}
				<p class="muted">You have no bill that this transaction can pay.</p>
			{:else}
				<Field label="Bill">
					{#snippet input({ id })}
						<select
							{id}
							{value}
							onchange={(e) => pick(e.currentTarget.value)}
							{@attach cutShort(chosen, (cut) => (billCut = cut))}
						>
							{#each bills ?? [] as b (b.id)}
								<option value="bill-{b.id}">{billChoiceText(b, bills ?? [])}</option>
							{/each}
							{#each entries as e (e.entryId)}
								<option value="entry-{e.entryId}">{entryChoiceText(e)}</option>
							{/each}
						</select>
					{/snippet}
				</Field>
				{#if when && billCut}<p class="when">{when}</p>{/if}
				{#if choice && 'entryId' in choice}
					<!-- An entry is one payment: it has no due dates to choose from. -->
				{:else if duesFailure != null}
					<div role="alert">
						<LoadFailed
							text="The due dates could not be loaded."
							error={duesFailure}
							onretry={() => {
								if (choice && 'billId' in choice) void pickBill(choice.billId);
							}}
						/>
					</div>
				{:else if !dues}
					<div role="status" aria-label="Loading"><Skeleton class="line" /></div>
				{:else if dues.length === 0}
					<p class="muted">No due date of this bill can take this transaction.</p>
				{:else}
					<Field label="Due date">
						{#snippet input({ id })}
							<select
								{id}
								bind:value={scheduledOn}
								{@attach cutShort(due ? dueChoiceText(due) : null, (cut) => (dueCut = cut))}
							>
								{#each dues ?? [] as d (d.scheduledOn)}
									<option value={d.scheduledOn}>{dueChoiceText(d)}</option>
								{/each}
							</select>
						{/snippet}
					</Field>
					{#if due && dueCut}<p class="when">{dueStands(due)}</p>{/if}
				{/if}
			{/if}
		{:else if kind === 'payment'}
			{#if !accounts}
				<div role="status" aria-label="Loading"><Skeleton class="line" /></div>
			{:else if payTargets.length === 0}
				<p class="muted">You can edit no card, loan or promotion to pay.</p>
			{:else}
				<Field label="Account">
					{#snippet input({ id })}
						<select {id} bind:value={() => targetAccountId, pickTarget}>
							{#each payTargets as a (a.id)}
								<option value={a.id}>{a.shownName}</option>
							{/each}
						</select>
					{/snippet}
				</Field>
				{#if abroad}
					<Field label="Amount that arrived" unit={moneyUnit(abroad.currency)} error={arrivedError}>
						{#snippet input({ id, describedby, invalid })}
							<input
								{id}
								type="text"
								inputmode="decimal"
								autocomplete="off"
								bind:value={arrived}
								aria-describedby={describedby}
								aria-invalid={invalid}
							/>
						{/snippet}
					</Field>
				{/if}
			{/if}
		{:else if !matches}
			<div role="status" aria-label="Loading"><Skeleton class="line" /></div>
		{:else if matches.length === 0}
			<p class="muted">
				No account you can edit has a matching transaction within {transferDays} days of this one.
			</p>
		{:else}
			<Field label="Matching transaction">
				{#snippet input({ id })}
					<select
						{id}
						bind:value={otherId}
						{@attach cutShort(match ? matchText(match) : null, (cut) => (matchCut = cut))}
					>
						{#if !matches?.some((m) => m.account.currency === currency)}
							<option value={null}>Choose a transaction</option>
						{/if}
						{#each matches ?? [] as m (m.row.id)}
							<option value={m.row.id}>{matchText(m)}</option>
						{/each}
					</select>
				{/snippet}
			</Field>
			{#if match && matchCut}<p class="when">{matchWhen(match)}</p>{/if}
		{/if}
		{#if error}<p class="error" role="alert">{error}</p>{/if}
		<div class="buttons">
			<Button variant="secondary" disabled={busy} onclick={oncancel}>Cancel</Button>
			<Button type="submit" needsConnection disabled={busy || (!abroad && !linkRequest())}>
				{busy ? 'Linking' : 'Link'}
			</Button>
		</div>
	</form>
</div>

<style>
	.picker,
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	p {
		margin: 0;
	}
	fieldset {
		display: flex;
		flex-direction: column;
		gap: var(--space-1);
		margin: 0;
		padding: 0;
		border: 0;
	}
	legend {
		margin-bottom: var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.choice {
		display: flex;
		align-items: center;
		gap: var(--space-2);
		min-height: 44px;
		cursor: pointer;
	}
	.choice input {
		width: 20px;
		height: 20px;
		margin: 0;
		accent-color: var(--accent);
	}
	/* A percentage, so a long choice does not widen the table on a phone. */
	select {
		width: 100%;
		min-height: 44px;
	}
	.when {
		color: var(--muted);
		font-size: var(--text-sm);
	}
	.picker :global(.line) {
		height: var(--space-5);
	}
	.muted {
		color: var(--muted);
		font-size: var(--text-sm);
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--space-2);
	}
</style>
