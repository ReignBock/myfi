<script lang="ts">
	import { tick, untrack } from 'svelte';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { canEdit, owedKinds } from '#lib/account.ts';
	import { activeTypes, problemErrors, validate, type FormState } from '#lib/billForm.ts';
	import {
		billChoiceText,
		billFormFromTransaction,
		billFromTransactionInput,
		linkGroups,
		linkKinds,
		transferDays,
		transferMatches,
		transferSince,
		type LinkKind
	} from '#lib/links.ts';
	import { formatCents } from '#lib/money.ts';
	import { loadMe } from '#lib/session.ts';
	import BillForm from './BillForm.svelte';
	import Button from './Button.svelte';
	import Field from './Field.svelte';
	import Skeleton from './Skeleton.svelte';
	import { formatDate } from '#lib/dates.svelte.ts';

	type Transaction = components['schemas']['Transaction'];
	type Group = components['schemas']['Group'];
	type Bill = components['schemas']['Bill'];
	type BillType = components['schemas']['BillType'];
	type Account = components['schemas']['Account'];
	type LinkInput = components['schemas']['LinkInput'];

	// Links one transaction manually: to a bill of a group the person shares
	// with the account's owner, to a card, loan or promotion the person can
	// edit as a payment, as a transfer with the matching transaction on
	// another account the person can edit, or to a split of its own. The lists
	// offer only what the person may link; the server checks again and its
	// refusal shows as it is. onlinked runs after a link.
	// With split it only adds the transaction to a split: as a split of its own,
	// chosen first, or on a bill already there.
	let {
		transaction: t,
		ownerId,
		currency,
		split = false,
		onlinked,
		oncancel
	}: {
		transaction: Transaction;
		ownerId: number;
		/** What the transaction's account is in. */
		currency: string;
		split?: boolean;
		onlinked: () => void | Promise<void>;
		oncancel: () => void;
	} = $props();

	const labels: Record<LinkKind, string> = $derived({
		bill: split ? 'Existing bill' : 'A shared bill',
		newBill: split ? 'New bill' : 'A new shared bill',
		payment: 'A payment to a card, loan or promotion',
		transfer: 'A transfer'
	});

	const uid = $props.id();
	const kinds: LinkKind[] = $derived(
		split ? ['newBill', 'bill'] : linkKinds(t.amountCents, currency)
	);
	let kind = $state<LinkKind>(untrack(() => kinds[0]!));

	// What the lists hold, loaded when a kind first needs them. null while loading.
	let groups = $state<Group[] | null>(null);
	let accounts = $state<Account[] | null>(null);
	let bills = $state<Bill[] | null>(null);
	let matches = $state<{ row: Transaction; account: Account }[] | null>(null);
	let newBill = $state<{ group: Group; types: BillType[] } | null>(null);
	let loadError = $state('');

	let groupId = $state<number | null>(null);
	let billId = $state<number | null>(null);
	let targetAccountId = $state<number | null>(null);
	let otherId = $state<number | null>(null);
	let form = $state<FormState | null>(null);

	let busy = $state(false);
	let error = $state('');
	let formErrors = $state<Record<string, string>>({});
	let formEl = $state<HTMLElement>();

	let seq = 0;

	$effect(() => {
		untrack(() => void choose(kind));
	});

	function fail(e: unknown) {
		loadError = problemText(e, 'The choices could not be loaded. Try again.');
	}

	async function loadGroups(): Promise<Group[]> {
		if (groups) return groups;
		const list = linkGroups(await call(api.GET('/groups')), ownerId);
		groups = list;
		return list;
	}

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
		loadError = '';
		error = '';
		formErrors = {};
		try {
			if (k === 'bill' || k === 'newBill') {
				const list = await loadGroups();
				if (s !== seq) return;
				const first = groupId ?? list[0]?.id ?? null;
				if (first != null) await pickGroup(first, k, s);
			} else if (k === 'payment') {
				const list = (await loadAccounts()).filter((a) => owedKinds.has(a.kind));
				if (s !== seq) return;
				targetAccountId ??= list[0]?.id ?? null;
			} else {
				if (!matches) await loadMatches(s);
			}
		} catch (e) {
			if (s === seq) fail(e);
		}
	}

	async function pickGroup(id: number, k: LinkKind = kind, s = ++seq) {
		groupId = id;
		loadError = '';
		try {
			if (k === 'bill') {
				bills = null;
				billId = null;
				const list = await unsettledBills(id);
				if (s !== seq) return;
				bills = list;
				billId = list[0]?.id ?? null;
			} else {
				newBill = null;
				form = null;
				const path = { params: { path: { groupId: id } } };
				const [group, types, me] = await Promise.all([
					call(api.GET('/groups/{groupId}', path)),
					call(api.GET('/groups/{groupId}/bill-types', path)),
					loadMe()
				]);
				if (s !== seq) return;
				newBill = { group, types };
				form = billFormFromTransaction(t, group, types, ownerId, me.today);
			}
		} catch (e) {
			if (s === seq) fail(e);
		}
	}

	// Every bill in the group's unsettled months, newest month first. The split of
	// one transaction is left out: it takes no other.
	async function unsettledBills(id: number): Promise<Bill[]> {
		const months = (
			await call(api.GET('/groups/{groupId}/months', { params: { path: { groupId: id } } }))
		).filter((m) => !m.settled);
		const views = await Promise.all(
			months.map((m) =>
				call(
					api.GET('/groups/{groupId}/months/{month}', {
						params: { path: { groupId: id, month: m.month } }
					})
				)
			)
		);
		return views.flatMap((v) => v.bills).filter((b) => b.billId != null);
	}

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
				return transferMatches(t, rows).map((row) => ({ row, account }));
			})
		);
		if (s !== seq) return;
		matches = found.flat();
		otherId = matches[0]?.row.id ?? null;
	}

	const payTargets = $derived((accounts ?? []).filter((a) => owedKinds.has(a.kind)));
	const typeChoices = $derived(
		newBill ? activeTypes(newBill.types).map((type) => ({ type, label: type.name })) : []
	);

	function linkBody(): { id: number; body: LinkInput } | null {
		switch (kind) {
			case 'bill':
				if (groupId == null || billId == null) return null;
				return { id: t.id, body: { kind: 'bill', groupId, billId } };
			case 'payment':
				if (targetAccountId == null) return null;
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

	async function link(e: SubmitEvent) {
		e.preventDefault();
		if (busy) return;
		const req = linkBody();
		if (!req) return;
		busy = true;
		error = '';
		try {
			await call(
				api.POST('/transactions/{transactionId}/links', {
					params: { path: { transactionId: req.id } },
					body: req.body
				})
			);
			await onlinked();
		} catch (err) {
			error = problemText(err, 'The transaction could not be linked. Try again.');
		} finally {
			busy = false;
		}
	}

	async function showErrors() {
		await tick();
		formEl?.querySelector<HTMLElement>('[aria-invalid="true"], .top')?.focus();
	}

	async function makeBill() {
		if (busy || !form || !newBill || groupId == null) return;
		formErrors = validate(form);
		if (Object.keys(formErrors).length > 0) {
			void showErrors();
			return;
		}
		busy = true;
		try {
			await call(
				api.POST('/transactions/{transactionId}/bills', {
					params: { path: { transactionId: t.id } },
					body: billFromTransactionInput(form, newBill.types, groupId)
				})
			);
			await onlinked();
		} catch (err) {
			formErrors =
				err instanceof ApiError && err.status === 422
					? problemErrors(err.problem)
					: { top: problemText(err, 'The bill could not be made. Try again.') };
			void showErrors();
		} finally {
			busy = false;
		}
	}

	function matchText(m: { row: Transaction; account: Account }): string {
		return `${m.account.shownName}: ${m.row.description}, ${formatDate(m.row.postedOn)}, ${formatCents(m.row.amountCents)}`;
	}
</script>

<div class="picker">
	<fieldset>
		<legend>{split ? 'Add as' : 'Link to'}</legend>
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

	{#if kind === 'bill' || kind === 'newBill'}
		{#if groups && groups.length === 0}
			<p class="muted">You share no split group with this account's owner.</p>
		{:else if groups}
			<Field label="Group">
				{#snippet input({ id })}
					<select {id} value={groupId} onchange={(e) => pickGroup(Number(e.currentTarget.value))}>
						{#each groups ?? [] as g (g.id)}
							<option value={g.id}>{g.name}</option>
						{/each}
					</select>
				{/snippet}
			</Field>
		{/if}
	{/if}

	{#if loadError}
		<p class="error" role="alert">{loadError}</p>
	{:else if kind === 'newBill'}
		{#if groups && groups.length > 0}
			{#if !form || !newBill}
				<div role="status" aria-label="Loading"><Skeleton class="line" /></div>
			{:else}
				<div bind:this={formEl}>
					<BillForm
						bind:form={() => form!, (v) => (form = v)}
						members={newBill.group.members}
						payers={newBill.group.members}
						types={typeChoices}
						errors={formErrors}
						saving={busy}
						lockedAmount="This bill's amount comes from its linked transactions."
						onsave={makeBill}
					>
						{#snippet actions()}
							<Button variant="secondary" disabled={busy} onclick={oncancel}>Cancel</Button>
						{/snippet}
					</BillForm>
				</div>
			{/if}
		{/if}
	{:else}
		<form onsubmit={link} novalidate>
			{#if kind === 'bill'}
				{#if groups && groups.length > 0}
					{#if !bills}
						<div role="status" aria-label="Loading"><Skeleton class="line" /></div>
					{:else if bills.length === 0}
						<p class="muted">This group has no bills in an unsettled month.</p>
					{:else}
						<Field label="Bill">
							{#snippet input({ id })}
								<select {id} bind:value={billId}>
									{#each bills ?? [] as b (b.id)}
										<option value={b.id}>{billChoiceText(b)}</option>
									{/each}
								</select>
							{/snippet}
						</Field>
					{/if}
				{:else if !groups}
					<div role="status" aria-label="Loading"><Skeleton class="line" /></div>
				{/if}
			{:else if kind === 'payment'}
				{#if !accounts}
					<div role="status" aria-label="Loading"><Skeleton class="line" /></div>
				{:else if payTargets.length === 0}
					<p class="muted">You can edit no card, loan or promotion to pay.</p>
				{:else}
					<Field label="Account">
						{#snippet input({ id })}
							<select {id} bind:value={targetAccountId}>
								{#each payTargets as a (a.id)}
									<option value={a.id}>{a.shownName}</option>
								{/each}
							</select>
						{/snippet}
					</Field>
				{/if}
			{:else if !matches}
				<div role="status" aria-label="Loading"><Skeleton class="line" /></div>
			{:else if matches.length === 0}
				<p class="muted">
					No account you can edit has {formatCents(-t.amountCents)} within {transferDays} days of this
					one.
				</p>
			{:else}
				<Field label="Matching transaction">
					{#snippet input({ id })}
						<select {id} bind:value={otherId}>
							{#each matches ?? [] as m (m.row.id)}
								<option value={m.row.id}>{matchText(m)}</option>
							{/each}
						</select>
					{/snippet}
				</Field>
			{/if}
			{#if error}<p class="error" role="alert">{error}</p>{/if}
			<div class="buttons">
				<Button variant="secondary" disabled={busy} onclick={oncancel}>Cancel</Button>
				<Button type="submit" needsConnection disabled={busy || !linkBody()}>
					{busy ? 'Linking' : 'Link'}
				</Button>
			</div>
		</form>
	{/if}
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
	select {
		min-height: 44px;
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
