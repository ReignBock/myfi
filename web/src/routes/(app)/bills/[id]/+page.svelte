<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, call, lateProblem, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { noteBill } from '#lib/notice.svelte.ts';
	import {
		billProblem,
		lastPaid,
		offersAmount,
		paidAmount,
		payingAccounts,
		repeatLine,
		toSplitInput,
		validateSplit,
		type BillDetail,
		type BillDue,
		type BillFormState,
		type SplitFormState
	} from '#lib/bills.ts';
	import AutoConfirmSwitch from '#lib/components/AutoConfirmSwitch.svelte';
	import BillEditor from '#lib/components/BillEditor.svelte';
	import BillPayments from '#lib/components/BillPayments.svelte';
	import BillSplitForm from '#lib/components/BillSplitForm.svelte';
	import BillsTabs from '#lib/components/BillsTabs.svelte';
	import Button from '#lib/components/Button.svelte';
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import Facts from '#lib/components/Facts.svelte';
	import Field from '#lib/components/Field.svelte';
	import Figure from '#lib/components/Figure.svelte';
	import Figures from '#lib/components/Figures.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import PagedHistory from '#lib/components/PagedHistory.svelte';
	import Popup from '#lib/components/Popup.svelte';
	import Prompt from '#lib/components/Prompt.svelte';
	import Section from '#lib/components/Section.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';
	import type { Fact } from '#lib/facts.ts';
	import { focusProblem } from '#lib/formProblems.ts';
	import { billDueHelp, billExpectedHelp, billLastPaidHelp, paidFromHelp } from '#lib/help.ts';
	import { withSource } from '#lib/historyText.ts';
	import { formatBp } from '#lib/money.ts';
	import { onScreen } from '#lib/onScreen.ts';
	import { formatMoney } from '#lib/overview.ts';
	import { loadMe, type Me } from '#lib/session.ts';
	import { autoConfirmShown } from '#lib/suggestions.ts';

	type Account = components['schemas']['Account'];
	type AutoConfirm = components['schemas']['AutoConfirm'];

	// One bill: when it is due, how it is split, and every payment. ?due= names a
	// due date to show open, and ?open=split the form that splits it. What the person
	// can do comes with the bill.
	let { data }: { data: { groups: { id: number; name: string }[]; groupsError: unknown } } =
		$props();

	const billId = $derived(Number(page.params.id));
	const openOn = $derived(page.url.searchParams.get('due'));
	const openPayment = $derived(Number(page.url.searchParams.get('payment')) || null);

	let bill = $state.raw<BillDetail | null>(null);
	let me = $state.raw<Me | null>(null);
	let accounts = $state.raw<Account[]>([]);
	let auto = $state.raw<AutoConfirm | null>(null);
	let status = $state<'loading' | 'ready' | 'failed' | 'missing'>('loading');
	let failure = $state<unknown>(null);
	let version = $state(0);

	// An answer can come after the person has moved on to another bill, on this
	// same page, or to another screen, and even back to the same bill. Every action
	// keeps the visit it started in, and drops what comes back in another one.
	const here = onScreen();
	let visit = $state(0);
	let reads = 0;
	// The bill of each visit, for what fails after the person left it.
	const visited: Record<number, { id: number; name: string }> = {};

	// A line on top of the page: a save that failed after its form went away.
	let line = $state('');

	$effect(() => {
		const id = billId;
		untrack(() => void load(id));
	});

	function gone(e: unknown): boolean {
		return e instanceof ApiError && (e.status === 403 || e.status === 404);
	}

	function read(id: number): Promise<BillDetail> {
		return call(api.GET('/bills/{billId}', { params: { path: { billId: id } } }));
	}

	/** The person's auto-confirm switch for the bill, or null when they have none. */
	function readAuto(b: BillDetail): Promise<AutoConfirm | null> {
		if (!b.can.autoConfirm) return Promise.resolve(null);
		return call(
			api.GET('/auto-confirm/{targetKind}/{targetId}', { params: { path: autoTarget(b) } })
		).catch(() => null);
	}

	function autoTarget(b: BillDetail) {
		return b.accountId != null
			? { targetKind: 'account' as const, targetId: b.accountId }
			: { targetKind: 'bill' as const, targetId: b.id };
	}

	async function load(id: number) {
		const v = ++visit;
		opening++;
		line = '';
		status = 'loading';
		bill = null;
		if (!Number.isInteger(id) || id < 1) {
			status = 'missing';
			return;
		}
		try {
			const [b, who, list] = await Promise.all([
				read(id),
				loadMe(),
				call(api.GET('/accounts')).catch(() => [])
			]);
			const sw = await readAuto(b);
			if (v !== visit) return;
			[bill, me, accounts, auto] = [b, who, list, sw];
			visited[v] = { id: b.id, name: b.name };
			status = 'ready';
		} catch (e) {
			if (v !== visit) return;
			failure = e;
			status = gone(e) ? 'missing' : 'failed';
		}
	}

	/**
	 * Reads the bill again after a change in visit v, with the page as it is until
	 * then. A bill the person no longer sees sends them to Bills. Says whether the
	 * page still shows the bill in that visit.
	 */
	async function reload(v: number): Promise<boolean> {
		if (v !== visit || !bill) return false;
		const r = ++reads;
		try {
			const b = await read(bill.id);
			const sw = await readAuto(b);
			if (v !== visit || r !== reads) return v === visit;
			[bill, auto] = [b, sw];
			version++;
			return true;
		} catch (e) {
			if (v !== visit || r !== reads) return v === visit;
			if (gone(e)) void leave(v, `You no longer see ${bill?.name ?? 'the bill'}.`);
			else {
				failure = e;
				status = 'failed';
			}
			return false;
		}
	}

	/** Reads the bill again for a part of the page that was opened in visit v. */
	const reloading = (v: number) => () => reload(v);

	// ?open=split comes from Split this bill on a transaction. It leaves the address
	// once the form is open, so a reload or Back does not open it again.
	$effect(() => {
		if (page.url.searchParams.get('open') !== 'split' || status !== 'ready') return;
		const button = splitButton?.querySelector('button');
		untrack(() => {
			if (button) void openPanel('split', button);
			else
				line = bill?.split
					? `${bill.split.groupName} splits this bill already.`
					: 'You cannot split this bill.';
			void goto(resolve('/(app)/bills/[id]', { id: String(billId) }), {
				replace: true,
				reset: false
			});
		});
	});

	/** Goes from the bill of visit v back to Bills, which says why. */
	async function leave(v: number, text: string) {
		if (v !== visit || !here()) return;
		// The notice says it on the screen that shows, so Bills has to show first.
		await goto(resolve('/(app)/bills'));
		noteBill(visited[v]!.id, text);
	}

	/**
	 * What to say of an action of visit v that failed. Nothing in another visit,
	 * where the notice says it with the name of the bill, nor when the bill is gone:
	 * the person is on the way to Bills, which says so.
	 */
	async function failed(v: number, e: unknown, fallback: string): Promise<string | undefined> {
		if (v !== visit || !here()) {
			const { id, name } = visited[v]!;
			noteBill(id, `${name}: ${lateProblem(e, fallback)}`);
			return undefined;
		}
		const missing = e instanceof ApiError && e.status === 404;
		if (missing && !(await reload(v))) return undefined;
		return problemText(e, fallback);
	}

	/** Says what failed for a part of the page that was opened in visit v. */
	const failing = (v: number) => (e: unknown, fallback: string) => failed(v, e, fallback);

	const at = (id: number) => ({ params: { path: { billId: id } } });

	/** An amount of a due date, or of the bill itself. */
	const amount = (cents: number, due?: BillDue | null) =>
		formatMoney(cents, due?.currency ?? bill?.currency ?? 'USD');

	const facts = $derived.by((): Fact[] => {
		if (!bill) return [];
		const out: Fact[] = [];
		const line = repeatLine(bill);
		if (line) out.push(line);
		if (bill.accountId != null) {
			const href = resolve('/(app)/accounts/[id]', { id: String(bill.accountId) });
			out.push({ text: `${bill.name} details`, href: `${href}?open=details` });
		}
		if (bill.paidFromAccountId != null && bill.paidFromName) {
			const href = resolve('/(app)/accounts/[id]', { id: String(bill.paidFromAccountId) });
			out.push({ text: `Paid from ${bill.paidFromName}`, href });
		}
		if (bill.stoppedOn) out.push(`Stopped ${formatDate(bill.stoppedOn)}`);
		return out;
	});

	const last = $derived(bill ? lastPaid(bill.dues) : null);
	const lastCents = $derived(last ? paidAmount(last) : null);

	const nameOf = (id: number) => bill?.people.find((p) => p.id === id)?.name ?? 'Someone';

	// The first overdue due date that the person can do something about.
	const waiting = $derived(
		bill?.dues.find((d) => d.status === 'overdue' && (d.can.change || d.can.handled)) ?? null
	);
	let payments = $state<BillPayments>();

	// One popup holds the menu and every form that opens from the page.
	type Panel = 'menu' | 'edit' | 'split' | 'paidFrom' | 'move' | 'auto' | 'history';
	let popup = $state<Popup>();
	let panel = $state<Panel>('menu');
	let menuButton = $state<HTMLButtonElement>();
	// Goes up with each opening and each visit, so every form starts afresh. A form
	// that saves keeps it, and closes the popup or shows an error only while it is
	// the same: another form may be open by then.
	let opening = $state(0);

	const panelTitles: Record<Exclude<Panel, 'menu'>, string> = {
		edit: 'Edit bill',
		split: 'Split this bill',
		paidFrom: 'Paid from',
		move: 'This is a loan payment',
		auto: 'Auto-confirm',
		history: 'Bill History'
	};
	const panelTitle = $derived(
		panel === 'menu'
			? 'Bill menu'
			: panel === 'split' && bill?.split
				? 'Edit split'
				: panelTitles[panel]
	);

	const showsAuto = $derived(auto != null && autoConfirmShown(auto));

	type Item = { label: string; run: () => void };
	const items = $derived.by((): Item[] => {
		if (!bill) return [];
		const can = bill.can;
		const out: Item[] = [];
		const to = (p: Panel) => () => void openPanel(p);
		if (can.change) out.push({ label: 'Edit', run: to('edit') });
		if (can.pickPaidFrom && !can.change) out.push({ label: 'Paid from', run: to('paidFrom') });
		if (bill.moveTo.length > 0) out.push({ label: 'This is a loan payment', run: to('move') });
		if (showsAuto) out.push({ label: 'Auto-confirm', run: to('auto') });
		if (can.history) out.push({ label: 'History', run: to('history') });
		if (can.remove) out.push({ label: 'Delete', run: () => ask(removeDialog) });
		else if (can.stop) out.push({ label: 'Stop', run: () => ask(stopDialog) });
		return out;
	});

	/** Takes the focus to the first of these that shows, when nothing has it. */
	async function keepFocus(...places: (() => HTMLElement | null | undefined)[]) {
		await tick();
		if (document.activeElement !== document.body) return;
		for (const place of places) {
			const el = place();
			if (el) return el.focus();
		}
	}

	/** Shows a part in the popup, opened under from unless it is open already. */
	async function openPanel(p: Panel, from?: HTMLElement) {
		errors = {};
		busy = false;
		line = '';
		if (p === 'split') split = null;
		if (p === 'paidFrom') paidFrom = bill?.paidFromAccountId ?? null;
		if (p === 'move') loanId = bill?.moveTo[0]?.id ?? null;
		panel = p;
		opening++;
		if (from) {
			await tick();
			popup?.open(from);
		} else {
			popup?.focus();
		}
	}

	function ask(dialog: ConfirmDialog | undefined) {
		popup?.close();
		void dialog?.show(menuButton);
	}

	let removeDialog = $state<ConfirmDialog>();
	let stopDialog = $state<ConfirmDialog>();
	let endDialog = $state<ConfirmDialog>();
	let firstDialog = $state<ConfirmDialog>();
	let moveDialog = $state<ConfirmDialog>();
	let offerDialog = $state<ConfirmDialog>();

	async function remove(): Promise<string | void> {
		const [v, id, name] = [visit, billId, bill?.name];
		try {
			await call(api.DELETE('/bills/{billId}', at(id)));
		} catch (e) {
			return failed(v, e, 'The bill could not be deleted. Try again.');
		}
		void leave(v, `${name} is deleted.`);
	}

	async function stop(): Promise<string | void> {
		const v = visit;
		try {
			await call(api.POST('/bills/{billId}/stop', at(billId)));
		} catch (e) {
			return failed(v, e, 'The bill could not be stopped. Try again.');
		}
		await reload(v);
	}

	/** Whether the form of opening o still shows. */
	const shows = (o: number) => o === opening && !!popup?.isOpen();

	/**
	 * What to say in the form of opening o when its save in visit v failed. When the
	 * form went away, the page says it instead, and shows the bill as it is now when
	 * someone else changed it.
	 */
	async function refused(v: number, o: number, e: unknown, fallback: string) {
		const text = await failed(v, e, fallback);
		if (!text || shows(o)) return text;
		line = lateProblem(e, fallback);
		if (e instanceof ApiError && e.status === 409) await reload(v);
		return undefined;
	}

	/**
	 * Says that a save of the form failed when it no longer shows, or is about to go
	 * with the page, and whether it did.
	 */
	const lost = (v: number, o: number) => async (e: unknown, fallback: string) => {
		if (shows(o) && here()) return false;
		await refused(v, o, e, fallback);
		return true;
	};

	/** What follows a save of the form of opening o, in visit v. */
	const edited = (v: number, o: number) => async (saved: unknown, form: BillFormState) => {
		if (saved) await showSaved(v, o);
		else void leave(v, `${form.name.trim()} is saved. You no longer see it.`);
	};

	/** Reads the bill again and closes the form of opening o that changed it. */
	async function showSaved(v: number, o: number) {
		if ((await reload(v)) && o === opening) popup?.close();
	}

	// The split's form. A group that would see a loan's payment for the first time
	// is worth a question before it does.
	let split = $state<SplitFormState | null>(null);
	let errors = $state<Record<string, string>>({});
	let busy = $state(false);
	let formEl = $state<HTMLFormElement>();
	let splitButton = $state<HTMLElement>();

	// The due dates a new split can start on: any without a group's entry.
	const starts = $derived((bill?.dues ?? []).filter((d) => !d.entry).reverse());
	const asksFirst = $derived(
		(bill?.kind === 'loan' || bill?.kind === 'promotion') &&
			!bill.split &&
			bill.dues.every((d) => !d.entry)
	);

	async function showErrors() {
		const text = await focusProblem(formEl, errors);
		if (text === undefined || errors.top) return;
		errors = { ...errors, top: text };
		await focusProblem(formEl, errors);
	}

	async function saveSplit(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		errors = validateSplit(split);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		if (asksFirst) {
			void firstDialog?.show(formEl?.querySelector<HTMLElement>('[type="submit"]'));
			return;
		}
		const o = opening;
		await putSplit();
		if (o === opening) void splitDone();
	}

	async function putSplit(): Promise<void> {
		if (!split) return;
		const [v, o] = [visit, opening];
		busy = true;
		try {
			await call(api.PUT('/bills/{billId}/split', { ...at(billId), body: toSplitInput(split) }));
			await showSaved(v, o);
		} catch (e) {
			const text = await refused(v, o, e, 'The split could not be saved. Try again.');
			if (!text) return;
			errors = e instanceof ApiError && e.status === 422 ? billProblem(e.problem) : { top: text };
		} finally {
			if (o === opening) busy = false;
		}
	}

	/** After Save and its question: to the problem, or to the split that is there now. */
	async function splitDone() {
		if (Object.keys(errors).length > 0) return showErrors();
		await keepFocus(() => {
			const heading = document.getElementById('split-title');
			if (heading) heading.tabIndex = -1;
			return heading;
		});
	}

	async function endSplit(): Promise<string | void> {
		const [v, name] = [visit, bill?.name];
		let left: unknown;
		try {
			left = await call(api.DELETE('/bills/{billId}/split', at(billId)));
		} catch (e) {
			// Someone else ended it: the page shows the bill without it.
			if (e instanceof ApiError && e.status === 409) await reload(v);
			return failed(v, e, 'The split could not be ended. Try again.');
		}
		if (left) await reload(v);
		else void leave(v, `${name} is not split any more. You no longer see it.`);
	}

	// Paid from alone, for the payer of a split loan.
	let paidFrom = $state<number | null>(null);
	const sources = $derived(
		payingAccounts(accounts, !!bill?.split, bill?.paidFromAccountId ?? null)
	);

	async function savePaidFrom(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const [v, o] = [visit, opening];
		busy = true;
		errors = {};
		try {
			await call(
				api.PUT('/bills/{billId}/split/paid-from', {
					...at(billId),
					body: { paidFromAccountId: paidFrom }
				})
			);
			await showSaved(v, o);
		} catch (err) {
			// The split ended meanwhile: the page behind the form shows the bill without it.
			if (shows(o) && err instanceof ApiError && err.status === 409) await reload(v);
			const text = await refused(v, o, err, 'Paid from could not be saved. Try again.');
			if (!text) return;
			errors = { paidFromAccountId: text };
			void showErrors();
		} finally {
			if (o === opening) busy = false;
		}
	}

	// A bill that is really a loan's payment: its split goes on with the account.
	let loanId = $state<number | null>(null);
	const loan = $derived(bill?.moveTo.find((a) => a.id === loanId));

	function askMove(e: SubmitEvent) {
		e.preventDefault();
		if (loan) void moveDialog?.show(e.submitter);
	}

	async function move(): Promise<string | void> {
		if (loanId == null) return;
		const v = visit;
		let moved: { id: number };
		try {
			moved = await call(
				api.POST('/bills/{billId}/account', { ...at(billId), body: { accountId: loanId } })
			);
		} catch (e) {
			return failed(v, e, 'The bill could not be moved. Try again.');
		}
		if (v !== visit || !here()) return;
		popup?.close();
		await goto(resolve('/(app)/bills/[id]', { id: String(moved.id) }));
	}

	// After an actual amount that differs: the bill can expect it from now on.
	let offered = $state(0);

	const offer = (v: number) => async (cents: number, from: HTMLElement | null) => {
		if (v !== visit || !bill || !offersAmount(bill, cents) || popup?.isOpen()) return;
		offered = cents;
		await offerDialog?.show(from);
	};

	async function takeOffer(): Promise<string | void> {
		if (!bill?.firstOn || !bill.repeat) return;
		const v = visit;
		try {
			await call(
				api.PUT('/bills/{billId}', {
					...at(bill.id),
					body: {
						name: bill.name,
						expectedCents: offered,
						firstOn: bill.firstOn,
						repeat: bill.repeat,
						revision: bill.revision,
						...(bill.paidFromAccountId != null ? { paidFromAccountId: bill.paidFromAccountId } : {})
					}
				})
			);
		} catch (e) {
			// Someone else changed the bill: the question shows what it expects now.
			if (e instanceof ApiError && e.status === 409) await reload(v);
			return failed(v, e, 'The expected amount could not be changed. Try again.');
		}
		await reload(v);
	}

	async function historyPage(next: string | number | null) {
		const id = billId;
		const query = next == null ? {} : { before: Number(next) };
		const p = await call(
			api.GET('/bills/{billId}/history', { params: { path: { billId: id }, query } })
		);
		return {
			entries: p.entries.map((e) => withSource(e, 'bill')),
			people: p.people,
			next: p.nextBefore
		};
	}

	const hiddenHelp = [
		{
			text: 'A group you are not in splits this bill, and it is paid from an account you can see. You see its dates and amounts only.'
		}
	];
