<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { SvelteMap, SvelteSet } from 'svelte/reactivity';
	import { resolve } from '$app/paths';
	import { paidAnotherWayHelp } from '#lib/account.ts';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		dueId,
		dueNamed,
		paidAmount,
		partPaid,
		statusText,
		type BillDetail,
		type BillDue
	} from '#lib/bills.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { formatBp } from '#lib/money.ts';
	import { monthLabel, monthName } from '#lib/months.ts';
	import { formatMoney } from '#lib/overview.ts';
	import BillDueForm from './BillDueForm.svelte';
	import Button from './Button.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Facts from './Facts.svelte';
	import HelpTip from './HelpTip.svelte';
	import ScrollMore from './ScrollMore.svelte';
	import WordTag from './WordTag.svelte';

	type Payment = components['schemas']['BillPayment'];
	type Sharing = Pick<components['schemas']['Group'], 'members'> & {
		types: components['schemas']['BillType'][];
	};

	// A bill's due dates, newest first, each with what was paid and where it
	// stands. A row opens to its transactions, comment and split, and to what the
	// person can do with it: change it alone, mark it Paid another way, or unlink
	// a payment. The server says which of those it allows.
	let {
		bill,
		today,
		openOn = null,
		onchanged,
		onactual,
		onfailed
	}: {
		bill: BillDetail;
		today: string;
		/** The scheduledOn of a due date to show open. */
		openOn?: string | null;
		/** Reads the bill again. */
		onchanged: () => Promise<unknown>;
		/** Runs after an actual amount was typed, with the button to return to. */
		onactual: (cents: number, from: HTMLElement | null) => void;
		/** Gives what to say here of a change that failed, or nothing when the page has said it. */
		onfailed: (err: unknown, fallback: string) => Promise<string | undefined>;
	} = $props();

	// An answer can come after the person left the bill. It goes to the callbacks
	// of the visit it was asked in, not to those of the bill that shows by then.
	const told = untrack(() => ({ changed: onchanged, actual: onactual, failed: onfailed }));

	const uid = $props.id();
	const newest = $derived([...bill.dues].reverse());
	const pageSize = 24;
	let count = $state(pageSize);
	const rows = $derived(newest.slice(0, count));

	const open = new SvelteSet<string>();
	// The due dates with a form, by dueId, and what each form needs of its group. A
	// closed row keeps its form, so nothing typed is lost.
	const editing = new SvelteMap<string, Sharing>();
	let busy = $state<string | null>(null);
	let failed = $state<{ id: string; text: string } | null>(null);

	/** Opens a due date's row, scrolls to it and moves the focus to its button. */
	export async function show(due: BillDue) {
		const id = dueId(due);
		const at = newest.findIndex((d) => dueId(d) === id);
		if (at < 0) return;
		count = Math.max(count, at + 1);
		open.add(id);
		await tick();
		const button = rowButton(id);
		button?.scrollIntoView({ block: 'center' });
		button?.focus({ preventScroll: true });
	}

	$effect(() => {
		const on = openOn;
		if (!on) return;
		untrack(() => {
			const due = dueNamed(bill.dues, on);
			if (due) void show(due);
		});
	});

	function rowButton(id: string): HTMLElement | null {
		return document.getElementById(`${uid}-${id}-button`);
	}

	// A typed actual amount already says how a due date was paid.
	function marks(d: BillDue): boolean {
		return d.can.handled && !(bill.kind === 'bill' && d.status === 'paid');
	}

	function changes(d: BillDue): boolean {
		return d.can.change || d.can.portions || d.can.payer;
	}

	function toggle(id: string) {
		if (!open.delete(id)) open.add(id);
	}

	// A click anywhere on a row opens or closes it, except on a control in it.
	function rowClick(e: MouseEvent, id: string) {
		if ((e.target as Element).closest('button, a, input')) return;
		toggle(id);
	}

	function nameOf(id: number): string {
		return bill.people.find((p) => p.id === id)?.name ?? 'Someone';
	}

	function amount(d: BillDue, cents: number): string {
		return formatMoney(cents, d.currency);
	}

	async function act(id: string, fallback: string, fn: () => Promise<unknown>): Promise<void> {
		if (busy) return;
		busy = id;
		failed = null;
		try {
			await fn();
			await told.changed();
		} catch (e) {
			const text = await told.failed(e, fallback);
			if (text) failed = { id, text };
		} finally {
			busy = null;
		}
		// The button that was pressed may be gone.
		await tick();
		if (document.activeElement === document.body) rowButton(id)?.focus();
	}

	// Paid another way can be taken back on a bill that a person entered. On the
	// payment of an account nothing takes it back, so it asks first.
	let marking = $state<BillDue | null>(null);
	let markDialog = $state<ConfirmDialog>();
	const unmarked = 'Paid another way could not be saved. Try again.';

	function markHandled(d: BillDue, from: HTMLElement) {
		if (bill.kind !== 'bill') {
			marking = d;
			void markDialog?.show(from);
			return;
		}
		const path = { billId: bill.id, scheduledOn: d.scheduledOn };
		const handled = d.status !== 'handled';
		void act(dueId(d), unmarked, () =>
			call(api.PATCH('/bills/{billId}/dues/{scheduledOn}', { params: { path }, body: { handled } }))
		);
	}

	async function confirmHandled(): Promise<string | void> {
		const d = marking;
		if (!d || bill.accountId == null) return;
		const query = d.payoff ? { payoff: true, promotionId: d.promotionId } : {};
		try {
			await call(
				api.POST('/accounts/{accountId}/handled/{dueOn}', {
					params: { path: { accountId: bill.accountId, dueOn: d.dueOn }, query }
				})
			);
		} catch (e) {
			return told.failed(e, unmarked);
		}
		await told.changed();
	}

	function markClosed(returned: boolean) {
		if (!returned && marking) rowButton(dueId(marking))?.focus();
		marking = null;
	}

	// One due date taken out of the bill does not come back, so it asks first.
	let removing = $state<BillDue | null>(null);
	let removeDialog = $state<ConfirmDialog>();

	function askRemove(d: BillDue, from: HTMLElement) {
		removing = d;
		void removeDialog?.show(from);
	}

	async function remove(): Promise<string | void> {
		const d = removing;
		if (!d) return;
		try {
			await call(
				api.DELETE('/bills/{billId}/dues/{scheduledOn}', {
					params: { path: { billId: bill.id, scheduledOn: d.scheduledOn } }
				})
			);
		} catch (e) {
			return told.failed(e, 'The due date could not be removed. Try again.');
		}
		await told.changed();
	}

	/** The row is gone after a removal: the focus goes to the newest one left. */
	function removeClosed() {
		removing = null;
		void tick().then(() => {
			if (document.activeElement === document.body && newest[0])
				rowButton(dueId(newest[0]))?.focus();
		});
	}

	function unlink(d: BillDue, p: Payment) {
		void act(dueId(d), 'The link could not be removed. Try again.', () =>
			call(
				api.DELETE('/transactions/{transactionId}/links', {
					params: { path: { transactionId: p.transactionId! } }
				})
			)
		);
	}

	/** Opens the form of a due date. Its split needs the members and types of its group. */
	async function edit(d: BillDue) {
		const id = dueId(d);
		if (busy) return;
		failed = null;
		let sharing: Sharing = { members: [], types: [] };
		if ((d.can.portions || d.can.payer) && d.entry) {
			busy = id;
			try {
				const path = { params: { path: { groupId: d.entry.groupId } } };
				const [group, types] = await Promise.all([
					call(api.GET('/groups/{groupId}', path)),
					call(api.GET('/groups/{groupId}/bill-types', path))
				]);
				sharing = { members: group.members, types };
			} catch (e) {
				failed = { id, text: problemText(e, 'The form could not be loaded. Try again.') };
				return;
			} finally {
				busy = null;
			}
		}
		editing.set(id, sharing);
	}

	async function closeForm(id: string) {
		editing.delete(id);
		await tick();
		document.getElementById(`${uid}-${id}-edit`)?.querySelector('button')?.focus();
	}

	async function saved(was: string, due: BillDue, actualCents?: number) {
		// The one date of a bill that does not repeat names its row, and moves.
		const id = dueId(due);
		if (open.delete(was)) open.add(id);
		await told.changed();
		editing.delete(was);
		await closeForm(id);
		// Dollars of a split that ended say nothing of a bill in another currency.
		if (actualCents != null && due.currency === bill.currency)
			told.actual(actualCents, rowButton(id));
	}
