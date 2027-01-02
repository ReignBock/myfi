<script lang="ts">
	import ButtonLink from '#lib/components/ButtonLink.svelte';
	import { untrack } from 'svelte';
	import { goto } from '$app/navigation';
	import { page } from '$app/state';
	import { note } from '#lib/notice.svelte.ts';
	import { onScreen } from '#lib/onScreen.ts';
	import { linkGroups } from '#lib/links.ts';
	import { cardTabs, loanTabs, promotionTabs } from '#lib/accountFigures.ts';
	import Page from '#lib/components/Page.svelte';
	import Prompt from '#lib/components/Prompt.svelte';
	import { currentTab } from '#lib/tabs.ts';
	import CardView from './CardView.svelte';
	import CheckingView from './CheckingView.svelte';
	import LoanView from './LoanView.svelte';
	import PromotionView from './PromotionView.svelte';
	import SavingsView from './SavingsView.svelte';
	import { resolve } from '$app/paths';
	import { api, call, isGone, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import {
		canEdit,
		entryTarget,
		otherSideChoices,
		owedKinds,
		payoffEntry,
		type EntryForm as EntryFields
	} from '#lib/account.ts';
	import AccountHistory from '#lib/components/AccountHistory.svelte';
	import AutoConfirmSwitch from '#lib/components/AutoConfirmSwitch.svelte';
	import Button from '#lib/components/Button.svelte';
	import Popup from '#lib/components/Popup.svelte';
	import ConfirmDialog from '#lib/components/ConfirmDialog.svelte';
	import DetailsForm from '#lib/components/DetailsForm.svelte';
	import EscrowEditor from '#lib/components/EscrowEditor.svelte';
	import EntryForm from '#lib/components/EntryForm.svelte';
	import Field from '#lib/components/Field.svelte';
	import HelpTip from '#lib/components/HelpTip.svelte';
	import LoadFailed from '#lib/components/LoadFailed.svelte';
	import PayoffAccountPrompt from '#lib/components/PayoffAccountPrompt.svelte';
	import PredictionsPanel from '#lib/components/PredictionsPanel.svelte';
	import SavingsRate from '#lib/components/SavingsRate.svelte';
	import ShareForm from '#lib/components/ShareForm.svelte';
	import Skeleton from '#lib/components/Skeleton.svelte';
	import SyncStatus from '#lib/components/SyncStatus.svelte';
	import Tags from '#lib/components/Tags.svelte';
	import TransactionList from '#lib/components/TransactionList.svelte';
	import { transactionCount, waitingText } from '#lib/suggestions.ts';
	import { predictionsText } from '#lib/attention.ts';
	import { refreshAttention, setWaiting } from '#lib/waiting.svelte.ts';
	import { accountHeaderTags, bankLink, dueKey, kindLabel } from '#lib/overview.ts';
	import { formatMoney } from '#lib/money.ts';
	import { addHelp } from '#lib/help.ts';
	import { syncStatus } from '#lib/bankConnection.ts';
	import { duePromptText, needsMark } from '#lib/promoPlan.ts';
	import { dueToOpen } from '#lib/openDue.svelte.ts';
	import { pickText } from '#lib/savings.ts';
	import { loadMe } from '#lib/session.ts';
	import { accountHref } from '#lib/hrefs.ts';

	type Account = components['schemas']['Account'];
	type Kind = components['schemas']['AccountKind'];
	type Details = components['schemas']['AccountDetails'];
	type Due = components['schemas']['Due'];
	type EntryInput = components['schemas']['EntryInput'];
	type NewEntryInput = components['schemas']['NewEntryInput'];
	type PaymentLink = components['schemas']['PaymentLink'];
	type Prediction = components['schemas']['Prediction'];
	type Promotion = components['schemas']['Promotion'];
	type PromoPlan = components['schemas']['PromoPlan'];
	type Loan = components['schemas']['Loan'];
	type Savings = components['schemas']['Savings'];
	type Coverage = components['schemas']['SavingsCoverage'];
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
			groups: { id: number; name: string; members: { id: number }[] }[];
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
			coverage = undefined;
			coverageFailure = null;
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
			const apart = Promise.all([
				account.kind === 'savings' && loadSavings(id, savingsYear, quiet),
				hasCoverage(account, plans) && loadCoverage(quiet)
			]);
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
			else suggestions = [];
			status = 'ready';
			await apart;
		} catch (e) {
			if (s !== seq) return;
			if (quiet) {
				// Savings cover may not be true anymore after the change, so it loads or says so.
				if (loaded && hasCoverage(loaded.account, loaded.plans)) await loadCoverage(true);
				return;
			}
			failure = e;
			status = isGone(e) ? 'missing' : 'failed';
		}
	}

	// A reload also counts the suggestions again: a link may have used some.
	// The alerts and warnings are read again too: the change may settle one.
	async function reload() {
		await load(data.id, true);
		void refreshAttention();
	}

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

	// Savings cover of every payoff account the person sees: what a savings account
	// pays off, and whether a promotion is covered. It loads apart too. A quiet load
	// keeps what shows while it runs, and a failed one leaves nothing that may be old.
	let coverage = $state.raw<Coverage | undefined>();
	let coverageFailure = $state<unknown>(null);
	const shownCoverage = $derived(coverage ?? (coverageFailure ? undefined : 'loading'));
	let coverageSeq = 0;

	const hasCoverage = (a: Account, plans: PromoPlan[]) => a.kind === 'savings' || plans.length > 0;

	async function loadCoverage(quiet = false) {
		const s = ++coverageSeq;
		if (!quiet) {
			coverage = undefined;
			coverageFailure = null;
		}
		try {
			const got = await call(api.GET('/savings-coverage'));
			if (s !== coverageSeq) return;
			coverage = got;
			coverageFailure = null;
		} catch (e) {
			if (s !== coverageSeq) return;
			coverage = undefined;
			coverageFailure = e;
		}
	}

	function showYear(year: number) {
		savingsYear = year;
		void loadSavings(data.id, year);
	}

	// After a savings change the rate history and the account history change. What counts as
	// interest also changes which money in counts for the deposit, so Savings cover too.
	async function savingsSaved() {
		await Promise.all([
			loadSavings(data.id, savingsYear, true),
			loadCoverage(true),
			list?.reload()
		]);
		historyVersion++;
		void refreshAttention();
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
		const id = data.id;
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
		if (showing(id)) await savingsSaved();
	}

	// Stop tracking, in Settings, clears the pick. Marks stay.
	let untrackBusy = $state(false);
	let untrackError = $state('');
	async function stopTracking() {
		if (untrackBusy) return;
		const [tell, id] = [telling(), data.id];
		untrackBusy = true;
		untrackError = '';
		try {
			await call(
				api.DELETE('/accounts/{accountId}/interest-pick', {
					params: { path: { accountId: data.id } }
				})
			);
			if (showing(id)) await savingsSaved();
		} catch (e) {
			untrackError = tell(problemText(e, 'Tracking could not be stopped. Try again.'));
		} finally {
			untrackBusy = false;
		}
	}

	const loan = $derived(loaded?.loan);

	// This account's suggestions, answered in their rows, and a count of the
	// transactions they are for. Only people with edit rights get suggestions.
	// Each read also sets the waiting count the sidebar shows.
	let suggestions = $state<components['schemas']['Suggestion'][]>([]);
	const suggested = $derived(transactionCount(suggestions));

	async function loadSuggestions(id: number, s: number) {
		try {
			const list = await call(api.GET('/suggestions'));
			if (s !== seq) return;
			suggestions = list.filter((x) => x.accountId === id);
			setWaiting(list);
		} catch {
			// The prompt stays hidden; the suggestions screen shows its own errors.
		}
	}

	const account = $derived(loaded?.account);
	const editable = $derived(!!account && canEdit(account.rights));
	const owner = $derived(account?.rights === 'owner');

	// What Account Settings asks the server for (the auto-confirm switch,
	// the shares and the people), fetched as soon as the account shows, so
	// Settings opens filled. Fetched again each time Settings closes, so a
	// reopen never shows what changed since. A failure is left for the form,
	// which asks again.
	type SettingsData = {
		key: string;
		auto?: Promise<components['schemas']['AutoConfirm']>;
		share?: Promise<{
			shares: components['schemas']['Share'][];
			people: components['schemas']['Person'][];
		}>;
	};
	let settingsData = $state<SettingsData | null>(null);
	/** Only an account that takes payments has an auto-confirm switch. */
	const hasAuto = $derived(!!account && editable && owedKinds.has(account.kind));
	function quiet<T>(p: Promise<T>): Promise<T> {
		p.catch(() => {});
		return p;
	}
	function fetchSettings(id: number, hasAuto: boolean, isOwner: boolean): SettingsData {
		const path = { params: { path: { accountId: id } } };
		return {
			key: `${id}-${hasAuto}-${isOwner}`,
			auto: hasAuto
				? quiet(
						call(
							api.GET('/auto-confirm/{targetKind}/{targetId}', {
								params: { path: { targetKind: 'account', targetId: id } }
							})
						)
					)
				: undefined,
			share: isOwner
				? quiet(
						Promise.all([
							call(api.GET('/accounts/{accountId}/shares', path)),
							call(api.GET('/people'))
						]).then(([shares, people]) => ({ shares, people }))
					)
				: undefined
		};
	}
	$effect(() => {
		const id = account?.id;
		const e = hasAuto;
		const o = owner;
		untrack(() => {
			if (id === undefined) settingsData = null;
			else if (settingsData?.key !== `${id}-${e}-${o}`) settingsData = fetchSettings(id, e, o);
		});
	});
	const promotionNames = $derived(
		new Map((loaded?.promotions ?? []).map((p) => [p.id, p.name] as const))
	);

	// The kind myFi guessed for a synced account, until the owner confirms it.
	let kindChoice = $derived<Kind>(account?.kind ?? 'checking');
	let kindBusy = $state(false);
	let kindError = $state('');

	// An answer can come after the person closed the menu popup, opened another
	// panel, or left the account. Every change keeps the account and the opening it
	// started in.
	const here = onScreen();
	let opening = 0;
	const showing = (id: number) => here() && data.id === id;

	/** Says later whether the opening that shows now is still open, on the same account. */
	function sameOpening(): () => boolean {
		const [mine, id] = [opening, data.id];
		return () => mine === opening && !!menu?.isOpen() && showing(id);
	}

	/**
	 * Gives what to show in the popup that is open now for a message that comes later.
	 * Once it is closed, the page's notice says the message, and this gives nothing.
	 */
	function telling(): (text: string | void) => string {
		const [open, name] = [sameOpening(), account?.shownName];
		return (text) => {
			if (!text) return '';
			if (open()) return text;
			note(`${name}: ${text}`);
			return '';
		};
	}

	/** Closes the popup of an opening, unless another one is open by now. */
	function closing(): () => void {
		const mine = opening;
		return () => {
			if (mine === opening) menu?.close();
		};
	}

	async function patch(body: components['schemas']['AccountUpdate']): Promise<string | void> {
		const id = data.id;
		try {
			const a = await call(
				api.PATCH('/accounts/{accountId}', { params: { path: { accountId: id } }, body })
			);
			if (!showing(id)) return;
			if (loaded && a.kind === loaded.account.kind) loaded.account = a;
			else await reload();
		} catch (e) {
			return problemText(e, 'The account could not be changed. Try again.');
		}
	}

	async function setKind(kind: Kind) {
		if (kindBusy) return;
		const [tell, close] = [telling(), closing()];
		kindBusy = true;
		const failed = await patch({ kind });
		kindError = tell(failed);
		kindBusy = false;
		// Saved: the kind check is done, so its popup closes.
		if (!failed) close();
	}

	// The name people in myFi give the account.
	let nameText = $derived(account?.displayName ?? '');
	let nameBusy = $state(false);
	let nameMessage = $state('');
	let nameError = $state('');

	async function rename(e: SubmitEvent) {
		e.preventDefault();
		if (nameBusy) return;
		const [tell, open] = [telling(), sameOpening()];
		nameBusy = true;
		nameMessage = '';
		const failed = await patch({ displayName: nameText });
		nameError = tell(failed);
		if (!failed && open()) nameMessage = 'Name saved.';
		nameBusy = false;
	}

	// The bank's login page for this account, linked from the header.
	let loginText = $derived(account?.loginLink ?? '');
	let loginBusy = $state(false);
	let loginMessage = $state('');
	let loginError = $state('');

	async function saveLogin(e: SubmitEvent) {
		e.preventDefault();
		if (loginBusy) return;
		const [tell, open] = [telling(), sameOpening()];
		loginBusy = true;
		loginMessage = '';
		const failed = await patch({ loginLink: loginText });
		loginError = tell(failed);
		if (!failed && open()) loginMessage = 'Login page saved.';
		loginBusy = false;
	}

	let hideBusy = $state(false);
	let hideError = $state('');

	async function toggleHidden() {
		if (hideBusy || !account) return;
		const tell = telling();
		hideBusy = true;
		hideError = tell(await patch({ hidden: !account.hidden }));
		hideBusy = false;
	}

	let removeDialog = $state<ConfirmDialog>();

	// The menu button at the top right opens a floating menu over a shade on
	// the page: first a list (Account Settings, Account History, and Rate
	// History on a savings account), then the one chosen. Escape or a click on the shade closes it.
	let menu = $state<Popup>();
	let menuButton = $state<HTMLButtonElement>();
	let addButton = $state<HTMLButtonElement>();
	// What the form's payoff button fills in on an account that owes.
	const payoff = $derived.by(() => {
		const fill = account && payoffEntry(account);
		return fill ? { fill, owed: formatMoney(-account!.balanceCents, account!.currency) } : null;
	});
	// The accounts a typed transaction can move money to or from. Loaded with a
	// manual account, and tried again when the form opens without them.
	let allAccounts = $state<Account[] | null>(null);
	async function loadOthers() {
		allAccounts ??= await call(api.GET('/accounts')).catch(() => null);
	}
	$effect(() => {
		if (account?.manual && editable) untrack(() => void loadOthers());
	});
	// Only a transaction that has happened has another side: an expected one
	// is recorded on its own account alone.
	function others(form: EntryFields) {
		if (!account || !today || !allAccounts) return [];
		const typed = { description: '', amountCents: 0, postedOn: form.date, repeat: form.repeat };
		if (entryTarget(typed, today, account.manual) !== 'entries') return [];
		return otherSideChoices(allAccounts, account, form.direction);
	}
	// A manual account takes transactions and expected ones from one form; a
	// synced one only expected ones.
	const addTitle = $derived(
		account?.manual ? 'Add a transaction' : 'Add a bill or an expected deposit'
	);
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

	/** Starts an opening of the popup, or of another panel in it, without old messages. */
	function opened() {
		opening++;
		nameError = nameMessage = loginError = loginMessage = '';
		hideError = untrackError = kindError = '';
	}

	// A prompt's button opens its panel in the menu popup, under the button.
	function openPanel(p: 'details' | 'kind' | 'predictions' | 'settings', e: MouseEvent) {
		opened();
		panel = p;
		detailsEdit = false;
		menu?.open(e.currentTarget as HTMLElement);
	}

	// What the address asks to open, from a Review button elsewhere: a panel
	// (?open=), an amount due's menu (?due=) or a transaction (?transaction=).
	// It is taken out of the address once done, so a reload or Back does not
	// open it again.
	let openTransaction = $state<number | null>(null);
	$effect(() => {
		if (status !== 'ready' || !menuButton) return;
		const q = page.url.searchParams;
		const open = q.get('open');
		const due = q.get('due');
		const transaction = q.get('transaction');
		if (open === null && due === null && transaction === null) return;
		untrack(() => arrive(open, due, transaction));
	});

	function arrive(open: string | null, due: string | null, transaction: string | null) {
		if (due !== null) dueToOpen.key = due;
		if (transaction !== null) openTransaction = Number(transaction);
		const a = loaded?.account;
		const waits =
			(open === 'kind' && owner && !a?.kindConfirmed) ||
			(open === 'details' && a && owedKinds.has(a.kind) && (editable || loaded?.details)) ||
			(open === 'predictions' && editable && (loaded?.predictions.length ?? 0) > 0);
		if (waits && menuButton) {
			opened();
			panel = open as 'kind' | 'details' | 'predictions';
			detailsEdit = open === 'details' && !loaded?.details;
			menu?.open(menuButton);
		}
		const tab = page.url.searchParams.get('tab');
		void goto(accountHref(data.id, tab ? `?tab=${tab}` : ''), {
			replace: true,
			reset: false
		});
	}

	// The open tab's possible ids, by kind; the first is the default.
	const tabIds = $derived.by(() => {
		const k = loaded?.account.kind;
		const tabs =
			k === 'loan'
				? loanTabs
				: k === 'card'
					? cardTabs((loaded?.plans ?? []).some((p) => p.promotionId != null))
					: k === 'promotion'
						? promotionTabs
						: [];
		return tabs.map((t) => t.id);
	});

	const detailsNoun: Record<string, string> = {
		card: 'card',
		loan: 'loan',
		promotion: 'promotion'
	};

	// Opens one of the account's tabs: the account's own address and ?tab=.
	function openTab(id: string) {
		void goto(accountHref(data.id, `?tab=${id}`));
	}

	// The clock for "Synced 12 min ago" under the name, a minute at a time.
	let now = $state(new Date());
	$effect(() => {
		const timer = setInterval(() => (now = new Date()), 60_000);
		return () => clearInterval(timer);
	});

	// A promotion account's own plan, not those inside a card.
	const payoffPlan = $derived(loaded?.plans.find((p) => p.promotionId == null));
	// Past amounts due that may wait for Paid another way, each a prompt.
	const handledDue = $derived(
		editable && today && loaded ? loaded.due.filter((d) => needsMark(d, today!)) : []
	);

	// The menu drops down from under the button that opened it.
	function openMenu(p: 'list' | 'expected' = 'list') {
		opened();
		panel = p;
		const button = p === 'list' ? menuButton : addButton;
		if (p === 'expected' && account?.manual) void loadOthers();
		if (button) menu?.open(button);
	}
	// A transaction added from the + menu goes in as typed or as expected
	// (entryTarget), then closes the menu, so the new row shows in the list.
	// A typed one never repeats. Money out that has not happened is a bill.
	async function addFromMenu(input: EntryInput, otherAccountId?: number): Promise<string | void> {
		if (!account || !today) return;
		const close = closing();
		const target = entryTarget(input, today, account.manual);
		const failed =
			target === 'entries'
				? await addTo('/accounts/{accountId}/entries', {
						description: input.description,
						amountCents: input.amountCents,
						postedOn: input.postedOn,
						otherAccountId
					})
				: target === 'bills'
					? await addBill(account.id, input)
					: await addTo('/accounts/{accountId}/expected', input);
		if (!failed) close();
		return failed;
	}

	// The chosen item's button goes away with the list, so focus moves to
	// the menu itself.
	function show(p: 'settings' | 'history' | 'rates' | 'details' | 'escrow') {
		opened();
		detailsEdit = false;
		panel = p;
		menu?.focus();
	}

	async function remove(): Promise<string | void> {
		const id = data.id;
		try {
			await call(api.DELETE('/accounts/{accountId}', { params: { path: { accountId: id } } }));
		} catch (e) {
			return problemText(e, 'The account could not be removed. Try again.');
		}
		if (showing(id)) await goto(resolve('/(app)/overview'));
	}

	async function addBill(accountId: number, input: EntryInput): Promise<string | void> {
		const body = {
			name: input.description,
			expectedCents: -input.amountCents,
			firstOn: input.postedOn,
			repeat: input.repeat === 'monthly' || input.repeat === 'yearly' ? input.repeat : 'never',
			paidFromAccountId: accountId
		} as const;
		try {
			await call(api.POST('/bills', { body }));
		} catch (e) {
			return problemText(e, 'The bill could not be added. Try again.');
		}
		if (showing(accountId)) await Promise.all([list?.reload(), reload()]);
	}

	/** What the form's button adds, by what is typed so far. */
	function addLabel(form: EntryFields): string {
		const typed = {
			description: '',
			amountCents: form.direction === 'out' ? -1 : 1,
			postedOn: form.date,
			repeat: form.repeat
		};
		return {
			entries: 'Add transaction',
			expected: 'Add expected transaction',
			bills: 'Add bill'
		}[entryTarget(typed, today, !!account?.manual)];
	}

	// A new manually added or expected transaction.
	async function addTo(
		path: '/accounts/{accountId}/entries' | '/accounts/{accountId}/expected',
		input: NewEntryInput
	): Promise<string | void> {
		const id = data.id;
		try {
			await call(api.POST(path, { params: { path: { accountId: id } }, body: input }));
		} catch (e) {
			return problemText(e, 'The transaction could not be added. Try again.');
		}
		if (showing(id)) await Promise.all([list?.reload(), reload()]);
	}
