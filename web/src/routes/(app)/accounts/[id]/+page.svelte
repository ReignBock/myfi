<script lang="ts">
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { loanTabs } from '#lib/accountFigures.ts';
	import Page from '#lib/components/Page.svelte';
	import Prompt from '#lib/components/Prompt.svelte';
	import { currentTab } from '#lib/tabs.ts';
	import LoanView from './LoanView.svelte';
	import { resolve } from '$app/paths';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { canEdit, dueNote, entryTarget, owedKinds, sinceQuery } from '#lib/account.ts';
	import AccountHistory from '#lib/components/AccountHistory.svelte';
	import AutoConfirmSwitch from '#lib/components/AutoConfirmSwitch.svelte';
	import Button from '#lib/components/Button.svelte';
	import Card from '#lib/components/Card.svelte';
	import Popup from '#lib/components/Popup.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import DetailsForm from '#lib/components/DetailsForm.svelte';
	import EscrowEditor from '#lib/components/EscrowEditor.svelte';
	import EntryForm from '#lib/components/EntryForm.svelte';
	import Field from '#lib/components/Field.svelte';
	import InterestChart from '#lib/components/InterestChart.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import PredictionCard from '#lib/components/PredictionCard.svelte';
	import PromoPlanCard from '#lib/components/PromoPlanCard.svelte';
	import SavingsRate from '#lib/components/SavingsRate.svelte';
	import ShareForm from '#lib/components/ShareForm.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import TransactionList from '#lib/components/TransactionList.svelte';
	import { exactDollars } from '#lib/expectedMatch.ts';
	import { centsToInput } from '#lib/billForm.ts';
	import { formatCents, parseDollars } from '#lib/money.ts';
	import { countText, transactionCount } from '#lib/suggestions.ts';
	import { monthName } from '#lib/months.ts';
	import { balanceText, dueKey, dueStatus, formatMoney, kindLabel } from '#lib/overview.ts';
	import { canMarkHandled, dueWhen } from '#lib/promoPlan.ts';
	import { checkReasonText, pickText } from '#lib/savings.ts';
	import { loadMe } from '#lib/session.ts';
	import { formatDate, formatDateTime } from '#lib/dates.svelte.ts';

	type Account = components['schemas']['Account'];
	type Kind = components['schemas']['AccountKind'];
	type Details = components['schemas']['AccountDetails'];
	type Due = components['schemas']['Due'];
	type EntryInput = components['schemas']['EntryInput'];
	type PaymentLink = components['schemas']['PaymentLink'];
	type Prediction = components['schemas']['Prediction'];
	type Promotion = components['schemas']['Promotion'];
	type PromoPlan = components['schemas']['PromoPlan'];
	type Loan = components['schemas']['Loan'];
	type Savings = components['schemas']['Savings'];
	type Transaction = components['schemas']['Transaction'];

	// One account: its balance, amounts due with their coverage, payments,
	// predictions with Confirm and Adjust, details, transactions, and for the
	// owner sharing and removal. Controls show only with the rights to use
	// them: edit rights change the account, the owner also shares, confirms
	// the kind, hides and removes it.

	let {
		data
	}: {
		data: {
			id: number;
			since: string | null;
			rateForm: { rate: string; from: string; hint: string } | null;
		};
	} = $props();

	type Loaded = {
		account: Account;
		details: Details | undefined;
		promotions: Promotion[];
		due: Due[];
		payments: PaymentLink[];
		predictions: Prediction[];
		plans: PromoPlan[];
		/** A loan with details: its summary, or the error that kept it from loading. */
		loan: Loan | undefined;
		loanError: unknown;
	};

	let loaded = $state<Loaded | null>(null);
	let status = $state<'loading' | 'ready' | 'failed' | 'missing'>('loading');
	let failure = $state<unknown>(null);
	let today = $state('');
	let selfId = $state<number | undefined>(undefined);
	let list = $state<TransactionList>();
	// Each load of the page loads the history again.
	let historyVersion = $state(0);

	let seq = 0;

	$effect(() => {
		const id = data.id;
		untrack(() => void load(id));
	});

	$effect(() => {
		void loadMe()
			.then((me) => {
				today = me.today;
				selfId = me.person?.id;
			})
			.catch(() => {
				// Today then defaults to nothing and times show in the device's time zone.
			});
	});

	function gone(e: unknown): boolean {
		return e instanceof ApiError && (e.status === 403 || e.status === 404);
	}

	// A quiet load keeps what the page shows while it runs and when it fails.
	async function load(id: number, quiet = false) {
		const s = ++seq;
		if (!quiet) {
			status = 'loading';
			loaded = null;
			failure = null;
			savings = null;
			savingsFailure = null;
			savingsYear = undefined;
		}
		if (!Number.isInteger(id) || id < 1) {
			status = 'missing';
			return;
		}
		try {
			const path = { params: { path: { accountId: id } } };
			const account = await call(api.GET('/accounts/{accountId}', path));
			const owed = owedKinds.has(account.kind);
			const none = <T,>(): Promise<T[]> => Promise.resolve([]);
			const promos = account.kind === 'card' || account.kind === 'promotion';
			const [details, promotions, due, payments, predictions, plans] = await Promise.all([
				owed
					? call(api.GET('/accounts/{accountId}/details', path)).then((d) => d.details)
					: Promise.resolve(undefined),
				account.kind === 'card'
					? call(api.GET('/accounts/{accountId}/promotions', path))
					: none<Promotion>(),
				owed ? call(api.GET('/accounts/{accountId}/due', path)) : none<Due>(),
				owed ? call(api.GET('/accounts/{accountId}/payments', path)) : none<PaymentLink>(),
				owed ? call(api.GET('/accounts/{accountId}/predictions', path)) : none<Prediction>(),
				promos ? call(api.GET('/accounts/{accountId}/promotion-plans', path)) : none<PromoPlan>()
			]);
			// The loan summary needs the details. A failure shows in the loan
			// cards only, so the rest of the page still works.
			let loan: Loan | undefined;
			let loanError: unknown = null;
			if (account.kind === 'loan' && details) {
				try {
					loan = await call(api.GET('/accounts/{accountId}/loan', path));
				} catch (e) {
					loanError = e;
				}
			}
			if (s !== seq) return;
			if (account.kind === 'savings') void loadSavings(id, savingsYear, quiet);
			loaded = {
				account,
				details,
				promotions,
				due,
				payments,
				predictions,
				plans,
				loan,
				loanError
			};
			historyVersion++;
			if (canEdit(account.rights)) void loadSuggestions(id, s);
			else suggestions = 0;
			status = 'ready';
		} catch (e) {
			if (s !== seq || quiet) return;
			failure = e;
			status = gone(e) ? 'missing' : 'failed';
		}
	}

	// A reload also counts the suggestions again: a link may have used some.
	const reload = () => load(data.id, true);

	// A savings account's rate, interest pick, interest earned for one year,
	// and rate check. It loads apart from the account, so a failure shows in
	// the savings cards only. A quiet load keeps what shows while it runs.
	let savings = $state<Savings | null>(null);
	let savingsFailure = $state<unknown>(null);
	let savingsYear = $state<number | undefined>(undefined);
	let savingsSeq = 0;

	async function loadSavings(id: number, year: number | undefined, quiet = false) {
		const s = ++savingsSeq;
		if (!quiet) {
			savings = null;
			savingsFailure = null;
		}
		try {
			const query = year != null ? { year } : {};
			const got = await call(
				api.GET('/accounts/{accountId}/savings', { params: { path: { accountId: id }, query } })
			);
			if (s !== savingsSeq) return;
			savings = got;
			savingsFailure = null;
		} catch (e) {
			if (s === savingsSeq && !quiet) savingsFailure = e;
		}
	}

	function showYear(year: number) {
		savingsYear = year;
		void loadSavings(data.id, year);
	}

	// After a savings change the rate history and the account history change.
	async function savingsSaved() {
		await Promise.all([loadSavings(data.id, savingsYear, true), list?.reload()]);
		historyVersion++;
	}

	// The first deposit marked as interest on a synced savings account with
	// no interest pick offers to pick it, so myFi counts deposits with the
	// same words as interest from then on. Asked once per visit.
	let trackDialog = $state<ConfirmDialog>();
	let trackCandidate = $state<Transaction | null>(null);
	let trackAsked = false;
	function offerTracking(t: Transaction) {
		if (trackAsked || !account || account.manual || !editable || !savings || savings.pick) return;
		trackAsked = true;
		trackCandidate = t;
		void trackDialog?.show();
	}
	async function track(): Promise<string | void> {
		if (!trackCandidate) return;
		try {
			await call(
				api.PUT('/accounts/{accountId}/interest-pick', {
					params: { path: { accountId: data.id } },
					body: { transactionId: trackCandidate.id }
				})
			);
		} catch (e) {
			return problemText(e, 'Tracking could not be turned on. Try again.');
		}
		await savingsSaved();
	}

	// Stop tracking, in Settings, clears the pick. Marks stay.
	let untrackBusy = $state(false);
	let untrackError = $state('');
	async function stopTracking() {
		if (untrackBusy) return;
		untrackBusy = true;
		untrackError = '';
		try {
			await call(
				api.DELETE('/accounts/{accountId}/interest-pick', {
					params: { path: { accountId: data.id } }
				})
			);
			await savingsSaved();
		} catch (e) {
			untrackError = problemText(e, 'Tracking could not be stopped. Try again.');
		} finally {
			untrackBusy = false;
		}
	}

	const loan = $derived(loaded?.loan);

	// How many of this account's transactions wait in the suggestions. Only
	// people with edit rights get suggestions.
	let suggestions = $state(0);

	async function loadSuggestions(id: number, s: number) {
		try {
			const list = await call(api.GET('/suggestions'));
			if (s === seq) suggestions = transactionCount(list.filter((x) => x.accountId === id));
		} catch {
			// The link stays hidden; the suggestions screen shows its own errors.
		}
	}

	const account = $derived(loaded?.account);
	const editable = $derived(!!account && canEdit(account.rights));
	const owner = $derived(account?.rights === 'owner');
	const promotionNames = $derived(
		new Map((loaded?.promotions ?? []).map((p) => [p.id, p.name] as const))
	);
	const showPredictions = $derived(
		!!loaded &&
			(loaded.predictions.length > 0 ||
				(loaded.account.manual && owedKinds.has(loaded.account.kind)))
	);

	function whoShared(a: Account): string {
		if (a.rights === 'owner') return '';
		return `Shared by ${a.ownerName}, ${a.rights === 'edit' ? 'you can edit' : 'view only'}`;
	}

	// The kind myFi guessed for a synced account, until the owner confirms it.
	let kindChoice = $derived<Kind>(account?.kind ?? 'checking');
	let kindBusy = $state(false);
	let kindError = $state('');

	async function patch(body: components['schemas']['AccountUpdate']): Promise<string | void> {
		try {
			const a = await call(
				api.PATCH('/accounts/{accountId}', { params: { path: { accountId: data.id } }, body })
			);
			if (loaded && a.kind === loaded.account.kind) loaded.account = a;
			else await reload();
		} catch (e) {
			return problemText(e, 'The account could not be changed. Try again.');
		}
	}

	async function setKind(kind: Kind) {
		if (kindBusy) return;
		kindBusy = true;
		kindError = (await patch({ kind })) ?? '';
		kindBusy = false;
	}

	// The name people in myFi give the account.
	let nameText = $derived(account?.displayName ?? '');
	let nameBusy = $state(false);
	let nameMessage = $state('');
	let nameError = $state('');

	async function rename(e: SubmitEvent) {
		e.preventDefault();
		if (nameBusy) return;
		nameBusy = true;
		nameMessage = '';
		nameError = (await patch({ displayName: nameText })) ?? '';
		if (!nameError) nameMessage = 'Name saved.';
		nameBusy = false;
	}

	let hideBusy = $state(false);
	let hideError = $state('');

	async function toggleHidden() {
		if (hideBusy || !account) return;
		hideBusy = true;
		hideError = (await patch({ hidden: !account.hidden })) ?? '';
		hideBusy = false;
	}

	let removeDialog = $state<ConfirmDialog>();

	// The menu button at the top right opens a floating menu over a shade on
	// the page: first a list (Account Settings, Account History, and Rate
	// History on a savings account), then the one chosen. Escape or a click on the shade closes it.
	let menu = $state<Popup>();
	let menuButton = $state<HTMLButtonElement>();
	let addButton = $state<HTMLButtonElement>();
	// A manual account takes transactions and expected ones from one form; a
	// synced one only expected ones.
	const addTitle = $derived(account?.manual ? 'Add a transaction' : 'Add an expected transaction');
	let panel = $state<
		| 'list'
		| 'settings'
		| 'history'
		| 'rates'
		| 'expected'
		| 'details'
		| 'escrow'
		| 'kind'
		| 'predictions'
		| null
	>(null);
	// Details opens with its form showing when it is asked for by the prompt.
	let detailsEdit = $state(false);

	// A prompt's button opens its panel in the menu popup, under the button.
	function openPanel(p: 'details' | 'kind' | 'predictions', e: MouseEvent) {
		panel = p;
		detailsEdit = false;
		menu?.open(e.currentTarget as HTMLElement);
	}

	const loanIds = loanTabs.map((t) => t.id);

	// Opens one of the account's tabs: the account's own address and ?tab=.
	function openTab(id: string) {
		const here = resolve('/(app)/accounts/[id]', { id: String(data.id) });
		// eslint-disable-next-line svelte/no-navigation-without-resolve -- here is resolved; only the query is added
		void goto(`${here}?tab=${id}`);
	}

	// Past amounts due that wait for Mark handled, each a prompt.
	const handledDue = $derived(
		editable && today && loaded ? loaded.due.filter((d) => canMarkHandled(d, today!)) : []
	);

	// The line under the account's name: its kind, then manual or the bank's
	// name for it, then who shared it, and Hidden.
	const headerNote = $derived.by(() => {
		if (!account) return '';
		const parts = [
			kindLabel(account.kind, account.loanType),
			account.manual ? 'Manual' : `${account.bankName}, ${account.name}`
		];
		const shared = whoShared(account);
		if (shared) parts.push(shared);
		if (account.hidden) parts.push('Hidden');
		return parts.join(' -- ');
	});
	// The menu drops down from under the button that opened it.
	function openMenu(p: 'list' | 'expected' = 'list') {
		panel = p;
		const button = p === 'list' ? menuButton : addButton;
		if (button) menu?.open(button);
	}
	// A transaction added from the + menu goes in as typed or as expected
	// (entryTarget), then closes the menu, so the new row shows in the list.
	// A typed one never repeats.
	async function addFromMenu(input: EntryInput): Promise<string | void> {
		if (!account || !today) return;
		const failed =
			entryTarget(input, today, account.manual) === 'entries'
				? await addTo('/accounts/{accountId}/entries', {
						description: input.description,
						amountCents: input.amountCents,
						postedOn: input.postedOn
					})
				: await addTo('/accounts/{accountId}/expected', input);
		if (!failed) menu?.close();
		return failed;
	}

	// The chosen item's button goes away with the list, so focus moves to
	// the menu itself.
	function show(p: 'settings' | 'history' | 'rates' | 'details' | 'escrow') {
		detailsEdit = false;
		panel = p;
		menu?.focus();
	}

	async function remove(): Promise<string | void> {
		try {
			await call(api.DELETE('/accounts/{accountId}', { params: { path: { accountId: data.id } } }));
		} catch (e) {
			return problemText(e, 'The account could not be removed. Try again.');
		}
		await goto(resolve('/(app)/overview'));
	}

	// Amounts due: plan a card payment, or mark a past one handled.
	let planning = $state<string | null>(null);
	let planAmount = $state('');
	let planError = $state('');
	// dueBusy and dueError hold the item's dueKey: a card payment and a payoff
	// can fall on one day.
	let dueBusy = $state<string | null>(null);
	let dueError = $state<{ key: string; text: string } | null>(null);

	async function plan(e: SubmitEvent, d: Due) {
		const dueOn = d.dueOn;
		e.preventDefault();
		if (dueBusy) return;
		const r = parseDollars(planAmount);
		if ('error' in r) {
			planError = r.error;
			return;
		}
		planError = '';
		await dueAction(dueKey(d), () =>
			call(
				api.PUT('/accounts/{accountId}/planned-payments/{dueOn}', {
					params: { path: { accountId: data.id, dueOn } },
					body: { amountCents: r.cents }
				})
			)
		);
	}

	function clearPlan(d: Due) {
		const dueOn = d.dueOn;
		return dueAction(dueKey(d), () =>
			call(
				api.DELETE('/accounts/{accountId}/planned-payments/{dueOn}', {
					params: { path: { accountId: data.id, dueOn } }
				})
			)
		);
	}

	// A payoff is marked apart from the regular payment on the same day.
	function handled(d: Due) {
		const query = d.payoff ? { payoff: true, promotionId: d.promotionId } : {};
		return dueAction(dueKey(d), () =>
			call(
				api.POST('/accounts/{accountId}/handled/{dueOn}', {
					params: { path: { accountId: data.id, dueOn: d.dueOn }, query }
				})
			)
		);
	}

	async function dueAction(key: string, fn: () => Promise<unknown>) {
		dueBusy = key;
		dueError = null;
		try {
			await fn();
			planning = null;
			await reload();
		} catch (e) {
			dueError = { key, text: problemText(e, 'The amount due could not be changed. Try again.') };
		} finally {
			dueBusy = null;
		}
	}

	// A new hand-entered or expected transaction.
	async function addTo(
		path: '/accounts/{accountId}/entries' | '/accounts/{accountId}/expected',
		input: EntryInput
	): Promise<string | void> {
		try {
			await call(api.POST(path, { params: { path: { accountId: data.id } }, body: input }));
		} catch (e) {
			return problemText(e, 'The transaction could not be added. Try again.');
		}
		await Promise.all([list?.reload(), reload()]);
	}
