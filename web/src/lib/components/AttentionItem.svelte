<script lang="ts">
	import { resolve } from '$app/paths';
	import { api, ApiError, call, problemText } from '#lib/api/client.ts';
	import type { components } from '#lib/api/schema.d.ts';
	import { attentionAction, attentionWords } from '#lib/attention.ts';
	import { formatDateTime } from '#lib/dates.svelte.ts';
	import { lateAnswers } from '#lib/late.ts';
	import { attentionHref } from '#lib/overview.ts';
	import { warningText } from '#lib/promoPlan.ts';
	import { isDepositSuggestion } from '#lib/savingsDeposit.ts';
	import {
		rateWarningDate,
		rateWarningShowsUpdate,
		rateWarningText,
		shortfallText
	} from '#lib/savings.ts';
	import { accountHref, billHref, entryHref } from '#lib/hrefs.ts';
	import Button from './Button.svelte';
	import ButtonLink from './ButtonLink.svelte';
	import Facts from './Facts.svelte';
	import Popup from './Popup.svelte';
	import Prompt from './Prompt.svelte';
	import SavingsDepositForm from './SavingsDepositForm.svelte';
	import WordTag from './WordTag.svelte';

	type Attention = components['schemas']['Attention'];

	// One alert or warning with its button, which opens the exact place to
	// handle it. An ended promotion, the shortfall and a rate warning can be
	// dismissed, for the person who dismisses only. A suggested Savings deposit
	// has Accept, which saves it at once. Without a From account the server takes,
	// it opens the deposit's form, filled in. An item that is answered leaves at
	// once; onchanged then reads the list again.
	let {
		item,
		today,
		row = false,
		onchanged
	}: {
		item: Attention;
		/** Today in the person's zone, once known. */
		today?: string;
		/** A row of a list instead of a box of its own. */
		row?: boolean;
		onchanged: () => Promise<void> | void;
	} = $props();

	const href = $derived.by(() => {
		const t = attentionHref(item);
		if (t.to === 'profile') return resolve('/(app)/profile');
		if (t.to === 'finance-day') return `${resolve('/(app)/finance-day')}${t.query}`;
		if (t.to === 'splits') return entryHref(t.groupId, t.entryId);
		if (t.to === 'bill') return billHref(t.id, t.due);
		return accountHref(t.id, t.query);
	});
	const promotion = $derived(item.promotionName ?? item.message);
	const suggested = $derived(isDepositSuggestion(item));
	const dismissable = $derived(
		item.kind === 'shortfall' ||
			item.kind === 'rate' ||
			suggested ||
			(item.kind === 'promotion' && item.ended)
	);
	const opens = $derived(
		item.kind === 'rate'
			? rateWarningShowsUpdate(item)
			: !suggested && (item.kind !== 'promotion' || !item.ended)
	);

	const words = $derived(attentionWords(item));
	const facts = $derived.by(() => {
		if (item.kind === 'rate') return [rateWarningDate(item)];
		if (item.kind === 'error' || item.kind === 'disconnected') return [formatDateTime(item.at)];
		return words.facts ?? [];
	});

	let busy = $state<'dismiss' | 'accept' | null>(null);
	let error = $state('');
	// The item once it is answered: it leaves without waiting for the new list, where
	// the same suggestion can come back with other amounts.
	let answered = $state.raw<Attention | null>(null);
	const late = lateAnswers(() => item.accountName ?? '');

	let prompt = $state<Prompt>();
	let popup = $state<Popup>();
	// The popup's form mounts again on each open, so it starts fresh.
	let formOpen = $state(false);
	let refused = $state<Record<string, string>>({});

	function openForm(from: HTMLElement, problem: Record<string, string> = {}) {
		refused = problem;
		formOpen = true;
		popup?.open(from);
	}

	async function settled() {
		const moveFocus = prompt?.leaving();
		answered = item;
		await moveFocus?.();
		await onchanged();
		// The next item can go with the new list.
		await moveFocus?.();
	}

	async function accept(e: MouseEvent) {
		if (busy || item.accountId == null || item.amountCents == null) return;
		const button = e.currentTarget as HTMLElement;
		if (item.fromAccountId == null) return openForm(button);
		busy = 'accept';
		error = '';
		try {
			await call(
				api.PUT('/accounts/{accountId}/savings-deposit', {
					params: { path: { accountId: item.accountId } },
					body: { amountCents: item.amountCents, fromAccountId: item.fromAccountId }
				})
			);
			await settled();
		} catch (err) {
			const unsaved = 'The Savings deposit could not be saved. Try again.';
			if (late.lost(err, unsaved)) return;
			const text = problemText(err, unsaved);
			if (err instanceof ApiError && err.problem.field === 'fromAccountId')
				openForm(button, { from: text });
			else error = text;
		} finally {
			busy = null;
		}
	}

	async function dismiss() {
		if (busy || item.accountId == null) return;
		busy = 'dismiss';
		error = '';
		try {
			const path = { params: { path: { accountId: item.accountId } } };
			if (item.kind === 'shortfall') {
				await call(api.POST('/savings-coverage/dismiss'));
			} else if (item.kind === 'rate') {
				await call(
					api.POST('/accounts/{accountId}/rate-warning/dismiss', {
						...path,
						body: { transactionId: item.transactionId ?? 0 }
					})
				);
			} else if (suggested) {
				await call(
					api.POST('/accounts/{accountId}/savings-deposit/dismiss', {
						...path,
						body: { kind: item.kind === 'depositRaise' ? 'raise' : 'correct' }
					})
				);
			} else {
				await call(
					api.POST('/accounts/{accountId}/promotion-warning/dismiss', {
						...path,
						body: item.promotionId != null ? { promotionId: item.promotionId } : {}
					})
				);
			}
			await settled();
		} catch (e) {
			const kept = `The ${suggested ? 'suggestion' : 'warning'} could not be dismissed. Try again.`;
			if (!late.lost(e, kept)) error = problemText(e, kept);
		} finally {
			busy = null;
		}
	}
