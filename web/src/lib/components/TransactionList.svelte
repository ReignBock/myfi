<script lang="ts">
	import { untrack } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		canUndo,
		canUnlink,
		entryFormOf,
		interestAction,
		linkText,
		rowControls,
		rowNote,
		rowTag
	} from '#lib/account.ts';
	import { canLink } from '#lib/links.ts';
	import { formatCents } from '#lib/money.ts';
	import Button from './Button.svelte';
	import RowMenu from './RowMenu.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import EntryForm from './EntryForm.svelte';
	import LinkPicker from './LinkPicker.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import MatchRow from './MatchRow.svelte';
	import Skeleton from './Skeleton.svelte';
	import TransactionComments from './TransactionComments.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type Transaction = components['schemas']['Transaction'];
	type EntryInput = components['schemas']['EntryInput'];

	// An account's transactions, newest first, 100 at a time: synced,
	// pending, hand-entered and expected. With since, only those posted on or
	// after it, and a link to show all. Synced rows have no edit or delete
	// control; with edit rights, hand-entered and expected rows can be changed
	// and removed, an expected row marked handled, a posted row with no link
	// linked, an automatic link undone and another unlinked. Anyone who can see
	// the account can comment. A match to an expected transaction shows in
	// MatchRow. On a savings account, edit rights mark posted money in as
	// interest or not. onchanged runs after each change, so the page
	// can reload the balance.
	let {
		accountId,
		ownerId,
		since,
		editable,
		savings = null,
		onchanged,
		onmarked
	}: {
		accountId: number;
		ownerId: number;
		since: string | null;
		editable: boolean;
		/** On a savings account: whether it is manual. */
		savings?: { manual: boolean } | null;
		onchanged: () => void;
		/** Runs after a row is marked as interest. */
		onmarked?: (t: Transaction) => void;
	} = $props();

	let rows = $state<Transaction[] | null>(null);
	let next = $state<string | undefined>(undefined);
	let failure = $state<unknown>(null);
	let more = $state(false);
	let moreError = $state('');
	let editing = $state<number | null>(null);
	let linking = $state<number | null>(null);
	let open = $state<number | null>(null);
	let rowError = $state<{ id: number; text: string } | null>(null);
	let undoing = $state<number | null>(null);

	let confirm = $state<ConfirmDialog>();
	let removing = $state<Transaction | null>(null);

	let seq = 0;

	// The page passes accountId from an account it loads again after each
	// change. A derived ID changes only when the number does, so a reload of
	// the page does not load the list again, which would drop the focus.
	const shownAccount = $derived(accountId);

	$effect(() => {
		const args = [shownAccount, since] as const;
		untrack(() => void load(...args));
	});

	function query(cursor?: string) {
		return {
			...(since ? { since } : {}),
			...(cursor ? { cursor } : {})
		};
	}

	/** Loads the first page again, keeping what shows while it runs. */
	export async function reload() {
		await load(accountId, since, true);
	}

	async function load(id: number, _since: string | null, quiet = false) {
		const s = ++seq;
		if (!quiet) {
			rows = null;
			failure = null;
		}
		editing = null;
		linking = null;
		try {
			const page = await call(
				api.GET('/accounts/{accountId}/transactions', {
					params: { path: { accountId: id }, query: query() }
				})
			);
			if (s !== seq) return;
			rows = page.transactions;
			next = page.nextCursor;
		} catch (e) {
			if (s === seq && !quiet) failure = e;
		}
	}

	async function loadMore() {
		if (more || !next) return;
		const s = seq;
		more = true;
		moreError = '';
		try {
			const page = await call(
				api.GET('/accounts/{accountId}/transactions', {
					params: { path: { accountId }, query: query(next) }
				})
			);
			if (s !== seq) return;
			rows = [...(rows ?? []), ...page.transactions];
			next = page.nextCursor;
		} catch (e) {
			moreError = problemText(e, 'More transactions could not be loaded. Try again.');
		} finally {
			more = false;
		}
	}

	async function save(t: Transaction, input: EntryInput): Promise<string | void> {
		try {
			await call(
				api.PATCH('/entries/{transactionId}', {
					params: { path: { transactionId: t.id } },
					body: input
				})
			);
		} catch (e) {
			return problemText(e, 'The transaction could not be saved. Try again.');
		}
		editing = null;
		await reload();
		onchanged();
	}

	function askRemove(t: Transaction, from: HTMLElement) {
		removing = t;
		void confirm?.show(from);
	}

	// A row's actions, in its "..." menu: the buttons a row had before the
	// table, under the same conditions.
	function actions(t: Transaction) {
		const controls = rowControls(t, editable);
		const interest = interestAction(t, savings != null, editable);
		const items: {
			label: string;
			onclick: (from: HTMLElement) => void;
			disabled?: boolean;
			needsConnection?: boolean;
		}[] = [
			{
				label: open === t.id ? 'Hide comments' : 'Comments',
				onclick: () => (open = open === t.id ? null : t.id)
			}
		];
		if (canLink(t, editable))
			items.push({ label: 'Link', needsConnection: true, onclick: () => (linking = t.id) });
		if (editable && t.source === 'expected')
			items.push({
				label: 'Mark handled',
				needsConnection: true,
				disabled: handling !== null,
				onclick: () => void markHandled(t)
			});
		if (interest)
			items.push({
				label: interest === 'mark' ? 'Mark as interest' : 'Not interest',
				needsConnection: true,
				disabled: marking !== null,
				onclick: () => void markInterest(t, interest === 'mark')
			});
		if (controls.edit) items.push({ label: 'Edit', onclick: () => (editing = t.id) });
		if (controls.remove)
			items.push({ label: 'Delete', needsConnection: true, onclick: (from) => askRemove(t, from) });
		return items;
	}

	// The full-width row under a row holds what opens from it, and its link
	// lines and match.
	function hasBelow(t: Transaction): boolean {
		return (
			editing === t.id ||
			linking === t.id ||
			open === t.id ||
			rowError?.id === t.id ||
			t.match != null ||
			t.links.length > 0
		);
	}

	async function remove(): Promise<string | void> {
		const t = removing;
		if (!t) return;
		try {
			await call(
				api.DELETE('/entries/{transactionId}', { params: { path: { transactionId: t.id } } })
			);
		} catch (e) {
			return problemText(e, 'The transaction could not be removed. Try again.');
		}
		await reload();
		onchanged();
	}

	// Undo removes an automatic link, Unlink a hand-made one: the same request.
	async function unlink(t: Transaction, automatic: boolean) {
		if (undoing !== null) return;
		undoing = t.id;
		rowError = null;
		try {
			await call(
				api.DELETE('/transactions/{transactionId}/links', {
					params: { path: { transactionId: t.id } }
				})
			);
			await reload();
			onchanged();
		} catch (e) {
			const fallback = automatic
				? 'The link could not be undone. Try again.'
				: 'The link could not be removed. Try again.';
			rowError = { id: t.id, text: problemText(e, fallback) };
		} finally {
			undoing = null;
		}
	}

	// Mark handled closes an expected row that will not be matched: a one-off
	// one leaves the list, a repeating one moves to its next date.
	let handling = $state<number | null>(null);

	async function markHandled(t: Transaction) {
		if (handling !== null) return;
		handling = t.id;
		rowError = null;
		try {
			await call(
				api.POST('/transactions/{transactionId}/handled', {
					params: { path: { transactionId: t.id } }
				})
			);
			await reload();
			onchanged();
		} catch (e) {
			rowError = { id: t.id, text: problemText(e, 'It could not be marked handled. Try again.') };
		} finally {
			handling = null;
		}
	}

	// Mark as interest marks a row as interest. Not interest keeps a row out:
	// on a manual account it clears the mark, the only way a row counts
	// there; on a synced account it marks the row as not interest, which
	// also overrides the interest pick.
	let marking = $state<number | null>(null);

	async function markInterest(t: Transaction, interest: boolean) {
		if (marking !== null) return;
		marking = t.id;
		rowError = null;
		const path = { params: { path: { transactionId: t.id } } };
		try {
			if (!interest && savings?.manual) {
				await call(api.DELETE('/transactions/{transactionId}/interest', path));
			} else {
				await call(
					api.PUT('/transactions/{transactionId}/interest', { ...path, body: { interest } })
				);
			}
			await reload();
			onchanged();
			if (interest) onmarked?.(t);
		} catch (e) {
			rowError = {
				id: t.id,
				text: problemText(e, 'The interest mark could not be saved. Try again.')
			};
		} finally {
			marking = null;
		}
	}

	// A match changed or was undone: its row and the balance load again.
	async function matchChanged() {
		await reload();
		onchanged();
	}

	async function linked() {
		linking = null;
		await reload();
		onchanged();
	}