</script>

{#if status === 'failed'}
	<Card>
		<LoadFailed
			text="The account could not be loaded."
			error={failure}
			onretry={() => load(data.id)}
		/>
	</Card>
{:else if status === 'missing'}
	<Card>
		<div class="stack">
			<p>This account is not here. It may have been removed, or it is not shared with you.</p>
			<p><a href={resolve('/(app)/overview')}>Back to Overview</a></p>
		</div>
	</Card>
{:else if !loaded || !account}
	<div class="grid" role="status" aria-label="Loading">
		{#each [1, 2, 3] as n (n)}
			<Card>
				<div class="stack">
					<Skeleton class="short" />
					<Skeleton class="big" />
					<Skeleton class="line" />
				</div>
			</Card>
		{/each}
	</div>
{:else}
	{#if account.kind !== 'loan'}
		<header class="top">
			<div>
				<h1>{account.shownName}</h1>
				<p class="meta">
					{kindLabel(account.kind, account.loanType)} -- {account.manual
						? 'Manual'
						: `${account.bankName}, ${account.name}`}
					{#if whoShared(account)}<br />{whoShared(account)}{/if}
					{#if account.hidden}<br />Hidden: only you see it, and it counts in no total.{/if}
				</p>
			</div>
			<div class="actions">{@render headerActions()}</div>
		</header>
	{/if}

	<Popup
		bind:this={menu}
		wide={panel === 'history' || panel === 'expected'}
		label={panel === 'expected'
			? addTitle
			: panel === 'settings'
				? 'Account Settings'
				: panel === 'history'
					? 'Account History'
					: panel === 'rates'
						? 'Rate History'
						: panel === 'details'
							? 'Details'
							: panel === 'escrow'
								? 'Escrow'
								: panel === 'kind'
									? 'Account kind'
									: panel === 'predictions'
										? 'Predictions'
										: 'Account menu'}
		onclose={() => (panel = null)}
	>
		{#if panel === 'list'}
			<ul class="menu-list">
				{#if editable}
					<li>
						<button type="button" onclick={() => show('settings')}>Account Settings</button>
					</li>
				{/if}
				<li><button type="button" onclick={() => show('history')}>Account History</button></li>
				{#if savings}
					<li><button type="button" onclick={() => show('rates')}>Rate History</button></li>
				{/if}
				{#if account.kind === 'loan'}
					<li><button type="button" onclick={() => show('details')}>Details</button></li>
				{/if}
				{#if account.loanType === 'mortgage' && loan && (editable || loan.escrow.length > 0)}
					<li><button type="button" onclick={() => show('escrow')}>Escrow</button></li>
				{/if}
			</ul>
		{:else if panel === 'settings' && editable}
			<div class="menu-body">
				<section aria-labelledby="settings-title">
					<Card>
						<h2 id="settings-title">Account Settings</h2>
						<form class="stack" onsubmit={rename} novalidate>
							<Field label="Name in myFi" error={nameError}>
								{#snippet input({ id, describedby, invalid })}
									<input
										{id}
										type="text"
										maxlength="60"
										placeholder={account.name}
										bind:value={nameText}
										aria-describedby={describedby}
										aria-invalid={invalid}
									/>
								{/snippet}
							</Field>
							<div class="buttons">
								<Button type="submit" variant="secondary" needsConnection disabled={nameBusy}>
									{nameBusy ? 'Saving' : 'Save name'}
								</Button>
							</div>
							{#if nameMessage}<p role="status">{nameMessage}</p>{/if}
						</form>
						{#if owner}
							<div class="owner">
								<p class="muted">
									{account.hidden
										? 'This account is hidden. Show it to count it in totals and to the people it is shared with.'
										: 'Hiding an account keeps it, but only you see it and it counts in no total.'}
								</p>
								<div class="buttons">
									<Button
										variant="secondary"
										needsConnection
										disabled={hideBusy}
										onclick={toggleHidden}
									>
										{account.hidden ? 'Show account' : 'Hide account'}
									</Button>
									<Button
										variant="secondary"
										needsConnection
										onclick={(e) => removeDialog?.show(e.currentTarget as HTMLElement)}
									>
										Remove account
									</Button>
								</div>
								{#if hideError}<p class="error" role="alert">{hideError}</p>{/if}
							</div>
						{/if}
						{#if savings?.pick && !account.manual}
							<div class="owner">
								<p class="muted">{pickText(savings.pick)}</p>
								<div class="buttons">
									<Button
										variant="secondary"
										needsConnection
										disabled={untrackBusy}
										onclick={stopTracking}
									>
										{untrackBusy ? 'Stopping' : 'Stop tracking interest'}
									</Button>
								</div>
								{#if untrackError}<p class="error" role="alert">{untrackError}</p>{/if}
							</div>
						{/if}
					</Card>
				</section>
				{#if owner}
					<ShareForm accountId={account.id} {selfId} />
				{/if}
			</div>
		{:else if panel === 'expected' && editable && today}
			<div class="menu-body">
				<section aria-labelledby="add-expected-title">
					<Card>
						<h2 id="add-expected-title">{addTitle}</h2>
						<EntryForm
							initial={{
								description: '',
								amount: '',
								direction: 'out',
								date: today,
								repeat: 'none'
							}}
							submitLabel={account.manual ? 'Add transaction' : 'Add expected transaction'}
							busyLabel="Adding"
							clearOnSave
							onsubmit={addFromMenu}
						/>
					</Card>
				</section>
			</div>
		{:else if panel === 'history'}
			<div class="menu-body">
				<section aria-labelledby="history-title">
					<Card>
						<AccountHistory
							accountId={account.id}
							kind={account.kind}
							currency={account.currency}
							version={historyVersion}
						/>
					</Card>
				</section>
			</div>
		{:else if panel === 'rates' && savings}
			<div class="menu-body">
				<section aria-labelledby="rate-history-title">
					<Card>
						<h2 id="rate-history-title">Rate History</h2>
						<SavingsRate
							view="history"
							accountId={account.id}
							rates={savings.rates}
							current={savings.current}
							{editable}
							{today}
							onsaved={savingsSaved}
						/>
					</Card>
				</section>
			</div>
		{:else if panel === 'details' && account.kind === 'loan'}
			<div class="menu-body">
				<DetailsForm
					accountId={account.id}
					kind={account.kind}
					details={loaded.details}
					promotions={loaded.promotions}
					{editable}
					{owner}
					{today}
					bare
					startEditing={detailsEdit}
					ondone={detailsEdit ? () => menu?.close() : undefined}
					onsaved={reload}
				/>
			</div>
		{:else if panel === 'escrow' && loan}
			<div class="menu-body">
				<h2 class="popup-title">Escrow</h2>
				<EscrowEditor
					accountId={account.id}
					entries={loan.escrow}
					{editable}
					{today}
					onsaved={reload}
				/>
			</div>
		{:else if panel === 'kind' && owner}
			<div class="menu-body">
				<h2 class="popup-title">Account kind</h2>
				{@render kindCheck(account)}
			</div>
		{:else if panel === 'predictions'}
			<div class="menu-body">
				<PredictionCard
					predictions={loaded.predictions}
					{promotionNames}
					{editable}
					onchanged={reload}
				/>
			</div>
		{/if}
	</Popup>

	{#if account.kind === 'loan'}
		<Page title={account.shownName} note={headerNote} actions={headerActions}>
			<div class="prompts">
				{#if owner && !account.kindConfirmed}
					<Prompt
						text="Check this account's kind"
						action="Check"
						popup
						onclick={(e) => openPanel('kind', e)}
					/>
				{/if}
				{#if loaded.predictions.length > 0}
					<Prompt
						text={loaded.predictions.length === 1
							? '1 predicted balance to confirm'
							: `${loaded.predictions.length} predicted balances to confirm`}
						action="Review"
						popup
						onclick={(e) => openPanel('predictions', e)}
					/>
				{/if}
				{#if editable && !loaded.details}
					<Prompt
						text="Add this loan's details"
						action="Add details"
						popup
						onclick={(e) => {
							openPanel('details', e);
							detailsEdit = true;
						}}
					/>
				{/if}
				{#each handledDue as d (dueKey(d))}
					<Prompt
						text="Mark the {formatDate(d.dueOn)} payment handled"
						action="Review"
						onclick={() => openTab('due')}
					/>
				{/each}
			</div>
			{#key account.id}<LoanView
					accountId={account.id}
					{loan}
					loanError={loaded.loanError}
					details={loaded.details}
					due={loaded.due}
					payments={loaded.payments}
					{editable}
					today={today ?? ''}
					tab={currentTab(page.url, loanIds)}
					onchanged={reload}
					onretry={reload}
				>
					{#snippet transactions()}
						{@render transactionList(account)}
					{/snippet}
				</LoanView>{/key}
		</Page>
	{:else}
		<div class="grid">
			<section aria-labelledby="balance-title">
				<Card>
					<h2 id="balance-title">Balance</h2>
					<p class="big">
						<span>{balanceText(account)}</span>
						{#if account.predicted}<span class="tag">Predicted</span>{/if}
					</p>
					<p class="muted">
						{#if account.lastSyncedAt}
							Synced {formatDateTime(account.lastSyncedAt)}.
						{:else if account.balanceOn}
							{account.manual ? 'Manual' : 'Not synced yet'}, starting from {formatDate(
								account.balanceOn
							)}.
						{:else}
							No balance yet.
						{/if}
						{#if account.availableCents != null}
							Available {formatMoney(account.availableCents, account.currency)}.
						{/if}
						{#if account.currency !== 'USD'}
							In {account.currency}, not counted in totals.
						{/if}
					</p>
					{#if account.kind === 'savings'}
						<div class="rate">
							{#if savings}
								<SavingsRate
									view="line"
									accountId={account.id}
									rates={savings.rates}
									current={savings.current}
									{editable}
									{today}
									initial={data.rateForm}
									onsaved={savingsSaved}
								/>
								<p class="muted check">{checkReasonText(savings.check)}</p>
							{:else if !savingsFailure}
								<div class="stack" role="status" aria-label="Loading the rate">
									<Skeleton class="line" />
								</div>
							{/if}
						</div>
					{/if}
				</Card>
			</section>

			{#if account.kind === 'savings'}
				{#if savingsFailure}
					<section aria-labelledby="savings-failed-title">
						<Card>
							<h2 id="savings-failed-title">Interest earned</h2>
							<LoadFailed
								text="The rate and interest could not be loaded."
								error={savingsFailure}
								onretry={() => loadSavings(account.id, savingsYear)}
							/>
						</Card>
					</section>
				{:else if !savings}
					<div class="stack" role="status" aria-label="Loading the interest">
						<Card>
							<div class="stack">
								<Skeleton class="short" />
								<Skeleton class="big" />
							</div>
						</Card>
					</div>
				{:else}
					{@const pending = savings.months.find((m) => m.pending)}
					<section aria-labelledby="interest-earned-title" class="wide">
						<Card>
							<h2 id="interest-earned-title">Interest earned</h2>
							<p>
								{savings.year}{today.startsWith(`${savings.year}-`) ? ' so far' : ''}:
								<strong>{exactDollars(savings.yearTotalCents)}</strong>
								{#if pending}
									<span class="muted">
										{monthName(`${savings.year}-${String(pending.month).padStart(2, '0')}`)}'s
										interest has not posted yet.
									</span>
								{/if}
							</p>
							{#if savings.years.length > 1}
								<div class="row">
									<Field label="Year">
										{#snippet input({ id })}
											<select
												{id}
												value={savings!.year}
												onchange={(e) => showYear(Number(e.currentTarget.value))}
											>
												{#each savings!.years as y (y)}
													<option value={y}>{y}</option>
												{/each}
											</select>
										{/snippet}
									</Field>
								</div>
							{/if}
							{#if savings.yearTotalCents === 0 && !pending}
								<p class="muted">No interest in {savings.year}.</p>
							{:else}
								<InterestChart months={savings.months} year={savings.year} />
							{/if}
						</Card>
					</section>
				{/if}
			{/if}

			{#if today}
				{#each loaded.plans as p (p.promotionId ?? 0)}
					<PromoPlanCard plan={p} {today} />
				{/each}
			{/if}

			{#if owner && !account.kindConfirmed}
				<section aria-labelledby="kind-title">
					<Card>
						<h2 id="kind-title">Account kind</h2>
						{@render kindCheck(account)}
					</Card>
				</section>
			{/if}

			{#if owedKinds.has(account.kind)}
				<section aria-labelledby="due-title">
					<Card>
						<h2 id="due-title">Amounts due</h2>
						{#if loaded.due.length === 0}
							<p class="muted">
								{loaded.details ? 'Nothing is due.' : 'Add the details to see amounts due.'}
							</p>
						{:else}
							<ul>
								{#each loaded.due as d (dueKey(d))}
									<li>
										<div class="line">
											<span class="name">
												<a
													href="{resolve('/(app)/accounts/[id]', {
														id: String(account.id)
													})}{sinceQuery(d.sinceOn)}"
												>
													{dueWhen(d)}
												</a>
												<span class="meta">
													{dueNote(d)}
												</span>
											</span>
											<span class="amount">
												<span>{formatCents(d.amountCents)}</span>
												{#if d.predicted}<span class="tag">Predicted</span>{/if}
												<span class="meta" class:warn={d.overdue}>{dueStatus(d)}</span>
											</span>
										</div>
										{#if editable}
											{#if planning === d.dueOn && !d.payoff}
												<form onsubmit={(e) => plan(e, d)} novalidate>
													<Field label="Planned payment" error={planError}>
														{#snippet input({ id, describedby, invalid })}
															<input
																{id}
																type="text"
																inputmode="decimal"
																bind:value={planAmount}
																aria-describedby={describedby}
																aria-invalid={invalid}
															/>
														{/snippet}
													</Field>
													<div class="buttons">
														<Button variant="secondary" onclick={() => (planning = null)}>
															Cancel
														</Button>
														{#if d.plannedCents != null}
															<Button
																variant="secondary"
																needsConnection
																disabled={dueBusy !== null}
																onclick={() => clearPlan(d)}
															>
																Pay the full amount
															</Button>
														{/if}
														<Button type="submit" needsConnection disabled={dueBusy !== null}>
															{dueBusy === dueKey(d) ? 'Saving' : 'Save plan'}
														</Button>
													</div>
												</form>
											{:else}
												<div class="buttons">
													{#if account.kind === 'card' && !d.payoff && d.dueOn >= today}
														<Button
															variant="secondary"
															onclick={() => {
																planning = d.dueOn;
																planAmount =
																	d.plannedCents != null ? centsToInput(d.plannedCents) : '';
																planError = '';
															}}
														>
															Plan a payment
														</Button>
													{/if}
													{#if canMarkHandled(d, today)}
														<Button
															variant="secondary"
															needsConnection
															disabled={dueBusy !== null}
															onclick={() => handled(d)}
														>
															{dueBusy === dueKey(d) ? 'Saving' : 'Mark handled'}
														</Button>
													{/if}
												</div>
											{/if}
										{/if}
										{#if dueError?.key === dueKey(d)}
											<p class="error" role="alert">{dueError.text}</p>
										{/if}
									</li>
								{/each}
							</ul>
						{/if}
					</Card>
				</section>

				<section aria-labelledby="payments-title">
					<Card>
						<h2 id="payments-title">Payments</h2>
						{#if loaded.payments.length === 0}
							<p class="muted">No payments linked yet.</p>
						{:else}
							<ul>
								{#each loaded.payments as p, i (`${p.postedOn} ${p.transactionId ?? i}`)}
									<li>
										<div class="line">
											<span class="name">
												{p.accountName}
												<span class="meta">{formatDate(p.postedOn)}, {p.description}</span>
											</span>
											<span class="amount">
												<span>{formatCents(p.amountCents)}</span>
												{#if p.automatic}<span class="tag">Automatic</span>{/if}
											</span>
										</div>
									</li>
								{/each}
							</ul>
						{/if}
					</Card>
				</section>

				{#if editable}
					<AutoConfirmSwitch targetKind="account" targetId={account.id} noun="this account" />
				{/if}
			{/if}

			{#if showPredictions}
				<PredictionCard
					predictions={loaded.predictions}
					{promotionNames}
					{editable}
					onchanged={reload}
				/>
			{/if}

			{#if owedKinds.has(account.kind)}
				<DetailsForm
					accountId={account.id}
					kind={account.kind}
					details={loaded.details}
					promotions={loaded.promotions}
					{editable}
					{owner}
					{today}
					onsaved={reload}
				/>
			{/if}

			<section aria-labelledby="transactions-title" class="wide">
				<Card>
					<h2 id="transactions-title">Transactions</h2>
					{@render transactionList(account)}
				</Card>
			</section>
		</div>
	{/if}

	<ConfirmDialog
		bind:this={trackDialog}
		title="Track similar transactions as interest?"
		confirmLabel="Track them"
		busyLabel="Saving"
		onconfirm={track}
	>
		{#snippet body()}
			<p>
				myFi will count deposits described like "{trackCandidate?.description}" as interest.
			</p>
		{/snippet}
	</ConfirmDialog>

	<ConfirmDialog
		bind:this={removeDialog}
		title="Remove {account.shownName}?"
		confirmLabel="Remove"
		busyLabel="Removing"
		onconfirm={remove}
	>
		{#snippet body()}
			<p>
				This removes the account from myFi with its transactions, balances, details, sharing and
				history. Bank sync will not add it back.
			</p>
			<p>
				Transactions linked to shared bills stay on their bills, and payments stay on what they
				paid, each with its date, amount, description and this account's name.
			</p>
		{/snippet}
	</ConfirmDialog>
{/if}

{#snippet headerActions()}
	{#if editable && today}
		<button
			type="button"
			class="menu-button"
			bind:this={addButton}
			aria-label={addTitle}
			aria-haspopup="dialog"
			aria-expanded={panel === 'expected'}
			onclick={() => openMenu('expected')}
		>
			<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
				<path d="M12 5v14M5 12h14" stroke="currentColor" stroke-width="2" />
			</svg>
		</button>
	{/if}
	<button
		type="button"
		class="menu-button"
		bind:this={menuButton}
		aria-label="Account menu"
		aria-haspopup="dialog"
		aria-expanded={panel !== null && panel !== 'expected'}
		onclick={() => openMenu()}
	>
		<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
			<path d="M4 6h16M4 12h16M4 18h16" stroke="currentColor" stroke-width="2" />
		</svg>
	</button>
{/snippet}

{#snippet kindCheck(a: Account)}
	<p>myFi guessed this is a {kindLabel(a.kind).toLowerCase()} account.</p>
	<div class="buttons">
		<Button needsConnection disabled={kindBusy} onclick={() => setKind(a.kind)}>
			Confirm kind
		</Button>
	</div>
	<div class="row">
		<Field label="Kind">
			{#snippet input({ id })}
				<select {id} bind:value={kindChoice}>
					{#each ['checking', 'savings', 'card', 'loan', 'promotion'] as const as k (k)}
						<option value={k}>{kindLabel(k)}</option>
					{/each}
				</select>
			{/snippet}
		</Field>
		<Button
			variant="secondary"
			needsConnection
			disabled={kindBusy || kindChoice === a.kind}
			onclick={() => setKind(kindChoice)}
		>
			Change kind
		</Button>
	</div>
	{#if kindError}<p class="error" role="alert">{kindError}</p>{/if}
{/snippet}

{#snippet transactionList(a: Account)}
	{#if suggestions > 0}
		<p class="suggest">
			<a href={resolve('/(app)/suggestions')}>{countText(suggestions)}</a>
		</p>
	{/if}
	<TransactionList
		bind:this={list}
		accountId={a.id}
		ownerId={a.ownerId}
		since={data.since}
		{editable}
		savings={a.kind === 'savings' ? { manual: a.manual } : null}
		onchanged={() => void reload()}
		onmarked={offerTracking}
	/>
{/snippet}

<style>
	p {
		margin: 0;
	}
	.top {
		display: flex;
		justify-content: space-between;
		align-items: flex-start;
		gap: var(--space-3);
		margin-bottom: var(--space-3);
	}
	.actions {
		display: flex;
		gap: var(--space-2);
	}
	.menu-button {
		display: flex;
		align-items: center;
		justify-content: center;
		width: 44px;
		height: 44px;
		padding: 0;
		border: 1px solid var(--border);
		border-radius: var(--radius);
		background: var(--surface);
		color: var(--text);
		cursor: pointer;
	}
	.menu-button:hover {
		background: var(--border);
	}
	.top h1 {
		font-size: var(--text-md);
	}
	.muted,
	.meta {
		color: var(--muted);
	}
	/* The whole-loan chart while a what-if loads: the old drawing, dimmed. */
	.meta {
		display: block;
		font-size: var(--text-xs);
		font-weight: 400;
	}
	.warn {
		color: var(--attention);
	}
	.grid {
		display: grid;
		gap: var(--space-3);
		align-items: start;
	}
	.stack {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.stack :global(.short) {
		width: 40%;
	}
	.stack :global(.big),
	.stack :global(.line) {
		height: var(--space-5);
	}
	h2 {
		margin-bottom: var(--space-2);
		font-size: var(--text-sm);
	}
	.big {
		margin-bottom: var(--space-2);
		font-size: var(--text-xl);
		font-weight: 700;
	}
	ul {
		margin: 0;
		padding: 0;
		list-style: none;
	}
	li {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
		padding: var(--space-2) 0;
	}
	li + li {
		border-top: 1px solid var(--border);
	}
	.line {
		display: flex;
		justify-content: space-between;
		align-items: baseline;
		gap: var(--space-3);
	}
	.name {
		font-weight: 600;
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
		vertical-align: middle;
	}
	.buttons {
		display: flex;
		flex-wrap: wrap;
		gap: var(--space-2);
		margin-top: var(--space-2);
	}
	.row {
		display: flex;
		flex-wrap: wrap;
		align-items: flex-end;
		gap: var(--space-2);
		margin-top: var(--space-3);
	}
	form {
		display: flex;
		flex-direction: column;
		gap: var(--space-2);
	}
	.owner {
		margin-top: var(--space-3);
		padding-top: var(--space-3);
		border-top: 1px solid var(--border);
	}
	.error {
		margin-top: var(--space-2);
		color: var(--attention);
		font-size: var(--text-sm);
	}
	@media (min-width: 768px) {
		.top h1 {
			font-size: var(--text-lg);
		}
	}
	@media (min-width: 1024px) {
		.grid {
			grid-template-columns: 1fr 1fr;
		}
		.wide {
			grid-column: 1 / -1;
		}
	}
	/* Wide screens: three columns; the long lists take two, never the whole
	   width, so amounts stay near their names. */
	@media (min-width: 1600px) {
		.grid {
			grid-template-columns: repeat(3, 1fr);
		}
		.wide {
			grid-column: span 2;
		}
	}
	.suggest {
		margin: 0 0 var(--space-2);
		font-size: var(--text-sm);
	}
	.rate {
		margin-top: var(--space-3);
		padding-top: var(--space-3);
		border-top: 1px solid var(--border);
	}
	.check {
		margin-top: var(--space-2);
		font-size: var(--text-sm);
	}
</style>