</script>

<!-- eslint-disable svelte/no-navigation-without-resolve -- href is resolved above -->
{#if answered !== item}
	<Prompt bind:this={prompt} tone={item.level} {row}>
		{#snippet body()}
			<p>
				{#if item.kind === 'promotion'}
					<a {href}>
						<strong>
							{promotion}
						</strong>{#if item.accountName && item.accountName !== promotion}{` on ${item.accountName}`}{/if}
					</a>:
					{warningText(item, today)}
					{#if !item.amountUnknown && item.predicted}<WordTag tag="Estimate" />{/if}
				{:else if item.kind === 'shortfall'}
					{const text = $derived(shortfallText(item))}
					<a {href}>{text.first}</a>
					{#if item.predicted}<WordTag tag="Estimate" />{/if}
					{#if text.all}
						{text.all}
						{#if item.totalShortPredicted}<WordTag tag="Estimate" />{/if}
					{/if}
				{:else if item.kind === 'rate'}
					<a href={accountHref(item.accountId!)}>
						<strong>{item.accountName}</strong>
					</a>:
					{rateWarningText(item)}
					<WordTag tag="Estimate" />
				{:else if suggested}
					<a {href}>{words.text}</a>
					{#if item.predicted}<WordTag tag="Estimate" />{/if}
				{:else}
					{#if item.accountName}<a {href}><strong>{item.accountName}</strong></a>:{/if}
					{words.text}
					{#if item.predicted}<WordTag tag="Estimate" />{/if}
				{/if}
			</p>
			{#if facts.length > 0}<Facts {facts} block />{/if}
			{#if error}<p class="error" role="alert">{error}</p>{/if}
		{/snippet}
		{#snippet actions()}
			{#if opens}
				<ButtonLink variant="secondary" {href}>
					{item.kind === 'rate' ? 'Update the rate' : attentionAction(item)}
				</ButtonLink>
			{/if}
			{#if suggested}
				<Button variant="secondary" needsConnection disabled={!!busy} onclick={accept}>
					{busy === 'accept' ? 'Saving' : attentionAction(item)}
				</Button>
			{/if}
			{#if dismissable}
				<Button variant="secondary" needsConnection disabled={!!busy} onclick={dismiss}>
					{busy === 'dismiss' ? 'Dismissing' : 'Dismiss'}
				</Button>
			{/if}
		{/snippet}
	</Prompt>
	{#if suggested && item.accountId != null}
		<Popup bind:this={popup} label="Savings deposit" onclose={() => (formOpen = false)}>
			<div class="menu-body">
				<h2 class="popup-title">{item.accountName}</h2>
				{#if formOpen}
					<SavingsDepositForm
						accountId={item.accountId}
						about={item.accountName ?? ''}
						exists={item.expectedCents != null}
						amountCents={item.amountCents}
						fromAccountId={item.fromAccountId}
						problem={refused}
						onsaved={settled}
						ondone={() => popup?.close()}
					/>
				{/if}
			</div>
		</Popup>
	{/if}
{/if}

<!-- eslint-enable svelte/no-navigation-without-resolve -->

<style>
	p {
		margin: 0;
	}
	.error {
		margin-top: var(--space-1);
		color: var(--attention);
		font-size: var(--text-sm);
	}
</style>
