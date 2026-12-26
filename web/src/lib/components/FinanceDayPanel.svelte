<script lang="ts">
	import WordTag from './WordTag.svelte';
	import { tick } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { canEdit, sinceQuery } from '#lib/account.ts';
	import {
		budgetNote,
		flags,
		latePayFacts,
		moneyIn,
		panelFigures,
		panelTitle,
		payStatus,
		periodText,
		scheduleText,
		upcomingFigures
	} from '#lib/financeDayScreen.ts';
	import { balancesHelp, lookAheadHelp } from '#lib/help.ts';
	import { formatCents } from '#lib/money.ts';
	import { cashAccounts } from '#lib/overview.ts';
	import { dueWhen } from '#lib/promoPlan.ts';
	import BudgetForm from './BudgetForm.svelte';
	import Button from './Button.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import Facts from './Facts.svelte';
	import Figure from './Figure.svelte';
	import Figures from './Figures.svelte';
	import HelpTip from './HelpTip.svelte';
	import LookAhead from './LookAhead.svelte';
	import MatchRow from './MatchRow.svelte';
	import { withSource } from '#lib/historyText.ts';
	import PagedHistory from './PagedHistory.svelte';
	import PaySourceForm from './PaySourceForm.svelte';
	import Popup from './Popup.svelte';
	import PredictionList from './PredictionList.svelte';
	import Prompt from './Prompt.svelte';
	import RowMenu from './RowMenu.svelte';
	import Section from './Section.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type Panel = components['schemas']['BudgetPanel'];
	type PaySource = components['schemas']['PaySource'];
	type Transaction = components['schemas']['Transaction'];
	type Prediction = components['schemas']['Prediction'];
	type LatePay = components['schemas']['LatePay'];

	// One budget panel on a finance day: its figures, prompts for balances
	// to confirm and pay that has not arrived, the review since the last finance day, what to pay before
	// the next one, and the look-ahead. Panel settings, Pay and History open
	// from the panel's menu (openMenu). On any other finance day than the
	// current one (current false) everything is read-only and there is no
	// look-ahead. The upcoming one (panel.upcoming) has figures of its own and
	// no prompts: they wait on the current one. Changing anything needs edit
	// rights: the settings on the whole panel (canEdit), a confirmation or a
	// link on the account it touches. onchanged reloads the finance day.
	// accountNames names the caller's accounts outside the panel, such as the
	// other half of a possible transfer. Pay before the next finance day shows
	// a match in MatchRow.
	// History loads when it is opened.
	let {
		panel,
		period,
		current,
		selfId,
		today,
		accountNames,
		onchanged
	}: {
		panel: Panel;
		period: { periodStartOn?: string; periodEndOn?: string };
		current: boolean;
		selfId: number | undefined;
		today: string;
		accountNames: ReadonlyMap<number, string>;
		onchanged: () => Promise<void>;
	} = $props();

	const uid = $props.id();
	const title = $derived(panelTitle(panel, selfId));
	const figures = $derived(
		panel.upcoming ? upcomingFigures(panel.upcoming) : current ? panelFigures(panel.lookAhead) : []
	);
	let lookAhead = $state<LookAhead>();
	const cash = $derived(cashAccounts(panel.accounts));
	const names = $derived(new Map(panel.accounts.map((a) => [a.id, a.shownName] as const)));
	const editable = $derived(current && panel.canEdit);

	function accountName(id: number): string {
		return names.get(id) ?? accountNames.get(id) ?? 'another account';
	}

	const accountHref = (id: number) => resolve('/(app)/accounts/[id]', { id: String(id) });

	function canChange(accountId: number): boolean {
		const a = panel.accounts.find((x) => x.id === accountId);
		return current && !!a && canEdit(a.rights);
	}

	// A possible transfer may have its other half outside the panel. The
	// server lists only pairs on accounts the viewer can edit, so an account
	// the panel does not hold counts as editable; one it holds must be.
	function canLinkTransfer(outId: number, inId: number): boolean {
		const ok = (id: number) => !names.has(id) || canChange(id);
		return current && ok(outId) && ok(inId);
	}

	// A bill not made yet cannot be linked; the server does not offer one,
	// and the page leaves out any that comes.
	const billPayments = $derived(panel.possibleBillPayments.filter((pb) => pb.bill.id != null));

	// One popup holds the menu and whatever it, a prompt or a review row opens.
	type View =
		| 'menu'
		| 'settings'
		| 'pay'
		| 'history'
		| 'confirm'
		| 'deposit'
		| 'in'
		| 'out'
		| 'spending'
		| 'bills';
	let popup = $state<Popup>();
	let view = $state<View | null>(null);
	const viewLabel: Record<View, string> = {
		menu: 'Panel menu',
		settings: 'Panel settings',
		pay: 'Pay',
		history: 'History',
		confirm: 'Confirm balances',
		deposit: 'Choose the deposit',
		in: 'In',
		out: 'Out',
		spending: 'Spending Budget',
		bills: 'Bills'
	};

	/** Opens the panel's menu under the button that asked for it. */
	export function openMenu(from: HTMLElement) {
		view = 'menu';
		editing = null;
		popup?.open(from);
	}

	function openView(v: View, from: HTMLElement) {
		view = v;
		editing = null;
		popup?.open(from);
	}

	// A menu item's button goes away with the list, so focus moves to the
	// popup itself.
	function show(v: View) {
		view = v;
		editing = null;
		if (v === 'history') historyOpen = true;
		popup?.focus();
	}

	// After Confirm removes a row, focus stays in the popup; it closes once
	// none are left.
	async function confirmed() {
		await onchanged();
		await tick();
		if (panel.confirm.length === 0) popup?.close();
		else popup?.focus();
	}

	const confirmCount = $derived(panel.confirm.length);

	// Balances to confirm are named by their account.
	const predictionName = (p: Prediction) =>
		p.promotionId == null ? accountName(p.accountId) : `${accountName(p.accountId)}, promotion`;

	// Links from the prompts: a possible transfer or bill payment, one at a time.
	let linkBusy = $state<string | null>(null);
	let linkError = $state<{ key: string; text: string } | null>(null);

	async function link(
		key: string,
		transactionId: number,
		body: components['schemas']['LinkInput']
	) {
		if (linkBusy) return;
		linkBusy = key;
		linkError = null;
		try {
			await call(
				api.POST('/transactions/{transactionId}/links', {
					params: { path: { transactionId } },
					body
				})
			);
			await onchanged();
		} catch (e) {
			linkError = { key, text: problemText(e, 'The transaction could not be linked. Try again.') };
		} finally {
			linkBusy = null;
		}
	}

	// Late pay: the person picks its deposit, or says it is not coming.
	const lateKey = (l: LatePay) => `${l.paySourceId} ${l.on}`;
	let late = $state<LatePay | null>(null);
	let missedDialog = $state<ConfirmDialog>();
	let answering = $state<number | null>(null);
	let answerError = $state('');

	function answer(l: LatePay, transactionId?: number) {
		return call(
			api.POST('/pay-sources/{paySourceId}/answers', {
				params: { path: { paySourceId: l.paySourceId } },
				body: { on: l.on, ...(transactionId == null ? {} : { transactionId }) }
			})
		);
	}

	async function pickDeposit(l: LatePay, transactionId: number) {
		if (answering !== null) return;
		answering = transactionId;
		answerError = '';
		try {
			await answer(l, transactionId);
			popup?.close();
			await onchanged();
		} catch (e) {
			answerError = problemText(e, 'The deposit could not be linked. Try again.');
		} finally {
			answering = null;
		}
	}

	async function notComing(): Promise<string | void> {
		if (!late) return;
		try {
			await answer(late);
		} catch (e) {
			return problemText(e, 'The answer could not be saved. Try again.');
		}
		historyVersion++;
		await onchanged();
	}

	// The settings: which form is open, if any.
	let editing = $state<'budget' | 'addPay' | number | null>(null);

	// The panel's History: loaded once opened, and read again after a change.
	let historyOpen = $state(false);
	let historyVersion = $state(0);

	async function historyPage(next: string | number | null) {
		const page = await call(
			api.GET('/budgets/history', {
				params: {
					query: {
						members: panel.members.map((m) => m.id),
						...(next == null ? {} : { before: Number(next) })
					}
				}
			})
		);
		return {
			entries: page.entries.map((e) => withSource(e, 'panel')),
			next: page.nextBefore ?? null
		};
	}

	async function saved() {
		editing = null;
		historyVersion++;
		await onchanged();
	}

	const payActions = (ps: PaySource) => [
		{ label: `Edit ${ps.name}`, onclick: () => (editing = ps.id) },
		{
			label: `Remove ${ps.name}`,
			needsConnection: true,
			onclick: (from: HTMLElement) => {
				removing = ps;
				removeDialog?.show(from);
			}
		}
	];

	let removing = $state<PaySource | null>(null);
	let removeDialog = $state<ConfirmDialog>();

	async function removePay(): Promise<string | void> {
		if (!removing) return;
		try {
			await call(
				api.DELETE('/pay-sources/{paySourceId}', {
					params: { path: { paySourceId: removing.id } }
				})
			);
		} catch (e) {
			return problemText(e, 'The pay could not be removed. Try again.');
		}
		historyVersion++;
		await onchanged();
	}