</script>

<table class="data">
	<thead>
		<tr>
			<th scope="col">Due</th>
			<th scope="col" class="amt wide">Expected</th>
			<th scope="col" class="amt">
				<span class="wide">Actual</span><span class="phone">Amount</span>
			</th>
			<th scope="col" class="wide">Transaction</th>
			<th scope="col" class="wide">Status</th>
			<th scope="col" class="act"><span class="visually-hidden">Details</span></th>
		</tr>
	</thead>
	<tbody>
		{#each rows as d (dueId(d))}
			{const id = $derived(dueId(d))}
			{const isOpen = $derived(open.has(id))}
			{const paid = $derived(paidAmount(d))}
			{const first = $derived(d.transactions[0])}
			{const late = $derived(d.status === 'overdue')}
			{const stands = $derived(statusText(d.status, partPaid(d), d.currency))}
			<tr class={['line', { open: isOpen }]} onclick={(e) => rowClick(e, id)}>
				<td class="desc">
					<span class="when">{formatDate(d.dueOn)}</span>{#if d.payoff}<span class="note">
							Payoff{d.promotionName ? ` of ${d.promotionName}` : ''}
						</span>{/if}<span class={['note', 'phone', { late }]}>{stands}</span>
				</td>
				<td class="amt wide">
					{#if d.predicted}<WordTag tag="Estimate" before />{/if}{d.expectedCents != null
						? amount(d, d.expectedCents)
						: ''}
				</td>
				<td class="amt">
					{#if paid != null}{amount(d, paid)}{:else if d.expectedCents != null}<span
							class="phone expected"
						>
							{#if d.predicted}<WordTag tag="Estimate" before />{/if}{amount(d, d.expectedCents)}
						</span>{/if}
				</td>
				<td class="wide desc">
					{#if first}{first.description ?? 'Payment'}<span class="note">
							{formatDate(first.postedOn)}{d.transactions.length > 1
								? `, and ${d.transactions.length - 1} more`
								: ''}
						</span>{/if}
				</td>
				<td class={['wide', { late }]}>{stands}</td>
				<td class="act">
					<button
						type="button"
						class="open-button"
						id="{uid}-{id}-button"
						aria-expanded={isOpen}
						aria-controls="{uid}-{id}"
						aria-label="Details for {formatDate(d.dueOn)}{d.payoff ? ', payoff' : ''}"
						onclick={() => toggle(id)}
					>
						<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
							<path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="2" />
						</svg>
					</button>
				</td>
			</tr>
			{const sharing = $derived(changes(d) ? editing.get(id) : undefined)}
			{#if isOpen || sharing}
				<tr class="below" id="{uid}-{id}" hidden={!isOpen}>
					<td colspan="6">
						<div class="inside">
							{#if d.settled && d.entry}
								<p class="notice">
									{monthName(d.entry.month)} is settled. Reopen it in History to change this due date.
								</p>
							{/if}
							{#if d.transactions.length > 0}
								<ul class="paid" aria-label="Transactions">
									{#each d.transactions as p, i (p.transactionId ?? `p${i}`)}
										<li>
											<span class="what">
												{p.description ?? 'Payment'}{#if p.automatic}<WordTag
														tag="Automatic"
													/>{/if}
												<Facts
													facts={p.accountName
														? [formatDate(p.postedOn), p.accountName]
														: [formatDate(p.postedOn)]}
													block
												/>
											</span>
											<span class="sum">{amount(d, p.amountCents)}</span>
											{#if p.transactionId != null && !d.settled}
												<Button
													variant="quiet"
													needsConnection
													disabled={busy !== null}
													onclick={() => unlink(d, p)}
												>
													{p.automatic ? 'Undo link' : 'Unlink'}<span class="visually-hidden">
														{p.description ?? 'Payment'}, {formatDate(p.postedOn)}
													</span>
												</Button>
											{/if}
										</li>
									{/each}
								</ul>
							{/if}
							{#if d.comment || d.entry || d.transactions.length === 0}
								<dl>
									{#if d.transactions.length === 0}
										<div>
											<dt>Transactions</dt>
											<dd>None linked</dd>
										</div>
									{/if}
									{#if d.comment}
										<div>
											<dt>Comment</dt>
											<dd>{d.comment}</dd>
										</div>
									{/if}
									{#if d.entry}
										<div>
											<dt>Split</dt>
											<dd>
												{d.entry.portions
													.map((p) => `${nameOf(p.personId)} ${formatBp(p.bp)}`)
													.join(', ')}
											</dd>
										</div>
										<div>
											<dt>Bill type</dt>
											<dd>{d.entry.billTypeName}</dd>
										</div>
										<div>
											<dt>Paid by</dt>
											<dd>{nameOf(d.entry.payerId)}</dd>
										</div>
										<div>
											<dt>Counts in</dt>
											<dd>
												<a
													href={resolve(
														`/(app)/splits?group=${d.entry.groupId}&month=${d.entry.month}`
													)}
												>
													{monthLabel(d.entry.month)}
												</a>
											</dd>
										</div>
									{/if}
								</dl>
							{/if}

							{#if sharing}
								<BillDueForm
									{bill}
									due={d}
									members={sharing.members}
									types={sharing.types}
									{today}
									onsaved={(due, actual) => saved(id, due, actual)}
									oncancel={() => closeForm(id)}
									onfailed={told.failed}
								/>
							{:else if changes(d) || marks(d) || d.can.remove}
								<div class="buttons" role="group" aria-label="Actions">
									{#if changes(d)}
										<span id="{uid}-{id}-edit" class="keep">
											<Button
												variant="secondary"
												needsConnection
												disabled={busy !== null}
												onclick={() => edit(d)}
											>
												{d.can.change ? 'Edit' : 'Change split'}
											</Button>
										</span>
									{/if}
									{#if marks(d)}
										{const undo = $derived(d.status === 'handled' && bill.kind === 'bill')}
										{#snippet mark(tip?: string)}
											<Button
												variant="secondary"
												needsConnection
												disabled={busy !== null}
												describedby={tip}
												onclick={(e) => markHandled(d, e.currentTarget as HTMLElement)}
											>
												{undo ? 'Undo Paid another way' : 'Paid another way'}
											</Button>
										{/snippet}
										{#if undo}{@render mark()}{:else}<HelpTip
												label="Paid another way"
												parts={paidAnotherWayHelp(d.payoff ? 'payoff' : 'due')}
												control={mark}
											/>{/if}
									{/if}
									{#if d.can.remove}
										<Button
											variant="secondary"
											needsConnection
											disabled={busy !== null}
											onclick={(e) => askRemove(d, e.currentTarget as HTMLElement)}
										>
											Remove
										</Button>
									{/if}
								</div>
							{/if}
							{#if failed?.id === id}<p class="error" role="alert">{failed.text}</p>{/if}
						</div>
					</td>
				</tr>
			{/if}
		{/each}
	</tbody>
</table>
{#if rows.length < newest.length}
	<ScrollMore loading={false} failed={false} what="payments" onmore={() => (count += pageSize)} />
{/if}

<ConfirmDialog
	bind:this={markDialog}
	title="Paid another way?"
	confirmLabel="Paid another way"
	busyLabel="Saving"
	about={bill.name}
	onconfirm={confirmHandled}
	onclose={markClosed}
>
	{#snippet body()}
		{#if marking}
			<p>
				{marking.expectedCents != null
					? `${amount(marking, marking.expectedCents)} due`
					: 'The payment due'}
				{formatDate(marking.dueOn)} counts as paid. This cannot be undone.
			</p>
		{/if}
	{/snippet}
</ConfirmDialog>

<ConfirmDialog
	bind:this={removeDialog}
	title="Remove this due date?"
	confirmLabel="Remove"
	busyLabel="Removing"
	about={bill.name}
	onconfirm={remove}
	onclose={removeClosed}
>
	{#snippet body()}
		{#if removing}
			<p>
				{removing.expectedCents != null
					? `${amount(removing, removing.expectedCents)} due`
					: 'The payment due'}
				{formatDate(removing.dueOn)} leaves {bill.name}{removing.entry
					? ` and ${monthName(removing.entry.month)} in Splits`
					: ''}. The other due dates stay. This cannot be undone.
			</p>
		{/if}
	{/snippet}
</ConfirmDialog>

<style>
	p {
		margin: 0;
	}
	.line {
		cursor: pointer;
	}
	table .desc {
		overflow-wrap: anywhere;
	}
	.when {
		white-space: nowrap;
		font-variant-numeric: tabular-nums;
	}
	.late,
	table .note.late {
		color: var(--attention);
		font-weight: 600;
	}
	.expected {
		color: var(--muted);
	}
	.phone {
		display: none;
	}
	.open-button {
		display: inline-grid;
		place-items: center;
		width: 44px;
		height: 44px;
		padding: 0;
		border: none;
		border-radius: var(--radius);
		background: none;
		color: var(--muted);
		cursor: pointer;
	}
	.open-button:hover {
		color: var(--text);
	}
	.open-button[aria-expanded='true'] svg {
		transform: rotate(180deg);
	}
	tr.open > td {
		border-bottom: none;
		background: var(--surface2);
	}
	table.data tr.below > td,
	table.data tr.below:hover > td {
		padding-top: 0;
		background: var(--surface2);
	}
	.inside {
		display: grid;
		gap: var(--space-3);
		max-width: 640px;
		padding-top: var(--space-2);
	}
	.notice {
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
	}
	.paid {
		display: grid;
		gap: var(--space-2);
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.paid li {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2) var(--space-3);
	}
	.what {
		flex: 1 1 10rem;
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.sum {
		font-variant-numeric: tabular-nums;
	}
	dl {
		display: grid;
		gap: var(--space-2);
		margin: 0;
	}
	dl > div {
		display: grid;
		grid-template-columns: 8rem minmax(0, 1fr);
		gap: var(--space-3);
	}
	dt {
		color: var(--muted);
	}
	dd {
		margin: 0;
		overflow-wrap: anywhere;
	}
	dd a {
		color: var(--accent);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2);
	}
	.keep {
		display: contents;
	}
	.error {
		color: var(--attention);
	}
	/* A small screen beside the sidebar has no room for the columns either. */
	@media (max-width: 1023px) {
		.wide {
			display: none;
		}
		.phone {
			display: inline;
		}
		table.data .note.phone {
			display: block;
		}
		dl > div {
			grid-template-columns: 6rem minmax(0, 1fr);
		}
	}
</style>