</script>

{#snippet meta()}
	{#if facts.length > 0}<Facts {facts} />{/if}
{/snippet}

{#snippet actions()}
	{#if bill?.can.split && !bill.split}
		<span bind:this={splitButton}>
			<Button
				variant="secondary"
				popup
				onclick={(e) => openPanel('split', e.currentTarget as HTMLElement)}
			>
				Split this bill
			</Button>
		</span>
	{/if}
	{#if items.length > 0}
		<button
			type="button"
			class="menu-button"
			bind:this={menuButton}
			aria-label="Bill menu"
			aria-haspopup="dialog"
			onclick={() => menuButton && openPanel('menu', menuButton)}
		>
			<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
				<path d="M4 6h16M4 12h16M4 18h16" stroke="currentColor" stroke-width="2" />
			</svg>
		</button>
	{/if}
{/snippet}

<BillsTabs current="bills" />
<Page
	title={bill?.name ?? 'Bill'}
	help={bill?.nameHidden ? hiddenHelp : undefined}
	meta={facts.length > 0 ? meta : undefined}
	actions={bill ? actions : undefined}
>
	{#if line}<p class="line" role="alert">{line}</p>{/if}
	{#if status === 'loading'}
		<div class="stack" role="status" aria-label="Loading">
			<Skeleton class="figures" />
			{#each [1, 2, 3, 4] as n (n)}<Skeleton class="line" />{/each}
		</div>
	{:else if status === 'failed'}
		<LoadFailed
			text="This bill could not be loaded."
			error={failure}
			onretry={() => load(billId)}
		/>
	{:else if status === 'missing' || !bill || !me}
		<p class="lead">This bill could not be found.</p>
		<p><ButtonLink variant="secondary" href={resolve('/(app)/bills')}>Go to Bills</ButtonLink></p>
	{:else}
		{const next = $derived(bill.next)}
		{const expected = $derived(next?.expectedCents ?? bill.expectedCents)}
		<Figures>
			<Figure
				label="Due"
				help={billDueHelp(bill.dues.length > 0)}
				value={next ? formatDate(next.dueOn) : 'Nothing due'}
				overdue={next?.status === 'overdue'}
			/>
			<Figure
				label="Expected"
				help={billExpectedHelp(bill.kind !== 'bill', bill.can.change, next?.can.change ?? false)}
				value={expected != null
					? amount(expected, next?.expectedCents != null ? next : null)
					: 'None'}
				tag={next?.predicted ? 'Estimate' : undefined}
			/>
			<Figure
				label="Last paid"
				help={billLastPaidHelp}
				value={last
					? lastCents != null
						? amount(lastCents, last)
						: 'Paid another way'
					: 'Not yet'}
				note={last ? formatDate(last.dueOn) : undefined}
			/>
		</Figures>

		{#if waiting}
			{const due: BillDue = $derived(waiting)}
			<div class="prompt">
				<Prompt
					tone="alert"
					text={bill.overdueCount > 1
						? `${bill.overdueCount} due dates are overdue.`
						: waiting.overdueSince
							? `Payments are overdue since ${formatDate(waiting.overdueSince)}.`
							: `The payment due ${formatDate(waiting.dueOn)} is overdue.`}
					action="Review"
					onclick={() => payments?.show(due)}
				/>
			</div>
		{/if}

		{#if bill.split}
			{const s = $derived(bill.split)}
			<Section title="Split" id="split-title">
				{#snippet actions()}
					<span class="split-actions">
						{#if bill!.can.split}
							<Button
								variant="secondary"
								popup
								onclick={(e) => openPanel('split', e.currentTarget as HTMLElement)}
							>
								Edit<span class="visually-hidden"> split</span>
							</Button>
						{/if}
						{#if bill!.can.endSplit}
							<Button
								variant="secondary"
								popup
								onclick={(e) => endDialog?.show(e.currentTarget as HTMLElement)}
							>
								End split
							</Button>
						{/if}
					</span>
				{/snippet}
				<dl>
					<div>
						<dt>Group</dt>
						<dd><a href={resolve(`/(app)/splits?group=${s.groupId}`)}>{s.groupName}</a></dd>
					</div>
					<div>
						<dt>Percentages</dt>
						<dd>
							{s.portions.map((p) => `${nameOf(p.personId)} ${formatBp(p.bp)}`).join(', ')}
						</dd>
					</div>
					<div>
						<dt>Paid by</dt>
						<dd>{nameOf(s.payerId)}</dd>
					</div>
				</dl>
			</Section>
		{/if}

		{#if bill.dues.length > 0}
			<Section title="Payments" id="payments-title">
				<BillPayments
					bind:this={payments}
					{bill}
					today={me.today}
					{openOn}
					{openPayment}
					onchanged={reloading(visit)}
					onactual={offer(visit)}
					onfailed={failing(visit)}
				/>
			</Section>
		{/if}

		<Popup
			bind:this={popup}
			label={panelTitle}
			heading={panel === 'menu' ? bill.name : undefined}
			wide={panel === 'history'}
		>
			{#if panel === 'menu'}
				<ul class="menu-list">
					{#each items as item (item.label)}
						<li><button type="button" onclick={item.run}>{item.label}</button></li>
					{/each}
				</ul>
			{:else}
				<div class="menu-body">
					<h2 class="popup-title">{panelTitle}</h2>
					{#key opening}
						{#if panel === 'edit'}
							<BillEditor
								{bill}
								{me}
								{accounts}
								groups={data.groups}
								onsaved={edited(visit, opening)}
								onstale={reloading(visit)}
								onlost={lost(visit, opening)}
								oncancel={() => popup?.close()}
							/>
						{:else if panel === 'split' && data.groupsError}
							<LoadFailed
								text="Groups could not be loaded."
								error={data.groupsError}
								onretry={() => refreshAll()}
							/>
						{:else if panel === 'split'}
							<form novalidate onsubmit={saveSplit} bind:this={formEl}>
								{#if errors.top}<p class="error top" role="alert" data-problem tabindex="-1">
										{errors.top}
									</p>{/if}
								<BillSplitForm
									bind:split
									groups={data.groups}
									meId={me.person?.id}
									current={bill.split}
									dues={starts}
									{errors}
									disabled={busy}
								/>
								{#if data.groups.length > 0}
									<div class="buttons">
										<Button variant="secondary" disabled={busy} onclick={() => popup?.close()}>
											Cancel
										</Button>
										<Button type="submit" needsConnection disabled={busy}>
											{busy ? 'Saving' : 'Save'}
										</Button>
									</div>
								{/if}
							</form>
						{:else if panel === 'paidFrom'}
							<form novalidate onsubmit={savePaidFrom} bind:this={formEl}>
								<Field label="Paid from" help={paidFromHelp} error={errors.paidFromAccountId}>
									{#snippet input({ id, describedby, invalid })}
										<select
											{id}
											bind:value={paidFrom}
											aria-describedby={describedby}
											aria-invalid={invalid}
										>
											<option value={null}>Your default paying account</option>
											{#each sources as a (a.id)}
												<option value={a.id}>{a.shownName}</option>
											{/each}
										</select>
									{/snippet}
								</Field>
								<div class="buttons">
									<Button variant="secondary" disabled={busy} onclick={() => popup?.close()}>
										Cancel
									</Button>
									<Button type="submit" needsConnection disabled={busy}>
										{busy ? 'Saving' : 'Save'}
									</Button>
								</div>
							</form>
						{:else if panel === 'move'}
							<form novalidate onsubmit={askMove}>
								<p>The account then sets the amount and the due dates.</p>
								<Field label="Account">
									{#snippet input({ id })}
										<select {id} bind:value={loanId}>
											{#each bill!.moveTo as a (a.id)}
												<option value={a.id}>{a.shownName}</option>
											{/each}
										</select>
									{/snippet}
								</Field>
								<div class="buttons">
									<Button variant="secondary" onclick={() => popup?.close()}>Cancel</Button>
									<Button type="submit" needsConnection>Continue</Button>
								</div>
							</form>
						{:else if panel === 'auto' && auto}
							{const target = $derived(autoTarget(bill))}
							<AutoConfirmSwitch
								targetKind={target.targetKind}
								targetId={target.targetId}
								about={bill.name}
								noun="this bill"
								preload={Promise.resolve(auto)}
								onchanged={(sw, id) => {
									if (bill && autoTarget(bill).targetId === id) auto = sw;
								}}
							/>
						{:else if panel === 'history'}
							<PagedHistory fetchPage={historyPage} {version} label="history" linked={false} />
						{/if}
					{/key}
				</div>
			{/if}
		</Popup>

		<ConfirmDialog
			bind:this={removeDialog}
			title="Delete this bill?"
			confirmLabel="Delete"
			busyLabel="Deleting"
			about={bill.name}
			onconfirm={remove}
		>
			{#snippet body()}
				<p>{bill!.name} and its due dates are deleted. This cannot be undone.</p>
			{/snippet}
		</ConfirmDialog>

		<ConfirmDialog
			bind:this={stopDialog}
			title="Stop this bill?"
			confirmLabel="Stop"
			busyLabel="Stopping"
			about={bill.name}
			onconfirm={stop}
		>
			{#snippet body()}
				<p>
					Nothing is due from today on. What is paid or overdue stays. A stopped bill cannot start
					again.
				</p>
			{/snippet}
		</ConfirmDialog>

		<ConfirmDialog
			bind:this={endDialog}
			title="End this split?"
			confirmLabel="End split"
			busyLabel="Ending"
			about={bill.name}
			onconfirm={endSplit}
			onclose={() =>
				keepFocus(
					() => splitButton?.querySelector('button'),
					() => menuButton
				)}
		>
			{#snippet body()}
				<p>
					{bill!.split?.groupName} no longer shares what is unpaid and not settled. What is paid stays
					in Splits.
				</p>
			{/snippet}
		</ConfirmDialog>

		<ConfirmDialog
			bind:this={firstDialog}
			title="Split {bill.name}?"
			confirmLabel="Split"
			busyLabel="Saving"
			about={bill.name}
			onconfirm={putSplit}
			onclose={splitDone}
		>
			{#snippet body()}
				<p>
					The group will see this payment's name, date and amount. It will not see the balance or
					the rate.
				</p>
			{/snippet}
		</ConfirmDialog>

		<ConfirmDialog
			bind:this={moveDialog}
			title="Use {loan?.shownName ?? 'this account'} instead?"
			confirmLabel="Use the account"
			busyLabel="Moving"
			about={bill.name}
			onconfirm={move}
		>
			{#snippet body()}
				<p>{bill!.name} stops. Past payments stay as they are.</p>
				{#if bill!.split}
					<p>
						The split goes on with the account, from the oldest unpaid due date. The group will see
						this payment's name, date and amount. It will not see the balance or the rate.
					</p>
				{/if}
			{/snippet}
		</ConfirmDialog>

		<ConfirmDialog
			bind:this={offerDialog}
			title="Use {amount(offered)} as the expected amount from now on?"
			confirmLabel="Use {amount(offered)}"
			busyLabel="Saving"
			about={bill.name}
			onconfirm={takeOffer}
		>
			{#snippet body()}
				<p>
					{bill!.name} expects {bill!.expectedCents != null
						? amount(bill!.expectedCents)
						: 'nothing'}. What is paid or overdue keeps its amount.
				</p>
			{/snippet}
		</ConfirmDialog>
	{/if}
</Page>

<style>
	p {
		margin: 0;
	}
	.lead {
		margin-bottom: var(--space-3);
	}
	.line {
		margin-bottom: var(--space-3);
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
		color: var(--attention);
	}
	.stack {
		display: grid;
		gap: var(--space-3);
	}
	.stack :global(.figures) {
		height: 80px;
	}
	.stack :global(.line) {
		height: var(--space-5);
	}
	.prompt {
		margin-top: var(--space-3);
	}
	.split-actions,
	.buttons {
		display: flex;
		flex-wrap: wrap;
		justify-content: flex-end;
		gap: var(--space-2);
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
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-3);
	}
	.top {
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
	}
	.error {
		color: var(--attention);
	}
</style>