</script>

<section class="panel" aria-label={title}>
	{#if figures.length > 0}
		<Figures>
			{#each figures as f (f.label)}<Figure {...f} />{/each}
		</Figures>
	{/if}

	{#if !panel.upcoming}<div class="prompts">
			<Prompt
				text="{confirmCount} {confirmCount === 1 ? 'balance' : 'balances'} to confirm"
				action="Review"
				popup
				quiet={confirmCount === 0}
				onclick={(e) => openView('confirm', e.currentTarget as HTMLElement)}
			/>
			{#each panel.latePay as l (lateKey(l))}
				<Prompt>
					{#snippet body()}
						<p>{l.name} of {formatDate(l.on)} has not arrived</p>
						<Facts
							facts={latePayFacts(l, {
								text: accountName(l.accountId),
								href: accountHref(l.accountId)
							})}
							block
						/>
					{/snippet}
					{#snippet actions()}
						{#if canChange(l.accountId)}
							{#if l.deposits.length > 0}
								<Button
									variant="secondary"
									popup
									onclick={(e) => {
										late = l;
										answerError = '';
										openView('deposit', e.currentTarget as HTMLElement);
									}}
								>
									Choose the deposit
								</Button>
							{/if}
							<Button
								variant="secondary"
								needsConnection
								onclick={(e) => {
									late = l;
									missedDialog?.show(e.currentTarget as HTMLElement);
								}}
							>
								Not coming
							</Button>
						{/if}
					{/snippet}
				</Prompt>
			{/each}
			{#each panel.possibleTransfers as pt (`${pt.out.id} ${pt.in.id}`)}
				{const key = $derived(`t ${pt.out.id} ${pt.in.id}`)}
				<Prompt>
					{#snippet body()}
						<p>
							Possible transfer: {formatCents(-pt.out.amountCents)} from {accountName(
								pt.out.accountId
							)} to {accountName(pt.in.accountId)}
						</p>
						<Facts facts={[formatDate(pt.out.postedOn), pt.out.description]} block />
						{#if linkError?.key === key}<p class="error" role="alert">{linkError.text}</p>{/if}
					{/snippet}
					{#snippet actions()}
						{#if canLinkTransfer(pt.out.accountId, pt.in.accountId)}
							<Button
								variant="secondary"
								needsConnection
								disabled={linkBusy !== null}
								onclick={() =>
									link(key, pt.out.id, { kind: 'transfer', inTransactionId: pt.in.id })}
							>
								{linkBusy === key ? 'Linking' : 'Link as a transfer'}
							</Button>
						{/if}
					{/snippet}
				</Prompt>
			{/each}
			{#each billPayments as pb (`${pb.transaction.id} ${pb.bill.id}`)}
				{const key = $derived(`b ${pb.transaction.id} ${pb.bill.id}`)}
				{const billId = $derived(pb.bill.id)}
				<Prompt>
					{#snippet body()}
						<p>
							Possible bill payment: {pb.transaction.description}, {formatCents(
								pb.transaction.amountCents
							)}
						</p>
						<Facts
							facts={[
								formatDate(pb.transaction.postedOn),
								{
									text: accountName(pb.transaction.accountId),
									href: accountHref(pb.transaction.accountId)
								},
								`${pb.bill.payee} bill of ${formatDate(pb.bill.date)}`
							]}
							block
						/>
						{#if linkError?.key === key}<p class="error" role="alert">{linkError.text}</p>{/if}
					{/snippet}
					{#snippet actions()}
						{#if canChange(pb.transaction.accountId) && billId != null}
							<Button
								variant="secondary"
								needsConnection
								disabled={linkBusy !== null}
								onclick={() =>
									link(key, pb.transaction.id, { kind: 'bill', groupId: pb.bill.groupId, billId })}
							>
								{linkBusy === key ? 'Linking' : 'Link to the bill'}
							</Button>
						{/if}
					{/snippet}
				</Prompt>
			{/each}
		</div>{/if}

	<Section title="Since the last finance day" id="{uid}-since">
		{const s = $derived(panel.summary)}
		{const income = $derived(moneyIn(s.inCents, panel.upcoming))}
		{#if period.periodStartOn && period.periodEndOn}
			<p class="period">{periodText(period.periodStartOn, period.periodEndOn, !!panel.upcoming)}</p>
		{/if}
		<table class="data">
			<thead>
				<tr>
					<th scope="col">Kind</th>
					<th scope="col" class="amt">Amount</th>
				</tr>
			</thead>
			<tbody>
				{@render reviewRow('in', 'In', income.cents, income.note)}
				{@render reviewRow('out', 'Out', s.outCents)}
				{@render reviewRow(
					'spending',
					'Spending Budget',
					s.spendingCents,
					budgetNote(s.spendingCents, panel.periodSpendingAmountCents)
				)}
				{@render reviewRow('bills', 'Bills', s.billsCents)}
			</tbody>
		</table>
	</Section>

	<Section title="Pay before the next finance day" id="{uid}-pay">
		{@render toPay()}
	</Section>

	{#if current && panel.lookAhead}
		<Section title="Look-ahead" id="{uid}-look" help={lookAheadHelp}>
			{#snippet actions()}
				<HelpTip label="Balance at each finance day" parts={balancesHelp}>
					{#snippet control(tip)}
						<Button
							variant="secondary"
							popup
							describedby={tip}
							onclick={(e) => lookAhead?.openBalances(e)}
						>
							Balance at each finance day
						</Button>
					{/snippet}
				</HelpTip>
			{/snippet}
			<LookAhead bind:this={lookAhead} lookAhead={panel.lookAhead} accounts={panel.accounts} />
		</Section>
	{/if}
</section>

{#snippet reviewRow(v: View, label: string, cents: number, note?: string)}
	<tr>
		<td class="desc">
			<button
				type="button"
				class="linkish"
				aria-haspopup="dialog"
				onclick={(e) => openView(v, e.currentTarget)}
			>
				{label}
			</button>{#if note}<span class="note">{note}</span>{/if}
		</td>
		<td class="amt">{formatCents(cents)}</td>
	</tr>
{/snippet}

{#snippet txTable(list: Transaction[])}
	{#if list.length === 0}
		<p class="muted">None</p>
	{:else}
		<table class="data">
			<thead>
				<tr>
					<th scope="col">Date</th>
					<th scope="col">Description</th>
					<th scope="col" class="amt">Amount</th>
				</tr>
			</thead>
			<tbody>
				{#each list as t (t.id)}
					<tr>
						<td class="date">{formatDate(t.postedOn)}</td>
						<td class="desc">
							{t.description}<span class="note">{accountName(t.accountId)}</span>
						</td>
						<td class="amt">{formatCents(t.amountCents)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	{/if}
{/snippet}

{#snippet bills()}
	{const s = $derived(panel.summary)}
	{#if s.bills.length === 0 && s.billTransactions.length === 0}
		<p class="muted">None</p>
	{:else}
		{#if s.bills.length > 0}
			<table class="data">
				<thead>
					<tr>
						<th scope="col">Date</th>
						<th scope="col">Bill</th>
						<th scope="col" class="amt">Share</th>
					</tr>
				</thead>
				<tbody>
					{#each s.bills as b, i (i)}
						<tr>
							<td class="date">{formatDate(b.bill.date)}</td>
							<td class="desc">{b.bill.payee}<span class="note">{b.bill.billTypeName}</span></td>
							<td class="amt">
								{#each flags(b.bill) as f (f)}<WordTag tag={f} before />{/each}{formatCents(
									b.shareCents
								)}
							</td>
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
		{#if s.billTransactions.length > 0}{@render txTable(s.billTransactions)}{/if}
	{/if}
{/snippet}

{#snippet toPay()}
	{#if panel.toPay.length === 0}
		<p class="muted">Nothing to pay</p>
	{:else}
		<table class="data">
			<thead>
				<tr>
					<th scope="col">Item</th>
					<th scope="col">Status</th>
					<th scope="col" class="amt">Amount</th>
				</tr>
			</thead>
			<tbody>
				{#each panel.toPay as item, i (i)}
					{#if item.kind === 'matched' && item.match && item.transaction}
						{const t = $derived(item.transaction)}
						<tr>
							<td class="desc">
								<a href={resolve('/(app)/accounts/[id]', { id: String(t.accountId) })}>
									{item.name}
								</a><span class="note">
									<Facts facts={[`Expected ${formatDate(item.on)}`, accountName(t.accountId)]} />
								</span>
							</td>
							<td>
								<!-- The list is keyed by position: a new transaction here gets a new
									MatchRow, with none of another one's state. -->
								{#key t.id}
									<MatchRow
										transactionId={t.id}
										name={item.name}
										charge={t.description}
										match={item.match}
										place="step"
										editable={canChange(t.accountId)}
										{onchanged}
									/>
								{/key}
							</td>
							<td class="amt">{formatCents(item.amountCents)}</td>
						</tr>
					{:else}
						{const status = $derived(payStatus(item))}
						<tr>
							<td class="desc">
								{#if item.kind === 'due'}
									<a
										href="{resolve('/(app)/accounts/[id]', {
											id: String(item.due?.accountId ?? item.refId)
										})}{sinceQuery(item.due?.sinceOn ?? null)}"
									>
										{item.name}
									</a>
								{:else if item.kind === 'expected' && item.transaction}
									<a
										href={resolve('/(app)/accounts/[id]', {
											id: String(item.transaction.accountId)
										})}
									>
										{item.name}
									</a>
								{:else}
									{item.name}
								{/if}<span class="note">
									<Facts
										facts={[
											dueWhen(
												{
													dueOn: item.on,
													payoff: item.due?.payoff ?? false,
													promotionName: item.due?.promotionName,
													onFinanceDay: item.due?.onFinanceDay
												},
												item.overdue
											),
											...(item.shareCents != null && item.shareCents !== item.amountCents
												? [`Your share ${formatCents(item.shareCents)}`]
												: [])
										]}
									/>
								</span>
							</td>
							<td class={{ warn: item.overdue }}>{status ?? ''}</td>
							<td class="amt">
								{#each flags(item) as f (f)}<WordTag
										tag={f}
										before
									/>{/each}{#if item.amountUnknown}<span class="muted">
										Not known yet
									</span>{:else}{formatCents(item.amountCents)}{/if}
							</td>
						</tr>
					{/if}
				{/each}
			</tbody>
		</table>
	{/if}
{/snippet}

<Popup
	bind:this={popup}
	wide={view !== null && view !== 'menu' && view !== 'settings'}
	label={view ? viewLabel[view] : 'Panel menu'}
	heading={view === 'menu' ? title : undefined}
	onclose={() => {
		view = null;
		editing = null;
	}}
>
	{#if view === 'menu'}
		<ul class="menu-list">
			<li><button type="button" onclick={() => show('settings')}>Panel settings</button></li>
			<li><button type="button" onclick={() => show('pay')}>Pay</button></li>
			<li><button type="button" onclick={() => show('history')}>History</button></li>
		</ul>
	{:else if view}
		<div class="menu-body">
			<h2 class="popup-title">{viewLabel[view]}</h2>
			{#if view === 'settings'}
				{@render settings()}
			{:else if view === 'pay'}
				{@render pay()}
			{:else if view === 'history'}
				{#if historyOpen}
					<PagedHistory fetchPage={historyPage} version={historyVersion} label="history" />
				{/if}
			{:else if view === 'confirm'}
				{#if panel.confirm.length === 0}
					<p class="muted">No balances to confirm</p>
				{:else}
					<PredictionList
						predictions={panel.confirm}
						name={predictionName}
						editable={(p) => canChange(p.accountId)}
						onchanged={confirmed}
					/>
				{/if}
			{:else if view === 'deposit' && late}
				{const l = $derived(late)}
				<p class="period">
					{l.name} of {formatDate(l.on)}
					<Facts facts={latePayFacts(l, accountName(l.accountId))} block />
				</p>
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
						{#each l.deposits as t (t.id)}
							<tr>
								<td class="date">{formatDate(t.postedOn)}</td>
								<td class="desc">{t.description}</td>
								<td class="amt">{formatCents(t.amountCents)}</td>
								<td class="act">
									<Button
										variant="secondary"
										needsConnection
										disabled={answering !== null}
										onclick={() => pickDeposit(l, t.id)}
									>
										<span aria-hidden="true">{answering === t.id ? 'Linking' : 'Link'}</span>
										<span class="visually-hidden">
											Link {t.description}, {formatDate(t.postedOn)}
										</span>
									</Button>
								</td>
							</tr>
						{/each}
					</tbody>
				</table>
				{#if answerError}<p class="error" role="alert">{answerError}</p>{/if}
			{:else if view === 'in'}
				{#if panel.upcoming && panel.upcoming.pay.length > 0}
					{@render expectedPay(panel.upcoming.pay)}
				{/if}
				{#if panel.summary.in.length > 0 || !panel.upcoming?.pay.length}
					{@render txTable(panel.summary.in)}
				{/if}
			{:else if view === 'out'}
				{@render txTable(panel.summary.out)}
			{:else if view === 'spending'}
				{@render txTable(panel.summary.spending)}
			{:else if view === 'bills'}
				{@render bills()}
			{/if}
		</div>
	{/if}
</Popup>

{#snippet expectedPay(pay: components['schemas']['LookAheadItem'][])}
	<table class="data">
		<thead>
			<tr>
				<th scope="col">Date</th>
				<th scope="col">Pay</th>
				<th scope="col" class="amt">Amount</th>
			</tr>
		</thead>
		<tbody>
			{#each pay as p, i (i)}
				<tr>
					<td class="date">{formatDate(p.on)}</td>
					<td class="desc">{p.label}<span class="note">{accountName(p.accountId)}</span></td>
					<td class="amt">
						<WordTag tag="Expected" before />{formatCents(p.amountCents)}
					</td>
				</tr>
			{/each}
		</tbody>
	</table>
{/snippet}

{#snippet settings()}
	{#if editing === 'budget'}
		<BudgetForm
			members={panel.members.map((m) => m.id)}
			spendingAmountCents={panel.spendingAmountCents}
			defaultAccountId={panel.defaultAccountId}
			{cash}
			onsaved={saved}
			oncancel={() => (editing = null)}
		/>
	{:else}
		<table class="data">
			<tbody>
				<tr>
					<th scope="row">Spending Budget</th>
					<td class="amt">
						{panel.spendingAmountCents != null
							? `${formatCents(panel.spendingAmountCents)} per period`
							: 'Not set'}
					</td>
				</tr>
				<tr>
					<th scope="row">Default paying account</th>
					<td class="amt">
						{panel.defaultAccountId != null ? accountName(panel.defaultAccountId) : 'None'}
					</td>
				</tr>
			</tbody>
		</table>
		{#if editable}
			<div class="buttons">
				<Button variant="secondary" onclick={() => (editing = 'budget')}>Edit</Button>
			</div>
		{/if}
	{/if}
{/snippet}

{#snippet pay()}
	{#if typeof editing === 'number'}
		{const ps = $derived(panel.paySources.find((x) => x.id === editing))}
		{#if ps}
			<PaySourceForm source={ps} {cash} {today} onsaved={saved} oncancel={() => (editing = null)} />
		{/if}
	{:else if editing === 'addPay'}
		<PaySourceForm {cash} {today} onsaved={saved} oncancel={() => (editing = null)} />
	{:else}
		{#if panel.paySources.length === 0}
			<p class="muted">No pay set up</p>
		{:else}
			<table class="data">
				<thead>
					<tr>
						<th scope="col">Pay</th>
						<th scope="col" class="amt">Amount</th>
						{#if editable}<th scope="col" class="act">
								<span class="visually-hidden">Actions</span>
							</th>{/if}
					</tr>
				</thead>
				<tbody>
					{#each panel.paySources as ps (ps.id)}
						<tr>
							<td class="desc">
								{ps.name}<span class="note">
									<Facts facts={[scheduleText(ps), `Into ${accountName(ps.accountId)}`]} />
								</span>
							</td>
							<td class="amt">
								<WordTag tag="Expected" before />{formatCents(ps.amountCents)}
							</td>
							{#if editable}
								<td class="act">
									<RowMenu label="Actions for {ps.name}" items={payActions(ps)} />
								</td>
							{/if}
						</tr>
					{/each}
				</tbody>
			</table>
		{/if}
		{#if editable && cash.length > 0}
			<div class="buttons">
				<Button variant="secondary" onclick={() => (editing = 'addPay')}>Add pay</Button>
			</div>
		{/if}
	{/if}
{/snippet}

<ConfirmDialog
	bind:this={removeDialog}
	title="Remove {removing?.name ?? 'pay'}?"
	confirmLabel="Remove"
	busyLabel="Removing"
	onconfirm={removePay}
>
	{#snippet body()}
		<p>The look-ahead stops counting this pay.</p>
	{/snippet}
</ConfirmDialog>

<ConfirmDialog
	bind:this={missedDialog}
	title="{late?.name ?? 'Pay'} is not coming?"
	confirmLabel="Not coming"
	busyLabel="Saving"
	onconfirm={notComing}
>
	{#snippet body()}
		<p>
			The balances stop counting the pay of {late ? formatDate(late.on) : ''}. If it arrives after
			all, myFi suggests the link.
		</p>
	{/snippet}
</ConfirmDialog>

<style>
	.panel {
		display: flex;
		flex-direction: column;
		gap: var(--space-4);
		margin-top: var(--space-4);
	}
	.prompts {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.prompts:empty {
		display: none;
	}
	.period {
		margin: 0 0 var(--space-2);
		color: var(--muted);
		font-size: var(--text-sm);
	}
	.note {
		margin-left: var(--space-2);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.muted {
		margin: 0;
		color: var(--muted);
	}
	.error {
		margin: var(--space-2) 0 0;
		color: var(--attention);
		font-size: var(--text-sm);
	}
	.warn {
		color: var(--attention);
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin-top: var(--space-3);
	}
	.linkish {
		padding: 0;
		border: 0;
		background: none;
		color: var(--text);
		font: inherit;
		font-weight: 500;
		cursor: pointer;
	}
	.linkish:hover {
		text-decoration: underline;
	}
	th[scope='row'] {
		color: var(--text);
		font-size: var(--text-sm);
		font-weight: 400;
	}
	p {
		margin: 0;
	}
</style>
