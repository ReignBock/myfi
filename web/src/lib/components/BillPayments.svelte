<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import { resolve } from '$app/paths';
	import { paidAnotherWayHelp } from '#lib/account.ts';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { dateWindow, maxComment } from '#lib/billForm.ts';
	import {
		billProblem,
		currentPortions,
		dueForm,
		dueId,
		paidAmount,
		partPaid,
		statusText,
		toDueInput,
		validateDue,
		type BillDetail,
		type BillDue,
		type DueFormState
	} from '#lib/bills.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { formatBp } from '#lib/money.ts';
	import { monthLabel, monthName } from '#lib/months.ts';
	import { formatMoney } from '#lib/overview.ts';
	import Button from './Button.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Facts from './Facts.svelte';
	import Field from './Field.svelte';
	import HelpTip from './HelpTip.svelte';
	import PortionsEditor from './PortionsEditor.svelte';
	import ScrollMore from './ScrollMore.svelte';
	import TagTip from './TagTip.svelte';
	import WordTag from './WordTag.svelte';

	type Payment = components['schemas']['BillPayment'];
	type Person = components['schemas']['Person'];

	// A bill's due dates, newest first, each with what was paid and where it
	// stands. A row opens to its transactions, comment and split, and to what the
	// person can do with it: change it alone, mark it Paid another way, or unlink
	// a payment. The server says which of those it allows.
	let {
		bill,
		today,
		openOn = null,
		onchanged,
		onactual
	}: {
		bill: BillDetail;
		today: string;
		/** The scheduledOn of a due date to show open. */
		openOn?: string | null;
		/** Reads the bill again. */
		onchanged: () => Promise<void>;
		/** Runs after an actual amount was typed, with the button to return to. */
		onactual: (cents: number, from: HTMLElement | null) => void;
	} = $props();

	const uid = $props.id();
	const newest = $derived([...bill.dues].reverse());
	const pageSize = 24;
	let count = $state(pageSize);
	const rows = $derived(newest.slice(0, count));

	const open = new SvelteSet<string>();
	let editing = $state<string | null>(null);
	let busy = $state<string | null>(null);
	let failed = $state<{ id: string; text: string } | null>(null);

	/** Opens a due date's row, scrolls to it and moves the focus to its button. */
	export async function show(scheduledOn: string) {
		const at = newest.findIndex((d) => d.scheduledOn === scheduledOn);
		if (at < 0) return;
		count = Math.max(count, at + 1);
		const id = dueId(newest[at]!);
		open.add(id);
		await tick();
		const button = document.getElementById(`${uid}-${id}-button`);
		button?.scrollIntoView({ block: 'center' });
		button?.focus({ preventScroll: true });
	}

	$effect(() => {
		const on = openOn;
		if (on) untrack(() => void show(on));
	});

	// A typed actual amount already says how a due date was paid.
	function marks(d: BillDue): boolean {
		return d.can.handled && !(bill.kind === 'bill' && d.status === 'paid');
	}

	function toggle(id: string) {
		if (!open.delete(id)) open.add(id);
		else if (editing === id) editing = null;
	}

	// A click anywhere on a row opens or closes it, except on a control in it.
	function rowClick(e: MouseEvent, id: string) {
		if ((e.target as Element).closest('button, a, input')) return;
		toggle(id);
	}

	function nameOf(id: number): string {
		return bill.people.find((p) => p.id === id)?.name ?? 'Someone';
	}

	function amount(cents: number): string {
		return formatMoney(cents, bill.currency);
	}

	async function act(id: string, fallback: string, fn: () => Promise<unknown>): Promise<boolean> {
		if (busy) return false;
		busy = id;
		failed = null;
		try {
			await fn();
			await onchanged();
			return true;
		} catch (e) {
			failed = { id, text: problemText(e, fallback) };
			return false;
		} finally {
			busy = null;
		}
	}

	function patch(d: BillDue, body: components['schemas']['BillDueInput']) {
		return call(
			api.PATCH('/bills/{billId}/dues/{scheduledOn}', {
				params: { path: { billId: bill.id, scheduledOn: d.scheduledOn } },
				body
			})
		);
	}

	// Paid another way can be taken back on a bill that a person entered. On the
	// payment of an account nothing takes it back, so it asks first.
	let marking = $state<BillDue | null>(null);
	let markDialog = $state<ConfirmDialog>();

	function markHandled(d: BillDue, from: HTMLElement) {
		if (bill.kind !== 'bill') {
			marking = d;
			void markDialog?.show(from);
			return;
		}
		const handled = d.status !== 'handled';
		void act(dueId(d), 'It could not be saved. Try again.', () => patch(d, { handled }));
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
			return problemText(e, 'It could not be saved. Try again.');
		}
		await onchanged();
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

	// Editing one due date. Its percentages need the members of its group.
	let form = $state<DueFormState | null>(null);
	let was = $state.raw<DueFormState | null>(null);
	let members = $state.raw<Person[]>([]);
	let errors = $state<Record<string, string>>({});
	let formEl = $state<HTMLFormElement>();
	const range = $derived(dateWindow(today));

	async function edit(d: BillDue) {
		const id = dueId(d);
		if (busy) return;
		failed = null;
		errors = {};
		let list: Person[] = [];
		if (d.can.portions && d.entry) {
			busy = id;
			try {
				const groupId = d.entry.groupId;
				list = (await call(api.GET('/groups/{groupId}', { params: { path: { groupId } } })))
					.members;
			} catch (e) {
				failed = { id, text: problemText(e, 'The form could not be loaded. Try again.') };
				return;
			} finally {
				busy = null;
			}
		}
		members = list;
		was = dueForm(d, list, today, bill.people);
		form = $state.snapshot(was) as DueFormState;
		editing = id;
		await tick();
		formEl?.querySelector<HTMLElement>('input')?.focus();
	}

	async function closeForm(id: string) {
		editing = null;
		await tick();
		document.getElementById(`${uid}-${id}-edit`)?.querySelector('button')?.focus();
	}

	async function showErrors() {
		await tick();
		formEl?.querySelector<HTMLElement>('[aria-invalid="true"], .top')?.focus();
	}

	async function save(e: SubmitEvent, d: BillDue) {
		e.preventDefault();
		if (busy || !form || !was) return;
		errors = validateDue(form, was);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		const id = dueId(d);
		const body = toDueInput(form, was);
		if (Object.keys(body).length === 0) {
			void closeForm(id);
			return;
		}
		busy = id;
		try {
			const saved = await patch(d, body);
			// The one date of a bill that does not repeat names its row, and moves.
			open.delete(id);
			open.add(dueId(saved));
			await onchanged();
			busy = null;
			await closeForm(dueId(saved));
			if (body.actualCents != null)
				onactual(body.actualCents, document.getElementById(`${uid}-${dueId(saved)}-button`));
		} catch (err) {
			errors =
				err instanceof ApiError && err.status === 422
					? billProblem(err.problem)
					: { top: problemText(err, 'The due date could not be saved. Try again.') };
			void showErrors();
		} finally {
			busy = null;
		}
	}
