<script lang="ts">
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import { tick, untrack } from 'svelte';
	import { get } from 'svelte/store';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { page } from '$app/state';
	import { api, ApiError, call } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		activeTypes,
		centsToInput,
		problemErrors,
		splitChanged,
		toInput,
		typePortions,
		validate,
		type FormState,
		type PortionText
	} from '#lib/billForm.ts';
	import BillForm from '#lib/components/BillForm.svelte';
	import Button from '#lib/components/Button.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import Page from '#lib/components/Page.svelte';
	import Section from '#lib/components/Section.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import AutoConfirmSwitch from '#lib/components/AutoConfirmSwitch.svelte';
	import BillTransactions from '#lib/components/BillTransactions.svelte';
	import { formatBp, formatCents } from '#lib/money.ts';
	import { formatDate } from '#lib/dates.svelte.ts';
	import { isMonth, monthName } from '#lib/months.ts';
	import { loadMe } from '#lib/session.ts';
	import { online } from '#lib/offline.ts';

	type Bill = components['schemas']['Bill'];
	type BillType = components['schemas']['BillType'];
	type Group = components['schemas']['Group'];
	type MonthView = components['schemas']['MonthView'];
	type Person = components['schemas']['Person'];
	type RecurringBill = components['schemas']['RecurringBill'];

	// The bill comes from its month: the address names the bill, ?group= its
	// group, and ?month= its month when the link knows it.
	const billId = $derived(Number(page.params.id));
	const groupId = $derived(Number(page.url.searchParams.get('group')));
	const monthParam = $derived(page.url.searchParams.get('month'));

	type Loaded = {
		group: Group;
		types: BillType[];
		view: MonthView;
		bill: Bill;
		recurring: RecurringBill[] | null;
	};

	let loaded = $state<Loaded | null>(null);
	let form = $state<FormState | null>(null);
	let status = $state<'loading' | 'ready' | 'failed' | 'missing'>('loading');
	// The error of the last failed load, or null.
	let failure = $state<unknown>(null);
	let saving = $state(false);
	let errors = $state<Record<string, string>>({});
	let formEl = $state<HTMLElement>();
	// After an actual that differs from the expected amount: offer it as the
	// recurring bill's new expected amount.
	let offer = $state<{ cents: number; month: string; recurringBillId: number } | null>(null);
	let offerBusy = $state(false);
	let offerFailed = $state(false);
	let offerHeading = $state<HTMLElement>();

	let seq = 0;

	$effect(() => {
		const args = [billId, groupId, monthParam] as const;
		untrack(() => void load(...args));
	});

	function gone(e: unknown): boolean {
		return e instanceof ApiError && (e.status === 403 || e.status === 404);
	}

	async function load(id: number, gid: number, m: string | null) {
		const s = ++seq;
		status = 'loading';
		loaded = null;
		form = null;
		offer = null;
		errors = {};
		if (!Number.isInteger(id) || !Number.isInteger(gid) || gid < 1 || (m !== null && !isMonth(m))) {
			status = 'missing';
			return;
		}
		try {
			const path = { groupId: gid };
			const month =
				m ??
				(
					await call(
						api.GET('/groups/{groupId}/bills/{billId}', {
							params: { path: { ...path, billId: id } }
						})
					)
				).month;
			if (s !== seq) return;
			const [me, group, types, view] = await Promise.all([
				loadMe(),
				call(api.GET('/groups/{groupId}', { params: { path } })),
				call(api.GET('/groups/{groupId}/bill-types', { params: { path } })),
				call(api.GET('/groups/{groupId}/months/{month}', { params: { path: { ...path, month } } }))
			]);
			if (s !== seq) return;
			const listed = view.bills.find((b) => b.id === id);
			if (!listed) {
				status = 'missing';
				return;
			}
			// The bill on its own lists its linked transactions. Offline, a bill
			// never opened before has no saved answer: the month's copy shows,
			// without its links, and every save is disabled anyway.
			const bill = await call(
				api.GET('/groups/{groupId}/bills/{billId}', { params: { path: { ...path, billId: id } } })
			).catch((e: unknown) => {
				if (!get(online)) return listed;
				throw e;
			});
			if (s !== seq) return;
			let recurring: RecurringBill[] | null = null;
			if (bill.recurringBillId != null && !view.settled) {
				recurring = await call(
					api.GET('/groups/{groupId}/recurring-bills', { params: { path } })
				).catch(() => null);
				if (s !== seq) return;
			}
			loaded = { group, types, view, bill, recurring };
			form = formFor(bill, group, view, types, me.today);
			status = 'ready';
		} catch (e) {
			if (s !== seq) return;
			failure = e;
			status = gone(e) ? 'missing' : 'failed';
		}
	}

	// The bill's own split names current members first, then anyone who left the
	// group but keeps a share: their rows are read-only, so the total stays 100%.
	function formFor(
		bill: Bill,
		group: Group,
		view: MonthView,
		types: BillType[],
		today: string
	): FormState {
		const type = types.find((t) => t.id === bill.billTypeId);
		const bp = (id: number) => bill.portions.find((p) => p.personId === id)?.bp ?? 0;
		const memberIds = new Set(group.members.map((m) => m.id));
		const former = bill.portions.filter((p) => p.bp > 0 && !memberIds.has(p.personId));
		const changed = splitChanged(bill.portions, type) || former.length > 0;
		const own: PortionText[] = [
			...group.members.map((m) => ({ personId: m.id, percent: formatBp(bp(m.id)).slice(0, -1) })),
			...former.map((p) => ({
				personId: p.personId,
				percent: formatBp(p.bp).slice(0, -1),
				former: view.people.find((x) => x.id === p.personId)?.name ?? 'Someone'
			}))
		];
		return {
			amount: bill.actualCents != null ? centsToInput(bill.actualCents) : '',
			payee: bill.payee,
			billTypeId: bill.billTypeId,
			payerId: bill.payerId,
			date: bill.date,
			comment: bill.comment,
			overrideSplit: changed,
			portions: changed || !type ? own : typePortions(type, group.members),
			today,
			amountOptional: bill.expectedCents != null,
			originalDate: bill.date,
			originalTypeId: bill.billTypeId,
			ownPortions: bill.portions
		};
	}

	const people = $derived(new Map((loaded?.view.people ?? []).map((p) => [p.id, p])));

	// Active types, plus the bill's own type when it is archived: it may stay.
	const typeChoices = $derived.by(() => {
		if (!loaded) return [];
		const list = activeTypes(loaded.types).map((t) => ({ type: t, label: t.name }));
		const own = loaded.types.find((t) => t.id === loaded!.bill.billTypeId);
		if (own?.archived) list.push({ type: own, label: `${own.name} (archived)` });
		return list;
	});

	// Members, plus a former member who paid this bill.
	const payers = $derived.by((): Person[] => {
		if (!loaded) return [];
		const list = [...loaded.group.members];
		const payer = people.get(loaded.bill.payerId);
		if (payer && !list.some((p) => p.id === payer.id)) list.push(payer);
		return list;
	});

	async function showErrors() {
		await tick();
		formEl?.querySelector<HTMLElement>('[aria-invalid="true"], .top')?.focus();
	}

	// Whether to offer the actual as the recurring bill's expected amount.
	function offers(saved: Bill, before: Bill): boolean {
		const actual = saved.actualCents;
		if (saved.recurringBillId == null || saved.expectedCents == null || actual == null)
			return false;
		if (actual === saved.expectedCents || actual === before.actualCents) return false;
		const list = loaded?.recurring;
		if (!list) return true;
		const r = list.find((x) => x.id === saved.recurringBillId);
		return !!r && !r.stopped && r.expectedCents !== actual;
	}

	async function save() {
		if (saving || !form || !loaded) return;
		errors = validate(form);
		if (Object.keys(errors).length > 0) {
			void showErrors();
			return;
		}
		saving = true;
		const before = loaded.bill;
		try {
			const saved = await call(
				api.PUT('/groups/{groupId}/bills/{billId}', {
					params: { path: { groupId, billId: before.id } },
					body: toInput(form, loaded.types)
				})
			);
			if (offers(saved, before)) {
				offer = {
					cents: saved.actualCents!,
					month: saved.month,
					recurringBillId: saved.recurringBillId!
				};
				await tick();
				offerHeading?.focus();
				return;
			}
			await goto(resolve(`/(app)/splits?group=${groupId}&month=${saved.month}`));
		} catch (e) {
			if (e instanceof ApiError && e.status === 422) {
				errors = problemErrors(e.problem);
				void showErrors();
			} else if (e instanceof ApiError && e.status === 409) {
				// The month was settled meanwhile. The reload shows the settled view,
				// and its notice says why the bill cannot change.
				await load(billId, groupId, monthParam);
			} else if (gone(e)) {
				status = 'missing';
			} else {
				errors = { top: 'The bill could not be saved. Try again.' };
				void showErrors();
			}
		} finally {
			saving = false;
		}
	}

	async function acceptOffer() {
		if (offerBusy || !offer) return;
		offerBusy = true;
		offerFailed = false;
		const o = offer;
		try {
			const path = { groupId };
			const list = await call(api.GET('/groups/{groupId}/recurring-bills', { params: { path } }));
			const r = list.find((x) => x.id === o.recurringBillId);
			if (!r) throw new Error('The recurring bill is gone.');
			await call(
				api.PUT('/groups/{groupId}/recurring-bills/{recurringBillId}', {
					params: { path: { groupId, recurringBillId: r.id } },
					body: {
						billTypeId: r.billTypeId,
						payee: r.payee,
						payerId: r.payerId,
						expectedCents: o.cents,
						dayOfMonth: r.dayOfMonth,
						startMonth: r.startMonth
					}
				})
			);
			await goto(resolve(`/(app)/splits?group=${groupId}&month=${o.month}`));
		} catch {
			offerFailed = true;
		} finally {
			offerBusy = false;
		}
	}

	// Delete asks first, in a dialog.
	let deleteDialog = $state<ConfirmDialog>();
	// What to do once the dialog has closed: move on to Splits, or reload the
	// bill. Either one removes the dialog, so it waits for the close.
	let afterDelete: (() => void) | null = null;

	function deleteClosed() {
		const next = afterDelete;
		afterDelete = null;
		next?.();
	}

	async function confirmDelete(): Promise<string | void> {
		if (!loaded) return;
		const b = loaded.bill;
		const splits = resolve(`/(app)/splits?group=${groupId}&month=${b.month}`);
		try {
			await call(
				api.DELETE('/groups/{groupId}/bills/{billId}', {
					params: { path: { groupId, billId: b.id } }
				})
			);
			afterDelete = () => void goto(splits);
		} catch (e) {
			if (gone(e)) {
				// Already deleted: the result is the same.
				afterDelete = () => void goto(splits);
			} else if (e instanceof ApiError && e.status === 409) {
				// The month was settled meanwhile: the reload shows it read-only.
				afterDelete = () => void load(billId, groupId, monthParam);
			} else {
				return 'The bill could not be deleted. Try again.';
			}
		}
	}

	// While a bill has linked transactions its actual amount is their total.
	const linkedAmount = "This bill's amount comes from its linked transactions.";

	// After an unlink: the bill and its links again. A bill made from the
	// transaction is deleted with its link, so the person moves on to Splits.
	async function reloadBill() {
		const splits = splitsHref;
		await load(billId, groupId, monthParam);
		if (status === 'missing') await goto(splits);
	}

	function nameOf(id: number): string {
		return people.get(id)?.name ?? 'Someone';
	}

	const title = $derived.by(() => {
		if (status !== 'ready' || !loaded) return 'Bill';
		if (loaded.view.settled || offer) return loaded.bill.payee;
		return 'Edit bill';
	});

	// Where the person goes back to: the bill's month on Splits.
	const splitsHref = $derived(
		loaded
			? resolve(`/(app)/splits?group=${groupId}&month=${loaded.view.month}`)
			: Number.isInteger(groupId) && groupId > 0
				? resolve(`/(app)/splits?group=${groupId}`)
				: resolve('/(app)/splits')
	);
