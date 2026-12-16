<script lang="ts">
	import { tick } from 'svelte';
	import { resolve } from '$app/paths';
	import { api, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { canEdit, sinceQuery } from '#lib/account.ts';
	import {
		flags,
		panelTitle,
		payStatus,
		scheduleText,
		spendingText,
		steps
	} from '#lib/financeDayScreen.ts';
	import { formatCents } from '#lib/money.ts';
	import { shortDate } from '#lib/months.ts';
	import { cashAccounts } from '#lib/overview.ts';
	import { dueWhen } from '#lib/promoPlan.ts';
	import BudgetForm from './BudgetForm.svelte';
	import Button from './Button.svelte';
	import Card from './Card.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import LookAhead from './LookAhead.svelte';
	import MatchRow from './MatchRow.svelte';
	import PagedHistory from './PagedHistory.svelte';
	import PaySourceForm from './PaySourceForm.svelte';
	import PredictionList from './PredictionList.svelte';

	type Panel = components['schemas']['BudgetPanel'];
	type PaySource = components['schemas']['PaySource'];
	type Transaction = components['schemas']['Transaction'];
	type Prediction = components['schemas']['Prediction'];

	// One budget panel worked through a finance day, steps 1 to 4, with its
	// settings below. On a past finance day (current false) everything is
	// read-only and there is no look-ahead. Changing anything needs edit
	// rights: the settings on the whole panel (canEdit), a confirmation or a
	// link on the account it touches. onchanged reloads the finance day.
	// accountNames names the caller's accounts outside the panel, such as the
	// other half of a possible transfer. Step 3 shows a match in MatchRow.
	// History loads when it is opened.
	let {
		panel,
		period,
		current,
		selfId,
		today,
		timeZone,
		accountNames,
		onchanged
	}: {
		panel: Panel;
		period: { periodStartOn?: string; periodEndOn?: string };
		current: boolean;
		selfId: number | undefined;
		today: string;
		timeZone: string;
		accountNames: ReadonlyMap<number, string>;
		onchanged: () => Promise<void>;
	} = $props();

	const uid = $props.id();
	const title = $derived(panelTitle(panel, selfId));
	const stepList = $derived(steps(period, current));
	const cash = $derived(cashAccounts(panel.accounts));
	const names = $derived(new Map(panel.accounts.map((a) => [a.id, a.shownName] as const)));
	const editable = $derived(current && panel.canEdit);

	function accountName(id: number): string {
		return names.get(id) ?? accountNames.get(id) ?? 'another account';
	}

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

	// After Confirm removes a row, focus stays in step 1.
	let confirmHeading = $state<HTMLElement>();

	async function confirmed() {
		await onchanged();
		await tick();
		confirmHeading?.focus();
	}

	// Step 1 names each balance by its account.
	const predictionName = (p: Prediction) =>
		p.promotionId == null ? accountName(p.accountId) : `${accountName(p.accountId)}, promotion`;

	// Links from step 2: a possible transfer or bill payment, one at a time.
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

	// The settings: which form is open, if any.
	let editing = $state<'budget' | 'addPay' | number | null>(null);

	// The panel's History: shown once opened, and read again after a change.
	let historyOpen = $state(false);
	let historyVersion = $state(0);

	function historyPage(before: number | null) {
		return call(
			api.GET('/budgets/history', {
				params: {
					query: {
						members: panel.members.map((m) => m.id),
						...(before == null ? {} : { before })
					}
				}
			})
		);
	}

	async function saved() {
		editing = null;
		historyVersion++;
		await onchanged();
	}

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

<section class="panel" aria-labelledby="{uid}-title">
	<Card>
		<h2 id="{uid}-title">{title}</h2>
		<p class="meta">
			{panel.accounts.length === 0
				? 'No accounts. Your shares of split bills land here.'
				: panel.accounts.map((a) => a.shownName).join(', ')}
		</p>

		{#each stepList as step (step.n)}
			<section class="step" aria-labelledby="{uid}-step-{step.n}">
				{#if step.n === 1}
					<h3 id="{uid}-step-1" tabindex="-1" bind:this={confirmHeading}>1. {step.title}</h3>
				{:else}
					<h3 id="{uid}-step-{step.n}">{step.n}. {step.title}</h3>
				{/if}
				{#if step.note}<p class="meta">{step.note}</p>{/if}
				{#if step.n === 1}
					{@render confirm()}
				{:else if step.n === 2}
					{@render review()}
				{:else if step.n === 3}
					{@render toPay()}
				{:else if current && panel.lookAhead}
					<LookAhead lookAhead={panel.lookAhead} accounts={panel.accounts} />
				{:else if !current}
					<p><a href={resolve('/(app)/finance-day')}>Open the current finance day</a></p>
				{/if}
			</section>
		{/each}

		{@render settings()}
	</Card>
</section>

{#snippet confirm()}
	{#if panel.confirm.length === 0}
		<p class="muted">No balances to confirm.</p>
	{:else}
		<PredictionList
			predictions={panel.confirm}
			name={predictionName}
			editable={(p) => canChange(p.accountId)}
			onchanged={confirmed}
		/>
	{/if}
{/snippet}

{#snippet txList(list: Transaction[])}
	{#if list.length === 0}
		<p class="muted">None.</p>
	{:else}
		<ul class="items">
			{#each list as t (t.id)}
				<li>
					<span>
						{t.description}
						<span class="meta">{shortDate(t.postedOn)}, {accountName(t.accountId)}</span>
					</span>
					<span class="amount">{formatCents(t.amountCents)}</span>
				</li>
			{/each}
		</ul>
	{/if}
{/snippet}

{#snippet review()}
	{@const s = panel.summary}
	<ul class="totals">
		<li>
			<details>
				<summary><span>In</span><span class="amount">{formatCents(s.inCents)}</span></summary>
				{@render txList(s.in)}
			</details>
		</li>
		<li>
			<details>
				<summary><span>Out</span><span class="amount">{formatCents(s.outCents)}</span></summary>
				{@render txList(s.out)}
			</details>
		</li>
		<li>
			<details>
				<summary>
					<span>{spendingText(s.spendingCents, panel.periodSpendingAmountCents)}</span>
				</summary>
				{@render txList(s.spending)}
			</details>
		</li>
		<li>
			<details>
				<summary><span>Bills</span><span class="amount">{formatCents(s.billsCents)}</span></summary>
				{#if s.bills.length === 0 && s.billTransactions.length === 0}
					<p class="muted">None.</p>
				{:else}
					<ul class="items">
						{#each s.bills as b, i (i)}
							<li>
								<span>
									{b.bill.payee}
									<span class="meta">{b.bill.billTypeName}, {shortDate(b.bill.date)}, share</span>
								</span>
								<span class="amount">
									{formatCents(b.shareCents)}
									{#each flags(b.bill) as f (f)}<span class="tag">{f}</span>{/each}
								</span>
							</li>
						{/each}
					</ul>
					{#if s.billTransactions.length > 0}{@render txList(s.billTransactions)}{/if}
				{/if}
			</details>
		</li>
	</ul>

	{#if panel.possibleTransfers.length > 0}
		<h4>Possible transfers</h4>
		<p class="meta">They count above until they are linked as a transfer.</p>
		<ul class="items">
			{#each panel.possibleTransfers as pt (`${pt.out.id} ${pt.in.id}`)}
				{@const key = `t ${pt.out.id} ${pt.in.id}`}
				<li class="action">
					<div class="row">
						<span>
							{formatCents(-pt.out.amountCents)} from {accountName(pt.out.accountId)} to {accountName(
								pt.in.accountId
							)}
							<span class="meta">
								{pt.out.description}, {shortDate(pt.out.postedOn)}; {pt.in.description}, {shortDate(
									pt.in.postedOn
								)}
							</span>
						</span>
					</div>
					{#if canLinkTransfer(pt.out.accountId, pt.in.accountId)}
						<div class="buttons">
							<Button
								variant="secondary"
								needsConnection
								disabled={linkBusy !== null}
								onclick={() =>
									link(key, pt.out.id, { kind: 'transfer', inTransactionId: pt.in.id })}
							>
								{linkBusy === key ? 'Linking' : 'Link as a transfer'}
							</Button>
						</div>
					{/if}
					{#if linkError?.key === key}<p class="error" role="alert">{linkError.text}</p>{/if}
				</li>
			{/each}
		</ul>
	{/if}

	{#if billPayments.length > 0}
		<h4>Possible bill payments</h4>
		<p class="meta">They count as spending until they are linked to the bill.</p>
		<ul class="items">
			{#each billPayments as pb (`${pb.transaction.id} ${pb.bill.id}`)}
				{@const key = `b ${pb.transaction.id} ${pb.bill.id}`}
				{@const billId = pb.bill.id}
				<li class="action">
					<div class="row">
						<span>
							{pb.transaction.description}
							<span class="meta">
								{shortDate(pb.transaction.postedOn)}, {accountName(pb.transaction.accountId)}. Bill:
								{pb.bill.payee}, {shortDate(pb.bill.date)}
							</span>
						</span>
						<span class="amount">{formatCents(pb.transaction.amountCents)}</span>
					</div>
					{#if canChange(pb.transaction.accountId) && billId != null}
						<div class="buttons">
							<Button
								variant="secondary"
								needsConnection
								disabled={linkBusy !== null}
								onclick={() =>
									link(key, pb.transaction.id, {
										kind: 'bill',
										groupId: pb.bill.groupId,
										billId
									})}
							>
								{linkBusy === key ? 'Linking' : 'Link to the bill'}
							</Button>
						</div>
					{/if}
					{#if linkError?.key === key}<p class="error" role="alert">{linkError.text}</p>{/if}
				</li>
			{/each}
		</ul>
	{/if}
{/snippet}

{#snippet toPay()}
	{#if panel.toPay.length === 0}
		<p class="muted">Nothing to pay before the next finance day.</p>
	{:else}
		<ul class="items">
			{#each panel.toPay as item, i (i)}
				{#if item.kind === 'matched' && item.match && item.transaction}
					{@const t = item.transaction}
					<li class="action">
						<span>
							<a href={resolve('/(app)/accounts/[id]', { id: String(t.accountId) })}>
								{item.name}
							</a>
							<span class="meta">Expected {shortDate(item.on)}, {accountName(t.accountId)}</span>
						</span>
						<!-- The list is keyed by position: a new transaction here gets a new
							MatchRow, with none of another one's state. -->
						{#key t.id}
							<MatchRow
								transactionId={t.id}
								name={item.name}
								match={item.match}
								place="step"
								editable={canChange(t.accountId)}
								{onchanged}
							/>
						{/key}
					</li>
				{:else}
					{@const status = payStatus(item)}
					<li>
						<span>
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
							{/if}
							<span class="meta">
								{dueWhen(
									{
										dueOn: item.on,
										payoff: item.due?.payoff ?? false,
										promotionName: item.due?.promotionName
									},
									item.overdue
								)}{#if item.shareCents != null && item.shareCents !== item.amountCents}, share {formatCents(
										item.shareCents
									)}{/if}
							</span>
						</span>
						<span class="amount">
							{formatCents(item.amountCents)}
							{#each flags(item) as f (f)}<span class="tag">{f}</span>{/each}
							{#if status}<span class="meta" class:warn={item.overdue}>{status}</span>{/if}
						</span>
					</li>
				{/if}
			{/each}
		</ul>
	{/if}
{/snippet}

{#snippet settings()}
	<section class="step" aria-labelledby="{uid}-settings">
		<h3 id="{uid}-settings">Panel settings</h3>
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
			<ul class="items">
				<li>
					<span>Spending amount</span>
					<span class="amount">
						{panel.spendingAmountCents != null
							? `${formatCents(panel.spendingAmountCents)} per period`
							: 'Not set'}
					</span>
				</li>
				<li>
					<span>Default paying account</span>
					<span class="amount">
						{panel.defaultAccountId != null ? accountName(panel.defaultAccountId) : 'None'}
					</span>
				</li>
			</ul>
			{#if editable}
				<div class="buttons">
					<Button variant="secondary" onclick={() => (editing = 'budget')}>Edit</Button>
				</div>
			{/if}
		{/if}

		<h4>Pay</h4>
		{#if panel.paySources.length === 0}
			<p class="muted">No pay set up.</p>
		{:else}
			<ul class="items">
				{#each panel.paySources as ps (ps.id)}
					<li class="action">
						{#if editing === ps.id}
							<PaySourceForm
								source={ps}
								{cash}
								{today}
								onsaved={saved}
								oncancel={() => (editing = null)}
							/>
						{:else}
							<div class="row">
								<span>
									{ps.name}
									<span class="meta">
										{scheduleText(ps)}, into {accountName(ps.accountId)}
									</span>
								</span>
								<span class="amount">
									{formatCents(ps.amountCents)}<span class="tag">Expected</span>
								</span>
							</div>
							{#if editable}
								<div class="buttons">
									<Button variant="secondary" onclick={() => (editing = ps.id)}>
										Edit {ps.name}
									</Button>
									<Button
										variant="secondary"
										needsConnection
										onclick={(e) => {
											removing = ps;
											removeDialog?.show(e.currentTarget as HTMLElement);
										}}
									>
										Remove {ps.name}
									</Button>
								</div>
							{/if}
						{/if}
					</li>
				{/each}
			</ul>
		{/if}
		{#if editable && cash.length > 0}
			{#if editing === 'addPay'}
				<PaySourceForm {cash} {today} onsaved={saved} oncancel={() => (editing = null)} />
			{:else}
				<div class="buttons">
					<Button variant="secondary" onclick={() => (editing = 'addPay')}>Add pay</Button>
				</div>
			{/if}
		{/if}

		<details
			class="history"
			ontoggle={(e) => {
				if (e.currentTarget.open) historyOpen = true;
			}}
		>
			<summary>History</summary>
			{#if historyOpen}
				<PagedHistory
					fetchPage={historyPage}
					{timeZone}
					version={historyVersion}
					label="history"
					level={4}
				/>
			{/if}
		</details>
	</section>

	<ConfirmDialog
		bind:this={removeDialog}
		title="Remove {removing?.name ?? 'pay'}?"
		confirmLabel="Remove"
		busyLabel="Removing"
		onconfirm={removePay}
	>
		{#snippet body()}
			<p>The look-ahead stops counting this pay. The change is kept in the panel's history.</p>
		{/snippet}
	</ConfirmDialog>
{/snippet}

<style>
	p {
		margin: 0;
	}
	h2 {
		font-size: var(--text-md);
	}
	h3 {
		margin-bottom: var(--space-1);
		font-size: var(--text-sm);
	}
	h4 {
		margin: var(--space-3) 0 var(--space-1);
		color: var(--muted);
		font-size: var(--text-xs);
	}
	.step {
		margin-top: var(--space-3);
		padding-top: var(--space-3);
		border-top: 1px solid var(--border);
	}
	.muted,
	.meta {
		color: var(--muted);
	}
	.meta {
		display: block;
		font-size: var(--text-xs);
		font-weight: 400;
	}
	.warn {
		color: var(--attention);
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.items > li,
	.row {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-3);
	}
	.items > li {
		padding: var(--space-2) 0;
	}
	.items > li.action {
		flex-direction: column;
		align-items: stretch;
		gap: var(--space-2);
	}
	.items > li + li,
	.totals > li + li {
		border-top: 1px solid var(--border);
	}
	summary {
		display: flex;
		justify-content: space-between;
		gap: var(--space-3);
		padding: var(--space-2) 0;
		cursor: pointer;
	}
	.history {
		margin-top: var(--space-3);
		border-top: 1px solid var(--border);
	}
	details .items {
		padding-left: var(--space-3);
		font-size: var(--text-sm);
	}
	.amount {
		text-align: right;
		white-space: nowrap;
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
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
	.error {
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