</script>

{#if bill.dues.length === 0}
	<p class="muted">Nothing is due.</p>
{:else}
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
				{const stands = $derived(statusText(d.status, partPaid(d), bill.currency))}
				<tr class={['line', { open: isOpen }]} onclick={(e) => rowClick(e, id)}>
					<td class="desc">
						<span class="when">{formatDate(d.dueOn)}</span>{#if d.payoff}<span class="note">
								Payoff{d.promotionName ? ` of ${d.promotionName}` : ''}
							</span>{/if}<span class={['note', 'phone', { late }]}>{stands}</span>
					</td>
					<td class="amt wide">
						{#if d.predicted}<WordTag tag="Estimate" before />{/if}{d.expectedCents != null
							? amount(d.expectedCents)
							: ''}
					</td>
					<td class="amt">
						{#if paid != null}{amount(paid)}{:else if d.expectedCents != null}<span
								class="phone expected"
							>
								{#if d.predicted}<WordTag tag="Estimate" before />{/if}{amount(d.expectedCents)}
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
				{#if isOpen}
					<tr class="below" id="{uid}-{id}">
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
													{p.description ?? 'Payment'}{#if p.automatic}<TagTip tag="Automatic">
															<span class="tag">Automatic</span>
														</TagTip>{/if}
													<Facts
														facts={p.accountName
															? [formatDate(p.postedOn), p.accountName]
															: [formatDate(p.postedOn)]}
														block
													/>
												</span>
												<span class="sum">{amount(p.amountCents)}</span>
												{#if p.transactionId != null && !d.settled}
													<Button
														variant="secondary"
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

								{#if editing === id && form}
									<form novalidate onsubmit={(e) => save(e, d)} bind:this={formEl}>
										{#if errors.top}<p class="top" role="alert" tabindex="-1">{errors.top}</p>{/if}
										{#if d.can.change}
											<Field label="Due date" error={errors.date}>
												{#snippet input({ id, describedby, invalid })}
													<input
														{id}
														type="date"
														min={range.first}
														max={range.last}
														bind:value={form!.date}
														aria-describedby={describedby}
														aria-invalid={invalid}
													/>
												{/snippet}
											</Field>
											<Field label="Expected amount" unit="$" error={errors.amount}>
												{#snippet input({ id, describedby, invalid })}
													<input
														{id}
														type="text"
														inputmode="decimal"
														autocomplete="off"
														bind:value={form!.amount}
														aria-describedby={describedby}
														aria-invalid={invalid}
													/>
												{/snippet}
											</Field>
											{#if d.transactions.length === 0}
												<Field label="Actual amount" unit="$" error={errors.actual}>
													{#snippet input({ id, describedby, invalid })}
														<input
															{id}
															type="text"
															inputmode="decimal"
															autocomplete="off"
															bind:value={form!.actual}
															aria-describedby={describedby}
															aria-invalid={invalid}
														/>
													{/snippet}
												</Field>
											{/if}
											<Field label="Comment" error={errors.comment}>
												{#snippet input({ id, describedby, invalid })}
													<textarea
														{id}
														rows="2"
														maxlength={maxComment}
														bind:value={form!.comment}
														aria-describedby={describedby}
														aria-invalid={invalid}></textarea>
												{/snippet}
											</Field>
										{/if}
										{#if d.can.portions && form.portions.length > 0}
											<div
												oninput={() => {
													if (form!.portions.some((p) => p.former))
														form!.portions = currentPortions(form!.portions);
												}}
											>
												<PortionsEditor
													{members}
													bind:portions={form.portions}
													{errors}
													legend="Split for this due date"
												/>
											</div>
										{/if}
										<div class="buttons">
											<Button
												variant="secondary"
												disabled={busy !== null}
												onclick={() => closeForm(id)}
											>
												Cancel
											</Button>
											<Button type="submit" needsConnection disabled={busy !== null}>
												{busy === id ? 'Saving' : 'Save'}
											</Button>
										</div>
									</form>
								{:else if d.can.change || d.can.portions || marks(d)}
									<div class="buttons" role="group" aria-label="Actions">
										{#if d.can.change || d.can.portions}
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
{/if}

<ConfirmDialog
	bind:this={markDialog}
	title="Paid another way?"
	confirmLabel="Paid another way"
	busyLabel="Saving"
	onconfirm={confirmHandled}
	onclose={() => (marking = null)}
>
	{#snippet body()}
		{#if marking}
			<p>
				{marking.expectedCents != null ? `${amount(marking.expectedCents)} due` : 'The payment due'}
				{formatDate(marking.dueOn)} counts as paid. This cannot be undone.
			</p>
		{/if}
	{/snippet}
</ConfirmDialog>

<style>
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
	}
	.line {
		cursor: pointer;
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
	.tag {
		margin-left: var(--space-2);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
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
	form {
		display: grid;
		gap: var(--space-3);
		max-width: 480px;
	}
	textarea {
		resize: vertical;
	}
	.top {
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--attention);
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
	@media (max-width: 767px) {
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
