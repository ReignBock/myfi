<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { goto, refreshAll } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { canEdit } from '#lib/account.ts';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { billNotice } from '#lib/billNotice.svelte.ts';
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
	import { withSource } from '#lib/historyText.ts';
	import { formatBp, formatCents } from '#lib/money.ts';
	import { formatMoney } from '#lib/overview.ts';
	import { loadMe, type Me } from '#lib/session.ts';
	import { autoConfirmShown } from '#lib/suggestions.ts';

	type Account = components['schemas']['Account'];
	type AutoConfirm = components['schemas']['AutoConfirm'];

	// One bill: when it is due, how it is split, and every payment. ?due= names a
	// due date to show open. What the person can do comes with the bill.
	let { data }: { data: { groups: { id: number; name: string }[]; groupsError: unknown } } =
		$props();

	const billId = $derived(Number(page.params.id));
	const openOn = $derived(page.url.searchParams.get('due'));

	let bill = $state.raw<BillDetail | null>(null);
	let me = $state.raw<Me | null>(null);
	let accounts = $state.raw<Account[]>([]);
	let auto = $state.raw<AutoConfirm | null>(null);
	let status = $state<'loading' | 'ready' | 'failed' | 'missing'>('loading');
	let failure = $state<unknown>(null);
	let version = $state(0);
	let seq = 0;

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
			: { targetKind: 'recurring' as const, targetId: b.id };
	}

	async function load(id: number) {
		const s = ++seq;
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
			if (s !== seq) return;
			[bill, me, accounts, auto] = [b, who, list, sw];
			status = 'ready';
		} catch (e) {
			if (s !== seq) return;
			failure = e;
			status = gone(e) ? 'missing' : 'failed';
		}
	}

	/** Reads the bill again after a change, with the page as it is until then. */
	async function reload() {
		const s = ++seq;
		try {
			const b = await read(billId);
			const sw = await readAuto(b);
			if (s !== seq) return;
			[bill, auto] = [b, sw];
			version++;
		} catch (e) {
			if (s !== seq) return;
			if (gone(e)) leave(`You no longer see ${bill?.name ?? 'the bill'}.`);
			else {
				failure = e;
				status = 'failed';
			}
		}
	}

	/** Goes back to Bills, which says why. */
	function leave(text: string) {
		billNotice.text = text;
		void goto(resolve('/(app)/bills'));
	}

	const amount = (cents: number) => formatMoney(cents, bill?.currency ?? 'USD');

	const facts = $derived.by((): Fact[] => {
		if (!bill) return [];
		const out: Fact[] = [];
		const line = repeatLine(bill);
		if (line) out.push(line);
		if (bill.accountId != null) {
			const href = resolve('/(app)/accounts/[id]', { id: String(bill.accountId) });
			out.push({ text: 'Open the account', href });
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

	const loans = $derived(
		accounts.filter((a) => (a.kind === 'loan' || a.kind === 'promotion') && canEdit(a.rights))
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
		if (can.moveToAccount && loans.length > 0)
			out.push({ label: 'This is a loan payment', run: to('move') });
		if (showsAuto) out.push({ label: 'Auto-confirm', run: to('auto') });
		if (can.history) out.push({ label: 'History', run: to('history') });
		if (can.remove) out.push({ label: 'Delete', run: () => ask(removeDialog) });
		else if (can.stop) out.push({ label: 'Stop', run: () => ask(stopDialog) });
		return out;
	});

	/** Shows a part in the popup, opened under from unless it is open already. */
	async function openPanel(p: Panel, from?: HTMLElement) {
		if (p === 'split') startSplit();
		if (p === 'paidFrom') startPaidFrom();
		if (p === 'move') startMove();
		panel = p;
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

	const path = $derived({ params: { path: { billId } } });

	async function remove(): Promise<string | void> {
		const name = bill?.name;
		try {
			await call(api.DELETE('/bills/{billId}', path));
		} catch (e) {
			return problemText(e, 'The bill could not be deleted. Try again.');
		}
		leave(`${name} is deleted.`);
	}

	async function stop(): Promise<string | void> {
		try {
			await call(api.POST('/bills/{billId}/stop', path));
		} catch (e) {
			return problemText(e, 'The bill could not be stopped. Try again.');
		}
		await reload();
	}

	async function edited(saved: unknown) {
		if (!saved) {
			leave(`${bill?.name} is saved. You no longer see it.`);
			return;
		}
		popup?.close();
		await reload();
	}

	// The split's form. A group that would see a loan's payment for the first time
	// is worth a question before it does.
	let split = $state<SplitFormState | null>(null);
	let errors = $state<Record<string, string>>({});
	let busy = $state(false);
	let formEl = $state<HTMLFormElement>();

	function startSplit() {
		split = null;
		errors = {};
	}

	// The due dates a new split can start on: any without a group's entry.
	const starts = $derived((bill?.dues ?? []).filter((d) => !d.entry).reverse());
	const asksFirst = $derived(
		(bill?.kind === 'loan' || bill?.kind === 'promotion') &&
			!bill.split &&
			bill.dues.every((d) => !d.entry)
	);

	async function showErrors() {
		await tick();
		formEl?.querySelector<HTMLElement>('[aria-invalid="true"], .top')?.focus();
	}

	async function saveSplit(e: SubmitEvent) {
		e.preventDefault();
		if (busy || !split) return;
		errors = validateSplit(split);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		if (asksFirst) {
			void firstDialog?.show(formEl?.querySelector<HTMLElement>('[type="submit"]'));
			return;
		}
		await putSplit();
	}

	async function putSplit(): Promise<void> {
		if (!split) return;
		busy = true;
		try {
			await call(api.PUT('/bills/{billId}/split', { ...path, body: toSplitInput(split) }));
			await reload();
			popup?.close();
		} catch (e) {
			errors =
				e instanceof ApiError && e.status === 422
					? billProblem(e.problem)
					: { top: problemText(e, 'The split could not be saved. Try again.') };
			void showErrors();
		} finally {
			busy = false;
		}
	}

	async function endSplit(): Promise<string | void> {
		const name = bill?.name;
		let left: unknown;
		try {
			left = await call(api.DELETE('/bills/{billId}/split', path));
		} catch (e) {
			return problemText(e, 'The split could not be ended. Try again.');
		}
		if (left) await reload();
		else leave(`${name} is not split any more. You no longer see it.`);
	}

	// Paid from alone, for the payer of a split loan.
	let paidFrom = $state<number | null>(null);
	const sources = $derived(
		payingAccounts(accounts, !!bill?.split, bill?.paidFromAccountId ?? null)
	);

	function startPaidFrom() {
		errors = {};
		paidFrom = bill?.paidFromAccountId ?? null;
	}

	async function savePaidFrom(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		busy = true;
		errors = {};
		try {
			await call(
				api.PUT('/bills/{billId}/split/paid-from', {
					...path,
					body: { paidFromAccountId: paidFrom }
				})
			);
			await reload();
			popup?.close();
		} catch (err) {
			errors = { paidFromAccountId: problemText(err, 'It could not be saved. Try again.') };
			void showErrors();
		} finally {
			busy = false;
		}
	}

	// A bill that is really a loan's payment: its split goes on with the account.
	let loanId = $state<number | null>(null);
	const loan = $derived(loans.find((a) => a.id === loanId));

	function startMove() {
		loanId = loans[0]?.id ?? null;
	}

	function askMove(e: SubmitEvent) {
		e.preventDefault();
		if (loan) void moveDialog?.show(e.submitter);
	}

	async function move(): Promise<string | void> {
		if (loanId == null) return;
		let moved: { id: number };
		try {
			moved = await call(
				api.POST('/bills/{billId}/account', { ...path, body: { accountId: loanId } })
			);
		} catch (e) {
			return problemText(e, 'The bill could not be moved. Try again.');
		}
		popup?.close();
		await goto(resolve('/(app)/bills/[id]', { id: String(moved.id) }));
	}

	// After an actual amount that differs: the bill can expect it from now on.
	let offered = $state(0);

	async function offer(cents: number, from: HTMLElement | null) {
		if (!bill || !offersAmount(bill, cents)) return;
		offered = cents;
		await offerDialog?.show(from);
	}

	async function takeOffer(): Promise<string | void> {
		if (!bill?.firstOn || !bill.repeat) return;
		try {
			await call(
				api.PUT('/bills/{billId}', {
					...path,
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
			return problemText(e, 'The expected amount could not be changed. Try again.');
		}
		await reload();
	}

	async function historyPage(next: string | number | null) {
		const query = next == null ? {} : { before: Number(next) };
		const p = await call(
			api.GET('/bills/{billId}/history', { params: { path: { billId }, query } })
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
		<Button
			variant="secondary"
			popup
			onclick={(e) => openPanel('split', e.currentTarget as HTMLElement)}
		>
			Split this bill
		</Button>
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
				label="Next due"
				value={next ? formatDate(next.dueOn) : 'Nothing due'}
				overdue={next?.status === 'overdue'}
			/>
			<Figure
				label="Expected"
				value={expected != null ? amount(expected) : 'None'}
				tag={next?.predicted ? 'Estimate' : undefined}
			/>
			<Figure
				label="Last paid"
				value={last ? (lastCents != null ? amount(lastCents) : 'Paid another way') : 'Not yet'}
				note={last ? formatDate(last.dueOn) : undefined}
			/>
		</Figures>

		{#if waiting}
			{const on = $derived(waiting.scheduledOn)}
			<div class="prompt">
				<Prompt
					tone="alert"
					text={bill.overdueCount > 1
						? `${bill.overdueCount} due dates are overdue.`
						: `The payment due ${formatDate(waiting.dueOn)} is overdue.`}
					action="Review"
					onclick={() => payments?.show(on)}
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

		<Section title="Payments" id="payments-title">
			<BillPayments
				bind:this={payments}
				{bill}
				today={me.today}
				{openOn}
				onchanged={reload}
				onactual={offer}
			/>
		</Section>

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
					{#if panel === 'edit'}
						<BillEditor
							{bill}
							{me}
							{accounts}
							groups={data.groups}
							onsaved={edited}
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
							{#if errors.top}<p class="error top" role="alert" tabindex="-1">{errors.top}</p>{/if}
							{#if bill.split}<p class="muted">Group: {bill.split.groupName}</p>{/if}
							<BillSplitForm
								bind:split
								groups={data.groups}
								meId={me.person?.id}
								current={bill.split}
								dues={starts}
								{errors}
								disabled={busy}
							/>
							{#if split}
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
							<Field label="Paid from" error={errors.paidFromAccountId}>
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
							<p>The account then sets the amount and the due dates, and this bill stops.</p>
							<Field label="Account">
								{#snippet input({ id })}
									<select {id} bind:value={loanId}>
										{#each loans as a (a.id)}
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
							noun="this bill"
							preload={Promise.resolve(auto)}
						/>
					{:else if panel === 'history'}
						<PagedHistory fetchPage={historyPage} {version} label="history" />
					{/if}
				</div>
			{/if}
		</Popup>

		<ConfirmDialog
			bind:this={removeDialog}
			title="Delete this bill?"
			confirmLabel="Delete"
			busyLabel="Deleting"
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
			onconfirm={endSplit}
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
			onconfirm={putSplit}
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
			onconfirm={move}
		>
			{#snippet body()}
				<p>{bill!.name} stops. Past payments stay as they are.</p>
				{#if bill!.split}
					<p>
						The split goes on with the account, from the next unpaid due date. The group will see
						this payment's name, date and amount. It will not see the balance or the rate.
					</p>
				{/if}
			{/snippet}
		</ConfirmDialog>

		<ConfirmDialog
			bind:this={offerDialog}
			title="Use {formatCents(offered)} as the expected amount from now on?"
			confirmLabel="Use {formatCents(offered)}"
			busyLabel="Saving"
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
	.muted {
		color: var(--muted);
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