</script>

<Page {title} actions={status === 'ready' && loaded && !offer ? back : undefined}>
	{#if status === 'loading'}
		<div class="stack" role="status" aria-label="Loading">
			{#each [1, 2, 3, 4, 5] as n (n)}
				<Skeleton class="sk-field" />
			{/each}
			<Skeleton class="sk-button" />
		</div>
	{:else if status === 'failed'}
		<LoadFailed
			text="This bill could not be loaded."
			error={failure}
			onretry={() => load(billId, groupId, monthParam)}
		/>
	{:else if status === 'missing' || !loaded || !form}
		<p class="lead">This bill could not be found.</p>
		<p><ButtonLink variant="secondary" href={splitsHref}>Go to Splits</ButtonLink></p>
	{:else if loaded.view.settled}
		{const b = $derived(loaded.bill)}
		<p class="notice">
			{monthName(loaded.view.month)} is settled. Reopen it in History to change this bill.
		</p>
		<Section title="Details" id="bill-details-title">
			<dl>
				{#if b.actualCents != null}
					<dt>Amount</dt>
					<dd>{formatCents(b.actualCents)}</dd>
				{/if}
				{#if b.expectedCents != null}
					<dt>Expected</dt>
					<dd>{formatCents(b.expectedCents)}</dd>
				{/if}
				<dt>Bill type</dt>
				<dd>{b.billTypeName}</dd>
				<dt>Paid by</dt>
				<dd>{nameOf(b.payerId)}</dd>
				<dt>Date</dt>
				<dd>{formatDate(b.date)}</dd>
				<dt>Split</dt>
				<dd>{b.portions.map((p) => `${nameOf(p.personId)} ${formatBp(p.bp)}`).join(', ')}</dd>
				{#if b.comment}
					<dt>Comment</dt>
					<dd>{b.comment}</dd>
				{/if}
			</dl>
		</Section>
		{#if b.links?.length}
			<BillTransactions links={b.links} settled onchanged={reloadBill} />
		{/if}
		{#if b.recurringBillId != null}
			<AutoConfirmSwitch
				targetKind="recurring"
				targetId={b.recurringBillId}
				noun="this recurring bill"
			/>
		{/if}
	{:else if offer}
		<h2 tabindex="-1" bind:this={offerHeading}>
			Use {formatCents(offer.cents)} as the expected amount from now on?
		</h2>
		<p class="muted">The bill is saved. Bills already made keep their expected amounts.</p>
		{#if offerFailed}
			<p class="error" role="alert">The expected amount could not be changed. Try again.</p>
		{/if}
		<div class="buttons">
			<Button
				variant="secondary"
				disabled={offerBusy}
				onclick={() => goto(resolve(`/(app)/splits?group=${groupId}&month=${offer!.month}`))}
			>
				No
			</Button>
			<Button needsConnection disabled={offerBusy} onclick={acceptOffer}>
				{offerBusy ? 'Saving' : 'Yes'}
			</Button>
		</div>
	{:else}
		<div class="narrow" bind:this={formEl}>
			<BillForm
				bind:form={() => form!, (v) => (form = v)}
				members={loaded.group.members}
				{payers}
				types={typeChoices}
				{errors}
				{saving}
				amountLabel={loaded.bill.expectedCents != null ? 'Actual amount' : 'Amount'}
				expected={loaded.bill.expectedCents}
				lockedAmount={loaded.bill.links?.length ? linkedAmount : undefined}
				onsave={save}
			>
				{#snippet actions()}
					<Button
						variant="secondary"
						needsConnection
						disabled={saving}
						onclick={(e) => deleteDialog?.show(e.currentTarget as HTMLElement)}
					>
						Delete
					</Button>
				{/snippet}
			</BillForm>
		</div>
		{#if loaded.bill.links?.length}
			<BillTransactions links={loaded.bill.links} settled={false} onchanged={reloadBill} />
		{/if}
		{#if loaded.bill.recurringBillId != null}
			<AutoConfirmSwitch
				targetKind="recurring"
				targetId={loaded.bill.recurringBillId}
				noun="this recurring bill"
			/>
		{/if}

		<ConfirmDialog
			bind:this={deleteDialog}
			title="Delete this bill?"
			confirmLabel="Delete"
			busyLabel="Deleting"
			onconfirm={confirmDelete}
			onclose={deleteClosed}
		>
			{#snippet body()}
				<p>
					{loaded!.bill.payee}
					{loaded!.bill.actualCents != null ? formatCents(loaded!.bill.actualCents) : ''} leaves
					{monthName(loaded!.bill.month)}. The change history keeps a record of it.
				</p>
			{/snippet}
		</ConfirmDialog>
	{/if}
</Page>

{#snippet back()}
	{#if loaded}
		<ButtonLink variant="secondary" href={splitsHref}>
			Back to {monthName(loaded.view.month)}
		</ButtonLink>
	{/if}
{/snippet}

<style>
	h2 {
		font-size: var(--text-md);
		font-weight: 600;
	}
	h2:focus {
		outline: none;
	}
	p {
		margin: 0;
	}
	.lead {
		margin-bottom: var(--space-3);
	}
	.muted {
		margin-top: var(--space-2);
		color: var(--muted);
	}
	.notice {
		margin-bottom: var(--space-3);
		padding-left: var(--space-2);
		border-left: 2px solid var(--attention);
	}
	.error {
		margin-top: var(--space-3);
		color: var(--attention);
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-3);
	}
	.stack :global(.sk-field) {
		height: 64px;
	}
	.stack :global(.sk-button) {
		height: 44px;
	}
	dl {
		display: grid;
		grid-template-columns: auto 1fr;
		gap: var(--space-2) var(--space-3);
		margin: 0;
	}
	dt {
		color: var(--muted);
		font-size: var(--text-xs);
	}
	dd {
		margin: 0;
	}
	.buttons {
		display: flex;
		gap: var(--space-2);
		margin-top: var(--space-3);
	}
	.narrow {
		padding-bottom: var(--space-4);
	}
	.narrow + :global(.section) {
		border-top: 1px solid var(--border);
	}
	@media (min-width: 768px) {
		.stack,
		.narrow,
		.buttons,
		dl {
			max-width: 480px;
		}
	}
</style>
