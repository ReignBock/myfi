<script lang="ts">
	import ButtonLink from './ButtonLink.svelte';
	import { goto } from '$app/navigation';
	import { tick, untrack } from 'svelte';
	import { SvelteSet } from 'svelte/reactivity';
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		entryFormOf,
		interestAction,
		kindTag,
		linkTags,
		linkTarget,
		needsAction,
		removableLink,
		rowControls,
		rowNote,
		rowTag,
		promoAction,
		shownDescription,
		paidAnotherWayHelp,
		emptyListText,
		listItems,
		paidToNote,
		listStart,
		undoLinkHelp,
		type HelpPart
	} from '#lib/account.ts';
	import { billToSplit, canLink, canMakeBill, canSplit } from '#lib/links.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { formatMoney } from '#lib/overview.ts';
	import { popupOpen } from '#lib/popup.ts';
	import Button from './Button.svelte';
	import LevelIcon from './LevelIcon.svelte';
	import TagTip from './TagTip.svelte';
	import TipButton from './TipButton.svelte';
	import Popup from './Popup.svelte';
	import ChargePromotionForm from './ChargePromotionForm.svelte';
	import HelpTip from './HelpTip.svelte';
	import { online } from '#lib/offline.ts';
	import { loadMe, type Me } from '#lib/session.ts';
	import { splitLoss } from '#lib/splitEntry.ts';
	import {
		financeDayPeriod,
		loadView,
		maxCount,
		monthPeriod,
		saveView,
		type ViewBy
	} from '#lib/transactionView.ts';
	import BillEditor from './BillEditor.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import EntryForm from './EntryForm.svelte';
	import LinkPicker from './LinkPicker.svelte';
	import LoadFailed from './LoadFailed.svelte';
	import MatchRow from './MatchRow.svelte';
	import Skeleton from './Skeleton.svelte';
	import SplitEntryForm, { readEntry, type OpenEntry } from './SplitEntryForm.svelte';
	import SuggestionQuestion from './SuggestionQuestion.svelte';
	import TransactionSplitForm from './TransactionSplitForm.svelte';
	import TransactionViewPicker from './TransactionViewPicker.svelte';
	import TransactionComments from './TransactionComments.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { targetText } from '#lib/suggestions.ts';

	type Transaction = components['schemas']['Transaction'];
	type LinkSummary = components['schemas']['LinkSummary'];
	type Suggestion = components['schemas']['Suggestion'];
	type EntryInput = components['schemas']['EntryInput'];
	type PaymentLink = components['schemas']['PaymentLink'];

	// An account's transactions, newest first: synced, pending, manually added
	// and expected. TransactionViewPicker chooses which: so many a page, a
	// month, or a finance day. With since, only those posted on or after it,
	// and a link to show all in place of the picker. Synced rows have no edit or delete
	// control; with edit rights, manually added and expected rows can be changed
	// and removed, an expected row marked paid another way, a posted row with no link
	// linked, an automatic link undone and another unlinked. Anyone who can see
	// the account can comment. A match to an expected transaction shows in
	// MatchRow. An unpaid due date of a bill paid from the account is a row that
	// opens its bill, where it changes. On a savings account, edit rights mark posted money in as
	// interest or not. onchanged runs after each change, so the page
	// can reload the balance.
	//
	// Each row is one line: the date, its name (a matched charge goes by its
	// expected transaction's name), its tag, a yellow triangle when something
	// waits on the person (needsAction), the amount, and an arrow that opens it.
	// Open, a row shows what waits first (its suggestions to accept or
	// reject, the match's Got it), then all it holds (Actual description,
	// its note, links), its comments, and its actions as buttons.
	let {
		accountId,
		ownerId,
		currency,
		since,
		title = false,
		editable,
		savings = null,
		suggestions = [],
		today = '',
		manual = true,
		start = {},
		promotable = false,
		groups = [],
		promotions = [],
		payments = [],
		openId = null,
		onchanged,
		onmarked
	}: {
		accountId: number;
		ownerId: number;
		/** What the account is in. Only US dollars go to a group. */
		currency: string;
		since: string | null;
		/** Shows the Transactions heading beside the picker, on a screen without a tab for it. */
		title?: boolean;
		editable: boolean;
		/** On a savings account: whether it is manual. */
		savings?: { manual: boolean } | null;
		/** This account's suggestions, answered in their rows. */
		suggestions?: Suggestion[];
		/** Today's date; an expected row after it asks before Paid another way. */
		today?: string;
		/** Whether the account is manual; an empty synced list says the bank sent none. */
		manual?: boolean;
		/** Where the list starts, its last row: see listStart. */
		start?: {
			startingBalanceCents?: number;
			startingOn?: string;
			earlierBalanceCents?: number;
			earlierOn?: string;
		};
		/** On a card with edit rights: charges offer the gift button that makes a promotion. */
		promotable?: boolean;
		/** The groups the person shares with the owner; with one, money out offers the split button. */
		groups?: { id: number; name: string }[];
		/** The card's promotions; a charge one was made from shows a Promotion tag. */
		promotions?: { transactionId?: number }[];
		/** Payments linked to the account; on a manual account they show among its rows. */
		payments?: PaymentLink[];
		/** A transaction to open and scroll to, once its row is read. */
		openId?: number | null;
		onchanged: () => void;
		/** Runs after a row is marked as interest. */
		onmarked?: (t: Transaction) => void;
	} = $props();

	let rows = $state<Transaction[] | null>(null);
	let next = $state<string | undefined>(undefined);
	let failure = $state<unknown>(null);
	let more = $state(false);
	let moreError = $state('');
	const uid = $props.id();
	// The list's last row: where the balance starts.
	// How the list is chosen, kept on this device, and the month or finance
	// day picked, null for the current one.
	const saved = loadView();
	let by = $state<ViewBy>(saved.by);
	let count = $state(saved.count);
	let picked = $state<string | null>(null);
	// Today and the person's finance days. Count does not wait for them. When
	// they cannot be read, today is the device's and Finance Day is left out.
	let known = $state<{ today: string; days: number[] } | null>(null);
	$effect(() => {
		void Promise.all([
			loadMe()
				.then((me) => me.today)
				.catch(() => {
					const d = new Date();
					return dateText(d.getFullYear(), d.getMonth() + 1, d.getDate());
				}),
			call(api.GET('/me/finance-days'))
				.then((d) => d.days)
				.catch(() => [])
		]).then(([today, days]) => (known = { today, days }));
	});
	const options = $derived<ViewBy[]>(
		known?.days.length ? ['count', 'month', 'financeDay'] : ['count', 'month']
	);
	// Finance Day without finance days lists by Count.
	const shownBy = $derived<ViewBy>(
		by === 'financeDay' && known && known.days.length === 0 ? 'count' : by
	);
	const period = $derived(
		!known || shownBy === 'count'
			? null
			: shownBy === 'month'
				? monthPeriod(picked, known.today)
				: financeDayPeriod(picked, known.today, known.days)
	);
	const from = $derived(since ?? period?.since ?? null);
	const until = $derived(since ? null : (period?.until ?? null));
	const pageSize = $derived(since || shownBy !== 'count' ? maxCount : count);
	const waiting = $derived(!since && shownBy !== 'count' && !period);

	function dateText(y: number, m: number, d: number): string {
		return `${y}-${String(m).padStart(2, '0')}-${String(d).padStart(2, '0')}`;
	}

	function changeBy(v: ViewBy) {
		by = v;
		picked = null;
		saveView({ by, count });
	}

	function changeCount(n: number) {
		count = n;
		by = 'count';
		saveView({ by, count });
	}

	const first = $derived(listStart(start, from, !!next, until));
	// The rows with the linked payments that are in the balance among them.
	const items = $derived(listItems(rows ?? [], payments, !!next, from, until));
	const promoted = $derived(
		new Set(promotions.flatMap((p) => (p.transactionId != null ? [p.transactionId] : [])))
	);
	let promoPopup = $state<Popup>();
	let promoCharge = $state.raw<{ t: Transaction } | null>(null);

	async function openPromotion(e: MouseEvent, t: Transaction) {
		promoCharge = { t };
		await tick();
		promoPopup?.open(e.currentTarget as HTMLElement);
	}
	let splitPopup = $state<Popup>();
	// What the split popup holds: a transaction to split, or the split of one.
	let splitting = $state.raw<{ t: Transaction; entry: OpenEntry | null } | null>(null);
	const splitTitle = $derived(splitting?.entry?.detail.entry.name ?? 'Split this transaction');

	async function openSplit(from: HTMLElement, t: Transaction, entry: OpenEntry | null = null) {
		splitting = { t, entry };
		await tick();
		splitPopup?.open(from);
	}

	/** The split of the transaction alone that a link is, or null for any other link. */
	function splitOf(l: LinkSummary): { groupId: number; entryId: number } | null {
		if (l.kind !== 'split' || l.groupId == null || l.entryId == null) return null;
		return { groupId: l.groupId, entryId: l.entryId };
	}

	const late = lateAnswers();

	/** Whether a row is listed and open, so that it shows what fails. */
	const rowOpen = (t: Transaction) =>
		expanded.has(t.id) && !!rows && rows.some((r) => r.id === t.id);

	/** Says in its row what failed, or in the page's notice when the row does not show it. */
	function rowFailed(t: Transaction, e: unknown, fallback: string) {
		if (!late.lost(e, fallback, t.description, rowOpen(t)))
			rowError = { id: t.id, text: problemText(e, fallback) };
	}

	// A popup opens once its content is read, unless the person opened another one
	// meanwhile. preparing holds the row it is for.
	let preparing = $state<number | null>(null);

	async function prepare<T>(
		t: Transaction,
		fallback: string,
		read: () => Promise<T>,
		open: (got: T) => Promise<void>
	) {
		if (preparing !== null) return;
		preparing = t.id;
		rowError = null;
		try {
			const got = await read();
			if (late.shown() && !popupOpen()) await open(got);
		} catch (e) {
			rowFailed(t, e, fallback);
		} finally {
			preparing = null;
		}
	}

	function editSplit(t: Transaction, at: { groupId: number; entryId: number }, from: HTMLElement) {
		return prepare(
			t,
			'The split could not be loaded. Try again.',
			() => readEntry(at.groupId, at.entryId),
			(entry) => openSplit(from, t, entry)
		);
	}

	// Make a bill: the form for a bill whose first payment is the transaction.
	let billPopup = $state<Popup>();
	let billing = $state.raw<{
		t: Transaction;
		me: Me;
		accounts: components['schemas']['Account'][];
	} | null>(null);

	function makeBill(t: Transaction, from: HTMLElement) {
		return prepare(
			t,
			'The form could not be loaded. Try again.',
			() => Promise.all([loadMe(), call(api.GET('/accounts'))]),
			async ([me, accounts]) => {
				billing = { t, me, accounts };
				await tick();
				billPopup?.open(from);
			}
		);
	}
	let editing = $state<number | null>(null);
	let linking = $state<number | null>(null);
	const expanded = new SvelteSet<number>();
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
		const id = shownAccount;
		void [from, until, pageSize];
		if (waiting) return;
		untrack(() => void load(id));
	});

	// Opens the row the address names, reading further back until it shows. It
	// can be on any date, so a month or finance day gives way to Count here,
	// without changing the choice kept on the device.
	let opened: number | null = null;
	$effect(() => {
		const id = openId;
		if (id === null || id === opened) return;
		if (by !== 'count') {
			by = 'count';
			return;
		}
		if (!rows || more || moreError) return;
		if (!rows.some((t) => t.id === id)) {
			if (next) untrack(() => void loadMore(maxCount));
			return;
		}
		opened = id;
		untrack(() => expanded.add(id));
		void tick().then(() =>
			document
				.getElementById(`tx-${id}`)
				?.previousElementSibling?.scrollIntoView({ block: 'center' })
		);
	});

	function readPage(id: number, limit: number, cursor?: string) {
		return call(
			api.GET('/accounts/{accountId}/transactions', {
				params: {
					path: { accountId: id },
					query: {
						limit,
						...(from ? { since: from } : {}),
						...(until ? { until } : {}),
						...(cursor ? { cursor } : {})
					}
				}
			})
		);
	}

	/** Loads the rows again, as many as show, keeping them while it runs. */
	export async function reload() {
		if (!waiting) await load(accountId, true);
	}

	async function load(id: number, quiet = false) {
		const s = ++seq;
		const want = quiet ? Math.max(rows?.length ?? 0, pageSize) : pageSize;
		if (!quiet) {
			rows = null;
			next = undefined;
			failure = null;
			editing = null;
			linking = null;
		}
		moreError = '';
		try {
			const got: Transaction[] = [];
			let cursor: string | undefined;
			do {
				const page = await readPage(id, Math.min(maxCount, want - got.length), cursor);
				if (s !== seq) return;
				got.push(...page.transactions);
				cursor = page.nextCursor;
			} while (cursor && got.length < want);
			rows = got;
			next = cursor;
		} catch (e) {
			if (s === seq && !quiet) failure = e;
		}
	}

	async function loadMore(limit = pageSize) {
		if (more || !next) return;
		const s = seq;
		more = true;
		moreError = '';
		try {
			const page = await readPage(accountId, limit, next);
			if (s !== seq) return;
			rows = [...(rows ?? []), ...page.transactions];
			next = page.nextCursor;
		} catch (e) {
			if (s === seq)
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
		if (editing === t.id) editing = null;
		await changed();
	}

	/** After a change: the rows and what the page shows load again. */
	async function changed() {
		if (!late.shown()) return;
		await reload();
		onchanged();
	}

	/** After a link: its form closes, also in a row that closed meanwhile. */
	async function linked(id: number) {
		await changed();
		if (linking === id) linking = null;
	}

	function askRemove(t: Transaction, from: HTMLElement) {
		removing = t;
		void confirm?.show(from);
	}

	// An open row's action buttons, each under its own conditions.
	function actions(t: Transaction) {
		const controls = rowControls(t, editable);
		const interest = interestAction(t, savings != null, editable);
		const items: {
			label: string;
			onclick: (from: HTMLElement) => void;
			disabled?: boolean;
			needsConnection?: boolean;
			help?: HelpPart[];
		}[] = [];
		if (canLink(t, editable))
			items.push({ label: 'Link', needsConnection: true, onclick: () => (linking = t.id) });
		if (canMakeBill(t, editable))
			items.push({
				label: 'Make a bill',
				needsConnection: true,
				disabled: preparing !== null,
				onclick: (from) => void makeBill(t, from)
			});
		const split = t.links.map(splitOf).find((s) => s != null);
		if (split)
			items.push({
				label: 'Edit split',
				needsConnection: true,
				disabled: preparing !== null,
				onclick: (from) => void editSplit(t, split, from)
			});
		const bill = billToSplit(t.links);
		if (bill != null)
			items.push({
				label: 'Split this bill',
				onclick: () => void goto(resolve(`/(app)/bills/[id]?open=split`, { id: String(bill) }))
			});
		if (editable && t.source === 'expected')
			items.push({
				label: 'Paid another way',
				needsConnection: true,
				disabled: handling !== null,
				help: paidAnotherWayHelp('expected'),
				onclick: (from) => askPaidAnotherWay(t, from)
			});
		if (interest)
			items.push({
				label: interest === 'mark' ? 'Mark as interest' : 'Not interest',
				needsConnection: true,
				disabled: marking !== null,
				onclick: () => void markInterest(t, interest === 'mark')
			});
		// Undo link and Unlink sit on the Linked to line they remove.
		if (controls.edit) items.push({ label: 'Edit', onclick: () => (editing = t.id) });
		if (controls.remove)
			items.push({ label: 'Delete', needsConnection: true, onclick: (from) => askRemove(t, from) });
		return items;
	}

	/** A tag's colour class, by its word: Expected keeps the base colour. */
	function tagTone(word: string): string {
		return word.toLowerCase();
	}

	/** A row's link lines: a match shows in MatchRow, not as a link line. */
	function linkLines(t: Transaction) {
		const matched = t.match?.bill ? 'bill' : t.match?.pay ? 'pay' : 'expected';
		return t.match ? t.links.filter((l) => l.kind !== matched) : t.links;
	}

	/** A row's key: a bill's due date has no ID of its own. */
	function rowKey(t: Transaction, i: number): number | string {
		if (!t.billDue) return t.id;
		return t.billId != null ? `bill-${t.billId}-${t.scheduledOn}` : `bill-row-${i}`;
	}

	function toggle(t: Transaction) {
		if (expanded.has(t.id)) expanded.delete(t.id);
		else expanded.add(t.id);
	}

	function billHref(billId: number, scheduledOn?: string): string {
		const bill = resolve('/(app)/bills/[id]', { id: String(billId) });
		return scheduledOn ? `${bill}?due=${scheduledOn}` : bill;
	}

	/** The bill that a match pays, for someone who can open it. */
	function matchedBill(t: Transaction): string | undefined {
		const l = t.links.find((x) => x.kind === 'bill' && x.billId != null);
		return l && billHref(l.billId!, l.scheduledOn);
	}

	// A click anywhere on a row opens or closes it, except on a control in it. The
	// row of a bill's due date opens the bill, for someone who can open it.
	function rowClick(e: MouseEvent, t: Transaction) {
		if ((e.target as Element).closest('button, a, input, select, textarea')) return;
		if (window.getSelection()?.toString()) return;
		// eslint-disable-next-line svelte/no-navigation-without-resolve -- billHref resolves it
		if (t.billId != null) void goto(billHref(t.billId, t.scheduledOn));
		else if (!t.billDue) toggle(t);
	}

	const suggestedFor = (t: Transaction) => suggestions.filter((x) => x.transactionId === t.id);

	// Accept or Reject a suggestion in its row, as on the Suggestions screen.
	let answering = $state<number | null>(null);

	async function answer(t: Transaction, x: Suggestion, accept: boolean) {
		if (answering !== null) return;
		answering = x.id;
		rowError = null;
		const path = { params: { path: { suggestionId: x.id } } };
		try {
			await call(
				accept
					? api.POST('/suggestions/{suggestionId}/accept', path)
					: api.POST('/suggestions/{suggestionId}/reject', path)
			);
			await changed();
		} catch (e) {
			const word = accept ? 'accepted' : 'rejected';
			rowFailed(t, e, `The suggestion could not be ${word}. Try again.`);
		} finally {
			answering = null;
		}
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
		await changed();
	}

	// Unlinking a transaction that was split on its own deletes that split. When
	// the split holds something a person typed, it asks first and says what goes.
	let losing = $state<{ t: Transaction; what: string } | null>(null);
	let loseConfirm = $state<ConfirmDialog>();

	/** What goes with the split a bill link belongs to, or null for nothing typed. */
	async function lossOf(t: Transaction, l: LinkSummary): Promise<string | null> {
		const at = splitOf(l);
		if (!at) return null;
		const {
			detail: { entry },
			types
		} = await readEntry(at.groupId, at.entryId);
		return splitLoss(
			entry,
			t.description,
			types.find((x) => x.id === entry.billTypeId)
		);
	}

	async function askUnlink(t: Transaction, l: LinkSummary, from: HTMLElement) {
		if (undoing !== null) return;
		undoing = t.id;
		rowError = null;
		try {
			const what = await lossOf(t, l);
			if (!late.shown() || (what && popupOpen())) return;
			if (what) {
				losing = { t, what };
				await loseConfirm?.show(from);
				return;
			}
		} catch (e) {
			rowFailed(t, e, 'The link could not be removed. Try again.');
			return;
		} finally {
			undoing = null;
		}
		await unlink(t, l.automatic);
	}

	async function unlinkLosing(): Promise<string | void> {
		if (!losing) return;
		await unlink(losing.t, false);
	}

	// Undo link removes a match or an automatic link, Unlink a hand-made one:
	// the same request, from the row's menu.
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
			await changed();
		} catch (e) {
			const fallback = automatic
				? 'The link could not be undone. Try again.'
				: 'The link could not be removed. Try again.';
			rowFailed(t, e, fallback);
		} finally {
			undoing = null;
		}
	}

	// Paid another way closes an expected row that will not be matched: a
	// one-off one leaves the list, a repeating one moves to its next date. A
	// row still to come asks first, since nothing undoes it.
	let handling = $state<number | null>(null);
	let paying = $state<Transaction | null>(null);
	let payConfirm = $state<ConfirmDialog>();

	function askPaidAnotherWay(t: Transaction, from: HTMLElement) {
		if (today && t.postedOn <= today) {
			void paidAnotherWay(t).then((text) => {
				if (text && !late.said(text, t.description, rowOpen(t))) rowError = { id: t.id, text };
			});
			return;
		}
		paying = t;
		void payConfirm?.show(from);
	}

	async function paidAnotherWay(t: Transaction): Promise<string | void> {
		if (handling !== null) return;
		handling = t.id;
		rowError = null;
		try {
			await call(
				api.POST('/transactions/{transactionId}/handled', {
					params: { path: { transactionId: t.id } }
				})
			);
			await changed();
		} catch (e) {
			return problemText(e, 'It could not be saved. Try again.');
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
			await changed();
			if (interest && late.shown()) onmarked?.(t);
		} catch (e) {
			rowFailed(t, e, 'The interest mark could not be saved. Try again.');
		} finally {
			marking = null;
		}
	}