</script>

{#if since}
	<p class="since">
		Since {formatDate(since)}.
		<a href={resolve('/(app)/accounts/[id]', { id: String(accountId) })}>Show all</a>
	</p>
{/if}

{#if failure}
	<LoadFailed
		text="The transactions could not be loaded."
		error={failure}
		onretry={() => load(accountId, since)}
	/>
{:else if !rows}
	<div class="stack" role="status" aria-label="Loading">
		{#each [1, 2, 3, 4] as n (n)}<Skeleton class="line" />{/each}
	</div>
{:else if rows.length === 0}
	<p class="muted">{since ? 'No transactions since then.' : 'No transactions yet.'}</p>
{:else}
	<table class="data">
		<thead>
			<tr>
				<th scope="col">Date</th>
				<th scope="col">Description</th>
				<th scope="col" class="amt">Amount</th>
				<th scope="col" class="act"><span class="visually-hidden">Actions</span></th>
			</tr>
		</thead>
		<tbody>
			{#each rows as t (t.id)}
				{@const tag = rowTag(t)}
				{@const note = rowNote(t)}
				<tr>
					<td class="date">{formatDate(t.postedOn)}</td>
					<td class="desc">
						{t.description}{#if note}<span class="note">{note}</span>{/if}{#if tag}<span
								class="tag"
							>
								{tag}
							</span>{/if}
					</td>
					<td class="amt">{formatCents(t.amountCents)}</td>
					<td class="act">
						<RowMenu
							label={`Actions for ${t.description}, ${formatDate(t.postedOn)}`}
							items={actions(t)}
						/>
					</td>
				</tr>
				{#if hasBelow(t)}
					<tr class="below">
						<td colspan="4">
							{#if editing === t.id}
								<EntryForm
									initial={entryFormOf(t)}
									submitLabel="Save"
									busyLabel="Saving"
									onsubmit={(input) => save(t, input)}
									oncancel={() => (editing = null)}
								/>
							{/if}
							{#if t.match}
								<MatchRow
									transactionId={t.id}
									name={t.description}
									match={t.match}
									place="account"
									{editable}
									onchanged={matchChanged}
								/>
							{/if}
							{#each t.match ? t.links.filter((l) => l.kind !== 'expected') : t.links as l, i (i)}
								<p class="link">
									{linkText(l)}
									{#if l.automatic}<span class="tag">Automatic</span>{/if}
									{#if canUndo(l, t.links, editable) || canUnlink(l, t.links, editable)}
										<Button
											variant="secondary"
											needsConnection
											disabled={undoing === t.id}
											onclick={() => unlink(t, l.automatic)}
										>
											{#if undoing === t.id}
												{l.automatic ? 'Undoing' : 'Unlinking'}
											{:else}
												{@render named(l.automatic ? 'Undo' : 'Unlink', t.description)}
											{/if}
										</Button>
									{/if}
								</p>
							{/each}
							{#if rowError?.id === t.id}<p class="error" role="alert">{rowError.text}</p>{/if}
							{#if linking === t.id}
								<LinkPicker
									transaction={t}
									{ownerId}
									onlinked={linked}
									oncancel={() => (linking = null)}
								/>
							{/if}
							{#if open === t.id}
								<TransactionComments transactionId={t.id} />
							{/if}
						</td>
					</tr>
				{/if}
			{/each}
		</tbody>
	</table>
	{#if next}
		<div class="more">
			<Button variant="secondary" disabled={more} onclick={loadMore}>
				{more ? 'Loading' : 'Show more'}
			</Button>
			{#if moreError}<p class="error" role="alert">{moreError}</p>{/if}
		</div>
	{/if}
{/if}

<!-- A row button's label, named for its row for screen readers. -->
{#snippet named(text: string, row: string)}
	<span aria-hidden="true">{text}</span>
	<span class="visually-hidden">{text} {row}</span>
{/snippet}

<ConfirmDialog
	bind:this={confirm}
	title="Delete this transaction?"
	confirmLabel="Delete"
	busyLabel="Deleting"
	onconfirm={remove}
	onclose={() => (removing = null)}
>
	{#snippet body()}
		{#if removing}
			<p>
				{removing.description}, {formatCents(removing.amountCents)} on {formatDate(
					removing.postedOn
				)}, leaves the account and its history keeps a record.
			</p>
		{/if}
	{/snippet}
</ConfirmDialog>

<style>
	p {
		margin: 0;
	}
	.since {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
	}
	.muted {
		color: var(--muted);
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.line) {
		height: var(--space-5);
	}
	/* What opens under a row sits in its own full-width row, without the
	   row's hover shade, and the row above keeps its divider off. */
	tbody tr:has(+ tr.below) > td {
		border-bottom: none;
	}
	tr.below > td {
		padding-top: 0;
	}
	tr.below > td > :global(* + *) {
		margin-top: var(--space-2);
	}
	tbody tr.below:hover > td {
		background: none;
	}
	.link {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2);
		font-size: var(--text-sm);
	}
	.tag {
		margin-left: var(--space-2);
		padding: 0 var(--space-2);
		border: 1px solid var(--attention);
		border-radius: var(--radius);
		color: var(--attention);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.link .tag {
		margin-left: 0;
	}
	.more {
		display: flex;
		flex-direction: column;
		align-items: flex-start;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