</script>

{#if status === 'failed'}
	<Page title="Account">
		<LoadFailed
			text="The account could not be loaded."
			error={failure}
			onretry={() => load(data.id)}
		/>
	</Page>
{:else if status === 'missing'}
	<Page title="Account">
		<div class="stack">
			<p>This account is not here. It may have been removed, or it is not shared with you.</p>
			<p>
				<ButtonLink variant="secondary" href={resolve('/(app)/overview')}>
					Back to Overview
				</ButtonLink>
			</p>
		</div>
	</Page>
{:else if !loaded || !account}
	<div class="stack" role="status" aria-label="Loading">
		<Skeleton class="short" />
		<Skeleton class="big" />
		<Skeleton class="line" />
		<Skeleton class="line" />
	</div>
{:else}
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
		heading={panel === 'list' ? account.shownName : undefined}
		onclose={() => {
			if (panel === 'settings' && account) {
				settingsData = fetchSettings(account.id, hasAuto, owner);
			}
			panel = null;
		}}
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
				{#if owedKinds.has(account.kind)}
					<li><button type="button" onclick={() => show('details')}>Details</button></li>
				{/if}
				{#if account.loanType === 'mortgage' && loan && (editable || loan.escrow.length > 0)}
					<li><button type="button" onclick={() => show('escrow')}>Escrow</button></li>
				{/if}
			</ul>
		{:else if panel === 'settings' && editable}
			<div class="menu-body">
				<section aria-labelledby="settings-title">
					<h2 id="settings-title" class="popup-title">Account Settings</h2>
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
					<form class="stack owner" onsubmit={saveLogin} novalidate>
						<Field label="Login page" error={loginError}>
							{#snippet input({ id, describedby, invalid })}
								<input
									{id}
									type="url"
									maxlength="2000"
									autocapitalize="none"
									spellcheck="false"
									placeholder={account.bankSite ?? 'https://'}
									bind:value={loginText}
									aria-describedby={describedby}
									aria-invalid={invalid}
								/>
							{/snippet}
						</Field>
						<div class="buttons">
							<Button type="submit" variant="secondary" needsConnection disabled={loginBusy}>
								{loginBusy ? 'Saving' : 'Save login page'}
							</Button>
						</div>
						{#if loginMessage}<p role="status">{loginMessage}</p>{/if}
					</form>
					{#if owner}
						<div class="owner">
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
							<p class="muted">{pickText(savings.pick, account.currency)}</p>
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
					{#if owedKinds.has(account.kind)}
						<div class="owner">
							<AutoConfirmSwitch
								targetKind="account"
								targetId={account.id}
								about={account.shownName}
								noun="this account"
								preload={settingsData?.auto}
							/>
						</div>
					{/if}
					{#if owner}
						<div class="owner">
							<ShareForm
								accountId={account.id}
								about={account.shownName}
								{selfId}
								preload={settingsData?.share}
							/>
						</div>
					{/if}
				</section>
			</div>
		{:else if panel === 'expected' && editable && today}
			<div class="menu-body">
				<section aria-labelledby="add-expected-title">
					<h2 id="add-expected-title" class="popup-title">{addTitle}</h2>
					<EntryForm
						initial={{
							description: '',
							amount: '',
							direction: 'out',
							date: today,
							repeat: 'none'
						}}
						currency={account!.currency}
						submitLabel={addLabel}
						busyLabel="Adding"
						clearOnSave
						{payoff}
						{others}
						onsubmit={addFromMenu}
					/>
				</section>
			</div>
		{:else if panel === 'history'}
			<div class="menu-body">
				<section aria-labelledby="history-title">
					<AccountHistory {account} version={historyVersion} />
				</section>
			</div>
		{:else if panel === 'rates' && savings}
			<div class="menu-body">
				<section aria-labelledby="rate-history-title">
					<h2 id="rate-history-title" class="popup-title">Rate History</h2>
					<SavingsRate
						view="history"
						accountId={account.id}
						about={account.shownName}
						rates={savings.rates}
						{editable}
						{today}
						onsaved={savingsSaved}
					/>
				</section>
			</div>
		{:else if panel === 'details' && owedKinds.has(account.kind)}
			<div class="menu-body">
				<DetailsForm
					accountId={account.id}
					about={account.shownName}
					currency={account.currency}
					kind={account.kind}
					details={loaded.details}
					payoffAccount={payoffPlan?.payoffAccount}
					{editable}
					{owner}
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
					about={account.shownName}
					currency={account.currency}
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
				<PredictionsPanel
					predictions={loaded.predictions}
					currency={account.currency}
					{promotionNames}
					{editable}
					onchanged={reload}
				/>
			</div>
		{/if}
	</Popup>

	{#snippet prompts()}
		{@render promptsFor(account, loaded!)}
	{/snippet}
	{#snippet transactions()}
		{@render transactionList(account)}
	{/snippet}
	<Page title={account.shownName} actions={headerActions}>
		<!-- Under the name, one line: for a synced account how long ago it
		     synced, then the tags, the bank among them. -->
		{#snippet meta()}
			{const bank = $derived(bankLink(account!))}
			<div class="about">
				{#if !account!.manual}
					<SyncStatus
						{...syncStatus({ status: 'connected', lastSyncedAt: account!.lastSyncedAt }, now)}
						at={account!.lastSyncedAt}
					/>
				{/if}
				<Tags tags={accountHeaderTags(account!)} label="About this account" start />
				{#if bank}
					<!-- eslint-disable svelte/no-navigation-without-resolve -- the bank's site, not an app route -->
					<a class="bank-link" href={bank.href} target="_blank" rel="noopener noreferrer">
						{bank.text}
						<svg viewBox="0 0 24 24" width="14" height="14" fill="none" aria-hidden="true">
							<path
								d="M14 4h6v6M20 4l-9 9M18 14v5a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1V7a1 1 0 0 1 1-1h5"
								stroke="currentColor"
								stroke-width="2"
							/>
						</svg>
					</a>
					<!-- eslint-enable svelte/no-navigation-without-resolve -->
				{/if}
			</div>
		{/snippet}
		{#key account.id}
			{#if account.kind === 'loan'}
				<LoanView
					accountId={account.id}
					currency={account.currency}
					{loan}
					loanError={loaded.loanError}
					details={loaded.details}
					due={loaded.due}
					{editable}
					today={today ?? ''}
					tab={currentTab(page.url, tabIds)}
					onchanged={reload}
					onretry={reload}
					{prompts}
					{transactions}
				/>
			{:else if account.kind === 'card'}
				<CardView
					{account}
					details={loaded.details}
					due={loaded.due}
					payments={loaded.payments}
					plans={loaded.plans}
					promotions={loaded.promotions}
					coverage={shownCoverage}
					{coverageFailure}
					oncoverage={() => loadCoverage()}
					{editable}
					today={today ?? ''}
					tab={currentTab(page.url, tabIds)}
					onchanged={reload}
					{prompts}
					{transactions}
				/>
			{:else if account.kind === 'promotion'}
				<PromotionView
					{account}
					details={loaded.details}
					due={loaded.due}
					plans={loaded.plans}
					coverage={shownCoverage}
					{coverageFailure}
					oncoverage={() => loadCoverage()}
					{editable}
					today={today ?? ''}
					tab={currentTab(page.url, tabIds)}
					onchanged={reload}
					{prompts}
					{transactions}
				/>
			{:else if account.kind === 'savings'}
				<SavingsView
					{account}
					{savings}
					failure={savingsFailure}
					coverage={shownCoverage}
					{coverageFailure}
					oncoverage={() => loadCoverage()}
					{editable}
					today={today ?? ''}
					rateForm={data.rateForm}
					onsaved={savingsSaved}
					onretry={() => loadSavings(account.id, savingsYear)}
					onyear={showYear}
					onchanged={reload}
					onsettings={(e) => openPanel('settings', e)}
					{prompts}
					{transactions}
				/>
			{:else}
				<CheckingView {account} {prompts} {transactions} />
			{/if}
		{/key}
	</Page>

	<ConfirmDialog
		bind:this={trackDialog}
		title="Track similar transactions as interest?"
		confirmLabel="Track them"
		busyLabel="Saving"
		about={account.shownName}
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
		about={account.shownName}
		onconfirm={remove}
	>
		{#snippet body()}
			<p>
				This removes the account from myFi with its transactions, balances, details, sharing and
				history. Bank sync will not add it back.
			</p>
			<p>
				Transactions linked to split bills stay on their bills, and payments stay on what they paid,
				each with its date, amount, description and this account's name.
			</p>
		{/snippet}
	</ConfirmDialog>
{/if}

{#snippet headerActions()}
	{#if editable && today}
		<HelpTip label="the + button" parts={addHelp(!!account?.manual)}>
			{#snippet control(tip)}
				<button
					type="button"
					class="menu-button"
					bind:this={addButton}
					aria-label={addTitle}
					aria-describedby={tip}
					aria-haspopup="dialog"
					aria-expanded={panel === 'expected'}
					onclick={() => openMenu('expected')}
				>
					<svg viewBox="0 0 24 24" width="24" height="24" aria-hidden="true">
						<path d="M12 5v14M5 12h14" stroke="currentColor" stroke-width="2" />
					</svg>
				</button>
			{/snippet}
		</HelpTip>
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
	<TransactionList
		bind:this={list}
		accountId={a.id}
		ownerId={a.ownerId}
		currency={a.currency}
		since={data.since}
		title={a.kind === 'checking' || a.kind === 'savings'}
		{editable}
		{today}
		manual={a.manual}
		start={a}
		{suggestions}
		savings={a.kind === 'savings' ? { manual: a.manual } : null}
		promotable={a.kind === 'card' && editable}
		groups={linkGroups(data.groups, a.ownerId)}
		promotions={loaded?.promotions ?? []}
		payments={a.manual ? (loaded?.payments ?? []) : []}
		openId={openTransaction}
		onchanged={() => void reload()}
		onmarked={offerTracking}
	/>
{/snippet}

{#snippet promptsFor(a: Account, l: Loaded)}
	{const waiting = $derived(
		(owner && !a.kindConfirmed) ||
			(editable && l.predictions.length > 0) ||
			(editable && owedKinds.has(a.kind) && !l.details) ||
			(editable && !!payoffPlan?.pickPayoffAccount) ||
			handledDue.length > 0 ||
			suggested > 0
	)}
	{#if waiting}
		<div class="prompts">
			{#if owner && !a.kindConfirmed}
				<Prompt
					text="Check this account's kind"
					action="Check"
					popup
					onclick={(e) => openPanel('kind', e)}
				/>
			{/if}
			{#if editable && l.predictions.length > 0}
				<Prompt
					text={predictionsText(l.predictions.length)}
					action="Review"
					popup
					onclick={(e) => openPanel('predictions', e)}
				/>
			{/if}
			{#if editable && owedKinds.has(a.kind) && !l.details}
				<Prompt
					text="Add this {detailsNoun[a.kind]}'s details"
					action="Add details"
					popup
					onclick={(e) => {
						openPanel('details', e);
						detailsEdit = true;
					}}
				/>
			{/if}
			{#if editable && payoffPlan?.pickPayoffAccount}
				<PayoffAccountPrompt accountId={a.id} about={a.shownName} onsaved={reload} />
			{/if}
			{#each handledDue as d (dueKey(d))}
				<Prompt
					text={duePromptText(d)}
					tone={d.overdue ? 'alert' : 'warning'}
					action="Review"
					disabled={currentTab(page.url, tabIds) === 'due'}
					onclick={() => {
						dueToOpen.key = dueKey(d);
						openTab('due');
					}}
				/>
			{/each}
			{#if suggested > 0}
				<Prompt
					text={waitingText(suggested)}
					action="Review"
					onclick={() => void goto(resolve('/(app)/suggestions'))}
				/>
			{/if}
		</div>
	{/if}
{/snippet}

<style>
	p {
		margin: 0;
	}
	.muted {
		color: var(--muted);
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
	.prompts {
		display: grid;
		gap: var(--space-2);
		margin-top: var(--space-4);
	}
	.bank-link {
		display: inline-flex;
		align-items: center;
		gap: var(--space-1);
		min-height: 32px;
		color: var(--accent);
		font-size: var(--text-sm);
		font-weight: 600;
		text-underline-offset: 2px;
	}
	.about {
		display: flex;
		flex-wrap: wrap;
		align-items: center;
		gap: var(--space-2) var(--space-3);
	}
</style>