</script>

<div class="top">
	{#if title}<h2 id="transactions-title">Transactions</h2>{/if}
	{#if !since}
		<TransactionViewPicker
			by={shownBy}
			{options}
			{count}
			{period}
			onby={changeBy}
			oncount={changeCount}
			onperiod={(key) => (picked = key)}
		/>
	{/if}
</div>

{#if since}
	<p class="since">
		<span>Since {formatDate(since)}</span>
		<ButtonLink
			variant="secondary"
			href={resolve('/(app)/accounts/[id]', { id: String(accountId) })}
		>
			Show all
		</ButtonLink>
	</p>
{/if}

{#if failure}
	<LoadFailed
		text="The transactions could not be loaded."
		error={failure}
		onretry={() => load(accountId)}
	/>
{:else if !rows}
	<div class="stack" role="status" aria-label="Loading">
		{#each [1, 2, 3, 4] as n (n)}<Skeleton class="line" />{/each}
	</div>
{:else if items.length === 0 && !first}
	<p class="muted">{emptyListText(manual, from, until)}</p>
{:else}
	<table class="data transactions">
		<thead>
			<tr>
				<th scope="col">Date</th>
				<th scope="col">Description</th>
				<th scope="col" class="amt">Amount</th>
				<th scope="col" class="act"><span class="visually-hidden">Details</span></th>
			</tr>
		</thead>
		<tbody>
			{#each items as item, idx ('t' in item ? rowKey(item.t, idx) : `p${idx}`)}
				{#if 'p' in item}
					{const p = $derived(item.p)}
					<!-- A payment linked from another account: read only, as it lives there. -->
					<tr class="line linked">
						<td class="date">{formatDate(p.postedOn)}</td>
						<td class="desc">
							<span class="name">
								{p.description}<TagTip tag={kindTag('payment')} link="payment">
									<span class="tag {tagTone(kindTag('payment'))}">{kindTag('payment')}</span>
								</TagTip>{#if p.automatic}<TagTip tag="Automatic">
										<span class="tag automatic">Automatic</span>
									</TagTip>{/if}
							</span><span class="note">From {p.accountName}</span>
						</td>
						<td class="amt">
							<span class="amount">
								<span class="sum">{formatMoney(p.amountCents, currency)}</span>
							</span>
						</td>
						<td class="act"></td>
					</tr>
				{:else}
					{const t = $derived(item.t)}
					{const tag = $derived(rowTag(t))}
					{const linkedAs = $derived(linkTags(t))}
					{const paidTo = $derived(paidToNote(t))}
					{const note = $derived(rowNote(t))}
					{const name = $derived(shownDescription(t))}
					{const waiting = $derived(suggestedFor(t))}
					{const isOpen = $derived(expanded.has(t.id))}
					{const buttons = $derived(isOpen ? actions(t) : [])}
					{const promo = $derived(promoAction(t, promotable, promoted))}
					<!-- An expected row is dimmed: it has not happened yet. Its tag sits
					before the amount; other tags follow the name. -->
					<tr
						class={[
							'line',
							{ open: isOpen, expected: tag === 'Expected', closed: t.billDue && t.billId == null }
						]}
						onclick={(e) => rowClick(e, t)}
					>
						<td class="date">{formatDate(t.postedOn)}</td>
						<td class="desc">
							<span class="name">
								<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- billHref resolves it -->
								{#if t.billId != null}<a href={billHref(t.billId, t.scheduledOn)}>
										{name}
									</a>{:else}{name}{/if}{#if tag && tag !== 'Expected'}<TagTip {tag}>
										<span class="tag {tagTone(tag)}">{tag}</span>
									</TagTip>{/if}<!-- What the transaction is linked as, in quiet tags. -->{#each linkedAs.kinds as k (k)}<TagTip
										tag={kindTag(k)}
										link={k}
									>
										<span class="tag {tagTone(kindTag(k))}">{kindTag(k)}</span>
									</TagTip>{/each}{#if linkedAs.automatic}<TagTip tag="Automatic">
										<span class="tag automatic">Automatic</span>
									</TagTip>{/if}{#if promo === 'promotion'}<TagTip tag="Promotion">
										<span class="tag {tagTone('Promotion')}">Promotion</span>
									</TagTip>{/if}
							</span>{#if paidTo}<span class="note">
									{paidTo}
								</span>{/if}<!--
							A bill's due date opens its bill: how it repeats sits on its line.
							-->{#if t.billDue && note}<span
									class="note"
								>
									{note}
								</span>{/if}
						</td>
						<td class="amt">
							<span class="amount">
								{#if tag === 'Expected'}<TagTip {tag}>
										<span class="tag {tagTone(tag)}">{tag}</span>
									</TagTip>{/if}{#if needsAction(t, waiting.length > 0, editable)}<LevelIcon
										level="warning"
										label="Needs your answer"
									/>{/if}<span class="sum">{formatMoney(t.amountCents, currency)}</span>
							</span>
						</td>
						<td class="act">
							<div class="quick">
								{#if promo === 'mark'}<TipButton
										label="Mark transaction as a promotional purchase"
										onclick={(e) => openPromotion(e, t)}
									>
										<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
											<g
												fill="none"
												stroke="currentColor"
												stroke-width="1.5"
												stroke-linejoin="round"
											>
												<rect x="2.5" y="7.5" width="11" height="6.5" />
												<rect x="1.75" y="5" width="12.5" height="2.5" />
												<path d="M8 5v9" />
												<path d="M8 5C6.8 2.6 4.2 2.4 4.4 3.9 4.6 5 7 5 8 5z" />
												<path d="M8 5c1.2-2.4 3.8-2.6 3.6-1.1C11.4 5 9 5 8 5z" />
											</g>
										</svg>
									</TipButton>{/if}{#if canSplit(t, editable, groups.length, currency)}<TipButton
										label="Split this transaction"
										onclick={(e) => openSplit(e.currentTarget as HTMLElement, t)}
									>
										<!-- One line that parts in two, as on the Splits tab. -->
										<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
											<path
												d="M8 14V9M8 9L3.5 4.5M8 9l4.5-4.5M3 7.5V4h3.5M13 7.5V4H9.5"
												fill="none"
												stroke="currentColor"
												stroke-width="1.5"
												stroke-linecap="round"
												stroke-linejoin="round"
											/>
										</svg>
									</TipButton>{/if}{#if !t.billDue}<button
										type="button"
										class="open-button"
										aria-expanded={isOpen}
										aria-controls="tx-{t.id}"
										aria-label={`Details for ${name}, ${formatDate(t.postedOn)}`}
										onclick={() => toggle(t)}
									>
										<svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
											<path d="M4 6l4 4 4-4" fill="none" stroke="currentColor" stroke-width="2" />
										</svg>
									</button>{/if}
							</div>
						</td>
					</tr>
					{#if isOpen}
						<tr class="below" id="tx-{t.id}">
							<td colspan="4">
								{#if editable}
									{#each waiting as x (x.id)}
										<div class="suggestion">
											<p><SuggestionQuestion suggestion={x} /></p>
											<div class="buttons">
												<Button
													variant="secondary"
													needsConnection
													disabled={answering !== null}
													onclick={() => answer(t, x, false)}
												>
													{@render named('Reject', targetText(x))}
												</Button>
												<Button
													needsConnection
													disabled={answering !== null}
													onclick={() => answer(t, x, true)}
												>
													{@render named('Accept', targetText(x))}
												</Button>
											</div>
										</div>
									{/each}
								{/if}
								{#if t.match}
									<MatchRow
										transactionId={t.id}
										name={t.description}
										charge={t.description}
										match={t.match}
										{currency}
										href={matchedBill(t)}
										place="account"
										{editable}
										onchanged={changed}
									/>
								{/if}
								{#if note || linkLines(t).length > 0}
									<dl class="facts">
										{#if note}<div>
												<dt>Status</dt>
												<dd>{note}</dd>
											</div>{/if}
										{#each linkLines(t) as l, i (i)}
											{const target = $derived(linkTarget(l))}
											{const removes = $derived(
												t.match ? undefined : removableLink(t.links, editable)
											)}
											<div>
												<dt>Linked to</dt>
												<dd>
													<!-- eslint-disable-next-line svelte/no-navigation-without-resolve -- billHref resolves it -->
													{#if l.billId != null}<a href={billHref(l.billId, l.scheduledOn)}>
															{target.name}
														</a>{:else}{target.name}{/if}{#if l === removes}{const label = $derived(
															l.automatic ? 'Undo link' : 'Unlink'
														)}{const help = $derived(undoLinkHelp(t, editable))}<span class="undo">
															{#snippet undoButton(tip?: string)}<Button
																	variant="quiet"
																	describedby={tip}
																	needsConnection
																	disabled={undoing !== null}
																	onclick={(e) =>
																		void askUnlink(t, l, e.currentTarget as HTMLElement)}
																>
																	{#if undoing === t.id}{l.automatic
																			? 'Undoing'
																			: 'Unlinking'}{:else}{@render named(
																			label,
																			t.description
																		)}{/if}
																</Button>{/snippet}{#if help}<HelpTip
																	{label}
																	parts={help}
																	control={undoButton}
																/>{:else}{@render undoButton()}{/if}
														</span>{/if}
												</dd>
											</div>
										{/each}
									</dl>
								{/if}
								{#if rowError?.id === t.id}<p class="error" role="alert">{rowError.text}</p>{/if}
								{#if editing === t.id}
									<EntryForm
										initial={entryFormOf(t)}
										{currency}
										submitLabel="Save"
										busyLabel="Saving"
										onsubmit={(input) => save(t, input)}
										oncancel={() => (editing = null)}
									/>
								{/if}
								{#if linking === t.id}
									<LinkPicker
										transaction={t}
										{ownerId}
										{currency}
										otherSides={waiting.filter((x) => x.otherSide)}
										onlinked={() => linked(t.id)}
										oncancel={() => (linking = null)}
									/>
								{/if}
								<!-- An open form has its own buttons; the actions wait for it. -->
								{#if buttons.length > 0 && editing !== t.id && linking !== t.id}
									<div class="actions" role="group" aria-label="Actions">
										{#each buttons as b (b.label)}
											<span class="action">
												{#snippet actionButton(tip?: string)}<Button
														variant="secondary"
														describedby={tip}
														needsConnection={b.needsConnection}
														hint="{uid}-offline-{t.id}"
														disabled={b.disabled}
														onclick={(e) => b.onclick(e.currentTarget as HTMLElement)}
													>
														{b.label}
													</Button>{/snippet}{#if b.help}<HelpTip
														label={b.label}
														parts={b.help}
														control={actionButton}
													/>{:else}{@render actionButton()}{/if}
											</span>
										{/each}
										{#if !$online && buttons.some((b) => b.needsConnection)}
											<p id="{uid}-offline-{t.id}" class="offline-hint">Needs a connection</p>
										{/if}
									</div>
								{/if}
								<section class="comments" aria-label="Comments">
									<p class="label" aria-hidden="true">Comments</p>
									<TransactionComments transactionId={t.id} />
								</section>
							</td>
						</tr>
					{/if}
				{/if}
			{/each}
			<!-- Where the balance starts, so the amounts add up to it. -->
			{#if first}
				<tr class="start">
					<td class="date">{formatDate(first.on)}</td>
					<td class="desc"><span class="name">{first.label}</span></td>
					<td class="amt">
						<span class="amount">
							<span class="sum">{formatMoney(first.cents, currency)}</span>
						</span>
					</td>
					<td class="act"></td>
				</tr>
			{/if}
		</tbody>
	</table>
	{#if next}
		<div class="more">
			<Button variant="secondary" disabled={more} onclick={() => loadMore()}>
				{more ? 'Loading' : 'Show more'}
			</Button>
			{#if moreError}<p class="error" role="alert">{moreError}</p>{/if}
		</div>
	{/if}
{/if}

<!-- A button's label, named for what it acts on for screen readers. -->
{#snippet named(text: string, what: string)}
	<span aria-hidden="true">{text}</span>
	<span class="visually-hidden">{text} {what}</span>
{/snippet}

<ConfirmDialog
	bind:this={confirm}
	title="Delete this transaction?"
	confirmLabel="Delete"
	busyLabel="Deleting"
	about={removing?.description}
	onconfirm={remove}
	onclose={() => (removing = null)}
>
	{#snippet body()}
		{#if removing}
			<p>
				{removing.description}, {formatMoney(removing.amountCents, currency)} on {formatDate(
					removing.postedOn
				)}, leaves the account and its history keeps a record.
			</p>
		{/if}
	{/snippet}
</ConfirmDialog>

<ConfirmDialog
	bind:this={loseConfirm}
	title="Unlink this transaction?"
	confirmLabel="Unlink"
	busyLabel="Unlinking"
	about={losing?.t.description}
	onconfirm={unlinkLosing}
	onclose={() => (losing = null)}
>
	{#snippet body()}
		{#if losing}
			<p>
				{losing.t.description} is split on its own. Its split is deleted, with {losing.what}.
			</p>
		{/if}
	{/snippet}
</ConfirmDialog>

<ConfirmDialog
	bind:this={payConfirm}
	title="Paid another way?"
	confirmLabel="Paid another way"
	busyLabel="Saving"
	about={paying?.description}
	onconfirm={() => (paying ? paidAnotherWay(paying) : Promise.resolve())}
	onclose={() => (paying = null)}
>
	{#snippet body()}
		{#if paying}
			<p>
				{paying.description}, {formatMoney(paying.amountCents, currency)} on {formatDate(
					paying.postedOn
				)}, has not happened yet. {paying.repeat === 'none'
					? 'It leaves the account.'
					: 'It moves to its next date.'} This cannot be undone.
			</p>
		{/if}
	{/snippet}
</ConfirmDialog>

<Popup bind:this={splitPopup} label={splitTitle} onclose={() => (splitting = null)}>
	{#key splitting}{#if splitting}
			<div class="menu-body">
				<h2 class="popup-title">{splitTitle}</h2>
				{#if splitting.entry}
					<SplitEntryForm
						open={splitting.entry}
						onsaved={changed}
						ondone={() => splitPopup?.close()}
						oncancel={() => splitPopup?.close()}
					/>
				{:else}
					<TransactionSplitForm
						transaction={splitting.t}
						{ownerId}
						{groups}
						onsaved={changed}
						ondone={() => splitPopup?.close()}
						oncancel={() => splitPopup?.close()}
					/>
				{/if}
			</div>
		{/if}{/key}
</Popup>

<Popup bind:this={billPopup} label="Make a bill" onclose={() => (billing = null)}>
	{#key billing}{#if billing}
			<div class="menu-body">
				<h2 class="popup-title">Make a bill</h2>
				<BillEditor
					transaction={billing.t}
					me={billing.me}
					accounts={billing.accounts}
					{groups}
					onsaved={changed}
					ondone={() => billPopup?.close()}
					oncancel={() => billPopup?.close()}
				/>
			</div>
		{/if}{/key}
</Popup>

<Popup
	bind:this={promoPopup}
	label="Promotional purchase"
	wide
	onclose={() => (promoCharge = null)}
>
	{#key promoCharge}{#if promoCharge}
			<div class="menu-body">
				<ChargePromotionForm
					{accountId}
					{currency}
					charge={promoCharge.t}
					onsaved={onchanged}
					ondone={() => promoPopup?.close()}
					oncancel={() => promoPopup?.close()}
				/>
			</div>
		{/if}{/key}
</Popup>

<style>
	p {
		margin: 0;
	}
	.top {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2) var(--space-4);
	}
	.top:empty {
		display: none;
	}
	.top h2 {
		margin: 0;
		font-size: var(--text-lg);
	}
	.since {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2) var(--space-3);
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
		overflow-wrap: anywhere;
	}
	/* Tags are coloured pills, like an account's tags: one colour per word. */
	.tag {
		--c: var(--attention);
		margin-left: var(--space-2);
		padding: 0 var(--space-2);
		border-radius: 999px;
		background: color-mix(in srgb, var(--c) 16%, var(--surface));
		color: var(--c);
		font-size: var(--text-xs);
		font-weight: 500;
		line-height: 1.5;
		white-space: nowrap;
	}
	.tag.pending {
		--c: var(--tag-currency);
	}
	.tag.interest {
		--c: var(--tag-kind);
	}
	.tag.bill {
		--c: var(--tag-shared);
	}
	.tag.split {
		--c: var(--tag-shared);
	}
	.tag.payment {
		--c: var(--tag-synced);
	}
	.tag.transfer {
		--c: var(--tag-bank);
	}
	.tag.planned {
		--c: var(--tag-manual);
	}
	.tag.automatic {
		--c: var(--tag-hidden);
	}
	.tag.pay,
	.tag.promotion {
		--c: var(--tag-kind);
	}
	/* One line per transaction; the whole line opens it. */
	tr.line {
		cursor: pointer;
	}
	/* An open row and what shows under it share a shade, as one block. */
	tr.line.open > td,
	tr.below > td,
	tbody tr.below:hover > td {
		background: var(--surface2);
	}
	tr.line.open > td {
		border-bottom: none;
	}
	.amount {
		display: inline-flex;
		align-items: center;
		gap: var(--space-2);
	}
	/* Something waits on the person: a red circle with a "!". */
	/* The starting balance is a balance, not a transaction: it does not open,
	   and its label is quiet. */
	table.data tbody tr.start:hover > td {
		background: none;
	}
	tr.start .name {
		color: var(--muted);
	}
	/* An expected row has not happened yet: its words are dimmed, a link too. */
	tr.line.expected > td,
	table.data tr.line.expected > td.desc a {
		color: var(--muted);
	}
	/* A due date of a bill that the person cannot open is only read. */
	tr.line.closed {
		cursor: default;
	}
	.amount .tag {
		margin-left: 0;
	}
	/* A name and its tag wrap apart on a narrow screen. */
	.name {
		display: inline-flex;
		flex-wrap: wrap;
		align-items: center;
		column-gap: var(--space-2);
	}
	.name .tag {
		margin-left: 0;
	}
	/* The arrow's column is only as wide as the arrow. */
	.transactions .act {
		width: 1%;
		padding-inline: 0 var(--space-1);
		text-align: right;
		white-space: nowrap;
	}
	/* A phone, or a small screen beside the sidebar: a tag goes above its amount,
	   and a long word breaks. */
	@media (max-width: 1023px) {
		.amount {
			flex-wrap: wrap;
			justify-content: flex-end;
		}
		.transactions .desc {
			min-width: 5.25rem;
			overflow-wrap: anywhere;
		}
	}
	/* A narrow phone: the year goes under the day too. */
	@media (max-width: 389px) {
		.transactions .date {
			min-width: 4rem;
			white-space: normal;
		}
	}
	.quick {
		display: flex;
		justify-content: flex-end;
	}
	/* Such a screen has no room for the buttons side by side: they stack. */
	@media (max-width: 1023px) {
		.quick {
			flex-direction: column;
			align-items: flex-end;
		}
	}
	.open-button {
		display: inline-grid;
		place-items: center;
		width: 36px;
		height: 36px;
		padding: 0;
		border: none;
		border-radius: var(--radius);
		background: none;
		color: var(--muted);
		cursor: pointer;
	}
	.open-button:hover {
		background: var(--surface2);
		color: var(--text);
	}
	.open-button svg {
		transition: transform 150ms ease-out;
	}
	.open-button[aria-expanded='true'] svg {
		transform: rotate(180deg);
	}
	@media (prefers-reduced-motion: reduce) {
		.open-button svg {
			transition: none;
		}
	}
	tr.below > td {
		padding-bottom: var(--space-4);
	}
	tr.below > td > :global(* + *) {
		margin-top: var(--space-3);
	}
	.offline-hint {
		flex-basis: 100%;
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.label {
		margin-bottom: var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
		font-weight: 600;
	}
	.suggestion,
	.facts {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		font-size: var(--text-sm);
	}
	.buttons,
	.actions {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
	}
	.action {
		display: inline-flex;
		align-items: center;
	}
	.facts {
		margin: 0;
	}
	/* Terms in one column, values in the next, like a match's figures. */
	.facts {
		display: grid;
		grid-template-columns: max-content 1fr;
		gap: var(--space-1) var(--space-4);
	}
	.facts > div {
		display: grid;
		grid-column: 1 / -1;
		grid-template-columns: subgrid;
		align-items: center;
	}
	.facts dt {
		color: var(--muted);
	}
	.facts dd {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		column-gap: var(--space-2);
		margin: 0;
	}
	.undo {
		display: inline-flex;
		align-items: center;
		margin-left: var(--space-2);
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
